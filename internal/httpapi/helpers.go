package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

type apiError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code,omitempty"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg, typ string) {
	if typ == "" {
		typ = "invalid_request_error"
	}
	e := apiError{}
	e.Error.Message = msg
	e.Error.Type = typ
	writeJSON(w, status, e)
}

func writeErrCode(w http.ResponseWriter, status int, code, msg string) {
	e := apiError{}
	e.Error.Message, e.Error.Type, e.Error.Code = msg, "invalid_request_error", code
	writeJSON(w, status, e)
}

func (s *Server) voiceToView(e voice.Entry) voice.Voice {
	v := voice.Voice{
		ID:       e.ID,
		Name:     e.Name,
		Type:     e.Type,
		Builtin:  false,
		Language: e.Language,
		Tier:     voice.TierForVoice(e.ID),
		Engine:   e.Engine,
	}
	v.SampleText, _, v.HasSample = s.currentSample(e)
	if e.Design != nil {
		v.Instruct = e.Design.Instruct
	}
	if e.Clone != nil {
		v.RefText = e.Clone.RefText
		v.XVector = e.Clone.XVectorOnly
		v.RightsNote = e.Clone.RightsNote
	}
	return v
}

func builtinsView() []voice.Voice {
	out := voice.BuiltinVoices()
	for i := range out {
		out[i].HasSample = false
	}
	return out
}
