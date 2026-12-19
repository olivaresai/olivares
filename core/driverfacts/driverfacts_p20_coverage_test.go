// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"slices"
	"strings"
	"testing"
)

func TestLocalHostAndEndpointP20(t *testing.T) {
	t.Parallel()

	hostCases := []struct {
		name string
		host string
		want bool
	}{
		{name: "localhost", host: "localhost", want: true},
		{name: "ipv4 loopback", host: "127.0.0.1", want: true},
		{name: "ipv4 loopback alt", host: "127.0.1.5", want: true},
		{name: "ipv6 loopback", host: "::1", want: true},
		{name: "rfc1918 10 net", host: "10.0.0.5", want: true},
		{name: "rfc1918 172 net", host: "172.16.4.2", want: true},
		{name: "rfc1918 192 net", host: "192.168.1.10", want: true},
		{name: "ipv6 unique local", host: "fd12:3456:789a::1", want: true},
		{name: "public ipv4", host: "8.8.8.8", want: false},
		{name: "public domain", host: "api.example.com", want: false},
		{name: "uppercase localhost rejected", host: "LOCALHOST", want: false},
		{name: "empty host", host: "", want: false},
	}
	for _, tc := range hostCases {
		t.Run("host/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if got := LocalHost(tc.host); got != tc.want {
				t.Fatalf("LocalHost(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}

	endpointCases := []struct {
		name string
		url  string
		want bool
	}{
		{name: "localhost with port", url: "http://localhost:11434/v1", want: true},
		{name: "trimmed loopback", url: "  http://127.0.0.1:8080  ", want: true},
		{name: "ipv6 loopback", url: "http://[::1]:11434", want: true},
		{name: "private lan", url: "http://192.168.10.20:8000/api", want: true},
		{name: "https rejected", url: "https://localhost:11434", want: false},
		{name: "userinfo rejected", url: "http://user:pass@localhost:11434", want: false},
		{name: "query rejected", url: "http://localhost:11434?a=1", want: false},
		{name: "empty query rejected", url: "http://localhost:11434?", want: false},
		{name: "fragment rejected", url: "http://localhost:11434#frag", want: false},
		{name: "opaque rejected", url: "http:localhost:11434", want: false},
		{name: "public host rejected", url: "http://example.com:8080", want: false},
		{name: "invalid url", url: "http://[::1", want: false},
	}
	for _, tc := range endpointCases {
		t.Run("endpoint/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if got := LocalHTTPEndpoint(tc.url); got != tc.want {
				t.Fatalf("LocalHTTPEndpoint(%q) = %v, want %v", tc.url, got, tc.want)
			}
		})
	}
}

func TestNetworkEnvP20(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		env       string
		wantProxy bool
		wantTrust bool
	}{
		{name: "https proxy upper", env: "HTTPS_PROXY", wantProxy: true, wantTrust: false},
		{name: "http proxy lower", env: "http_proxy", wantProxy: true, wantTrust: false},
		{name: "no proxy mixed", env: "No_Proxy", wantProxy: true, wantTrust: false},
		{name: "ssl cert file", env: "SSL_CERT_FILE", wantProxy: false, wantTrust: true},
		{name: "node extra ca lower", env: "node_extra_ca_certs", wantProxy: false, wantTrust: true},
		{name: "unrelated", env: "HOME", wantProxy: false, wantTrust: false},
		{name: "empty", env: "", wantProxy: false, wantTrust: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotProxy, gotTrust := NetworkEnv(tc.env)
			if gotProxy != tc.wantProxy || gotTrust != tc.wantTrust {
				t.Fatalf("NetworkEnv(%q) = (%v, %v), want (%v, %v)", tc.env, gotProxy, gotTrust, tc.wantProxy, tc.wantTrust)
			}
		})
	}
}

