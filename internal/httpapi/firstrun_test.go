package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/aligner"
	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/project"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/provider/qwen"
	"github.com/jsaigou/forge-voice-studio/internal/render"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

type fakeNode struct {
	mu       sync.Mutex
	token    string
	imported []string
	tokens   []string
	ready    string // body of /v1/readiness; "" = the route does not exist
	speaks   bool
	failFor  string
	presets  []string
	said     []string
}

func (f *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := r.Header.Get("X-Forge-Internal-Token"); t != "" {
		f.tokens = append(f.tokens, t)
	}
	switch r.URL.Path {
	case "/health":
		_, _ = io.WriteString(w, `{"status":"ok","model_ready":true}`)
	case "/v1/readiness":
		if f.ready == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, f.ready)
	case "/v1/engines":
		_, _ = io.WriteString(w, `{"engines":[{"name":"z","mode":"base","enabled":true}]}`)
	case "/v1/voices":
		list := []string{}
		for _, id := range f.presets {
			list = append(list, `{"id":"`+id+`","name":"`+id+`","tier":"fast","builtin":true}`)
		}
		for _, id := range f.imported {
			list = append(list, `{"id":"`+id+`","name":"`+id+`","type":"design","tier":"premium"}`)
		}
		_, _ = io.WriteString(w, `{"voices":[`+strings.Join(list, ",")+`]}`)
	case "/v1/voices/import":
		if r.Header.Get("X-Forge-Internal-Token") != f.token {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseMultipartForm(1 << 20)
		f.imported = append(f.imported, r.FormValue("id"))
		w.WriteHeader(http.StatusCreated)
	case "/v1/audio/speech":
		if f.speaks {
			var req struct{ Input, Voice, Language string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Voice != f.failFor {
				f.said = append(f.said, req.Voice+"|"+req.Language+"|"+req.Input)
				_, _ = io.WriteString(w, "RIFF:"+req.Input)
				return
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":"speech_no_engine","message":"no speech engine for voicedesign"}}`)
	default:
		http.NotFound(w, r)
	}
}

func newApp(t *testing.T, cfg config.Config) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	cfg.DataDir = dir
	live := config.NewLive(cfg)
	reg, err := voice.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := qwen.New(live)
	jq, err := job.NewQueue(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := project.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	al, err := aligner.New("", dir)
	if err != nil {
		t.Fatal(err)
	}
	s := New(live, reg, p, jq, ps, al, render.NewProcessor(dir))
	t.Cleanup(func() { jobsDone(t, s) })
	return s, s.Handler()
}

func jobsDone(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		for _, j := range s.jobs.List(200) {
			busy = busy || j.State == job.StateQueued || j.State == job.StateRunning
		}
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func call(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func capability(t *testing.T, out map[string]any, id string) map[string]any {
	t.Helper()
	for _, c := range out["capabilities"].([]any) {
		if m := c.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no capability %s in %v", id, out)
	return nil
}

func oneNode(url, token string) config.Config {
	return config.Config{Provider: "qwen", DefaultNode: "n", Nodes: []config.Node{{Name: "n", URL: url, Token: token}}}
}

func TestReadinessNeverClaimsMoreThanTheNodeCanDo(t *testing.T) {
	_, h := newApp(t, config.Config{Provider: "qwen"})
	if _, out := call(t, h, "GET", "/api/readiness", "", nil); out["node_state"] != "unconfigured" || out["usable"] != false || out["word_timing"] != "estimated" {
		t.Fatalf("no node: %v", out)
	}
	if _, out := call(t, h, "GET", "/api/config", "", nil); out["configured"] != false {
		t.Fatalf("first run must open Setup: %v", out)
	}

	_, h = newApp(t, oneNode("http://127.0.0.1:1", ""))
	if _, out := call(t, h, "GET", "/api/readiness", "", nil); out["node_state"] != "unreachable" || out["usable"] != false || capability(t, out, "clone")["code"] != "node_unreachable" {
		t.Fatalf("dead node: %v", out)
	}

	node := &fakeNode{ready: `{"ready":false,"usable":false,"daemon":"ok","capabilities":[{"id":"preset","mode":"kokoro","state":"not_registered","usable":false,"code":"speech_not_registered"}]}`}
	srv := httptest.NewServer(node)
	defer srv.Close()
	_, h = newApp(t, oneNode(srv.URL, ""))
	if _, out := call(t, h, "GET", "/api/readiness", "", nil); out["report"] != "reported" || out["usable"] != false || capability(t, out, "preset")["state"] != "not_registered" {
		t.Fatalf("reported: %v", out)
	}

	node.ready = ""
	_, out := call(t, h, "GET", "/api/readiness", "", nil)
	if out["report"] != "derived" || capability(t, out, "clone")["state"] != "unknown" || capability(t, out, "clone")["usable"] != true ||
		capability(t, out, "design")["usable"] != false {
		t.Fatalf("derived: %v", out)
	}
}

func TestAWrongTokenIsSaidAndAFailedSampleCarriesItsCode(t *testing.T) {
	node := &fakeNode{token: "right"}
	srv := httptest.NewServer(node)
	defer srv.Close()
	s, h := newApp(t, oneNode(srv.URL, "wrong"))
	code, out := call(t, h, "POST", "/api/voices", `{"id":"ann","name":"Ann","instruct":"calm"}`, nil)
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if res := out["deploy"].(map[string]any)["n"].(map[string]any); res["ok"] != false || res["code"] != "node_token_refused" {
		t.Fatalf("deploy: %v", res)
	}
	jobsDone(t, s)
	_, j := call(t, h, "GET", "/api/jobs/"+out["sample_job_id"].(string), "", nil)
	if j["state"] != "failed" || j["error_code"] != "speech_no_engine" {
		t.Fatalf("sample job: %v", j)
	}
	_, list := call(t, h, "GET", "/api/voices", "", nil)
	if v := list["voices"].([]any)[0].(map[string]any); v["deploy_state"] != "pending" || v["deploy_code"] != "node_token_refused" {
		t.Fatalf("voice: %v", v)
	}
	s.retryPending("n")
	if len(node.imported) != 0 {
		t.Fatalf("retried a refused voice: %v", node.imported)
	}
}

func TestAVoiceSavedWhileTheNodeIsAwayIsSentWhenItReturns(t *testing.T) {
	s, h := newApp(t, oneNode("http://127.0.0.1:1", "right"))
	if code, out := call(t, h, "POST", "/api/voices", `{"id":"ann","name":"Ann","instruct":"calm"}`, nil); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if e, _ := s.registry.Get("ann"); e.Pending["n"] != "node_unreachable" {
		t.Fatalf("pending: %+v", e)
	}
	jobsDone(t, s)
	node := &fakeNode{token: "right"}
	srv := httptest.NewServer(node)
	defer srv.Close()
	if _, err := s.live.Update(func(c *config.Config) error { c.Nodes[0].URL = srv.URL; return nil }); err != nil {
		t.Fatal(err)
	}
	s.retryPending("n")
	e, _ := s.registry.Get("ann")
	if len(e.Pending) != 0 || e.DeployedTo["n"] == 0 {
		t.Fatalf("after the node returned: %+v", e)
	}
	node.mu.Lock()
	defer node.mu.Unlock()
	if len(node.imported) != 1 {
		t.Fatalf("sent %v", node.imported)
	}
}

func TestSendToServerSendsAMissingVoice(t *testing.T) {
	node := &fakeNode{token: "right"}
	srv := httptest.NewServer(node)
	defer srv.Close()
	s, h := newApp(t, oneNode(srv.URL, "right"))
	if err := s.registry.Add(voice.Entry{ID: "old", Name: "Old", Type: voice.TypeDesign, Design: &voice.Design{Instruct: "x"}}); err != nil {
		t.Fatal(err)
	}
	_, list := call(t, h, "GET", "/api/voices", "", nil)
	if v := list["voices"].([]any)[0].(map[string]any); v["deploy_state"] != "missing" {
		t.Fatalf("voice: %v", v)
	}
	code, out := call(t, h, "POST", "/api/voices/old/deploy", "", nil)
	if code != 200 || out["deploy"].(map[string]any)["n"].(map[string]any)["ok"] != true || out["sample_job_id"] == nil {
		t.Fatalf("send: %d %v", code, out)
	}
	jobsDone(t, s)
	node.mu.Lock()
	node.token = "changed"
	node.mu.Unlock()
	call(t, h, "POST", "/api/voices/old/deploy", "", nil)
	_, list = call(t, h, "GET", "/api/voices", "", nil)
	if v := list["voices"].([]any)[0].(map[string]any); v["deploy_state"] != "stale" || v["deploy_code"] != "node_token_refused" {
		t.Fatalf("after a failed resend: %v", v)
	}
}

func TestSetupAppliesAtOnceAndNeverMovesATokenToANewAddress(t *testing.T) {
	first, second := &fakeNode{token: "secret"}, &fakeNode{token: "secret"}
	a, b := httptest.NewServer(first), httptest.NewServer(second)
	defer a.Close()
	defer b.Close()
	s, h := newApp(t, config.Config{Provider: "qwen"})

	put := func(body string) (int, map[string]any) { return call(t, h, "PUT", "/api/config", body, nil) }
	if code, out := put(`{"nodes":[{"name":"default","url":"` + a.URL + `","token":"secret"}]}`); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	if err := s.provider.Deploy(t.Context(), "default", mustSpec("one")); err != nil || len(first.imported) != 1 {
		t.Fatalf("a saved node must be used without a restart: %v %v", err, first.imported)
	}
	code, out := put(`{"nodes":[{"name":"default","url":"` + b.URL + `"}]}`)
	if code != 400 || out["error"].(map[string]any)["code"] != "token_required" {
		t.Fatalf("new address, no token: %d %v", code, out)
	}
	if err := s.provider.Deploy(t.Context(), "default", mustSpec("two")); err != nil || len(second.tokens) != 0 {
		t.Fatalf("the refused change must not apply: %v, tokens at the new address %v", err, second.tokens)
	}
	if code, _ := put(`{"nodes":[{"name":"default","url":"` + a.URL + `"}]}`); code != 200 {
		t.Fatalf("same address keeps the token: %d", code)
	}
	if code, _ := put(`{"nodes":[{"name":"default","url":"` + b.URL + `","clear_token":true}]}`); code != 200 {
		t.Fatalf("a node without a token: %d", code)
	}
	if n, _ := s.live.Node("default"); n.Token != "" {
		t.Fatalf("token kept: %+v", n)
	}
	for _, bad := range []string{`ftp://x`, `box:8082`, `http://user:pw@box`} {
		if code, _ := put(`{"nodes":[{"name":"default","url":"` + bad + `"}]}`); code != 400 {
			t.Errorf("%q accepted", bad)
		}
	}
	saved, err := config.Load(config.Options{DataDir: s.cfg().DataDir})
	if n, _ := saved.Node("default"); err != nil || n.URL != b.URL {
		t.Fatalf("after a restart: %v %+v", err, saved.Nodes)
	}
}

func TestOtherSitesAndOtherNamesAreRefused(t *testing.T) {
	cfg := config.Config{Provider: "qwen", AllowedHosts: []string{"studio.example.net"}}
	_, h := newApp(t, cfg)
	body := `{"nodes":[{"name":"default","url":"http://box:1"}]}`
	for _, tc := range []struct {
		name, method, path string
		hdr                map[string]string
		want               int
	}{
		{"program, no Origin", "PUT", "/api/config", nil, 200},
		{"own page", "PUT", "/api/config", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:8090"}, 200},
		{"own page over http", "PUT", "/api/config", map[string]string{"Origin": "http://127.0.0.1:8090"}, 200},
		{"another site", "PUT", "/api/config", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403},
		{"a sibling site", "POST", "/api/sync", map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{"another origin, old browser", "POST", "/api/sync", map[string]string{"Origin": "https://evil.example"}, 403},
		{"sandboxed page", "POST", "/api/sync", map[string]string{"Origin": "null"}, 403},
		{"rebound name", "GET", "/api/config", map[string]string{"Host": "evil.example:8090"}, 421},
		{"rebound name, static", "GET", "/", map[string]string{"Host": "evil.example"}, 421},
		{"listed name", "GET", "/api/config", map[string]string{"Host": "Studio.Example.NET"}, 200},
		{"localhost", "GET", "/api/config", map[string]string{"Host": "localhost:8090"}, 200},
		{"ipv6", "GET", "/api/config", map[string]string{"Host": "[::1]:8090"}, 200},
		{"health probe by any name", "GET", "/api/health", map[string]string{"Host": "voice-studio:8090"}, 200},
		{"reading from another site is the browser's to block", "GET", "/api/config", map[string]string{"Sec-Fetch-Site": "cross-site"}, 200},
	} {
		b := ""
		if tc.method == "PUT" {
			b = body
		}
		if code, out := call(t, h, tc.method, tc.path, b, tc.hdr); code != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, code, out, tc.want)
		}
	}
}

func mustSpec(id string) provider.DeploySpec {
	return provider.DeploySpec{ID: id, Name: id, Type: "design", Instruct: "x"}
}
