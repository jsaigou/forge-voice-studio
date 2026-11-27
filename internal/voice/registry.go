package voice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/style"
)

type Registry struct {
	mu       sync.RWMutex
	voices   []Entry
	path     string
	audioDir string
}

func NewRegistry(dataDir string) (*Registry, error) {
	r := &Registry{
		path:     filepath.Join(dataDir, "voices.json"),
		audioDir: filepath.Join(dataDir, "audio"),
	}
	if err := os.MkdirAll(r.audioDir, 0o755); err != nil {
		return nil, err
	}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) load() error {
	b, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		r.voices = []Entry{}
		return nil
	}
	if err != nil {
		return err
	}
	var doc struct {
		Voices []Entry `json:"voices"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	if doc.Voices == nil {
		doc.Voices = []Entry{}
	}
	r.voices = doc.Voices
	return nil
}

func (r *Registry) flush() error {
	doc := struct {
		Voices []Entry `json:"voices"`
	}{Voices: r.voices}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *Registry) List() []Entry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Entry, len(r.voices))
	copy(out, r.voices)
	return out
}

func (r *Registry) Get(id string) (Entry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, v := range r.voices {
		if v.ID == id {
			return v, true
		}
	}
	return Entry{}, false
}

var ErrExists = errors.New("voice id already exists")
var ErrNotFound = errors.New("voice not found")

func (r *Registry) Add(e Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.voices {
		if v.ID == e.ID {
			return ErrExists
		}
	}
	if e.Language == "" {
		e.Language = DefaultLanguage
	}
	r.voices = append(r.voices, e)
	return r.flush()
}

func (r *Registry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.voices[:0]
	removed := false
	for _, v := range r.voices {
		if v.ID == id {
			removed = true
			continue
		}
		next = append(next, v)
	}
	if !removed {
		return ErrNotFound
	}
	r.voices = next
	if err := r.flush(); err != nil {
		return err
	}
	for _, p := range r.allAudioFor(id) {
		_ = os.Remove(p)
	}
	return nil
}

func (r *Registry) Has(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, v := range r.voices {
		if v.ID == id {
			return true
		}
	}
	return false
}

func (r *Registry) ImportRemote(id, name, vtype, language, instruct, refText, sampleText string, xVectorOnly bool, engine string) error {
	if r.Has(id) {
		return ErrExists
	}
	entry := Entry{
		ID:         id,
		Name:       name,
		Type:       Type(vtype),
		Language:   language,
		SampleText: sampleText,
	}
	if ValidEngineName(engine) {
		entry.Engine = engine // a voice found on a node keeps the engine the node says it is bound to
	}
	if entry.Language == "" {
		entry.Language = DefaultLanguage
	}
	if entry.SampleText == "" {
		entry.SampleText = DefaultSampleText
	}
	if vtype == string(TypeDesign) && instruct != "" {
		entry.Design = &Design{Instruct: instruct}
	}
	if vtype == string(TypeClone) {
		entry.Clone = &Clone{
			RefAudio:    id + ".wav",
			RefText:     refText,
			XVectorOnly: xVectorOnly,
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.voices = append(r.voices, entry)
	return r.flush()
}

func (r *Registry) SetSampleText(id, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			r.voices[i].SampleText = text
			return r.flush()
		}
	}
	return ErrNotFound
}

// SetRightsNote sets or clears (empty string) the rights/consent follow-up
// note on a cloned voice. Returns an error if id isn't a clone-type entry.
func (r *Registry) SetRightsNote(id, note string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			if r.voices[i].Clone == nil {
				return fmt.Errorf("voice %q is not a clone", id)
			}
			r.voices[i].Clone.RightsNote = note
			return r.flush()
		}
	}
	return ErrNotFound
}

// SetStyle sets a voice's own style settings; a nil or empty set clears them.
func (r *Registry) SetStyle(id string, d *style.Defaults) error {
	if err := d.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			if d.IsZero() {
				r.voices[i].Style = nil
			} else {
				r.voices[i].Style = d.Clone()
			}
			return r.flush()
		}
	}
	return ErrNotFound
}

func (r *Registry) SetDeployed(id, node string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			r.voices[i].DeployedTo = withKey(r.voices[i].DeployedTo, node, int(time.Now().Unix()))
			r.voices[i].Pending = withoutKey(r.voices[i].Pending, node)
			return r.flush()
		}
	}
	return ErrNotFound
}

func (r *Registry) SetDeployFailed(id, node, code string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			r.voices[i].Pending = withKey(r.voices[i].Pending, node, code)
			return r.flush()
		}
	}
	return ErrNotFound
}

func withKey[V any](m map[string]V, k string, v V) map[string]V {
	out := make(map[string]V, len(m)+1)
	for key, val := range m {
		out[key] = val
	}
	out[k] = v
	return out
}

func withoutKey[V any](m map[string]V, k string) map[string]V {
	if _, has := m[k]; !has {
		return m
	}
	out := make(map[string]V, len(m))
	for key, val := range m {
		if key != k {
			out[key] = val
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (r *Registry) AudioDir() string { return r.audioDir }

func (r *Registry) SamplePath(id string) string   { return filepath.Join(r.audioDir, id+"_sample.wav") }
func (r *Registry) RefAudioPath(id string) string { return filepath.Join(r.audioDir, id+".wav") }

func (r *Registry) SampleExists(id string) bool {
	if _, err := os.Stat(r.SamplePath(id)); err == nil {
		return true
	}
	return false
}

func (r *Registry) SaveSample(id string, b []byte) error {
	return os.WriteFile(r.SamplePath(id), b, 0o644)
}

func (r *Registry) SaveRefAudio(id string, b []byte) error {
	return os.WriteFile(r.RefAudioPath(id), b, 0o644)
}

func (r *Registry) allAudioFor(id string) []string {
	return []string{
		r.SamplePath(id),
		r.SharedPath(id),
		r.RefAudioPath(id),
	}
}

func (r *Registry) SharedPath(id string) string { return filepath.Join(r.audioDir, id+"_shared.wav") }

func (r *Registry) AssignShared(id, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			next := SharedSample{Text: text}
			if old := r.voices[i].Shared; old != nil {
				next.Made = old.Made
			}
			r.voices[i].Shared = &next
			return r.flush()
		}
	}
	return ErrNotFound
}

func (r *Registry) SaveShared(id, text string, audio []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			if r.voices[i].Shared == nil || r.voices[i].Shared.Text != text {
				return nil
			}
			tmp := r.SharedPath(id) + ".tmp"
			if err := os.WriteFile(tmp, audio, 0o644); err != nil {
				return err
			}
			if err := os.Rename(tmp, r.SharedPath(id)); err != nil {
				return err
			}
			r.voices[i].Shared = &SharedSample{Text: text, Made: text}
			return r.flush()
		}
	}
	return ErrNotFound
}

func (r *Registry) ClearShared(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.voices {
		if r.voices[i].ID == id {
			if err := os.Remove(r.SharedPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if r.voices[i].Shared == nil {
				return nil
			}
			r.voices[i].Shared = nil
			return r.flush()
		}
	}
	return ErrNotFound
}

func (r *Registry) Rename(oldID, newID, newName string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, v := range r.voices {
		if v.ID == oldID {
			if oldID != newID {
				if !idPattern.MatchString(newID) || Reserved[newID] {
					return fmt.Errorf("invalid or reserved id: %s", newID)
				}
				for j, w := range r.voices {
					if j != i && w.ID == newID {
						return fmt.Errorf("voice id '%s' already exists", newID)
					}
				}
			}
			r.voices[i].ID = newID
			r.voices[i].Name = newName
			if r.voices[i].Clone != nil {
				oldPath := filepath.Join(r.audioDir, oldID+".wav")
				newPath := filepath.Join(r.audioDir, newID+".wav")
				if _, err := os.Stat(oldPath); err == nil {
					_ = os.Rename(oldPath, newPath)
				}
				r.voices[i].Clone.RefAudio = newID + ".wav"
			}
			if _, err := os.Stat(r.SharedPath(oldID)); err == nil && oldID != newID {
				_ = os.Rename(r.SharedPath(oldID), r.SharedPath(newID))
			}
			oldSample := r.SamplePath(oldID)
			newSample := r.SamplePath(newID)
			if _, err := os.Stat(oldSample); err == nil {
				_ = os.Rename(oldSample, newSample)
			}
			return r.flush()
		}
	}
	return ErrNotFound
}
