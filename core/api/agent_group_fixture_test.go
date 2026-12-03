// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// seedAgentGroup stores an active agent group in tenant (workspace "" is tenant-wide)
// and returns its id. It stands in for POST /v1/agent-groups, which is Business: the
// tests of what every edition keeps (reading, deleting a group, taking an agent out of
// it, workspace contents) start from a stored group.
func seedAgentGroup(t *testing.T, h *harness, tenant model.TenantID, name, slug, workspace string) string {
	t.Helper()
	ctx := context.Background()
	var id model.ID
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		g, err := sc.AgentGroups().Create(ctx, model.AgentGroup{
			WorkspaceID: model.ID(workspace), Name: name, Slug: slug, Status: model.StatusActive,
		})
		id = g.ID
		return err
	}); err != nil {
		t.Fatalf("seed agent group %s: %v", slug, err)
	}
	return id.String()
}

// seedAgentGroupMember stores agent in group. It stands in for
// PUT /v1/agent-groups/{id}/members/{agentID}, which is Business.
func seedAgentGroupMember(t *testing.T, h *harness, tenant model.TenantID, group, agent string) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.AgentGroupMembers().Create(ctx, model.AgentGroupMember{GroupID: model.ID(group), AgentID: model.ID(agent)})
		return err
	}); err != nil {
		t.Fatalf("seed agent %s in group %s: %v", agent, group, err)
	}
}
