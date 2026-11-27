package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func (s *Server) handleGetVoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if voice.Reserved[id] {
		for _, v := range voice.BuiltinVoices() {
			if v.ID == id {
				writeJSON(w, http.StatusOK, map[string]any{
					"voice":       v,
					"has_sample":  v.HasSample,
					"deployed_to": map[string]int{},
				})
				return
			}
		}
	}

	e, ok := s.registry.Get(id)
	if !ok {
		// Not in the local registry: maybe a fast-tier (Kokoro) built-in.
		for _, fv := range s.fastRemoteVoices(r.Context()) {
			if fv.ID == id {
				writeJSON(w, http.StatusOK, map[string]any{
					"voice":       fv,
					"has_sample":  false,
					"deployed_to": map[string]int{},
				})
				return
			}
		}
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"voice":       s.voiceToView(e),
		"has_sample":  s.voiceToView(e).HasSample,
		"deployed_to": e.DeployedTo,
	})
}

// handlePreviewVoice generates a short, transient audio preview for any voice
// (including fast-tier Kokoro built-ins that have no stored sample) and returns
// the WAV bytes directly. It does not persist anything.
func (s *Server) handlePreviewVoice(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "voice id required", "")
		return
	}
	if !voice.IsKokoroVoice(id) {
		if _, ok := s.registry.Get(id); !ok {
			writeErr(w, http.StatusNotFound, "voice '"+id+"' not found", "not_found")
			return
		}
	}
	var body struct {
		Text     string `json:"text"`
		Tier     string `json:"tier"`
		Node     string `json:"node"`
		Language string `json:"language"`
	}
	_ = decodeJSON(r, &body)
	text := strings.TrimSpace(body.Text)
	if text == "" {
		text = "This is a short preview of the selected voice."
		if voice.IsKokoroVoice(id) {
			line := s.presetPreviews([]voice.Voice{{ID: id, Name: id}})[id][0]
			text = line.Text
			if body.Language == "" {
				body.Language = line.Language
			}
		}
	}
	tier := body.Tier
	if tier == "" {
		tier = voice.TierForVoice(id)
	}
	node := s.nodeOrDefault(body.Node)
	lang := body.Language
	if lang == "" {
		lang = voice.DefaultLanguage
	}
	greq := provider.GenerateRequest{
		Input:    text,
		Voice:    id,
		Language: lang,
		Format:   "wav",
		Tier:     tier,
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	data, err := s.provider.Generate(ctx, node, greq)
	if err != nil {
		res := failedDeploy(err)
		writeErrCode(w, http.StatusBadGateway, res.Code, "preview generation failed: "+res.Error)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}
