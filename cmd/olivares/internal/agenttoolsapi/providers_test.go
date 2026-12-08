// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestBackgroundProvidersReturnBeforeNativeProbesFinish(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	release := make(chan struct{})
	previous := toolCommand
	toolCommand = func(ctx context.Context, program string, args ...string) *exec.Cmd {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return exec.CommandContext(ctx, program, args...)
	}
	t.Cleanup(func() { toolCommand = previous })
	done := make(chan map[string]any, 1)
	go func() {
		_, body := call("GET", "/v1/m/agenttools/providers?background=true", nil)
		done <- body
	}()
	select {
	case body := <-done:
		if body["refreshing"] != true {
			t.Errorf("unfinished probes were not reported: %v", body)
		}
		if len(body["providers"].([]any)) != 0 {
			t.Error("a cold probe fabricated a provider snapshot")
		}
		_, again := call("GET", "/v1/m/agenttools/providers?background=true", nil)
		if again["refreshing"] != true {
			t.Error("a concurrent background read lost the pending probe")
		}
		close(release)
	case <-time.After(300 * time.Millisecond):
		close(release)
		<-done
		t.Fatal("background providers read waited for the native probes")
	}
	// The synchronous contract still waits for and returns the tool's answer.
	if p := providers(t, call, "")["claude"]; p["state"] != "ready" {
		t.Fatalf("completed snapshot = %v", p)
	}
	m.wg.Wait()
	_, body := call("GET", "/v1/m/agenttools/providers?background=true", nil)
	if body["refreshing"] != false {
		t.Fatalf("completed probe stayed refreshing: %v", body)
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(m.program("claude")), "claude.runs"))
	if err != nil || strings.Count(string(b), "--version") != 1 {
		t.Fatalf("background and synchronous reads did not share one probe: %s %v", b, err)
	}
}

func TestBackgroundProvidersKeepTheLastAnswerAndReportRefreshFailure(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	providers(t, call, "")
	if err := os.WriteFile(os.Getenv("CLAUDE_CONFIG_DIR")+"/.stub-garbage", nil, 0600); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	release := make(chan struct{})
	previous := toolCommand
	toolCommand = func(ctx context.Context, program string, args ...string) *exec.Cmd {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return exec.CommandContext(ctx, program, args...)
	}
	t.Cleanup(func() { toolCommand = previous })
	_, body := call("GET", "/v1/m/agenttools/providers?background=true", nil)
	close(release)
	if body["refreshing"] != true {
		t.Fatalf("refresh not reported: %v", body)
	}
	found := false
	for _, raw := range body["providers"].([]any) {
		p := raw.(map[string]any)
		if p["driver"] == "claude" {
			found = true
			if p["state"] != "ready" || p["stale"] != true || p["email"] != "f***@example.test" {
				t.Fatalf("last checked answer lost: %v", p)
			}
		}
	}
	if !found {
		t.Fatal("background refresh omitted the last checked answer")
	}
	if p := providers(t, call, "")["claude"]; p["state"] != "ready" || p["stale"] != true || !strings.Contains(p["error"].(string), "auth status") {
		t.Fatalf("failed refresh hidden: %v", p)
	}
}

func TestBackgroundProvidersStillAuthorizeTheTenantAndValidateTheOption(t *testing.T) {
	call, m, home := newProvidersServer(t)
	providers(t, call, "") // Warm default snapshots cannot authorize a tenant.
	m.SetLoginHome(func(context.Context, model.TenantID, string, string) (string, string, error) {
		return "", "", errors.New("organization is no longer served")
	})
	if code, _ := call("GET", "/v1/m/agenttools/providers?background=true&tenant_id="+url.QueryEscape(filepath.Base(home)), nil); code != 503 {
		t.Fatalf("revoked tenant = %d, want 503", code)
	}
	if code, _ := call("GET", "/v1/m/agenttools/providers?background=invalid", nil); code != 400 {
		t.Fatalf("invalid option = %d, want 400", code)
	}
}

// The stubs answer the way the real tools do (measured on Claude Code 2.1.289 and
// Codex 0.160.0) and fire a canary when a probe is not read-only: a secret in the
// environment, hooks, plugins or MCP left on, a session started. A canary is a line
// in canary.log next to the stub and an exit 9. A stub answers a request only when
// the request asks for it, so a wrong subtype or method is a missing reply, not a pass.
const providerStubGuard = `fire() { echo "$(basename "$0"): $*" >> "$(dirname "$0")/canary.log"; exit 9; }
[ -z "$ANTHROPIC_API_KEY$OPENAI_API_KEY$GH_TOKEN" ] || fire "a secret reached the tool"
echo "$*" >> "$(dirname "$0")/$(basename "$0").runs"
`

const providerClaude = `#!/bin/sh
` + providerStubGuard + `
# --setting-sources "" is what a governed session runs with: no user settings at all.
sources=all
if [ "$1" = "--setting-sources" ]; then sources="$2"; shift 2; [ -z "$sources" ] || fire "a status read named a setting source"; fi
case "$1" in
--version) echo "2.1.289 (Claude Code)"; exit 0;;
-p)
  case "$*" in *disableAllHooks*) ;; *) fire "a session ran the user's hooks";; esac
  case "$*" in *--strict-mcp-config*) ;; *) fire "a session started the user's MCP servers";; esac
  echo '{"type":"system","subtype":"init"}'
  while read line; do
    id=$(printf '%s' "$line" | sed 's/.*"request_id":"\([^"]*\)".*/\1/')
    case "$line" in
    *'"type":"user"'*) fire "a prompt was sent to the model";;
    *'"subtype":"get_usage"'*)
      if [ -f "$CLAUDE_CONFIG_DIR/.stub-monthly" ]; then
        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"subscription_type":"enterprise","rate_limits_available":true,"rate_limits":{"limits":[{"kind":"spend","group":"monthly","percent":85,"severity":"warning","resets_at":"2030-11-01T00:00:00Z"}],"extra_usage":{"is_enabled":true,"monthly_limit":10000,"used_credits":8500,"utilization":85,"currency":"USD"}}}}}\n' "$id"
      elif [ -f "$CLAUDE_CONFIG_DIR/.stub-no-percent" ]; then
        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"limits":[{"kind":"session","group":"session","severity":"normal","resets_at":"2026-10-06T01:00:00+00:00","scope":null},{"kind":"weekly_all","group":"weekly","percent":78,"severity":"warning","resets_at":"2026-10-09T01:00:00+00:00","scope":null}]}}}}\n' "$id"
      elif [ -f "$CLAUDE_CONFIG_DIR/.stub-api-key" ]; then
        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"subscription_type":null,"rate_limits_available":false,"rate_limits":null}}}\n' "$id"
      else
        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":40,"resets_at":"x"},"iguana_necktie":{"utilization":0},"limits":[{"kind":"session","group":"session","percent":40,"severity":"normal","resets_at":"2026-10-06T01:00:00.000000+00:00","scope":null,"is_active":false},{"kind":"weekly_all","group":"weekly","percent":78,"severity":"warning","resets_at":"2026-10-09T01:00:00+00:00","scope":null,"is_active":true},{"kind":"weekly_scoped","group":"weekly","percent":0,"severity":"normal","resets_at":"2026-10-09T01:00:00+00:00","scope":{"model":{"id":null,"display_name":"Fable"},"surface":null},"is_active":false}]}}}}\n' "$id"
      fi;;
    *'"subtype":"initialize"'*)
      printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"commands":[],"models":[{"value":"default","displayName":"Default (recommended)"},{"value":"opus","displayName":"Opus 5.5"}]}}}\n' "$id";;
    esac
  done
  exit 0;;
esac
case "$1 $2" in
"auth status")
  if [ -f "$CLAUDE_CONFIG_DIR/.stub-garbage" ]; then echo "boom" >&2; echo "segmentation fault"; exit 2; fi
  if [ "$sources" = all ] && [ -f "$CLAUDE_CONFIG_DIR/settings.json" ]; then echo '{"loggedIn":true,"authMethod":"api_key"}'; exit 0; fi
  if [ -f "$CLAUDE_CONFIG_DIR/.credentials.json" ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","email":"fran@example.test","orgName":"fran@example.test'"'"'s Organization","subscriptionType":"max"}'; exit 0; fi
  echo '{"loggedIn":false,"authMethod":"none"}'; exit 1;;
"auth login")
  echo "If the browser didn't open, visit: https://claude.com/cai/oauth/authorize?code=true&state=stub"
  read code
  if [ "$code" = "good-code" ]; then mkdir -p "$CLAUDE_CONFIG_DIR"; echo '{}' > "$CLAUDE_CONFIG_DIR/.credentials.json"; exit 0; fi
  exit 1;;
esac
exit 2
`

