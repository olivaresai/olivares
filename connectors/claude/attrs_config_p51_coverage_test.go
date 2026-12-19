// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"reflect"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestAnyToStringAndAnyToGoP51(t *testing.T) {
	if got := anyToString(nil); got != "" {
		t.Fatalf("anyToString(nil) = %q, want empty", got)
	}
	if got := anyToString(&commonpb.AnyValue{}); got != "" {
		t.Fatalf("anyToString(empty) = %q, want empty", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "hello"}}); got != "hello" {
		t.Fatalf("anyToString(string) = %q, want hello", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}); got != "true" {
		t.Fatalf("anyToString(bool) = %q, want true", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: -42}}); got != "-42" {
		t.Fatalf("anyToString(int) = %q, want -42", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 3.5}}); got != "3.5" {
		t.Fatalf("anyToString(double) = %q, want 3.5", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("raw")}}); got != "raw" {
		t.Fatalf("anyToString(bytes) = %q, want raw", got)
	}
	if got := anyToString(&commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{}}}); got != "" {
		t.Fatalf("anyToString(array) = %q, want empty", got)
	}

	if got := anyToGo(nil); got != nil {
		t.Fatalf("anyToGo(nil) = %v, want nil", got)
	}
	if got := anyToGo(&commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("x")}}); got != nil {
		t.Fatalf("anyToGo(bytes) = %v, want nil", got)
	}
	nested := &commonpb.AnyValue{
		Value: &commonpb.AnyValue_KvlistValue{
			KvlistValue: &commonpb.KeyValueList{
				Values: []*commonpb.KeyValue{
					{Key: "s", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "v"}}},
					{Key: "b", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
					{Key: "i", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 7}}},
					{Key: "d", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 1.25}}},
					{Key: "a", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{
						ArrayValue: &commonpb.ArrayValue{Values: []*commonpb.AnyValue{
							{Value: &commonpb.AnyValue_StringValue{StringValue: "one"}},
							{Value: &commonpb.AnyValue_IntValue{IntValue: 2}},
						}},
					}}},
				},
			},
		},
	}
	wantNested := map[string]any{
		"s": "v",
		"b": true,
		"i": int64(7),
		"d": float64(1.25),
		"a": []any{"one", int64(2)},
	}
	if got := anyToGo(nested); !reflect.DeepEqual(got, wantNested) {
		t.Fatalf("anyToGo(nested) = %#v, want %#v", got, wantNested)
	}
}

func TestAttrsTypedGettersP51(t *testing.T) {
	base := []*commonpb.KeyValue{
		nil,
		{Key: "", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "skip"}}},
		{Key: "env", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "base"}}},
		{Key: "count_i", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 10}}},
		{Key: "count_d", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 12.9}}},
		{Key: "count_s", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "99"}}},
		{Key: "bad_num", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "abc"}}},
		{Key: "flag_b", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
		{Key: "flag_s", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "false"}}},
		{Key: "flag_bad", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "maybe"}}},
		{Key: "obj_json", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: `{"path":"/tmp/a"}`}}},
		{Key: "obj_bad", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: `{bad`}}},
		{Key: "obj_kv", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{
			KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{
				{Key: "cmd", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "ls"}}},
			}},
		}}},
	}
	override := []*commonpb.KeyValue{
		{Key: "env", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "record"}}},
	}

	a := newAttrs(base, override)
	if a.has("") {
		t.Fatal("empty key should be ignored")
	}
	if !a.has("env") || a.str("env") != "record" {
		t.Fatalf("env = %q, want record", a.str("env"))
	}
	if v, ok := a.intVal("count_i"); !ok || v != 10 {
		t.Fatalf("intVal(count_i) = (%d, %v), want (10, true)", v, ok)
	}
	if v, ok := a.intVal("count_d"); !ok || v != 12 {
		t.Fatalf("intVal(count_d) = (%d, %v), want (12, true)", v, ok)
	}
	if v, ok := a.intVal("count_s"); !ok || v != 99 {
		t.Fatalf("intVal(count_s) = (%d, %v), want (99, true)", v, ok)
	}
	if _, ok := a.intVal("bad_num"); ok {
		t.Fatal("intVal(bad_num) should be false")
	}
	if _, ok := a.intVal("missing"); ok {
		t.Fatal("intVal(missing) should be false")
	}
	if v, ok := a.floatVal("count_d"); !ok || v != 12.9 {
		t.Fatalf("floatVal(count_d) = (%v, %v), want (12.9, true)", v, ok)
	}
	if v, ok := a.floatVal("count_i"); !ok || v != 10 {
		t.Fatalf("floatVal(count_i) = (%v, %v), want (10, true)", v, ok)
	}
	if v, ok := a.floatVal("count_s"); !ok || v != 99 {
		t.Fatalf("floatVal(count_s) = (%v, %v), want (99, true)", v, ok)
	}
	if _, ok := a.floatVal("bad_num"); ok {
		t.Fatal("floatVal(bad_num) should be false")
	}
	if v, ok := a.boolVal("flag_b"); !ok || !v {
		t.Fatalf("boolVal(flag_b) = (%v, %v), want (true, true)", v, ok)
	}
	if v, ok := a.boolVal("flag_s"); !ok || v {
		t.Fatalf("boolVal(flag_s) = (%v, %v), want (false, true)", v, ok)
	}
	if _, ok := a.boolVal("flag_bad"); ok {
		t.Fatal("boolVal(flag_bad) should be false")
	}
	if obj := a.objectVal("obj_json"); obj["path"] != "/tmp/a" {
		t.Fatalf("objectVal(obj_json) = %#v, want path=/tmp/a", obj)
	}
	if obj := a.objectVal("obj_kv"); obj["cmd"] != "ls" {
		t.Fatalf("objectVal(obj_kv) = %#v, want cmd=ls", obj)
	}
	if obj := a.objectVal("obj_bad"); obj != nil {
		t.Fatalf("objectVal(obj_bad) = %#v, want nil", obj)
	}
	if obj := a.objectVal("missing"); obj != nil {
		t.Fatalf("objectVal(missing) = %#v, want nil", obj)
	}
}

