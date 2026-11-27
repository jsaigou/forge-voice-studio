package httpapi

import (
	"net/http"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	nodes := s.health.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"provider":     s.provider.Name(),
		"default_node": s.cfg().DefaultNode,
		"nodes":        nodes,
	})
}
