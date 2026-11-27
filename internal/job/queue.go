package job

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
)

type State string

const (
	StateQueued   State = "queued"
	StateRunning  State = "running"
	StateComplete State = "complete"
	StateFailed   State = "failed"
)

const Retention = 30 * 24 * time.Hour

type Job struct {
	ID     string `json:"id"`
	State  State  `json:"state"`
	Kind   string `json:"kind"`
	Voice  string `json:"voice"`
	Tier   string `json:"tier,omitempty"`
	Node   string `json:"node"`
	Format string `json:"format"`
	Input  string `json:"input"`
	// Spoken is Input without its style tags, as the node speaks it; the aligner and the timeline use it. Empty means Input has no tags.
	Spoken     string     `json:"spoken,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
	ErrorCode  string     `json:"error_code,omitempty"`
	audioPath  string
	audioMime  string
}

type Queue struct {
	mu         sync.Mutex
	jobs       map[string]*Job
	order      []string
	provider   provider.Provider
	dataDir    string
	onComplete func(jobID, audioPath, input, voice, format string)
}

func NewQueue(dataDir string, p provider.Provider) (*Queue, error) {
	dir := filepath.Join(dataDir, "jobs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Queue{
		jobs:     map[string]*Job{},
		provider: p,
		dataDir:  dir,
	}, nil
}

func (q *Queue) SetOnComplete(fn func(jobID, audioPath, input, voice, format string)) {
	q.mu.Lock()
	q.onComplete = fn
	q.mu.Unlock()
}

func (q *Queue) Submit(req provider.GenerateRequest, node string, onDone func([]byte) error) string {
	id := newID()
	j := &Job{
		ID:        id,
		State:     StateQueued,
		Kind:      "generate",
		Voice:     req.Voice,
		Tier:      req.Tier,
		Node:      node,
		Format:    req.Format,
		Input:     req.Input,
		Spoken:    req.Spoken,
		CreatedAt: time.Now(),
	}
	q.mu.Lock()
	q.jobs[id] = j
	q.order = append(q.order, id)
	q.pruneLocked()
	q.mu.Unlock()

	go q.run(j, req, node, onDone)
	return id
}

func (q *Queue) run(j *Job, req provider.GenerateRequest, node string, onDone func([]byte) error) {
	now := time.Now()
	q.mu.Lock()
	j.State = StateRunning
	j.StartedAt = &now
	q.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	audio, err := q.provider.Generate(ctx, node, req)
	if err != nil {
		var ne *provider.NodeError
		if errors.As(err, &ne) {
			q.mu.Lock()
			j.ErrorCode = ne.Code
			q.mu.Unlock()
		}
		q.finish(j, StateFailed, "", "", err.Error())
		return
	}
	mime := "audio/wav"
	if req.Format == "mp3" {
		mime = "audio/mpeg"
	}
	path := filepath.Join(q.dataDir, j.ID+"."+req.Format)
	if err := os.WriteFile(path, audio, 0o644); err != nil {
		q.finish(j, StateFailed, "", "", fmt.Sprintf("store audio: %v", err))
		return
	}
	if onDone != nil {
		if err := onDone(audio); err != nil {
			q.finish(j, StateFailed, "", "", fmt.Sprintf("post-process: %v", err))
			return
		}
	}
	q.finish(j, StateComplete, path, mime, "")
	q.mu.Lock()
	hook := q.onComplete
	q.mu.Unlock()
	if hook != nil {
		spoken := req.Input
		if req.Spoken != "" {
			spoken = req.Spoken // the words as spoken: the aligner is given these, and tags would make it fail
		}
		hook(j.ID, path, spoken, req.Voice, req.Format)
	}
}

func (q *Queue) finish(j *Job, state State, path, mime, errMsg string) {
	now := time.Now()
	q.mu.Lock()
	j.State = state
	j.FinishedAt = &now
	j.Error = errMsg
	j.audioPath = path
	j.audioMime = mime
	q.mu.Unlock()
}

func (q *Queue) Get(id string) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func (q *Queue) AudioPath(id string) (string, string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok || j.State != StateComplete || j.audioPath == "" {
		return "", "", false
	}
	return j.audioPath, j.audioMime, true
}

func (q *Queue) List(limit int) []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	if limit <= 0 || limit > len(q.order) {
		limit = len(q.order)
	}
	out := make([]Job, 0, limit)
	for i := len(q.order) - 1; i >= 0 && len(out) < limit; i-- {
		if j, ok := q.jobs[q.order[i]]; ok {
			out = append(out, *j)
		}
	}
	return out
}

func (q *Queue) pruneLocked() {
	cutoff := time.Now().Add(-Retention)
	kept := q.order[:0]
	for _, id := range q.order {
		j := q.jobs[id]
		if j.CreatedAt.Before(cutoff) {
			delete(q.jobs, id)
			_ = os.Remove(j.audioPath)
			continue
		}
		kept = append(kept, id)
	}
	q.order = kept
	sort.SliceStable(q.order, func(i, k int) bool {
		return q.jobs[q.order[i]].CreatedAt.Before(q.jobs[q.order[k]].CreatedAt)
	})
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var ErrNotFound = errors.New("job not found")

// ErrBusy is returned by Delete for a job that is still queued or running: its worker would write the audio back.
var ErrBusy = errors.New("job is still running")

// Delete removes a finished or failed job and its stored audio. The audio file is removed first, and a failure other than "already gone" is
// returned with the job kept, so a delete never leaves an entry that points at audio that is half removed.
func (q *Queue) Delete(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok {
		return ErrNotFound
	}
	if j.State == StateQueued || j.State == StateRunning {
		return ErrBusy
	}
	if j.audioPath != "" {
		if err := os.Remove(j.audioPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove audio: %w", err)
		}
	}
	delete(q.jobs, id)
	kept := q.order[:0]
	for _, o := range q.order {
		if o != id {
			kept = append(kept, o)
		}
	}
	q.order = kept
	return nil
}
