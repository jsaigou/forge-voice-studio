package qwen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/style"
)

func age(x float64) *float64 { return &x }

func TestGenerateSendsStyleOnlyWhenThereIsSome(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bodies = append(bodies, m)
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer srv.Close()
	c := clientFor(srv.URL)
	if _, err := c.Generate(context.Background(), "n", provider.GenerateRequest{Input: "x <sad>y</sad>", Voice: "ann"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Generate(context.Background(), "n", provider.GenerateRequest{Input: "x", Voice: "ann", Style: &style.Defaults{Age: age(1), Rate: age(15)}, Spoken: "never sent"}); err != nil {
		t.Fatal(err)
	}
	if _, has := bodies[0]["style"]; has {
		t.Errorf("no style to send, and an older node must not be given the field: %v", bodies[0])
	}
	st, _ := bodies[1]["style"].(map[string]any)
	if st["age"] != 1.0 || st["rate"] != 15.0 {
		t.Errorf("style %v", bodies[1]["style"])
	}
	if bodies[0]["input"] != "x <sad>y</sad>" {
		t.Errorf("the node owns the grammar: the tags are sent as typed, got %v", bodies[0]["input"])
	}
	if _, has := bodies[1]["spoken"]; has {
		t.Errorf("Spoken is for this server's aligner, not for the node: %v", bodies[1])
	}
}

func TestStyleCallsTreatNotFoundAsNoSupport(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := clientFor(srv.URL)
	if data, ok, err := c.StyleVocabulary(context.Background(), "n"); ok || err != nil || data != nil {
		t.Errorf("vocabulary on an older node: %q %v %v", data, ok, err)
	}
	if _, ok, err := c.StyleParse(context.Background(), "n", "x", nil); ok || err != nil {
		t.Errorf("parse on an older node: %v %v", ok, err)
	}
}

func TestStyleCallsPassTheNodesAnswerThrough(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/style/vocabulary":
			w.Write([]byte(`{"version":1,"tags":[]}`))
		case "/v1/style/parse":
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Write([]byte(`{"spoken":"x"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := clientFor(srv.URL)
	if data, ok, err := c.StyleVocabulary(context.Background(), "n"); !ok || err != nil || string(data) != `{"version":1,"tags":[]}` {
		t.Errorf("vocabulary: %q %v %v", data, ok, err)
	}
	data, ok, err := c.StyleParse(context.Background(), "n", "a <sad>b</sad>", &style.Defaults{Age: age(1)})
	if !ok || err != nil || string(data) != `{"spoken":"x"}` {
		t.Errorf("parse: %q %v %v", data, ok, err)
	}
	if gotBody["text"] != "a <sad>b</sad>" || gotBody["style"].(map[string]any)["age"] != 1.0 {
		t.Errorf("the node was sent %v", gotBody)
	}
}

func TestStyleCallsReportARealFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) }))
	defer srv.Close()
	if _, ok, err := clientFor(srv.URL).StyleParse(context.Background(), "n", "x", nil); ok || err == nil {
		t.Errorf("a 500 is an error, not 'no support': %v %v", ok, err)
	}
}
