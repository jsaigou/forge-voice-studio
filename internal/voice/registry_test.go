package voice

import (
	"path/filepath"
	"testing"
)

func TestValidateID(t *testing.T) {
	cases := []struct {
		id string
		ok bool
	}{
		{"narrator_low", true},
		{"cohost", true},
		{"a", true},
		{"1voice", true},
		{"with-dash_under", true},
		{"aiden", true},    // customvoice eliminated; no longer reserved
		{"ryan", true},     // customvoice eliminated; no longer reserved
		{"default", false}, // reserved
		{"", false},
		{"UPPER", false},
		{"has space", false},
		{"has.dot", false},
		{"-leading", false},
		{"_leading", false},
		{"too_long_id_way_past_thirty_two_characters_x", false},
	}
	for _, c := range cases {
		if got := ValidateID(c.id); got != c.ok {
			t.Errorf("ValidateID(%q) = %v, want %v", c.id, got, c.ok)
		}
	}
}

func TestRegistryAddGetDelete(t *testing.T) {
	dir := t.TempDir()
	r, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}

	e := Entry{
		ID:       "narrator_low",
		Name:     "Narrator (low)",
		Type:     TypeDesign,
		Language: "English",
		Design:   &Design{Instruct: "A calm, low-register male voice, slow pace."},
	}
	if err := r.Add(e); err != nil {
		t.Fatal(err)
	}

	if _, ok := r.Get("narrator_low"); !ok {
		t.Fatal("expected to find added voice")
	}
	if err := r.Add(e); err != ErrExists {
		t.Fatalf("expected ErrExists, got %v", err)
	}

	if err := r.Delete("narrator_low"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("narrator_low"); ok {
		t.Fatal("expected voice to be deleted")
	}
	if err := r.Delete("narrator_low"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestRegistryPersists(t *testing.T) {
	dir := t.TempDir()
	r1, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r1.Add(Entry{ID: "cohost", Name: "Co", Type: TypeClone, Language: "English"}); err != nil {
		t.Fatal(err)
	}
	r2, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r2.Get("cohost"); !ok {
		t.Fatal("voice not persisted across registry instances")
	}
	if got := filepath.Base(r2.SamplePath("cohost")); got != "cohost_sample.wav" {
		t.Errorf("unexpected sample path: %s", got)
	}
}
