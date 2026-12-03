// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// dev row 7.5b: a session of Claude Code, Codex or Gemini CLI on the tool's own
// sign-in is held to its vendor's hosts (driverfacts SessionHosts), public names only,
// beside what the launch adds; Grok Build and Antigravity, whose hosts are not known, and
// a Claude Code Remote Control child, driven through the vendor's relay, are held to no
// host: the organization's network from a namespace of their own, never this
// server's own loopback, with the hook relay as their control. A record-bound launch is
// held to its record, as before.
func TestOwnLoginSessionsAreHeldToTheirVendorHosts(t *testing.T) {
	m := New(WithConfinement([]string{"/engine-data"}, true))
	want := map[string][]string{
		providerDriverClaude: {"https://api.anthropic.com", "https://claude.ai", "https://platform.claude.com"},
		providerDriverCodex:  {"https://chatgpt.com", "https://auth.openai.com", "https://api.openai.com"},
		providerDriverGemini: {"https://cloudcode-pa.googleapis.com", "https://oauth2.googleapis.com", "https://generativelanguage.googleapis.com"},
	}
	for driver, hosts := range want {
		facts, _ := driverfacts.Lookup(driver)
		if !slices.Equal(facts.SessionHosts, hosts) {
			t.Fatalf("%s lists %v, want %v", driver, facts.SessionHosts, hosts)
		}
		p := CreateRunParams{WorkspaceDir: "/work", Transport: TransportStreamJSON, ProviderHome: &ProviderHomeSnapshot{Driver: driver, AuthSource: AuthSourceAccountHome}}
		spec := m.childSpec(p, childDecision{gateEnv: []EnvVar{{Name: "OLIVARES_HOOK_PEP_URL", Value: "http://127.0.0.1:8447/"}}})
		got := spec.NetworkPolicy
		if got == nil {
			t.Fatalf("%s on its own sign-in keeps this server's network", driver)
		}
		if !slices.Equal(got.Providers, hosts[:1]) || !slices.Equal(got.PublicProviders, hosts[1:]) || !got.PublicOnly {
			t.Fatalf("%s: providers %v listed %v public-only %v, want %v", driver, got.Providers, got.PublicProviders, got.PublicOnly, hosts)
		}
		if !slices.Equal(got.Controls, []string{"http://127.0.0.1:8447/"}) {
			t.Fatalf("%s: the hook relay is missing: %v", driver, got.Controls)
		}
		if got.CredentialSHA256 != ([32]byte{}) {
			t.Fatalf("%s: an own sign-in has no key to pin", driver)
		}
		// The launch adds to its own copy, never to the table every launch reads.
		got.Providers = append(got.Providers, "https://added.example")
		if again, _ := driverfacts.Lookup(driver); !slices.Equal(again.SessionHosts, hosts) {
			t.Fatalf("%s: a launch wrote the vendor table: %v", driver, again.SessionHosts)
		}
		// The helper's policy travels in argv: the hosts are there, nothing secret.
		if raw, err := json.Marshal(spec.NetworkPolicy); err != nil || len(raw) == 0 {
			t.Fatalf("%s: policy JSON %s (%v)", driver, raw, err)
		}
	}
	for _, tc := range []struct {
		name string
		p    CreateRunParams
	}{
		{"Grok Build", CreateRunParams{WorkspaceDir: "/work", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverGrok, AuthSource: AuthSourceAccountHome}}},
		{"Antigravity", CreateRunParams{WorkspaceDir: "/work", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverAntigravity, AuthSource: AuthSourceAccountHome}}},
		{"Claude Code Remote Control", CreateRunParams{WorkspaceDir: "/work", Transport: TransportRemoteControl, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude, AuthSource: AuthSourceAccountHome}}},
	} {
		spec := m.childSpec(tc.p, childDecision{gateEnv: []EnvVar{{Name: "OLIVARES_HOOK_PEP_URL", Value: "http://127.0.0.1:8447/"}}})
		got := spec.NetworkPolicy
		if got == nil {
			t.Fatalf("%s keeps this server's network (no boundary): its loopback, metadata and sockets", tc.name)
		}
		if !got.Open || got.PublicOnly || len(got.Providers)+len(got.PublicProviders)+len(got.Tunnels) != 0 || got.CredentialSHA256 != ([32]byte{}) {
			t.Fatalf("%s: %+v, want a policy held to no host", tc.name, got)
		}
		if !slices.Equal(got.Controls, []string{"http://127.0.0.1:8447/"}) {
			t.Fatalf("%s: the hook relay is missing: %v", tc.name, got.Controls)
		}
	}
	bound := m.childSpec(CreateRunParams{WorkspaceDir: "/work", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude, AuthSource: AuthSourceManagedInjection}},
		childDecision{cred: Credential{bound: BoundProvider{Kind: ProviderKindAnthropic, Endpoint: "https://selected.example/v1"}}})
	if bound.NetworkPolicy == nil || !slices.Equal(bound.NetworkPolicy.Providers, []string{"https://selected.example/v1"}) || bound.NetworkPolicy.PublicOnly {
		t.Fatalf("a record-bound launch is held to its record: %+v", bound.NetworkPolicy)
	}
}

