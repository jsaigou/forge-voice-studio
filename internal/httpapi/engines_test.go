package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/provider/mock"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

// recorder wraps the mock provider and remembers what was deployed, and can pretend to be an older node that offers no choice of engine.
type recorder struct {
	*mock.Provider
	mu       sync.Mutex
	deployed []provider.DeploySpec
	noChoice bool
}

func (r *recorder) Deploy(ctx context.Context, node string, spec provider.DeploySpec) error {
	r.mu.Lock()
	r.deployed = append(r.deployed, spec)
	r.mu.Unlock()
	return r.Provider.Deploy(ctx, node, spec)
}

func (r *recorder) ListEngines(ctx context.Context, node string) ([]provider.Engine, bool, error) {
	if r.noChoice {
		return nil, false, nil
	}
	return r.Provider.ListEngines(ctx, node)
}

func (r *recorder) last() provider.DeploySpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deployed[len(r.deployed)-1]
}

func newEngineTestServer(t *testing.T) (*Server, *recorder) {
	t.Helper()
	dir := t.TempDir()
	reg, err := voice.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{Provider: mock.New()}
	jq, err := job.NewQueue(dir, rec)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DataDir: dir, Provider: "mock", DefaultNode: "n1", Nodes: []config.Node{{Name: "n1", URL: "http://example.invalid"}}}
	return &Server{live: config.NewLive(cfg), registry: reg, provider: rec, jobs: jq}, rec
}

