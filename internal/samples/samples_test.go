package samples

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitKeepsSentencesAndEveryWord(t *testing.T) {
	text := "One two three. Four five six! Is seven next? It costs 3.5 dollars.\nA new line without a stop\n\n\"Quoted end.\" Then more…"
	got := Split(text, 40)
	for _, c := range got {
		if utf8.RuneCountInString(c) > 40 {
			t.Errorf("chunk longer than asked: %q", c)
		}
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	if squash(strings.Join(got, " ")) != squash(text) {
		t.Fatalf("text lost or changed:\n%q", got)
	}
	if !strings.Contains(strings.Join(got, "|"), "It costs 3.5 dollars.") {
		t.Errorf("a decimal point must not end a sentence: %q", got)
	}
}

func TestSplitJapaneseWithoutAddingSpaces(t *testing.T) {
	got := Split("今日はいい天気ですね。散歩に行きましょう。お弁当も持っていきます。楽しみです！", 22)
	want := []string{"今日はいい天気ですね。散歩に行きましょう。", "お弁当も持っていきます。楽しみです！"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestSplitLongSentenceAtWordBoundaries(t *testing.T) {
	long := strings.Repeat("word ", 400)
	got := Split(long, 100)
	if len(got) < 10 {
		t.Fatalf("%d chunks", len(got))
	}
	for _, c := range got {
		if utf8.RuneCountInString(c) > 100 || strings.Contains(c, "wor ") || !strings.HasSuffix(c, "word") {
			t.Fatalf("cut inside a word: %q", c)
		}
	}
	if s := strings.Repeat("a ", 150) + "end."; len(Split(s, 100)) != 1 {
		t.Errorf("a sentence that fits one sample is kept whole")
	}
}

func voices() []Voice {
	return []Voice{
		{ID: "zed", Name: "Zed", Language: "English"},
		{ID: "ann", Name: "Ann", Language: "English"},
		{ID: "jf_alpha", Name: "jf_alpha", Language: "Japanese", Preset: true},
		{ID: "mika", Name: "Mika", Language: "Japanese"},
	}
}

func ids(a []Assignment) (out []string) {
	for _, x := range a {
		out = append(out, x.Voice.ID+"="+x.Text)
	}
	return out
}

func TestPlan(t *testing.T) {
	s := Settings{Mode: ModeSame, Text: "Hi.", Language: "English", IncludePreset: true}
	if got := ids(s.Plan(voices())); !reflect.DeepEqual(got, []string{"jf_alpha=Hi.", "ann=Hi.", "mika=Hi.", "zed=Hi."}) {
		t.Fatalf("same: %q", got)
	}
	s = Settings{Mode: ModeProse, Prose: strings.Repeat("a", 40) + ".\n" + strings.Repeat("b", 40) + ".", ChunkChars: 45, Language: "English"}
	got := s.Plan(voices())
	if len(got) != 3 || got[0].Voice.ID != "ann" || got[0].Text[0] != 'a' || got[1].Text[0] != 'b' || got[2].Text[0] != 'a' {
		t.Fatalf("prose assigns in name order, skips presets and starts again: %q", ids(got))
	}
	s = Settings{Mode: ModeSame, Text: "Hi.", Language: "Japanese", OnlyLanguage: true, IncludePreset: true}
	if got := ids(s.Plan(voices())); !reflect.DeepEqual(got, []string{"jf_alpha=Hi.", "mika=Hi."}) {
		t.Fatalf("one language: %q", got)
	}
	if got := (Settings{Mode: ModeOwn}).Plan(voices()); len(got) != 0 {
		t.Fatalf("own: %q", ids(got))
	}
}

func TestSettingsAreValidatedAndSaved(t *testing.T) {
	for _, bad := range []Settings{
		{Mode: "x"}, {Mode: ModeSame}, {Mode: ModeProse}, {Mode: ModeSame, Text: strings.Repeat("a", MaxText+1)},
		{Mode: ModeOwn, ChunkChars: 5}, {Mode: ModeOwn, Language: "Klingon"},
	} {
		if _, err := bad.Normalized(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil || st.Get().Mode != ModeOwn || !st.Get().IncludePreset {
		t.Fatalf("fresh: %v %+v", err, st.Get())
	}
	if _, err := st.Update(func(s *Settings) {
		s.Mode, s.Text, s.Assigned = ModeSame, "Hello.", map[string]string{"af_x": "Hello."}
	}); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil || again.Get().Text != "Hello." || again.Get().Assigned["af_x"] != "Hello." {
		t.Fatalf("after restart: %v %+v", err, again.Get())
	}
}

func TestPreviewPackOverridesTheBuiltInLines(t *testing.T) {
	dir := t.TempDir()
	p, err := LoadPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	if l := p.Lines("af_heart"); len(l) != 1 || l[0].Language != "en" {
		t.Fatalf("built in english: %+v", l)
	}
	if l := p.Lines("jf_alpha"); len(l) != 2 || l[0].Language != "ja" || l[1].Language != "en" {
		t.Fatalf("built in japanese: %+v", l)
	}
	body := `{"voices":{"af_heart":{"lang":"en","en":"mine"},"jf_alpha":{"lang":"ja","en":"mine en","translated":"私の"}}}`
	if err := os.WriteFile(filepath.Join(dir, "preview-pack.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err = LoadPack(dir)
	if err != nil || p.Lines("af_heart")[0].Text != "mine" || p.Lines("jf_alpha")[0].Text != "私の" || p.Lines("bf_new")[0].Text == "mine" {
		t.Fatalf("pack: %v %+v", err, p)
	}
	if err := os.WriteFile(filepath.Join(dir, "preview-pack.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPack(dir); err == nil {
		t.Fatal("a broken pack must be reported")
	}
}

func TestPresetNamesReadAsInTheApp(t *testing.T) {
	for in, want := range map[Voice]string{{ID: "af_heart", Name: "af_heart"}: "Heart", {ID: "am_big_jo"}: "Big Jo", {ID: "ann", Name: "Ann B"}: "Ann B", {ID: "solo"}: "solo"} {
		if got := DisplayName(in); got != want {
			t.Errorf("%+v: %q", in, got)
		}
	}
}
