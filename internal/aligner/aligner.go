package aligner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/audio"
	"github.com/jsaigou/forge-voice-studio/internal/project"
)

type Aligner struct {
	Model    string
	url      string
	hc       *http.Client
	cacheDir string
	mu       sync.RWMutex
	cache    map[string][]project.Word
}

func New(url, cacheDir string) (*Aligner, error) {
	dir := filepath.Join(cacheDir, "alignments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	a := &Aligner{
		url:      strings.TrimRight(url, "/"),
		hc:       &http.Client{Timeout: 2 * time.Minute},
		cacheDir: dir,
		cache:    map[string][]project.Word{},
	}
	a.loadCache()
	return a, nil
}

func (a *Aligner) IsMock() bool {
	return a.url == ""
}

func (a *Aligner) Align(ctx context.Context, audioPath, text string) ([]project.Word, error) {
	if a.IsMock() {
		return mockAlign(audioPath, text)
	}
	return a.remoteAlign(ctx, audioPath, text)
}

func (a *Aligner) AlignJob(jobID, audioPath, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		words, err := a.Align(ctx, audioPath, text)
		if err != nil {
			log.Printf("aligner: job %s: %v", jobID, err)
			return
		}
		if err := a.CacheJob(jobID, words); err != nil {
			log.Printf("aligner: cache job %s: %v", jobID, err)
		}
	}()
}

func (a *Aligner) GetJobAlignment(jobID string) ([]project.Word, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	words, ok := a.cache[jobID]
	return words, ok
}

func (a *Aligner) CacheJob(jobID string, words []project.Word) error {
	path := filepath.Join(a.cacheDir, jobID+".json")
	b, err := json.Marshal(words)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	a.mu.Lock()
	a.cache[jobID] = words
	a.mu.Unlock()
	return nil
}

func (a *Aligner) loadCache() {
	entries, err := os.ReadDir(a.cacheDir)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		jobID := strings.TrimSuffix(e.Name(), ".json")
		b, err := os.ReadFile(filepath.Join(a.cacheDir, e.Name()))
		if err != nil {
			continue
		}
		var words []project.Word
		if err := json.Unmarshal(b, &words); err != nil {
			continue
		}
		a.cache[jobID] = words
	}
}

func (a *Aligner) remoteAlign(ctx context.Context, audioPath, text string) ([]project.Word, error) {
	b, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, err
	}
	mime := http.DetectContentType(b)
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)

	fields := map[string]string{
		"audio":    dataURL,
		"text":     text,
		"language": "English",
	}
	if a.Model != "" {
		fields["model"] = a.Model
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", a.url+"/v1/align", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rb, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("aligner returned %d: %s", resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	var result struct {
		Words []struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"words"`
		Text     string  `json:"text"`
		Language string  `json:"language"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode aligner response: %w", err)
	}
	out := make([]project.Word, len(result.Words))
	for i, w := range result.Words {
		out[i] = project.Word{
			Word:    w.Word,
			StartMs: int64(w.Start * 1000),
			EndMs:   int64(w.End * 1000),
		}
	}
	return out, nil
}

func mockAlign(audioPath, text string) ([]project.Word, error) {
	dur, err := audio.Duration(audioPath)
	if err != nil {
		return nil, err
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil, errors.New("no words to align")
	}
	totalMs := int64(dur * 1000)
	weights := make([]int64, len(words))
	var totalWeight int64
	for i, w := range words {
		weights[i] = int64(len(w))
		if weights[i] < 1 {
			weights[i] = 1
		}
		totalWeight += weights[i]
	}
	out := make([]project.Word, len(words))
	var pos int64
	for i, w := range words {
		start := pos
		end := pos + totalMs*weights[i]/totalWeight
		if i == len(words)-1 {
			end = totalMs
		}
		out[i] = project.Word{Word: strings.ToLower(strings.TrimRight(w, ".,!?;:\"'")), StartMs: start, EndMs: end}
		pos = end
	}
	return out, nil
}
