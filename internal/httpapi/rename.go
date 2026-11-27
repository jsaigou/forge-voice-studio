package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	oldID := r.PathValue("id")
	if voice.Reserved[oldID] {
		writeErr(w, http.StatusBadRequest, "cannot rename a built-in voice", "")
		return
	}
	e, ok := s.registry.Get(oldID)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}
	var req struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	newID := strings.ToLower(strings.TrimSpace(req.ID))
	newName := strings.TrimSpace(req.Name)
	if newID == "" {
		newID = oldID
	}
	if newName == "" {
		newName = e.Name
	}
	if newID != oldID {
		if !voice.ValidateID(newID) {
			writeErr(w, http.StatusBadRequest, "new id must be lowercase alphanumeric with - or _, 1-32 chars, not reserved", "")
			return
		}
		if _, exists := s.registry.Get(newID); exists {
			writeErr(w, http.StatusConflict, "voice id '"+newID+"' already exists", "")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	oldCopies := map[string]deployRes{}
	if newID != oldID {
		for node := range e.DeployedTo {
			if err := s.provider.Delete(ctx, node, oldID); err != nil {
				oldCopies[node] = failedDeploy(err)
			}
		}
	}
	if err := s.registry.Rename(oldID, newID, newName); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	updated, _ := s.registry.Get(newID)
	writeJSON(w, http.StatusOK, map[string]any{
		"voice":      s.voiceToView(updated),
		"deploy":     s.deployAll(ctx, updated, nil),
		"old_copies": oldCopies,
	})
}
