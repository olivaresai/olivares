// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package scopetreetest

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func p47AssertName(t *testing.T, tree Tree, id model.ID, want string) {
	t.Helper()
	if got := tree.Name(id); got != want {
		t.Fatalf("tree.Name(%q) = %q, want %q", id, got, want)
	}
}

func TestOpenSeedsAllNamedFixturesAndUnknownFallbackP47(t *testing.T) {
	st, tenant, tree := Open(t, nil)
	if st == nil {
		t.Fatal("Open returned nil store")
	}
	if tenant == "" {
		t.Fatal("Open returned empty tenant ID")
	}

	p47AssertName(t, tree, tree.WorkspaceA.ID, "ws-a")
	p47AssertName(t, tree, tree.WorkspaceB.ID, "ws-b")
	p47AssertName(t, tree, tree.GroupDefault.ID, "grp-default")
	p47AssertName(t, tree, tree.GroupA.ID, "grp-a")
	p47AssertName(t, tree, tree.GroupB.ID, "grp-b")
	p47AssertName(t, tree, tree.GroupLost.ID, "grp-lost")
	p47AssertName(t, tree, tree.AgentA.ID, "agent-a")
	p47AssertName(t, tree, tree.AgentDefault.ID, "agent-default")
	p47AssertName(t, tree, tree.AgentLost.ID, "agent-lost")
	p47AssertName(t, tree, tree.SessionA.ID, "sess-a")
	p47AssertName(t, tree, tree.SessionDefault.ID, "sess-default")
	p47AssertName(t, tree, tree.SessionLost.ID, "sess-lost")
	p47AssertName(t, tree, tree.FolderRoot.ID, "folder-root")
	p47AssertName(t, tree, tree.FolderMid.ID, "folder-mid")
	p47AssertName(t, tree, tree.FolderLeaf.ID, "folder-leaf")
	p47AssertName(t, tree, tree.MissingWorkspace, "missing-workspace")
	p47AssertName(t, tree, tree.MissingGroup, "missing-group")
	p47AssertName(t, tree, tree.MissingAgent, "missing-agent")
	p47AssertName(t, tree, tree.MissingFolder, "missing-folder")

	if got := tree.Name(model.NewID()); got != "?" {
		t.Fatalf("tree.Name(unseeded) = %q, want %q", got, "?")
	}
	if got := (Tree{}).Name(model.NewID()); got != "?" {
		t.Fatalf("zero Tree.Name(...) = %q, want %q", got, "?")
	}
}

func TestOpenFixtureRelationshipsAndDanglingReferencesP47(t *testing.T) {
	_, _, tree := Open(t, nil)

	if tree.GroupDefault.WorkspaceID != "" {
		t.Fatalf("GroupDefault.WorkspaceID = %q, want empty", tree.GroupDefault.WorkspaceID)
	}
	if tree.GroupA.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("GroupA.WorkspaceID = %q, want %q", tree.GroupA.WorkspaceID, tree.WorkspaceA.ID)
	}
	if tree.GroupB.WorkspaceID != tree.WorkspaceB.ID {
		t.Fatalf("GroupB.WorkspaceID = %q, want %q", tree.GroupB.WorkspaceID, tree.WorkspaceB.ID)
	}
	if tree.GroupLost.WorkspaceID != tree.MissingWorkspace {
		t.Fatalf("GroupLost.WorkspaceID = %q, want %q", tree.GroupLost.WorkspaceID, tree.MissingWorkspace)
	}

	if tree.AgentA.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("AgentA.WorkspaceID = %q, want %q", tree.AgentA.WorkspaceID, tree.WorkspaceA.ID)
	}
	if tree.AgentDefault.WorkspaceID != "" {
		t.Fatalf("AgentDefault.WorkspaceID = %q, want empty", tree.AgentDefault.WorkspaceID)
	}
	if tree.AgentLost.WorkspaceID != tree.MissingWorkspace {
		t.Fatalf("AgentLost.WorkspaceID = %q, want %q", tree.AgentLost.WorkspaceID, tree.MissingWorkspace)
	}

	if tree.SessionA.AgentID != tree.AgentA.ID || tree.SessionA.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("SessionA = (%q, %q), want (%q, %q)", tree.SessionA.AgentID, tree.SessionA.WorkspaceID, tree.AgentA.ID, tree.WorkspaceA.ID)
	}
	if tree.SessionDefault.AgentID != tree.AgentDefault.ID || tree.SessionDefault.WorkspaceID != "" {
		t.Fatalf("SessionDefault = (%q, %q), want (%q, empty)", tree.SessionDefault.AgentID, tree.SessionDefault.WorkspaceID, tree.AgentDefault.ID)
	}
	if tree.SessionLost.AgentID != tree.MissingAgent || tree.SessionLost.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("SessionLost = (%q, %q), want (%q, %q)", tree.SessionLost.AgentID, tree.SessionLost.WorkspaceID, tree.MissingAgent, tree.WorkspaceA.ID)
	}
}

