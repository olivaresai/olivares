// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cowork

import (
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestAttrsScalarsAndPrecedenceCoverage(t *testing.T) {
	res := []*commonpb.KeyValue{
		nil,
		{Key: "", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "ignored"}}},
		{Key: "k_str", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "from-res"}}},
		{Key: "k_int", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 42}}},
		{Key: "k_dbl", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 3.5}}},
		{Key: "k_bool", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
		{Key: "k_bytes", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("raw")}}},
	}
	rec := []*commonpb.KeyValue{
		{Key: "k_str", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "from-rec"}}},
		{Key: "k_int_str", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "99"}}},
		{Key: "k_dbl_str", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "2.25"}}},
		{Key: "k_bool_str", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "false"}}},
		{Key: "k_bad", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "not-a-number"}}},
	}

	a := newAttrs(res, rec)
	if got := a.str("k_str"); got != "from-rec" {
		t.Errorf("later list must win: str(k_str) = %q", got)
	}
	if got := a.str("k_int"); got != "42" {
		t.Errorf("str(k_int) = %q, want 42", got)
	}
	if got := a.str("k_dbl"); got != "3.5" {
		t.Errorf("str(k_dbl) = %q, want 3.5", got)
	}
	if got := a.str("k_bool"); got != "true" {
		t.Errorf("str(k_bool) = %q, want true", got)
	}
	if got := a.str("k_bytes"); got != "raw" {
		t.Errorf("str(k_bytes) = %q, want raw", got)
	}
	if got := a.str("missing"); got != "" {
		t.Errorf("str(missing) = %q, want empty", got)
	}

	if v, ok := a.intVal("k_int"); !ok || v != 42 {
		t.Errorf("intVal(k_int) = (%d, %v)", v, ok)
	}
	if v, ok := a.intVal("k_dbl"); !ok || v != 3 {
		t.Errorf("intVal(k_dbl) = (%d, %v)", v, ok)
	}
	if v, ok := a.intVal("k_int_str"); !ok || v != 99 {
		t.Errorf("intVal(k_int_str) = (%d, %v)", v, ok)
	}
	if _, ok := a.intVal("k_bad"); ok {
		t.Error("intVal(k_bad) should be false")
	}
	if _, ok := a.intVal("missing"); ok {
		t.Error("intVal(missing) should be false")
	}

	if v, ok := a.floatVal("k_dbl"); !ok || v != 3.5 {
		t.Errorf("floatVal(k_dbl) = (%v, %v)", v, ok)
	}
	if v, ok := a.floatVal("k_int"); !ok || v != 42 {
		t.Errorf("floatVal(k_int) = (%v, %v)", v, ok)
	}
	if v, ok := a.floatVal("k_dbl_str"); !ok || v != 2.25 {
		t.Errorf("floatVal(k_dbl_str) = (%v, %v)", v, ok)
	}
	if _, ok := a.floatVal("k_bad"); ok {
		t.Error("floatVal(k_bad) should be false")
	}
	if _, ok := a.floatVal("missing"); ok {
		t.Error("floatVal(missing) should be false")
	}

	if v, ok := a.boolVal("k_bool"); !ok || !v {
		t.Errorf("boolVal(k_bool) = (%v, %v)", v, ok)
	}
	if v, ok := a.boolVal("k_bool_str"); !ok || v {
		t.Errorf("boolVal(k_bool_str) = (%v, %v)", v, ok)
	}
	if _, ok := a.boolVal("k_bad"); ok {
		t.Error("boolVal(k_bad) should be false")
	}
	if _, ok := a.boolVal("missing"); ok {
		t.Error("boolVal(missing) should be false")
	}
}

func TestAttrsObjectValAndAnyToGoCoverage(t *testing.T) {
	kvObj := &commonpb.AnyValue{
		Value: &commonpb.AnyValue_KvlistValue{
			KvlistValue: &commonpb.KeyValueList{
				Values: []*commonpb.KeyValue{
					{Key: "s", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "v"}}},
					{Key: "b", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
					{Key: "i", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 7}}},
					{Key: "d", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 1.5}}},
					{Key: "arr", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{
						ArrayValue: &commonpb.ArrayValue{Values: []*commonpb.AnyValue{
							{Value: &commonpb.AnyValue_StringValue{StringValue: "a"}},
						}},
					}}},
					{Key: "nested", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{
						KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{
							{Key: "x", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 1}}},
						}},
					}}},
					{Key: "nilval", Value: nil},
				},
			},
		},
	}

	a := newAttrs([]*commonpb.KeyValue{
		{Key: "obj_kv", Value: kvObj},
		{Key: "obj_json", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: `{"path":"/tmp/a"}`}}},
		{Key: "obj_bad", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: `{bad`}}},
		{Key: "obj_int", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 5}}},
	})

	gotKV := a.objectVal("obj_kv")
	if gotKV == nil || gotKV["s"] != "v" || gotKV["b"] != true || gotKV["i"] != int64(7) || gotKV["d"] != 1.5 {
		t.Fatalf("unexpected objectVal(obj_kv): %#v", gotKV)
	}
	arr, ok := gotKV["arr"].([]any)
	if !ok || len(arr) != 1 || arr[0] != "a" {
		t.Errorf("unexpected arr: %#v", gotKV["arr"])
	}
	nested, ok := gotKV["nested"].(map[string]any)
	if !ok || nested["x"] != int64(1) {
		t.Errorf("unexpected nested: %#v", gotKV["nested"])
	}
	if gotKV["nilval"] != nil {
		t.Errorf("nilval = %#v, want nil", gotKV["nilval"])
	}

	gotJSON := a.objectVal("obj_json")
	if gotJSON == nil || gotJSON["path"] != "/tmp/a" {
		t.Fatalf("unexpected objectVal(obj_json): %#v", gotJSON)
	}
	if a.objectVal("obj_bad") != nil || a.objectVal("obj_int") != nil || a.objectVal("missing") != nil {
		t.Error("expected nil for non-object or missing attributes")
	}
	if anyToString(nil) != "" || anyToString(kvObj) != "" {
		t.Error("anyToString should return empty for nil or non-scalar")
	}
	if anyToGo(nil) != nil || anyToGo(&commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("x")}}) != nil {
		t.Error("anyToGo should return nil for nil or unsupported bytes")
	}
}

