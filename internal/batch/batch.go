package batch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/style"
)

type Job struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Script    string    `json:"script"`
	GapMs     int       `json:"gap_ms"`
	Format    string    `json:"format"`
	Turns     int       `json:"turns"`
	Done      int       `json:"done"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type turn struct {
	speaker  string
	text     string
	language string
}

type Processor struct {
	styleFor func(voice string) *style.Defaults
	parse    func(ctx context.Context, node, text string) (*ParseInfo, bool)
	dataDir  string
	provider provider.Provider
	mu       sync.Mutex
	jobs     map[string]*Job
	order    []string
}

func NewProcessor(dataDir string, p provider.Provider) *Processor {
	dir := filepath.Join(dataDir, "batch")
	_ = os.MkdirAll(dir, 0o755)
	return &Processor{
		dataDir:  dir,
		provider: p,
		jobs:     map[string]*Job{},
	}
}

var speakerLine = regexp.MustCompile(`^\[(\w+)\]\s*(.*)$`)

func parseScript(script string) ([]turn, error) {
	script = strings.TrimSpace(script)
	if script == "" {
		return nil, fmt.Errorf("script is empty")
	}
	if strings.HasPrefix(script, "[") {
		var raw []struct {
			Speaker  string `json:"speaker"`
			Text     string `json:"text"`
			Language string `json:"language"`
		}
		if err := json.Unmarshal([]byte(script), &raw); err == nil && len(raw) > 0 {
			turns := make([]turn, len(raw))
			for i, r := range raw {
				turns[i] = turn{speaker: r.Speaker, text: r.Text, language: r.Language}
			}
			return turns, nil
		}
	}
	var turns []turn
	for _, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := speakerLine.FindStringSubmatch(line); m != nil {
			text := strings.TrimSpace(m[2])
			if text != "" {
				turns = append(turns, turn{speaker: m[1], text: text})
			}
		}
	}
	if len(turns) == 0 {
		return nil, fmt.Errorf("no turns parsed from script")
	}
	return turns, nil
}

// chunksFor splits a turn into the sentences that are generated one by one. A turn with style tags is split on the node's parse of it so that no tag is cut in half.
func (p *Processor) chunksFor(node, text string) []string {
	if p.parse != nil && strings.Contains(text, "<") {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		info, ok := p.parse(ctx, node, text)
		cancel()
		if ok && info != nil && info.HasTags {
			if chunks := chunkTagged(*info); len(chunks) > 0 {
				return chunks
			}
		}
	}
	return splitSentences(text)
}

func splitSentences(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	start := 0
	for i, r := range text {
		if (r == '.' || r == '!' || r == '?') && i+1 < len(text) && (text[i+1] == ' ' || text[i+1] == '\n') {
			chunk := strings.TrimSpace(text[start : i+1])
			if chunk != "" {
				out = append(out, chunk)
			}
			start = i + 1
		}
	}
	if start < len(text) {
		chunk := strings.TrimSpace(text[start:])
		if chunk != "" {
			out = append(out, chunk)
		}
	}
	if len(out) == 0 {
		out = []string{text}
	}
	return out
}

func (p *Processor) Submit(script string, gapMs int, format, node string) (string, error) {
	turns, err := parseScript(script)
	if err != nil {
		return "", err
	}
	if gapMs <= 0 {
		gapMs = 400
	}
	if format == "" {
		format = "wav"
	}
	id := newID()
	j := &Job{
		ID:        id,
		State:     "running",
		Script:    script,
		GapMs:     gapMs,
		Format:    format,
		Turns:     len(turns),
		CreatedAt: time.Now(),
	}
	p.mu.Lock()
	p.jobs[id] = j
	p.order = append(p.order, id)
	p.mu.Unlock()

	go p.run(j, turns, gapMs, format, node)
	return id, nil
}

func (p *Processor) run(j *Job, turns []turn, gapMs int, format, node string) {
	workDir := filepath.Join(p.dataDir, j.ID)
	_ = os.MkdirAll(workDir, 0o755)
	defer os.RemoveAll(workDir)

	var wavs []string
	for i, t := range turns {
		chunks := p.chunksFor(node, t.text)
		if len(chunks) == 0 {
			chunks = []string{t.text}
		}
		for ci, chunk := range chunks {
			req := provider.GenerateRequest{
				Input:    chunk,
				Voice:    t.speaker,
				Language: t.language,
				Format:   "wav",
			}
			if p.styleFor != nil {
				req.Style = p.styleFor(t.speaker)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			audio, err := p.provider.Generate(ctx, node, req)
			cancel()
			if err != nil {
				p.finish(j, fmt.Sprintf("turn %d chunk %d: %v", i+1, ci+1, err))
				return
			}
			wavPath := filepath.Join(workDir, fmt.Sprintf("turn_%03d_%03d.wav", i, ci))
			if err := os.WriteFile(wavPath, audio, 0o644); err != nil {
				p.finish(j, fmt.Sprintf("write turn %d: %v", i+1, err))
				return
			}
			wavs = append(wavs, wavPath)
		}
		p.mu.Lock()
		j.Done = i + 1
		p.mu.Unlock()
	}

	if len(wavs) == 0 {
		p.finish(j, "no audio produced")
		return
	}
	if len(wavs) == 1 {
		out := filepath.Join(p.dataDir, j.ID+"."+format)
		if err := copyFile(wavs[0], out); err != nil {
			p.finish(j, err.Error())
			return
		}
		p.finishOK(j, out)
		return
	}

	out := filepath.Join(p.dataDir, j.ID+"."+format)
	if err := stitch(wavs, out, gapMs); err != nil {
		p.finish(j, err.Error())
		return
	}
	p.finishOK(j, out)
}

func stitch(wavs []string, out string, gapMs int) error {
	absOut, _ := filepath.Abs(out)
	listPath := filepath.Join(filepath.Dir(absOut), "list_"+filepath.Base(absOut)+".txt")
	var sb strings.Builder
	for _, w := range wavs {
		absW, _ := filepath.Abs(w)
		sb.WriteString("file '")
		sb.WriteString(absW)
		sb.WriteString("'\n")
	}
	if err := os.WriteFile(listPath, []byte(sb.String()), 0o644); err != nil {
		return err
	}
	defer os.Remove(listPath)

	args := []string{"-y", "-loglevel", "error", "-f", "concat", "-safe", "0",
		"-i", listPath, "-c", "copy", absOut}
	if filepath.Ext(absOut) == ".mp3" {
		args = []string{"-y", "-loglevel", "error", "-f", "concat", "-safe", "0",
			"-i", listPath, "-b:a", "192k", absOut}
	}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg stitch: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (p *Processor) finish(j *Job, errMsg string) {
	p.mu.Lock()
	j.State = "failed"
	j.Error = errMsg
	p.mu.Unlock()
}

func (p *Processor) finishOK(j *Job, _ string) {
	p.mu.Lock()
	j.State = "complete"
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

func (p *Processor) List() []Job {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Job, 0, len(p.order))
	for _, id := range p.order {
		if j, ok := p.jobs[id]; ok {
			out = append(out, *j)
		}
	}
	return out
}

func (p *Processor) Delete(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.jobs[id]; !ok {
		return fmt.Errorf("batch job not found")
	}
	delete(p.jobs, id)
	for i, oid := range p.order {
		if oid == id {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	for _, ext := range []string{".wav", ".mp3"} {
		_ = os.Remove(filepath.Join(p.dataDir, id+ext))
	}
	return nil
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
	return "b" + hex.EncodeToString(b)
}
