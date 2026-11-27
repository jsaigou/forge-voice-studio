package qwen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/provider"

	"github.com/jsaigou/forge-voice-studio/internal/style"
)

type Nodes interface {
	Node(name string) (config.Node, bool)
}

type Client struct {
	nodes       Nodes
	notReadyFor time.Duration
	firstWait   time.Duration
}

func New(nodes Nodes) *Client {
	return &Client{nodes: nodes, notReadyFor: 3 * time.Minute, firstWait: 5 * time.Second}
}

func (c *Client) Name() string { return "qwen" }

func (c *Client) node(name string) (config.Node, error) {
	n, ok := c.nodes.Node(name)
	if !ok || n.URL == "" {
		return config.Node{}, &provider.NodeError{Code: provider.CodeNodeUnconfigured, Message: fmt.Sprintf("node %q is not configured", name)}
	}
	return n, nil
}

func (c *Client) clientFor(n config.Node) *http.Client {
	return &http.Client{Timeout: n.Timeout}
}

func (c *Client) Health(ctx context.Context, node string) (provider.HealthInfo, error) {
	n, err := c.node(node)
	if err != nil {
		return provider.HealthInfo{OK: false, Status: "unconfigured", Detail: err.Error()}, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, n.URL+"/health", nil)
	resp, err := c.clientFor(n).Do(req)
	if err != nil {
		return provider.HealthInfo{OK: false, Status: "unreachable", Detail: err.Error()}, nil
	}
	defer resp.Body.Close()
	var body struct {
		Status     string `json:"status"`
		ModelReady bool   `json:"model_ready"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return provider.HealthInfo{OK: false, Status: "bad-response", Detail: err.Error()}, nil
	}
	return provider.HealthInfo{
		OK:         resp.StatusCode == 200 && body.Status == "ok",
		ModelReady: body.ModelReady,
		Status:     body.Status,
	}, nil
}

func (c *Client) Generate(ctx context.Context, node string, req provider.GenerateRequest) ([]byte, error) {
	n, err := c.node(node)
	if err != nil {
		return nil, err
	}
	format := req.Format
	if format == "" {
		format = "wav"
	}
	payload := map[string]any{
		"input":           req.Input,
		"voice":           req.Voice,
		"language":        req.Language,
		"response_format": format,
	}
	if req.Speed > 0 && req.Speed != 1 {
		payload["speed"] = req.Speed
	}
	if req.Style != nil {
		payload["style"] = req.Style
	}
	body, _ := json.Marshal(payload)

	hc := c.clientFor(n)
	backoff := c.firstWait
	deadline := time.Now().Add(c.notReadyFor)
	for {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL+"/v1/audio/speech", bytes.NewReader(body))
		if err != nil {
			return nil, unreachable(n.Name, err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(httpReq)
		if err != nil {
			return nil, unreachable(n.Name, err)
		}
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			return io.ReadAll(resp.Body)
		}
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		nodeErr := responseError(resp.StatusCode, rb)
		if resp.StatusCode == http.StatusServiceUnavailable && strings.Contains(string(rb), "model_not_ready") && time.Now().Add(backoff).Before(deadline) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff += c.firstWait
			}
			continue
		}
		return nil, nodeErr
	}
}

func unreachable(node string, err error) error {
	return &provider.NodeError{Code: provider.CodeNodeUnreachable, Message: fmt.Sprintf("node %q did not answer: %v", node, err)}
}

func responseError(status int, body []byte) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	out := &provider.NodeError{Code: provider.CodeNodeError, Message: fmt.Sprintf("inference server returned %d: %s", status, strings.TrimSpace(string(body)))}
	if json.Unmarshal(body, &e) == nil && e.Error.Code != "" {
		out.Code = e.Error.Code
		if e.Error.Message != "" {
			out.Message = e.Error.Message
		}
	}
	return out
}

func voiceError(what, node string, status int, body []byte) error {
	if status == http.StatusNotFound || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return &provider.NodeError{Code: provider.CodeTokenRefused,
			Message: fmt.Sprintf("%s on %s was refused (HTTP %d): the node token is missing or wrong", what, node, status)}
	}
	return &provider.NodeError{Code: provider.CodeNodeError, Message: fmt.Sprintf("%s on %s failed: %d: %s", what, node, status, strings.TrimSpace(string(body)))}
}

func (c *Client) Deploy(ctx context.Context, node string, spec provider.DeploySpec) error {
	n, err := c.node(node)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	writeField := func(k, v string) {
		_ = mw.WriteField(k, v)
	}
	writeField("id", spec.ID)
	writeField("name", spec.Name)
	writeField("type", spec.Type)
	writeField("language", spec.Language)
	if spec.Engine != "" {
		writeField("engine", spec.Engine)
	}
	if spec.Type == "design" {
		writeField("instruct", spec.Instruct)
	} else {
		writeField("ref_text", spec.RefText)
		if spec.XVector {
			writeField("x_vector_only", "true")
		}
		if err := writeFile(mw, "ref_audio", spec.ID+".wav", "audio/wav", spec.RefAudio); err != nil {
			return err
		}
	}
	if len(spec.Sample) > 0 {
		if err := writeFile(mw, "sample", spec.ID+"_sample.wav", "audio/wav", spec.Sample); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, n.URL+"/v1/voices/import", &buf)
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	if n.Token != "" {
		httpReq.Header.Set("X-Forge-Internal-Token", n.Token)
	}
	resp, err := c.clientFor(n).Do(httpReq)
	if err != nil {
		return unreachable(node, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return voiceError("deploy", node, resp.StatusCode, b)
	}
	return nil
}

func (c *Client) ListRemote(ctx context.Context, node string) ([]provider.RemoteVoice, error) {
	n, err := c.node(node)
	if err != nil {
		return nil, err
	}
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, n.URL+"/v1/voices", nil)
	if n.Token != "" {
		httpReq.Header.Set("X-Forge-Internal-Token", n.Token)
	}
	resp, err := c.clientFor(n).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("list remote %s: %d: %s", node, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var body struct {
		Voices []provider.RemoteVoice `json:"voices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Voices, nil
}

func (c *Client) Delete(ctx context.Context, node, voiceID string) error {
	n, err := c.node(node)
	if err != nil {
		return err
	}
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodDelete, n.URL+"/v1/voices/"+voiceID, nil)
	if n.Token != "" {
		httpReq.Header.Set("X-Forge-Internal-Token", n.Token)
	}
	resp, err := c.clientFor(n).Do(httpReq)
	if err != nil {
		return unreachable(node, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		list, err := c.ListRemote(ctx, node)
		if err != nil {
			return unreachable(node, err)
		}
		for _, v := range list {
			if v.ID == voiceID {
				return voiceError("delete", node, resp.StatusCode, nil)
			}
		}
		return nil
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return voiceError("delete", node, resp.StatusCode, b)
	}
	return nil
}

func (c *Client) Readiness(ctx context.Context, node string) (provider.Readiness, bool, error) {
	var out provider.Readiness
	n, err := c.node(node)
	if err != nil {
		return out, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.URL+"/v1/readiness", nil)
	if err != nil {
		return out, false, unreachable(node, err)
	}
	resp, err := c.clientFor(n).Do(req)
	if err != nil {
		return out, false, unreachable(node, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return out, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return out, false, responseError(resp.StatusCode, b)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || len(out.Capabilities) == 0 {
		return out, false, &provider.NodeError{Code: provider.CodeNodeError, Message: fmt.Sprintf("node %q sent an unreadable readiness report", node)}
	}
	return out, true, nil
}

// ListEngines asks the node which speech engines it has. A 404 means the node offers no choice (an older forge-tts, or fixed engines).
func (c *Client) ListEngines(ctx context.Context, node string) ([]provider.Engine, bool, error) {
	n, err := c.node(node)
	if err != nil {
		return nil, false, err
	}
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, n.URL+"/v1/engines", nil)
	resp, err := c.clientFor(n).Do(httpReq)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, false, fmt.Errorf("list engines %s: %d: %s", node, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var body struct {
		Engines []provider.Engine `json:"engines"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, false, err
	}
	return body.Engines, true, nil
}

func writeFile(mw *multipart.Writer, field, filename, ctype string, data []byte) error {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
	h.Set("Content-Type", ctype)
	w, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// StyleVocabulary fetches the node's tag vocabulary. A node without the endpoint answers 404: that is "no style support", not an error.
func (c *Client) StyleVocabulary(ctx context.Context, node string) (json.RawMessage, bool, error) {
	n, err := c.node(node)
	if err != nil {
		return nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.URL+"/v1/style/vocabulary", nil)
	if err != nil {
		return nil, false, err
	}
	return c.styleDo(n, req)
}

// StyleParse asks the node to parse text. The grammar lives on the node; this is a pass-through.
func (c *Client) StyleParse(ctx context.Context, node, text string, d *style.Defaults) (json.RawMessage, bool, error) {
	n, err := c.node(node)
	if err != nil {
		return nil, false, err
	}
	body, _ := json.Marshal(map[string]any{"text": text, "style": d})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL+"/v1/style/parse", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.styleDo(n, req)
}

func (c *Client) styleDo(n config.Node, req *http.Request) (json.RawMessage, bool, error) {
	resp, err := c.clientFor(n).Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return nil, false, nil
	case resp.StatusCode != http.StatusOK:
		return nil, false, fmt.Errorf("inference server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, true, nil
}
