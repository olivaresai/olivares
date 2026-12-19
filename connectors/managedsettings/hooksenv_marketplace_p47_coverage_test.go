// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDenyClosedAndEnvFlagHelpersP47(t *testing.T) {
	wrapped := DenyClosed("/usr/local/bin/pep-hook")
	if wrapped != "/usr/local/bin/pep-hook || exit 2" {
		t.Fatalf("DenyClosed = %q", wrapped)
	}
	base, ok := CutDenyClosed(wrapped)
	if !ok || base != "/usr/local/bin/pep-hook" {
		t.Fatalf("CutDenyClosed(wrapped) = (%q, %v), want (/usr/local/bin/pep-hook, true)", base, ok)
	}
	if raw, ok := CutDenyClosed("/usr/local/bin/pep-hook"); ok || raw != "/usr/local/bin/pep-hook" {
		t.Fatalf("CutDenyClosed(unwrapped) = (%q, %v), want unchanged false", raw, ok)
	}

	for _, off := range []string{"", " ", "0", "false", "FALSE", "no", "off"} {
		if envValueOn(off) {
			t.Errorf("envValueOn(%q) = true, want false", off)
		}
	}
	for _, on := range []string{"1", "true", "yes", "enabled"} {
		if !envValueOn(on) {
			t.Errorf("envValueOn(%q) = false, want true", on)
		}
	}

	if envHasTelemetry(nil) || envHasTelemetry(map[string]string{EnvEnableTelemetry: "0"}) {
		t.Fatal("envHasTelemetry should be false when unset or 0")
	}
	if !envHasTelemetry(map[string]string{EnvEnableTelemetry: "1"}) {
		t.Fatal("envHasTelemetry should be true when set to 1")
	}

	if hasPreToolUseHook(nil) {
		t.Fatal("hasPreToolUseHook(nil) should be false")
	}
	if hasPreToolUseHook(map[string][]HookMatcher{hookEventPreToolUse: {{Hooks: []HookCommand{{Type: hookTypeCommand, Command: "   "}}}}}) {
		t.Fatal("hasPreToolUseHook with blank command should be false")
	}
	if !hasPreToolUseHook(map[string][]HookMatcher{hookEventPreToolUse: {{Hooks: []HookCommand{{Type: hookTypeCommand, Command: "/bin/pep"}}}}}) {
		t.Fatal("hasPreToolUseHook with non-empty command should be true")
	}

	keys := sortedKeys(map[string]string{"Z": "1", "A": "2", "M": "3"})
	if strings.Join(keys, ",") != "A,M,Z" {
		t.Fatalf("sortedKeys = %v, want [A M Z]", keys)
	}
	events := sortedHookEvents(map[string][]HookMatcher{"PreToolUse": nil, "MessageDisplay": nil, "PostToolUse": nil})
	if strings.Join(events, ",") != "MessageDisplay,PostToolUse,PreToolUse" {
		t.Fatalf("sortedHookEvents = %v", events)
	}
}

func TestValidateEnvAndValidateHooksP47(t *testing.T) {
	if issues := validateEnv(nil); len(issues) != 0 {
		t.Fatalf("validateEnv(nil) = %v, want empty", issues)
	}
	if issues := validateEnv(map[string]string{EnvEnableTelemetry: "1", EnvOTLPProtocol: "grpc"}); len(issues) != 0 {
		t.Fatalf("validateEnv(clean) = %v, want empty", issues)
	}
	envIssues := validateEnv(map[string]string{EnvOTLPHeaders: "Authorization=Bearer example"})
	if len(envIssues) != 1 || !strings.Contains(envIssues[0], EnvOTLPHeaders) {
		t.Fatalf("validateEnv(OTLP headers) = %v, want 1 issue naming %s", envIssues, EnvOTLPHeaders)
	}

	if issues := validateHooks(nil); len(issues) != 0 {
		t.Fatalf("validateHooks(nil) = %v, want empty", issues)
	}

	// Valid command and prompt hooks pass cleanly.
	validHooks := map[string][]HookMatcher{
		hookEventPreToolUse: {
			{Matcher: "Bash", Hooks: []HookCommand{{Type: hookTypeCommand, Command: "/bin/pep", Timeout: 5}}},
		},
		hookEventPostToolUse: {
			{Hooks: []HookCommand{{Type: hookTypePrompt, Prompt: "Check output safety", ContinueOnBlock: true, Timeout: 10}}},
		},
	}
	if issues := validateHooks(validHooks); len(issues) != 0 {
		t.Fatalf("validateHooks(valid) = %v, want empty", issues)
	}

	// Invalid hooks trigger each validation branch.
	badHooks := map[string][]HookMatcher{
		hookEventMessageDisplay: {
			{Matcher: "Bash", Hooks: nil},
		},
		hookEventPreToolUse: {
			{Hooks: []HookCommand{
				{Type: hookTypeCommand, Command: "", ContinueOnBlock: true, Timeout: -1},
				{Type: hookTypePrompt, Prompt: "   "},
				{Type: "webhook", Command: "/bin/x"},
			}},
		},
	}
	hookIssues := validateHooks(badHooks)
	joined := strings.Join(hookIssues, "\n")
	for _, want := range []string{
		"MessageDisplay does not support matchers",
		"has no command entries",
		"has an empty command",
		"continueOnBlock is a prompt-hook config field",
		"timeout must be >= 0",
		"has an empty prompt",
		"is not supported",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("validateHooks issues missing %q; got:\n%s", want, joined)
		}
	}
}

