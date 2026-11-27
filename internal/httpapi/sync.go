package httpapi

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	result, err := s.syncFromRemotes()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type syncNodeResult struct {
	Node    string   `json:"node"`
	Added   []string `json:"added"`
	Skipped []string `json:"skipped"`
	Error   string   `json:"error,omitempty"`
}

type syncResponse struct {
	Nodes []syncNodeResult `json:"nodes"`
}

func (s *Server) syncFromRemotes() (*syncResponse, error) {
	nodes := s.usableNodes()
	resp := &syncResponse{Nodes: make([]syncNodeResult, 0, len(nodes))}
	for _, n := range nodes {
		nr := syncNodeResult{Node: n.Name, Added: []string{}, Skipped: []string{}}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		remotes, err := s.provider.ListRemote(ctx, n.Name)
		cancel()
		if err != nil {
			nr.Error = err.Error()
			resp.Nodes = append(resp.Nodes, nr)
			continue
		}
		for _, rv := range remotes {
			if rv.Builtin || voice.Reserved[rv.ID] {
				nr.Skipped = append(nr.Skipped, rv.ID)
				continue
			}
			if s.registry.Has(rv.ID) {
				nr.Skipped = append(nr.Skipped, rv.ID)
				continue
			}
			err := s.registry.ImportRemote(
				rv.ID, rv.Name, rv.Type, rv.Language,
				rv.Instruct, rv.RefText, rv.SampleText, rv.XVectorOnly, rv.Engine,
			)
			if err != nil {
				nr.Skipped = append(nr.Skipped, rv.ID)
				continue
			}
			_ = s.registry.SetDeployed(rv.ID, n.Name)
			nr.Added = append(nr.Added, rv.ID)
		}
		resp.Nodes = append(resp.Nodes, nr)
	}
	return resp, nil
}

func (s *Server) SyncOnStartup() {
	go func() {
		defer s.wakeShared()
		resp, err := s.syncFromRemotes()
		if err != nil {
			return
		}
		var total int
		for _, n := range resp.Nodes {
			total += len(n.Added)
		}
		if total > 0 {
			log.Printf("voice-studio: startup sync imported %d voice(s) from remote nodes", total)
		}
	}()
}
