package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func (s *Server) handleJobEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming not supported", "server_error")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	seen := map[string]string{}
	for _, j := range s.jobs.List(200) {
		seen[j.ID] = string(j.State)
		b, _ := json.Marshal(j)
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	flusher.Flush()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			for _, j := range s.jobs.List(200) {
				prev, exists := seen[j.ID]
				if !exists || prev != string(j.State) {
					seen[j.ID] = string(j.State)
					b, _ := json.Marshal(j)
					fmt.Fprintf(w, "data: %s\n\n", b)
				}
			}
			flusher.Flush()
		}
	}
}
