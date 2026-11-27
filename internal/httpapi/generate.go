package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

const (
	MinSpeed = 0.5
	MaxSpeed = 2.0
)

func (s *Server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input    string  `json:"input"`
		Voice    string  `json:"voice"`
		Language string  `json:"language"`
		Format   string  `json:"response_format"`
		Tier     string  `json:"tier"`
		Node     string  `json:"node"`
		Speed    float64 `json:"speed"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		writeErr(w, http.StatusBadRequest, "'input' is required", "")
		return
	}
	voiceID := strings.ToLower(strings.TrimSpace(req.Voice))
	if voiceID == "" {
		voiceID = voice.DefaultFastVoice
	}
	// Reserved ids are no longer used for built-ins; Kokoro (fast) voices are
	// served directly by the inference server and need no local registry entry.
	if !voice.Reserved[voiceID] && !voice.IsKokoroVoice(voiceID) {
		if _, ok := s.registry.Get(voiceID); !ok {
			writeErr(w, http.StatusNotFound, "voice '"+voiceID+"' not found", "not_found")
			return
		}
	}
	tier := req.Tier
	if tier == "" {
		tier = voice.TierForVoice(voiceID)
	}
	format := strings.ToLower(req.Format)
	if format == "" {
		format = "mp3"
	}
	if format != "wav" && format != "mp3" {
		writeErr(w, http.StatusBadRequest, "response_format must be 'wav' or 'mp3'", "")
		return
	}
	language := req.Language
	if language == "" {
		language = voice.DefaultLanguage
	}
	if req.Speed != 0 && (req.Speed < MinSpeed || req.Speed > MaxSpeed) {
		writeErr(w, http.StatusBadRequest, "speed must be between 0.5 and 2.0", "")
		return
	}
	speed := req.Speed
	if tier != voice.TierFast {
		speed = 0
	}
	node := s.nodeOrDefault(req.Node)
	greq := provider.GenerateRequest{
		Input:    input,
		Voice:    voiceID,
		Language: language,
		Format:   format,
		Tier:     tier,
		Speed:    speed,
	}
	if tier != voice.TierFast {
		greq.Style = s.mergedStyle(voiceID) // the global and per-voice settings travel with the request; tags in the text override them
	}
	if spoken := s.spokenText(r.Context(), node, input); spoken != input {
		greq.Spoken = spoken // the aligner and the timeline are given the words as spoken
	}
	id := s.jobs.Submit(greq, node, nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": id, "state": string(job.StateQueued), "tier": tier})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.jobs.List(limit)})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j, ok := s.jobs.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "job not found", "not_found")
		return
	}
	type view struct {
		ID         string  `json:"id"`
		State      string  `json:"state"`
		Kind       string  `json:"kind"`
		Voice      string  `json:"voice"`
		Node       string  `json:"node"`
		Format     string  `json:"format"`
		Input      string  `json:"input"`
		Spoken     string  `json:"spoken,omitempty"`
		CreatedAt  string  `json:"created_at"`
		StartedAt  *string `json:"started_at,omitempty"`
		FinishedAt *string `json:"finished_at,omitempty"`
		Error      string  `json:"error,omitempty"`
		ErrorCode  string  `json:"error_code,omitempty"`
		HasAudio   bool    `json:"has_audio"`
	}
	out := view{
		ID: j.ID, State: string(j.State), Kind: j.Kind, Voice: j.Voice,
		Node: j.Node, Format: j.Format, Input: truncate(j.Input, 200), Spoken: truncate(j.Spoken, 200),
		CreatedAt: j.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		HasAudio:  j.State == job.StateComplete,
	}
	if j.StartedAt != nil {
		t := j.StartedAt.Format("2006-01-02T15:04:05Z07:00")
		out.StartedAt = &t
	}
	if j.FinishedAt != nil {
		t := j.FinishedAt.Format("2006-01-02T15:04:05Z07:00")
		out.FinishedAt = &t
	}
	out.Error, out.ErrorCode = j.Error, j.ErrorCode
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteJob removes a generated clip and its audio. A clip that a project still uses is refused (409), because the timeline and the
// render read that audio by job id; delete it from the project first.
func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, p := range s.projects.List() {
		for _, c := range p.Clips {
			if c.SourceJobID == id {
				writeErr(w, http.StatusConflict, "this audio is used by the project \""+p.Name+"\"; remove it from the project first", "in_use")
				return
			}
		}
	}
	switch err := s.jobs.Delete(id); {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, job.ErrNotFound):
		writeErr(w, http.StatusNotFound, "job not found", "not_found")
	case errors.Is(err, job.ErrBusy):
		writeErr(w, http.StatusConflict, "this job is still running", "busy")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
	}
}

func (s *Server) handleJobAudio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, mime, ok := s.jobs.AudioPath(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "audio not available", "not_found")
		return
	}
	serveAudioFile(w, r, path, mime)
}

func serveAudioFile(w http.ResponseWriter, r *http.Request, path, mime string) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "audio not found", "not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", mime)
	stat, _ := f.Stat()
	http.ServeContent(w, r, "", stat.ModTime(), f)
}

func decodeJSON(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
