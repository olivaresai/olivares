// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

func TestValidateManagedPolicyP54(t *testing.T) {
	validServers := []string{"github", "linear"}
	if err := validateManagedPolicy(ManagedPolicy{
		SandboxProfile:    "strict",
		AllowedMCPServers: &validServers,
	}); err != nil {
		t.Fatalf("expected valid policy, got error: %v", err)
	}

	if err := validateManagedPolicy(ManagedPolicy{}); err != nil {
		t.Fatalf("expected empty policy to pass validation, got: %v", err)
	}

	err := validateManagedPolicy(ManagedPolicy{SandboxProfile: "unverified-profile"})
	if err == nil {
		t.Fatal("expected error for unknown sandbox profile")
	}
	if !strings.Contains(err.Error(), "sandbox_profile") || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("unexpected unknown profile error: %v", err)
	}

	emptyName := []string{"github", "   "}
	if err := validateManagedPolicy(ManagedPolicy{AllowedMCPServers: &emptyName}); err == nil {
		t.Fatal("expected error for blank MCP server name")
	}

	dupServers := []string{"github", " github "}
	err = validateManagedPolicy(ManagedPolicy{AllowedMCPServers: &dupServers})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate MCP server error, got: %v", err)
	}
}

func TestSortedCopyP54(t *testing.T) {
	in := []string{"zeta", "alpha", "mid"}
	got := sortedCopy(in)
	want := []string{"alpha", "mid", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortedCopy(%v) = %v, want %v", in, got, want)
	}
	if !reflect.DeepEqual(in, []string{"zeta", "alpha", "mid"}) {
		t.Fatalf("sortedCopy mutated input slice: %v", in)
	}

	if empty := sortedCopy(nil); len(empty) != 0 {
		t.Fatalf("sortedCopy(nil) = %v, want empty", empty)
	}
}

func TestReadTOMLP54(t *testing.T) {
	dir := t.TempDir()
	src := New()

	_, state, err := src.readTOML(filepath.Join(dir, "missing.toml"))
	if err != nil || state != configAbsent {
		t.Fatalf("absent file: got state=%v err=%v, want configAbsent nil", state, err)
	}

	validPath := filepath.Join(dir, "config.toml")
	validBody := "[sandbox]\nprofile = \"  read-only  \"\n\n[mcp_servers.alpha]\n[mcp_servers.beta]\n"
	if err := os.WriteFile(validPath, []byte(validBody), 0o600); err != nil {
		t.Fatalf("write valid toml: %v", err)
	}
	cfg, state, err := src.readTOML(validPath)
	if err != nil || state != configRead {
		t.Fatalf("valid file: got state=%v err=%v, want configRead nil", state, err)
	}
	if cfg.Sandbox.Profile != "read-only" {
		t.Fatalf("profile = %q, want %q", cfg.Sandbox.Profile, "read-only")
	}
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("mcp_servers count = %d, want 2", len(cfg.MCPServers))
	}

	badPath := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badPath, []byte("[sandbox\nprofile = "), 0o600); err != nil {
		t.Fatalf("write malformed toml: %v", err)
	}
	_, state, err = src.readTOML(badPath)
	if err != nil || state != configUnreadable {
		t.Fatalf("malformed file: got state=%v err=%v, want configUnreadable nil", state, err)
	}

	oversizedPath := filepath.Join(dir, "oversized.toml")
	if err := os.WriteFile(oversizedPath, make([]byte, maxConfigBytes+1), 0o600); err != nil {
		t.Fatalf("write oversized file: %v", err)
	}
	_, state, err = src.readTOML(oversizedPath)
	if err != nil || state != configUnreadable {
		t.Fatalf("oversized file: got state=%v err=%v, want configUnreadable nil", state, err)
	}
}

func TestAttrStrP54(t *testing.T) {
	attrs := []*commonpb.KeyValue{
		{Key: "service.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "grok-cli"}}},
		{Key: "count", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 42}}},
	}
	if got := attrStr(attrs, "service.name"); got != "grok-cli" {
		t.Fatalf("attrStr(service.name) = %q, want %q", got, "grok-cli")
	}
	if got := attrStr(attrs, "count"); got != "" {
		t.Fatalf("attrStr(int attr) = %q, want empty", got)
	}
	if got := attrStr(attrs, "missing"); got != "" {
		t.Fatalf("attrStr(missing) = %q, want empty", got)
	}
	if got := attrStr(nil, "service.name"); got != "" {
		t.Fatalf("attrStr(nil) = %q, want empty", got)
	}
}