func TestFactsCanBindP20(t *testing.T) {
	t.Parallel()

	f := Facts{
		Bindings: []Binding{
			{Kind: "configured_kind", Egress: EgressConfigured},
			{Kind: "vendor_kind", Egress: EgressVendor},
			{Kind: "local_kind", Egress: EgressLocal},
		},
	}

	cases := []struct {
		name    string
		kind    string
		baseURL string
		want    bool
	}{
		{name: "configured allows custom url", kind: "configured_kind", baseURL: "https://api.example.com", want: true},
		{name: "configured allows empty url", kind: "configured_kind", baseURL: "", want: true},
		{name: "vendor allows empty", kind: "vendor_kind", baseURL: "", want: true},
		{name: "vendor allows whitespace", kind: "vendor_kind", baseURL: "   ", want: true},
		{name: "vendor rejects custom url", kind: "vendor_kind", baseURL: "https://api.example.com", want: false},
		{name: "local allows loopback http", kind: "local_kind", baseURL: "http://127.0.0.1:11434", want: true},
		{name: "local rejects https", kind: "local_kind", baseURL: "https://127.0.0.1:11434", want: false},
		{name: "local rejects public", kind: "local_kind", baseURL: "http://8.8.8.8:11434", want: false},
		{name: "unknown kind", kind: "other", baseURL: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := f.CanBind(tc.kind, tc.baseURL); got != tc.want {
				t.Fatalf("CanBind(%q, %q) = %v, want %v", tc.kind, tc.baseURL, got, tc.want)
			}
		})
	}
}

func TestVersionCompatibilityAndAtLeastP20(t *testing.T) {
	t.Parallel()

	semverFacts := Facts{
		Name:           "Sample Tool",
		SupportedFrom:  "1.2.0",
		SupportedBelow: "2.0.0",
	}

	if state, note := semverFacts.Compatibility("1.2.0"); state != CompatSupported || note != "" {
		t.Fatalf("Compatibility(1.2.0) = (%q, %q), want supported", state, note)
	}
	if state, note := semverFacts.Compatibility("v1.9.5"); state != CompatSupported || note != "" {
		t.Fatalf("Compatibility(v1.9.5) = (%q, %q), want supported", state, note)
	}
	if state, note := semverFacts.Compatibility("2.0.0"); state != CompatUnsupported || !strings.Contains(note, "1.2.0 up to, not including, 2.0.0") {
		t.Fatalf("Compatibility(2.0.0) = (%q, %q), want unsupported with range note", state, note)
	}
	if state, note := semverFacts.Compatibility("not-a-version"); state != "" || note != "" {
		t.Fatalf("Compatibility(not-a-version) = (%q, %q), want empty", state, note)
	}

	if !semverFacts.AboveRange("2.0.0") || !semverFacts.AboveRange("v3.1.0") {
		t.Fatal("AboveRange should be true for versions >= SupportedBelow")
	}
	if semverFacts.AboveRange("1.9.9") || semverFacts.AboveRange("bad") {
		t.Fatal("AboveRange should be false below ceiling or for invalid semver")
	}

	datedFacts := Facts{
		Name:          "Dated Tool",
		DatedReleases: true,
		SupportedFrom: "2026.05.01",
	}
	if state, note := datedFacts.Compatibility("2026.05.01-abcdef1"); state != CompatSupported || note != "" {
		t.Fatalf("dated Compatibility(floor) = (%q, %q), want supported", state, note)
	}
	if state, note := datedFacts.Compatibility("2026.04.30-1234567"); state != CompatUnsupported || !strings.Contains(note, "2026.05.01 and later") {
		t.Fatalf("dated Compatibility(older) = (%q, %q), want unsupported", state, note)
	}
	if state, note := datedFacts.Compatibility("2026.02.30"); state != "" || note != "" {
		t.Fatalf("dated Compatibility(invalid calendar date) = (%q, %q), want empty", state, note)
	}

	if !AtLeast("tool v2.4.5", "2.0.0") {
		t.Fatal("AtLeast(tool v2.4.5, 2.0.0) should be true")
	}
	if AtLeast("1.9.0", "2.0.0") || AtLeast("unknown", "2.0.0") || AtLeast("2.0.0", "bad") {
		t.Fatal("AtLeast returned unexpected true")
	}
}

