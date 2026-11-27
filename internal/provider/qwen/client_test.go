package qwen

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
)

func clientFor(url string) *Client {
	c := New(config.NewLive(config.Config{DefaultNode: "n", Nodes: []config.Node{{Name: "n", URL: url, Token: "tok"}}}))
	c.firstWait = time.Millisecond
	return c
}

func TestDeploySendsTheEngineOnlyWhenOneIsSet(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		got = append(got, r.FormValue("engine"))
		if _, has := r.MultipartForm.Value["engine"]; !has {
			got[len(got)-1] = "<absent>"
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := clientFor(srv.URL)
	for _, eng := range []string{"qwen3-tts-voicedesign", ""} {
		if err := c.Deploy(context.Background(), "n", provider.DeploySpec{ID: "v", Name: "V", Type: "design", Instruct: "x", Engine: eng}); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != "qwen3-tts-voicedesign" || got[1] != "<absent>" {
		t.Fatalf("engine field per deploy = %v (an old node must see no new field when none is chosen)", got)
	}
}

func TestListEnginesNotFoundMeansNoChoice(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	engines, ok, err := clientFor(srv.URL).ListEngines(context.Background(), "n")
	if err != nil || ok || len(engines) != 0 {
		t.Fatalf("got %v %v %v, want no choice and no error", engines, ok, err)
	}
}

func TestListEnginesParsesTheNodeAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"engines":[{"name":"e1","label":"E1","mode":"base","enabled":true,"state":"running"}]}`))
	}))
	defer srv.Close()
	engines, ok, err := clientFor(srv.URL).ListEngines(context.Background(), "n")
	if err != nil || !ok || len(engines) != 1 || engines[0].Name != "e1" || engines[0].Mode != "base" {
		t.Fatalf("got %v %v %v", engines, ok, err)
	}
}

func TestGenerateDoesNotRetryAHardEngineError(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"speech_engine_disabled","message":"engine e1 is turned off"}}`))
	}))
	defer srv.Close()
	_, err := clientFor(srv.URL).Generate(context.Background(), "n", provider.GenerateRequest{Input: "x", Voice: "v"})
	if err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d, want one call and an error", err, calls)
	}
}

func TestGenerateSendsSpeedOnlyWhenItIsNotTheDefault(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bodies = append(bodies, m)
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer srv.Close()
	c := clientFor(srv.URL)
	for _, sp := range []float64{0, 1, 1.25} {
		if _, err := c.Generate(context.Background(), "n", provider.GenerateRequest{Input: "x", Voice: "af_heart", Speed: sp}); err != nil {
			t.Fatal(err)
		}
	}
	if _, has := bodies[0]["speed"]; has {
		t.Fatalf("speed 0 must not be sent to an older node: %v", bodies[0])
	}
	if _, has := bodies[1]["speed"]; has {
		t.Fatalf("speed 1 is the default and must not be sent: %v", bodies[1])
	}
	if bodies[2]["speed"] != 1.25 {
		t.Fatalf("speed = %v, want 1.25", bodies[2]["speed"])
	}
}

func TestGenerateGivesUpOnANodeThatStaysNotReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"model_not_ready","message":"not enough GPU memory"}}`))
	}))
	defer srv.Close()
	c := clientFor(srv.URL)
	c.notReadyFor = 20 * time.Millisecond
	_, err := c.Generate(context.Background(), "n", provider.GenerateRequest{Input: "x", Voice: "v"})
	var ne *provider.NodeError
	if !errors.As(err, &ne) || ne.Code != "model_not_ready" || ne.Message != "not enough GPU memory" {
		t.Fatalf("got %#v", err)
	}
}