func TestLoadConfigDefaultsAndOverridesCoverage(t *testing.T) {
	def := loadConfig(sdk.Config{})
	if !def.enableHTTP || def.httpAddr != defaultHTTPAddr || def.logsPath != defaultLogsPath ||
		def.authHeader != defaultAuthHeader || def.requireService != defaultRequireService ||
		def.orgRef != defaultOrgRef || def.gateway != "" || def.contentCapture {
		t.Fatalf("unexpected default config: %+v", def)
	}

	custom := loadConfig(sdk.Config{Settings: map[string]string{
		cfgEnableHTTP:      "false",
		cfgHTTPAddr:        "127.0.0.1:9999",
		cfgLogsPath:        "no-leading-slash",
		cfgRequireService:  "",
		cfgGateway:         string(model.GatewayBedrockMantle),
		cfgContentCapture:  "true",
		cfgAllowPublicBind: "true",
		cfgOrgRef:          "org-42",
	}})
	if custom.enableHTTP {
		t.Error("enableHTTP should be false")
	}
	if custom.logsPath != defaultLogsPath {
		t.Errorf("invalid logsPath should fall back to default, got %q", custom.logsPath)
	}
	if custom.requireService != "" {
		t.Errorf("explicit empty require_service should stay empty, got %q", custom.requireService)
	}
	if custom.gateway != model.GatewayBedrockMantle {
		t.Errorf("gateway = %q, want %q", custom.gateway, model.GatewayBedrockMantle)
	}
	if !custom.contentCapture || !custom.allowPublicBind || custom.orgRef != "org-42" {
		t.Errorf("unexpected overrides: %+v", custom)
	}

	badGW := loadConfig(sdk.Config{Settings: map[string]string{cfgGateway: "not-a-gateway"}})
	if badGW.gateway != "" {
		t.Errorf("unrecognized gateway should degrade to empty, got %q", badGW.gateway)
	}
}

func TestIdentitySeenAndEdgesCoverage(t *testing.T) {
	seen := newIdentitySeen()
	if seen.first("") {
		t.Error("empty sessionID must never be first")
	}
	if !seen.first("sess-1") {
		t.Error("first call for sess-1 must return true")
	}
	if seen.first("sess-1") {
		t.Error("second call for sess-1 must return false")
	}
	if !seen.first("sess-2") {
		t.Error("first call for sess-2 must return true")
	}

	if got := AccountRef("acct-1", "uuid-1", "user-1"); got != "acct-1" {
		t.Errorf("AccountRef precedence 1 = %q", got)
	}
	if got := AccountRef("", "uuid-1", "user-1"); got != "uuid-1" {
		t.Errorf("AccountRef precedence 2 = %q", got)
	}
	if got := AccountRef("", "", "user-1"); got != "user-1" {
		t.Errorf("AccountRef precedence 3 = %q", got)
	}
	if got := AccountRef("", "", ""); got != "" {
		t.Errorf("AccountRef empty = %q", got)
	}

	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	if edges := identityEdges(coworkIdentity{orgID: "org-1"}, at); edges != nil {
		t.Fatalf("empty session must return nil edges, got %+v", edges)
	}
	edges := identityEdges(coworkIdentity{sessionID: "s1", accountUUID: "u1", orgID: "o1"}, at)
	if len(edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(edges))
	}
	if edges[0].ResourceKind != resIdentityAccount || edges[0].ResourceRef != "u1" || edges[0].Mode != model.ModeUnknown {
		t.Errorf("unexpected account edge: %+v", edges[0])
	}
	if edges[1].ResourceKind != resIdentityOrg || edges[1].ResourceRef != "o1" || edges[1].Confidence != model.ConfidenceAttributed {
		t.Errorf("unexpected org edge: %+v", edges[1])
	}
}
