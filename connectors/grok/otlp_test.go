// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// The fixture is the BYTES that `grok 1.0.5 (5115b46bc9) [stable]` emitted on 2026-08-19 in a
// real session (`grok -p`), captured with OTEL_EXPORTER_OTLP_ENDPOINT pointing at a measuring
// receiver. Its three real identifiers are replaced by synthetic ones OF THE SAME LENGTH —
// protobuf carries a length prefix, so changing it would have broken the payload—, and no
// account UUID remains: this repository is exported.
// There are TWO exports of ONE session, and both are kept on purpose: emission arrives in phases and
// each phase carries different things. The start brings `session.spawn`; the turn brings `agent.prompt`,
// `session.handle_prompt` and `input_tokens`. Measuring on just one and speaking of «what Grok emits»
// is the mistake I already made when deriving the attribute list from the two JSON files TOGETHER and
// attributing it to one: the test failed naming exactly the two spans that were missing.
const (
	fixtureArranque = "testdata/otlp-traces-grok-1.0.5-startup.bin"
	fixtureTurno    = "testdata/otlp-traces-grok-1.0.5-turn.bin"
)

var fixtures = []string{fixtureArranque, fixtureTurno}

func realExport(t *testing.T, path string) *coltracepb.ExportTraceServiceRequest {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("without the fixture nothing is measured: %v", err)
	}
	var e coltracepb.ExportTraceServiceRequest
	if err := proto.Unmarshal(b, &e); err != nil {
		t.Fatalf("the REAL bytes of grok 1.0.5 must unpack as OTLP traces: %v", err)
	}
	return &e
}

func TestOTLPReceiverAgainstRealGrokBytes(t *testing.T) {
	r := NewOTLPReceiver("", 0, nil)
	for _, f := range fixtures {
		r.Ingest(realExport(t, f))
	}
	spans, dropped := r.Drain()
	if len(spans) == 0 {
		t.Fatal("36 KB of a real session cannot produce ZERO spans")
	}
	if dropped != 0 {
		t.Fatalf("nothing should be discarded with the default cap, %d were discarded", dropped)
	}

	// Attribution: what was measured, not what was documented.
	for _, s := range spans {
		if s.Service != "grok-cli" {
			t.Fatalf("measured service.name is %q, not %q — and the BINARY sets it: "+
				"OTEL_SERVICE_NAME does not change it, checked live", "grok-cli", s.Service)
		}
	}
	if spans[0].UserID == "" || spans[0].TeamID == "" {
		t.Fatalf("user.id and team.id travel in the RESOURCE attributes: %+v", spans[0])
	}

	// session_id is what lets this trace be CORRELATED with the hook of the same session, which is
	// literally what `watchdog.sweep` requires (otelSeen && hookSeen). Without this assertion the
	// receiver could leave it empty and the four tests stayed green.
	conSesion := 0
	for _, sp := range spans {
		if sp.SessionID != "" {
			conSesion++
		}
	}
	if conSesion == 0 {
		t.Fatal("no span carries session_id: the trace cannot be matched with its hook, " +
			"and the watchdog would never see the pair it looks for")
	}

	// The span names that the OTLP→semconv→SDK→watchdog chain needs to recognize.
	vistos := map[string]bool{}
	for _, s := range spans {
		vistos[s.Name] = true
	}
	for _, quiero := range []string{"agent.prompt", "session.spawn", "session.handle_prompt"} {
		if !vistos[quiero] {
			t.Errorf("span %q was in the real emission and the receiver does not report it", quiero)
		}
	}
}

