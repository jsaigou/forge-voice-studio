package provider

import (
	"context"
	"encoding/json"

	"github.com/jsaigou/forge-voice-studio/internal/style"
)

type HealthInfo struct {
	OK         bool   `json:"ok"`
	ModelReady bool   `json:"model_ready"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
}

type GenerateRequest struct {
	Input    string `json:"input"`
	Voice    string `json:"voice"`
	Language string `json:"language"`
	Format   string `json:"response_format"`
	Tier     string `json:"tier,omitempty"`
	// Speed is the fast-tier (Kokoro) speaking rate; 0 means the node default (1.0). Premium voices ignore it.
	Speed float64 `json:"speed,omitempty"`
	// Style are the merged style defaults (global and per-voice) that travel with the request; inline tags in Input override them. Nil sends none.
	Style *style.Defaults `json:"style,omitempty"`
	// Spoken is Input with its tags removed, as the node will speak it; it is what the aligner and the timeline are given. Empty means Input is spoken as it is.
	Spoken string `json:"-"`
}

type DeploySpec struct {
	ID       string
	Name     string
	Type     string
	Language string
	Instruct string
	RefAudio []byte
	RefText  string
	XVector  bool
	Sample   []byte
	// Engine is the speech engine the voice is bound to; empty means the node's default for its kind.
	Engine string
}

type RemoteVoice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Tier        string `json:"tier,omitempty"`
	Builtin     bool   `json:"builtin"`
	HasSample   bool   `json:"has_sample"`
	Language    string `json:"language,omitempty"`
	Instruct    string `json:"instruct,omitempty"`
	RefText     string `json:"ref_text,omitempty"`
	SampleText  string `json:"sample_text,omitempty"`
	XVectorOnly bool   `json:"x_vector_only,omitempty"`
	Engine      string `json:"engine,omitempty"`
}

// Engine is one speech engine a node offers (GET /v1/engines on forge-tts).
type Engine struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Mode    string `json:"mode"` // base (clone), voicedesign (describe), customvoice, kokoro
	Enabled bool   `json:"enabled"`
	Stopped bool   `json:"stopped"`
	State   string `json:"state"`
}

// EngineLister is implemented by providers whose node can say which engines it has. ok is false when the node does not offer a choice (an older
// node, or one with fixed engines): callers then hide the choice rather than fail.
type EngineLister interface {
	ListEngines(ctx context.Context, node string) (engines []Engine, ok bool, err error)
}

// StyleProvider is implemented by providers whose node understands style tags. ok is false when it does not (an older node): callers hide the style controls
// and leave the text alone rather than fail.
type StyleProvider interface {
	// StyleVocabulary returns the node's tag vocabulary as JSON (tags, groups, defaults, ceilings), so the palette is built from the node and not carried here.
	StyleVocabulary(ctx context.Context, node string) (data json.RawMessage, ok bool, err error)
	// StyleParse asks the node to parse text against the defaults and returns its answer as JSON (spoken text, tags found, the plan, warnings).
	StyleParse(ctx context.Context, node, text string, d *style.Defaults) (data json.RawMessage, ok bool, err error)
}

type Provider interface {
	Name() string
	Health(ctx context.Context, node string) (HealthInfo, error)
	Generate(ctx context.Context, node string, req GenerateRequest) ([]byte, error)
	Deploy(ctx context.Context, node string, spec DeploySpec) error
	Delete(ctx context.Context, node, voiceID string) error
	ListRemote(ctx context.Context, node string) ([]RemoteVoice, error)
}
