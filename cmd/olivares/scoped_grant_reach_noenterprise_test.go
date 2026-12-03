// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

// withheldScopeTreeReach is the part of moduleScopeTreeReach a Community build does not
// reach, and why. Work items, their decisions and leases (EDITIONS K2) and messaging and
// protocol bindings (EDITIONS K3) are part of Olivares AI Engineer. Their entity routes,
// which resolve the stored workspace before the outer check, are in the licensed build
// only. The Community sessions module mounts the same methods, paths and permissions as
// collection routes that answer 403 edition_required to every caller
// (modules/sessions/workitems_noenterprise.go workRoutes,
// modules/sessions/channels_noenterprise.go communicationRoutes and
// protocolBindingRoutes). A workspace-scoped grant reaches none of them, and nothing is
// hidden from a workspace-scoped operator, because the routes serve nobody below Engineer.
// Work-item reads follow the same rule (EDITIONS K2): the
// Community build refuses every work-item verb, reads included, and keeps the stored
// rows (modules/sessions/workitems_noenterprise.go), so sessions:work:read,
// sessions:lease:read and sessions:decision:read are outside its bound as well.
// Source scoping (EDITIONS P6, Engineer) is not in a Community build at all: its namespace
// mounts no route and answers with the edition refusal, so the entity routes of its
// assignments, workspace connectors and access requests are outside the bound too.
// The skills catalog (EDITIONS R8, Engineer) is withheld whole in the same way, so the entity
// route of its assignment is outside the bound.
// The licensed build keeps the whole bound (scoped_grant_reach_licensed_test.go).
var withheldScopeTreeReach = []string{
	// EDITIONS K3: channels, the inbox, handoffs, decision requests, protocol bindings.
	"sessions:channel:admin",
	"sessions:channel:read",
	"sessions:decision-request:write",
	"sessions:delivery:read",
	"sessions:delivery:write",
	"sessions:handoff-response:write",
	"sessions:message-send:write",
	"sessions:message:read",
	"sessions:protocol-binding:admin",
	"sessions:protocol-binding:read",
	"sessions:protocol-binding:write",
	// EDITIONS K2: work items, their decisions and leases.
	"sessions:decision:admin",
	"sessions:decision:read",
	"sessions:lease:admin",
	"sessions:lease:read",
	"sessions:lease:write",
	"sessions:work:admin",
	"sessions:work:read",
	"sessions:work:write",
	// EDITIONS R8: the skills catalog, withheld whole.
	"skills:assignment:write",
	// EDITIONS P6: source scoping, withheld whole.
	"sourcescope:assignment:read",
	"sourcescope:assignment:write",
	"sourcescope:posture:admin",
	"sourcescope:workspace_connector:read",
	"sourcescope:workspace_connector:write",
}