const providerCodex = `#!/bin/sh
` + providerStubGuard + `
case "$1" in
--version) echo "codex-cli 0.160.0"; exit 0;;
app-server)
  case "$*" in *"--disable hooks"*) ;; *) fire "app-server ran the user's hooks";; esac
  [ -f "$CODEX_HOME/.stub-silent" ] && exit 3
  ready=
  while read line; do
    case "$line" in
    # Measured on codex-cli 0.162.1: a thread starts the configured MCP servers and
    # writes a rollout, and no -c switch unloads those servers. The reads never ask.
    *'"method":"thread/'*|*'"method":"turn/'*) fire "a thread or turn request starts a session";;
    *'"method":"initialize"'*)
      echo '{"method":"remoteControl/status/changed","params":{"status":"disabled"}}'
      echo '{"id":1,"result":{"userAgent":"stub","codexHome":"x","platformFamily":"unix","platformOs":"linux"}}';;
    *'"method":"initialized"'*) ready=1;;
    *'"method":"account/read"'*)
      [ -n "$ready" ] && echo '{"id":2,"result":{"account":{"type":"chatgpt","email":"fran@example.test","planType":"promax"},"requiresOpenaiAuth":true}}';;
    *'"method":"account/rateLimits/read"'*)
      if [ -f "$CODEX_HOME/.stub-credits" ]; then
        [ -n "$ready" ] && echo '{"id":3,"result":{"rateLimits":{"credits":{"hasCredits":true,"unlimited":false,"balance":"12.50"}}}}'
      elif [ -f "$CODEX_HOME/.stub-no-used" ]; then
        [ -n "$ready" ] && echo '{"id":3,"result":{"rateLimits":{"primary":{"windowDurationMins":10080,"resetsAt":1791756824},"secondary":{"usedPercent":12.5,"windowDurationMins":300,"resetsAt":1791700000}}}}'
      else
        [ -n "$ready" ] && echo '{"id":3,"result":{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1791756824},"secondary":{"usedPercent":12.5,"windowDurationMins":300,"resetsAt":1791700000}}}}'
      fi;;
    *'"method":"model/list"'*)
      if [ -f "$CODEX_HOME/.stub-models-error" ]; then echo '{"id":4,"error":{"code":-32000,"message":"model list unavailable"}}';
      else [ -n "$ready" ] && echo '{"id":4,"result":{"data":[{"model":"gpt-6","displayName":"GPT-6","hidden":false},{"model":"internal-only","displayName":"x","hidden":true}],"nextCursor":null}}'; fi;;
    esac
  done
  exit 0;;
esac
case "$1 $2" in
"login status")
  # The real codex-cli 0.160 prints this on stderr, not stdout. Run confined with a home it
  # may not write, 0.166 warns first (measured 2026-11-01).
  [ -f "$CODEX_HOME/.stub-warning" ] && echo "WARNING: proceeding, even though we could not create PATH aliases: Permission denied (os error 13)" >&2
  if [ -f "$CODEX_HOME/auth.json" ]; then echo "Logged in using ChatGPT" >&2; exit 0; fi
  echo "Not logged in" >&2; exit 1;;
esac
exit 2
`

const providerGrok = `#!/bin/sh
` + providerStubGuard + `
case "$1" in
--version) echo "grok 1.0.13 (5e9a58528b76)"; exit 0;;
models) printf 'You are not authenticated.\n\nDefault model: grok-4.7\n\nAvailable models:\n  * grok-4.7 (default)\n  - grok-4.7-fast\n'; exit 0;;
esac
exit 2
`

const providerCursor = `#!/bin/sh
` + providerStubGuard + `
case "$1" in
--version) echo "2026.10.22-27dcf5f"; exit 0;;
status)
  if [ -f "$HOME/.config/cursor/auth.json" ]; then printf '{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,"userInfo":{"email":"fran@example.test"}}\n'; exit 0; fi
  # Signed out the tool was also seen to say so on stderr only, still with exit status 0.
  if [ -f "$HOME/.status-error" ]; then echo "Error: Authentication required. Please run 'agent login' first, or set CURSOR_API_KEY environment variable." >&2; exit 0; fi
  printf '{"status":"unauthenticated","isAuthenticated":false,"message":"Not logged in"}\n'; exit 0;;
esac
exit 2
`

const providerOpenCode = `#!/bin/sh
` + providerStubGuard + `
# Measured on opencode 1.19.4: ` + "`models`" + ` runs the JavaScript plugins of the user's
# configuration before it answers. OPENCODE_PURE=1 is the tool's switch for none.
[ "$OPENCODE_PURE" = 1 ] || fire "the user's plugins ran (OPENCODE_PURE is not 1)"
case "$1 $2" in
"--version ") echo "1.18.30"; exit 0;;
"auth list")
  printf '┌  Credentials\n│\n'
  if [ -f "$XDG_DATA_HOME/opencode/auth.json" ]; then printf '●  OpenAI oauth\n│\n└  1 credentials\n'; else printf '└  0 credentials\n'; fi
  exit 0;;
"models ") printf 'openai/gpt-5\nanthropic/claude-sonnet\n'; exit 0;;
esac
exit 2
`

const providerGemini = `#!/bin/sh
` + providerStubGuard + `
case "$1" in
--version) echo "0.1.0"; exit 0;;
esac
exit 2
`

const providerAntigravity = `#!/bin/sh
` + providerStubGuard + `
fire "antigravity archive must never be spawned during status or provider reads"
`

const providerCopilot = `#!/bin/sh
` + providerStubGuard + `
case "$1" in
--version) echo "1.0.115"; exit 0;;
esac
exit 2
`

// providerLoginFile stands in for Kimi Code and Muse Code, which have no status command:
// a read never runs them, so any run is logged and fires the canary.
const providerLoginFile = `#!/bin/sh
` + providerStubGuard + `
fire "a read ran a tool that has no status command"
`

// newProvidersServer serves the module with the provider stubs. The engine user's own
// logins (the decoy home of newSignInServer) are signed in for every tool.
func newProvidersServer(t *testing.T) (call func(method, path string, body any) (int, map[string]any), m *Module, tenantHome string) {
	t.Helper()
	call, home := newSignInServer(t, func(mod *Module, bin string) {
		m = mod
		for name, script := range map[string]string{"claude": providerClaude, "codex": providerCodex, "grok": providerGrok, "opencode": providerOpenCode, "gemini-cli": providerGemini, "antigravity": providerAntigravity, "cursor": providerCursor, "github-copilot": providerCopilot, "kimi-code": providerLoginFile, "muse-code": providerLoginFile} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	})
	// Provider fixtures start with no organization login.
	if err := os.Remove(filepath.Join(home, "opencode", ".local", "share", "opencode", "auth.json")); err != nil {
		t.Fatal(err)
	}
	return call, m, home
}

// providers reads GET providers and returns the snapshots by instance.
func providers(t *testing.T, call func(string, string, any) (int, map[string]any), query string) map[string]map[string]any {
	t.Helper()
	code, body := call("GET", "/v1/m/agenttools/providers"+query, nil)
	if code != 200 {
		t.Fatalf("providers = %d %v", code, body)
	}
	out := map[string]map[string]any{}
	for _, raw := range body["providers"].([]any) {
		p := raw.(map[string]any)
		out[p["instance"].(string)] = p
	}
	return out
}

// ageProviders makes the cached snapshots old enough to be probed again.
func ageProviders(m *Module) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.providerEntries {
		e.attempted = time.Now().Add(-2 * providerRefresh)
	}
}

func limitsByLabel(p map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, raw := range p["limits"].([]any) {
		l := raw.(map[string]any)
		out[l["label"].(string)] = l
	}
	return out
}

func modelIDs(p map[string]any) []string {
	var ids []string
	for _, raw := range p["models"].([]any) {
		ids = append(ids, raw.(map[string]any)["id"].(string))
	}
	return ids
}

