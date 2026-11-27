package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/audio"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func (s *Server) handleListVoices(w http.ResponseWriter, r *http.Request) {
	voices := builtinsView()
	remote := s.listNodes(r.Context())
	node := s.cfg().DefaultNode
	onNode, listed := remote[node]
	for _, e := range s.registry.List() {
		v := s.voiceToView(e)
		there := listed && hasRemote(onNode, e.ID)
		switch code := e.Pending[node]; {
		case code != "" && there:
			v.DeployState, v.DeployCode = voice.DeployStale, code
		case code != "":
			v.DeployState, v.DeployCode = voice.DeployPending, code
		case listed && !there:
			v.DeployState = voice.DeployMissing
		}
		voices = append(voices, v)
	}
	// Merge the fast-tier (Kokoro) voices surfaced by the inference server.
	// These are read-only built-ins and are never stored in the local registry.
	fast := s.fastVoices(remote)
	previews := s.presetPreviews(fast)
	for i := range fast {
		fast[i].Previews = previews[fast[i].ID]
	}
	voices = append(voices, fast...)
	writeJSON(w, http.StatusOK, map[string]any{"voices": voices})
}

func (s *Server) listNodes(ctx context.Context) map[string][]provider.RemoteVoice {
	out := map[string][]provider.RemoteVoice{}
	for _, n := range s.usableNodes() {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		remotes, err := s.provider.ListRemote(cctx, n.Name)
		cancel()
		if err == nil {
			out[n.Name] = remotes
		}
	}
	return out
}

func hasRemote(list []provider.RemoteVoice, id string) bool {
	for _, v := range list {
		if v.ID == id {
			return true
		}
	}
	return false
}

func (s *Server) fastRemoteVoices(ctx context.Context) []voice.Voice {
	return s.fastVoices(s.listNodes(ctx))
}

func (s *Server) fastVoices(remote map[string][]provider.RemoteVoice) []voice.Voice {
	seen := map[string]bool{}
	for _, v := range s.registry.List() {
		seen[v.ID] = true
	}
	out := []voice.Voice{}
	for _, n := range s.usableNodes() {
		for _, rv := range remote[n.Name] {
			if rv.Tier != voice.TierFast || seen[rv.ID] {
				continue
			}
			seen[rv.ID] = true
			out = append(out, voice.Voice{
				ID:        rv.ID,
				Name:      rv.Name,
				Type:      voice.TypeKokoro,
				Builtin:   true,
				Language:  rv.Language,
				Tier:      voice.TierFast,
				HasSample: false,
			})
		}
	}
	return out
}

type createResp struct {
	Voice       voice.Voice          `json:"voice"`
	Deploy      map[string]deployRes `json:"deploy"`
	SampleJobID string               `json:"sample_job_id,omitempty"`
}

func (s *Server) handleCreateVoice(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		s.createDesign(w, r)
		return
	}
	if strings.HasPrefix(ct, "multipart/") {
		s.createClone(w, r)
		return
	}
	writeErr(w, http.StatusBadRequest, "Content-Type must be application/json (describe) or multipart/form-data (clone)", "")
}