func TestLoadConfigDefaultsAndValidationP51(t *testing.T) {
	c, err := loadConfig(sdk.Config{})
	if err != nil {
		t.Fatalf("loadConfig(empty) error = %v", err)
	}
	if c.grpcAddr != defaultGRPCAddr || c.httpAddr != defaultHTTPAddr || c.hookPath != defaultHookPath {
		t.Fatalf("unexpected default addrs/path: %+v", c)
	}
	if !c.enableGRPC || !c.enableHTTP || !c.claudeCodeMetrics {
		t.Fatalf("expected enableGRPC, enableHTTP, claudeCodeMetrics default true: %+v", c)
	}
	if c.correlationWait != defaultCorrelationWait || c.silenceThreshold != defaultSilenceThreshold {
		t.Fatalf("unexpected default durations: corr=%v silence=%v", c.correlationWait, c.silenceThreshold)
	}

	c2, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgHookPath:          "no-leading-slash",
		cfgCorrelationWait:   "-5s",
		cfgSilenceThreshold:  "0s",
		cfgGateway:           string(model.GatewayVertex),
		cfgResourceLabels:    " team , , project ",
		cfgClaudeCodeMetrics: "false",
	}})
	if err != nil {
		t.Fatalf("loadConfig(degradable) error = %v", err)
	}
	if c2.hookPath != defaultHookPath {
		t.Fatalf("hookPath without slash should fall back to %q, got %q", defaultHookPath, c2.hookPath)
	}
	if c2.correlationWait != defaultCorrelationWait || c2.silenceThreshold != defaultSilenceThreshold {
		t.Fatalf("non-positive durations should fall back to defaults: corr=%v silence=%v", c2.correlationWait, c2.silenceThreshold)
	}
	if c2.gateway != model.GatewayVertex {
		t.Fatalf("gateway = %q, want %q", c2.gateway, model.GatewayVertex)
	}
	if !reflect.DeepEqual(c2.resourceLabels, []string{"team", "project"}) {
		t.Fatalf("resourceLabels = %#v, want [team project]", c2.resourceLabels)
	}
	if c2.claudeCodeMetrics {
		t.Fatal("expected claudeCodeMetrics false")
	}

	c3, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgGateway:         "unknown-surface",
		cfgCorrelationWait: (10 * time.Second).String(),
	}})
	if err != nil {
		t.Fatalf("loadConfig(unknown gateway) error = %v", err)
	}
	if c3.gateway != "" {
		t.Fatalf("unknown gateway should degrade to empty, got %q", c3.gateway)
	}
	if c3.correlationWait != 10*time.Second {
		t.Fatalf("correlationWait = %v, want 10s", c3.correlationWait)
	}

	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgEnforcement: "{bad json"}}); err == nil {
		t.Fatal("expected error for malformed enforcement JSON")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAgentSDKPolicy: "{bad json"}}); err == nil {
		t.Fatal("expected error for malformed agent_sdk_policy JSON")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAgentSDKConfig: "{bad json"}}); err == nil {
		t.Fatal("expected error for malformed agent_sdk_config JSON")
	}
}

func TestSplitCSVFirstNonEmptyAndAgentSDKPolicyIsSetP51(t *testing.T) {
	if got := splitCSV(""); len(got) != 0 {
		t.Fatalf("splitCSV empty = %#v, want empty", got)
	}
	if got := splitCSV(" a, b , , c "); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("splitCSV = %#v, want [a b c]", got)
	}
	if got := firstNonEmpty("primary", "fallback"); got != "primary" {
		t.Fatalf("firstNonEmpty = %q, want primary", got)
	}
	if got := firstNonEmpty("", "fallback"); got != "fallback" {
		t.Fatalf("firstNonEmpty = %q, want fallback", got)
	}
	if (AgentSDKPolicy{}).IsSet() {
		t.Fatal("empty AgentSDKPolicy.IsSet() should be false")
	}
	if !(AgentSDKPolicy{MaxPermissionMode: PMPlan}).IsSet() {
		t.Fatal("populated AgentSDKPolicy.IsSet() should be true")
	}
}
