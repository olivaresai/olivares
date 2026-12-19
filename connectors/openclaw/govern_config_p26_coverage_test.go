// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func p26BoolPtr(v bool) *bool { return &v }

func TestSandboxExecAndGatewayHelpersP26(t *testing.T) {
	if !sandboxOff(sandboxConfig{}) || !sandboxOff(sandboxConfig{Mode: " OFF "}) {
		t.Fatal("expected empty and off sandbox modes to report sandboxOff=true")
	}
	if sandboxOff(sandboxConfig{Mode: "docker"}) {
		t.Fatal("expected docker sandbox mode to report sandboxOff=false")
	}

	if !execUnrestricted(toolsConfig{}) || !execUnrestricted(toolsConfig{Exec: execConfig{Security: "full"}}) {
		t.Fatal("expected empty/full exec security without deny to be unrestricted")
	}
	if execUnrestricted(toolsConfig{Exec: execConfig{Security: "allowlist"}}) {
		t.Fatal("expected allowlist exec security to be restricted")
	}
	if execUnrestricted(toolsConfig{Deny: stringList{"group:runtime"}}) {
		t.Fatal("expected group:runtime deny to cover exec")
	}
	for _, tok := range []string{"*", "exec", "tools.exec", "group:exec", "group:runtime", "runtime", "shell"} {
		if !denyCoversExec([]string{tok}) {
			t.Fatalf("denyCoversExec(%q) = false, want true", tok)
		}
	}
	if denyCoversExec([]string{"web.fetch"}) {
		t.Fatal("denyCoversExec([web.fetch]) = true, want false")
	}

	for _, b := range []string{"", "loopback", "LOCALHOST", "127.0.0.1", "::1"} {
		if nonLoopbackBind(b) {
			t.Fatalf("nonLoopbackBind(%q) = true, want false", b)
		}
	}
	if !nonLoopbackBind("0.0.0.0") || !nonLoopbackBind("lan") {
		t.Fatal("expected 0.0.0.0 and lan to be non-loopback")
	}
	if gatewayExposed(clawConfig{Gateway: gatewayConfig{Bind: "127.0.0.1"}}) {
		t.Fatal("loopback gateway should not be exposed")
	}
	if !gatewayExposed(clawConfig{Gateway: gatewayConfig{Bind: "0.0.0.0"}}) {
		t.Fatal("unauthenticated non-loopback gateway should be exposed")
	}
	if !gatewayExposed(clawConfig{Gateway: gatewayConfig{Bind: "0.0.0.0", Auth: gatewayAuthConfig{Mode: "token"}}, gatewayTokenPresent: false}) {
		t.Fatal("token-auth non-loopback gateway without token should be exposed")
	}
	if gatewayExposed(clawConfig{Gateway: gatewayConfig{Bind: "0.0.0.0", Auth: gatewayAuthConfig{Mode: "token"}}, gatewayTokenPresent: true}) {
		t.Fatal("token-auth non-loopback gateway with token should not be exposed")
	}
}

func TestChannelSkillLoggingAndMiscHelpersP26(t *testing.T) {
	cfg := clawConfig{
		Channels: channelsConfig{
			Defaults: channelDefaults{GroupPolicy: "open"},
			Providers: map[string]channelConfig{
				"slack":      {DMPolicy: "open", ConfigWrites: p26BoolPtr(true)},
				"telegram":   {AllowFrom: []any{"*"}, GroupPolicy: "allowlist"},
				"disabled":   {Enabled: p26BoolPtr(false), DMPolicy: "open", ConfigWrites: p26BoolPtr(true)},
				"matrix":     {Network: channelNetwork{DangerouslyAllowPrivateNetwork: p26BoolPtr(true)}},
				"googlechat": {DangerouslyAllowNameMatching: p26BoolPtr(true)},
				"discord":    {AllowBots: p26BoolPtr(true)},
			},
		},
		Plugins: pluginsConfig{
			Entries: map[string]pluginEntry{
				"p1": {Hooks: pluginHooks{AllowPromptInjection: p26BoolPtr(true)}},
				"p2": {Enabled: p26BoolPtr(false), Hooks: pluginHooks{AllowConversationAccess: p26BoolPtr(true)}},
			},
		},
	}

	dm := dmOpenChannels(cfg)
	if len(dm) != 2 || dm[0] != "slack" || dm[1] != "telegram" {
		t.Fatalf("dmOpenChannels = %v, want [slack telegram]", dm)
	}
	grp := groupOpenChannels(cfg)
	if len(grp) != 4 {
		t.Fatalf("groupOpenChannels = %v, want 4 channels inheriting open default", grp)
	}
	if got := channelDangerousFlags(cfg); got != 3 {
		t.Fatalf("channelDangerousFlags = %d, want 3", got)
	}
	if got := channelConfigWrites(cfg); got != 1 {
		t.Fatalf("channelConfigWrites = %d, want 1", got)
	}
	if got := pluginHookGrantCount(cfg); got != 1 {
		t.Fatalf("pluginHookGrantCount = %d, want 1", got)
	}

	sources := []skillSource{
		{Source: "workspace", Count: 2},
		{Source: "extra", Count: 3},
		{Source: "workspace", Count: 1},
	}
	if got := skillSourceCount(sources); got != 6 {
		t.Fatalf("skillSourceCount = %d, want 6", got)
	}
	if got := skillSourceKinds(sources); got != "extra,workspace" {
		t.Fatalf("skillSourceKinds = %q, want extra,workspace", got)
	}

	if !redactionWeakened("off") || !redactionWeakened("DISABLED") || redactionWeakened("tools") || redactionWeakened("") {
		t.Fatal("unexpected redactionWeakened result")
	}
	if !tmpLogFile("") || !tmpLogFile("/tmp/app.log") || tmpLogFile("/var/log/openclaw.log") {
		t.Fatal("unexpected tmpLogFile result")
	}
	if got := boolPtrState(nil); got != "absent" {
		t.Fatalf("boolPtrState(nil) = %q", got)
	}
	if got := boolPtrState(p26BoolPtr(true)); got != "true" {
		t.Fatalf("boolPtrState(true) = %q", got)
	}
	if got := boolPtrState(p26BoolPtr(false)); got != "false" {
		t.Fatalf("boolPtrState(false) = %q", got)
	}
	if got := firstNonEmpty(" ", "ok", "later"); got != "ok" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if boolStr(true) != "true" || boolStr(false) != "false" {
		t.Fatal("unexpected boolStr output")
	}
	if got := sandboxModeSummary([]effectiveAgent{{Sandbox: sandboxConfig{Mode: "docker"}}, {Sandbox: sandboxConfig{}}}); got != "docker,off" {
		t.Fatalf("sandboxModeSummary = %q, want docker,off", got)
	}
}

