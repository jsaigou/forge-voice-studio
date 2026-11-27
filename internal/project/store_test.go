package project

import (
	"testing"
	"time"
)

func TestStoreCreateGetDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}

	p, err := s.Create("Episode 12")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" {
		t.Fatal("expected non-empty project id")
	}
	if len(p.Clips) != 0 {
		t.Fatalf("expected 0 clips, got %d", len(p.Clips))
	}

	got, ok := s.Get(p.ID)
	if !ok {
		t.Fatal("expected to find created project")
	}
	if got.Name != "Episode 12" {
		t.Fatalf("expected name %q, got %q", "Episode 12", got.Name)
	}

	if err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(p.ID); ok {
		t.Fatal("expected project to be deleted")
	}
	if err := s.Delete(p.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestStorePersists(t *testing.T) {
	dir := t.TempDir()
	s1, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s1.Create("Narration draft")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s1.AddClip(p.ID, Clip{
		SourceJobID:      "job1",
		Voice:            "aiden",
		Format:           "wav",
		SourceDurationMs: 3000,
		PositionMs:       0,
	})
	if err != nil {
		t.Fatal(err)
	}

	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.Get(p.ID)
	if !ok {
		t.Fatal("project not persisted across store instances")
	}
	if len(got.Clips) != 1 {
		t.Fatalf("expected 1 clip persisted, got %d", len(got.Clips))
	}
	if got.Clips[0].SourceJobID != "job1" {
		t.Fatalf("expected clip job id %q, got %q", "job1", got.Clips[0].SourceJobID)
	}
}

func TestAddClipAssignsIDAndVolume(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("Test")

	clip, err := s.AddClip(p.ID, Clip{
		SourceJobID:      "job1",
		Voice:            "aiden",
		Format:           "wav",
		SourceDurationMs: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if clip.ID == "" {
		t.Fatal("expected clip to get an auto-assigned id")
	}
	if clip.Volume != 1.0 {
		t.Fatalf("expected default volume 1.0, got %f", clip.Volume)
	}
}

func TestSetClipsReplacesAll(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("Test")
	_, _ = s.AddClip(p.ID, Clip{SourceJobID: "j1", Voice: "aiden", Format: "wav"})
	_, _ = s.AddClip(p.ID, Clip{SourceJobID: "j2", Voice: "ryan", Format: "wav"})

	newClips := []Clip{
		{ID: "c1", SourceJobID: "j3", Voice: "narrator", Format: "wav", SourceDurationMs: 5000},
	}
	if err := s.SetClips(p.ID, newClips); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(p.ID)
	if len(got.Clips) != 1 {
		t.Fatalf("expected 1 clip after SetClips, got %d", len(got.Clips))
	}
	if got.Clips[0].Voice != "narrator" {
		t.Fatalf("expected voice %q, got %q", "narrator", got.Clips[0].Voice)
	}
}

func TestSetAlignment(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("Test")
	clip, _ := s.AddClip(p.ID, Clip{SourceJobID: "j1", Voice: "aiden", Format: "wav"})

	words := []Word{
		{Word: "Hello", StartMs: 0, EndMs: 400},
		{Word: "world", StartMs: 400, EndMs: 800},
	}
	if err := s.SetAlignment(p.ID, clip.ID, words); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(p.ID)
	c, ok := got.ClipByID(clip.ID)
	if !ok {
		t.Fatal("clip not found")
	}
	if len(c.Alignment) != 2 {
		t.Fatalf("expected 2 alignment words, got %d", len(c.Alignment))
	}
	if c.Alignment[0].Word != "Hello" {
		t.Fatalf("expected first word %q, got %q", "Hello", c.Alignment[0].Word)
	}
}

func TestUpdateClip(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("Test")
	clip, _ := s.AddClip(p.ID, Clip{SourceJobID: "j1", Voice: "aiden", Format: "wav", SourceDurationMs: 5000})

	if err := s.UpdateClip(p.ID, clip.ID, func(c *Clip) {
		c.TrimInMs = 1000
		c.TrimOutMs = 4000
		c.Volume = 0.5
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(p.ID)
	c, _ := got.ClipByID(clip.ID)
	if c.TrimInMs != 1000 || c.TrimOutMs != 4000 || c.Volume != 0.5 {
		t.Fatalf("clip not updated: %+v", c)
	}

	if err := s.UpdateClip(p.ID, "nonexistent", func(c *Clip) {}); err != ErrClipNotFound {
		t.Fatalf("expected ErrClipNotFound, got %v", err)
	}
}

func TestEffectiveDurationMs(t *testing.T) {
	cases := []struct {
		name string
		clip Clip
		want int64
	}{
		{"full", Clip{SourceDurationMs: 5000}, 5000},
		{"trim_out", Clip{SourceDurationMs: 5000, TrimOutMs: 3000}, 3000},
		{"trim_in", Clip{SourceDurationMs: 5000, TrimInMs: 1000}, 4000},
		{"both", Clip{SourceDurationMs: 5000, TrimInMs: 1000, TrimOutMs: 4000}, 3000},
		{"trim_out_exceeds", Clip{SourceDurationMs: 5000, TrimOutMs: 9000}, 5000},
	}
	for _, tc := range cases {
		if got := tc.clip.EffectiveDurationMs(); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestProjectDurationMs(t *testing.T) {
	p := Project{
		Clips: []Clip{
			{PositionMs: 0, SourceDurationMs: 3000, DelayAfterMs: 500},
			{PositionMs: 3800, SourceDurationMs: 2000, DelayAfterMs: 0},
		},
	}
	want := int64(5800)
	if got := p.DurationMs(); got != want {
		t.Errorf("got %d, want %d", got, want)
	}
}

func TestStorePrunesOld(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("Old")
	s.mu.Lock()
	s.projects[p.ID].CreatedAt = time.Now().Add(-31 * 24 * time.Hour)
	s.mu.Unlock()
	_ = s.flush()

	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get(p.ID); ok {
		t.Fatal("expected old project to be pruned on load")
	}
}
