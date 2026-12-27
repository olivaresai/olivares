// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "testing"

// TestIsOrganizationWideRead pins the reads of the whole organization a workspace-confined
// principal must be forbidden. It must cover EVERY route that exposes the access graph — the
// core /v1/access-edges, the access-map module's graph/drift/attack-path reads, and the authz
// reverse query — every route of the audit record, and the list of the organization's API
// tokens, so the scoped-engine forbid closes the disclosure everywhere.
func TestIsOrganizationWideRead(t *testing.T) {
	forbidden := []Permission{
		"accessgraph:read",     // core GET /v1/access-edges
		"accessmap:graph:read", // access-map /graph, /neighbors, /attack-paths/*
		"accessmap:drift:read", // access-map /drift
		"authz:read",           // Who-can-access reverse query
		"audit:read",           // core GET /v1/audit and its routes, /v1/security/posture
		"token:read",           // core GET /v1/tokens
	}
	for _, p := range forbidden {
		if !IsOrganizationWideRead(p) {
			t.Errorf("%q must be a read of the whole organization (a confined operator could read other departments via its route)", p)
		}
	}
	// Any other perm must NOT be swept in (that would over-deny confined operators).
	for _, p := range []Permission{"agent:read", "tenant:read", "adoption:developer:read", "security:observed:read", "governance:policy:admin"} {
		if IsOrganizationWideRead(p) {
			t.Errorf("%q must NOT be a read of the whole organization (over-denial of a confined operator)", p)
		}
	}
}
