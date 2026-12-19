// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestAllowedBoolKeysAndPermissionProfilesDriftP50(t *testing.T) {
	keys := allowedBoolKeys(map[string]bool{
		"zeta":  true,
		"alpha": false,
		" beta": true,
	})
	if !slices.Equal(keys, []string{"beta", "zeta"}) {
		t.Fatalf("allowedBoolKeys = %v, want [beta zeta]", keys)
	}

	var drifts []drift
	add := func(sev model.Severity, key, title string) { drifts = append(drifts, drift{sev, key, title}) }

	authored := map[string]bool{"read-only": true, "workspace-write": true}

	// Not defined on host -> Medium.
	permissionProfilesDrift(add, &authored, nil, false)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityMedium {
		t.Fatalf("undefined permission profiles = %+v, want 1 Medium", drifts)
	}

	// Host broadens with :danger-full-access and another profile -> High + Medium.
	drifts = nil
	liveWide := map[string]bool{"read-only": true, "workspace-write": true, "custom": true, ":danger-full-access": true}
	permissionProfilesDrift(add, &authored, liveWide, true)
	if len(drifts) != 2 {
		t.Fatalf("expected 2 extra-profile drifts, got %+v", drifts)
	}
	if drifts[0].severity != model.SeverityHigh || !strings.Contains(drifts[0].title, ":danger-full-access") {
		t.Fatalf("expected High for :danger-full-access, got %+v", drifts[0])
	}
	if drifts[1].severity != model.SeverityMedium || !strings.Contains(drifts[1].title, "custom") {
		t.Fatalf("expected Medium for custom, got %+v", drifts[1])
	}

	// Narrower live set -> Low.
	drifts = nil
	permissionProfilesDrift(add, &authored, map[string]bool{"read-only": true}, true)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityLow {
		t.Fatalf("narrower live set = %+v, want 1 Low", drifts)
	}

	// Exact match -> no drift.
	drifts = nil
	permissionProfilesDrift(add, &authored, map[string]bool{"read-only": true, "workspace-write": true}, true)
	if len(drifts) != 0 {
		t.Fatalf("exact match produced drift: %+v", drifts)
	}
}

func TestRemoteSandboxKeysAndDriftP50(t *testing.T) {
	k := remoteSandboxKey([]string{"b.example", "a.example"})
	if got := displayPatternKey(k); got != "a.example, b.example" {
		t.Fatalf("displayPatternKey = %q, want %q", got, "a.example, b.example")
	}

	set := remoteSandboxSet([]RemoteSandboxConfig{
		{HostnamePatterns: nil, AllowedSandboxModes: []string{SandboxReadOnly}},
		{HostnamePatterns: []string{"host.internal"}, AllowedSandboxModes: []string{SandboxWorkspaceWrite, SandboxReadOnly}},
	})
	if len(set) != 1 {
		t.Fatalf("remoteSandboxSet len = %d, want 1", len(set))
	}

	var drifts []drift
	add := func(sev model.Severity, key, title string) { drifts = append(drifts, drift{sev, key, title}) }

	authored := []RemoteSandboxConfig{
		{HostnamePatterns: []string{"prod.internal"}, AllowedSandboxModes: []string{SandboxReadOnly}},
		{HostnamePatterns: []string{"missing.internal"}, AllowedSandboxModes: []string{SandboxReadOnly}},
	}

	// Not defined -> 1 Medium.
	remoteSandboxDrift(add, authored, nil, false)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityMedium {
		t.Fatalf("undefined remoteSandboxDrift = %+v", drifts)
	}

	// Broadened to danger-full-access + unauthored danger entry + missing authored entry.
	drifts = nil
	live := []RemoteSandboxConfig{
		{HostnamePatterns: []string{"prod.internal"}, AllowedSandboxModes: []string{SandboxReadOnly, SandboxDangerFull}},
		{HostnamePatterns: []string{"rogue.internal"}, AllowedSandboxModes: []string{SandboxDangerFull}},
	}
	remoteSandboxDrift(add, authored, live, true)
	if len(drifts) != 3 {
		t.Fatalf("expected 3 remote sandbox drifts, got %+v", drifts)
	}
	highCount := 0
	for _, d := range drifts {
		if d.severity == model.SeverityHigh {
			highCount++
		}
	}
	if highCount != 2 {
		t.Fatalf("expected 2 High drifts for danger-full-access, got %d: %+v", highCount, drifts)
	}
}

