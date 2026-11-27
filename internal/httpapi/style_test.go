package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/provider/mock"
	"github.com/jsaigou/forge-voice-studio/internal/style"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

var tagRE = regexp.MustCompile(`</?[a-z]+(:[+-]?[0-9.]+)?>`)

// styleNode is a provider that behaves like a node with style support: it records what it was asked and parses tags with a regular expression.
type styleNode struct {
	*mock.Provider
	mu       sync.Mutex
	gens     []provider.GenerateRequest
	parsed   []style.Defaults
	parseOK  bool
	parseErr error
}

func (n *styleNode) Generate(ctx context.Context, node string, req provider.GenerateRequest) ([]byte, error) {
	n.mu.Lock()
	n.gens = append(n.gens, req)
	n.mu.Unlock()
	return n.Provider.Generate(ctx, node, req)
}
func (n *styleNode) lastGen() provider.GenerateRequest {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.gens[len(n.gens)-1]
}
func (n *styleNode) StyleVocabulary(context.Context, string) (json.RawMessage, bool, error) {
	if !n.parseOK {
		return nil, false, nil
	}
	return json.RawMessage(`{"version":1,"tags":[{"name":"happy","group":"emotion"}]}`), true, nil
}
func (n *styleNode) StyleParse(_ context.Context, _ string, text string, d *style.Defaults) (json.RawMessage, bool, error) {
	if !n.parseOK {
		return nil, false, nil
	}
	if n.parseErr != nil {
		return nil, false, n.parseErr
	}
	n.mu.Lock()
	if d != nil {
		n.parsed = append(n.parsed, *d)
	}
	n.mu.Unlock()
	spoken := tagRE.ReplaceAllString(text, "")
	b, _ := json.Marshal(map[string]any{"spoken": spoken, "has_tags": spoken != text, "uses": []any{}})
	return b, true, nil
}

// plainNode is an older node: only the methods of provider.Provider are promoted, so it has no style interface at all.
type plainNode struct{ provider.Provider }