func TestForReleaseAndLoginMethodsP20(t *testing.T) {
	t.Parallel()

	base := Facts{
		Key:        "demo",
		Alias:      "dm",
		LoginArgs:  []string{"login", "--v1"},
		StatusArgs: []string{"status", "--v1"},
		LoginHosts: []string{"auth.example.com"},
		LoginMethods: []LoginMethod{
			{ID: "default-m", Label: "Default", Args: []string{"login", "--v1"}},
			{ID: "key-m", Label: "API Key", Args: []string{"login", "--key"}, KeyPrompt: "Paste key", KeyURL: "https://auth.example.com/keys"},
		},
		Later: []ReleaseForms{
			{
				From:       "2.0.0",
				LoginArgs:  []string{"login", "--v2"},
				StatusArgs: []string{"status", "--v2"},
				LoginMethods: []LoginMethod{
					{ID: "v2-m", Label: "V2", Args: []string{"login", "--v2"}, Default: true},
				},
			},
		},
	}

	if got := base.NameStem(); got != "dm" {
		t.Fatalf("NameStem() = %q, want dm", got)
	}
	if got := (Facts{Key: "onlykey"}).NameStem(); got != "onlykey" {
		t.Fatalf("NameStem() without alias = %q, want onlykey", got)
	}
	if !base.LoginHost("AUTH.EXAMPLE.COM") || base.LoginHost("auth.example.com.") || base.LoginHost("evil.example.com") {
		t.Fatal("LoginHost matching failed")
	}

	if args, ok := base.LoginArgsFor(""); !ok || !slices.Equal(args, []string{"login", "--v1"}) {
		t.Fatalf("LoginArgsFor(\"\") = (%v, %v)", args, ok)
	}
	if args, ok := base.LoginArgsFor("key-m"); !ok || !slices.Equal(args, []string{"login", "--key"}) {
		t.Fatalf("LoginArgsFor(key-m) = (%v, %v)", args, ok)
	}
	if _, ok := base.LoginArgsFor("missing"); ok {
		t.Fatal("LoginArgsFor(missing) should fail")
	}

	if p, u := base.KeyPromptFor("key-m"); p != "Paste key" || u != "https://auth.example.com/keys" {
		t.Fatalf("KeyPromptFor(key-m) = (%q, %q)", p, u)
	}
	if p, u := base.KeyPromptFor(""); p != "" || u != "" {
		t.Fatalf("KeyPromptFor(\"\") = (%q, %q), want empty", p, u)
	}
	if ids := base.LoginMethodIDs(); !slices.Equal(ids, []string{"default-m", "key-m"}) {
		t.Fatalf("LoginMethodIDs() = %v", ids)
	}

	listV1 := base.LoginMethodList()
	if len(listV1) != 2 || !listV1[0].Default || listV1[0].Key || listV1[1].Default || !listV1[1].Key {
		t.Fatalf("LoginMethodList() v1 unexpected: %+v", listV1)
	}

	unchanged := base.ForRelease("unreadable-version")
	if !slices.Equal(unchanged.LoginArgs, []string{"login", "--v1"}) {
		t.Fatalf("ForRelease(unreadable) modified LoginArgs: %v", unchanged.LoginArgs)
	}

	v2 := base.ForRelease("demo v2.3.1")
	if !slices.Equal(v2.LoginArgs, []string{"login", "--v2"}) || !slices.Equal(v2.StatusArgs, []string{"status", "--v2"}) {
		t.Fatalf("ForRelease(2.3.1) = (%v, %v)", v2.LoginArgs, v2.StatusArgs)
	}
	listV2 := v2.LoginMethodList()
	if len(listV2) != 1 || listV2[0].ID != "v2-m" || !listV2[0].Default {
		t.Fatalf("LoginMethodList() v2 unexpected: %+v", listV2)
	}
}

