// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import "testing"

func TestExecContext_EntersTheDomainOnlyFromTheEngineDomain(t *testing.T) {
	for _, tc := range []struct {
		current, want string
		ok            bool
	}{
		// The appliance's engine: only the type changes; user, role and level stay.
		{"system_u:system_r:olivares_t:s0", "system_u:system_r:olivares_gitpub_t:s0", true},
		{"system_u:system_r:olivares_t:s0\x00", "system_u:system_r:olivares_gitpub_t:s0", true},
		{"system_u:system_r:olivares_t:s0-s0:c0.c1023\n", "system_u:system_r:olivares_gitpub_t:s0-s0:c0.c1023", true},
		// Any other host or domain starts the command unchanged: no Olivares policy, nothing to enter.
		{"unconfined_u:unconfined_r:unconfined_t:s0-s0:c0.c1023", "", false},
		{"system_u:system_r:unconfined_service_t:s0", "", false},
		{"system_u:system_r:olivares_tool_t:s0", "", false},
		{"kernel", "", false},
		{"", "", false},
	} {
		got, ok := execContext(tc.current, "olivares_gitpub_t")
		if got != tc.want || ok != tc.ok {
			t.Errorf("execContext(%q) = %q, %v; want %q, %v", tc.current, got, ok, tc.want, tc.ok)
		}
	}
}

// The engine names its own domain for its exec of systemd-run (the session's scope): the exec keeps the engine's
// context. An engine command, where an MCP stdio server runs, names nothing.
func TestExecContext_TheEngineNamesItsOwnDomainForSystemdRun(t *testing.T) {
	if got, ok := execContext("system_u:system_r:olivares_t:s0", EngineDomain); !ok || got != "system_u:system_r:olivares_t:s0" {
		t.Fatalf("execContext(engine, engine) = %q, %v", got, ok)
	}
	for _, current := range []string{"system_u:system_r:olivares_engine_cmd_t:s0", "system_u:system_r:olivares_tool_t:s0"} {
		if got, ok := execContext(current, EngineDomain); ok {
			t.Errorf("execContext(%q, engine) = %q: only the engine names a domain", current, got)
		}
	}
}

// A person's terminal shell and a model server the engine runs each name a domain of their own for the helper's exec of
// them; the helper names no other.
func TestPolicy_TheHelperNamesOnlyTheTerminalAndModelServerDomains(t *testing.T) {
	for _, domain := range []string{TerminalDomain, ModelServerDomain} {
		if err := (Policy{ExecDomain: domain}).validate(); err != nil {
			t.Fatalf("the domain %s is refused: %v", domain, err)
		}
	}
	for _, domain := range []string{"olivares_t", "olivares_tool_t", "olivares_cmd_t", GitPublishDomain, "unconfined_t", "olivares_terminal_t:s0", "olivares_engine_cmd_t"} {
		if err := (Policy{ExecDomain: domain}).validate(); err == nil {
			t.Errorf("the helper may name %q for its exec", domain)
		}
	}
	got, ok := execContext("system_u:system_r:olivares_t:s0", TerminalDomain)
	if !ok || got != "system_u:system_r:olivares_terminal_t:s0" {
		t.Fatalf("execContext(engine, terminal) = %q, %v", got, ok)
	}
}