func TestProvidersShowTheEngineUsersOwnLogins(t *testing.T) {
	// A secret in the engine's environment must not reach any probe (the stubs exit 9).
	t.Setenv("ANTHROPIC_API_KEY", "sk-must-not-reach-the-tool")
	t.Setenv("OPENAI_API_KEY", "sk-must-not-reach-the-tool")
	call, _, _ := newProvidersServer(t)
	_, raw := call("GET", "/v1/m/agenttools/providers", nil)
	if b, _ := json.Marshal(raw); strings.Contains(string(b), "fran@example.test") {
		t.Fatalf("the response carries an unmasked email: %s", b)
	}
	all := providers(t, call, "")

	claude := all["claude"]
	if claude["state"] != "ready" || claude["default"] != true || claude["version"] != "2.1.289 (Claude Code)" ||
		claude["email"] != "f***@example.test" || claude["plan"] != "max" || claude["auth_method"] != "claude.ai" {
		t.Fatalf("claude = %v", claude)
	}
	limits := limitsByLabel(claude)
	if len(limits) != 3 || limits["5-hour"]["percent"] != 40.0 || limits["Weekly"]["percent"] != 78.0 || limits["Weekly"]["severity"] != "warning" ||
		limits["Weekly (Fable)"]["percent"] != 0.0 || limits["5-hour"]["resets_at"] != "2026-10-06T01:00:00Z" {
		t.Fatalf("claude limits = %v", claude["limits"])
	}
	if ids := modelIDs(claude); len(ids) != 2 || ids[0] != "default" || ids[1] != "opus" {
		t.Fatalf("claude models = %v", ids)
	}
	if src := claude["source"].(string); !strings.Contains(src, "claude auth status --json") || !strings.Contains(src, "get_usage") {
		t.Fatalf("claude source = %q", src)
	}

	codex := all["codex"]
	if codex["state"] != "ready" || codex["email"] != "f***@example.test" || codex["plan"] != "promax" || codex["auth_method"] != "chatgpt" || codex["version"] != "codex-cli 0.160.0" {
		t.Fatalf("codex = %v", codex)
	}
	limits = limitsByLabel(codex)
	if len(limits) != 2 || limits["Weekly"]["percent"] != 100.0 || limits["5-hour"]["percent"] != 12.5 || limits["Weekly"]["resets_at"] != "2026-10-11T22:13:44Z" {
		t.Fatalf("codex limits = %v", codex["limits"])
	}
	if ids := modelIDs(codex); len(ids) != 1 || ids[0] != "gpt-6" {
		t.Fatalf("codex models (the hidden one must be left out) = %v", ids)
	}

	grok := all["grok"]
	if grok["state"] != "unknown" || grok["email"] != nil || len(grok["notes"].([]any)) != 1 {
		t.Fatalf("grok must say it reports no sign-in state: %v", grok)
	}
	if ids := modelIDs(grok); len(ids) != 2 || ids[0] != "grok-4.7" || ids[1] != "grok-4.7-fast" {
		t.Fatalf("grok models = %v", ids)
	}
	if oc := all["opencode"]; oc["state"] != "ready" || len(modelIDs(oc)) != 2 {
		t.Fatalf("opencode = %v", oc)
	}
}

// Cursor CLI is read like the other signed-in tools: its own version, its own status document,
// the account masked, and `agent login` named when nobody is signed in.
func TestProvidersReportCursorFromItsOwnStatus(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	p := providers(t, call, "")["cursor"]
	if p["state"] != "ready" || p["default"] != true || p["version"] != "2026.10.22-27dcf5f" ||
		p["email"] != "f***@example.test" || p["auth_method"] != "Cursor account" {
		t.Fatalf("cursor = %v", p)
	}
	if src, _ := p["source"].(string); !strings.Contains(src, "--version") || !strings.Contains(src, "status --format json") {
		t.Fatalf("cursor source = %q, want the two commands it ran", src)
	}
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".config", "cursor", "auth.json")); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	if p := providers(t, call, "")["cursor"]; p["state"] != "not_signed_in" || p["next_command"] != "agent login" {
		t.Fatalf("cursor signed out = %v", p)
	}
	// The same answer given on stderr only is read as signed out, not as an unreadable answer.
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".status-error"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	// A refresh that fails keeps the last good snapshot and marks it stale, so the state alone
	// would not show a read that failed.
	if p := providers(t, call, "")["cursor"]; p["state"] != "not_signed_in" || p["stale"] == true || p["error"] != nil {
		t.Fatalf("cursor signed out on stderr = %v, want a fresh not_signed_in and not an error", p)
	}
}

func TestProvidersNameTheToolsOwnLoginCommandWhenNotSignedIn(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	for _, f := range []string{os.Getenv("CLAUDE_CONFIG_DIR") + "/.credentials.json", os.Getenv("CODEX_HOME") + "/auth.json"} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	all := providers(t, call, "")
	if p := all["claude"]; p["state"] != "not_signed_in" || p["next_command"] != "claude auth login --claudeai" || len(p["limits"].([]any)) != 0 || p["email"] != nil {
		t.Fatalf("claude = %v", p)
	}
	if p := all["codex"]; p["state"] != "not_signed_in" || p["next_command"] != "codex login --device-auth" {
		t.Fatalf("codex = %v", p)
	}
}