// The NEGATIVE contract that decides the «GenAI semconv» row, with its positive control beside it: without it,
// a zero could belong to the method and not to the wire.
func TestRealGrokEmissionCarriesNoGenAISemconv(t *testing.T) {
	// the zero is required in BOTH phases…
	for _, f := range fixtures {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%v", err)
		}
		if bytes.Contains(b, []byte("gen_ai")) {
			t.Fatalf("%s: grok 1.0.5 did NOT emit the GenAI convention; if it does now, the mapping changes shape", f)
		}
	}
	// …and the positive control is required where EACH thing really is, not in the corpus together.
	arranque, _ := os.ReadFile(fixtureArranque)
	turno, _ := os.ReadFile(fixtureTurno)
	for _, c := range []struct {
		datos []byte
		clave string
	}{
		{arranque, "grok-cli"}, {arranque, "session_id"}, {arranque, "model_id"},
		{turno, "input_tokens"}, {turno, "agent.prompt"}, {turno, "session.handle_prompt"},
	} {
		if !bytes.Contains(c.datos, []byte(c.clave)) {
			t.Fatalf("positive control down at %q: without it, the gen_ai zero would prove nothing", c.clave)
		}
	}
}

// The receiver's privacy posture does NOT depend on the provider being nice.
func TestReceiverKeepsNoContent(t *testing.T) {
	r := NewOTLPReceiver("", 0, nil)
	for _, f := range fixtures {
		r.Ingest(realExport(t, f))
	}
	spans, _ := r.Drain()
	for _, s := range spans {
		for _, campo := range []string{s.Name, s.Service, s.Version, s.UserID, s.TeamID, s.SessionID} {
			if len(campo) > 200 {
				t.Fatalf("a field of %d bytes is not attribution, it is content: %.60q", len(campo), campo)
			}
		}
	}
	// And the prompt of that session does not travel: measured, and pinned here so that it shows if it changes.
	b, _ := os.ReadFile(fixtureTurno)
	if bytes.Contains(b, []byte("responde solamente")) {
		t.Fatal("the prompt text has started to travel in the trace: the receiver must redact it")
	}
}

func TestReceiverHTTPContract(t *testing.T) {
	r := NewOTLPReceiver("", 0, nil)
	b, _ := os.ReadFile(fixtureTurno)

	// the MEASURED path accepts and answers the empty OTLP body that the exporter expects
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(b)))
	if w.Code != http.StatusOK {
		t.Fatalf("POST /v1/traces with real bytes must be 200, was %d", w.Code)
	}
	if spans, _ := r.Drain(); len(spans) == 0 {
		t.Fatal("and it must have ingested")
	}

	// another path does NOT, and it says so: a silent 404 makes the agent retry forever
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/logs", bytes.NewReader(b)))
	if w.Code != http.StatusNotFound {
		t.Fatalf("the LOGS path is not this receiver's: expected 404, was %d", w.Code)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/traces", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET exports nothing: expected 405, was %d", w.Code)
	}

	w = httptest.NewRecorder()
	grande := strings.Repeat("x", maxGrokOTLPBody+1)
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/traces", strings.NewReader(grande)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a body above the cap is 413, was %d", w.Code)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/traces", strings.NewReader("no es protobuf")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("garbage is 400, was %d", w.Code)
	}
}

// The wiring, end to end: the connector opens the port in Open, the agent exports, and Gather
// turns what was received into an observation. Without this the receiver was code nobody called.
func TestReceiverWiredThroughOpenGatherClose(t *testing.T) {
	dir := t.TempDir()
	s := New()
	s.now = func() time.Time { return time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC) }
	cfg := map[string]string{
		"config_path":         filepath.Join(dir, "no-existe.toml"),
		"requirements_path":   filepath.Join(dir, "no-existe-req.toml"),
		"disabled_hooks_path": filepath.Join(dir, "no-existe-hooks"),
		"otlp_http":           "true",
		"otlp_http_addr":      "127.0.0.1:0", // ephemeral port: two tests cannot collide
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: cfg}); err != nil {
		t.Fatalf("Open with the receiver on: %v", err)
	}
	defer func() { _ = s.Close(context.Background()) }()
	if s.otlpLis == nil {
		t.Fatal("Open said yes and left no listener: the port is bound in Open, not in Gather")
	}

	// the agent exports EXACTLY the bytes that grok 1.0.5 emitted
	b, err := os.ReadFile(fixtureTurno)
	if err != nil {
		t.Fatalf("%v", err)
	}
	url := "http://" + s.otlpLis.Addr().String() + "/v1/traces"
	resp, err := http.Post(url, "application/x-protobuf", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("the exporter could not deliver to %s: %v", url, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the exporter expected 200, got %d", resp.StatusCode)
	}

	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	var visto string
	for _, f := range sink.findings() {
		if strings.Contains(f.Title, "OTLP") {
			visto = f.Title
		}
	}
	if visto == "" {
		t.Fatal("a real export arrived and Gather emitted no OTLP observation")
	}
	if !strings.Contains(visto, "session") || strings.Contains(visto, " 0 span") {
		t.Fatalf("the observation must count spans and sessions of what was received, it said: %q", visto)
	}
}

