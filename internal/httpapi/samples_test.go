package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func sampleApp(t *testing.T) (*Server, http.Handler, *fakeNode) {
	t.Helper()
	node := &fakeNode{token: "tok", speaks: true, presets: []string{"af_beta", "jf_gamma"}}
	srv := httptest.NewServer(node)
	t.Cleanup(srv.Close)
	s, h := newApp(t, oneNode(srv.URL, "tok"))
	for _, e := range []voice.Entry{
		{ID: "zed", Name: "Zed", Type: voice.TypeDesign, Language: "English", Design: &voice.Design{Instruct: "x"}, SampleText: "Zed's own line."},
		{ID: "ann", Name: "Ann", Type: voice.TypeDesign, Language: "English", Design: &voice.Design{Instruct: "x"}, SampleText: "Ann's own line."},
	} {
		if err := s.registry.Add(e); err != nil {
			t.Fatal(err)
		}
		if err := s.registry.SaveSample(e.ID, []byte("OWN:"+e.ID)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { sharedDone(t, h) })
	return s, h, node
}

func sharedDone(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, out := call(t, h, "GET", "/api/samples/status", "", nil)
		if out["running"] == false || time.Now().After(deadline) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func audioOf(t *testing.T, h http.Handler, id string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "http://127.0.0.1:8090/api/voices/"+id+"/sample", nil))
	return rec.Body.String()
}

