package project

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Store struct {
	mu       sync.RWMutex
	projects map[string]*Project
	order    []string
	path     string
	dataDir  string
}

func NewStore(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, "projects")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		projects: map[string]*Project{},
		path:     filepath.Join(dir, "projects.json"),
		dataDir:  dir,
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc struct {
		Projects []Project `json:"projects"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range doc.Projects {
		p := doc.Projects[i]
		s.projects[p.ID] = &p
		s.order = append(s.order, p.ID)
	}
	s.pruneLocked()
	return nil
}

func (s *Store) flush() error {
	s.mu.RLock()
	projects := make([]Project, 0, len(s.order))
	for _, id := range s.order {
		if p, ok := s.projects[id]; ok {
			projects = append(projects, *p)
		}
	}
	s.mu.RUnlock()

	doc := struct {
		Projects []Project `json:"projects"`
	}{Projects: projects}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) pruneLocked() {
	cutoff := time.Now().Add(-Retention)
	kept := s.order[:0]
	for _, id := range s.order {
		p := s.projects[id]
		if p.CreatedAt.Before(cutoff) {
			delete(s.projects, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
	sort.SliceStable(s.order, func(i, k int) bool {
		return s.projects[s.order[i]].CreatedAt.Before(s.projects[s.order[k]].CreatedAt)
	})
}

func (s *Store) Create(name string) (Project, error) {
	if len(name) > MaxNameLen {
		name = name[:MaxNameLen]
	}
	now := time.Now()
	p := Project{
		ID:         newID(),
		Name:       name,
		CreatedAt:  now,
		ModifiedAt: now,
		Clips:      []Clip{},
	}
	s.mu.Lock()
	s.projects[p.ID] = &p
	s.order = append(s.order, p.ID)
	s.pruneLocked()
	s.mu.Unlock()
	if err := s.flush(); err != nil {
		return Project{}, err
	}
	return p, nil
}

func (s *Store) Get(id string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.projects[id]
	if !ok {
		return Project{}, false
	}
	return *p, true
}

func (s *Store) List() []Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Project, 0, len(s.order))
	for i := len(s.order) - 1; i >= 0; i-- {
		if p, ok := s.projects[s.order[i]]; ok {
			out = append(out, *p)
		}
	}
	return out
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	if _, ok := s.projects[id]; !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	delete(s.projects, id)
	next := s.order[:0]
	for _, x := range s.order {
		if x != id {
			next = append(next, x)
		}
	}
	s.order = next
	s.mu.Unlock()
	return s.flush()
}

func (s *Store) Rename(id, name string) error {
	if len(name) > MaxNameLen {
		name = name[:MaxNameLen]
	}
	s.mu.Lock()
	p, ok := s.projects[id]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	p.Name = name
	p.ModifiedAt = time.Now()
	s.mu.Unlock()
	return s.flush()
}

func (s *Store) SetClips(id string, clips []Clip) error {
	s.mu.Lock()
	p, ok := s.projects[id]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	p.Clips = clips
	p.ModifiedAt = time.Now()
	s.mu.Unlock()
	return s.flush()
}

func (s *Store) AddClip(id string, clip Clip) (Clip, error) {
	if clip.ID == "" {
		clip.ID = newClipID()
	}
	if clip.Volume == 0 {
		clip.Volume = 1.0
	}
	s.mu.Lock()
	p, ok := s.projects[id]
	if !ok {
		s.mu.Unlock()
		return Clip{}, ErrNotFound
	}
	p.Clips = append(p.Clips, clip)
	p.ModifiedAt = time.Now()
	s.mu.Unlock()
	if err := s.flush(); err != nil {
		return Clip{}, err
	}
	return clip, nil
}

func (s *Store) UpdateClip(projectID, clipID string, fn func(*Clip)) error {
	s.mu.Lock()
	p, ok := s.projects[projectID]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	for i := range p.Clips {
		if p.Clips[i].ID == clipID {
			fn(&p.Clips[i])
			p.ModifiedAt = time.Now()
			s.mu.Unlock()
			return s.flush()
		}
	}
	s.mu.Unlock()
	return ErrClipNotFound
}

func (s *Store) SetAlignment(projectID, clipID string, words []Word) error {
	return s.UpdateClip(projectID, clipID, func(c *Clip) {
		c.Alignment = words
	})
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "p" + hex.EncodeToString(b)
}

func newClipID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "c" + hex.EncodeToString(b)
}

var (
	ErrNotFound     = errors.New("project not found")
	ErrClipNotFound = errors.New("clip not found")
)
