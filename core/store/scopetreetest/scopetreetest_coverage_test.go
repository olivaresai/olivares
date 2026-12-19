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

func TestTreeNameKnownAndUnknown(t *testing.T) {
	known := model.NewID()
	unknown := model.NewID()

	tree := Tree{names: map[model.ID]string{known: "ws-a"}}
	if got := tree.Name(known); got != "ws-a" {
		t.Fatalf("Name(known) = %q, want ws-a", got)
	}
	if got := tree.Name(unknown); got != "?" {
		t.Fatalf("Name(unknown) = %q, want ?", got)
	}
	if got := (Tree{}).Name(known); got != "?" {
		t.Fatalf("zero Tree.Name() = %q, want ?", got)
	}
}

func TestSeederShortCircuitsOnPriorError(t *testing.T) {
	sentinel := errors.New("seed halted")
	tree := &Tree{names: map[model.ID]string{}}
	s := seeder{ctx: context.Background(), t: tree, err: sentinel}

	if ws := s.workspace("ws-a"); ws.ID != "" {
		t.Fatalf("workspace() = %+v, want zero", ws)
	}
	if grp := s.group("grp-a", ""); grp.ID != "" {
		t.Fatalf("group() = %+v, want zero", grp)
	}
	if ag := s.agent("agent-a", ""); ag.ID != "" {
		t.Fatalf("agent() = %+v, want zero", ag)
	}
	s.member(model.NewID(), model.NewID())
	if sess := s.session("sess-a", "", ""); sess.ID != "" {
		t.Fatalf("session() = %+v, want zero", sess)
	}
	if folder := s.folder("folder-root", "", ""); folder.ID != "" {
		t.Fatalf("folder() = %+v, want zero", folder)
	}
	if !errors.Is(s.err, sentinel) {
		t.Fatalf("s.err = %v, want %v", s.err, sentinel)
	}
	if len(tree.names) != 0 {
		t.Fatalf("names populated on error: %v", tree.names)
	}
}

func TestOpenSeedsCompleteScopeTree(t *testing.T) {
	st, tenant, tree := Open(t, nil)
	if st == nil {
		t.Fatal("Open returned nil store")
	}
	if tenant == "" {
		t.Fatal("Open returned empty tenant")
	}

	wantNames := []struct {
		id   model.ID
		name string
	}{
		{tree.WorkspaceA.ID, "ws-a"},
		{tree.WorkspaceB.ID, "ws-b"},
		{tree.GroupDefault.ID, "grp-default"},
		{tree.GroupA.ID, "grp-a"},
		{tree.GroupB.ID, "grp-b"},
		{tree.GroupLost.ID, "grp-lost"},
		{tree.AgentA.ID, "agent-a"},
		{tree.AgentDefault.ID, "agent-default"},
		{tree.AgentLost.ID, "agent-lost"},
		{tree.SessionA.ID, "sess-a"},
		{tree.SessionDefault.ID, "sess-default"},
		{tree.SessionLost.ID, "sess-lost"},
		{tree.FolderRoot.ID, "folder-root"},
		{tree.FolderMid.ID, "folder-mid"},
		{tree.FolderLeaf.ID, "folder-leaf"},
		{tree.MissingWorkspace, "missing-workspace"},
		{tree.MissingGroup, "missing-group"},
		{tree.MissingAgent, "missing-agent"},
		{tree.MissingFolder, "missing-folder"},
	}
	for _, tc := range wantNames {
		if tc.id == "" {
			t.Fatalf("fixture %q has empty ID", tc.name)
		}
		if got := tree.Name(tc.id); got != tc.name {
			t.Fatalf("Tree.Name(%s) = %q, want %q", tc.id, got, tc.name)
		}
	}
	if got := tree.Name(model.NewID()); got != "?" {
		t.Fatalf("Tree.Name(random) = %q, want ?", got)
	}
	if tree.GroupA.WorkspaceID != tree.WorkspaceA.ID {
		t.Fatalf("GroupA.WorkspaceID = %s, want %s", tree.GroupA.WorkspaceID, tree.WorkspaceA.ID)
	}
	if tree.GroupLost.WorkspaceID != tree.MissingWorkspace {
		t.Fatalf("GroupLost.WorkspaceID = %s, want %s", tree.GroupLost.WorkspaceID, tree.MissingWorkspace)
	}
	if tree.SessionLost.AgentID != tree.MissingAgent {
		t.Fatalf("SessionLost.AgentID = %s, want %s", tree.SessionLost.AgentID, tree.MissingAgent)
	}
	if tree.FolderLeaf.WorkspaceID != tree.WorkspaceB.ID {
		t.Fatalf("FolderLeaf.WorkspaceID = %s, want %s", tree.FolderLeaf.WorkspaceID, tree.WorkspaceB.ID)
	}
}

func TestOpenInvokesRegisterCallback(t *testing.T) {
	called := false
	Open(t, func(store.ExtensionRegistry) error {
		called = true
		return nil
	})
	if !called {
		t.Fatal("register callback was not invoked by Open")
	}
}