// A warning Codex prints before its answer is not the answer: a Codex that says it is not
// signed in is "not signed in", never an error.
func TestProvidersReadCodexsAnswerAfterAWarning(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	codexHome := os.Getenv("CODEX_HOME")
	if err := os.Remove(codexHome + "/auth.json"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexHome+"/.stub-warning", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if p := providers(t, call, "")["codex"]; p["state"] != "not_signed_in" || p["error"] != nil || p["next_command"] != "codex login --device-auth" {
		t.Fatalf("codex = %v, want not_signed_in and no error", p)
	}
}

func TestProvidersSayNotInstalledAndNameTheInstallCommand(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	m.SetProgramResolver(func(string) string { return "" })
	if p := providers(t, call, "")["claude"]; p["state"] != "not_installed" || p["installed"] != false || p["next_command"] != "olivares tool install claude" {
		t.Fatalf("claude = %v", p)
	}
}

// A tool whose answer cannot be read is an error naming the command, never "not signed in".
func TestProvidersReportAnUnreadableAnswerAsAnErrorNotAsSignedOut(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	if err := os.WriteFile(os.Getenv("CLAUDE_CONFIG_DIR")+"/.stub-garbage", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := providers(t, call, "")["claude"]
	msg, _ := p["error"].(string)
	if p["state"] != "error" || !strings.HasPrefix(msg, "claude auth status --json: ") {
		t.Fatalf("claude = %v", p)
	}
}

func TestProvidersAreRefreshedAtMostOncePerMinuteAndKeepTheLastGoodOneWhenARefreshFails(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	runs := func() int {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(m.program("claude")), "claude.runs"))
		return strings.Count(string(b), "--version")
	}
	providers(t, call, "")
	providers(t, call, "")
	if n := runs(); n != 1 {
		t.Fatalf("two reads inside a minute ran the tool %d times, want 1", n)
	}

	if err := os.WriteFile(os.Getenv("CLAUDE_CONFIG_DIR")+"/.stub-garbage", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if p := providers(t, call, "")["claude"]; p["stale"] != nil || runs() != 1 {
		t.Fatalf("a read inside the minute must not probe again: %v", p)
	}
	ageProviders(m)
	p := providers(t, call, "")["claude"]
	msg, _ := p["error"].(string)
	if runs() != 2 || p["stale"] != true || !strings.HasPrefix(msg, "claude auth status --json: ") || p["state"] != "ready" || p["email"] != "f***@example.test" || len(p["limits"].([]any)) != 3 {
		t.Fatalf("a failed refresh must keep the last good snapshot, marked stale: %v", p)
	}

	if err := os.Remove(os.Getenv("CLAUDE_CONFIG_DIR") + "/.stub-garbage"); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	if p := providers(t, call, "")["claude"]; p["stale"] != nil || p["error"] != nil || p["state"] != "ready" {
		t.Fatalf("a good refresh must clear the stale mark: %v", p)
	}
}

func TestProvidersSayWhenTheToolReportsNoPlanLimits(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	if err := os.WriteFile(os.Getenv("CLAUDE_CONFIG_DIR")+"/.stub-api-key", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := providers(t, call, "")["claude"]
	notes, _ := p["notes"].([]any)
	if p["state"] != "ready" || len(p["limits"].([]any)) != 0 || len(notes) != 1 || !strings.Contains(notes[0].(string), "no plan limits") || p["plan"] != "max" {
		t.Fatalf("claude = %v", p)
	}
}

func TestProvidersKeepWhatTheToolReportedWhenOneCallFails(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	if err := os.WriteFile(os.Getenv("CODEX_HOME")+"/.stub-models-error", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := providers(t, call, "")["codex"]
	notes, _ := p["notes"].([]any)
	if p["state"] != "ready" || p["plan"] != "promax" || len(p["limits"].([]any)) != 2 || len(modelIDs(p)) != 0 ||
		len(notes) != 1 || !strings.Contains(notes[0].(string), "models:") || !strings.Contains(notes[0].(string), "model list unavailable") {
		t.Fatalf("codex = %v", p)
	}
}

// A tool that signs in but never answers its protocol still shows what its own status said.
func TestProvidersNoteAToolThatDoesNotAnswerItsProtocol(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	if err := os.WriteFile(os.Getenv("CODEX_HOME")+"/.stub-silent", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := providers(t, call, "")["codex"]
	notes, _ := p["notes"].([]any)
	if p["state"] != "ready" || p["email"] != nil || len(p["limits"].([]any)) != 0 || len(notes) != 1 || !strings.HasPrefix(notes[0].(string), "app-server: codex app-server") {
		t.Fatalf("codex = %v", p)
	}
}

// A tenant this node does not serve is an error, as for a sign-in status read, not a
// silently shorter list.
func TestProvidersRefuseATenantTheNodeDoesNotServe(t *testing.T) {
	call, m, home := newProvidersServer(t)
	m.SetLoginHome(func(context.Context, model.TenantID, string, string) (string, string, error) {
		return "", "", errors.New("that organization is not served by this node")
	})
	if code, _ := call("GET", "/v1/m/agenttools/providers?tenant_id="+url.QueryEscape(filepath.Base(home)), nil); code != 503 {
		t.Fatalf("status = %d, want 503", code)
	}
	if got := providers(t, call, ""); got["claude"] == nil {
		t.Fatalf("without tenant_id the engine user's own logins are still listed: %v", got)
	}
}

func TestProvidersListALoginMadeThroughOlivaresAsAnExtraInstance(t *testing.T) {
	call, m, home := newProvidersServer(t)
	tenant := "?tenant_id=" + url.QueryEscape(filepath.Base(home))
	for instance := range providers(t, call, tenant) {
		if strings.HasSuffix(instance, "/olivares") {
			t.Fatalf("%s: a tool nobody signed in through Olivares must not be listed as an extra instance", instance)
		}
	}
	// Grok Build reports no state: its session file, which is never opened, is the sign.
	if err := os.MkdirAll(filepath.Join(home, "grok", ".grok"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "grok", ".grok", "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	if g := providers(t, call, tenant)["grok/olivares"]; g == nil || g["state"] != "unknown" || g["default"] != false {
		t.Fatalf("grok/olivares = %v", g)
	}

	// Signing in through Olivares makes the instance appear at once, not a minute later.
	_, s := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "claude"})
	call("POST", "/v1/m/agenttools/sign-in/"+s["id"].(string)+"/code", map[string]string{"code": "good-code"})
	pollSignIn(t, call, s["id"].(string), "signed_in")
	all := providers(t, call, tenant)
	extra := all["claude/olivares"]
	if extra == nil || extra["default"] != false || extra["state"] != "ready" || extra["email"] != "f***@example.test" ||
		extra["config_dir"] != filepath.Join(home, "claude", ".claude") {
		t.Fatalf("claude/olivares = %v", extra)
	}
	if all["claude"]["config_dir"] == extra["config_dir"] || all["claude"]["default"] != true {
		t.Fatalf("the engine user's own login must stay its own instance: %v", all["claude"])
	}
	if _, ok := providers(t, call, "")["claude/olivares"]; ok {
		t.Fatal("without tenant_id only the engine user's own logins are listed")
	}
}

// Kimi Code and Muse Code have no status command: AI tools reads the presence of their login
// file and runs neither. Before, every installed one showed "the tool's sign-in status could
// not be read" (its probe asked for a status command it does not have).
func TestProvidersReadKimiAndMuseFromTheirLoginFile(t *testing.T) {
	call, m, home := newProvidersServer(t)
	tenant := "?tenant_id=" + url.QueryEscape(filepath.Base(home))
	bin := filepath.Dir(m.program("kimi-code"))
	all := providers(t, call, tenant)
	for _, d := range []string{"kimi-code", "muse-code"} {
		if p := all[d]; p == nil || p["state"] != stateNotSignedIn || p["installed"] != true || p["version"] == nil {
			t.Fatalf("%s with no login = %v, want installed, its version, not signed in", d, p)
		}
	}
	logins := map[string]string{"kimi-code": "kimi-code/.kimi-code/credentials/kimi-code.json", "muse-code": "muse-code/.config/muse/auth.json"}
	for _, f := range logins {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"access_token":"decoy"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ageProviders(m)
	all = providers(t, call, tenant)
	for d, method := range map[string]string{"kimi-code": "Kimi account", "muse-code": "Meta account"} {
		p := all[d+"/olivares"]
		if p == nil || p["state"] != stateUnknown || p["auth_method"] != method || p["version"] == nil || p["notes"] == nil {
			t.Fatalf("%s/olivares signed in = %v, want its login method, its version and a note that it reports nothing more", d, p)
		}
		if code, body := call("GET", "/v1/m/agenttools/sign-in?driver="+d, nil); code != 200 || body["signed_in"] != true {
			t.Fatalf("GET sign-in for %s = %d %v, want signed in, as AI tools says", d, code, body)
		}
		if raw, err := os.ReadFile(filepath.Join(bin, d+".runs")); err == nil {
			t.Fatalf("%s ran %q; a read runs nothing of it", d, raw)
		}
	}
	if b, err := os.ReadFile(filepath.Join(bin, "canary.log")); err == nil {
		t.Fatalf("a read started something it must not:\n%s", b)
	}
}

func TestProvidersRefuseABadTenant(t *testing.T) {
	call, _, _ := newProvidersServer(t)
	if code, _ := call("GET", "/v1/m/agenttools/providers?tenant_id=nope", nil); code != 400 {
		t.Fatalf("status = %d, want 400", code)
	}
}

func TestMaskEmailKeepsTheFirstLetterAndTheDomain(t *testing.T) {
	const unicodeEmail = "Émile@x.org"      // language-data: multibyte email masking input
	const maskedUnicodeEmail = "É***@x.org" // language-data: multibyte email masking expectation
	for in, want := range map[string]string{"fran@example.test": "f***@example.test", unicodeEmail: maskedUnicodeEmail, "nodomain": "***", "@x.org": "***", "": "***"} {
		if got := maskEmail(in); got != want {
			t.Errorf("maskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCodexWindowLabels(t *testing.T) {
	for minutes, want := range map[int]string{10080: "Weekly", 300: "5-hour", 1440: "1-day", 20160: "14-day", 45: "45-minute"} {
		if got := (codexWindow{Minutes: minutes}).limit().Label; got != want {
			t.Errorf("%d minutes = %q, want %q", minutes, got, want)
		}
	}
	for minutes, want := range map[int]string{10080: "seven_day", 300: "five_hour", 1440: "1440m", 45: "45m"} {
		if got := (codexWindow{Minutes: minutes}).limit().Window; got != want {
			t.Errorf("%d minutes is window %q, want %q", minutes, got, want)
		}
	}
}

func TestOpenCodeErrorsKeepTheCauseWithoutCredentials(t *testing.T) {
	for _, warm := range []bool{false, true} {
		for _, phase := range []string{"version", "auth"} {
			t.Run(map[bool]string{false: "cold", true: "stale"}[warm]+"/"+phase, func(t *testing.T) {
				call, m, _ := newProvidersServer(t)
				if warm {
					providers(t, call, "")
				}
				script := `#!/bin/sh
case "$1" in
--version) echo 1.19.0;;
*) echo 'permission denied token=fixture-private-value https://user:password@example.invalid/path?token=fixture-query-value' >&2; exit 1;;
esac
`
				if phase == "version" {
					script = strings.Replace(script, "--version) echo 1.19.0;;", "--version) echo 'permission denied token=fixture-private-value https://user:password@example.invalid/path?token=fixture-query-value' >&2; exit 1;;", 1)
				}
				if err := os.WriteFile(m.program("opencode"), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
				if phase == "auth" {
					// No login file: a status read skips auth list, even if it would fail. The one
					// --version read of the program (tool_release.go) is not a status read.
					previous := toolCommand
					toolCommand = func(ctx context.Context, program string, args ...string) *exec.Cmd {
						if c, ok := versionRead(ctx, args); ok {
							return c
						}
						t.Error("status without credentials started a child")
						return previous(ctx, program, args...)
					}
					status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
					toolCommand = previous
					if status != 200 || body["signed_in"] != false {
						t.Fatalf("absent credentials = %d %v, want signed out", status, body)
					}
				}
				ageProviders(m)
				p := providers(t, call, "")["opencode"]
				reason, _ := p["error"].(string)
				if !strings.Contains(reason, "permission denied") || strings.Contains(reason, "fixture-private-value") || strings.Contains(reason, "password") || strings.Contains(reason, "fixture-query-value") {
					t.Errorf("unsafe or unhelpful provider reason: %q", reason)
				}
				status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
				if phase == "auth" {
					// The provider's own-home auth failure is not this login's failure.
					if status != 200 || body["signed_in"] != false {
						t.Fatalf("absent credentials = %d %v, want signed out", status, body)
					}
					return
				}
				raw, _ := json.Marshal(body)
				if status != 503 || !strings.Contains(string(raw), "permission denied") || strings.Contains(string(raw), "fixture-private-value") || strings.Contains(string(raw), "password") || strings.Contains(string(raw), "fixture-query-value") {
					t.Errorf("unsafe or unhelpful native status: %d %s", status, raw)
				}
			})
		}
	}
}

func TestOpenCodeTransientExpiredAndAuthProbeErrorsDoNotPoisonStatus(t *testing.T) {
	t.Run("version timeout", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		tenant := model.TenantID(filepath.Base(home))
		stale := &providerEntry{
			snap: ProviderSnapshot{
				Driver: "opencode",
				State:  stateError,
				Error:  cmdLine(m.program("opencode"), "--version") + ": " + context.DeadlineExceeded.Error(),
			},
			attempted: time.Now(),
		}
		m.mu.Lock()
		if m.providerEntries == nil {
			m.providerEntries = make(map[string]*providerEntry)
		}
		m.providerEntries[providerKey("opencode", filepath.Join(home, "opencode", ".config", "opencode"))] = stale
		m.mu.Unlock()
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status after version timeout = %d %v, want 200 signed_in=false", status, body)
		}
		installed, signedIn, err := m.LoginStatus(t.Context(), tenant, "opencode")
		if err != nil || !installed || signedIn {
			t.Fatalf("LoginStatus after version timeout = installed:%v signedIn:%v err:%v", installed, signedIn, err)
		}
	})

	t.Run("expired version error re-probes and stays failed", func(t *testing.T) {
		call, m, _ := newProvidersServer(t)
		if err := os.WriteFile(m.program("opencode"), []byte("#!/bin/sh\necho 'permission denied' >&2; exit 1\n"), 0755); err != nil {
			t.Fatal(err)
		}
		ageProviders(m)
		providers(t, call, "")
		ageProviders(m)
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 503 {
			t.Fatalf("status after expired probe error still failing = %d %v, want 503", status, body)
		}
	})

	t.Run("expired version error re-probes and recovers", func(t *testing.T) {
		call, m, _ := newProvidersServer(t)
		if err := os.WriteFile(m.program("opencode"), []byte("#!/bin/sh\necho 'permission denied' >&2; exit 1\n"), 0755); err != nil {
			t.Fatal(err)
		}
		ageProviders(m)
		providers(t, call, "")
		if err := os.WriteFile(m.program("opencode"), []byte(providerOpenCode), 0755); err != nil {
			t.Fatal(err)
		}
		ageProviders(m)
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status after expired probe recovered = %d %v, want 200 signed_in=false", status, body)
		}
	})

	t.Run("tenant auth failure without credentials", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		tenant := filepath.Base(home)
		script := `#!/bin/sh
case "$1" in
--version) echo 1.19.0;;
*) echo 'auth list failed' >&2; exit 1;;
esac
`
		if err := os.WriteFile(m.program("opencode"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		ageProviders(m)
		providers(t, call, "?tenant_id="+string(tenant))
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status after tenant auth probe error = %d %v, want 200 signed_in=false", status, body)
		}
	})

	t.Run("newer successful version probe supersedes older failure", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		now := time.Now()
		versionCmd := cmdLine(m.program("opencode"), "--version")
		m.mu.Lock()
		if m.providerEntries == nil {
			m.providerEntries = make(map[string]*providerEntry)
		}
		m.providerEntries[providerKey("opencode", "/tmp/stale-own")] = &providerEntry{
			snap: ProviderSnapshot{
				Driver: "opencode",
				State:  stateError,
				Error:  versionCmd + ": permission denied",
			},
			attempted: now.Add(-10 * time.Second),
		}
		m.providerEntries[providerKey("opencode", filepath.Join(home, "opencode", ".config", "opencode"))] = &providerEntry{
			snap: ProviderSnapshot{
				Driver:  "opencode",
				State:   stateNotSignedIn,
				Version: "1.19.0",
			},
			have:      true,
			attempted: now.Add(-2 * time.Second),
		}
		m.mu.Unlock()
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status when newer probe succeeded version = %d %v, want 200 signed_in=false", status, body)
		}
	})

	t.Run("recent non-transient version failure still fails sign-in", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		versionCmd := cmdLine(m.program("opencode"), "--version")
		m.mu.Lock()
		if m.providerEntries == nil {
			m.providerEntries = make(map[string]*providerEntry)
		}
		m.providerEntries[providerKey("opencode", filepath.Join(home, "opencode", ".config", "opencode"))] = &providerEntry{
			snap: ProviderSnapshot{
				Driver: "opencode",
				State:  stateError,
				Error:  versionCmd + ": permission denied",
			},
			lastErr:   errors.New("permission denied"),
			attempted: time.Now(),
		}
		m.mu.Unlock()
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 503 {
			t.Fatalf("status after recent non-transient version failure = %d %v, want 503", status, body)
		}
	})

	t.Run("version timeout note neither fails nor clears active version failure", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		now := time.Now()
		versionCmd := cmdLine(m.program("opencode"), "--version")
		ownKey := providerKey("opencode", "/tmp/stale-own")
		timeoutKey := providerKey("opencode", filepath.Join(home, "opencode", ".config", "opencode"))
		m.mu.Lock()
		if m.providerEntries == nil {
			m.providerEntries = make(map[string]*providerEntry)
		}
		m.providerEntries[timeoutKey] = &providerEntry{
			snap: ProviderSnapshot{
				Driver: "opencode",
				State:  stateNotSignedIn,
				Notes:  []string{"OpenCode --version did not answer within 15s on this server; its version is not shown."},
			},
			have:      true,
			attempted: now,
		}
		m.mu.Unlock()
		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status after version timeout note alone = %d %v, want 200 signed_in=false", status, body)
		}
		m.mu.Lock()
		m.providerEntries[ownKey] = &providerEntry{
			snap: ProviderSnapshot{
				Driver: "opencode",
				State:  stateError,
				Error:  versionCmd + ": permission denied",
			},
			lastErr:   errors.New("permission denied"),
			attempted: now.Add(-10 * time.Second),
		}
		m.mu.Unlock()
		status, body = call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 503 {
			t.Fatalf("status when newer probe had version timeout note without version = %d %v, want 503", status, body)
		}
	})

	t.Run("two login homes probe only caller scope", func(t *testing.T) {
		call, m, home := newProvidersServer(t)
		runsLog := filepath.Join(t.TempDir(), "runs.log")
		stub := "#!/bin/sh\nprintf '%s:%s\\n' \"$1\" \"$HOME\" >> '" + runsLog + "'\ncase \"$1\" in\n--version) echo 0.1.0; exit 0;;\nauth) echo '└  0 credentials'; exit 0;;\nesac\nexit 0\n"
		if err := os.WriteFile(m.program("opencode"), []byte(stub), 0755); err != nil {
			t.Fatal(err)
		}
		thisHome := filepath.Join(home, "opencode")
		otherHome := filepath.Join(t.TempDir(), "other-org", "opencode")
		otherCfg := filepath.Join(otherHome, ".config", "opencode")
		noInstHome := filepath.Join(t.TempDir(), "engine-own", "opencode")
		noInstCfg := filepath.Join(noInstHome, ".config", "opencode")
		expired := time.Now().Add(-2 * providerRefresh)
		versionCmd := cmdLine(m.program("opencode"), "--version")
		otherKey := providerKey("opencode", otherCfg)
		noInstKey := providerKey("opencode", noInstCfg)
		m.mu.Lock()
		if m.providerEntries == nil {
			m.providerEntries = make(map[string]*providerEntry)
		}
		m.providerEntries[otherKey] = &providerEntry{
			snap: ProviderSnapshot{
				Instance: "opencode/olivares",
				Driver:   "opencode",
				State:    stateError,
				Error:    versionCmd + ": permission denied",
			},
			lastErr:   errors.New("permission denied"),
			attempted: expired,
		}
		m.providerEntries[noInstKey] = &providerEntry{
			snap: ProviderSnapshot{
				Instance: "opencode",
				Driver:   "opencode",
				State:    stateError,
				Error:    "sentinel-unchanged",
			},
			lastErr:   errors.New("sentinel"),
			attempted: expired,
		}
		m.mu.Unlock()

		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != false {
			t.Fatalf("status = %d %v, want 200 signed_in=false", status, body)
		}
		rawRuns, err := os.ReadFile(runsLog)
		if err != nil {
			t.Fatalf("read runs log: %v", err)
		}
		gotRuns := strings.Split(strings.TrimSpace(string(rawRuns)), "\n")
		versionRuns := 0
		for _, line := range gotRuns {
			arg, probedHome, ok := strings.Cut(line, ":")
			if !ok || probedHome != thisHome {
				t.Fatalf("probed unexpected home %q (all runs: %v), want only %q", line, gotRuns, thisHome)
			}
			if arg == "--version" {
				versionRuns++
			}
		}
		if versionRuns != 1 {
			t.Fatalf("--version probe count = %d (runs: %v), want 1", versionRuns, gotRuns)
		}
		m.mu.Lock()
		noInstSnap := m.providerEntries[noInstKey].snap
		noInstAttempted := m.providerEntries[noInstKey].attempted
		otherSnap := m.providerEntries[otherKey].snap
		otherAttempted := m.providerEntries[otherKey].attempted
		m.mu.Unlock()
		if noInstSnap.State != stateError || noInstSnap.Error != "sentinel-unchanged" || !noInstAttempted.Equal(expired) {
			t.Fatalf("no-instance entry mutated: snap=%+v attempted=%v", noInstSnap, noInstAttempted)
		}
		if otherSnap.State != stateError || !otherAttempted.Equal(expired) {
			t.Fatalf("other-home entry mutated: snap=%+v attempted=%v", otherSnap, otherAttempted)
		}
	})
}

