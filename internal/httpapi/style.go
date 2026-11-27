package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/batch"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/style"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

// Style: the settings live here (a global set and one per voice); the tag grammar lives on the node, and this server asks the node to parse. A node without the
// endpoints (an older forge-tts) answers "no style support": the controls hide and tagged text is left alone.

const styleUnsupported = "this node does not support style tags"

func (s *Server) styleProvider() (provider.StyleProvider, bool) {
	sp, ok := s.provider.(provider.StyleProvider)
	return sp, ok
}

// mergedStyle is the defaults that travel with a request for voiceID: the global set with the voice's own laid over it. Nil when nothing is set.
func (s *Server) mergedStyle(voiceID string) *style.Defaults {
	var own *style.Defaults
	if e, ok := s.registry.Get(voiceID); ok {
		own = e.Style
	}
	return style.Merge(s.styleStore.Get(), own)
}

// spokenText is what the node will speak for text: with the tags removed. It asks the node, so the answer always agrees with what is spoken. Text without a "<" is
// returned as it is without a call; a node that cannot parse leaves the text alone.
func (s *Server) spokenText(ctx context.Context, node, text string) string {
	if !strings.Contains(text, "<") {
		return text
	}
	sp, ok := s.styleProvider()
	if !ok {
		return text
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, ok, err := sp.StyleParse(cctx, node, text, nil)
	if err != nil || !ok {
		return text
	}
	var out struct {
		Spoken string `json:"spoken"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Spoken == "" {
		return text
	}
	return out.Spoken
}

func (s *Server) handleStyleVocabulary(w http.ResponseWriter, r *http.Request) {
	sp, ok := s.styleProvider()
	if !ok {
		writeErr(w, http.StatusNotImplemented, styleUnsupported, "style_unsupported")
		return
	}
	node := s.nodeOrDefault(r.URL.Query().Get("node"))
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	raw, ok, err := sp.StyleVocabulary(ctx, node)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "could not read the tag vocabulary: "+err.Error(), "node_error")
		return
	}
	if !ok {
		writeErr(w, http.StatusNotImplemented, styleUnsupported, "style_unsupported")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

// handleStyleParse parses text on the node with the defaults of a voice (or the ones the editor is showing). The answer is the node's own JSON.
func (s *Server) handleStyleParse(w http.ResponseWriter, r *http.Request) {
	sp, ok := s.styleProvider()
	if !ok {
		writeErr(w, http.StatusNotImplemented, styleUnsupported, "style_unsupported")
		return
	}
	var body struct {
		Text  string          `json:"text"`
		Voice string          `json:"voice"`
		Node  string          `json:"node"`
		Style *style.Defaults `json:"style"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	if len(body.Text) > 20000 {
		writeErr(w, http.StatusBadRequest, "text is too long", "")
		return
	}
	d := body.Style
	if d == nil {
		d = s.mergedStyle(strings.ToLower(strings.TrimSpace(body.Voice)))
	} else {
		if err := d.Validate(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error(), "invalid_style")
			return
		}
		d = style.Merge(s.styleStore.Get(), d)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	raw, ok, err := sp.StyleParse(ctx, s.nodeOrDefault(body.Node), body.Text, d)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "could not parse: "+err.Error(), "node_error")
		return
	}
	if !ok {
		writeErr(w, http.StatusNotImplemented, styleUnsupported, "style_unsupported")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

func (s *Server) handleStyleDefaultsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"defaults": s.styleStore.Get()})
}

func (s *Server) handleStyleDefaultsPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Defaults *style.Defaults `json:"defaults"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	if err := s.styleStore.Put(body.Defaults); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error(), "invalid_style")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaults": s.styleStore.Get()})
}

func (s *Server) handleVoiceStyleGet(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice '"+id+"' not found", "not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"style": e.Style, "global": s.styleStore.Get()})
}

func (s *Server) handleVoiceStylePut(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	var body struct {
		Style *style.Defaults `json:"style"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	switch err := s.registry.SetStyle(id, body.Style); {
	case err == voice.ErrNotFound:
		writeErr(w, http.StatusNotFound, "voice '"+id+"' not found", "not_found")
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err.Error(), "invalid_style")
		return
	}
	e, _ := s.registry.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"style": e.Style})
}

// handleStylePreview speaks a short line in a voice with the style the editor is showing (not yet saved) laid over the global defaults, so a setting is heard before
// it is kept. The answer is the WAV itself.
func (s *Server) handleStylePreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Voice    string          `json:"voice"`
		Text     string          `json:"text"`
		Language string          `json:"language"`
		Node     string          `json:"node"`
		Style    *style.Defaults `json:"style"`
		Global   bool            `json:"global"` // the editor is showing the global set: use Style alone, not merged over itself
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	id := strings.ToLower(strings.TrimSpace(body.Voice))
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice '"+id+"' not found", "not_found")
		return
	}
	if err := body.Style.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error(), "invalid_style")
		return
	}
	var merged *style.Defaults
	switch {
	case body.Style == nil:
		merged = s.mergedStyle(id)
	case body.Global:
		own := e.Style
		merged = style.Merge(body.Style, own)
	default:
		merged = style.Merge(s.styleStore.Get(), body.Style)
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		text = "Hello there. It's lovely to finally meet you, how have you been?"
	}
	lang := body.Language
	if lang == "" {
		lang = e.Language
	}
	if lang == "" {
		lang = voice.DefaultLanguage
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	data, err := s.provider.Generate(ctx, s.nodeOrDefault(body.Node), provider.GenerateRequest{Input: text, Voice: id, Language: lang, Format: "wav", Tier: voice.TierForVoice(id), Style: merged})
	if err != nil {
		writeErr(w, http.StatusBadGateway, "preview failed: "+err.Error(), "generation_error")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}

// parseForBatch is the node's parse of a turn, in the shape the batch processor splits on. ok is false when the node cannot parse (the batch then splits as before).
func (s *Server) parseForBatch(ctx context.Context, node, text string) (*batch.ParseInfo, bool) {
	sp, ok := s.styleProvider()
	if !ok {
		return nil, false
	}
	raw, ok, err := sp.StyleParse(ctx, node, text, nil)
	if err != nil || !ok {
		return nil, false
	}
	var info batch.ParseInfo
	if json.Unmarshal(raw, &info) != nil {
		return nil, false
	}
	return &info, true
}
