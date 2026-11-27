package batch

import (
	"regexp"
	"strings"
	"testing"
)

func TestChunkTaggedKeepsATagThatSpansSentences(t *testing.T) {
	info := ParseInfo{
		Spoken:  "One here. Two there. Three now.",
		HasTags: true,
		Uses:    []Use{{Name: "sad", Tag: "sad", Strength: 1, Scope: "span", Start: 4, End: 20}}, // "here. Two there."
	}
	got := chunkTagged(info)
	want := []string{"One <sad>here.</sad>", "<sad>Two there.</sad>", "Three now."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestChunkTaggedKeepsStrengthNestingAndLineTags(t *testing.T) {
	info := ParseInfo{
		Spoken:  "Aa bb. Cc dd.",
		HasTags: true,
		Uses: []Use{
			{Name: "age", Tag: "age", Strength: 1.5, Scope: "line", Start: -1, End: -1},
			{Name: "happy", Tag: "happy", Strength: 2, Scope: "span", Start: 0, End: 13},
			{Name: "whisper", Tag: "whisper", Strength: 1, Scope: "span", Start: 3, End: 5},
		},
	}
	got := chunkTagged(info)
	want := []string{"<age:1.5><happy:2>Aa <whisper>bb</whisper>.</happy>", "<age:1.5><happy:2>Cc dd.</happy>"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestChunkTaggedUsesCodePointOffsets(t *testing.T) {
	// 今日は晴れです。 is 8 code points; the tag covers the second sentence only.
	info := ParseInfo{Spoken: "今日は晴れです。とても嬉しい！", HasTags: true, Uses: []Use{{Name: "happy", Tag: "happy", Strength: 1, Scope: "span", Start: 8, End: 15}}}
	got := chunkTagged(info)
	for _, c := range got {
		if strings.Count(c, "<happy>") != strings.Count(c, "</happy>") {
			t.Errorf("unbalanced chunk %q", c)
		}
	}
	if len(got) == 0 || !strings.Contains(strings.Join(got, ""), "<happy>とても嬉しい！</happy>") {
		t.Errorf("got %q", got)
	}
}

// Every chunk must be balanced, and joining the chunks with the tags removed must give back the spoken text (nothing lost, nothing duplicated).
func TestChunkTaggedIsBalancedAndLossless(t *testing.T) {
	spoken := "First thing. Second thing! Third one? Fourth and last."
	tagRE := regexp.MustCompile(`</?[a-z]+(:[0-9.]+)?>`)
	for a := 0; a < len(spoken); a += 7 {
		for b := a + 1; b <= len(spoken); b += 11 {
			info := ParseInfo{Spoken: spoken, HasTags: true, Uses: []Use{{Name: "sad", Tag: "sad", Strength: 1, Scope: "span", Start: a, End: b}}}
			got := chunkTagged(info)
			var joined []string
			for _, c := range got {
				if strings.Count(c, "<sad>") != strings.Count(c, "</sad>") {
					t.Fatalf("[%d,%d): unbalanced chunk %q", a, b, c)
				}
				joined = append(joined, tagRE.ReplaceAllString(c, ""))
			}
			if strings.Join(joined, " ") != strings.Join(splitSentences(spoken), " ") {
				t.Fatalf("[%d,%d): text changed: %q", a, b, joined)
			}
		}
	}
}

func TestChunkTaggedWithoutTagsIsTheSentences(t *testing.T) {
	info := ParseInfo{Spoken: "One. Two."}
	if got := chunkTagged(info); strings.Join(got, "|") != "One.|Two." {
		t.Errorf("%q", got)
	}
}