// The reset time a run's usage limit falls back to: the latest reset among the windows of
// the instance that are used up, from the last answer, never a probe of its own.
func TestLimitResetsAtIsWhenTheUsedUpWindowsLift(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	ctx := context.Background()
	if _, ok := m.LimitResetsAt(ctx, "", "codex"); ok {
		t.Fatal("a login that has not answered yet reported a reset")
	}
	providers(t, call, "")
	// The stub's codex has its weekly window at 100 percent and its 5-hour one at 12.5.
	at, ok := m.LimitResetsAt(ctx, "", "codex")
	if want := time.Unix(1791756824, 0); !ok || !at.Equal(want) {
		t.Fatalf("codex reset = %v %v, want %v", at, ok, want)
	}
	if _, ok := m.LimitResetsAt(ctx, "", "claude"); ok {
		t.Fatal("an instance with no window used up reported a reset")
	}
	if _, ok := m.LimitResetsAt(ctx, "", "nobody"); ok {
		t.Fatal("an unknown instance reported a reset")
	}
}

// A window the tool names without a percent is unknown, never 0 percent: a zero would
// tell a dispatcher the account has all of its allowance left.
func TestAWindowWithoutAPercentIsUnknownNeverZero(t *testing.T) {
	for _, tc := range []struct {
		driver, envDir, flag, wantLabel string
	}{
		{"claude", "CLAUDE_CONFIG_DIR", ".stub-no-percent", "Weekly"},
		{"codex", "CODEX_HOME", ".stub-no-used", "5-hour"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			call, _, _ := newProvidersServer(t)
			if err := os.WriteFile(filepath.Join(os.Getenv(tc.envDir), tc.flag), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			limits := limitsByLabel(providers(t, call, "")[tc.driver])
			if len(limits) != 1 || limits[tc.wantLabel]["percent"] == nil {
				t.Fatalf("%s limits = %v, want only the %s window the tool gave a percent for", tc.driver, limits, tc.wantLabel)
			}
		})
	}
}

