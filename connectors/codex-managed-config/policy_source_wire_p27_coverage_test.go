// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codexmanagedconfig

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p27CodexSink struct {
	obs []model.Observation
}

func (s *p27CodexSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestPolicyPredicatesAndAccessors_P27Coverage(t *testing.T) {
	if !structVariantExporter(OTELExporterOTLPHTTP) || !structVariantExporter(OTELExporterOTLPGRPC) || structVariantExporter(OTELExporterNone) {
		t.Error("structVariantExporter mismatch")
	}
	if !knownOTELProtocol(OTELProtocolBinary) || !knownOTELProtocol(OTELProtocolJSON) || knownOTELProtocol("http") {
		t.Error("knownOTELProtocol mismatch")
	}
	if !knownApprovalPolicy(ApprovalUntrusted) || !knownApprovalPolicy(ApprovalOnRequest) || !knownApprovalPolicy(ApprovalNever) || knownApprovalPolicy("on-failure") {
		t.Error("knownApprovalPolicy mismatch")
	}
	if !knownSandboxMode(SandboxReadOnly) || !knownSandboxMode(SandboxWorkspaceWrite) || !knownSandboxMode(SandboxDangerFull) || knownSandboxMode("yolo") {
		t.Error("knownSandboxMode mismatch")
	}
	if !knownWebSearchMode(WebSearchDisabled) || !knownWebSearchMode(WebSearchCached) || !knownWebSearchMode(WebSearchLive) || knownWebSearchMode("all") {
		t.Error("knownWebSearchMode mismatch")
	}
	if !knownReviewer(ReviewerAutoReview) || !knownReviewer(ReviewerUser) || knownReviewer("bot") {
		t.Error("knownReviewer mismatch")
	}
	if !knownExporter(OTELExporterNone) || !knownExporter(OTELExporterOTLPHTTP) || !knownExporter(OTELExporterOTLPGRPC) || knownExporter(OTELExporterStatsig) {
		t.Error("knownExporter mismatch")
	}
	if !knownWindowsSandboxImplementation("elevated") || !knownWindowsSandboxImplementation("unelevated") || knownWindowsSandboxImplementation("other") {
		t.Error("knownWindowsSandboxImplementation mismatch")
	}
	if !knownMarketplaceSource("git") || !knownMarketplaceSource("host_pattern") || !knownMarketplaceSource("local") || knownMarketplaceSource("s3") {
		t.Error("knownMarketplaceSource mismatch")
	}
	if !knownPrefixDecision("prompt") || !knownPrefixDecision("forbidden") || knownPrefixDecision("allow") {
		t.Error("knownPrefixDecision mismatch")
	}

	// MCPServer.identityKind
	if k, v := (MCPServer{Name: "m", MatcherForm: true}).identityKind(); k != "matcher" || v != "" {
		t.Errorf("identityKind(matcher) = %q, %q", k, v)
	}
	if k, v := (MCPServer{Name: "c", Command: " /usr/bin/mcp "}).identityKind(); k != "command" || v != "/usr/bin/mcp" {
		t.Errorf("identityKind(command) = %q, %q", k, v)
	}
	if k, v := (MCPServer{Name: "u", URL: " https://mcp.example "}).identityKind(); k != "url" || v != "https://mcp.example" {
		t.Errorf("identityKind(url) = %q, %q", k, v)
	}

	// NetworkConfig.hasAny, OTELConfig.hasAny/telemetryOn, Requirements.hasAny, ManagedConfig.hasAny.
	var nilNet *NetworkConfig
	if nilNet.hasAny() || (&NetworkConfig{}).hasAny() {
		t.Error("empty NetworkConfig.hasAny = true")
	}
	if !(&NetworkConfig{ManagedAllowedDomainsOnly: true}).hasAny() {
		t.Error("NetworkConfig with ManagedAllowedDomainsOnly should have hasAny=true")
	}

	var nilOTEL *OTELConfig
	if nilOTEL.hasAny() || nilOTEL.telemetryOn() || (&OTELConfig{}).hasAny() {
		t.Error("empty OTELConfig should return false")
	}
	if (&OTELConfig{Exporter: OTELExporterNone}).telemetryOn() {
		t.Error("exporter=none should have telemetryOn=false")
	}
	if !(&OTELConfig{Endpoint: "https://otel.example/v1/logs"}).telemetryOn() {
		t.Error("endpoint authored should have telemetryOn=true")
	}
	if !(&OTELConfig{TraceExporter: OTELExporterOTLPGRPC}).telemetryOn() {
		t.Error("trace_exporter=otlp-grpc should have telemetryOn=true")
	}

	if (Requirements{}).hasAny() || !(Requirements{EnforceResidency: "us"}).hasAny() {
		t.Error("Requirements.hasAny mismatch")
	}
	if (ManagedConfig{}).hasAny() || !(ManagedConfig{SandboxMode: SandboxReadOnly}).hasAny() {
		t.Error("ManagedConfig.hasAny mismatch")
	}
	if got := firstNonEmpty(" ", "\t", " ok ", "second"); got != "ok" {
		t.Errorf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty("", "  "); got != "" {
		t.Errorf("firstNonEmpty(empty) = %q", got)
	}
}

func TestWireParsingAndAccessors_P27Coverage(t *testing.T) {
	// mcpServerWire command/url/matcherForm
	mwExact := mcpServerWire{Identity: mcpIdentityWire{Command: " npx "}, URL: "https://fallback"}
	if mwExact.command() != "npx" || mwExact.url() != "https://fallback" || mwExact.matcherForm() {
		t.Fatalf("mwExact = cmd:%q url:%q matcher:%v", mwExact.command(), mwExact.url(), mwExact.matcherForm())
	}
	mwMatcher := mcpServerWire{Identity: mcpIdentityWire{URL: map[string]any{"pattern": "https://*.example"}}}
	if !mwMatcher.matcherForm() || exactString(mwMatcher.Identity.URL) != "" {
		t.Fatalf("mwMatcher expected matcherForm=true")
	}
	if matcherValue(nil) || matcherValue("exact") || !matcherValue(123) {
		t.Error("matcherValue mismatch")
	}

	// requirementsWire.denyRead
	if dr := (requirementsWire{}).denyRead(); dr != nil {
		t.Errorf("empty denyRead = %v", dr)
	}
	rw := requirementsWire{Permissions: &permissionsWire{Filesystem: &filesystemWire{DenyRead: []string{"~/.ssh"}}}}
	if dr := rw.denyRead(); len(dr) != 1 || dr[0] != "~/.ssh" {
		t.Errorf("denyRead = %v", dr)
	}

	// approvalPolicyScalar & webSearchScalar
	if s, g := approvalPolicyScalar(nil); s != "" || g {
		t.Errorf("approvalPolicyScalar(nil) = %q, %v", s, g)
	}
	if s, g := approvalPolicyScalar(" on-request "); s != "on-request" || g {
		t.Errorf("approvalPolicyScalar(string) = %q, %v", s, g)
	}
	if s, g := approvalPolicyScalar(map[string]any{"granular": true}); s != "" || !g {
		t.Errorf("approvalPolicyScalar(table) = %q, %v", s, g)
	}
	if s, tb := webSearchScalar(nil); s != "" || tb {
		t.Errorf("webSearchScalar(nil) = %q, %v", s, tb)
	}
	if s, tb := webSearchScalar(" cached "); s != "cached" || tb {
		t.Errorf("webSearchScalar(string) = %q, %v", s, tb)
	}
	if s, tb := webSearchScalar(map[string]any{"mode": "cached"}); s != "" || !tb {
		t.Errorf("webSearchScalar(table) = %q, %v", s, tb)
	}

	// managedConfigWire.networkAccess
	if (managedConfigWire{}).networkAccess() != nil {
		t.Error("nil SandboxWorkspaceWrite should yield nil networkAccess")
	}
	f := false
	mc := managedConfigWire{SandboxWorkspaceWrite: &sandboxWWWire{NetworkAccess: &f}}
	if na := mc.networkAccess(); na == nil || *na != false {
		t.Errorf("networkAccess = %v", na)
	}

	// OTEL accessors
	otelMap := map[string]any{
		"exporter": map[string]any{
			"otlp-http": map[string]any{
				"endpoint": "https://collector.example/v1/logs",
				"protocol": "binary",
			},
		},
		"trace_exporter":  "otlp-grpc",
		"log_user_prompt": false,
		"extra":           []any{"https://other.example/trace"},
	}
	if got := otelExporterName(otelMap); got != "otlp-http" {
		t.Errorf("otelExporterName = %q", got)
	}
	if got := otelTraceExporterName(otelMap); got != "otlp-grpc" {
		t.Errorf("otelTraceExporterName = %q", got)
	}
	if got := exporterName(map[string]any{"z": 1, "a": 2}); got != "a" {
		t.Errorf("exporterName deterministic sort = %q, want a", got)
	}
	if got := exporterName(map[string]any{}); got != "" {
		t.Errorf("exporterName empty map = %q", got)
	}
	if got := exporterName(42); got != "" {
		t.Errorf("exporterName non-string/map = %q", got)
	}
	if val, ok := otelLogUserPrompt(otelMap); !ok || val != false {
		t.Errorf("otelLogUserPrompt = %v, %v", val, ok)
	}
	if _, ok := otelLogUserPrompt(map[string]any{}); ok {
		t.Error("otelLogUserPrompt(absent) = true")
	}
	if !otelEndpointPresent(otelMap, "https://collector.example/v1/logs") || !otelEndpointPresent(otelMap, "https://other.example/trace") {
		t.Error("otelEndpointPresent failed to find nested/slice endpoint")
	}
	if otelEndpointPresent(otelMap, "") || otelEndpointPresent(otelMap, "https://missing.example") {
		t.Error("otelEndpointPresent false positive")
	}

	// parseRequirements & parseManagedConfig empty / valid / invalid + isDefined.
	if _, md, err := parseRequirements(nil); err != nil || isDefined(md, "enforce_residency") {
		t.Fatalf("parseRequirements(nil) = %v", err)
	}
	if _, _, err := parseRequirements([]byte("invalid = [toml")); err == nil {
		t.Error("parseRequirements(invalid) expected error")
	}
	if _, md, err := parseManagedConfig(nil); err != nil || isDefined(md, "sandbox_mode") {
		t.Fatalf("parseManagedConfig(nil) = %v", err)
	}
	if _, _, err := parseManagedConfig([]byte("sandbox_mode = [unclosed")); err == nil {
		t.Error("parseManagedConfig(invalid) expected error")
	}
	_, mdValid, err := parseManagedConfig([]byte(`sandbox_mode = "read-only"`))
	if err != nil || !isDefined(mdValid, "sandbox_mode") {
		t.Fatalf("parseManagedConfig(valid) err=%v", err)
	}
	if isDefined(toml.MetaData{}, "sandbox_mode") {
		t.Error("zero MetaData should report false")
	}
}

func TestSourceLifecycleAndGatherBranches_P27Coverage(t *testing.T) {
	dir := t.TempDir()
	reqPath := filepath.Join(dir, "requirements.toml")
	mcPath := filepath.Join(dir, "managed_config.toml")

	s := New()
	if s.Descriptor().Name != Name {
		t.Fatalf("Descriptor.Name = %q", s.Descriptor().Name)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"expected_policy": "{bad json"}}); err == nil {
		t.Fatal("Open with malformed expected_policy should fail")
	}

	// 1. Both files absent, no expected policy -> emits requirements absence finding only.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"requirements_path":   reqPath,
		"managed_config_path": mcPath,
		"scope":               "host-p27",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	var sink p27CodexSink
	if err := s.Gather(context.Background(), &sink); err != nil {
		t.Fatalf("Gather(absent): %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("Gather(absent) emitted %d obs, want 1", len(sink.obs))
	}

	// 2. Both files invalid TOML -> emits 2 absence/invalid findings.
	_ = os.WriteFile(reqPath, []byte("bad = ["), 0o600)
	_ = os.WriteFile(mcPath, []byte("bad = ["), 0o600)
	sink.obs = nil
	if err := s.Gather(context.Background(), &sink); err != nil {
		t.Fatalf("Gather(invalid TOML): %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("Gather(invalid TOML) emitted %d obs, want 2", len(sink.obs))
	}

	// 3. Valid live files without expected policy -> emits permitted edges from live files.
	_ = os.WriteFile(reqPath, []byte("[mcp_servers.docs]\nidentity = { url = \"https://docs.example/mcp\" }\n"), 0o600)
	_ = os.WriteFile(mcPath, []byte("[experimental_network]\nallowed_domains = [\"api.openai.com\"]\n"), 0o600)
	sink.obs = nil
	if err := s.Gather(context.Background(), &sink); err != nil {
		t.Fatalf("Gather(valid live): %v", err)
	}
	var edgeCount int
	for _, o := range sink.obs {
		if _, ok := o.(model.EdgeObservation); ok {
			edgeCount++
		}
	}
	if edgeCount != 2 {
		t.Fatalf("Gather(valid live) emitted %d edges, want 2", edgeCount)
	}

	// 4. With expected policy: permittedInputs prefers authored intent and Gather checks drift.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"requirements_path":   reqPath,
		"managed_config_path": mcPath,
		"scope":               "host-p27",
		"expected_policy":     `{"requirements":{"enforce_residency":"us","allowed_mcp_servers":[{"name":"expected-mcp","command":"/bin/mcp"}]},"managed_config":{"sandbox_mode":"read-only","network":{"allowed_domains":["expected.example"]}}}`,
	}}); err != nil {
		t.Fatalf("Open(expected): %v", err)
	}
	sink.obs = nil
	if err := s.Gather(context.Background(), &sink); err != nil {
		t.Fatalf("Gather(expected): %v", err)
	}
	var edges, findings int
	for _, o := range sink.obs {
		switch o.(type) {
		case model.EdgeObservation:
			edges++
		case model.FindingReport:
			findings++
		}
	}
	if edges != 2 || findings == 0 {
		t.Fatalf("Gather(expected) edges=%d findings=%d, want 2 edges and >=1 drift finding", edges, findings)
	}
}