func newStyleServer(t *testing.T, p provider.Provider) *Server {
	t.Helper()
	dir := t.TempDir()
	reg, err := voice.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	jq, err := job.NewQueue(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	st, err := style.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DataDir: dir, Provider: "mock", DefaultNode: "n1", Nodes: []config.Node{{Name: "n1", URL: "http://example.invalid"}}}
	s := &Server{live: config.NewLive(cfg), registry: reg, provider: p, jobs: jq, styleStore: st}
	if err := reg.Add(voice.Entry{ID: "ann", Name: "Ann", Type: voice.TypeClone, Language: "English", Clone: &voice.Clone{RefAudio: "ann.wav"}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func do(h http.HandlerFunc, method, path string, body any, pathValues ...string) *httptest.ResponseRecorder {
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	for i := 0; i+1 < len(pathValues); i += 2 {
		req.SetPathValue(pathValues[i], pathValues[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func f(x float64) *float64 { return &x }

func waitJob(t *testing.T, s *Server, id string) job.Job {
	t.Helper()
	for i := 0; i < 200; i++ {
		if j, ok := s.jobs.Get(id); ok && (j.State == job.StateComplete || j.State == job.StateFailed) {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the job did not finish")
	return job.Job{}
}

func TestGenerateCarriesTheMergedStyleAndTheSpokenText(t *testing.T) {
	n := &styleNode{Provider: mock.New(), parseOK: true}
	s := newStyleServer(t, n)
	if err := s.styleStore.Put(&style.Defaults{Age: f(0.5), Mult: map[string]float64{"angry": 0.5}, Rate: f(14)}); err != nil {
		t.Fatal(err)
	}
	if err := s.registry.SetStyle("ann", &style.Defaults{Age: f(-1), Base: []style.BaseTag{{Tag: "serene", Strength: 1}}}); err != nil {
		t.Fatal(err)
	}
	w := do(s.handleGenerate, "POST", "/api/generate", map[string]any{"input": "I am <sad>so sorry</sad> today.", "voice": "ann", "response_format": "wav", "tier": "premium"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	j := waitJob(t, s, out.JobID)
	if j.Input != "I am <sad>so sorry</sad> today." || j.Spoken != "I am so sorry today." {
		t.Errorf("the job keeps the text as typed and the words as spoken: %q / %q", j.Input, j.Spoken)
	}
	got := n.lastGen()
	if got.Input != "I am <sad>so sorry</sad> today." {
		t.Errorf("the node must be sent the tags (it owns the grammar): %q", got.Input)
	}
	if got.Style == nil || *got.Style.Age != -1 || *got.Style.Rate != 14 || got.Style.Mult["angry"] != 0.5 || len(got.Style.Base) != 1 {
		t.Errorf("merged style %+v: the voice's age must beat the global one and the rest must carry through", got.Style)
	}
	if spokenOf(j) != "I am so sorry today." {
		t.Errorf("spokenOf = %q", spokenOf(j))
	}
	gj := do(s.handleGetJob, "GET", "/x", nil, "id", out.JobID)
	var view struct {
		Spoken string `json:"spoken"`
	}
	json.Unmarshal(gj.Body.Bytes(), &view)
	if view.Spoken != "I am so sorry today." {
		t.Errorf("the job view must show the spoken words: %s", gj.Body.String())
	}
}

func TestGenerateWithoutTagsOrSettingsSendsNoStyle(t *testing.T) {
	n := &styleNode{Provider: mock.New(), parseOK: true}
	s := newStyleServer(t, n)
	w := do(s.handleGenerate, "POST", "/api/generate", map[string]any{"input": "a < b is plain text.", "voice": "ann", "response_format": "wav", "tier": "premium"})
	var out struct {
		JobID string `json:"job_id"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	j := waitJob(t, s, out.JobID)
	if j.Spoken != "" || n.lastGen().Style != nil {
		t.Errorf("spoken %q style %+v: nothing was asked for", j.Spoken, n.lastGen().Style)
	}
}

// An older node cannot parse tags: the text is left exactly alone and the job carries no spoken text.
func TestAnOlderNodeLeavesTaggedTextAlone(t *testing.T) {
	s := newStyleServer(t, &plainNode{Provider: mock.New()})
	w := do(s.handleGenerate, "POST", "/api/generate", map[string]any{"input": "I am <sad>sorry</sad>.", "voice": "ann", "response_format": "wav", "tier": "premium"})
	var out struct {
		JobID string `json:"job_id"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if j := waitJob(t, s, out.JobID); j.Spoken != "" || j.Input != "I am <sad>sorry</sad>." {
		t.Errorf("%+v", j)
	}
	for name, h := range map[string]http.HandlerFunc{"vocabulary": s.handleStyleVocabulary, "parse": s.handleStyleParse} {
		if w := do(h, "POST", "/api/style/x", map[string]any{"text": "x"}); w.Code != http.StatusNotImplemented || !strings.Contains(w.Body.String(), "style_unsupported") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestVoiceStyleRoundTripAndValidation(t *testing.T) {
	s := newStyleServer(t, &styleNode{Provider: mock.New(), parseOK: true})
	if w := do(s.handleVoiceStylePut, "PUT", "/x", map[string]any{"style": map[string]any{"age": 1.0, "rate": 15}}, "id", "ann"); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	w := do(s.handleVoiceStyleGet, "GET", "/x", nil, "id", "ann")
	var got struct {
		Style *style.Defaults `json:"style"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if got.Style == nil || *got.Style.Age != 1 || *got.Style.Rate != 15 {
		t.Errorf("get: %s", w.Body.String())
	}
	for name, body := range map[string]any{"age out of range": map[string]any{"style": map[string]any{"age": 9}}, "rate out of range": map[string]any{"style": map[string]any{"rate": 1}}, "bad tag": map[string]any{"style": map[string]any{"mult": map[string]any{"Bad Name": 1}}}} {
		if w := do(s.handleVoiceStylePut, "PUT", "/x", body, "id", "ann"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := do(s.handleVoiceStylePut, "PUT", "/x", map[string]any{"style": nil}, "id", "ann"); w.Code != 200 {
		t.Fatal("clear")
	}
	if e, _ := s.registry.Get("ann"); e.Style != nil {
		t.Errorf("clearing must remove the style: %+v", e.Style)
	}
	if w := do(s.handleVoiceStylePut, "PUT", "/x", map[string]any{"style": map[string]any{"age": 1}}, "id", "nobody"); w.Code != http.StatusNotFound {
		t.Errorf("unknown voice: %d", w.Code)
	}
}

func TestGlobalDefaultsRoundTrip(t *testing.T) {
	s := newStyleServer(t, &styleNode{Provider: mock.New(), parseOK: true})
	if w := do(s.handleStyleDefaultsPut, "PUT", "/x", map[string]any{"defaults": map[string]any{"mult": map[string]any{"angry": 0.4}, "base": []any{}}}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if g := s.styleStore.Get(); g == nil || g.Mult["angry"] != 0.4 {
		t.Errorf("%+v", g)
	}
	if w := do(s.handleStyleDefaultsPut, "PUT", "/x", map[string]any{"defaults": map[string]any{"age": 99}}); w.Code != http.StatusBadRequest {
		t.Errorf("invalid defaults: %d", w.Code)
	}
}

// The parse proxy asks the node with the defaults of the voice (global under voice), or with the editor's unsaved settings merged over the global ones.
func TestParseProxyUsesTheRightDefaults(t *testing.T) {
	n := &styleNode{Provider: mock.New(), parseOK: true}
	s := newStyleServer(t, n)
	s.styleStore.Put(&style.Defaults{Rate: f(14)})
	s.registry.SetStyle("ann", &style.Defaults{Age: f(1)})
	do(s.handleStyleParse, "POST", "/x", map[string]any{"text": "hi <sad>x</sad>", "voice": "ann"})
	if p := n.parsed[len(n.parsed)-1]; p.Age == nil || *p.Age != 1 || p.Rate == nil || *p.Rate != 14 {
		t.Errorf("a voice's parse: %+v", p)
	}
	do(s.handleStyleParse, "POST", "/x", map[string]any{"text": "x", "voice": "ann", "style": map[string]any{"age": -1}})
	if p := n.parsed[len(n.parsed)-1]; *p.Age != -1 || *p.Rate != 14 {
		t.Errorf("the editor's unsaved settings must be merged over the global ones: %+v", p)
	}
}

func TestPreviewUsesTheEditorsSettingsAndReturnsAWav(t *testing.T) {
	n := &styleNode{Provider: mock.New(), parseOK: true}
	s := newStyleServer(t, n)
	s.styleStore.Put(&style.Defaults{Rate: f(14)})
	w := do(s.handleStylePreview, "POST", "/x", map[string]any{"voice": "ann", "style": map[string]any{"age": 1.5}})
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || !bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")) {
		t.Fatalf("%d %s %q", w.Code, w.Header().Get("Content-Type"), w.Body.Bytes()[:4])
	}
	g := n.lastGen().Style
	if g == nil || *g.Age != 1.5 || *g.Rate != 14 {
		t.Errorf("preview style %+v", g)
	}
	if w := do(s.handleStylePreview, "POST", "/x", map[string]any{"voice": "ann", "style": map[string]any{"age": 40}}); w.Code != http.StatusBadRequest {
		t.Errorf("an invalid preview was accepted: %d", w.Code)
	}
}
