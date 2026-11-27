package samples

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	sentenceEnd = ".!?…。！？"
	closing     = "\"'”’」』）)]"
)

func Split(text string, target int) []string {
	var units []string
	for _, line := range strings.Split(text, "\n") {
		for _, s := range sentences(line) {
			units = append(units, fit(s, target)...)
		}
	}
	var out []string
	cur := ""
	for _, u := range units {
		joined := join(cur, u)
		if cur != "" && utf8.RuneCountInString(joined) > target {
			out = append(out, cur)
			joined = u
		}
		cur = joined
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func sentences(line string) []string {
	r := []rune(line)
	var out []string
	start := 0
	for i := 0; i < len(r); i++ {
		if !strings.ContainsRune(sentenceEnd, r[i]) {
			continue
		}
		j := i + 1
		for j < len(r) && (strings.ContainsRune(sentenceEnd, r[j]) || strings.ContainsRune(closing, r[j])) {
			j++
		}
		if j < len(r) && !unicode.IsSpace(r[j]) && !wide(r[i]) {
			i = j - 1
			continue
		}
		out = appendTrimmed(out, string(r[start:j]))
		start, i = j, j-1
	}
	return appendTrimmed(out, string(r[start:]))
}

func fit(sentence string, target int) []string {
	if utf8.RuneCountInString(sentence) <= max(target, MaxChunk) {
		return []string{sentence}
	}
	r := []rune(sentence)
	var out []string
	for len(r) > target {
		cut := target
		for i := target; i > target/2; i-- {
			if unicode.IsSpace(r[i-1]) || strings.ContainsRune(",;:、，；：", r[i-1]) {
				cut = i
				break
			}
		}
		out = appendTrimmed(out, string(r[:cut]))
		r = r[cut:]
	}
	return appendTrimmed(out, string(r))
}

func appendTrimmed(out []string, s string) []string {
	if s = strings.TrimSpace(s); s != "" {
		out = append(out, s)
	}
	return out
}

func wide(r rune) bool { return strings.ContainsRune("。！？", r) }

func join(a, b string) string {
	if a == "" {
		return b
	}
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	if cjk(last) || cjk(first) {
		return a + b
	}
	return a + " " + b
}

func cjk(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xff65)
}
