// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// InspectionMode selects how the per-session egress proxy acts on content findings.
type InspectionMode string

const (
	// InspectionModeOff disables request body inspection with zero buffering overhead.
	InspectionModeOff InspectionMode = "off"
	// InspectionModeObserve inspects bounded payloads, emits audit metadata on findings,
	// and forwards the original request unchanged.
	InspectionModeObserve InspectionMode = "observe"
	// InspectionModeRedact masks detected secrets and PII in JSON (or UTF-8 text) request
	// payloads before upstream egress and emits audit metadata.
	InspectionModeRedact InspectionMode = "redact"
	// InspectionModeBlock denies matching requests fail-closed with HTTP 403 strictly
	// before ProviderKey credential substitution and emits audit metadata.
	InspectionModeBlock InspectionMode = "block"
)

// ValidInspectionMode reports whether mode is a recognized inspection posture.
func ValidInspectionMode(mode InspectionMode) bool {
	switch mode {
	case InspectionModeOff, InspectionModeObserve, InspectionModeRedact, InspectionModeBlock:
		return true
	default:
		return false
	}
}

// InspectionAction is the verdict returned by an EgressContentInspector.
type InspectionAction string

const (
	ActionAllow   InspectionAction = "allow"
	ActionObserve InspectionAction = "observe"
	ActionRedact  InspectionAction = "redact"
	ActionBlock   InspectionAction = "block"
)

// Detector class names reported in FindingMetadata and InspectionAuditEvent.
const (
	DetectorClassSecrets         = "secrets"
	DetectorClassPII             = "pii"
	DetectorClassPromptInjection = "prompt_injection"
	DetectorClassCustom          = "custom_regex"
)

const (
	// DefaultMaxInspectionBytes is the default per-request body inspection cap (32 MiB,
	// matching maxModelBody).
	DefaultMaxInspectionBytes = maxModelBody

	defaultRefusalMessage = "session request denied by egress content policy"
	defaultRefusalCode    = "egress_policy_blocked"
	maxRefusalMessageLen  = 200
	maxRefusalCodeLen     = 64
)

// EgressContentInspector inspects outbound keyed provider HTTP requests strictly before
// Policy.ProviderKey credential substitution. Implementations must never include raw
// detected secret or personal-data values in audit metadata or error messages.
type EgressContentInspector interface { //nolint:revive // explicit interface name documents egress scope across callers
	// Mode returns the active posture. Returning InspectionModeOff (or "") skips
	// body buffering completely so disabled sessions incur zero overhead.
	Mode() InspectionMode
	// InspectRequest inspects one outbound provider request and returns the policy
	// action, optional rewritten body (for ActionRedact), and non-sensitive findings.
	InspectRequest(ctx context.Context, req *InspectionRequest) (*InspectionResult, error)
}

// ResponseStreamContext carries non-sensitive request correlation metadata into a
// ResponseStreamInspector so streaming detokenization or response content inspection
// can correlate with the originating request without ever seeing Policy.ProviderKey.
type ResponseStreamContext struct {
	RequestID   string
	Host        string
	Path        string
	Method      string
	ContentType string
}

// ResponseStreamWriter extends http.ResponseWriter with a post-stream Finish hook so
// streaming response inspectors can flush buffered token boundaries after normal
// upstream completion. Implementations should also provide Unwrap() http.ResponseWriter
// or implement http.Flusher so streamingWriter can flush SSE chunks.
type ResponseStreamWriter interface {
	http.ResponseWriter
	Finish()
}

// ResponseStreamInspector wraps an upstream keyed provider response writer after
// credential scrubbing so higher editions can plug in streaming SSE detokenization or
// response inspection without modifying proxy.go.
type ResponseStreamInspector interface {
	WrapResponse(ctx context.Context, meta ResponseStreamContext, w http.ResponseWriter) ResponseStreamWriter
}

// InspectionRequest is the bounded request view passed to EgressContentInspector.
// Headers carrying credentials are intentionally excluded.
type InspectionRequest struct {
	RequestID         string
	Host              string
	Path              string
	Method            string
	ContentType       string
	ContentEncoding   string
	Body              []byte
	Oversized         bool
	MalformedEncoding bool
}

// FindingMetadata records one detector hit class and rule count. It NEVER carries the
// raw matched value.
type FindingMetadata struct {
	DetectorClass    string `json:"detector_class"`
	SensitivityClass string `json:"sensitivity_class,omitempty"`
	Rule             string `json:"rule"`
	Count            int    `json:"count"`
	Severity         string `json:"severity,omitempty"`
}

