// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"reflect"
	"strings"
	"testing"
)

func boolPtrCodexP44(v bool) *bool { return &v }

func TestParseManagedConfigTOMLP44(t *testing.T) {
	t.Parallel()

	t.Run("scalar fields workspace network and otel", func(t *testing.T) {
		doc := []byte(`
approval_policy = "on-request"
sandbox_mode = "workspace-write"
web_search = "cached"

[sandbox_workspace_write]
network_access = false
writable_roots = ["/srv/work"]

[experimental_network]
enabled = true
allowed_domains = ["api.example.com"]
managed_allowed_domains_only = true

[otel]
environment = "prod"
log_user_prompt = false
metrics_exporter = "statsig"

[otel.exporter.otlp-http]
endpoint = "https://otel.example.com/v1/logs"
protocol = "binary"
`)
		mc, err := ParseManagedConfigTOML(doc)
		if err != nil {
			t.Fatalf("ParseManagedConfigTOML error: %v", err)
		}
		if mc.ApprovalPolicy != ApprovalOnRequest || mc.SandboxMode != SandboxWorkspaceWrite || mc.WebSearch != WebSearchCached {
			t.Fatalf("unexpected scalars: %+v", mc)
		}
		if mc.NetworkAccess == nil || *mc.NetworkAccess {
			t.Fatalf("expected NetworkAccess=false, got %v", mc.NetworkAccess)
		}
		if !reflect.DeepEqual(mc.WritableRoots, []string{"/srv/work"}) {
			t.Fatalf("unexpected WritableRoots: %v", mc.WritableRoots)
		}
		if mc.Network == nil || !mc.Network.ManagedAllowedDomainsOnly {
			t.Fatalf("unexpected Network: %+v", mc.Network)
		}
		if mc.OTEL == nil || mc.OTEL.Environment != "prod" || mc.OTEL.Exporter != OTELExporterOTLPHTTP || mc.OTEL.Endpoint != "https://otel.example.com/v1/logs" {
			t.Fatalf("unexpected OTEL: %+v", mc.OTEL)
		}
		if mc.OTEL.LogUserPrompt == nil || *mc.OTEL.LogUserPrompt {
			t.Fatalf("expected LogUserPrompt=false, got %v", mc.OTEL.LogUserPrompt)
		}
	})

	t.Run("granular approval_policy and table web_search dropped", func(t *testing.T) {
		doc := []byte(`
approval_policy = { granular = { mcp = "ask" } }
web_search = { mode = "cached" }
sandbox_mode = "read-only"
`)
		mc, err := ParseManagedConfigTOML(doc)
		if err != nil {
			t.Fatalf("ParseManagedConfigTOML error: %v", err)
		}
		if mc.ApprovalPolicy != "" || mc.WebSearch != "" || mc.SandboxMode != SandboxReadOnly {
			t.Fatalf("expected non-scalar fields dropped, got %+v", mc)
		}
	})

	t.Run("invalid TOML returns error", func(t *testing.T) {
		if _, err := ParseManagedConfigTOML([]byte(`sandbox_mode = [`)); err == nil {
			t.Fatal("expected error for malformed TOML")
		}
	})
}

func TestValidateRequirementsPolicyP44(t *testing.T) {
	t.Parallel()

	badWebSearch := []string{"bogus-search"}
	profiles := map[string]bool{"restricted": true}
	req := Requirements{
		AllowedApprovalPolicies:              []string{"bogus-approval"},
		AllowedSandboxModes:                  []string{"bogus-sandbox"},
		AllowedWebSearchModes:                &badWebSearch,
		AllowedApprovalsReviewers:            []string{"bogus-reviewer"},
		EnforceResidency:                     "eu",
		WindowsAllowedSandboxImplementations: []string{"bogus-win"},
		RemoteSandboxConfigs:                 []RemoteSandboxConfig{{AllowedSandboxModes: []string{"bogus-remote"}}},
		AllowedPermissionProfiles:            &profiles,
		DefaultPermissions:                   "unlisted-profile",
		Marketplaces: &MarketplacesRequirement{
			AllowedSources: map[string]MarketplaceSource{
				"a-unknown": {Source: "svn"},
				"b-git":     {Source: "git"},
				"c-host":    {Source: "host_pattern"},
				"d-local":   {Source: "local"},
			},
		},
		PrefixRules: []PrefixRule{
			{
				Decision: "allow",
				Pattern: []PatternToken{
					{Token: "git", AnyOf: []string{"push"}},
					{},
				},
			},
		},
	}

	issues := validateRequirementsPolicy(req)
	expectedSubstrings := []string{
		"allowed_approval_policies",
		"allowed_sandbox_modes",
		"allowed_web_search_modes",
		"allowed_approvals_reviewers",
		"enforce_residency",
		"windows.allowed_sandbox_implementations",
		"remote_sandbox_config[0].allowed_sandbox_modes",
		"default_permissions",
		"marketplaces.allowed_sources.a-unknown.source",
		"marketplaces.allowed_sources.b-git source git requires url",
		"marketplaces.allowed_sources.c-host source host_pattern requires host_pattern",
		"marketplaces.allowed_sources.d-local source local requires path",
		"rules.prefix_rules[0].decision",
		"rules.prefix_rules[0].pattern[0]",
		"rules.prefix_rules[0].pattern[1]",
	}
	joined := strings.Join(issues, "\n")
	for _, want := range expectedSubstrings {
		if !strings.Contains(joined, want) {
			t.Errorf("expected issue containing %q, got:\n%s", want, joined)
		}
	}
}