// dev row 7.5a: a session's facts say which network its launch has, as the launch
// decides it: "limited" for every native launch, which has a namespace of its own (held to
// its record, its vendor's hosts, or to no host), "server" for a container held to no
// host (its runtime's network), and nothing where the engine cannot say (no profile, a
// record gone, a session on another node).
func TestRunFactsSayWhichNetworkTheLaunchHas(t *testing.T) {
	look := factLookups{
		profiles: map[string]ProviderProfile{
			"claude-own":   {Driver: providerDriverClaude},
			"grok-own":     {Driver: providerDriverGrok},
			"codex-key":    {Driver: providerDriverCodex, ProviderRecordRef: "rec-openai"},
			"claude-gone":  {Driver: providerDriverClaude, ProviderRecordRef: "rec-gone"},
			"opencode-own": {Driver: providerDriverOpenCode},
		},
		records: map[string]ProviderRecord{"rec-openai": {Kind: ProviderKindOpenAI, BaseURL: "https://api.openai.com/v1"}},
	}
	for _, tc := range []struct {
		name, profile, transport, runOn, modelRef, want string
		isolation                                       Isolation
	}{
		{"Claude Code on its own sign-in", "claude-own", string(TransportStreamJSON), "", "", runNetworkLimited, ""},
		{"Grok Build on its own sign-in", "grok-own", string(TransportStreamJSON), "", "", runNetworkLimited, ""},
		{"Claude Code Remote Control", "claude-own", string(TransportRemoteControl), "", "", runNetworkLimited, ""},
		{"Codex on a key", "codex-key", string(TransportStreamJSON), "", "", runNetworkLimited, ""},
		{"a record that is gone", "claude-gone", string(TransportStreamJSON), "", "", "", ""},
		{"OpenCode on its own sign-in, its model named", "opencode-own", string(TransportStreamJSON), "", "opencode/big-pickle", runNetworkLimited, ""},
		// The launch named no model and OpenCode took the account's configured one
		// (TestOpenCodeOwnLoginWithNoModelIsHeldToTheConfiguredModel): held to its hosts.
		{"OpenCode on its own sign-in, its configured model", "opencode-own", string(TransportStreamJSON), "", "", runNetworkLimited, ""},
		{"no profile", "", string(TransportStreamJSON), "", "", "", ""},
		{"another node", "claude-own", string(TransportStreamJSON), "node-2", "", "", ""},
		// A container held to no host keeps its runtime's own network (childNetworkPolicy).
		{"Grok Build in a container", "grok-own", string(TransportStreamJSON), "", "", runNetworkServer, IsolationContainer},
		{"Codex on a key in a container", "codex-key", string(TransportStreamJSON), "", "", runNetworkLimited, IsolationContainer},
	} {
		rec := model.Record{colRunProfileID: tc.profile, colTransport: tc.transport, colRunOn: tc.runOn, colRunModelRef: tc.modelRef}
		if tc.isolation != "" {
			rec[colIsolation] = string(tc.isolation)
		}
		if got := factReaches(rec, look).Network; got != tc.want {
			t.Errorf("%s: network %q, want %q", tc.name, got, tc.want)
		}
	}
}
