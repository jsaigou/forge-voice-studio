package batch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jsaigou/forge-voice-studio/internal/style"
)

// A turn is generated one sentence at a time. Style tags can span several sentences, and cut naively a tag would be left open in one chunk and closed in the next,
// losing its effect on the second. So a turn that has tags is parsed by the node (which owns the grammar), split on the tag-free text, and each chunk is written
// out again with the tags that overlap it, clipped to the chunk. A line-level tag (age) is repeated on every chunk, because it applies to the whole turn.

// Use is one tag found by the node's parser: Start and End are code-point offsets into Spoken.
type Use struct {
	Name     string  `json:"name"`
	Tag      string  `json:"tag"`
	Strength float64 `json:"strength"`
	Scope    string  `json:"scope"`
	Start    int     `json:"start"`
	End      int     `json:"end"`
}

// ParseInfo is what the node's parser says about a text.
type ParseInfo struct {
	Spoken  string `json:"spoken"`
	HasTags bool   `json:"has_tags"`
	Uses    []Use  `json:"uses"`
}

// SetStyler gives the processor what it needs to carry style through a batch: the defaults for a voice, and the node's parser. Without it a batch behaves as before.
func (p *Processor) SetStyler(defaults func(voice string) *style.Defaults, parse func(ctx context.Context, node, text string) (*ParseInfo, bool)) {
	p.styleFor, p.parse = defaults, parse
}

func tagText(u Use, closing bool) string {
	if closing {
		return "</" + u.Name + ">"
	}
	if u.Strength == 1 {
		return "<" + u.Name + ">"
	}
	return fmt.Sprintf("<%s:%g>", u.Name, u.Strength)
}

type marker struct {
	pos   int
	close bool
	order int
	text  string
}

// chunkTagged splits parsed text into sentences and writes each back with the tags that overlap it.
func chunkTagged(info ParseInfo) []string {
	sentences := splitSentences(info.Spoken)
	if len(sentences) == 0 {
		return nil
	}
	runes := []rune(info.Spoken)
	var lineTags string
	for _, u := range info.Uses {
		if u.Scope == "line" {
			lineTags += tagText(u, false)
		}
	}
	var out []string
	cursor := 0
	for _, s := range sentences {
		rest := string(runes[cursor:])
		i := strings.Index(rest, s)
		if i < 0 { // cannot happen for text from the same splitter; fail safe and keep the turn whole
			return nil
		}
		a := cursor + utf8.RuneCountInString(rest[:i])
		b := a + utf8.RuneCountInString(s)
		cursor = b

		var marks []marker
		for k, u := range info.Uses {
			if u.Scope == "line" || u.End <= a || u.Start >= b {
				continue
			}
			os, oe := u.Start, u.End
			if os < a {
				os = a
			}
			if oe > b {
				oe = b
			}
			marks = append(marks, marker{pos: os - a, order: k, text: tagText(u, false)}, marker{pos: oe - a, close: true, order: -k, text: tagText(u, true)})
		}
		sort.SliceStable(marks, func(x, y int) bool {
			if marks[x].pos != marks[y].pos {
				return marks[x].pos < marks[y].pos
			}
			if marks[x].close != marks[y].close {
				return marks[x].close // at one position the closes come before the opens
			}
			return marks[x].order < marks[y].order
		})
		var sb strings.Builder
		sb.WriteString(lineTags)
		cr := []rune(s)
		mi := 0
		for pos := 0; pos <= len(cr); pos++ {
			for mi < len(marks) && marks[mi].pos == pos {
				sb.WriteString(marks[mi].text)
				mi++
			}
			if pos < len(cr) {
				sb.WriteRune(cr[pos])
			}
		}
		out = append(out, sb.String())
	}
	return out
}
