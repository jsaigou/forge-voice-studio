package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
)

type nodeHealthCache struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	ModelReady bool   `json:"model_ready"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
	Usable     bool   `json:"usable"`
	CheckedAt  int64  `json:"checked_at"`
}

type HealthChecker struct {
	provider provider.Provider
	live     *config.Live
	onUsable func(node string)
	kick     chan struct{}
	mu       sync.RWMutex
	cache    []nodeHealthCache
}

func NewHealthChecker(p provider.Provider, live *config.Live) *HealthChecker {
	hc := &HealthChecker{provider: p, live: live, kick: make(chan struct{}, 1), cache: []nodeHealthCache{}}
	for _, n := range live.Get().Nodes {
		hc.cache = append(hc.cache, nodeHealthCache{Name: n.Name, Status: "unknown"})
	}
	return hc
}

func (hc *HealthChecker) Start(interval time.Duration) {
	go func() {
		hc.check()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
			case <-hc.kick:
			}
			hc.check()
		}
	}()
}

func (hc *HealthChecker) Kick() {
	select {
	case hc.kick <- struct{}{}:
	default:
	}
}

func (hc *HealthChecker) check() {
	cfg := hc.live.Get()
	nodes := cfg.UsableNodes()
	results := make([]nodeHealthCache, 0, len(nodes))
	for _, n := range nodes {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		h, err := hc.provider.Health(ctx, n.Name)
		cancel()
		entry := nodeHealthCache{
			Name:       n.Name,
			OK:         h.OK,
			ModelReady: h.ModelReady,
			Status:     h.Status,
			Detail:     h.Detail,
			Usable:     h.OK && h.ModelReady,
			CheckedAt:  time.Now().Unix(),
		}
		if err != nil {
			entry.Status = "unreachable"
			entry.Detail = err.Error()
			entry.Usable = false
		}
		results = append(results, entry)
	}
	hc.mu.Lock()
	hc.cache = results
	hc.mu.Unlock()
	if hc.onUsable != nil {
		for _, r := range results {
			if r.Usable {
				go hc.onUsable(r.Name)
			}
		}
	}
}

func (hc *HealthChecker) Snapshot() []nodeHealthCache {
	hc.mu.RLock()
	defer hc.mu.RUnlock()
	out := make([]nodeHealthCache, len(hc.cache))
	copy(out, hc.cache)
	return out
}
