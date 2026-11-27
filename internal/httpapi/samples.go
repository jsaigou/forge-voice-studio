package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/samples"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

const sharedTimeout = 5 * time.Minute

type sharedRun struct {
	mu      sync.Mutex
	running bool
	again   bool
	failed  map[string]sharedFailure
}

type sharedFailure struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"-"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

func (s *Server) sampleSettings() samples.Settings {
	if s.samples == nil {
		return samples.Default()
	}
	return s.samples.Get()
}

func asCandidate(e voice.Entry) samples.Voice {
	return samples.Voice{ID: e.ID, Name: e.Name, Language: e.Language}
}

func presetCandidate(v voice.Voice) samples.Voice {
	return samples.Voice{ID: v.ID, Name: v.Name, Language: samples.PresetLanguage(v.ID), Preset: true}
}

func ownSampleText(e voice.Entry) string {
	if e.SampleText != "" && e.SampleText != voice.DefaultSampleText {
		return e.SampleText
	}
	return samples.DefaultSentence(e.Language, voice.DefaultSampleText)
}

func (s *Server) currentSample(e voice.Entry) (text, path string, exists bool) {
	if e.Shared != nil && e.Shared.Made != "" && s.sampleSettings().Covers(asCandidate(e)) {
		if _, err := os.Stat(s.registry.SharedPath(e.ID)); err == nil {
			return e.Shared.Made, s.registry.SharedPath(e.ID), true
		}
	}
	exists = s.registry.SampleExists(e.ID)
	text = e.SampleText
	if text == "" || (!exists && text == voice.DefaultSampleText) {
		text = ownSampleText(e)
	}
	return text, s.registry.SamplePath(e.ID), exists
}

func (s *Server) sharedText(e voice.Entry) (string, bool) {
	settings := s.sampleSettings()
	if !settings.Covers(asCandidate(e)) {
		return "", false
	}
	if e.Shared != nil && e.Shared.Text != "" {
		return e.Shared.Text, true
	}
	chunks := settings.Chunks()
	if len(chunks) == 0 {
		return "", false
	}
	at := 0
	if _, err := s.samples.Update(func(next *samples.Settings) { at, next.Cursor = next.Cursor, next.Cursor+1 }); err != nil {
		log.Printf("voice-studio: %v", err)
	}
	text := chunks[at%len(chunks)]
	if err := s.registry.AssignShared(e.ID, text); err != nil {
		log.Printf("voice-studio: assign a sample to %s: %v", e.ID, err)
		return "", false
	}
	return text, true
}

func (s *Server) sharedRequest(e voice.Entry, text string) provider.GenerateRequest {
	return provider.GenerateRequest{Input: text, Voice: e.ID, Language: s.sampleSettings().Language, Format: "wav"}
}

func (s *Server) enqueueShared(e voice.Entry, text string) string {
	return s.jobs.Submit(s.sharedRequest(e, text), s.nodeOrDefault(""), func(audio []byte) error {
		return s.registry.SaveShared(e.ID, text, audio)
	})
}

func (s *Server) presetPreviews(presets []voice.Voice) map[string][]samples.Line {
	settings := s.sampleSettings()
	chunks := settings.Chunks()
	out := map[string][]samples.Line{}
	var unassigned []samples.Voice
	for _, v := range presets {
		c := presetCandidate(v)
		switch {
		case !settings.Covers(c) || len(chunks) == 0:
			out[v.ID] = s.pack.Lines(v.ID)
		case settings.Assigned[v.ID] != "":
			out[v.ID] = []samples.Line{{Text: settings.Assigned[v.ID], Language: settings.Language}}
		default:
			unassigned = append(unassigned, c)
		}
	}
	for i, v := range samples.Ordered(unassigned) {
		out[v.ID] = []samples.Line{{Text: chunks[(settings.Cursor+i)%len(chunks)], Language: settings.Language}}
	}
	return out
}

func (s *Server) candidates(ctx context.Context) []samples.Voice {
	var out []samples.Voice
	for _, e := range s.registry.List() {
		out = append(out, asCandidate(e))
	}
	for _, v := range s.fastRemoteVoices(ctx) {
		out = append(out, presetCandidate(v))
	}
	return out
}

type plannedVoice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Preset bool   `json:"preset"`
	Text   string `json:"text"`
}

type samplePlan struct {
	Voices      []plannedVoice `json:"voices"`
	Total       int            `json:"total"`
	Saved       int            `json:"saved"`
	Preset      int            `json:"preset"`
	Chunks      int            `json:"chunks"`
	NotIncluded int            `json:"not_included"`
}

func planFor(settings samples.Settings, candidates []samples.Voice) samplePlan {
	out := samplePlan{Voices: []plannedVoice{}, Chunks: len(settings.Chunks()), Total: len(candidates)}
	for _, a := range settings.Plan(candidates) {
		if a.Voice.Preset {
			out.Preset++
		} else {
			out.Saved++
		}
		out.Voices = append(out.Voices, plannedVoice{ID: a.Voice.ID, Name: samples.DisplayName(a.Voice), Preset: a.Voice.Preset, Text: a.Text})
	}
	out.NotIncluded = out.Total - len(out.Voices)
	return out
}