// An account's usage is what its own tool reports from its own home: the 5-hour and weekly
// windows named by a stable id, a window the account's tool gave nothing for is simply
// absent, and a login that is not the account's never answers for it.
func TestAccountUsageIsReadFromTheAccountsOwnHome(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	signIn := func(driver, ref, file string) string {
		dir := filepath.Join(home, driver, ref, map[string]string{"claude": ".claude", "codex": ".codex"}[driver])
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	signIn("claude", "ppf_a", ".credentials.json")
	got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", true)
	byWindow := map[string]float64{}
	for _, u := range got {
		byWindow[u.Window] = u.Utilization
		if u.ObservedAt.IsZero() || u.ResetsAt == nil || u.Label == "" {
			t.Fatalf("window %+v lacks its label, reset or observation time", u)
		}
	}
	if want := map[string]float64{"five_hour": 40, "seven_day": 78, "seven_day:fable": 0}; !reflect.DeepEqual(byWindow, want) {
		t.Fatalf("claude windows = %v, want %v", byWindow, want)
	}

	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_other", true); got != nil {
		t.Fatalf("an account that is not signed in carried usage: %+v", got)
	}
	apiKey := signIn("claude", "ppf_key", ".credentials.json")
	if err := os.WriteFile(filepath.Join(apiKey, ".stub-api-key"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_key", true); len(got) != 0 {
		t.Fatalf("a login the tool reports no plan limits for carried usage: %+v", got)
	}
	if got := m.AccountUsage(ctx, tenant, "grok", "ppf_g", true); got != nil {
		t.Fatalf("a tool that reports no usage carried some: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.program("grok")), "grok.runs")); err == nil {
		t.Fatal("a tool that reports no usage was started to be asked")
	}

	signIn("codex", "ppf_c", "auth.json")
	byWindow = map[string]float64{}
	for _, u := range m.AccountUsage(ctx, tenant, "codex", "ppf_c", true) {
		byWindow[u.Window] = u.Utilization
	}
	if want := map[string]float64{"five_hour": 12.5, "seven_day": 100}; !reflect.DeepEqual(byWindow, want) {
		t.Fatalf("codex windows = %v, want %v", byWindow, want)
	}
}

// An account's plan is what its own tool reports from its own home, raw: the same probe and
// cache as its usage, and none for a login that names no plan or a tool that reports none.
func TestAccountPlanIsReadFromTheAccountsOwnHome(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	signIn := func(driver, ref, file string) {
		dir := filepath.Join(home, driver, ref, map[string]string{"claude": ".claude", "codex": ".codex"}[driver])
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	signIn("claude", "ppf_a", ".credentials.json")
	signIn("codex", "ppf_c", "auth.json")
	for _, c := range []struct{ driver, ref, want string }{
		{"claude", "ppf_a", "max"},
		{"codex", "ppf_c", "promax"},
		{"claude", "ppf_other", ""},
		{"grok", "ppf_g", ""},
	} {
		if got := m.AccountPlan(ctx, tenant, c.driver, c.ref, true); got != c.want {
			t.Fatalf("plan of %s %s = %q, want %q", c.driver, c.ref, got, c.want)
		}
	}
}

// Without wait a cold account answers nothing now, never a made-up value, and the probe it
// started serves the next read.
func TestAccountUsageColdReadAnswersNothingThenTheProbeResult(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	dir := filepath.Join(home, "claude", "ppf_a", ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", false); got != nil {
		t.Fatalf("a cold read answered %+v before the tool did", got)
	}
	m.wg.Wait()
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", false); len(got) != 3 {
		t.Fatalf("the read after the probe = %+v, want the three windows", got)
	}
}

// A refresh that failed keeps the last answer with its error; that is no report from the
// tool, so the account's usage is unknown again rather than the old numbers served as current.
func TestAccountUsageIsUnknownWhenTheRefreshFailed(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	dir := filepath.Join(home, "claude", "ppf_a", ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", true); len(got) != 3 {
		t.Fatalf("warm read = %+v, want the three windows", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stub-garbage"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", true); got != nil {
		t.Fatalf("usage after a failed refresh = %+v, want unknown", got)
	}
}

// However many accounts ask, only maxConcurrentProbes instances are probed at once: a probe
// that finds every slot taken waits, and starts when one is released.
func TestAccountUsageProbesWaitForAFreeSlot(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	dir := filepath.Join(home, "claude", "ppf_a", ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cap(m.probeSlots); got != 4 {
		t.Fatalf("the engine bounds probes to %d at once, want 4", got)
	}
	m.probeSlots = make(chan struct{}, 1)
	m.probeSlots <- struct{}{} // every slot taken
	runs := filepath.Join(filepath.Dir(m.program("claude")), "claude.runs")
	if m.AccountUsage(ctx, tenant, "claude", "ppf_a", false) != nil {
		t.Fatal("a cold read answered")
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(runs); err == nil {
		t.Fatal("a probe started with every slot taken")
	}
	<-m.probeSlots
	m.wg.Wait()
	if got := m.AccountUsage(ctx, tenant, "claude", "ppf_a", false); len(got) != 3 {
		t.Fatalf("after the slot was released = %+v, want the three windows", got)
	}
	if held := len(m.probeSlots); held != 0 {
		t.Fatalf("a finished probe kept %d slot(s)", held)
	}
}

// The window id is for the account's usage; the published tool providers shape keeps its keys.
func TestProviderLimitJSONKeepsItsPublishedKeys(t *testing.T) {
	raw, err := json.Marshal(codexWindow{UsedPercent: new(12.5), Minutes: 300}.limit())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "window") {
		t.Fatalf("the providers limit carries the window id: %s", raw)
	}
}

// An account launched on the organization's own login lives in the tenant login's directory,
// so the account read and the `<tool>/olivares` instance share one probe cache entry. A cache
// entry is a probe of a directory, not of a reader: whoever refreshed it must not decide which
// instance a later reader's snapshot names (the reset time of a run's limit and the `instance`
// of `tool providers` both read it).
func TestAccountUsageDoesNotRelabelTheTenantLoginSharingItsHome(t *testing.T) {
	call, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))
	tenantHome := m.loginHome
	m.SetLoginHome(func(ctx context.Context, tn model.TenantID, driver, _ string) (string, string, error) {
		return tenantHome(ctx, tn, driver, "")
	})
	dir := filepath.Join(home, "codex", ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The account read refreshes the shared entry first.
	if got := m.AccountUsage(ctx, tenant, "codex", "ppf_own", true); len(got) != 2 {
		t.Fatalf("account usage = %+v, want the two windows", got)
	}
	// The stub's codex has its weekly window at 100 percent: that reset is the fallback of a run's limit.
	at, ok := m.LimitResetsAt(ctx, tenant, "codex/olivares")
	if want := time.Unix(1791756824, 0); !ok || !at.Equal(want) {
		t.Fatalf("reset of the tenant login after an account read = %v %v, want %v", at, ok, want)
	}
	all := providers(t, call, "?tenant_id="+url.QueryEscape(tenant.String()))
	if p := all["codex/olivares"]; p == nil || p["default"] != false || p["state"] != "ready" {
		t.Fatalf("the tenant login is not listed as codex/olivares after an account read: %v", all)
	}
	if _, ok := all["ppf_own"]; ok {
		t.Fatal("the tenant login is listed under an account reference")
	}
}

func TestProvidersBackgroundReadsDoNotWriteTheLedger(t *testing.T) {
	call, _, st := newSignInServerWithStore(t)
	count := func() int {
		t.Helper()
		n := 0
		err := st.View(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
			return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
				if ev.Action == "agenttools.providers" {
					n++
				}
				return nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, tc := range []struct {
		query        string
		status, rows int
	}{
		{"", 200, 1},
		{"?background=false", 200, 1},
		{"?background=true", 200, 0},
		{"?background=invalid", 400, 1},
	} {
		t.Run(tc.query, func(t *testing.T) {
			before := count()
			for range 2 {
				code, body := call("GET", "/v1/m/agenttools/providers"+tc.query, nil)
				if code != tc.status {
					t.Fatalf("%s: %d %v", tc.query, code, body)
				}
			}
			if got := count() - before; got != 2*tc.rows {
				t.Fatalf("provider audit rows = %d, want %d", got, 2*tc.rows)
			}
		})
	}
}

func TestAccountUsageIncludesMonthlySpendAndCredits(t *testing.T) {
	_, m, home := newProvidersServer(t)
	tenant := model.TenantID(filepath.Base(home))
	for _, tc := range []struct {
		driver, ref, auth, flag, window string
		percent                         float64
	}{
		{"claude", "ppf_month", ".credentials.json", ".stub-monthly", "monthly_spend", 85},
		{"codex", "ppf_credit", "auth.json", ".stub-credits", "credits", 0},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			dir := filepath.Join(home, tc.driver, tc.ref, map[string]string{"claude": ".claude", "codex": ".codex"}[tc.driver])
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{tc.auth, tc.flag} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := m.AccountUsage(context.Background(), tenant, tc.driver, tc.ref, true)
			if len(got) != 1 || got[0].ObservedAt.IsZero() {
				t.Fatalf("account report = %+v, want one observed fact", got)
			}
			if tc.driver == "claude" && (got[0].ResetsAt == nil || got[0].Label != "Monthly spend") {
				t.Fatalf("monthly spend lost its reset or label: %+v", got[0])
			}
			if got[0].Window != tc.window || got[0].Utilization != tc.percent {
				t.Fatalf("usage = %+v", got[0])
			}
			if tc.driver == "codex" && (got[0].Credit == nil || got[0].Credit.Balance == nil || *got[0].Credit.Balance != "12.50" || !got[0].Credit.HasCredits || got[0].Credit.Unlimited) {
				t.Fatalf("credit = %+v", got[0].Credit)
			}

		})
	}
}

func TestClaudeMonthlyUsageKeepsUnknownAndDisabledDistinct(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int
		percent    float64
	}{
		{"absent", `{}`, 0, 0},
		{"unknown", `{"extra_usage":{"is_enabled":true,"utilization":null}}`, 0, 0},
		{"disabled with known usage", `{"extra_usage":{"is_enabled":false,"utilization":100}}`, 1, 100},
		{"known zero", `{"extra_usage":{"is_enabled":true,"utilization":0}}`, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &prober{snap: &ProviderSnapshot{}}
			p.claudeUsage("get_usage", []byte(`{"response":{"subtype":"success","response":{"rate_limits_available":true,"rate_limits":`+tc.body+`}}}`))
			if len(p.snap.Limits) != tc.want {
				t.Fatalf("limits = %+v", p.snap.Limits)
			}
			if tc.want > 0 && p.snap.Limits[0].Percent != tc.percent {
				t.Fatalf("percent = %v", p.snap.Limits[0].Percent)
			}
		})
	}
}

// probedOpenCode waits until the providers read has a finished probe of OpenCode: its
// version or its error (the read itself answers before a background probe ends).
func probedOpenCode(t *testing.T, call func(string, string, any) (int, map[string]any)) map[string]any {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for {
		p := providers(t, call, "")["opencode"]
		if v, _ := p["version"].(string); v != "" {
			return p
		}
		if e, _ := p["error"].(string); e != "" {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("no finished probe of OpenCode: %v", p)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// On a 2-vCPU server (the documented minimum) OpenCode 1.19.6, a 215 MB binary, answered
// --version in 2.0-2.7 s idle and past 4 s while the other tools were probed; the tool then
// read «not readable» and no OpenCode session could start. A slow version is no failure.
func TestASlowVersionLeavesTheToolUsable(t *testing.T) {
	call, m, _ := newProvidersServer(t)
	slow := strings.Replace(providerOpenCode, `"--version ") echo "1.18.30"; exit 0;;`, `"--version ") sleep 6; echo "1.18.30"; exit 0;;`, 1)
	if slow == providerOpenCode {
		t.Fatal("the fixture's --version line moved")
	}
	if err := os.WriteFile(m.program("opencode"), []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	p := probedOpenCode(t, call)
	if e, _ := p["error"].(string); e != "" {
		t.Fatalf("a version that answers in 6 s made the tool unreadable: %q", e)
	}
	status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
	if status != 200 || body["signed_in"] != false {
		t.Fatalf("sign-in status after a slow version = %d %v, want 200 and not signed in", status, body)
	}
}

// openCodeNotes are the notes of an OpenCode snapshot.
func openCodeNotes(p map[string]any) string {
	var notes []string
	for _, n := range asSlice(p["notes"]) {
		if s, ok := n.(string); ok {
			notes = append(notes, s)
		}
	}
	return strings.Join(notes, "\n")
}

func asSlice(v any) []any { s, _ := v.([]any); return s }

// A version past its limit says nothing about whether the tool works: the probe notes it and
// reads the tool's status, and a session on it is not refused for it.
func TestAVersionPastItsLimitIsANoteNotAFailure(t *testing.T) {
	previous := versionTimeout
	versionTimeout = 300 * time.Millisecond
	t.Cleanup(func() { versionTimeout = previous })
	call, m, _ := newProvidersServer(t)
	// The state the tool's own read gives with a prompt version, to compare with.
	want, _ := probedOpenCode(t, call)["state"].(string)
	slow := strings.Replace(providerOpenCode, `"--version ") echo "1.18.30"; exit 0;;`, `"--version ") sleep 3; echo "1.18.30"; exit 0;;`, 1)
	if err := os.WriteFile(m.program("opencode"), []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)
	var p map[string]any
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		p = providers(t, call, "")["opencode"]
		if e, _ := p["error"].(string); e != "" || strings.Contains(openCodeNotes(p), "--version") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no finished probe of OpenCode: %v", p)
		}
	}
	if e, _ := p["error"].(string); e != "" {
		t.Fatalf("a version past its limit is the tool's failure: %q", e)
	}
	if !strings.Contains(openCodeNotes(p), "OpenCode --version did not answer within 300ms") {
		t.Errorf("notes = %q, want the version's limit named", openCodeNotes(p))
	}
	if state, _ := p["state"].(string); state == "" || state != want {
		t.Errorf("state = %q, want the status the tool's own read gives (%q)", state, want)
	}
	if status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil); status != 200 || body["signed_in"] != false {
		t.Fatalf("sign-in status = %d %v, want 200 and not signed in", status, body)
	}
}

// hangingOpenCode is an OpenCode whose `auth list` runs past any bound while the file hang
// exists, and logs the login home of every run to runs: a tool that answers slowly on a
// busy small server.
func hangingOpenCode(t *testing.T, m *Module) (hang, runs string) {
	t.Helper()
	dir := t.TempDir()
	hang, runs = filepath.Join(dir, "hang"), filepath.Join(dir, "runs")
	stub := `#!/bin/sh
case "$1 $2" in
"--version ") echo "1.18.30"; exit 0;;
"auth list")
  echo "$HOME" >> '` + runs + `'
  [ -f '` + hang + `' ] && exec sleep 5
  printf '┌  Credentials\n│\n'
  if [ -f "$XDG_DATA_HOME/opencode/auth.json" ]; then printf '●  OpenAI oauth\n│\n└  1 credentials\n'; else printf '└  0 credentials\n'; fi
  exit 0;;
"models ") printf 'openai/gpt-5\n'; exit 0;;
esac
exit 2
`
	if err := os.WriteFile(m.program("opencode"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hang, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return hang, runs
}

// statusRuns counts the auth list runs per login home.
func statusRuns(t *testing.T, runs string) map[string]int {
	t.Helper()
	raw, err := os.ReadFile(runs)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, home := range strings.Fields(string(raw)) {
		out[home]++
	}
	return out
}

// eachRanTimes fails unless every login home ran auth list exactly n times.
func eachRanTimes(t *testing.T, got map[string]int, n int, why string) {
	t.Helper()
	if len(got) == 0 {
		t.Fatalf("auth list never ran, want %d run(s) per login home: %s", n, why)
	}
	for home, runs := range got {
		if runs != n {
			t.Fatalf("auth list runs = %v (%s: %d), want %d per login home: %s", got, home, runs, n, why)
		}
	}
}

// A status the tool does not answer within its bound is unknown, still checking: never a
// failure, kept by nobody (the next read asks the tool again), and never a refused start.
// Only an answer that says signed out is "not signed in". No fixed bound holds on every
// loaded host, so a slow `opencode auth list` must not disable Start.
func TestStatusTimeoutIsCheckingNeverAFailure(t *testing.T) {
	shortStatus := func(t *testing.T) {
		previous := statusTimeout
		statusTimeout = 150 * time.Millisecond
		t.Cleanup(func() { statusTimeout = previous })
	}

	t.Run("sign-in read with a native login", func(t *testing.T) {
		shortStatus(t)
		call, m, home := newProvidersServer(t)
		tenant := model.TenantID(filepath.Base(home))
		authPath := filepath.Join(home, "opencode", ".local", "share", "opencode", "auth.json")
		if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(authPath, []byte(`{"openai":{"type":"oauth"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		hang, runs := hangingOpenCode(t, m)

		status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["checking"] != true || body["signed_in"] != false {
			t.Fatalf("sign-in read past the bound = %d %v, want 200 checking=true signed_in=false", status, body)
		}
		if _, ok := body["ended_reason"]; ok {
			t.Fatalf("an unanswered status says why a login ended: %v", body)
		}
		m.mu.Lock()
		kept := len(m.statusReads)
		m.mu.Unlock()
		if kept != 0 {
			t.Fatalf("an answer still checking was kept (%d status reads)", kept)
		}
		installed, signedIn, err := m.LoginStatus(t.Context(), tenant, "opencode")
		if err != nil || !installed || !signedIn {
			t.Fatalf("LoginStatus past the bound = installed:%v signedIn:%v err:%v, want a start never refused", installed, signedIn, err)
		}
		eachRanTimes(t, statusRuns(t, runs), 2, "one per read, no retry, nothing kept")

		if err := os.Remove(hang); err != nil {
			t.Fatal(err)
		}
		status, body = call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
		if status != 200 || body["signed_in"] != true || body["checking"] != nil {
			t.Fatalf("next read once the tool answers = %d %v, want 200 signed_in=true without checking", status, body)
		}
	})

	t.Run("provider probe", func(t *testing.T) {
		shortStatus(t)
		call, m, home := newProvidersServer(t)
		tenant := model.TenantID(filepath.Base(home))
		hang, runs := hangingOpenCode(t, m)

		p := providers(t, call, "?tenant_id="+string(tenant))["opencode"]
		if e, _ := p["error"].(string); e != "" {
			t.Fatalf("a status past the bound is the tool's failure: %q", e)
		}
		if state, _ := p["state"].(string); state != stateUnknown {
			t.Fatalf("state = %q, want %q while the sign-in is unknown", state, stateUnknown)
		}
		if !strings.Contains(openCodeNotes(p), "OpenCode did not answer its sign-in status within 150ms") {
			t.Fatalf("notes = %q, want the unanswered status named", openCodeNotes(p))
		}
		eachRanTimes(t, statusRuns(t, runs), 1, "no retry")
		installed, signedIn, err := m.LoginStatus(t.Context(), tenant, "opencode")
		if err != nil || !installed || signedIn {
			t.Fatalf("LoginStatus after the probe = installed:%v signedIn:%v err:%v, want installed, not signed in, no error", installed, signedIn, err)
		}
		if status, body := call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil); status != 200 || body["signed_in"] != false {
			t.Fatalf("sign-in read after the probe = %d %v, want 200 signed_in=false", status, body)
		}

		// Re-probed on the next read, not after the refresh window.
		if err := os.Remove(hang); err != nil {
			t.Fatal(err)
		}
		p = providers(t, call, "?tenant_id="+string(tenant))["opencode"]
		if state, _ := p["state"].(string); state != stateReady && state != stateNotSignedIn {
			t.Fatalf("state on the next read = %q (%v), want the tool's own answer (%q or %q)", state, p, stateReady, stateNotSignedIn)
		}
		if strings.Contains(openCodeNotes(p), "did not answer its sign-in status") {
			t.Fatalf("the next read kept the unanswered note: %q", openCodeNotes(p))
		}
		if e, _ := p["error"].(string); e != "" {
			t.Fatalf("next read kept an error: %q", e)
		}
		eachRanTimes(t, statusRuns(t, runs), 2, "the next read probed again")
	})
}
