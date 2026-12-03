// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0
//
// The Codex OTLP receiver, tested against the contract MEASURED live.
//
// ⛔ The constants in this file are not invented: they come from a real capture of
// `codex-cli 0.147.0` with a probe that dumped the bytes without parsing them. A test written
// against an assumed schema measures the assumption.
package codex

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

func kv(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{
		Key:   k,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}},
	}
}

// exportMedido reproduces the captured FORM: service.name=codex_exec, version 0.147.0 and a
// record with its `event.name`.
func exportMedido(eventos ...string) []byte {
	var recs []*logspb.LogRecord
	for i, e := range eventos {
		recs = append(recs, &logspb.LogRecord{
			TimeUnixNano: uint64(time.Unix(1700000000+int64(i), 0).UnixNano()),
			Attributes:   []*commonpb.KeyValue{kv("event.name", e)},
		})
	}
	req := &collogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{
			Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
				kv("service.name", "codex_exec"),
				kv("service.version", "0.147.0"),
			}},
			ScopeLogs: []*logspb.ScopeLogs{{LogRecords: recs}},
		}},
	}
	b, _ := proto.Marshal(req)
	return b
}

func TestOTLPReceiverAcceptsTheMeasuredShape(t *testing.T) {
	r := newOTLPReceiver("/", 100, func() time.Time { return time.Unix(0, 0) })
	// ⛔ THE PATH IS «/», and that is half the value of this test. Codex's exporter uses the
	//    authorized endpoint AS IS: a receiver that only served `/v1/logs` would return 404 and the
	//    agent would retry forever, with the console saying «Codex does not emit telemetry».
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(
		exportMedido("codex.startup_phase", "codex.user_prompt")))
	req.Header.Set("Content-Type", "application/x-protobuf")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST to / returned %d, 200 was expected", w.Code)
	}
	evs, dropped := r.drain()
	if dropped != 0 {
		t.Errorf("dropped=%d, 0 was expected", dropped)
	}
	if len(evs) != 2 {
		t.Fatalf("recibidos %d eventos, se esperaban 2", len(evs))
	}
	if evs[0].Name != "codex.startup_phase" || evs[1].Name != "codex.user_prompt" {
		t.Errorf("nombres de evento perdidos: %+v", evs)
	}
	if evs[0].Service != "codex_exec" || evs[0].Version != "0.147.0" {
		t.Errorf("resource attribution lost: service=%q version=%q", evs[0].Service, evs[0].Version)
	}
}

// ⛔ THE WRONG PATH HAS TO BE 404, not a silent 200. If it accepted any path, the day
// the exporter moves the receiver would stay «green» without receiving anything — which is the failure shape
// this receiver exists not to have.
func TestOTLPReceiverRefusesAnotherPath(t *testing.T) {
	r := newOTLPReceiver("/", 100, nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/logs", bytes.NewReader(exportMedido("codex.api_request")))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("a different path returned %d, 404 was expected", w.Code)
	}
	if evs, _ := r.drain(); len(evs) != 0 {
		t.Errorf("%d event(s) were ingested from the wrong path", len(evs))
	}
}

// An unreadable body is NOT a 200: accepting it would leave the receiver green without having received anything.
func TestOTLPReceiverRefusesGarbage(t *testing.T) {
	r := newOTLPReceiver("/", 100, nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte("esto no es protobuf")))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("an unreadable body returned %d, 400 was expected", w.Code)
	}
}

// ⚠ When full it discards the OLDEST and COUNTS it. A receiver that goes mute when full lies
// by omission, and the discard count is the only way to know from outside.
func TestOTLPReceiverCountsWhatItDrops(t *testing.T) {
	r := newOTLPReceiver("/", 2, nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(
		exportMedido("uno", "dos", "tres", "cuatro")))
	r.ServeHTTP(w, req)
	evs, dropped := r.drain()
	if len(evs) != 2 {
		t.Fatalf("retuvo %d, se esperaban 2", len(evs))
	}
	if dropped != 2 {
		t.Fatalf("descartados=%d, se esperaban 2", dropped)
	}
	if evs[0].Name != "tres" || evs[1].Name != "cuatro" {
		t.Errorf("it discarded the NEW ones instead of the old: %+v", evs)
	}
}

// CONTROL THAT MUST NOT FIRE: an export WITHOUT `event.name` contributes nothing this connector knows how to
// use, and is ignored without error. If this cell turned red, the receiver would be inventing
// events from records that do not name them.
func TestOTLPReceiverIgnoresRecordsWithoutEventName(t *testing.T) {
	req := &collogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{
			ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{}}}},
		}},
	}
	b, _ := proto.Marshal(req)
	r := newOTLPReceiver("/", 100, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(b)))
	if w.Code != http.StatusOK {
		t.Fatalf("returned %d, 200 was expected", w.Code)
	}
	if evs, _ := r.drain(); len(evs) != 0 {
		t.Errorf("invented %d unnamed event(s)", len(evs))
	}
}