func TestVertexEndpointAndListHelpersP20(t *testing.T) {
	t.Parallel()

	if got, err := VertexEndpointForLocation(""); err != nil || got != "https://aiplatform.googleapis.com" {
		t.Fatalf("VertexEndpointForLocation(\"\") = (%q, %v)", got, err)
	}
	if got, err := VertexEndpointForLocation("  GLOBAL "); err != nil || got != "https://aiplatform.googleapis.com" {
		t.Fatalf("VertexEndpointForLocation(GLOBAL) = (%q, %v)", got, err)
	}
	if got, err := VertexEndpointForLocation("us-central1"); err != nil || got != "https://us-central1-aiplatform.googleapis.com" {
		t.Fatalf("VertexEndpointForLocation(us-central1) = (%q, %v)", got, err)
	}
	if _, err := VertexEndpointForLocation("us-central1/evil"); err == nil {
		t.Fatal("VertexEndpointForLocation should reject malformed location")
	}

	if got := JoinList(nil, "or"); got != "" {
		t.Fatalf("JoinList(nil) = %q", got)
	}
	if got := JoinList([]string{"a"}, "or"); got != "a" {
		t.Fatalf("JoinList([a]) = %q", got)
	}
	if got := JoinList([]string{"a", "b"}, "or"); got != "a or b" {
		t.Fatalf("JoinList([a,b]) = %q", got)
	}
	if got := JoinList([]string{"a", "b", "c"}, "and"); got != "a, b and c" {
		t.Fatalf("JoinList([a,b,c]) = %q", got)
	}
	if got := OlivaresLoginInstance("claude"); got != "claude/olivares" {
		t.Fatalf("OlivaresLoginInstance(claude) = %q", got)
	}

	f1, ok := Lookup("claude")
	if !ok {
		t.Fatal("Lookup(claude) failed")
	}
	f1.LoginArgs[0] = "mutated"
	f2, _ := Lookup("claude")
	if f2.LoginArgs[0] == "mutated" {
		t.Fatal("Lookup returned aliased slice")
	}
	if _, ok := Lookup("nonexistent-driver-p20"); ok {
		t.Fatal("Lookup(nonexistent) should be false")
	}
}