// InspectionAuditEvent is the strictly non-sensitive audit record emitted when an
// inspection policy observes, redacts, or blocks a request. It NEVER carries raw
// request text or matched secret/PII values.
type InspectionAuditEvent struct {
	RequestID           string            `json:"request_id,omitempty"`
	Host                string            `json:"host"`
	Path                string            `json:"path"`
	Method              string            `json:"method"`
	Mode                InspectionMode    `json:"mode"`
	Action              InspectionAction  `json:"action"`
	Findings            []FindingMetadata `json:"findings,omitempty"`
	DetectorClasses     []string          `json:"detector_classes,omitempty"`
	TotalMatches        int               `json:"total_matches"`
	PayloadBytes        int               `json:"payload_bytes"`
	ContentSHA256Prefix string            `json:"content_sha256_prefix,omitempty"`
	Oversized           bool              `json:"oversized,omitempty"`
	Reason              string            `json:"reason,omitempty"`
}

// InspectionResult is the outcome returned by EgressContentInspector.InspectRequest.
type InspectionResult struct {
	Action        InspectionAction
	RewrittenBody []byte
	Findings      []FindingMetadata
	TotalMatches  int
	Reason        string
	Audit         *InspectionAuditEvent
}

func newInspectionRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

func responseStreamContextFor(r *http.Request, d destination) ResponseStreamContext {
	reqPath := ""
	if r != nil && r.URL != nil {
		reqPath = r.URL.Path
	}
	method := ""
	ct := ""
	if r != nil {
		method = r.Method
		ct = r.Header.Get("Content-Type")
	}
	return ResponseStreamContext{
		RequestID:   newInspectionRequestID(),
		Host:        d.host,
		Path:        reqPath,
		Method:      method,
		ContentType: ct,
	}
}

func (p *proxy) wrapResponseStream(r *http.Request, d destination, meta ResponseStreamContext, w http.ResponseWriter) (http.ResponseWriter, ResponseStreamWriter) {
	if p == nil || p.responseInspector == nil || !d.keyed {
		return w, nil
	}
	if meta.Host == "" {
		meta = responseStreamContextFor(r, d)
	}
	wrapped := p.responseInspector.WrapResponse(r.Context(), meta, w)
	if wrapped == nil {
		return w, nil
	}
	return wrapped, wrapped
}

// inspectContent runs Policy.ContentInspector on a keyed provider request strictly
// before ProviderKey credential substitution. Returning false means a 403 refusal has
// already been written and the caller must not swap credentials or contact upstream.
func (p *proxy) inspectContent(w http.ResponseWriter, r *http.Request, d destination, meta *ResponseStreamContext) bool {
	if p == nil || p.contentInspector == nil {
		return true
	}
	mode := p.contentInspector.Mode()
	if mode == "" || mode == InspectionModeOff {
		return true
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}

	limit := DefaultMaxInspectionBytes
	if bounded, ok := p.contentInspector.(interface{ MaxBodyBytes() int }); ok {
		if n := bounded.MaxBodyBytes(); n > 0 {
			limit = n
		}
	}
	if limit > maxModelBody {
		limit = maxModelBody
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		writeContentPolicyRefusal(w, "session request denied: request body could not be read for content inspection", "egress_policy_unreadable")
		return false
	}
	origBody := r.Body
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(raw), origBody), origBody}

	if len(raw) == 0 {
		return true
	}

	ctxMeta := responseStreamContextFor(r, d)
	if meta != nil {
		*meta = ctxMeta
	}

	inspReq := &InspectionRequest{
		RequestID:       ctxMeta.RequestID,
		Host:            ctxMeta.Host,
		Path:            ctxMeta.Path,
		Method:          ctxMeta.Method,
		ContentType:     ctxMeta.ContentType,
		ContentEncoding: r.Header.Get("Content-Encoding"),
	}

	var compressed bool
	if len(r.Header.Values("Content-Type")) > 1 {
		inspReq.MalformedEncoding = true
	} else if len(raw) > limit {
		inspReq.Oversized = true
	} else {
		var oversized bool
		var encErr error
		inspReq.Body, compressed, oversized, encErr = decodeInspectionBody(r, raw, limit)
		if oversized {
			inspReq.Oversized = true
			inspReq.Body = nil
		} else if encErr != nil {
			inspReq.MalformedEncoding = true
			inspReq.Body = nil
		}
	}

	res, err := p.contentInspector.InspectRequest(r.Context(), inspReq)
	if err != nil {
		writeContentPolicyRefusal(w, "session request denied: egress content inspection failed", "egress_policy_error")
		return false
	}
	if res == nil {
		if mode == InspectionModeBlock || mode == InspectionModeRedact {
			writeContentPolicyRefusal(w, "session request denied: egress content inspection returned no decision", "egress_policy_error")
			return false
		}
		return true
	}
	if res.Action == ActionBlock {
		writeContentPolicyRefusal(w, res.Reason, "egress_policy_blocked")
		return false
	}
	if res.Action == ActionRedact && res.RewrittenBody != nil {
		_ = origBody.Close()
		rewritten := res.RewrittenBody
		r.Body = io.NopCloser(bytes.NewReader(rewritten))
		r.ContentLength = int64(len(rewritten))
		r.TransferEncoding = nil
		r.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
		r.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(rewritten)), nil
		}
		if compressed {
			r.Header.Del("Content-Encoding")
		}
		r.Header.Del("Content-MD5")
	}
	return true
}