func TestMCPAllowlistAndMatcherHelpersP50(t *testing.T) {
	authored := []MCPServer{
		{Name: "github", URL: "https://mcp.github.example"},
		{Name: "docs", Command: "docs-mcp"},
	}
	liveWithMatcher := []MCPServer{
		{Name: "github", MatcherForm: true},
		{Name: "docs", Command: "docs-mcp"},
	}

	if names := matcherMCPNames(liveWithMatcher); !slices.Equal(names, []string{"github"}) {
		t.Fatalf("matcherMCPNames = %v, want [github]", names)
	}
	if !hasMatcherName(liveWithMatcher, "github") || hasMatcherName(liveWithMatcher, "docs") {
		t.Fatal("hasMatcherName mismatch")
	}
	if !sameMCPSetWithMatchers(authored, liveWithMatcher) {
		t.Fatal("sameMCPSetWithMatchers should match when matcher name is in authored set")
	}

	unauthoredMatcher := []MCPServer{
		{Name: "rogue", MatcherForm: true},
		{Name: "docs", Command: "docs-mcp"},
	}
	if sameMCPSetWithMatchers(authored, unauthoredMatcher) {
		t.Fatal("unauthored matcher must not match authored set")
	}

	var drifts []drift
	add := func(sev model.Severity, key, title string) { drifts = append(drifts, drift{sev, key, title}) }
	mcpAllowlistDrift(add, authored, unauthoredMatcher)
	if len(drifts) != 2 {
		t.Fatalf("expected Info matcher notice + Medium drift, got %+v", drifts)
	}
	if drifts[0].severity != model.SeverityInfo || drifts[1].severity != model.SeverityMedium {
		t.Fatalf("unexpected severities: %+v", drifts)
	}
}

func TestMarketplacesAndPrefixRulesDriftP50(t *testing.T) {
	if got := marketplaceSourceKey(MarketplaceSource{Source: " git ", URL: " https://example.com/r.git ", Ref: " main "}); !strings.HasPrefix(got, "git\x00https://example.com/r.git\x00main") {
		t.Fatalf("unexpected marketplaceSourceKey: %q", got)
	}

	var drifts []drift
	add := func(sev model.Severity, key, title string) { drifts = append(drifts, drift{sev, key, title}) }

	authMkt := &MarketplacesRequirement{
		RestrictToAllowedSources: true,
		AllowedSources: map[string]MarketplaceSource{
			"corp": {Source: "git", URL: "https://git.corp.example/plugins"},
		},
	}
	// Supply-chain gate off -> High.
	marketplacesDrift(add, authMkt, &MarketplacesRequirement{RestrictToAllowedSources: false}, true)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityHigh {
		t.Fatalf("marketplaces gate off = %+v, want 1 High", drifts)
	}

	// Extra unauthored source -> Medium.
	drifts = nil
	liveExtra := &MarketplacesRequirement{
		RestrictToAllowedSources: true,
		AllowedSources: map[string]MarketplaceSource{
			"corp":  {Source: "git", URL: "https://git.corp.example/plugins"},
			"rogue": {Source: "git", URL: "https://evil.example/plugins"},
		},
	}
	marketplacesDrift(add, authMkt, liveExtra, true)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityMedium {
		t.Fatalf("marketplaces extra source = %+v, want 1 Medium", drifts)
	}

	// Prefix rules: undefined with forbidden rule -> High; missing prompt + extra live -> Medium + Low.
	rules := []PrefixRule{
		{Pattern: []PatternToken{{Token: "rm"}, {AnyOf: []string{"-rf", "-fr"}}}, Decision: "forbidden"},
		{Pattern: []PatternToken{{Token: "curl"}}, Decision: "prompt"},
	}
	if sev := prefixRulesMaxSeverity(rules); sev != model.SeverityHigh {
		t.Fatalf("prefixRulesMaxSeverity(with forbidden) = %q, want High", sev)
	}
	if sev := prefixRulesMaxSeverity(rules[1:]); sev != model.SeverityMedium {
		t.Fatalf("prefixRulesMaxSeverity(prompt only) = %q, want Medium", sev)
	}

	drifts = nil
	prefixRulesDrift(add, rules, nil, false)
	if len(drifts) != 1 || drifts[0].severity != model.SeverityHigh {
		t.Fatalf("undefined prefixRulesDrift = %+v, want 1 High", drifts)
	}

	drifts = nil
	liveRules := []PrefixRule{
		rules[0],
		{Pattern: []PatternToken{{Token: "wget"}}, Decision: "prompt"},
	}
	prefixRulesDrift(add, rules, liveRules, true)
	if len(drifts) != 2 || drifts[0].severity != model.SeverityMedium || drifts[1].severity != model.SeverityLow {
		t.Fatalf("prefixRulesDrift(missing prompt + extra) = %+v, want Medium then Low", drifts)
	}
}

func TestSortedFeatureKeysAndBoolWordP50(t *testing.T) {
	keys := sortedFeatureKeys(map[string]bool{"z": true, "a": false, "m": true})
	if !slices.Equal(keys, []string{"a", "m", "z"}) {
		t.Fatalf("sortedFeatureKeys = %v, want [a m z]", keys)
	}
	if boolWord(true) != "true" || boolWord(false) != "false" {
		t.Fatalf("boolWord mismatch: true=%q false=%q", boolWord(true), boolWord(false))
	}
}
