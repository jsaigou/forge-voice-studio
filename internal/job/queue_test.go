package job

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func seed(t *testing.T, q *Queue, id string, state State) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), id+".wav")
	if err := os.WriteFile(path, []byte("RIFF"), 0o644); err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	q.jobs[id] = &Job{ID: id, State: state, audioPath: path}
	q.order = append(q.order, id)
	q.mu.Unlock()
	return path
}

func TestDeleteRemovesJobAndAudio(t *testing.T) {
	q, err := NewQueue(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	path := seed(t, q, "a", StateComplete)
	seed(t, q, "b", StateComplete)
	if err := q.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.Get("a"); ok {
		t.Fatal("job a still listed")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("audio not removed: %v", err)
	}
	if got := q.List(10); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("list after delete = %+v", got)
	}
	if err := q.Delete("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestDeleteRefusesRunningJob(t *testing.T) {
	q, _ := NewQueue(t.TempDir(), nil)
	path := seed(t, q, "r", StateRunning)
	if err := q.Delete("r"); !errors.Is(err, ErrBusy) {
		t.Fatalf("delete running = %v, want ErrBusy", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("audio of a running job must stay: %v", err)
	}
}

func TestDeleteToleratesMissingAudio(t *testing.T) {
	q, _ := NewQueue(t.TempDir(), nil)
	path := seed(t, q, "m", StateFailed)
	_ = os.Remove(path)
	if err := q.Delete("m"); err != nil {
		t.Fatalf("delete with the file already gone: %v", err)
	}
}
