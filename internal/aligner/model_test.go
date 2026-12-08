package aligner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestRemoteAlignNamesTheEngine(t *testing.T) {
	for _, model := range []string{"my-aligner", ""} {
		var got map[string]any
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode request: %v", err)
			}
			_, _ = w.Write([]byte(`{"words":[]}`))
		}))
		dir := t.TempDir()
		wavPath := filepath.Join(dir, "test.wav")
		writeTestWav(t, wavPath, 24000, 1.0)
		a, err := New(ts.URL, dir)
		if err != nil {
			t.Fatal(err)
		}
		a.Model = model
		if _, err := a.Align(context.Background(), wavPath, "hello world"); err != nil {
			t.Fatal(err)
		}
		ts.Close()
		value, present := got["model"]
		if model == "" && present {
			t.Errorf("no engine configured, but the request names %v", value)
		}
		if model != "" && value != model {
			t.Errorf("request model = %v, want %q", value, model)
		}
	}
}