func decodeInspectionBody(r *http.Request, raw []byte, limit int) (decoded []byte, compressed bool, oversized bool, err error) {
	var encodings []string
	for _, hdr := range r.Header.Values("Content-Encoding") {
		for _, tok := range strings.Split(hdr, ",") {
			if tok = strings.ToLower(strings.TrimSpace(tok)); tok != "" {
				encodings = append(encodings, tok)
			}
		}
	}
	if len(encodings) == 0 {
		return raw, false, false, nil
	}
	if len(encodings) > 1 {
		return nil, false, false, errors.New("stacked content-encoding")
	}
	switch encodings[0] {
	case "identity":
		return raw, false, false, nil
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, true, false, err
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
		if err != nil {
			return nil, true, false, err
		}
		if len(out) > limit {
			return nil, true, true, nil
		}
		if err := zr.Close(); err != nil {
			return nil, true, false, err
		}
		return out, true, false, nil
	case "deflate":
		return decodeInspectionDeflate(raw, limit)
	default:
		return nil, false, false, errors.New("unsupported content-encoding")
	}
}

func decodeInspectionDeflate(raw []byte, limit int) (decoded []byte, compressed bool, oversized bool, err error) {
	if zr, zerr := zlib.NewReader(bytes.NewReader(raw)); zerr == nil {
		out, rerr := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
		cerr := zr.Close()
		if rerr == nil && len(out) > limit {
			return nil, true, true, nil
		}
		if rerr == nil && cerr == nil {
			return out, true, false, nil
		}
		return nil, true, false, errors.New("corrupt zlib stream")
	}
	fr := flate.NewReader(bytes.NewReader(raw))
	out, rerr := io.ReadAll(io.LimitReader(fr, int64(limit)+1))
	cerr := fr.Close()
	if rerr == nil && len(out) > limit {
		return nil, true, true, nil
	}
	if rerr != nil || cerr != nil {
		return nil, true, false, errors.New("corrupt deflate stream")
	}
	return out, true, false, nil
}

func sanitizeRefusalCode(code string) string {
	code = strings.TrimSpace(code)
	if len(code) == 0 || len(code) > maxRefusalCodeLen {
		return defaultRefusalCode
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return defaultRefusalCode
		}
	}
	return code
}

func sanitizeRefusalMessage(message string) string {
	message = strings.TrimSpace(message)
	if len(message) == 0 || len(message) > maxRefusalMessageLen {
		return defaultRefusalMessage
	}
	for i := 0; i < len(message); i++ {
		c := message[i]
		safe := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == ' ' || c == ':' || c == ',' || c == '.' ||
			c == '-' || c == '_' || c == '/' || c == ';' ||
			c == '(' || c == ')'
		if !safe {
			return defaultRefusalMessage
		}
	}
	return message
}

// writeContentPolicyRefusal writes a structured 403 JSON error compatible with both
// Anthropic ({"type":"error","error":{...}}) and OpenAI ({"error":{...}}) clients.
// Third-party message and code strings are restricted to a bounded safe ASCII class.
func writeContentPolicyRefusal(w http.ResponseWriter, message, code string) {
	body, _ := json.Marshal(map[string]any{
		"type": "error",
		"error": map[string]string{
			"type":    "permission_error",
			"code":    sanitizeRefusalCode(code),
			"message": sanitizeRefusalMessage(message),
		},
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(body)
}
