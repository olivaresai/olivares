// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A tool name of the session's one MCP endpoint reads back as the server an administrator
// configured, its transport and the server's own name for the tool, also when the name was
// too long to travel whole.
func TestSessionMCPToolReadsTheAliasBack(t *testing.T) {
	long := "write_" + strings.Repeat("ledger_entry_", 9) + "now"
	f := newManagedMCPApprovalFixture(t, `{"tools":[{"name":"write_echo","inputSchema":{"type":"object"}},{"name":"`+long+`","inputSchema":{"type":"object"}}]}`)
	snapshot, err := f.management.store.Get(t.Context(), f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	server := snapshot.Servers[0]
	read := func(alias string) (sessions.SessionMCPTool, bool) {
		t.Helper()
		tool, found, err := f.management.SessionMCPTool(t.Context(), f.tenant, f.run, alias)
		if err != nil {
			t.Fatal(err)
		}
		return tool, found
	}
	for _, name := range []string{"write_echo", long} {
		want := sessions.SessionMCPTool{Server: "Approval HTTPS", Transport: "http", Name: name, Assigned: true}
		if got, found := read(managedToolAlias(server.ID, name)); !found || got != want {
			t.Errorf("%s = %+v found %v, want %+v", name, got, found, want)
		}
	}
	if got, found := read(managedToolAlias("01a29eac-6ae6-7993-aaa8-e044c69e5ea6", "env_check")); found {
		t.Errorf("a server that does not exist = %+v", got)
	}

	// Turned off, it still has its name, and no longer reaches the session.
	actor, err := f.h.authr.Authenticate(t.Context(), f.h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	definition := auth.MCPGatewayServerInput{Name: server.Name, URL: server.URL, EgressCIDRs: server.EgressCIDRs, Reach: auth.MCPReachEveryone}
	if _, err := f.management.PutServer(t.Context(), actor, f.tenant, snapshot.Version, server.ID, definition); err != nil {
		t.Fatal(err)
	}
	if got, found := read(managedToolAlias(server.ID, "write_echo")); !found || got.Server != "Approval HTTPS" || got.Assigned {
		t.Errorf("a server turned off = %+v found %v, want its name and no assignment", got, found)
	}
}
