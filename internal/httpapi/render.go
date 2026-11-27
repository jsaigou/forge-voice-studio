package httpapi

import (
	"net/http"
	"strings"

	"github.com/jsaigou/forge-voice-studio/internal/render"
)

func (s *Server) handleRender(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	p, ok := s.projects.Get(projectID)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	if len(p.Clips) == 0 {
		writeErr(w, http.StatusBadRequest, "project has no clips to render", "")
		return
	}
	var req struct {
		Format string `json:"format"`
	}
	_ = decodeJSON(r, &req)
	format := strings.ToLower(req.Format)
	if format == "" {
		format = "wav"
	}
	if format != "wav" && format != "mp3" {
		writeErr(w, http.StatusBadRequest, "format must be 'wav' or 'mp3'", "")
		return
	}

	var segments []render.Segment
	for _, c := range p.Clips {
		audioPath, _, ok := s.jobs.AudioPath(c.SourceJobID)
		if !ok {
			writeErr(w, http.StatusBadRequest, "source audio for clip '"+c.ID+"' is not available (job may have expired)", "not_found")
			return
		}
		segments = append(segments, render.Segment{
			AudioPath:    audioPath,
			TrimInMs:     c.TrimInMs,
			TrimOutMs:    c.TrimOutMs,
			DelayAfterMs: c.DelayAfterMs,
			Volume:       c.Volume,
		})
	}

	jobID := s.render.Submit(projectID, segments, format)
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID, "state": "running"})
}

func (s *Server) handleRenderStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j, ok := s.render.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "render job not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         j.ID,
		"state":      j.State,
		"project_id": j.ProjectID,
		"format":     j.Format,
		"error":      j.Error,
		"created_at": j.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

func (s *Server) handleRenderAudio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, ok := s.render.AudioPath(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "rendered audio not available", "not_found")
		return
	}
	mime := "audio/wav"
	j, _ := s.render.Get(id)
	if j.Format == "mp3" {
		mime = "audio/mpeg"
	}
	serveAudioFile(w, r, path, mime)
}