func TestRegistryNPMAndNodeRangeP20(t *testing.T) {
	t.Parallel()

	if !npmMatches(nil, "linux") {
		t.Fatal("npmMatches(nil) should be true")
	}
	if !npmMatches([]string{"!darwin"}, "linux") {
		t.Fatal("npmMatches([!darwin], linux) should be true")
	}
	if npmMatches([]string{"!linux"}, "linux") {
		t.Fatal("npmMatches([!linux], linux) should be false")
	}
	if !npmMatches([]string{"linux", "darwin"}, "linux") || npmMatches([]string{"darwin"}, "linux") {
		t.Fatal("npmMatches positive list failed")
	}

	npmSpec := RegistryNPM{
		Package: "@scope/tool",
		Bin:     "tool",
		BinPath: "bin/tool.js",
		Args:    []string{"--acp"},
		Env:     map[string]string{"FOO": "1"},
		Packages: []RegistryNPMPackage{
			{Path: "node_modules/@scope/tool"},
			{Path: "node_modules/@scope/tool-x64", OS: []string{"linux"}, CPU: []string{"x64"}, Optional: true},
			{Path: "node_modules/@scope/tool-arm64", OS: []string{"linux"}, CPU: []string{"arm64"}, Optional: true},
		},
	}

	x64Pkgs, err := npmSpec.For("linux-x86_64")
	if err != nil || len(x64Pkgs) != 2 {
		t.Fatalf("For(linux-x86_64) = (%d pkgs, %v), want 2", len(x64Pkgs), err)
	}
	if _, err := npmSpec.For("darwin-arm64"); err == nil {
		t.Fatal("For(darwin-arm64) should fail")
	}

	requiredMismatch := RegistryNPM{
		Packages: []RegistryNPMPackage{
			{Path: "node_modules/darwin-only", OS: []string{"darwin"}, Optional: false},
		},
	}
	if _, err := requiredMismatch.For("linux-x86_64"); err == nil {
		t.Fatal("For should reject required package for another platform")
	}

	built := npmSpec.build()
	if got := RegistryProgram(built); got != "tool" {
		t.Fatalf("RegistryProgram(npm) = %q, want tool", got)
	}
	if got := RegistryProgram(RegistryBuild{Cmd: "./bin/agent-bin"}); got != "agent-bin" {
		t.Fatalf("RegistryProgram(archive) = %q, want agent-bin", got)
	}

	alts, err := NodeRange(">=18.12.0 || ^20.5.0")
	if err != nil || len(alts) != 2 {
		t.Fatalf("NodeRange valid = (%+v, %v)", alts, err)
	}
	if alts[0].Min != [3]int{18, 12, 0} || alts[0].BelowMajor != 0 {
		t.Fatalf("NodeRange alt[0] = %+v", alts[0])
	}
	if alts[1].Min != [3]int{20, 5, 0} || alts[1].BelowMajor != 21 {
		t.Fatalf("NodeRange alt[1] = %+v", alts[1])
	}
	if empty, err := NodeRange("   "); err != nil || empty != nil {
		t.Fatalf("NodeRange(blank) = (%v, %v), want nil, nil", empty, err)
	}
	if _, err := NodeRange("20.0.0"); err == nil {
		t.Fatal("NodeRange should reject pinned version")
	}
	if _, err := NodeRange("~20.0.0"); err == nil {
		t.Fatal("NodeRange should reject tilde range")
	}
}

func TestParseRegistryValidationP20(t *testing.T) {
	t.Parallel()

	badCases := []struct {
		name string
		body string
	}{
		{name: "trailing json value", body: `{"agents":{}}{}`},
		{name: "unknown field", body: `{"extra":1,"agents":{}}`},
		{name: "missing read day", body: `{"agents":{"a":{"name":"A","version":"1.0.0","linux":{"linux-x86_64":{"archive":"https://example.com/a.tgz","sha256":"` + strings.Repeat("a", 64) + `","size":10,"cmd":"./a"}}}}}`},
		{name: "http archive rejected", body: `{"agents":{"a":{"name":"A","version":"1.0.0","read":"2026-01-01","linux":{"linux-x86_64":{"archive":"http://example.com/a.tgz","sha256":"` + strings.Repeat("a", 64) + `","size":10,"cmd":"./a"}}}}}`},
		{name: "path traversal cmd rejected", body: `{"agents":{"a":{"name":"A","version":"1.0.0","read":"2026-01-01","linux":{"linux-x86_64":{"archive":"https://example.com/a.tgz","sha256":"` + strings.Repeat("a", 64) + `","size":10,"cmd":"./../a"}}}}}`},
		{name: "bad env name rejected", body: `{"agents":{"a":{"name":"A","version":"1.0.0","read":"2026-01-01","linux":{"linux-x86_64":{"archive":"https://example.com/a.tgz","sha256":"` + strings.Repeat("a", 64) + `","size":10,"cmd":"./a","env":{"bad-name":"1"}}}}}}`},
		{name: "control char arg rejected", body: `{"agents":{"a":{"name":"A","version":"1.0.0","read":"2026-01-01","linux":{"linux-x86_64":{"archive":"https://example.com/a.tgz","sha256":"` + strings.Repeat("a", 64) + `","size":10,"cmd":"./a","args":["ok","bad\narg"]}}}}}`},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseRegistry([]byte(tc.body)); err == nil {
				t.Fatalf("parseRegistry(%s) succeeded, want error", tc.name)
			}
		})
	}
}
