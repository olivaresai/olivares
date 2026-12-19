// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/connectors/internal/otlptime"
	"github.com/olivaresai/olivares/sdk/model"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// Grok Build OTLP receiver.
//
// ⭐ MEASURED LIVE, not read from the documentation, against `grok 1.0.5 (5115b46bc9) [stable]` on
// 2026-08-19. Building against documentation alone previously led to THREE mistakes:
// the event names, administrator enforcement, and the hook switch.
// The fixture in `testdata/` is the BYTES that version emitted.
//
// ⛔ AND THE FIRST MEASUREMENT ALREADY CORRECTS THE OBVIOUS DESIGN: Codex emits OTLP **logs** and its receiver
// (`connectors/codex/otlp.go`) unpacks `ExportLogsServiceRequest`. **Grok emits TRACES**, to
// `POST /v1/traces` with `application/x-protobuf`. A receiver copied from Codex's would have
// answered 400 «malformed OTLP protobuf» to every export and the gap would have been read as «Grok does not
// emit». They are two different signals of the same product.
//
// What was measured on the wire, all verified on the real payload:
//
//	POST /v1/traces          application/x-protobuf
//	service.name             "grok-cli"   ← FIXED IN THE BINARY: OTEL_SERVICE_NAME does NOT change it
//	user.id, team.id         UUID, in the RESOURCE attributes
//	session_id               snake_case, consistent with the rest of Grok's wire
//	spans                    agent.prompt · session.spawn · session.handle_prompt ·
//	                         session.prepare_chat_completion · auth.lifecycle ·
//	                         mcp.server_connection · plugin.loaded · record_token_usage
//	tokens                   input_tokens · output_tokens · completion_tokens ·
//	                         cache_read_tokens · reasoning_tokens · token_type · model_id
//
// ⛔ ZERO `gen_ai.*` attributes. Grok does NOT emit in the GenAI semantic convention. The measured data is there, with
// its own names, and the mapping is translation work — not waiting for the vendor to rename them.
// Verified with a positive control: `gen_ai` comes out 0 while `service.name` comes out 2 in the same
// sweep, so the zero belongs to the wire and not to the method.
//
// ⚠ NO CONTENT IS STORED, and the measurement does not change that stance. Today the prompt text does NOT travel
// —searched literally in the payload: 0, with the positive control at 4—, but that is a property of this
// version, not a guarantee of the format. The span NAME and the attribution are stored, as in
// Codex's receiver and for the same reason: a telemetry receiver that stores bodies is an
// exfiltration surface.
const maxGrokOTLPBody = 4 << 20 // 4 MiB — a receiver with no cap is memory exhaustion on loopback

// OTLPSpan is a received span, reduced to what this connector knows how to use.
type OTLPSpan struct {
	Name      string
	Service   string
	Version   string
	UserID    string
	TeamID    string
	SessionID string
	At        time.Time
}

// OTLPReceiver accumulates what is received until someone drains it.
type OTLPReceiver struct {
	mu        sync.Mutex
	spans     []OTLPSpan
	max       int
	dropped   int
	now       func() time.Time
	path      string
	authToken string
	lis       net.Listener
	srv       *http.Server
}

// ErrOTLPAuthRequired is returned when an OTLP receiver is asked to bind a
// non-loopback address without an inbound authentication token configured.
var ErrOTLPAuthRequired = errors.New("grok: otlp receiver requires auth_token for non-loopback bind")

// ValidateOTLPBind refuses a non-loopback bind address when authToken is empty,
// while preserving zero-config loopback (127.0.0.1, ::1, localhost) defaults.
func ValidateOTLPBind(addr, authToken string) error {
	if strings.TrimSpace(authToken) != "" || netbind.IsLoopback(addr) {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrOTLPAuthRequired, addr)
}

// SetAuthToken configures an optional Bearer token required on inbound OTLP
// HTTP requests. Empty disables token authentication for loopback setups.
func (r *OTLPReceiver) SetAuthToken(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authToken = strings.TrimSpace(token)
}

func (r *OTLPReceiver) currentAuthToken() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authToken
}

