package voice

import (
	"github.com/jsaigou/forge-voice-studio/internal/samples"
	"github.com/jsaigou/forge-voice-studio/internal/style"
)

import "regexp"

const (
	DefaultLanguage   = "English"
	DefaultSampleText = "Hello! This is a quick preview of how this voice sounds."

	MaxInstructLen   = 600
	MaxRefTextLen    = 1000
	MaxSampleTextLen = 1000
	MaxNameLen       = 64
	MaxRightsNoteLen = 280
	MaxEngineLen     = 64

	MinRefAudioSeconds = 1.0
	MaxRefAudioSeconds = 30.0
	MaxAudioBytes      = 15 * 1024 * 1024

	// Tiers (dual-model: fast = Kokoro-82M resident CPU, premium = Qwen3-TTS 1.7B cold CLI).
	TierFast    = "fast"
	TierPremium = "premium"

	// Default voices: fast for realtime/preview, premium for bake.
	DefaultFastVoice = "af_heart"

	DeployPending = "pending"
	DeployStale   = "stale"
	DeployMissing = "missing"
)

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	Reserved      = map[string]bool{"default": true}
	kokoroVoiceID = regexp.MustCompile(`^[a-z][mf]_`)
)

// IsKokoroVoice reports whether id belongs to the Kokoro (fast) namespace
// (e.g. af_heart, am_michael). Registry (premium) voice ids do not use this shape.
func IsKokoroVoice(id string) bool {
	return kokoroVoiceID.MatchString(id)
}

// TierForVoice returns the tier for a voice id: Kokoro-namespaced ids are fast,
// everything else is premium.
func TierForVoice(id string) string {
	if IsKokoroVoice(id) {
		return TierFast
	}
	return TierPremium
}

type Type string

const (
	TypeCustom Type = "custom"
	TypeDesign Type = "design"
	TypeClone  Type = "clone"
	TypeKokoro Type = "kokoro"
)

type Entry struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Type       Type              `json:"type"`
	Language   string            `json:"language"`
	Tier       string            `json:"tier,omitempty"`
	Design     *Design           `json:"design,omitempty"`
	Clone      *Clone            `json:"clone,omitempty"`
	SampleText string            `json:"sample_text,omitempty"`
	Backup     *BackupMeta       `json:"backup,omitempty"`
	DeployedTo map[string]int    `json:"deployed_to,omitempty"`
	Pending    map[string]string `json:"pending_deploy,omitempty"`
	Shared     *SharedSample     `json:"shared_sample,omitempty"`
	// Engine names the speech engine this voice is rendered by ("" = the node's default for the voice's kind). It is chosen when the voice is created,
	// travels with every deploy and rename, and is never swapped for another engine: if the engine is missing the node answers with an error.
	Engine string `json:"engine,omitempty"`
	// Style are this voice's own style settings (age, baseline mood, per-tag strengths, pace). They are merged over the global defaults and sent with every generate
	// request; they stay here, in the registry and its backups, and are never deployed to the node.
	Style *style.Defaults `json:"style,omitempty"`
}

type SharedSample struct {
	Text string `json:"text"`
	Made string `json:"made,omitempty"`
}

type Design struct {
	Instruct string `json:"instruct"`
}

type Clone struct {
	RefAudio    string `json:"ref_audio"`
	RefText     string `json:"ref_text,omitempty"`
	XVectorOnly bool   `json:"x_vector_only,omitempty"`
	// RightsNote is free-text bookkeeping for voice-likeness/consent exposure —
	// a clone is built from someone's actual recording, unlike design/Kokoro
	// voices, so it's the only type that carries this. Empty means cleared/no
	// concern (your own voice, or paperwork already done); non-empty is a
	// short reminder of what's outstanding, e.g. "need signed release from
	// Sam before production use". Purely local bookkeeping — never sent to
	// the inference server.
	RightsNote string `json:"rights_note,omitempty"`
}

type BackupMeta struct {
	At   int64  `json:"at"`
	Path string `json:"path,omitempty"`
}

type Voice struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Type        Type           `json:"type"`
	Builtin     bool           `json:"builtin"`
	Language    string         `json:"language"`
	Tier        string         `json:"tier,omitempty"`
	HasSample   bool           `json:"has_sample"`
	SampleText  string         `json:"sample_text"`
	Instruct    string         `json:"instruct,omitempty"`
	RefText     string         `json:"ref_text,omitempty"`
	XVector     bool           `json:"x_vector_only,omitempty"`
	RightsNote  string         `json:"rights_note,omitempty"`
	Engine      string         `json:"engine,omitempty"`
	DeployState string         `json:"deploy_state,omitempty"`
	DeployCode  string         `json:"deploy_code,omitempty"`
	Previews    []samples.Line `json:"previews,omitempty"`
}

// ValidEngineName reports whether s can name an engine: 1-64 characters, no whitespace or control characters (the node enforces the same).
func ValidEngineName(s string) bool {
	if s == "" || len(s) > MaxEngineLen {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

// BuiltinVoices returns the always-available Kokoro (fast) voices surfaced by
// the inference server. Premium voices come from the registry; the old
// customvoice (aiden/ryan) builtins were removed in the dual-model work.
func BuiltinVoices() []Voice {
	return nil
}

func ValidateID(id string) bool {
	return idPattern.MatchString(id) && !Reserved[id]
}