func TestMarketplaceHelpersAndLiveParsingP47(t *testing.T) {
	ghWithRef := Marketplace{Source: MarketplaceSourceGitHub, Repo: "acme/plugins", Ref: "v1.2"}
	ghNoRef := Marketplace{Source: MarketplaceSourceGitHub, Repo: "acme/core"}
	urlEntry := Marketplace{Source: MarketplaceSourceURL, URL: "https://plugins.example.com/index.json"}
	hostEntry := Marketplace{Source: MarketplaceSourceHostPattern, HostPattern: `^plugins\.example\.com$`}
	pathEntry := Marketplace{Source: MarketplaceSourcePathPattern, PathPattern: `^/opt/plugins/`}
	otherEntry := Marketplace{Source: "custom"}

	if got := describeMarketplace(ghWithRef); got != "github:acme/plugins@v1.2" {
		t.Fatalf("describeMarketplace(ghWithRef) = %q", got)
	}
	if got := describeMarketplace(ghNoRef); got != "github:acme/core" {
		t.Fatalf("describeMarketplace(ghNoRef) = %q", got)
	}
	if got := describeMarketplace(urlEntry); got != "url:https://plugins.example.com/index.json" {
		t.Fatalf("describeMarketplace(urlEntry) = %q", got)
	}
	if got := describeMarketplace(hostEntry); got != `hostPattern:^plugins\.example\.com$` {
		t.Fatalf("describeMarketplace(hostEntry) = %q", got)
	}
	if got := describeMarketplace(pathEntry); got != `pathPattern:^/opt/plugins/` {
		t.Fatalf("describeMarketplace(pathEntry) = %q", got)
	}
	if got := describeMarketplace(otherEntry); got != "source:custom" {
		t.Fatalf("describeMarketplace(otherEntry) = %q", got)
	}

	missing := missingMarketplaceEntries([]Marketplace{urlEntry, ghWithRef, ghNoRef}, []Marketplace{ghNoRef})
	if len(missing) != 2 || missing[0].Source != MarketplaceSourceGitHub || missing[1].Source != MarketplaceSourceURL {
		t.Fatalf("missingMarketplaceEntries = %+v, want [ghWithRef, urlEntry] sorted", missing)
	}

	if got := string(marketplacesToRaw(nil)); got != "[]" {
		t.Fatalf("marketplacesToRaw(nil) = %q, want []", got)
	}
	rawPopulated := marketplacesToRaw([]Marketplace{ghNoRef})
	if !rawPresent(rawPopulated) {
		t.Fatalf("rawPresent(%s) = false, want true", string(rawPopulated))
	}
	if rawPresent(nil) || rawPresent(json.RawMessage("   ")) || rawPresent(json.RawMessage("null")) {
		t.Fatal("rawPresent should be false for nil/blank/null")
	}

	if entries, present := liveMarketplaces(nil); present || entries != nil {
		t.Fatalf("liveMarketplaces(nil) = (%v, %v), want (nil, false)", entries, present)
	}
	if entries, present := liveMarketplaces(json.RawMessage("true")); present || entries != nil {
		t.Fatalf("liveMarketplaces(bool) = (%v, %v), want (nil, false)", entries, present)
	}
	if entries, present := liveMarketplaces(json.RawMessage("[]")); !present || entries == nil || len(entries) != 0 {
		t.Fatalf("liveMarketplaces([]) = (%v, %v), want (non-nil empty slice, true)", entries, present)
	}
	if entries, present := liveMarketplaces(rawPopulated); !present || len(entries) != 1 || entries[0].Repo != "acme/core" {
		t.Fatalf("liveMarketplaces(populated) = (%+v, %v)", entries, present)
	}
}
