package aligner

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestWav(t *testing.T, path string, sampleRate int, durSec float64) {
	t.Helper()
	n := int(durSec * float64(sampleRate))
	pcm := make([]int16, n)
	for i := range pcm {
		t := float64(i) / float64(sampleRate)
		pcm[i] = int16(0.25 * 32767 * sin(2*3.14159*220*t))
	}
	var pcmBuf bytes.Buffer
	binary.Write(&pcmBuf, binary.LittleEndian, pcm)

	var w bytes.Buffer
	fmt.Fprintf(&w, "RIFF")
	binary.Write(&w, binary.LittleEndian, uint32(36+len(pcmBuf.Bytes())))
	fmt.Fprintf(&w, "WAVE")
	fmt.Fprintf(&w, "fmt ")
	binary.Write(&w, binary.LittleEndian, uint32(16))
	binary.Write(&w, binary.LittleEndian, uint16(1))
	binary.Write(&w, binary.LittleEndian, uint16(1))
	binary.Write(&w, binary.LittleEndian, uint32(sampleRate))
	binary.Write(&w, binary.LittleEndian, uint32(sampleRate*2))
	binary.Write(&w, binary.LittleEndian, uint16(2))
	binary.Write(&w, binary.LittleEndian, uint16(16))
	fmt.Fprintf(&w, "data")
	binary.Write(&w, binary.LittleEndian, uint32(len(pcmBuf.Bytes())))
	w.Write(pcmBuf.Bytes())

	if err := os.WriteFile(path, w.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sin(x float64) float64 {
	return x - x*x*x/6 + x*x*x*x*x/120
}

func TestMockAlign(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "test.wav")
	writeTestWav(t, wavPath, 24000, 2.0)

	a, err := New("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !a.IsMock() {
		t.Fatal("expected mock mode")
	}

	words, err := a.Align(context.Background(), wavPath, "Hello world test")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 3 {
		t.Fatalf("expected 3 words, got %d", len(words))
	}
	if words[0].Word != "hello" {
		t.Errorf("expected first word 'hello', got %q", words[0].Word)
	}
	if words[0].StartMs != 0 {
		t.Errorf("expected first word start 0, got %d", words[0].StartMs)
	}
	if words[2].EndMs != 2000 {
		t.Errorf("expected last word end 2000, got %d", words[2].EndMs)
	}
}

func TestMockAlignEmptyText(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "test.wav")
	writeTestWav(t, wavPath, 24000, 1.0)

	a, _ := New("", dir)
	_, err := a.Align(context.Background(), wavPath, "")
	if err == nil {
		t.Fatal("expected error for empty text")
	}
}

func TestCacheJobAlignment(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "test.wav")
	writeTestWav(t, wavPath, 24000, 1.5)

	a, _ := New("", dir)
	a.AlignJob("job123", wavPath, "One two three")

	time := make(chan struct{})
	go func() {
		for {
			if _, ok := a.GetJobAlignment("job123"); ok {
				close(time)
				return
			}
		}
	}()
	<-time

	words, ok := a.GetJobAlignment("job123")
	if !ok {
		t.Fatal("expected cached alignment")
	}
	if len(words) != 3 {
		t.Fatalf("expected 3 words, got %d", len(words))
	}

	cachePath := filepath.Join(dir, "alignments", "job123.json")
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("cache file not written: %v", err)
	}

	a2, err := New("", dir)
	if err != nil {
		t.Fatal(err)
	}
	words2, ok := a2.GetJobAlignment("job123")
	if !ok {
		t.Fatal("alignment not loaded from disk")
	}
	if len(words2) != len(words) {
		t.Fatalf("expected %d words after reload, got %d", len(words), len(words2))
	}
}

func TestRemoteAlign(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/align" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("unexpected method %q", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected application/json, got %q", ct)
		}
		var req struct {
			Audio    string `json:"audio"`
			Text     string `json:"text"`
			Language string `json:"language"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if req.Text != "hello world" {
			t.Errorf("expected text 'hello world', got %q", req.Text)
		}
		if !strings.HasPrefix(req.Audio, "data:") {
			t.Errorf("expected audio data URL, got %q", req.Audio[:20])
		}
		json.NewEncoder(w).Encode(map[string]any{
			"words": []map[string]any{
				{"word": "hello", "start": 0.0, "end": 0.5},
				{"word": "world", "start": 0.5, "end": 1.0},
			},
			"text":     "hello world",
			"language": "English",
		})
	}))
	defer ts.Close()

	dir := t.TempDir()
	wavPath := filepath.Join(dir, "test.wav")
	writeTestWav(t, wavPath, 24000, 1.0)

	a, err := New(ts.URL, dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.IsMock() {
		t.Fatal("expected remote mode")
	}

	words, err := a.Align(context.Background(), wavPath, "hello world")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 {
		t.Fatalf("expected 2 words, got %d", len(words))
	}
	if words[0].Word != "hello" || words[0].EndMs != 500 {
		t.Errorf("unexpected first word: %+v", words[0])
	}
	if words[1].StartMs != 500 || words[1].EndMs != 1000 {
		t.Errorf("unexpected second word: %+v", words[1])
	}
}
