package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
)

func (s *Server) handleBatchSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Script string `json:"script"`
		GapMs  int    `json:"gap_ms"`
		Format string `json:"format"`
		Node   string `json:"node"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	id, err := s.batch.Submit(req.Script, req.GapMs, req.Format, s.nodeOrDefault(req.Node))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id, "state": "running"})
}

func (s *Server) handleBatchStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j, ok := s.batch.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "batch job not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) handleBatchDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.batch.Delete(id); err != nil {
		writeErr(w, http.StatusNotFound, "batch job not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleBatchAudio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, ok := s.batch.AudioPath(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "audio not available", "not_found")
		return
	}
	mime := "audio/wav"
	if filepath.Ext(path) == ".mp3" {
		mime = "audio/mpeg"
	}
	serveAudioFile(w, r, path, mime)
}
