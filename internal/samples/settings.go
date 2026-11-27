package samples

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	ModeOwn   = "own"
	ModeSame  = "same"
	ModeProse = "prose"

	MaxText         = 1000
	MaxProse        = 100000
	MinChunk        = 40
	MaxChunk        = 600
	DefaultChunk    = 200
	settingsFile    = "sample_settings.json"
	defaultLanguage = "English"
)

var Languages = []string{"Chinese", "English", "French", "Hindi", "Italian", "Japanese", "Portuguese", "Spanish"}

type Settings struct {
	Mode          string            `json:"mode"`
	Text          string            `json:"text"`
	Prose         string            `json:"prose"`
	ChunkChars    int               `json:"chunk_chars"`
	Language      string            `json:"language"`
	OnlyLanguage  bool              `json:"only_language"`
	IncludePreset bool              `json:"include_preset"`
	Assigned      map[string]string `json:"assigned,omitempty"`
	Cursor        int               `json:"cursor,omitempty"`
}

func Default() Settings {
	return Settings{Mode: ModeOwn, ChunkChars: DefaultChunk, Language: defaultLanguage, IncludePreset: true}
}

type InvalidError struct{ Code, Message string }

func (e *InvalidError) Error() string { return e.Message }

func (s Settings) Normalized() (Settings, error) {
	s.Text = strings.TrimSpace(s.Text)
	s.Prose = strings.TrimSpace(strings.ReplaceAll(s.Prose, "\r\n", "\n"))
	if s.Mode == "" {
		s.Mode = ModeOwn
	}
	if s.ChunkChars == 0 {
		s.ChunkChars = DefaultChunk
	}
	if s.Language == "" {
		s.Language = defaultLanguage
	}
	invalid := func(code, format string, a ...any) (Settings, error) {
		return s, &InvalidError{Code: code, Message: fmt.Sprintf(format, a...)}
	}
	if s.Mode != ModeOwn && s.Mode != ModeSame && s.Mode != ModeProse {
		return invalid("sample_mode_invalid", "mode must be own, same or prose")
	}
	if !known(s.Language) {
		return invalid("sample_language_invalid", "unknown language %q", s.Language)
	}
	if utf8.RuneCountInString(s.Text) > MaxText {
		return invalid("sample_text_too_long", "the text is longer than %d characters", MaxText)
	}
	if utf8.RuneCountInString(s.Prose) > MaxProse {
		return invalid("sample_prose_too_long", "the long text is longer than %d characters", MaxProse)
	}
	if s.ChunkChars < MinChunk || s.ChunkChars > MaxChunk {
		return invalid("sample_chunk_invalid", "characters per voice must be between %d and %d", MinChunk, MaxChunk)
	}
	if s.Mode == ModeSame && s.Text == "" {
		return invalid("sample_text_required", "enter the text every voice should say")
	}
	if s.Mode == ModeProse && s.Prose == "" {
		return invalid("sample_prose_required", "enter the long text to split between the voices")
	}
	return s, nil
}

func known(language string) bool {
	for _, l := range Languages {
		if l == language {
			return true
		}
	}
	return false
}

type Voice struct {
	ID       string
	Name     string
	Language string
	Preset   bool
}

func (s Settings) Covers(v Voice) bool {
	if s.Mode == ModeOwn || (v.Preset && !s.IncludePreset) {
		return false
	}
	return !s.OnlyLanguage || strings.EqualFold(v.Language, s.Language)
}

func (s Settings) Chunks() []string {
	switch s.Mode {
	case ModeSame:
		return []string{s.Text}
	case ModeProse:
		return Split(s.Prose, s.ChunkChars)
	}
	return nil
}

type Assignment struct {
	Voice Voice
	Text  string
}

func (s Settings) Plan(voices []Voice) []Assignment {
	chunks := s.Chunks()
	var out []Assignment
	if len(chunks) == 0 {
		return out
	}
	for _, v := range Ordered(voices) {
		if s.Covers(v) {
			out = append(out, Assignment{Voice: v, Text: chunks[len(out)%len(chunks)]})
		}
	}
	return out
}

func Ordered(voices []Voice) []Voice {
	out := append([]Voice(nil), voices...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(DisplayName(out[i])), strings.ToLower(DisplayName(out[j]))
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func DisplayName(v Voice) string {
	if v.Name != "" && v.Name != v.ID {
		return v.Name
	}
	if _, rest, ok := strings.Cut(v.ID, "_"); ok && rest != "" {
		words := strings.Split(rest, "_")
		for i, w := range words {
			if w != "" {
				r := []rune(w)
				r[0] = unicode.ToUpper(r[0])
				words[i] = string(r)
			}
		}
		return strings.Join(words, " ")
	}
	return v.ID
}

type Store struct {
	mu   sync.Mutex
	path string
	cur  Settings
}

func Open(dataDir string) (*Store, error) {
	st := &Store{path: filepath.Join(dataDir, settingsFile), cur: Default()}
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sample settings: %w", err)
	}
	if err := json.Unmarshal(b, &st.cur); err != nil {
		return nil, fmt.Errorf("parse sample settings: %w", err)
	}
	if st.cur, err = st.cur.Normalized(); err != nil {
		return nil, fmt.Errorf("sample settings: %w", err)
	}
	return st, nil
}

func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.cur.clone()
}

func (st *Store) Update(change func(*Settings)) (Settings, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	next := st.cur.clone()
	change(&next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return st.cur.clone(), err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return st.cur.clone(), fmt.Errorf("save sample settings: %w", err)
	}
	if err := os.Rename(tmp, st.path); err != nil {
		return st.cur.clone(), fmt.Errorf("save sample settings: %w", err)
	}
	st.cur = next
	return next.clone(), nil
}

func (s Settings) clone() Settings {
	if s.Assigned != nil {
		m := make(map[string]string, len(s.Assigned))
		for k, v := range s.Assigned {
			m[k] = v
		}
		s.Assigned = m
	}
	return s
}
