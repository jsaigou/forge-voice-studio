package provider

import "context"

type Capability struct {
	ID     string `json:"id"`   // preset, clone, design
	Mode   string `json:"mode"` // the kind of speech engine it needs
	State  string `json:"state"`
	Usable bool   `json:"usable"`
	Engine string `json:"engine,omitempty"`
	Code   string `json:"code,omitempty"`
	Action string `json:"action,omitempty"`
}

type Readiness struct {
	Ready            bool         `json:"ready"`
	Usable           bool         `json:"usable"`
	Daemon           string       `json:"daemon,omitempty"` // ok, unreachable, key_refused, unsupported
	Code             string       `json:"code,omitempty"`
	KeyExpiresInDays *int         `json:"key_expires_in_days,omitempty"`
	KeyWarning       bool         `json:"key_warning,omitempty"`
	Capabilities     []Capability `json:"capabilities"`
}

type ReadinessReporter interface {
	Readiness(ctx context.Context, node string) (r Readiness, ok bool, err error)
}

const (
	CodeNodeUnreachable  = "node_unreachable"
	CodeNodeUnconfigured = "node_unconfigured"
	CodeTokenRefused     = "node_token_refused"
	CodeNodeError        = "node_error"
)

type NodeError struct {
	Code    string
	Message string
}

func (e *NodeError) Error() string { return e.Message }