func voiceByID(t *testing.T, h http.Handler, id string) map[string]any {
	t.Helper()
	_, out := call(t, h, "GET", "/api/voices", "", nil)
	for _, v := range out["voices"].([]any) {
		if m := v.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no voice %s", id)
	return nil
}

func firstPreview(t *testing.T, h http.Handler, id string) string {
	t.Helper()
	return voiceByID(t, h, id)["previews"].([]any)[0].(map[string]any)["text"].(string)
}

func TestSameTextForEveryVoiceAndBackToTheirOwn(t *testing.T) {
	s, h, node := sampleApp(t)
	before := firstPreview(t, h, "af_beta")

	code, out := call(t, h, "POST", "/api/samples/preview", `{"mode":"same","text":"Shared words.","language":"English","include_preset":true}`, nil)
	if code != 200 || out["saved"] != float64(2) || out["preset"] != float64(2) {
		t.Fatalf("preview: %d %v", code, out)
	}
	if audioOf(t, h, "ann") != "OWN:ann" || len(node.said) != 0 {
		t.Fatal("a preview must change nothing")
	}
	if code, out := call(t, h, "PUT", "/api/samples/settings", `{"mode":"same","text":"Shared words.","language":"English","include_preset":true}`, nil); code != 200 {
		t.Fatalf("apply: %d %v", code, out)
	}
	if st := sharedDone(t, h); st["total"] != float64(2) || st["done"] != float64(2) {
		t.Fatalf("status: %v", st)
	}
	for _, id := range []string{"ann", "zed"} {
		if audioOf(t, h, id) != "RIFF:Shared words." || voiceByID(t, h, id)["sample_text"] != "Shared words." {
			t.Errorf("%s: %q %v", id, audioOf(t, h, id), voiceByID(t, h, id)["sample_text"])
		}
	}
	if firstPreview(t, h, "af_beta") != "Shared words." || firstPreview(t, h, "jf_gamma") != "Shared words." {
		t.Error("preset voices say the shared text")
	}

	if code, _ := call(t, h, "PUT", "/api/samples/settings", `{"mode":"own"}`, nil); code != 200 {
		t.Fatal(code)
	}
	if audioOf(t, h, "ann") != "OWN:ann" || voiceByID(t, h, "ann")["sample_text"] != "Ann's own line." || firstPreview(t, h, "af_beta") != before {
		t.Errorf("own samples come back untouched: %q %v", audioOf(t, h, "ann"), voiceByID(t, h, "ann")["sample_text"])
	}
	if _, err := os.Stat(s.registry.SharedPath("ann")); !os.IsNotExist(err) {
		t.Error("the shared clip is removed")
	}
}

func TestProseIsDividedAndAFailureKeepsTheOwnSample(t *testing.T) {
	_, h, node := sampleApp(t)
	node.failFor = "zed"
	one, two := strings.Repeat("a", 50)+".", strings.Repeat("b", 50)+"."
	body := `{"mode":"prose","prose":"` + one + " " + two + `","chunk_chars":60,"language":"English","include_preset":false}`
	code, out := call(t, h, "PUT", "/api/samples/settings", body, nil)
	if code != 200 || out["plan"].(map[string]any)["chunks"] != float64(2) {
		t.Fatalf("apply: %d %v", code, out)
	}
	st := sharedDone(t, h)
	failed := st["failed"].([]any)
	if st["done"] != float64(1) || len(failed) != 1 || failed[0].(map[string]any)["id"] != "zed" || failed[0].(map[string]any)["code"] != "speech_no_engine" {
		t.Fatalf("status: %v", st)
	}
	if audioOf(t, h, "ann") != "RIFF:"+one || audioOf(t, h, "zed") != "OWN:zed" {
		t.Fatalf("ann %q zed %q", audioOf(t, h, "ann"), audioOf(t, h, "zed"))
	}
	if firstPreview(t, h, "af_beta") == one {
		t.Error("preset voices were left out")
	}
	node.mu.Lock()
	node.failFor = ""
	node.mu.Unlock()
	call(t, h, "PUT", "/api/samples/settings", body, nil)
	if st := sharedDone(t, h); st["done"] != float64(2) || audioOf(t, h, "zed") != "RIFF:"+two {
		t.Fatalf("applying again retries: %v %q", st, audioOf(t, h, "zed"))
	}
}

func TestANewVoiceGetsTheNextChunk(t *testing.T) {
	s, h, _ := sampleApp(t)
	parts := []string{strings.Repeat("a", 50) + ".", strings.Repeat("b", 50) + ".", strings.Repeat("c", 50) + "."}
	call(t, h, "PUT", "/api/samples/settings", `{"mode":"prose","prose":"`+strings.Join(parts, " ")+`","chunk_chars":60,"include_preset":false}`, nil)
	sharedDone(t, h)
	code, out := call(t, h, "POST", "/api/voices", `{"id":"new","name":"New","instruct":"calm"}`, nil)
	if code != 201 || out["sample_job_id"] == nil {
		t.Fatalf("create: %d %v", code, out)
	}
	jobsDone(t, s)
	if got := audioOf(t, h, "new"); got != "RIFF:"+parts[2] {
		t.Fatalf("third voice, third chunk: %q", got)
	}
}

func TestOnlyOneLanguage(t *testing.T) {
	s, h, node := sampleApp(t)
	if err := s.registry.Add(voice.Entry{ID: "mika", Name: "Mika", Type: voice.TypeDesign, Language: "Japanese", Design: &voice.Design{Instruct: "x"}}); err != nil {
		t.Fatal(err)
	}
	call(t, h, "PUT", "/api/samples/settings", `{"mode":"same","text":"こんにちは。","language":"Japanese","only_language":true,"include_preset":true}`, nil)
	if st := sharedDone(t, h); st["total"] != float64(1) || st["done"] != float64(1) {
		t.Fatalf("%v", st)
	}
	node.mu.Lock()
	said := strings.Join(node.said, ",")
	node.mu.Unlock()
	if said != "mika|Japanese|こんにちは。" || audioOf(t, h, "ann") != "OWN:ann" || firstPreview(t, h, "af_beta") == "こんにちは。" || firstPreview(t, h, "jf_gamma") != "こんにちは。" {
		t.Fatalf("said %q", said)
	}
}

func TestBadSampleSettingsChangeNothing(t *testing.T) {
	_, h, node := sampleApp(t)
	for body, want := range map[string]string{
		`{"mode":"same"}`:  "sample_text_required",
		`{"mode":"prose"}`: "sample_prose_required",
		`{"mode":"loud"}`:  "sample_mode_invalid",
		`{"mode":"prose","prose":"a","chunk_chars":3}`: "sample_chunk_invalid",
	} {
		code, out := call(t, h, "PUT", "/api/samples/settings", body, nil)
		if code != 400 || out["error"].(map[string]any)["code"] != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if audioOf(t, h, "ann") != "OWN:ann" || len(node.said) != 0 {
		t.Error("nothing may change")
	}
}