func postJSON(h http.HandlerFunc, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestDescribeVoiceCarriesItsEngineThroughDeployAndRename(t *testing.T) {
	s, rec := newEngineTestServer(t)
	w := postJSON(s.handleCreateVoice, "/api/voices", map[string]string{"id": "ann", "name": "Ann", "instruct": "calm voice", "engine": "mock-voicedesign"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	if got := rec.last().Engine; got != "mock-voicedesign" {
		t.Fatalf("deployed engine = %q", got)
	}
	if e, _ := s.registry.Get("ann"); e.Engine != "mock-voicedesign" {
		t.Fatalf("registry engine = %q", e.Engine)
	}

	// Rename is delete + redeploy: the engine must survive it.
	req := httptest.NewRequest(http.MethodPost, "/api/voices/ann/rename", bytes.NewReader([]byte(`{"id":"anna","name":"Anna"}`)))
	req.SetPathValue("id", "ann")
	rw := httptest.NewRecorder()
	s.handleRename(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rw.Code, rw.Body.String())
	}
	if got := rec.last(); got.ID != "anna" || got.Engine != "mock-voicedesign" {
		t.Fatalf("redeploy after rename = id %q engine %q", got.ID, got.Engine)
	}
	// The view the UI reads shows it.
	view := s.voiceToView(mustGet(t, s, "anna"))
	if view.Engine != "mock-voicedesign" {
		t.Fatalf("view engine = %q", view.Engine)
	}
}

func mustGet(t *testing.T, s *Server, id string) voice.Entry {
	t.Helper()
	e, ok := s.registry.Get(id)
	if !ok {
		t.Fatalf("voice %s missing", id)
	}
	return e
}

func TestVoiceWithoutAnEngineDeploysWithNone(t *testing.T) {
	s, rec := newEngineTestServer(t)
	if w := postJSON(s.handleCreateVoice, "/api/voices", map[string]string{"id": "bob", "name": "Bob", "instruct": "gruff"}); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	if got := rec.last().Engine; got != "" {
		t.Fatalf("engine = %q, want none (the node's default for its kind)", got)
	}
}

func TestEngineChoiceIsCheckedAgainstTheNode(t *testing.T) {
	s, _ := newEngineTestServer(t)
	for name, body := range map[string]map[string]string{
		"unknown engine":     {"id": "c1", "name": "C1", "instruct": "x", "engine": "no-such-engine"},
		"wrong kind (clone)": {"id": "c2", "name": "C2", "instruct": "x", "engine": "mock-base"},
		"bad name":           {"id": "c3", "name": "C3", "instruct": "x", "engine": "has space"},
	} {
		if w := postJSON(s.handleCreateVoice, "/api/voices", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, w.Code, w.Body.String())
		}
	}
	if len(s.registry.List()) != 0 {
		t.Fatal("a refused voice must not be stored")
	}
}

func TestOlderNodeWithoutEngineListAcceptsAWellFormedNameAndHidesTheChoice(t *testing.T) {
	s, rec := newEngineTestServer(t)
	rec.noChoice = true
	w := httptest.NewRecorder()
	s.handleEngines(w, httptest.NewRequest(http.MethodGet, "/api/engines", nil))
	var out struct {
		Available bool              `json:"available"`
		Engines   []provider.Engine `json:"engines"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || out.Available || len(out.Engines) != 0 {
		t.Fatalf("engines on an older node: %d %s", w.Code, w.Body.String())
	}
	if w := postJSON(s.handleCreateVoice, "/api/voices", map[string]string{"id": "d1", "name": "D1", "instruct": "x", "engine": "anything-valid"}); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
}

func TestEnginesListOffersOnlyUsableEnginesOfTheTwoKinds(t *testing.T) {
	s, _ := newEngineTestServer(t)
	w := httptest.NewRecorder()
	s.handleEngines(w, httptest.NewRequest(http.MethodGet, "/api/engines", nil))
	var out struct {
		Available bool              `json:"available"`
		Engines   []provider.Engine `json:"engines"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if !out.Available || len(out.Engines) != 2 {
		t.Fatalf("engines: %s", w.Body.String())
	}
}

func TestCloneVoiceEngineFieldIsRead(t *testing.T) {
	s, _ := newEngineTestServer(t)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("id", "cl")
	_ = mw.WriteField("name", "Cl")
	_ = mw.WriteField("engine", "mock-voicedesign") // a design engine cannot clone
	fw, _ := mw.CreateFormFile("audio", "a.wav")
	fw.Write([]byte("x"))
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/voices", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	s.handleCreateVoice(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("clone on a design engine: %d %s, want 400", w.Code, w.Body.String())
	}
}

func TestEngineStatusListsEveryEngineAndBuildsManageLink(t *testing.T) {
	s, _ := newEngineTestServer(t)
	setForgeURL(s, "https://ops.example.test/")
	rec := httptest.NewRecorder()
	s.handleEngineStatus(rec, httptest.NewRequest(http.MethodGet, "/api/engines/status", nil))
	var got struct {
		Available bool              `json:"available"`
		Engines   []provider.Engine `json:"engines"`
		ManageURL string            `json:"manage_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Available || len(got.Engines) == 0 {
		t.Fatalf("want engines, got %+v", got)
	}
	if got.ManageURL != "https://ops.example.test/#settings/voice" {
		t.Fatalf("manage_url = %q", got.ManageURL)
	}
}

func TestEngineStatusManageLinkOnlyForHTTPAddresses(t *testing.T) {
	s, _ := newEngineTestServer(t)
	for _, bad := range []string{"", "javascript:alert(1)", "ops.example.test", "ftp://x/y"} {
		setForgeURL(s, bad)
		if got := s.manageEnginesURL(); got != "" {
			t.Fatalf("forge_url %q gave %q", bad, got)
		}
	}
}

func TestEngineStatusWhenNodeOffersNoChoice(t *testing.T) {
	s, rec := newEngineTestServer(t)
	rec.noChoice = true
	w := httptest.NewRecorder()
	s.handleEngineStatus(w, httptest.NewRequest(http.MethodGet, "/api/engines/status", nil))
	var got struct {
		Available bool  `json:"available"`
		Engines   []any `json:"engines"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Available || got.Engines == nil || len(got.Engines) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestGenerateRejectsOutOfRangeSpeed(t *testing.T) {
	s, _ := newEngineTestServer(t)
	for _, bad := range []float64{0.2, 2.5, -1} {
		w := postJSON(s.handleGenerate, "/api/generate", map[string]any{"input": "hi", "voice": "af_heart", "speed": bad})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("speed %v: status %d, want 400", bad, w.Code)
		}
	}
	w := postJSON(s.handleGenerate, "/api/generate", map[string]any{"input": "hi", "voice": "af_heart", "speed": 1.5})
	if w.Code != http.StatusAccepted {
		t.Fatalf("valid speed: status %d: %s", w.Code, w.Body.String())
	}
}

func setForgeURL(s *Server, u string) {
	_, _ = s.live.Update(func(c *config.Config) error { c.ForgeURL = u; return nil })
}