// ⛔ The distinction this connector CANNOT lose: off ≠ empty. A «0 spans» finding with
// the receiver off would tell the operator their agent stopped reporting when what is happening is that
// nobody is listening. They are the three answers, in the place where it is cheapest to confuse them.
func TestSilentWhenTheReceiverIsOff(t *testing.T) {
	dir := t.TempDir()
	s := New()
	s.now = func() time.Time { return time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC) }
	cfg := map[string]string{
		"config_path":         filepath.Join(dir, "no-existe.toml"),
		"requirements_path":   filepath.Join(dir, "no-existe-req.toml"),
		"disabled_hooks_path": filepath.Join(dir, "no-existe-hooks"),
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: cfg}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.otlpLis != nil {
		t.Fatal("the receiver is OFF by default: binding a port is the operator's decision")
	}
	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, f := range sink.findings() {
		if strings.Contains(f.Title, "OTLP") {
			t.Fatalf("with the receiver off, telemetry is not discussed, and it said: %q", f.Title)
		}
	}
	// …and when on it DOES speak, even if nothing has arrived: that is «listening and empty», which is
	// a different and useful observation. Without this half, the one above would be passed by a mute connector.
	s2 := New()
	s2.now = s.now
	cfg["otlp_http"], cfg["otlp_http_addr"] = "true", "127.0.0.1:0"
	if err := s2.Open(context.Background(), sdk.Config{Settings: cfg}); err != nil {
		t.Fatalf("Open encendido: %v", err)
	}
	defer func() { _ = s2.Close(context.Background()) }()
	sink2 := &captureSink{}
	if err := s2.Gather(context.Background(), sink2); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	hallado := false
	for _, f := range sink2.findings() {
		if strings.Contains(f.Title, "LISTENING") {
			hallado = true
		}
	}
	if !hallado {
		t.Fatal("on and without traffic it must say it is LISTENING: if it stayed quiet, " +
			"the test above would be passed by a connector that never speaks of OTLP")
	}
}

// The HIGHEST-severity path, which survived the first mutation round: if the receiver
// reaches its cap and discards, that has to come out through the observation. A receiver that loses
// silently turns a telemetry gap into a green, which is the most expensive way to fail.
func TestDroppedSpansAreReportedAndLoud(t *testing.T) {
	s := New()
	s.now = func() time.Time { return time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC) }
	s.otlpAddr, s.otlpPath = "127.0.0.1:0", "/v1/traces"
	s.otlp = NewOTLPReceiver("", 2, s.now) // tiny cap against a real payload
	s.otlp.Ingest(realExport(t, fixtureTurno))

	f, ok := s.hallazgoOTLP()
	if !ok {
		t.Fatal("with the receiver on there is always an observation")
	}
	if !strings.Contains(f.Title, "DROPPED") {
		t.Fatalf("the discard must be NAMED, not deduced from a low count: %q", f.Title)
	}
	if f.Severity != model.SeverityHigh {
		t.Fatalf("losing telemetry silently is not informational, it is high: %v", f.Severity)
	}
	// and the NUMBER, because «there were discards» without how many sizes nothing
	if !strings.ContainsAny(f.Title, "0123456789") {
		t.Fatalf("the observation must say HOW MANY were discarded: %q", f.Title)
	}
}
