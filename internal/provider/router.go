package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/config"
)

type Router struct {
	cfg config.Config
	p   Provider
}

func NewRouter(cfg config.Config, p Provider) *Router {
	return &Router{cfg: cfg, p: p}
}

func (r *Router) Resolve(ctx context.Context, preferred string) (string, bool, error) {
	nodes := r.cfg.UsableNodes()
	if len(nodes) == 0 {
		return "", false, fmt.Errorf("no usable nodes configured")
	}

	if preferred != "" && preferred != "auto" {
		if n, ok := r.cfg.Node(preferred); ok && n.URL != "" {
			if r.nodeOK(ctx, n.Name) {
				return n.Name, false, nil
			}
			for _, alt := range nodes {
				if alt.Name == n.Name {
					continue
				}
				if r.nodeOK(ctx, alt.Name) {
					return alt.Name, true, nil
				}
			}
			return "", false, fmt.Errorf("preferred node %q is down and no fallback available", preferred)
		}
		for _, n := range nodes {
			if r.nodeOK(ctx, n.Name) {
				return n.Name, true, nil
			}
		}
		return "", false, fmt.Errorf("preferred node %q not found and no nodes available", preferred)
	}

	for _, n := range nodes {
		if r.nodeOK(ctx, n.Name) {
			return n.Name, false, nil
		}
	}
	return "", false, fmt.Errorf("no nodes available")
}

func (r *Router) nodeOK(ctx context.Context, name string) bool {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	h, err := r.p.Health(cctx, name)
	if err != nil {
		return false
	}
	return h.OK && h.ModelReady
}
