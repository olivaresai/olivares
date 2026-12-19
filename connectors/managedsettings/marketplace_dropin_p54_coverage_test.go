// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestValidateMarketplaceAndRegexFieldP54(t *testing.T) {
	validCases := []Marketplace{
		{Source: MarketplaceSourceGitHub, Repo: "acme/plugins", Ref: "v1.0.0"},
		{Source: MarketplaceSourceURL, URL: "https://plugins.example.com/index.json"},
		{Source: MarketplaceSourceHostPattern, HostPattern: `^plugins\.example\.com$`},
		{Source: MarketplaceSourcePathPattern, PathPattern: `^/opt/plugins/.*`},
	}
	for i, m := range validCases {
		if issues := validateMarketplace(m, "allow"); len(issues) != 0 {
			t.Fatalf("case %d: expected no issues, got %v", i, issues)
		}
	}

	invalidCases := []struct {
		name string
		m    Marketplace
		want string
	}{
		{name: "missing source", m: Marketplace{}, want: ".source is required"},
		{name: "unknown source", m: Marketplace{Source: "svn"}, want: "is not one of"},
		{name: "github missing repo", m: Marketplace{Source: MarketplaceSourceGitHub}, want: ".repo is required"},
		{name: "url missing url", m: Marketplace{Source: MarketplaceSourceURL}, want: ".url is required"},
		{name: "hostPattern empty", m: Marketplace{Source: MarketplaceSourceHostPattern}, want: ".hostPattern is required"},
		{name: "hostPattern invalid regex", m: Marketplace{Source: MarketplaceSourceHostPattern, HostPattern: "[unclosed"}, want: "not a valid regular expression"},
		{name: "pathPattern invalid regex", m: Marketplace{Source: MarketplaceSourcePathPattern, PathPattern: "(bad"}, want: "not a valid regular expression"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			issues := validateMarketplace(tc.m, "strictKnownMarketplaces[0]")
			if len(issues) == 0 || !strings.Contains(issues[0], tc.want) {
				t.Fatalf("validateMarketplace() = %v, want substring %q", issues, tc.want)
			}
		})
	}
}

func TestMarketplaceKeyAndSetOperationsP54(t *testing.T) {
	m1 := Marketplace{Source: MarketplaceSourceGitHub, Repo: "acme/a", Ref: "main"}
	m2 := Marketplace{Source: MarketplaceSourceURL, URL: "https://plugins.example.com/m.json"}
	m3 := Marketplace{Source: MarketplaceSourceGitHub, Repo: "acme/a", Ref: "v2"}

	if marketplaceKey(m1) == marketplaceKey(m3) {
		t.Fatal("entries differing by ref must produce distinct marketplace keys")
	}

	if !sameMarketplaceSet([]Marketplace{m1, m2, m1}, []Marketplace{m2, m1}) {
		t.Fatal("sameMarketplaceSet should be order-independent and duplicate-insensitive")
	}
	if sameMarketplaceSet([]Marketplace{m1}, []Marketplace{m3}) {
		t.Fatal("sameMarketplaceSet should detect differing refs")
	}

	missing := missingMarketplaceEntries([]Marketplace{m2, m1, m3}, []Marketplace{m1})
	if len(missing) != 2 {
		t.Fatalf("missingMarketplaceEntries len = %d, want 2", len(missing))
	}
	if marketplaceKey(missing[0]) >= marketplaceKey(missing[1]) {
		t.Fatalf("expected missing entries sorted by key: %+v", missing)
	}

	if got := describeMarketplace(m1); got != "github:acme/a@main" {
		t.Fatalf("describeMarketplace(github+ref) = %q", got)
	}
	if got := describeMarketplace(Marketplace{Source: MarketplaceSourceGitHub, Repo: "acme/a"}); got != "github:acme/a" {
		t.Fatalf("describeMarketplace(github) = %q", got)
	}
	if got := describeMarketplace(m2); got != "url:https://plugins.example.com/m.json" {
		t.Fatalf("describeMarketplace(url) = %q", got)
	}
	if got := describeMarketplace(Marketplace{Source: MarketplaceSourceHostPattern, HostPattern: "^a$"}); got != "hostPattern:^a$" {
		t.Fatalf("describeMarketplace(hostPattern) = %q", got)
	}
	if got := describeMarketplace(Marketplace{Source: MarketplaceSourcePathPattern, PathPattern: "^/opt$"}); got != "pathPattern:^/opt$" {
		t.Fatalf("describeMarketplace(pathPattern) = %q", got)
	}
	if got := describeMarketplace(Marketplace{Source: "custom"}); got != "source:custom" {
		t.Fatalf("describeMarketplace(unknown) = %q", got)
	}
}

