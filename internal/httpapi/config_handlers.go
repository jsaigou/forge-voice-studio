package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

type nodeConfigView struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Configured bool   `json:"configured"`
	TokenSet   bool   `json:"token_set"`
	FromEnv    bool   `json:"from_env"`
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg()
	nodes := make([]nodeConfigView, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodes = append(nodes, nodeConfigView{
			Name:       n.Name,
			URL:        n.URL,
			Configured: n.URL != "",
			TokenSet:   n.Token != "",
			FromEnv:    n.FromEnv,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":   cfg.IsConfigured(),
		"provider":     s.provider.Name(),
		"default_node": cfg.DefaultNode,
		"nodes":        nodes,
	})
}

type configError struct {
	status    int
	code, msg string
}

func (e *configError) Error() string { return e.msg }

type nodeChange struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nodes []nodeChange `json:"nodes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	if len(req.Nodes) == 0 {
		writeErr(w, http.StatusBadRequest, "at least one node is required", "")
		return
	}

	var path string
	cfg, err := s.live.Update(func(c *config.Config) error {
		for _, change := range req.Nodes {
			if err := applyNodeChange(c, change); err != nil {
				return err
			}
		}
		if n, ok := c.Node(c.DefaultNode); !ok || n.URL == "" {
			c.DefaultNode = strings.TrimSpace(req.Nodes[0].Name)
		}
		var err error
		path, err = config.Save(*c)
		return err
	})
	if err != nil {
		var ce *configError
		if errors.As(err, &ce) {
			writeErrCode(w, ce.status, ce.code, ce.msg)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	if s.health != nil {
		s.health.Kick()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"written":      path,
		"configured":   cfg.IsConfigured(),
		"default_node": cfg.DefaultNode,
	})
}

func applyNodeChange(c *config.Config, change nodeChange) error {
	name := strings.TrimSpace(change.Name)
	if !voice.ValidEngineName(name) {
		return &configError{http.StatusBadRequest, "node_name_invalid", "node name: 1 to 64 characters, no spaces"}
	}
	address := strings.TrimRight(strings.TrimSpace(change.URL), "/")
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return &configError{http.StatusBadRequest, "node_url_invalid", "the address must look like http://host:port"}
	}
	old, found := c.Node(name)
	if found && old.FromEnv {
		return &configError{http.StatusConflict, "node_from_env", "this node is set by the environment (VOICE_STUDIO_NODE_URL); change it there"}
	}
	next := config.Node{Name: name, URL: address, Token: change.Token}
	if found {
		next.Name, next.TimeoutS = old.Name, old.TimeoutS
	}
	switch {
	case change.ClearToken:
		next.Token = ""
	case next.Token == "" && found && old.Token != "":
		if address != old.URL {
			return &configError{http.StatusBadRequest, "token_required", "the address changed: enter the token again, or say that this node needs none"}
		}
		next.Token = old.Token
	}
	for i := range c.Nodes {
		if strings.EqualFold(c.Nodes[i].Name, name) {
			c.Nodes[i] = next
			return nil
		}
	}
	c.Nodes = append(c.Nodes, next)
	return nil
}