func bearerTokenMatches(headerValue, want string) bool {
	if want == "" {
		return true
	}
	scheme, token, ok := strings.Cut(headerValue, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1
}

// NewOTLPReceiver builds the receiver. An empty `path` uses the MEASURED path (`/v1/traces`).
func NewOTLPReceiver(path string, limit int, now func() time.Time) *OTLPReceiver {
	if limit <= 0 {
		limit = 10000
	}
	if now == nil {
		now = time.Now
	}
	if path == "" {
		path = "/v1/traces"
	}
	return &OTLPReceiver{max: limit, now: now, path: path}
}

// ServeHTTP accepts the traces export and answers with the EMPTY OTLP body that the exporter
// expects. A 404 on the wrong path would make the agent retry forever without anyone
// noticing, so the path is declared and not guessed.
func (r *OTLPReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if token := r.currentAuthToken(); token != "" && !bearerTokenMatches(req.Header.Get("Authorization"), token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if req.URL.Path != r.path {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxGrokOTLPBody+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > maxGrokOTLPBody {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	var export coltracepb.ExportTraceServiceRequest
	if err := proto.Unmarshal(body, &export); err != nil {
		http.Error(w, "malformed OTLP protobuf", http.StatusBadRequest)
		return
	}
	r.Ingest(&export)
	w.WriteHeader(http.StatusOK)
	resp, _ := proto.Marshal(&coltracepb.ExportTraceServiceResponse{})
	_, _ = w.Write(resp)
}

// Ingest reduces the export to attributed spans. Exported so that the test can feed it with
// the REAL BYTES without starting a server.
func (r *OTLPReceiver) Ingest(export *coltracepb.ExportTraceServiceRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rs := range export.GetResourceSpans() {
		res := rs.GetResource().GetAttributes()
		base := OTLPSpan{
			Service: attrStr(res, "service.name"),
			Version: attrStr(res, "service.version"),
			UserID:  attrStr(res, "user.id"),
			TeamID:  attrStr(res, "team.id"),
		}
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				s := base
				s.Name = sp.GetName()
				// The session id travels per span, not per resource, and in snake_case: it is looked up
				// where it IS, and the resource stays as a fallback in case a version moves it up.
				if v := attrStr(sp.GetAttributes(), "session_id"); v != "" {
					s.SessionID = v
				} else {
					s.SessionID = attrStr(res, "session_id")
				}
				sent, _ := otlptime.Sender(sp.GetStartTimeUnixNano())
				s.At = otlptime.Stamp(sent, r.now())
				if len(r.spans) >= r.max {
					r.spans = r.spans[1:]
					r.dropped++
				}
				r.spans = append(r.spans, s)
			}
		}
	}
}

// Drain returns what was accumulated and how many were discarded because of the cap. The discard is RETURNED instead
// of kept quiet: a receiver that loses silently turns a gap into a green.
func (r *OTLPReceiver) Drain() ([]OTLPSpan, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out, drop := r.spans, r.dropped
	r.spans, r.dropped = nil, 0
	return out, drop
}

// Serve binds the receiver to an already-open listener. The listener is opened in Open and NOT here, for the
// same reason as in Codex and Claude: an occupied port has to fail where the SDK expects the
// error, not halfway through a collection. Non-loopback listeners without an auth token fail closed.
func (r *OTLPReceiver) Serve(lis net.Listener) {
	if lis != nil && lis.Addr() != nil {
		if err := ValidateOTLPBind(lis.Addr().String(), r.currentAuthToken()); err != nil {
			_ = lis.Close()
			return
		}
	}
	r.lis = lis
	mux := http.NewServeMux()
	mux.Handle("/", r)
	r.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = r.srv.Serve(lis) }()
}

// Close shuts the receiver down. If it never got to serve, it at least closes the listener: leaving a bound port
// after a failed Open is what makes the next start fail for the wrong reason.
func (r *OTLPReceiver) Close(ctx context.Context) error {
	if r.srv == nil {
		if r.lis != nil {
			return r.lis.Close()
		}
		return nil
	}
	return r.srv.Shutdown(ctx)
}

func attrStr(attrs []*commonpb.KeyValue, key string) string {
	for _, kv := range attrs {
		if kv.GetKey() == key {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

// hallazgoOTLP reports what the receiver has seen since the last collection. It is what turns
// `otelSeen` into a measured fact instead of an assumption, which is literally what the watchdog
// needs (`connectors/claude/watchdog.go`: requires `otelSeen && hookSeen` to be able to speak of a
// gap).
//
// ⚠ Returns `false` when the receiver is OFF, and that is NOT the same as «zero telemetry».
// Emitting a «0 spans» finding with the receiver off would tell the operator the agent does not
// report, when what is happening is that nobody is listening: it is the three answers again, and the
// difference between «I did not look» and «it is empty» is exactly the one this product cannot confuse.
func (s *Source) hallazgoOTLP() (model.FindingReport, bool) {
	if s.otlp == nil {
		return model.FindingReport{}, false
	}
	spans, descartados := s.otlp.Drain()
	at := s.clock().UTC()
	base := model.FindingReport{
		Kind:        findingKindPosture,
		SubjectKind: subjectSandbox,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
		Severity:    model.SeverityInfo,
	}
	sesiones := map[string]bool{}
	for _, sp := range spans {
		if sp.SessionID != "" {
			sesiones[sp.SessionID] = true
		}
	}
	// The discard goes FIRST and with its own severity: a receiver that loses silently turns
	// a telemetry gap into a green, which is the most expensive way a gate can fail.
	if descartados > 0 {
		base.Severity = model.SeverityHigh
		base.Title = "The Grok Build OTLP receiver DROPPED " + strconv.Itoa(descartados) +
			" span(s) at the retention limit: missing telemetry is not absent telemetry, and such " +
			"a gap looks like an agent that stopped reporting"
		return base, true
	}
	if len(spans) == 0 {
		base.Title = "The Grok Build OTLP receiver is LISTENING on " + s.otlpAddr +
			s.otlpPath + " and has received nothing since the last collection — point the agent's " +
			"OTEL_EXPORTER_OTLP_ENDPOINT here if traces were expected"
		return base, true
	}
	base.Title = "Grok Build reported " + strconv.Itoa(len(spans)) + " span(s) from " +
		strconv.Itoa(len(sesiones)) + " session(s) over OTLP at " + s.otlpAddr + s.otlpPath
	return base, true
}
