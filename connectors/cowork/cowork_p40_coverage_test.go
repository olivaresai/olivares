// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cowork

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func p40KV(k string, v *commonpb.AnyValue) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: v}
}

func TestConfigAndDescriptorP40(t *testing.T) {
	desc := descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	// Defaults when empty.
	def := loadConfig(sdk.Config{})
	if !def.enableHTTP || def.httpAddr != defaultHTTPAddr || def.logsPath != defaultLogsPath ||
		def.authHeader != defaultAuthHeader || def.requireService != defaultRequireService || def.orgRef != defaultOrgRef {
		t.Fatalf("unexpected default config: %+v", def)
	}

	// Explicit empty require_service is honored (accept-any), relative logs_path falls back, invalid gateway ignored.
	custom := loadConfig(sdk.Config{Settings: map[string]string{
		cfgEnableHTTP:      "false",
		cfgHTTPAddr:        "127.0.0.1:9999",
		cfgLogsPath:        "no-leading-slash",
		cfgRequireService:  "",
		cfgGateway:         "not-a-real-gateway",
		cfgContentCapture:  "true",
		cfgAllowPublicBind: "true",
		cfgOrgRef:          "org-42",
	}})
	if custom.enableHTTP {
		t.Error("enableHTTP = true, want false")
	}
	if custom.logsPath != defaultLogsPath {
		t.Errorf("logsPath = %q, want %q", custom.logsPath, defaultLogsPath)
	}
	if custom.requireService != "" {
		t.Errorf("requireService = %q, want empty", custom.requireService)
	}
	if custom.gateway != "" {
		t.Errorf("invalid gateway should degrade to empty, got %q", custom.gateway)
	}
	if !custom.contentCapture || !custom.allowPublicBind || custom.orgRef != "org-42" {
		t.Errorf("unexpected custom flags: %+v", custom)
	}
}

func TestAttrsTypedGettersP40(t *testing.T) {
	res := []*commonpb.KeyValue{
		nil,
		p40KV("", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "ignored"}}),
		p40KV("override", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "resource"}}),
		p40KV("int_native", &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 42}}),
		p40KV("int_double", &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 7.9}}),
		p40KV("int_str", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "99"}}),
		p40KV("int_bad", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "not-a-number"}}),
		p40KV("flt_double", &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 3.5}}),
		p40KV("flt_int", &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 5}}),
		p40KV("flt_str", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "2.25"}}),
		p40KV("bool_native", &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}),
		p40KV("bool_str", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "false"}}),
		p40KV("bytes_val", &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("raw")}}),
		p40KV("obj_json", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: `{"path":"/tmp/a"}`}}),
		p40KV("obj_kv", &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{
			KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{
				p40KV("k1", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "v1"}}),
				p40KV("k2", &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{
					ArrayValue: &commonpb.ArrayValue{Values: []*commonpb.AnyValue{
						{Value: &commonpb.AnyValue_IntValue{IntValue: 1}},
						{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}},
						{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 1.5}},
					}},
				}}),
				p40KV("nested", &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{
					KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{
						p40KV("inner", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "ok"}}),
					}},
				}}),
			}},
		}}),
	}
	rec := []*commonpb.KeyValue{
		p40KV("override", &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "record"}}),
	}

	a := newAttrs(res, rec)
	if a.str("override") != "record" {
		t.Errorf("override = %q, want record", a.str("override"))
	}
	if a.str("int_native") != "42" || a.str("bool_native") != "true" || a.str("flt_double") != "3.5" || a.str("bytes_val") != "raw" || a.str("missing") != "" {
		t.Errorf("str conversions unexpected: int=%q bool=%q flt=%q bytes=%q", a.str("int_native"), a.str("bool_native"), a.str("flt_double"), a.str("bytes_val"))
	}

	if v, ok := a.intVal("int_native"); !ok || v != 42 {
		t.Errorf("intVal(int_native) = (%d, %v)", v, ok)
	}
	if v, ok := a.intVal("int_double"); !ok || v != 7 {
		t.Errorf("intVal(int_double) = (%d, %v)", v, ok)
	}
	if v, ok := a.intVal("int_str"); !ok || v != 99 {
		t.Errorf("intVal(int_str) = (%d, %v)", v, ok)
	}
	if _, ok := a.intVal("int_bad"); ok {
		t.Error("intVal(int_bad) expected false")
	}
	if _, ok := a.intVal("missing"); ok {
		t.Error("intVal(missing) expected false")
	}

	if v, ok := a.floatVal("flt_double"); !ok || v != 3.5 {
		t.Errorf("floatVal(flt_double) = (%v, %v)", v, ok)
	}
	if v, ok := a.floatVal("flt_int"); !ok || v != 5 {
		t.Errorf("floatVal(flt_int) = (%v, %v)", v, ok)
	}
	if v, ok := a.floatVal("flt_str"); !ok || v != 2.25 {
		t.Errorf("floatVal(flt_str) = (%v, %v)", v, ok)
	}
	if _, ok := a.floatVal("int_bad"); ok {
		t.Error("floatVal(int_bad) expected false")
	}

	if v, ok := a.boolVal("bool_native"); !ok || !v {
		t.Errorf("boolVal(bool_native) = (%v, %v)", v, ok)
	}
	if v, ok := a.boolVal("bool_str"); !ok || v {
		t.Errorf("boolVal(bool_str) = (%v, %v)", v, ok)
	}
	if _, ok := a.boolVal("int_bad"); ok {
		t.Error("boolVal(int_bad) expected false")
	}

	if obj := a.objectVal("obj_json"); !reflect.DeepEqual(obj, map[string]any{"path": "/tmp/a"}) {
		t.Errorf("objectVal(obj_json) = %#v", obj)
	}
	if obj := a.objectVal("obj_kv"); obj["k1"] != "v1" {
		t.Errorf("objectVal(obj_kv) = %#v", obj)
	}
	if obj := a.objectVal("missing"); obj != nil {
		t.Errorf("objectVal(missing) = %#v, want nil", obj)
	}
	if anyToGo(nil) != nil || anyToString(nil) != "" {
		t.Error("nil AnyValue conversions should be empty/nil")
	}
}

