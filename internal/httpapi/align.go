package httpapi

import (
	"net/http"
	"strings"

	"github.com/jsaigou/forge-voice-studio/internal/job"
)

func (s *Server) handleAlign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID string `json:"project_id"`
		ClipID    string `json:"clip_id"`
		JobID     string `json:"job_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}

	if req.ProjectID != "" && req.ClipID != "" {
		s.alignClip(w, r, req.ProjectID, req.ClipID)
		return
	}
	if req.JobID != "" {
		s.alignJob(w, r, req.JobID)
		return
	}
	writeErr(w, http.StatusBadRequest, "provide 'project_id'+'clip_id' or 'job_id'", "")
}

func (s *Server) alignClip(w http.ResponseWriter, r *http.Request, projectID, clipID string) {
	p, ok := s.projects.Get(projectID)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	clip, ok := p.ClipByID(clipID)
	if !ok {
		writeErr(w, http.StatusNotFound, "clip not found", "not_found")
		return
	}
	if strings.TrimSpace(clip.Text) == "" {
		writeErr(w, http.StatusBadRequest, "clip has no source text to align", "")
		return
	}
	audioPath, _, ok := s.jobs.AudioPath(clip.SourceJobID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "source audio not available (job may have expired)", "not_found")
		return
	}
	words, err := s.aligner.Align(r.Context(), audioPath, clip.Text)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "alignment failed: "+err.Error(), "server_error")
		return
	}
	if err := s.projects.SetAlignment(projectID, clipID, words); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"words": words})
}

func (s *Server) alignJob(w http.ResponseWriter, r *http.Request, jobID string) {
	j, ok := s.jobs.Get(jobID)
	if !ok {
		writeErr(w, http.StatusNotFound, "job not found", "not_found")
		return
	}
	if j.State != job.StateComplete {
		writeErr(w, http.StatusBadRequest, "job is not complete", "")
		return
	}
	audioPath, _, ok := s.jobs.AudioPath(jobID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "audio not available", "not_found")
		return
	}
	if strings.TrimSpace(j.Input) == "" {
		writeErr(w, http.StatusBadRequest, "job has no input text to align", "")
		return
	}
	words, err := s.aligner.Align(r.Context(), audioPath, spokenOf(j))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "alignment failed: "+err.Error(), "server_error")
		return
	}
	if err := s.aligner.CacheJob(jobID, words); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"words": words})
}