func (s *Server) createDesign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Instruct string `json:"instruct"`
		Language string `json:"language"`
		Engine   string `json:"engine"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	engine := strings.TrimSpace(req.Engine)
	if msg := s.checkEngine(r.Context(), engine, "voicedesign"); msg != "" {
		writeErr(w, http.StatusBadRequest, msg, "")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.ID))
	name := strings.TrimSpace(req.Name)
	instruct := strings.TrimSpace(req.Instruct)
	if ok, msg := validateNew(id, name); !ok {
		writeErr(w, http.StatusBadRequest, msg, "")
		return
	}
	if instruct == "" {
		writeErr(w, http.StatusBadRequest, "'instruct' is required", "")
		return
	}
	if len(instruct) > voice.MaxInstructLen {
		writeErr(w, http.StatusBadRequest, "'instruct' exceeds max length", "")
		return
	}

	entry := voice.Entry{
		ID:       id,
		Name:     name,
		Type:     voice.TypeDesign,
		Language: orDefault(req.Language, voice.DefaultLanguage),
		Design:   &voice.Design{Instruct: instruct},
		Engine:   engine,
	}
	if err := s.registry.Add(entry); err != nil {
		if errors.Is(err, voice.ErrExists) {
			writeErr(w, http.StatusConflict, "voice id '"+id+"' already exists", "")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}

	saved, _ := s.registry.Get(id)
	deploy := s.deployAll(r.Context(), saved, nil)
	sampleID := s.enqueueSample(saved)

	writeJSON(w, http.StatusCreated, createResp{
		Voice:       s.voiceToView(saved),
		Deploy:      deploy,
		SampleJobID: sampleID,
	})
}

func (s *Server) createClone(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(voice.MaxAudioBytes + 1024); err != nil {
		writeErr(w, http.StatusBadRequest, "could not parse multipart form: "+err.Error(), "")
		return
	}
	id := strings.ToLower(strings.TrimSpace(r.FormValue("id")))
	name := strings.TrimSpace(r.FormValue("name"))
	language := orDefault(r.FormValue("language"), voice.DefaultLanguage)
	refText := strings.TrimSpace(r.FormValue("ref_text"))
	if len(refText) > voice.MaxRefTextLen {
		writeErr(w, http.StatusBadRequest, "'ref_text' exceeds max length", "")
		return
	}
	xVector := strings.EqualFold(strings.TrimSpace(r.FormValue("x_vector_only")), "true")
	rightsNote := strings.TrimSpace(r.FormValue("rights_note"))
	if len(rightsNote) > voice.MaxRightsNoteLen {
		writeErr(w, http.StatusBadRequest, "'rights_note' exceeds max length", "")
		return
	}

	if ok, msg := validateNew(id, name); !ok {
		writeErr(w, http.StatusBadRequest, msg, "")
		return
	}
	engine := strings.TrimSpace(r.FormValue("engine"))
	if msg := s.checkEngine(r.Context(), engine, "base"); msg != "" {
		writeErr(w, http.StatusBadRequest, msg, "")
		return
	}

	f, hdr, err := r.FormFile("audio")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "'audio' file is required", "")
		return
	}
	defer f.Close()
	if _, err := audio.ValidateExt(hdr.Filename); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	tmp, err := os.CreateTemp("", "vs-clone-*"+fileExt(hdr.Filename))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, io.LimitReader(f, voice.MaxAudioBytes+1)); err != nil {
		writeErr(w, http.StatusBadRequest, "could not read audio upload", "")
		return
	}
	tmp.Close()
	info, _ := os.Stat(tmpPath)
	if info.Size() > int64(voice.MaxAudioBytes) {
		writeErr(w, http.StatusBadRequest, audio.ErrTooLarge.Error(), "")
		return
	}

	wav, _, err := audio.Normalize(tmpPath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	if err := s.registry.SaveRefAudio(id, wav); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}

	entry := voice.Entry{
		ID:       id,
		Name:     name,
		Type:     voice.TypeClone,
		Language: language,
		Clone: &voice.Clone{
			RefAudio:    id + ".wav",
			RefText:     refText,
			XVectorOnly: xVector,
			RightsNote:  rightsNote,
		},
		Engine: engine,
	}
	if err := s.registry.Add(entry); err != nil {
		_ = os.Remove(s.registry.RefAudioPath(id))
		if errors.Is(err, voice.ErrExists) {
			writeErr(w, http.StatusConflict, "voice id '"+id+"' already exists", "")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}

	saved, _ := s.registry.Get(id)
	deploy := s.deployAll(r.Context(), saved, wav)
	sampleID := s.enqueueSample(saved)

	writeJSON(w, http.StatusCreated, createResp{
		Voice:       s.voiceToView(saved),
		Deploy:      deploy,
		SampleJobID: sampleID,
	})
}

func (s *Server) enqueueSample(e voice.Entry) string {
	if text, ok := s.sharedText(e); ok {
		return s.enqueueShared(e, text)
	}
	text := ownSampleText(e)
	req := provider.GenerateRequest{
		Input:    text,
		Voice:    e.ID,
		Language: e.Language,
		Format:   "wav",
	}
	node := s.nodeOrDefault("")
	return s.jobs.Submit(req, node, func(audio []byte) error {
		if err := s.registry.SaveSample(e.ID, audio); err != nil {
			return err
		}
		return s.registry.SetSampleText(e.ID, text)
	})
}

func (s *Server) handleGetSample(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if voice.Reserved[id] {
		writeErr(w, http.StatusBadRequest, "built-in voices have no cached sample; POST to generate one", "")
		return
	}
	path := s.registry.SamplePath(id)
	if e, ok := s.registry.Get(id); ok {
		_, path, _ = s.currentSample(e)
	}
	serveAudioFile(w, r, path, "audio/wav")
}

func (s *Server) handleMakeSample(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if voice.Reserved[id] {
		writeErr(w, http.StatusBadRequest, "use POST /api/generate for built-in voices", "")
		return
	}
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	text := strings.TrimSpace(req.Text)
	if text == "" {
		if shared, ok := s.sharedText(e); ok {
			writeJSON(w, http.StatusAccepted, map[string]string{"job_id": s.enqueueShared(e, shared)})
			return
		}
		text = ownSampleText(e)
	}
	if len(text) > voice.MaxSampleTextLen {
		writeErr(w, http.StatusBadRequest, "'text' exceeds max length", "")
		return
	}
	greq := provider.GenerateRequest{Input: text, Voice: id, Language: e.Language, Format: "wav"}
	jobID := s.jobs.Submit(greq, s.nodeOrDefault(""), func(audio []byte) error {
		if err := s.registry.SaveSample(id, audio); err != nil {
			return err
		}
		return s.registry.SetSampleText(id, text)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID})
}

// handleSetRightsNote sets or clears the rights/consent follow-up note on a
// cloned voice. Unlike sample regeneration this never touches audio or the
// inference server — it's local bookkeeping only, so it applies immediately
// with no job/polling involved.
func (s *Server) handleSetRightsNote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}
	if e.Clone == nil {
		writeErr(w, http.StatusBadRequest, "rights notes only apply to cloned voices", "")
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > voice.MaxRightsNoteLen {
		writeErr(w, http.StatusBadRequest, "'note' exceeds max length", "")
		return
	}
	if err := s.registry.SetRightsNote(id, note); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "rights_note": note})
}

func (s *Server) handleDeleteVoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if voice.Reserved[id] {
		writeErr(w, http.StatusBadRequest, "cannot delete a built-in voice", "")
		return
	}
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}

	deploy := s.deleteFromNodes(r.Context(), e)

	if err := s.registry.Delete(id); err != nil {
		if errors.Is(err, voice.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "voice not found", "not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id, "deploy": deploy})
}

func (s *Server) deleteFromNodes(ctx context.Context, e voice.Entry) map[string]deployRes {
	out := map[string]deployRes{}
	if len(s.usableNodes()) == 0 {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for _, n := range s.usableNodes() {
		if _, deployed := e.DeployedTo[n.Name]; !deployed {
			out[n.Name] = deployRes{OK: true}
			continue
		}
		err := s.provider.Delete(cctx, n.Name, e.ID)
		res := deployRes{OK: true}
		if err != nil {
			res = failedDeploy(err)
		}
		out[n.Name] = res
	}
	return out
}

func validateNew(id, name string) (bool, string) {
	if !voice.ValidateID(id) {
		return false, "id must be lowercase alphanumeric with - or _, 1-32 chars, not reserved"
	}
	if name == "" {
		return false, "'name' is required"
	}
	if len(name) > voice.MaxNameLen {
		return false, "'name' exceeds max length"
	}
	return true, ""
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func fileExt(name string) string {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	return name[dot:]
}
