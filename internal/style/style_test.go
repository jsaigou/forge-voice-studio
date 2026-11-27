package style

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func f(x float64) *float64 { return &x }

func TestMerge(t *testing.T) {
	g := &Defaults{Age: f(0.5), Base: []BaseTag{{"serene", 1}}, Mult: map[string]float64{"angry": 0.5, "sad": 1}, Disabled: []string{"loud"}, Rate: f(14)}
	for name, tc := range map[string]struct {
		global, voice *Defaults
		want          *Defaults
	}{
		"nothing":                 {nil, nil, nil},
		"global only":             {g, nil, g},
		"voice only":              {nil, &Defaults{Age: f(1)}, &Defaults{Age: f(1)}},
		"voice age and rate win":  {g, &Defaults{Age: f(-1), Rate: f(17)}, &Defaults{Age: f(-1), Base: g.Base, Mult: g.Mult, Disabled: g.Disabled, Rate: f(17)}},
		"voice baseline replaces": {g, &Defaults{Base: []BaseTag{{"happy", 0.5}}}, &Defaults{Age: f(0.5), Base: []BaseTag{{"happy", 0.5}}, Mult: g.Mult, Disabled: g.Disabled, Rate: f(14)}},
		"an empty baseline clears the global one": {g, &Defaults{Base: []BaseTag{}}, &Defaults{Age: f(0.5), Base: []BaseTag{}, Mult: g.Mult, Disabled: g.Disabled, Rate: f(14)}},
		"multipliers merge per tag":               {g, &Defaults{Mult: map[string]float64{"angry": 0.2, "happy": 2}}, &Defaults{Age: f(0.5), Base: g.Base, Mult: map[string]float64{"angry": 0.2, "sad": 1, "happy": 2}, Disabled: g.Disabled, Rate: f(14)}},
		"disabled lists add up":                   {g, &Defaults{Disabled: []string{"age", "loud"}}, &Defaults{Age: f(0.5), Base: g.Base, Mult: g.Mult, Disabled: []string{"age", "loud"}, Rate: f(14)}},
	} {
		got := Merge(tc.global, tc.voice)
		if !reflect.DeepEqual(got, tc.want) {
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(tc.want)
			t.Errorf("%s:\n got  %s\n want %s", name, gb, wb)
		}
	}
}

func TestMergeDoesNotAliasItsInputs(t *testing.T) {
	g := &Defaults{Mult: map[string]float64{"angry": 0.5}, Base: []BaseTag{{"serene", 1}}}
	out := Merge(g, &Defaults{Mult: map[string]float64{"sad": 2}})
	out.Mult["angry"] = 9
	out.Base[0].Strength = 9
	if g.Mult["angry"] != 0.5 || g.Base[0].Strength != 1 {
		t.Errorf("the merge result shares memory with the global defaults: %+v", g)
	}
}

func TestValidate(t *testing.T) {
	long := make([]BaseTag, 7)
	for i := range long {
		long[i] = BaseTag{"happy", 1}
	}
	for name, d := range map[string]*Defaults{
		"age too high":        {Age: f(3.5)},
		"rate too low":        {Rate: f(2)},
		"rate too high":       {Rate: f(40)},
		"bad tag name":        {Base: []BaseTag{{"Happy!", 1}}},
		"strength too big":    {Base: []BaseTag{{"happy", 9}}},
		"too many base tags":  {Base: long},
		"bad multiplier key":  {Mult: map[string]float64{"a b": 1}},
		"multiplier too big":  {Mult: map[string]float64{"happy": 9}},
		"negative multiplier": {Mult: map[string]float64{"happy": -1}},
		"bad disabled name":   {Disabled: []string{"../x"}},
	} {
		if d.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	ok := &Defaults{Age: f(-1.5), Rate: f(14), Base: []BaseTag{{"serene", 0.5}}, Mult: map[string]float64{"angry": 0.5}, Disabled: []string{"age"}}
	if err := ok.Validate(); err != nil {
		t.Errorf("a good set was refused: %v", err)
	}
}

func TestStorePersistsAndClears(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil || s.Get() != nil {
		t.Fatalf("fresh store: %v %v", s.Get(), err)
	}
	d := &Defaults{Age: f(1), Base: []BaseTag{}, Mult: map[string]float64{"sad": 0.5}}
	if err := s.Put(d); err != nil {
		t.Fatal(err)
	}
	s2, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Get(); got == nil || *got.Age != 1 || got.Mult["sad"] != 0.5 || got.Base == nil {
		t.Errorf("reloaded %+v: an explicit empty baseline must survive a round trip", got)
	}
	if err := s.Put(&Defaults{Age: f(9)}); err == nil {
		t.Error("an invalid set was stored")
	}
	if err := s.Put(nil); err != nil || s.Get() != nil {
		t.Errorf("clear: %v %v", s.Get(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "style_defaults.json")); !os.IsNotExist(err) {
		t.Errorf("clearing must remove the file: %v", err)
	}
}

func TestStoreRefusesACorruptFileRatherThanReplacingIt(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "style_defaults.json"), []byte("{not json"), 0o644)
	if _, err := OpenStore(dir); err == nil {
		t.Error("a corrupt settings file was silently ignored")
	}
}
