package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

// engineChoices asks the default node which speech engines it has. ok is false when the node offers no choice (an older forge-tts, fixed engines, an
// unreachable node, or a provider that cannot say): the Engine choice is then hidden, and a voice simply uses the node's default for its kind.
func (s *Server) engineChoices(ctx context.Context) (engines []provider.Engine, ok bool) {
	lister, isLister := s.provider.(provider.EngineLister)
	if !isLister || len(s.usableNodes()) == 0 {
		return nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	list, ok, err := lister.ListEngines(cctx, s.nodeOrDefault(""))
	if err != nil || !ok {
		return nil, false
	}
	return list, true
}

// checkEngine validates the engine chosen for a new voice and returns a message for the person, or "" when it is acceptable. A voice made by Describe
// needs a "voicedesign" engine and one made by Clone a "base" engine; a node that cannot list its engines accepts any well-formed name and the node
// reports a wrong one when the voice is played.
func (s *Server) checkEngine(ctx context.Context, engine, wantMode string) string {
	if engine == "" {
		return ""
	}
	if !voice.ValidEngineName(engine) {
		return "engine: 1 to 64 characters, no spaces"
	}
	list, ok := s.engineChoices(ctx)
	if !ok {
		return ""
	}
	for _, e := range list {
		if e.Name != engine {
			continue
		}
		if e.Mode != wantMode {
			return "engine '" + engine + "' cannot make this kind of voice (it is a '" + e.Mode + "' engine, this needs '" + wantMode + "')"
		}
		if !e.Enabled {
			return "engine '" + engine + "' is turned off"
		}
		return ""
	}
	return "unknown engine '" + engine + "'"
}

// handleEngines lists the engines a new voice can use, for the Engine choice in the Describe and Clone forms. Only enabled engines of the two kinds
// voice-studio makes voices for are offered; "available" is false when the node offers no choice, which hides the control.
func (s *Server) handleEngines(w http.ResponseWriter, r *http.Request) {
	list, ok := s.engineChoices(r.Context())
	out := []provider.Engine{}
	for _, e := range list {
		if e.Enabled && (e.Mode == "base" || e.Mode == "voicedesign") {
			out = append(out, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": ok, "engines": out})
}

// manageEnginesURL is the Forge page where engines are turned on and off (Settings, Voice & Speech). It is empty unless forge_url is set to an http(s)
// address, so the link is never built from anything else.
func (s *Server) manageEnginesURL() string {
	u, err := url.Parse(strings.TrimSpace(s.cfg().ForgeURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/") + "/#settings/voice"
}

// handleEngineStatus reports every engine the node has, whatever its kind and state, read-only, for the Setup overlay. Unlike /api/engines it is not
// filtered to the kinds a voice can be made with, because its job is to show what is running, not what can be chosen.
func (s *Server) handleEngineStatus(w http.ResponseWriter, r *http.Request) {
	list, ok := s.engineChoices(r.Context())
	if list == nil {
		list = []provider.Engine{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": ok, "engines": list, "manage_url": s.manageEnginesURL()})
}
