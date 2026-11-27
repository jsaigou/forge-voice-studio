package batch

import (
	"testing"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider/mock"
)

func waitForState(t *testing.T, p *Processor, id, state string) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, ok := p.Get(id)
		if !ok {
			t.Fatalf("job %q disappeared while waiting for state %q", id, state)
		}
		if j.State == state {
			return j
		}
		if j.State == "failed" && state != "failed" {
			t.Fatalf("job failed: %s", j.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %q to reach state %q", id, state)
	return Job{}
}

func TestProcessorDelete(t *testing.T) {
	dir := t.TempDir()
	p := NewProcessor(dir, mock.New())

	id, err := p.Submit("[aiden] Hello there.", 200, "wav", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForState(t, p, id, "complete")

	if _, ok := p.AudioPath(id); !ok {
		t.Fatal("expected rendered audio to be available before delete")
	}

	if err := p.Delete(id); err != nil {
		t.Fatalf("unexpected error deleting job: %v", err)
	}

	if _, ok := p.Get(id); ok {
		t.Fatal("expected job to be gone after delete")
	}
	if _, ok := p.AudioPath(id); ok {
		t.Fatal("expected rendered audio to be removed after delete")
	}
}

func TestProcessorDeleteUnknownID(t *testing.T) {
	dir := t.TempDir()
	p := NewProcessor(dir, mock.New())

	if err := p.Delete("does-not-exist"); err == nil {
		t.Fatal("expected an error deleting an unknown job")
	}
}
