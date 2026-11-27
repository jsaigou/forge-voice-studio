package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

type deployRes struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

func failedDeploy(err error) deployRes {
	res := deployRes{Error: err.Error(), Code: provider.CodeNodeError}
	var ne *provider.NodeError
	if errors.As(err, &ne) {
		res.Code = ne.Code
	}
	return res
}

func (s *Server) deploySpec(e voice.Entry, refWav []byte) (provider.DeploySpec, error) {
	spec := provider.DeploySpec{ID: e.ID, Name: e.Name, Type: string(e.Type), Language: e.Language, Engine: e.Engine}
	if e.Design != nil {
		spec.Instruct = e.Design.Instruct
	}
	if e.Clone != nil {
		spec.RefText = e.Clone.RefText
		spec.XVector = e.Clone.XVectorOnly
		if refWav == nil {
			b, err := os.ReadFile(s.registry.RefAudioPath(e.ID))
			if err != nil {
				return spec, errors.New("this voice's reference recording is not stored here, so it cannot be sent")
			}
			refWav = b
		}
		spec.RefAudio = refWav
	}
	if s.registry.SampleExists(e.ID) {
		if b, err := os.ReadFile(s.registry.SamplePath(e.ID)); err == nil {
			spec.Sample = b
		}
	}
	return spec, nil
}

func (s *Server) deployTo(ctx context.Context, node string, e voice.Entry, refWav []byte) deployRes {
	spec, err := s.deploySpec(e, refWav)
	if err == nil {
		err = s.provider.Deploy(ctx, node, spec)
	}
	if err != nil {
		res := failedDeploy(err)
		if rerr := s.registry.SetDeployFailed(e.ID, node, res.Code); rerr != nil {
			log.Printf("voice-studio: record failed deploy of %s: %v", e.ID, rerr)
		}
		return res
	}
	if rerr := s.registry.SetDeployed(e.ID, node); rerr != nil {
		log.Printf("voice-studio: record deploy of %s: %v", e.ID, rerr)
	}
	return deployRes{OK: true}
}

func (s *Server) deployAll(ctx context.Context, e voice.Entry, refWav []byte) map[string]deployRes {
	out := map[string]deployRes{}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, n := range s.usableNodes() {
		out[n.Name] = s.deployTo(cctx, n.Name, e, refWav)
	}
	return out
}

func (s *Server) handleDeployVoice(w http.ResponseWriter, r *http.Request) {
	e, ok := s.registry.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}
	if len(s.usableNodes()) == 0 {
		writeErrCode(w, http.StatusConflict, provider.CodeNodeUnconfigured, "no speech server is configured")
		return
	}
	deploy := s.deployAll(r.Context(), e, nil)
	out := map[string]any{"deploy": deploy}
	if res := deploy[s.cfg().DefaultNode]; res.OK && !s.voiceToView(e).HasSample {
		out["sample_job_id"] = s.enqueueSample(e)
	}
	writeJSON(w, http.StatusOK, out)
}

const retryEvery = time.Minute

func (s *Server) retryPending(node string) {
	s.retryMu.Lock()
	if time.Since(s.retried[node]) < retryEvery {
		s.retryMu.Unlock()
		return
	}
	var pending []voice.Entry
	for _, e := range s.registry.List() {
		if e.Pending[node] == provider.CodeNodeUnreachable {
			pending = append(pending, e)
		}
	}
	if len(pending) == 0 {
		s.retryMu.Unlock()
		return
	}
	if s.retried == nil {
		s.retried = map[string]time.Time{}
	}
	s.retried[node] = time.Now()
	s.retryMu.Unlock()

	for _, e := range pending {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		res := s.deployTo(ctx, node, e, nil)
		cancel()
		if !res.OK {
			log.Printf("voice-studio: retry deploy of %s to %s: %s", e.ID, node, res.Error)
			continue
		}
		log.Printf("voice-studio: sent %s to %s after it came back", e.ID, node)
		if node == s.cfg().DefaultNode && !s.voiceToView(e).HasSample {
			s.enqueueSample(e)
		}
	}
}
