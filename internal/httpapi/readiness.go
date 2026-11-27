package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
)

const (
	nodeOK           = "ok"
	nodeUnreachable  = "unreachable"
	nodeUnconfigured = "unconfigured"

	reportFromNode    = "reported" // the node said what it can do
	reportFromEngines = "derived"  // an older node: worked out from its engine list
	reportUnknown     = "unknown"

	stateUnknown       = "unknown"
	stateNotRegistered = "not_registered"
)

var speechCapabilities = []provider.Capability{{ID: "preset", Mode: "kokoro"}, {ID: "clone", Mode: "base"}, {ID: "design", Mode: "voicedesign"}}

type readinessView struct {
	provider.Readiness
	Provider   string `json:"provider"`
	Node       string `json:"node"`
	NodeURL    string `json:"node_url,omitempty"`
	NodeState  string `json:"node_state"`
	Report     string `json:"report"`
	Detail     string `json:"detail,omitempty"`
	ManageURL  string `json:"manage_url,omitempty"`
	WordTiming string `json:"word_timing"` // aligned, or estimated when no aligner is configured
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.readiness(r.Context()))
}

func (s *Server) readiness(ctx context.Context) readinessView {
	cfg := s.cfg()
	out := readinessView{Provider: s.provider.Name(), Node: cfg.DefaultNode, ManageURL: s.manageEnginesURL(), WordTiming: "aligned"}
	if s.aligner == nil || s.aligner.IsMock() {
		out.WordTiming = "estimated"
	}
	n, ok := cfg.Node(cfg.DefaultNode)
	if s.provider.Name() == "mock" {
		out.NodeState, out.Report = nodeOK, reportFromNode
		out.Readiness = allCapabilities("ready", true, "")
		return out
	}
	if !ok || n.URL == "" {
		out.NodeState, out.Report = nodeUnconfigured, reportUnknown
		out.Readiness = allCapabilities(stateUnknown, false, provider.CodeNodeUnconfigured)
		return out
	}
	out.NodeURL = n.URL
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	h, err := s.provider.Health(cctx, n.Name)
	if err != nil || h.Status == "unreachable" || h.Status == "bad-response" {
		out.NodeState, out.Report, out.Detail = nodeUnreachable, reportUnknown, h.Detail
		if err != nil {
			out.Detail = err.Error()
		}
		out.Readiness = allCapabilities(stateUnknown, false, provider.CodeNodeUnreachable)
		return out
	}
	out.NodeState = nodeOK

	if rep, isRep := s.provider.(provider.ReadinessReporter); isRep {
		report, has, err := rep.Readiness(cctx, n.Name)
		if err != nil {
			var ne *provider.NodeError
			code := provider.CodeNodeError
			if errors.As(err, &ne) {
				code = ne.Code
			}
			out.Report, out.Detail = reportUnknown, err.Error()
			out.Readiness = allCapabilities(stateUnknown, false, code)
			return out
		}
		if has && report.Daemon != "unsupported" {
			out.Report, out.Readiness = reportFromNode, report
			return out
		}
	}

	engines, listed := s.engineChoices(cctx)
	if !listed {
		out.Report = reportUnknown
		out.Readiness = allCapabilities(stateUnknown, true, "")
		return out
	}
	out.Report, out.Readiness = reportFromEngines, fromEngines(engines)
	return out
}

func allCapabilities(state string, usable bool, code string) provider.Readiness {
	r := provider.Readiness{Ready: usable, Usable: usable, Code: code}
	for _, c := range speechCapabilities {
		c.State, c.Usable, c.Code = state, usable, code
		r.Capabilities = append(r.Capabilities, c)
	}
	return r
}

func fromEngines(engines []provider.Engine) provider.Readiness {
	r := provider.Readiness{Ready: true}
	for _, c := range speechCapabilities {
		c.State, c.Code = stateNotRegistered, "speech_not_registered"
		for _, e := range engines {
			if e.Mode == c.Mode && e.Enabled && !e.Stopped {
				c.State, c.Code, c.Usable, c.Engine = stateUnknown, "", true, e.Name
				break
			}
		}
		r.Ready = r.Ready && c.Usable
		r.Usable = r.Usable || c.Usable
		r.Capabilities = append(r.Capabilities, c)
	}
	return r
}