func TestIdentityHelpersP40(t *testing.T) {
	if got := AccountRef("acct-1", "uuid-1", "user-1"); got != "acct-1" {
		t.Errorf("AccountRef = %q, want acct-1", got)
	}
	if got := AccountRef("", "uuid-1", "user-1"); got != "uuid-1" {
		t.Errorf("AccountRef = %q, want uuid-1", got)
	}
	if got := AccountRef("", "", "user-1"); got != "user-1" {
		t.Errorf("AccountRef = %q, want user-1", got)
	}
	if got := AccountRef("", "", ""); got != "" {
		t.Errorf("AccountRef = %q, want empty", got)
	}

	at := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	if edges := identityEdges(coworkIdentity{}, at); edges != nil {
		t.Fatalf("empty session should yield nil edges, got %+v", edges)
	}
	edges := identityEdges(coworkIdentity{
		sessionID:   "sess-1",
		orgID:       "org-1",
		accountUUID: "uuid-1",
	}, at)
	if len(edges) != 2 {
		t.Fatalf("got %d identity edges, want 2: %+v", len(edges), edges)
	}
	if edges[0].ResourceKind != resIdentityAccount || edges[0].ResourceRef != "uuid-1" || edges[0].Mode != model.ModeUnknown {
		t.Errorf("account edge = %+v", edges[0])
	}
	if edges[1].ResourceKind != resIdentityOrg || edges[1].ResourceRef != "org-1" {
		t.Errorf("org edge = %+v", edges[1])
	}

	seen := newIdentitySeen()
	if seen.first("") {
		t.Error("empty session should never be first")
	}
	if !seen.first("sess-1") {
		t.Error("first call for sess-1 should return true")
	}
	if seen.first("sess-1") {
		t.Error("second call for sess-1 should return false")
	}
}

func TestOTLPHTTPHandlerAuthAndSignalsP40(t *testing.T) {
	var events []coworkEvent
	rec := &receiver{
		onEvent:        func(ev coworkEvent) { events = append(events, ev) },
		requireService: serviceNameCowork,
		authHeader:     "X-Shared-Secret",
		authToken:      "secret-p40",
		now:            func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) },
	}
	handler := rec.httpHandler(defaultLogsPath)

	// Missing auth header -> 401.
	req := httptest.NewRequest(http.MethodPost, defaultLogsPath, bytes.NewReader([]byte(`{}`)))
	rw := httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth status = %d, want 401", rw.Code)
	}

	// Wrong HTTP method with valid auth -> 405.
	req = httptest.NewRequest(http.MethodGet, defaultLogsPath, nil)
	req.Header.Set("X-Shared-Secret", "secret-p40")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rw.Code)
	}

	// Malformed JSON -> 400.
	req = httptest.NewRequest(http.MethodPost, defaultLogsPath, bytes.NewReader([]byte(`{bad`)))
	req.Header.Set("X-Shared-Secret", "secret-p40")
	req.Header.Set("Content-Type", "application/json")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", rw.Code)
	}

	// Valid empty JSON logs export -> 200 JSON.
	req = httptest.NewRequest(http.MethodPost, defaultLogsPath, bytes.NewReader([]byte(`{"unknownField":true}`)))
	req.Header.Set("X-Shared-Secret", "secret-p40")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusOK || !isJSONContent(rw.Header().Get("Content-Type")) {
		t.Fatalf("valid JSON logs status=%d ct=%q", rw.Code, rw.Header().Get("Content-Type"))
	}

	// Discard-ack /v1/metrics and /v1/traces in protobuf encoding -> 200 protobuf.
	mBody, _ := proto.Marshal(&colmetricspb.ExportMetricsServiceRequest{})
	req = httptest.NewRequest(http.MethodPost, "/v1/metrics", bytes.NewReader(mBody))
	req.Header.Set("X-Shared-Secret", "secret-p40")
	req.Header.Set("Content-Type", "application/x-protobuf")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusOK || rw.Header().Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("metrics ack status=%d ct=%q", rw.Code, rw.Header().Get("Content-Type"))
	}

	tBody, _ := proto.Marshal(&coltracepb.ExportTraceServiceRequest{})
	req = httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(tBody))
	req.Header.Set("X-Shared-Secret", "secret-p40")
	req.Header.Set("Content-Type", "application/x-protobuf")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("traces ack status=%d, want 200", rw.Code)
	}

	// Valid protobuf logs export -> 200.
	lBody, _ := proto.Marshal(&collogspb.ExportLogsServiceRequest{})
	req = httptest.NewRequest(http.MethodPost, defaultLogsPath, bytes.NewReader(lBody))
	req.Header.Set("X-Shared-Secret", "secret-p40")
	req.Header.Set("Content-Type", "application/x-protobuf")
	rw = httptest.NewRecorder()
	handler.ServeHTTP(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("protobuf logs ack status=%d, want 200", rw.Code)
	}
	if len(events) != 0 {
		t.Errorf("expected 0 events for empty requests, got %d", len(events))
	}
}