func TestPreviewPolicyAndWireHelpersP44(t *testing.T) {
	t.Parallel()

	baseLines := PreviewPolicy(Policy{})
	withDefaultPerm := PreviewPolicy(Policy{
		Requirements: Requirements{DefaultPermissions: "restricted"},
	})
	if len(withDefaultPerm) != len(baseLines)+1 {
		t.Fatalf("expected 1 extra version line when DefaultPermissions is set: base=%d with=%d", len(baseLines), len(withDefaultPerm))
	}
	if withDefaultPerm[len(withDefaultPerm)-1].Scope != "permission-profiles-version" {
		t.Fatalf("unexpected last line scope: %+v", withDefaultPerm[len(withDefaultPerm)-1])
	}

	if got := stringFromMap(map[string]any{"k": "  val  ", "n": 42}, "k"); got != "val" {
		t.Fatalf("stringFromMap = %q, want val", got)
	}
	if got := stringFromMap(map[string]any{"n": 42}, "n"); got != "" {
		t.Fatalf("stringFromMap non-string = %q, want empty", got)
	}

	names := sortedMCPNames(map[string]mcpServerWire{"zeta": {}, "alpha": {}})
	if !reflect.DeepEqual(names, []string{"alpha", "zeta"}) {
		t.Fatalf("sortedMCPNames = %v", names)
	}

	if n := networkFromWire(nil); n.hasAny() {
		t.Fatalf("networkFromWire(nil) should be empty, got %+v", n)
	}
	if m := marketplacesFromWire(nil); m != nil {
		t.Fatalf("marketplacesFromWire(nil) = %+v, want nil", m)
	}
	if p := prefixRulesFromWire(nil); p != nil {
		t.Fatalf("prefixRulesFromWire(nil) = %+v, want nil", p)
	}

	nw := networkFromWire(&expNetworkWire{
		Enabled:                   boolPtrCodexP44(true),
		AllowedDomains:            []string{"example.com"},
		ManagedAllowedDomainsOnly: boolPtrCodexP44(true),
	})
	if !nw.ManagedAllowedDomainsOnly || !reflect.DeepEqual(nw.AllowedDomains, []string{"example.com"}) {
		t.Fatalf("unexpected networkFromWire result: %+v", nw)
	}
}

func TestValidateManagedConfigOTELStructVariantsP44(t *testing.T) {
	t.Parallel()

	if issues := ValidateManagedConfigTOML([]byte("   ")); len(issues) != 1 || !strings.Contains(issues[0], "empty") {
		t.Fatalf("expected empty issue, got %v", issues)
	}
	if issues := ValidateManagedConfigTOML([]byte("bad = [")); len(issues) != 1 || !strings.Contains(issues[0], "not valid TOML") {
		t.Fatalf("expected parse issue, got %v", issues)
	}

	badStructDoc := []byte(`
approval_policy = "bogus"
sandbox_mode = "bogus"
web_search = "bogus"

[otel]
exporter = "otlp-http"
trace_exporter = "otlp-grpc"
metrics_exporter = "bad-metrics"
`)
	issues := ValidateManagedConfigTOML(badStructDoc)
	joined := strings.Join(issues, "\n")
	for _, want := range []string{
		"approval_policy",
		"sandbox_mode",
		"web_search",
		"otel.metrics_exporter",
		"otel.exporter \"otlp-http\" needs an endpoint",
		"otel.trace_exporter \"otlp-grpc\" needs an endpoint",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected issue containing %q, got:\n%s", want, joined)
		}
	}

	badProtoDoc := []byte(`
[otel.exporter.otlp-http]
endpoint = "https://otel.example.com"
protocol = "xml"
`)
	protoIssues := ValidateManagedConfigTOML(badProtoDoc)
	if len(protoIssues) != 1 || !strings.Contains(protoIssues[0], "not binary|json") {
		t.Fatalf("expected protocol issue, got %v", protoIssues)
	}

	validDoc := []byte(`
approval_policy = "untrusted"
sandbox_mode = "read-only"
web_search = "disabled"

[otel]
metrics_exporter = "statsig"
trace_exporter = "none"

[otel.exporter.otlp-http]
endpoint = "https://otel.example.com/v1/logs"
protocol = "binary"
`)
	if issues := ValidateManagedConfigTOML(validDoc); len(issues) != 0 {
		t.Fatalf("expected zero issues for valid config, got %v", issues)
	}
}
