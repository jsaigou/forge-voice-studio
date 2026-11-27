package mock

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"sync"

	"encoding/json"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/style"
	"regexp"
	"strings"
)

type Provider struct {
	mu       sync.Mutex
	deployed map[string]provider.RemoteVoice
}

func New() *Provider {
	return &Provider{deployed: map[string]provider.RemoteVoice{}}
}

func (p *Provider) Name() string { return "mock" }

func (p *Provider) Health(_ context.Context, _ string) (provider.HealthInfo, error) {
	return provider.HealthInfo{OK: true, ModelReady: true, Status: "ok"}, nil
}

func (p *Provider) Generate(_ context.Context, _ string, req provider.GenerateRequest) ([]byte, error) {
	dur := 1.5 + float64(len(req.Input))/40.0
	if dur > 8 {
		dur = 8
	}
	if dur < 0.6 {
		dur = 0.6
	}
	freq := 220.0
	if len(req.Voice) > 0 {
		freq = 180 + float64(req.Voice[0]%6)*40
	}
	return toneWav(24000, dur, freq), nil
}

func (p *Provider) Deploy(_ context.Context, _ string, spec provider.DeploySpec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deployed[spec.ID] = provider.RemoteVoice{
		ID:        spec.ID,
		Name:      spec.Name,
		Type:      spec.Type,
		HasSample: len(spec.Sample) > 0,
		Engine:    spec.Engine,
	}
	return nil
}

func (p *Provider) Delete(_ context.Context, _ string, voiceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.deployed, voiceID)
	return nil
}

func (p *Provider) ListRemote(_ context.Context, _ string) ([]provider.RemoteVoice, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]provider.RemoteVoice, 0, len(p.deployed))
	for _, v := range p.deployed {
		out = append(out, v)
	}
	return out, nil
}

func toneWav(sr int, dur, freq float64) []byte {
	n := int(dur * float64(sr))
	buf := make([]int16, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sr)
		env := 1.0
		fade := int(0.02 * float64(sr))
		if i < fade {
			env = float64(i) / float64(fade)
		} else if i > n-fade {
			env = float64(n-i) / float64(fade)
		}
		v := 0.25 * env * math.Sin(2*math.Pi*freq*t)
		buf[i] = int16(v * 32767)
	}
	var pcm bytes.Buffer
	_ = binary.Write(&pcm, binary.LittleEndian, buf)
	return wavFile(sr, pcm.Bytes())
}

func wavFile(sr int, pcm []byte) []byte {
	var w bytes.Buffer
	fmt.Fprintf(&w, "RIFF")
	binary.Write(&w, binary.LittleEndian, uint32(36+len(pcm)))
	fmt.Fprintf(&w, "WAVE")
	fmt.Fprintf(&w, "fmt ")
	binary.Write(&w, binary.LittleEndian, uint32(16))
	binary.Write(&w, binary.LittleEndian, uint16(1))
	binary.Write(&w, binary.LittleEndian, uint16(1))
	binary.Write(&w, binary.LittleEndian, uint32(sr))
	binary.Write(&w, binary.LittleEndian, uint32(sr*2))
	binary.Write(&w, binary.LittleEndian, uint16(2))
	binary.Write(&w, binary.LittleEndian, uint16(16))
	fmt.Fprintf(&w, "data")
	binary.Write(&w, binary.LittleEndian, uint32(len(pcm)))
	w.Write(pcm)
	return w.Bytes()
}

var _ provider.Provider = (*Provider)(nil)

// ListEngines offers one engine per kind, so the Engine choice can be exercised without a node.
func (p *Provider) ListEngines(_ context.Context, _ string) ([]provider.Engine, bool, error) {
	return []provider.Engine{
		{Name: "mock-base", Label: "Mock clone engine", Mode: "base", Enabled: true, State: "running"},
		{Name: "mock-voicedesign", Label: "Mock design engine", Mode: "voicedesign", Enabled: true, State: "idle"},
	}, true, nil
}

// StyleVocabulary and StyleParse let the style controls be developed against the mock: a small vocabulary and a parser that only strips tags.
func (p *Provider) StyleVocabulary(_ context.Context, _ string) (json.RawMessage, bool, error) {
	return json.RawMessage(`{"version":1,"tags":[
	 {"name":"happy","label":"Happy","group":"emotion","description":"Happy","scope":"span","default":3,"ceiling":4.5},
	 {"name":"sad","label":"Sad","group":"emotion","description":"Sad","scope":"span","default":3,"ceiling":6},
	 {"name":"whisper","label":"Whisper","group":"delivery","description":"Whisper","scope":"span","default":1.5,"ceiling":2},
	 {"name":"excited","label":"Excited","group":"style","description":"Excited","scope":"span","default":1,"ceiling":1.5,"provisional":true},
	 {"name":"age","label":"Age","group":"line","description":"Whole-line age","scope":"line","bipolar":true,"default":1,"ceiling":1.5}]}`), true, nil
}

var mockTag = regexp.MustCompile(`</?(happy|sad|whisper|excited|age)(:[+-]?[0-9.]+)?>`)

func (p *Provider) StyleParse(_ context.Context, _ string, text string, _ *style.Defaults) (json.RawMessage, bool, error) {
	spoken := mockTag.ReplaceAllString(text, "")
	uses := []map[string]any{}
	for _, m := range mockTag.FindAllStringSubmatch(text, -1) {
		if !strings.HasPrefix(m[0], "</") {
			uses = append(uses, map[string]any{"name": m[1], "tag": m[1], "strength": 1, "scope": "span", "start": 0, "end": 0})
		}
	}
	b, _ := json.Marshal(map[string]any{"spoken": spoken, "has_tags": spoken != text, "uses": uses, "warnings": []string{}})
	return b, true, nil
}
