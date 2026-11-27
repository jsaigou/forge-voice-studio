package httpapi

import (
	"net/http"
	"strings"

	"github.com/jsaigou/forge-voice-studio/internal/audio"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/project"
)

type projectView struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	CreatedAt  string         `json:"created_at"`
	ModifiedAt string         `json:"modified_at"`
	Clips      []project.Clip `json:"clips"`
	DurationMs int64          `json:"duration_ms"`
}

type projectSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  string `json:"created_at"`
	ModifiedAt string `json:"modified_at"`
	ClipCount  int    `json:"clip_count"`
	DurationMs int64  `json:"duration_ms"`
}

func (s *Server) projectToView(p project.Project) projectView {
	return projectView{
		ID:         p.ID,
		Name:       p.Name,
		CreatedAt:  p.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		ModifiedAt: p.ModifiedAt.Format("2006-01-02T15:04:05Z07:00"),
		Clips:      p.Clips,
		DurationMs: p.DurationMs(),
	}
}

func (s *Server) projectToSummary(p project.Project) projectSummary {
	return projectSummary{
		ID:         p.ID,
		Name:       p.Name,
		CreatedAt:  p.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		ModifiedAt: p.ModifiedAt.Format("2006-01-02T15:04:05Z07:00"),
		ClipCount:  len(p.Clips),
		DurationMs: p.DurationMs(),
	}
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects := s.projects.List()
	out := make([]projectSummary, 0, len(projects))
	for _, p := range projects {
		out = append(out, s.projectToSummary(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": out})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "'name' is required", "")
		return
	}
	p, err := s.projects.Create(name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusCreated, s.projectToView(p))
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.projects.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, s.projectToView(p))
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.projects.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	var req struct {
		Name  *string         `json:"name"`
		Clips *[]project.Clip `json:"clips"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "'name' must not be empty", "")
			return
		}
		if err := s.projects.Rename(id, name); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
			return
		}
	}
	if req.Clips != nil {
		if err := s.projects.SetClips(id, *req.Clips); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
			return
		}
	}
	p, _ = s.projects.Get(id)
	writeJSON(w, http.StatusOK, s.projectToView(p))
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.projects.Delete(id); err != nil {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAddClip(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	p, ok := s.projects.Get(projectID)
	if !ok {
		writeErr(w, http.StatusNotFound, "project not found", "not_found")
		return
	}
	var req struct {
		JobID      string `json:"job_id"`
		PositionMs *int64 `json:"position_ms"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	jobID := strings.TrimSpace(req.JobID)
	if jobID == "" {
		writeErr(w, http.StatusBadRequest, "'job_id' is required", "")
		return
	}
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
		writeErr(w, http.StatusBadRequest, "job audio not available", "not_found")
		return
	}
	dur, err := audio.Duration(audioPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read audio duration: "+err.Error(), "server_error")
		return
	}
	positionMs := int64(0)
	if req.PositionMs != nil {
		positionMs = *req.PositionMs
	} else {
		positionMs = p.DurationMs()
	}
	clip := project.Clip{
		SourceJobID:      jobID,
		Voice:            j.Voice,
		Text:             spokenOf(j),
		Format:           j.Format,
		SourceDurationMs: int64(dur * 1000),
		PositionMs:       positionMs,
		Volume:           1.0,
	}
	if words, ok := s.aligner.GetJobAlignment(jobID); ok {
		clip.Alignment = words
	}
	created, err := s.projects.AddClip(projectID, clip)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
