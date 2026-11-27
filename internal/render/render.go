package render

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Segment struct {
	AudioPath    string
	TrimInMs     int64
	TrimOutMs    int64
	DelayAfterMs int64
	Volume       float64
}

type Job struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	ProjectID string    `json:"project_id"`
	Format    string    `json:"format"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Processor struct {
	dataDir string
	mu      sync.Mutex
	jobs    map[string]*Job
	order   []string
}

func NewProcessor(dataDir string) *Processor {
	dir := filepath.Join(dataDir, "renders")
	_ = os.MkdirAll(dir, 0o755)
	return &Processor{
		dataDir: dir,
		jobs:    map[string]*Job{},
	}
}

func (p *Processor) Submit(projectID string, segments []Segment, format string) string {
	id := newID()
	j := &Job{
		ID:        id,
		State:     "running",
		ProjectID: projectID,
		Format:    format,
		CreatedAt: time.Now(),
	}
	p.mu.Lock()
	p.jobs[id] = j
	p.order = append(p.order, id)
	p.mu.Unlock()

	go p.run(j, segments, format)
	return id
}

func (p *Processor) run(j *Job, segments []Segment, format string) {
	workDir := filepath.Join(p.dataDir, j.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		p.fail(j, err.Error())
		return
	}
	defer os.RemoveAll(workDir)

	var parts []string
	for i, seg := range segments {
		segPath := filepath.Join(workDir, fmt.Sprintf("seg_%04d.wav", i))
		if err := extractSegment(seg, segPath); err != nil {
			p.fail(j, fmt.Sprintf("segment %d: %v", i, err))
			return
		}
		parts = append(parts, segPath)

		if seg.DelayAfterMs > 0 {
			gapPath := filepath.Join(workDir, fmt.Sprintf("gap_%04d.wav", i))
			if err := generateSilence(seg.DelayAfterMs, gapPath); err != nil {
				p.fail(j, fmt.Sprintf("gap %d: %v", i, err))
				return
			}
			parts = append(parts, gapPath)
		}
	}

	if len(parts) == 0 {
		p.fail(j, "no audio segments to render")
		return
	}

	ext := format
	if ext == "" {
		ext = "wav"
	}
	outPath := filepath.Join(p.dataDir, j.ID+"."+ext)

	if len(parts) == 1 {
		if err := copyFile(parts[0], outPath); err != nil {
			p.fail(j, err.Error())
			return
		}
	} else {
		if err := stitch(parts, outPath, ext); err != nil {
			p.fail(j, err.Error())
			return
		}
	}

	p.mu.Lock()
	j.State = "complete"
	p.mu.Unlock()
}

func extractSegment(seg Segment, out string) error {
	args := []string{"-y", "-loglevel", "error", "-i", seg.AudioPath}
	trimIn := float64(seg.TrimInMs) / 1000.0
	if trimIn > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", trimIn))
	}
	if seg.TrimOutMs > 0 {
		trimOut := float64(seg.TrimOutMs) / 1000.0
		args = append(args, "-to", fmt.Sprintf("%.3f", trimOut))
	}
	vol := seg.Volume
	if vol <= 0 {
		vol = 1.0
	}
	args = append(args, "-af", fmt.Sprintf("volume=%.2f", vol))
	args = append(args, "-ac", "1", "-ar", "24000", "-f", "wav", out)
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func generateSilence(delayMs int64, out string) error {
	dur := float64(delayMs) / 1000.0
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "anullsrc=channel_layout=mono:sample_rate=24000",
		"-t", fmt.Sprintf("%.3f", dur),
		"-f", "wav", out)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("silence: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func stitch(parts []string, out, ext string) error {
	absOut, _ := filepath.Abs(out)
	listPath := filepath.Join(filepath.Dir(absOut), "list_"+filepath.Base(absOut)+".txt")
	var sb strings.Builder
	for _, p := range parts {
		absP, _ := filepath.Abs(p)
		sb.WriteString("file '")
		sb.WriteString(absP)
		sb.WriteString("'\n")
	}
	if err := os.WriteFile(listPath, []byte(sb.String()), 0o644); err != nil {
		return err
	}
	defer os.Remove(listPath)

	args := []string{"-y", "-loglevel", "error", "-f", "concat", "-safe", "0",
		"-i", listPath, "-c", "copy", absOut}
	if ext == "mp3" {
		args = []string{"-y", "-loglevel", "error", "-f", "concat", "-safe", "0",
			"-i", listPath, "-b:a", "192k", absOut}
	}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("stitch: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (p *Processor) fail(j *Job, errMsg string) {
	p.mu.Lock()
	j.State = "failed"
	j.Error = errMsg
	p.mu.Unlock()
}

func (p *Processor) Get(id string) (Job, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	j, ok := p.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func (p *Processor) AudioPath(id string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	j, ok := p.jobs[id]
	if !ok || j.State != "complete" {
		return "", false
	}
	for _, ext := range []string{".wav", ".mp3"} {
		path := filepath.Join(p.dataDir, id+ext)
		if _, err := os.Stat(path); err == nil {
			return path, true
		}
	}
	return "", false
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "r" + hex.EncodeToString(b)
}
