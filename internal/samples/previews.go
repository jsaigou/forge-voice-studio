package samples

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const packFile = "preview-pack.json"

type Line struct {
	Text     string `json:"text"`
	Language string `json:"language"`
}

type PackEntry struct {
	Lang       string `json:"lang"`
	En         string `json:"en"`
	Translated string `json:"translated,omitempty"`
}

type Pack struct {
	Voices map[string]PackEntry `json:"voices"`
}

var neutral = map[string]struct{ code, name, text string }{
	"a": {"en", "English", "Hello, and welcome. This is how I sound when I read to you."},
	"b": {"en", "English", "Hello, and welcome. This is how I sound when I read to you."},
	"e": {"es", "Spanish", "Hola, te doy la bienvenida. Así suena mi voz cuando leo para ti."},
	"f": {"fr", "French", "Bonjour et bienvenue. Voici ma voix quand je vous fais la lecture."},
	"h": {"hi", "Hindi", "नमस्ते, आपका स्वागत है। पढ़कर सुनाते समय मेरी आवाज़ कुछ ऐसी होती है।"},
	"i": {"it", "Italian", "Ciao e benvenuti. Questa è la mia voce quando leggo per voi."},
	"j": {"ja", "Japanese", "こんにちは、ようこそ。これが、私が読み上げるときの声です。"},
	"p": {"pt", "Portuguese", "Olá, boas-vindas. É assim que a minha voz soa quando leio para você."},
	"z": {"zh", "Chinese", "你好，欢迎。这就是我朗读时的声音。"},
}

func PresetLanguage(id string) string {
	if id != "" {
		if n, ok := neutral[id[:1]]; ok {
			return n.name
		}
	}
	return defaultLanguage
}

func DefaultSentence(language, english string) string {
	if language == defaultLanguage {
		return english
	}
	for _, n := range neutral {
		if n.name == language {
			return n.text
		}
	}
	return english
}

func LoadPack(dataDir string) (Pack, error) {
	var p Pack
	b, err := os.ReadFile(filepath.Join(dataDir, packFile))
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, fmt.Errorf("read preview pack: %w", err)
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return Pack{}, fmt.Errorf("parse preview pack: %w", err)
	}
	return p, nil
}

func (p Pack) Lines(id string) []Line {
	if e, ok := p.Voices[id]; ok && e.En != "" {
		if e.Lang != "" && e.Lang != "en" && e.Translated != "" {
			return []Line{{Text: e.Translated, Language: e.Lang}, {Text: e.En, Language: "en"}}
		}
		return []Line{{Text: e.En, Language: "en"}}
	}
	n := neutral["a"]
	if id != "" {
		if found, ok := neutral[id[:1]]; ok {
			n = found
		}
	}
	if n.code != "en" {
		return []Line{{Text: n.text, Language: n.code}, {Text: neutral["a"].text, Language: "en"}}
	}
	return []Line{{Text: neutral["a"].text, Language: "en"}}
}