func TestMarketplacesToRawAndLiveMarketplacesP54(t *testing.T) {
	if raw := string(marketplacesToRaw(nil)); raw != "[]" {
		t.Fatalf("marketplacesToRaw(nil) = %q, want []", raw)
	}

	if _, present := liveMarketplaces(nil); present {
		t.Fatal("nil raw should yield present=false")
	}
	if _, present := liveMarketplaces(json.RawMessage("null")); present {
		t.Fatal("null raw should yield present=false")
	}
	if _, present := liveMarketplaces(json.RawMessage("true")); present {
		t.Fatal("bool raw should yield present=false")
	}

	emptyEntries, present := liveMarketplaces(json.RawMessage("[]"))
	if !present || emptyEntries == nil || len(emptyEntries) != 0 {
		t.Fatalf("[] raw = (%#v, %v), want non-nil empty slice + present=true", emptyEntries, present)
	}

	raw := marketplacesToRaw([]Marketplace{{Source: MarketplaceSourceGitHub, Repo: "acme/core"}})
	entries, present := liveMarketplaces(raw)
	if !present || len(entries) != 1 || entries[0].Repo != "acme/core" {
		t.Fatalf("round-trip liveMarketplaces = (%#v, %v)", entries, present)
	}
}

func TestDropinFindingAndDeepMergeJSONP54(t *testing.T) {
	at := time.Date(2026, 12, 15, 2, 30, 0, 0, time.UTC)
	f := dropinFinding("endpoint:/etc/claude-code", "20-bad.json", "is not a JSON object", at)
	if f.Kind != findingKindDrift || f.Severity != model.SeverityMedium || f.SubjectKind != originManagedPolicy {
		t.Fatalf("unexpected dropinFinding: %+v", f)
	}
	if !strings.Contains(f.Title, "managed-settings.d/20-bad.json") || f.DetailHash == "" || !f.OccurredAt.Equal(at) {
		t.Fatalf("unexpected dropinFinding metadata: %+v", f)
	}

	obj, ok := jsonObject([]byte("   "))
	if !ok || len(obj) != 0 {
		t.Fatalf("jsonObject(blank) = (%#v, %v), want empty map + true", obj, ok)
	}
	if _, ok := jsonObject([]byte(`[1, 2]`)); ok {
		t.Fatal("jsonObject(array) should return false")
	}

	base := map[string]any{
		"scalar": "old",
		"nested": map[string]any{"a": "keep", "b": "base"},
		"list":   []any{"x", map[string]any{"k1": "v1", "k2": "v2"}},
	}
	overlay := map[string]any{
		"scalar": "new",
		"nested": map[string]any{"b": "override", "c": "added"},
		"list":   []any{map[string]any{"k2": "v2", "k1": "v1"}, "y"},
	}
	merged, ok := deepMergeJSON(base, overlay).(map[string]any)
	if !ok {
		t.Fatal("expected merged result to be map[string]any")
	}
	if merged["scalar"] != "new" {
		t.Fatalf("scalar = %#v, want new", merged["scalar"])
	}
	nested, _ := merged["nested"].(map[string]any)
	if !reflect.DeepEqual(nested, map[string]any{"a": "keep", "b": "override", "c": "added"}) {
		t.Fatalf("nested merge mismatch: %#v", nested)
	}
	list, _ := merged["list"].([]any)
	if len(list) != 3 || list[0] != "x" || list[2] != "y" {
		t.Fatalf("array concat+dedup mismatch: %#v", list)
	}
}
