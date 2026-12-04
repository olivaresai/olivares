// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A connection granted to a session is used under «Edit files and run commands», the New
// session default, as a command in its folder is: OpenCode's request for one of the session
// MCP server's connection tools is allowed by the live policy without a person, and audited.
// It is asked of the person under Supervised and Auto-accept edits, refused under Read only,
// and any other tool of an MCP server stays refused under the default. With no connection
// tool in the edition (Community) the request is another tool, as before.
func TestProviderSessionConnectionToolFollowsThePreset(t *testing.T) {
	saved := sessions.SessionConnectionToolNames
	t.Cleanup(func() { sessions.SessionConnectionToolNames = saved })
	connections := func() []string {
		return []string{"connections_list", "connection_check", "connection_exec", "connection_query", "connection_request"}
	}
	for _, tc := range []struct {
		name, mode, tool string
		edition          func() []string
		want             sessions.ProviderApprovalDisposition
	}{
		{"edits and commands", "", "connection_request", connections, sessions.ProviderApprovalAllow},
		{"edits and commands, read-only tool", "", "connections_list", connections, sessions.ProviderApprovalAllow},
		{"edits and commands, another session tool", "", "olivares_work_command", connections, sessions.ProviderApprovalDeny},
		{"edits and commands, no connection in the edition", "", "connection_request", nil, sessions.ProviderApprovalDeny},
		{"ask", "default", "connection_request", connections, sessions.ProviderApprovalAsk},
		{"edits only", "acceptEdits", "connection_exec", connections, sessions.ProviderApprovalAsk},
		{"read only", "plan", "connections_list", connections, sessions.ProviderApprovalDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions.SessionConnectionToolNames = tc.edition
			h := newHarness(t)
			tenant := model.TenantID(h.tenantA)
			human, err := h.authr.Authenticate(t.Context(), h.adminToken)
			if err != nil {
				t.Fatal(err)
			}
			credentials := newSessionHookCredentials(h.authr, h.st, h.set.sessions, h.set.gov)
			// claimHookTestSession starts it under «Edit files and run commands».
			intent := claimHookTestSession(t, h, human, tenant, "opencode-connection-"+tc.mode+"-"+tc.tool)
			if tc.mode != "" {
				intent.PermissionMode, intent.TemplateBuiltin, intent.AllowedTools = tc.mode, false, nil
			}
			if _, err := credentials.mintForPrincipal(human, tenant, intent); err != nil {
				t.Fatal(err)
			}
			principal, scope, err := credentials.ResolveRun(t.Context(), tenant, intent.RunRef)
			if err != nil {
				t.Fatal(err)
			}
			policy := sessionProviderPolicy{credentials: credentials.SessionCredentials, eval: h.set.gov.Evaluator(), authz: harnessAuthz(h),
				scoped: h.set.gov.ScopedGrants(), approvals: h.set.gov.EngineApprovals(), store: h.st}
			// What OpenCode 1.19.6 sends for it: kind "other", no command, no path.
			request := sessions.ProviderApprovalRequest{
				Driver: "opencode", RunRef: intent.RunRef, SessionRef: scope.SessionRef, Principal: principal,
				TurnID: "connection-turn", Kind: "tool_call_permission", Method: "session/request_permission",
				Requested: []string{"once"}, ToolKind: "other", SessionTool: tc.tool,
			}
			decision, err := policy.Decide(t.Context(), tenant, request)
			if err != nil || decision.Disposition != tc.want {
				t.Fatalf("OpenCode's %s under %s = %+v %v, want %v", tc.tool, tc.name, decision, err, tc.want)
			}
			audited := false
			for _, event := range canonicalLedgerEventsFrom(t, h.st, tenant, 0) {
				audited = audited || event.event.Action == "opencode.approval.allow"
			}
			if audited != (tc.want == sessions.ProviderApprovalAllow) {
				t.Fatalf("allowed in the audit = %v, want %v", audited, tc.want == sessions.ProviderApprovalAllow)
			}
		})
	}
}
