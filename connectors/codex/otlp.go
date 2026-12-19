// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0
//
// otlp.go — the Codex OTLP/HTTP receiver.
//
// ⛔ WHY IT EXISTS AND WHY HTTP ONLY. The Codex coverage census left the OTLP receiver as "the only
//
//	significant gap" on the Codex side, and it drags two more along: without it the watchdog cannot
//	be armed (`connectors/claude/watchdog.go:93` requires `otelSeen && hookSeen`) and GenAI semconv
//	has nowhere to land.
//
// ⭐ AND IT IS NOT BUILT AGAINST THE DOCUMENTATION: the wire contract is MEASURED LIVE against
//
//	`codex-cli 0.147.0`, with a probe that dumped the bytes without parsing them and a positive
//	control before anything was believed:
//
//	  · POST to **`/`**, NOT to `/v1/logs`. The authorized endpoint is used AS IS, so a
//	    collector that only serves the canonical OTLP path receives nothing — and that is exactly
//	    the kind of failure that looks like "the agent does not emit" instead of "I am not
//	    listening where it speaks".
//	  · `Content-Type: application/x-protobuf`.
//	  · `service.name = codex_exec`, `service.version = 0.147.0`.
//	  · LOGS only: the `codex_otel.log_only` marker travels in the record.
//
// ⚠ IT RECEIVES AND STORES; IT DOES NOT EMIT. This connector is PULL (`Gather` pulls from APIs)
//
//	and a receiver is PUSH. Mixing the two cycles here would force holding an `sdk.Sink` beyond its
//	call, which is where context leaks are born. What is received accumulates and `Gather` drains
//	it: the connector's contract does not change.
package codex

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/connectors/internal/otlptime"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// Body limit. A receiver with no cap is a memory-exhaustion vector on a port that,
// like Claude's, goes UNAUTHENTICATED on loopback.
const maxOTLPBody = 4 << 20 // 4 MiB

// otlpEvent is a received record, reduced to what this connector knows how to use today.
//
// ⚠ Deliberately does NOT keep the log body. What was measured includes `codex.user_prompt`, and the text
// of a prompt is customer content: capturing it by default would turn a telemetry receiver
// into an exfiltration surface. The event NAME and the attribution are kept.
type otlpEvent struct {
	Name      string
	Service   string
	Version   string
	At        time.Time
	SessionID string
}

// otlpReceiver accumulates what is received until Gather drains it.
type otlpReceiver struct {
	mu     sync.Mutex
	events []otlpEvent
	// retention cap: if nobody drains, the OLDEST are discarded and how many is counted.
	max       int
	dropped   int
	now       func() time.Time
	lis       net.Listener
	srv       *http.Server
	pathOnly  string
	authToken string
}

// errOTLPAuthRequired is returned when an OTLP receiver is asked to bind a
// non-loopback address without an inbound authentication token configured.
var errOTLPAuthRequired = errors.New("codex: otlp receiver requires auth_token for non-loopback bind")

// validateOTLPBind refuses a non-loopback bind address when authToken is empty,
// while preserving zero-config loopback (127.0.0.1, ::1, localhost) defaults.
func validateOTLPBind(addr, authToken string) error {
	if strings.TrimSpace(authToken) != "" || netbind.IsLoopback(addr) {
		return nil
	}
	return fmt.Errorf("%w: %q", errOTLPAuthRequired, addr)
}

func (r *otlpReceiver) setAuthToken(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authToken = strings.TrimSpace(token)
}

func (r *otlpReceiver) currentAuthToken() string {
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

func newOTLPReceiver(path string, limit int, now func() time.Time) *otlpReceiver {
	if limit <= 0 {
		limit = 10000
	}
	if now == nil {
		now = time.Now
	}
	if path == "" {
		path = "/"
	}
	return &otlpReceiver{max: limit, now: now, pathOnly: path}
}

// ServeHTTP accepts the logs export. It answers 200 with an EMPTY OTLP response body, which is
// what the exporter expects; a 404 on the wrong path would make the agent retry forever
// without anyone noticing.
func (r *otlpReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if token := r.currentAuthToken(); token != "" && !bearerTokenMatches(req.Header.Get("Authorization"), token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// ⛔ The path is compared EXACTLY against the configured one. Accepting any looks convenient and erases
	//    the signal that the exporter moved — which is precisely the fact that had to be measured.
	if req.URL.Path != r.pathOnly {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxOTLPBody+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > maxOTLPBody {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	var export collogspb.ExportLogsServiceRequest
	if err := proto.Unmarshal(body, &export); err != nil {
		// ⚠ An unreadable body is NOT a 200. Accepting it silently would leave the receiver «green» without
		//    having received anything, which is the failure shape this whole piece of work keeps avoiding.
		http.Error(w, "malformed OTLP protobuf", http.StatusBadRequest)
		return
	}
	r.ingest(&export)
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
	resp, _ := proto.Marshal(&collogspb.ExportLogsServiceResponse{})
	_, _ = w.Write(resp)
}

func (r *otlpReceiver) ingest(export *collogspb.ExportLogsServiceRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rl := range export.GetResourceLogs() {
		svc := attrString(rl.GetResource().GetAttributes(), "service.name")
		ver := attrString(rl.GetResource().GetAttributes(), "service.version")
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				name := attrString(rec.GetAttributes(), "event.name")
				if name == "" {
					continue
				}
				sent, _ := otlptime.Sender(rec.GetTimeUnixNano())
				at := otlptime.Stamp(sent, r.now()).UTC()
				ev := otlpEvent{
					Name:      name,
					Service:   svc,
					Version:   ver,
					At:        at,
					SessionID: attrString(rec.GetAttributes(), "session.id"),
				}
				if len(r.events) >= r.max {
					// The OLDEST is discarded and counted: a receiver that goes mute when
					// full lies by omission.
					r.events = r.events[1:]
					r.dropped++
				}
				r.events = append(r.events, ev)
			}
		}
	}
}

// drain returns what was accumulated and how many were discarded, and leaves the buffer empty.
func (r *otlpReceiver) drain() ([]otlpEvent, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	evs, dropped := r.events, r.dropped
	r.events, r.dropped = nil, 0
	return evs, dropped
}

// serve starts the server on the listener already admitted in Open.
// Non-loopback listeners without an auth token fail closed.
func (r *otlpReceiver) serve(lis net.Listener) {
	if lis != nil && lis.Addr() != nil {
		if err := validateOTLPBind(lis.Addr().String(), r.currentAuthToken()); err != nil {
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

func (r *otlpReceiver) close(ctx context.Context) error {
	if r.srv == nil {
		if r.lis != nil {
			return r.lis.Close()
		}
		return nil
	}
	return r.srv.Shutdown(ctx)
}

func attrString(attrs []*commonpb.KeyValue, key string) string {
	for _, kv := range attrs {
		if kv.GetKey() != key {
			continue
		}
		if s := kv.GetValue().GetStringValue(); s != "" {
			return s
		}
		return strings.TrimSpace(fmt.Sprint(kv.GetValue().GetValue()))
	}
	return ""
}