func TestMCPHelpersAndFindingsP26(t *testing.T) {
	if got := baseCommand(`/usr/local/bin/NPX`); got != "npx" {
		t.Fatalf("baseCommand(posix) = %q", got)
	}
	if got := baseCommand(`C:\Tools\UVX.CMD`); got != "uvx.cmd" {
		t.Fatalf("baseCommand(windows) = %q", got)
	}
	for _, cmd := range []string{"npx", "npx.cmd", "uvx", "uvx.cmd", "pnpm", "pnpx", "bunx"} {
		if !mcpRemoteRunner(cmd) {
			t.Fatalf("mcpRemoteRunner(%q) = false, want true", cmd)
		}
	}
	if mcpRemoteRunner("/usr/bin/node") {
		t.Fatal("mcpRemoteRunner(node) = true, want false")
	}

	for _, raw := range []string{"", "http://localhost:8080", "http://127.0.0.1:9000", "http://127.0.1.1:9000", "http://[::1]:9000", "http://0.0.0.0:9000", "://bad"} {
		if host, ok := mcpNonLoopbackHost(raw); ok {
			t.Fatalf("mcpNonLoopbackHost(%q) = (%q, true), want false", raw, host)
		}
	}
	if host, ok := mcpNonLoopbackHost("https://mcp.example.com:8443/sse"); !ok || host != "mcp.example.com" {
		t.Fatalf("mcpNonLoopbackHost(remote) = (%q, %v)", host, ok)
	}

	if !credentialShapedKey("OPENAI_API_KEY") || !credentialShapedKey("Authorization") || credentialShapedKey("LOG_LEVEL") {
		t.Fatal("unexpected credentialShapedKey result")
	}
	if !mcpEnvLiteralCredential(mcpServer{Env: map[string]any{"API_TOKEN": "raw-" + "secret-123456"}}) {
		t.Fatal("expected literal env token to be flagged")
	}
	if mcpEnvLiteralCredential(mcpServer{Env: map[string]any{"API_TOKEN": "${API_TOKEN}"}}) {
		t.Fatal("expected env placeholder not to be flagged as literal credential")
	}
	if !mcpEnvLiteralCredential(mcpServer{Headers: map[string]any{"Authorization": "Bearer literal-token"}}) {
		t.Fatal("expected literal header credential to be flagged")
	}

	sorted := mcpServerSortedNames(clawConfig{
		MCP: mcpConfig{
			Servers: map[string]mcpServer{
				"zeta":  {Command: "node"},
				"alpha": {URL: "https://mcp.example.com"},
				"empty": {},
				"   ":   {Command: "npx"},
			},
		},
	})
	if len(sorted) != 2 || sorted[0] != "alpha" || sorted[1] != "zeta" {
		t.Fatalf("mcpServerSortedNames = %v, want [alpha zeta]", sorted)
	}

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := &Source{now: func() time.Time { return at }}
	covOff := src.coverageFinding(clawConfig{AgentRef: "openclaw"})
	if covOff.Severity != model.SeverityMedium || findingRef(covOff) != "coverage" {
		t.Fatalf("unexpected coverageFinding(off): %+v", covOff)
	}
	covOn := src.coverageFinding(clawConfig{
		AgentRef:    "openclaw",
		Diagnostics: diagnosticsConfig{OTEL: otelConfig{Enabled: p26BoolPtr(true)}},
	})
	if covOn.Severity != model.SeverityLow {
		t.Fatalf("unexpected coverageFinding(on): %+v", covOn)
	}

	pf := finding("sandbox.off", "openclaw/main", model.SeverityHigh, "title", "detail", at)
	if findingRef(pf) != "sandbox.off" || findingSortKey(pf) != "sandbox.off\x00openclaw/main/sandbox.off" {
		t.Fatalf("unexpected findingRef/SortKey: ref=%q key=%q", findingRef(pf), findingSortKey(pf))
	}
	if findingRef(model.FindingReport{Kind: "inventory"}) != "inventory" {
		t.Fatal("expected inventory findingRef")
	}
	if findingRef(model.FindingReport{Kind: "other"}) != "" {
		t.Fatal("expected empty findingRef for unknown kind")
	}
}
