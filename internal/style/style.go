// Package style holds voice-studio's style settings: the defaults that travel with every generate request to the node, where forge-tts turns them and the inline
// tags in the text into steering. The grammar of the tags is not here: forge-tts owns it and voice-studio asks it to parse (POST /v1/style/parse), so the two cannot
// drift apart. What is here is the settings: a global set, a per-voice set, how they merge, and where they are stored.
package style

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
)

// BaseTag is a tag applied to the whole line as a default.
type BaseTag struct {
	Tag      string  `json:"tag"`
	Strength float64 `json:"strength"`
}

// Defaults has the same JSON as forge-tts's style defaults, so it can be sent as it is.
type Defaults struct {
	// Age is the default age setting in the tag's units (about -1.5 to +1.5; 0 is the voice as it is).
	Age *float64 `json:"age,omitempty"`
	// Base are tags applied to the whole line. A non-nil list overrides the global one entirely, so an empty list ("no baseline for this voice") is meaningful and is
	// stored as such.
	Base []BaseTag `json:"base"`
	// Mult scales a tag's strength everywhere (a voice that takes anger badly can have 0.5).
	Mult map[string]float64 `json:"mult,omitempty"`
	// Disabled tags are ignored wherever they appear for this voice.
	Disabled []string `json:"disabled,omitempty"`
	// Rate is the speaking rate in bytes of text per second; nil leaves the engine's own setting.
	Rate *float64 `json:"rate,omitempty"`
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Limits mirror what was measured safe on the engine; forge-tts clamps again, so these exist to give the operator a clear message instead of a silent change.
const (
	MaxAge     = 3.0
	MinRate    = 6.5
	MaxRate    = 29.0
	MaxMult    = 4.0
	MaxStrenth = 5.0
)

// IsZero reports whether d changes nothing.
func (d *Defaults) IsZero() bool {
	return d == nil || (d.Age == nil && d.Base == nil && len(d.Mult) == 0 && len(d.Disabled) == 0 && d.Rate == nil)
}

// Validate checks the values and the names.
func (d *Defaults) Validate() error {
	if d == nil {
		return nil
	}
	if d.Age != nil && (*d.Age < -MaxAge || *d.Age > MaxAge) {
		return fmt.Errorf("age %g is outside %g to %g", *d.Age, -MaxAge, MaxAge)
	}
	if d.Rate != nil && (*d.Rate < MinRate || *d.Rate > MaxRate) {
		return fmt.Errorf("rate %g is outside %g to %g bytes of text per second", *d.Rate, MinRate, MaxRate)
	}
	if len(d.Base) > 6 {
		return errors.New("a baseline can have at most 6 tags")
	}
	for _, b := range d.Base {
		if !nameRE.MatchString(b.Tag) {
			return fmt.Errorf("baseline tag %q is not a tag name", b.Tag)
		}
		if b.Strength < -MaxStrenth || b.Strength > MaxStrenth {
			return fmt.Errorf("baseline strength %g for %s is outside %g to %g", b.Strength, b.Tag, -MaxStrenth, MaxStrenth)
		}
	}
	if len(d.Mult) > 80 || len(d.Disabled) > 80 {
		return errors.New("too many tag settings")
	}
	for k, v := range d.Mult {
		if !nameRE.MatchString(k) {
			return fmt.Errorf("%q is not a tag name", k)
		}
		if v < 0 || v > MaxMult {
			return fmt.Errorf("multiplier %g for %s is outside 0 to %g", v, k, MaxMult)
		}
	}
	for _, k := range d.Disabled {
		if !nameRE.MatchString(k) {
			return fmt.Errorf("%q is not a tag name", k)
		}
	}
	return nil
}

// Clone returns an independent copy.
func (d *Defaults) Clone() *Defaults {
	if d == nil {
		return nil
	}
	c := *d
	if d.Age != nil {
		a := *d.Age
		c.Age = &a
	}
	if d.Rate != nil {
		r := *d.Rate
		c.Rate = &r
	}
	if d.Base != nil {
		c.Base = append([]BaseTag{}, d.Base...)
	}
	if d.Mult != nil {
		c.Mult = map[string]float64{}
		for k, v := range d.Mult {
			c.Mult[k] = v
		}
	}
	c.Disabled = append([]string(nil), d.Disabled...)
	return &c
}

// Merge combines the global defaults with a voice's own. The voice wins where it says anything: its age and rate replace the global ones, a non-nil baseline replaces
// the global baseline, its multipliers replace the global multiplier of the same tag, and the two lists of disabled tags are added. It returns nil when nothing is set,
// so a request with no style carries none.
func Merge(global, voice *Defaults) *Defaults {
	out := &Defaults{}
	if global != nil {
		out = global.Clone()
	}
	if voice != nil {
		v := voice.Clone()
		if v.Age != nil {
			out.Age = v.Age
		}
		if v.Rate != nil {
			out.Rate = v.Rate
		}
		if v.Base != nil {
			out.Base = v.Base
		}
		if len(v.Mult) > 0 {
			if out.Mult == nil {
				out.Mult = map[string]float64{}
			}
			for k, m := range v.Mult {
				out.Mult[k] = m
			}
		}
		if len(v.Disabled) > 0 {
			seen := map[string]bool{}
			for _, k := range out.Disabled {
				seen[k] = true
			}
			for _, k := range v.Disabled {
				if !seen[k] {
					out.Disabled = append(out.Disabled, k)
				}
			}
		}
	}
	sort.Strings(out.Disabled)
	if out.IsZero() {
		return nil
	}
	return out
}

// Store keeps the global defaults in <data dir>/style_defaults.json.
type Store struct {
	path string
	mu   sync.Mutex
	d    *Defaults
}

// OpenStore reads the file if there is one. A file that cannot be read or parsed is an error: the operator's settings are never silently replaced by empty ones.
func OpenStore(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "style_defaults.json")}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var d Defaults
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if err := d.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if !d.IsZero() {
		s.d = &d
	}
	return s, nil
}

// Get returns a copy of the global defaults (nil when none are set).
func (s *Store) Get() *Defaults {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.d.Clone()
}

// Put validates and stores the global defaults; a zero set removes them.
func (s *Store) Put(d *Defaults) error {
	if err := d.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.IsZero() {
		s.d = nil
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.d = d.Clone()
	return nil
}
