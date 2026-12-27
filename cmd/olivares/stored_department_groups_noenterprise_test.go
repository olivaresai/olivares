//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// What an organization assigned to a department or to a group under Olivares AI Business keeps
// reaching its people in the Community build, those included who are in the department only
// because a group of theirs is filed in it. What it forbids or governs reaches their API tokens
// too; what it gives them does not, for a token is in no group.
func TestAStoredDepartmentAssignmentReachesThePeopleOfItsGroups(t *testing.T) {
	eng := bootWalkEngine(t)
	ctx := context.Background()
	const faye, owen = "faye@conservas.test", "owen@conservas.test"
	_, tenant, ids := walkSetupOrg(t, eng, map[string]string{faye: "editor", owen: "editor"})
	fayeID, err := model.ParseID(ids[faye])
	if err != nil {
		t.Fatal(err)
	}

	var finance model.ID
	mutate := func(fn func(store.Scope) error) error { return eng.store.Mutate(ctx, tenant, fn) }
	if err := mutate(func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		finance = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	group := authtest.Group(t, eng.store, tenant, "Controllers", "", fayeID).Group.ID
	authtest.Edit(t, eng.store, group, func(g *model.UserGroup) { g.WorkspaceID = finance })
	if err := auth.RestrictingWrite(ctx, eng.authr, tenant, []model.ID{fayeID}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if err != nil {
			return err
		}
		for _, b := range []struct{ source, ref, tree, scope, effect string }{
			{schemasourcescope.SourceTool, "claude", schemasourcescope.ScopeWorkspace, "finance", schemasourcescope.EffectAllow},
			{schemasourcescope.SourceTool, "codex", schemasourcescope.ScopeWorkspace, "finance", schemasourcescope.EffectForbid},
			{schemasourcescope.SourceTool, "opencode", schemasourcescope.ScopeUserGroup, group.String(), schemasourcescope.EffectAllow},
			{schemasourcescope.SourceTool, "grok", schemasourcescope.ScopeUserGroup, group.String(), schemasourcescope.EffectForbid},
			{schemasourcescope.SourceApprovalPolicy, "pol-two-approvers", schemasourcescope.ScopeWorkspace, "finance", schemasourcescope.EffectAllow},
			{schemasourcescope.SourceDLPRuleset, "dlp-strict", schemasourcescope.ScopeUserGroup, group.String(), schemasourcescope.EffectAllow},
		} {
			rec := model.Record{
				schemasourcescope.ColSourceType: b.source, schemasourcescope.ColSourceRef: b.ref,
				schemasourcescope.ColScopeTree: b.tree, schemasourcescope.ColScopeRef: b.scope, schemasourcescope.ColEffect: b.effect,
				schemasourcescope.ColEnabled: true, schemasourcescope.ColCreatedBy: "user:" + ids[owen],
			}
			if b.tree == schemasourcescope.ScopeWorkspace {
				rec[schemasourcescope.ColWorkspaceID] = finance.String()
			}
			if _, err := repo.Create(ctx, rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Each person asks with their session and with an API token exchanged from it.
	credentials := map[string]auth.Principal{}
	for name, email := range map[string]string{"Faye": faye, "Owen": owen} {
		session, _, err := eng.authr.Login(ctx, email, walkPassword, "fixture")
		if err != nil {
			t.Fatalf("login %s: %v", email, err)
		}
		for who, credential := range map[string]string{name: session, name + "'s token": authtest.Exchange(t, eng.authr, session, "write")} {
			if credentials[who], err = eng.authr.Authenticate(ctx, credential); err != nil {
				t.Fatal(err)
			}
		}
	}

	access := storedProfileAccess{data: api.NewModuleData(eng.store)}
	for _, c := range []struct {
		who    string
		tools  map[string]bool
		govern bool
	}{
		{"Faye", map[string]bool{"claude": true, "codex": false, "opencode": true, "grok": false}, true},
		{"Faye's token", map[string]bool{"claude": false, "codex": false, "opencode": false, "grok": false}, true},
		{"Owen", map[string]bool{"claude": false, "codex": true, "opencode": false, "grok": true}, false},
		{"Owen's token", map[string]bool{"claude": false, "codex": true, "opencode": false, "grok": true}, false},
	} {
		p := credentials[c.who]
		for tool, want := range c.tools {
			if got, err := access.MayUse(ctx, tenant, p, "", tool); err != nil || got != want {
				t.Errorf("%s may use %s = %t, %v; want %t", c.who, tool, got, err, want)
			}
		}
		for _, source := range []string{schemasourcescope.SourceApprovalPolicy, schemasourcescope.SourceDLPRuleset} {
			if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
				rows, _, err := departmentPolicyAssignments(ctx, sc, source)
				if err != nil {
					return err
				}
				got := departmentPolicyReaches(ctx, sc, rows, p.UserID.String(), p, true)
				if errors.Is(got, auth.ErrStoredRestriction) != c.govern {
					t.Errorf("%s decides under a stored %s = %v; want refused=%t", c.who, source, got, c.govern)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
}