func decodeSettings(w http.ResponseWriter, r *http.Request) (samples.Settings, bool) {
	settings := samples.Default()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&settings); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return settings, false
	}
	settings.Assigned, settings.Cursor = nil, 0
	settings, err := settings.Normalized()
	if err != nil {
		var invalid *samples.InvalidError
		if errors.As(err, &invalid) {
			writeErrCode(w, http.StatusBadRequest, invalid.Code, invalid.Message)
		} else {
			writeErr(w, http.StatusBadRequest, err.Error(), "")
		}
		return settings, false
	}
	return settings, true
}

func publicSettings(settings samples.Settings) samples.Settings {
	settings.Assigned, settings.Cursor = nil, 0
	return settings
}

func (s *Server) handleSampleSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": publicSettings(s.sampleSettings()), "languages": samples.Languages,
		"limits": map[string]int{"text": samples.MaxText, "prose": samples.MaxProse, "chunk_min": samples.MinChunk, "chunk_max": samples.MaxChunk},
	})
}

func (s *Server) handlePreviewSampleSettings(w http.ResponseWriter, r *http.Request) {
	settings, ok := decodeSettings(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, planFor(settings, s.candidates(r.Context())))
}

func (s *Server) handleApplySampleSettings(w http.ResponseWriter, r *http.Request) {
	settings, ok := decodeSettings(w, r)
	if !ok {
		return
	}
	plan := planFor(settings, s.candidates(r.Context()))
	saved := map[string]string{}
	settings.Assigned = map[string]string{}
	for _, v := range plan.Voices {
		if v.Preset {
			settings.Assigned[v.ID] = v.Text
		} else {
			saved[v.ID] = v.Text
		}
	}
	settings.Cursor = len(plan.Voices)
	if _, err := s.samples.Update(func(next *samples.Settings) { *next = settings }); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	for _, e := range s.registry.List() {
		var err error
		if text, covered := saved[e.ID]; covered {
			err = s.registry.AssignShared(e.ID, text)
		} else {
			err = s.registry.ClearShared(e.ID)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
			return
		}
	}
	s.shared.mu.Lock()
	s.shared.failed = nil
	s.shared.mu.Unlock()
	s.wakeShared()
	writeJSON(w, http.StatusOK, map[string]any{"settings": publicSettings(settings), "plan": plan})
}

func (s *Server) sharedPending(e voice.Entry) bool {
	if !s.sampleSettings().Covers(asCandidate(e)) {
		return false
	}
	if e.Shared == nil || e.Shared.Made != e.Shared.Text {
		return true
	}
	_, err := os.Stat(s.registry.SharedPath(e.ID))
	return err != nil
}

func (s *Server) nextShared() (voice.Entry, string, bool) {
	for _, e := range s.registry.List() {
		if !s.sharedPending(e) {
			continue
		}
		text, ok := s.sharedText(e)
		if !ok {
			continue
		}
		s.shared.mu.Lock()
		failed, has := s.shared.failed[e.ID]
		s.shared.mu.Unlock()
		if has && failed.Text == text {
			continue
		}
		return e, text, true
	}
	return voice.Entry{}, "", false
}

func (s *Server) wakeShared() {
	if s.samples == nil || len(s.usableNodes()) == 0 {
		return
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.running {
		s.shared.again = true
		return
	}
	s.shared.running = true
	go s.makeShared()
}

func (s *Server) makeShared() {
	for {
		e, text, ok := s.nextShared()
		if !ok {
			s.shared.mu.Lock()
			if s.shared.again {
				s.shared.again = false
				s.shared.mu.Unlock()
				continue
			}
			s.shared.running = false
			s.shared.mu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), sharedTimeout)
		audio, err := s.provider.Generate(ctx, s.nodeOrDefault(""), s.sharedRequest(e, text))
		cancel()
		if err == nil {
			err = s.registry.SaveShared(e.ID, text, audio)
		}
		if err != nil {
			res := failedDeploy(err)
			log.Printf("voice-studio: make the sample of %s: %s", e.ID, res.Error)
			s.shared.mu.Lock()
			if s.shared.failed == nil {
				s.shared.failed = map[string]sharedFailure{}
			}
			s.shared.failed[e.ID] = sharedFailure{ID: e.ID, Name: e.Name, Text: text, Code: res.Code, Error: res.Error}
			s.shared.mu.Unlock()
		}
	}
}

func (s *Server) retryShared(string) {
	s.shared.mu.Lock()
	retry := false
	for id, f := range s.shared.failed {
		if f.Code == provider.CodeNodeUnreachable {
			delete(s.shared.failed, id)
			retry = true
		}
	}
	s.shared.mu.Unlock()
	if retry {
		s.wakeShared()
	}
}

func (s *Server) handleSampleStatus(w http.ResponseWriter, r *http.Request) {
	total, done := 0, 0
	pending := map[string]bool{}
	for _, e := range s.registry.List() {
		if !s.sampleSettings().Covers(asCandidate(e)) {
			continue
		}
		total++
		if s.sharedPending(e) {
			pending[e.ID] = true
		} else {
			done++
		}
	}
	s.shared.mu.Lock()
	failed := []sharedFailure{}
	for id, f := range s.shared.failed {
		if pending[id] {
			failed = append(failed, f)
		}
	}
	running := s.shared.running
	s.shared.mu.Unlock()
	sort.Slice(failed, func(i, j int) bool { return failed[i].ID < failed[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "done": done, "running": running, "failed": failed})
}