func TestOpenFolderHierarchyAndWorkspacesP47(t *testing.T) {
	_, _, tree := Open(t, nil)

	if tree.FolderRoot.ParentID != "" {
		t.Fatalf("FolderRoot.ParentID = %q, want empty", tree.FolderRoot.ParentID)
	}
	if tree.FolderRoot.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("FolderRoot.WorkspaceID = %q, want %q", tree.FolderRoot.WorkspaceID, tree.WorkspaceA.ID)
	}
	if tree.FolderMid.ParentID != tree.FolderRoot.ID {
		t.Fatalf("FolderMid.ParentID = %q, want %q", tree.FolderMid.ParentID, tree.FolderRoot.ID)
	}
	if tree.FolderMid.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("FolderMid.WorkspaceID = %q, want %q", tree.FolderMid.WorkspaceID, tree.WorkspaceA.ID)
	}
	if tree.FolderLeaf.ParentID != tree.FolderMid.ID {
		t.Fatalf("FolderLeaf.ParentID = %q, want %q", tree.FolderLeaf.ParentID, tree.FolderMid.ID)
	}
	if tree.FolderLeaf.WorkspaceID != tree.WorkspaceB.ID {
		t.Fatalf("FolderLeaf.WorkspaceID = %q, want %q", tree.FolderLeaf.WorkspaceID, tree.WorkspaceB.ID)
	}
}

func TestOpenPersistsGroupMembershipsInStoreP47(t *testing.T) {
	st, tenant, tree := Open(t, nil)
	ctx := context.Background()

	var members []model.AgentGroupMember
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		var err error
		members, _, err = sc.AgentGroupMembers().List(ctx, model.Query{Limit: 100})
		return err
	}); err != nil {
		t.Fatalf("list group members: %v", err)
	}

	if len(members) != 6 {
		t.Fatalf("len(members) = %d, want 6", len(members))
	}

	type edge struct{ group, agent model.ID }
	got := make(map[edge]bool, len(members))
	for _, m := range members {
		got[edge{m.GroupID, m.AgentID}] = true
	}

	want := []edge{
		{tree.GroupA.ID, tree.AgentA.ID},
		{tree.GroupB.ID, tree.AgentA.ID},
		{tree.GroupLost.ID, tree.AgentA.ID},
		{tree.MissingGroup, tree.AgentA.ID},
		{tree.GroupDefault.ID, tree.AgentDefault.ID},
		{tree.GroupA.ID, tree.AgentDefault.ID},
	}
	for _, e := range want {
		if !got[e] {
			t.Fatalf("missing expected membership edge (%s -> %s)", tree.Name(e.group), tree.Name(e.agent))
		}
	}
}

func TestOpenInvokesRegisterCallbackAndSeederShortCircuitsOnErrorP47(t *testing.T) {
	called := false
	_, _, _ = Open(t, func(store.ExtensionRegistry) error {
		called = true
		return nil
	})
	if !called {
		t.Fatal("Open did not invoke custom register callback")
	}

	sentinel := errors.New("p47 seeded error")
	s := seeder{err: sentinel, t: &Tree{names: map[model.ID]string{}}}
	if ws := s.workspace("ignored"); ws.ID != "" {
		t.Fatalf("workspace should short-circuit on prior error, got ID %q", ws.ID)
	}
	if g := s.group("ignored", ""); g.ID != "" {
		t.Fatalf("group should short-circuit on prior error, got ID %q", g.ID)
	}
	if a := s.agent("ignored", ""); a.ID != "" {
		t.Fatalf("agent should short-circuit on prior error, got ID %q", a.ID)
	}
	s.member("g", "a")
	if sess := s.session("ignored", "", ""); sess.ID != "" {
		t.Fatalf("session should short-circuit on prior error, got ID %q", sess.ID)
	}
	if f := s.folder("ignored", "", ""); f.ID != "" {
		t.Fatalf("folder should short-circuit on prior error, got ID %q", f.ID)
	}
	if !errors.Is(s.err, sentinel) {
		t.Fatalf("seeder.err = %v, want %v", s.err, sentinel)
	}
}
