// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// directoryFixture is the store, tenant and two workspaces every directory fixture holds.
type directoryFixture struct {
	st             store.Store
	sm             *sessions.Module
	tenant         model.TenantID
	workspace      model.ID
	otherWorkspace model.ID
}

// newDirectoryFixture opens a SQLite store with the sessions schema, a tenant, its
// default workspace and a second one.
func newDirectoryFixture(t *testing.T) *directoryFixture {
	t.Helper()
	ctx := context.Background()
	sm := sessions.New()
	st, err := coreengine.Open(ctx, store.Config{
		Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "directory.db"),
	}, sm.RegisterSchema)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &directoryFixture{st: st, sm: sm}
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "dir", Slug: "dir", Status: model.StatusActive})
		f.tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatalf("provision tenant: %v", err)
	}
	if err := st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		f.workspace = ws.ID
		other, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Other", Slug: "other", Status: model.StatusActive})
		f.otherWorkspace = other.ID
		return err
	}); err != nil {
		t.Fatalf("workspaces: %v", err)
	}
	sm.UseData(api.NewModuleData(st))
	return f
}

func (f *directoryFixture) createUser(t *testing.T, status model.LifecycleStatus) model.ID {
	t.Helper()
	var id model.ID
	if err := f.st.AuthMutate(context.Background(), func(sc store.AuthScope) error {
		user, err := sc.Users().Create(context.Background(), model.User{
			Email: model.NewID().String() + "@directory.test", DisplayName: "user", Status: status,
		})
		id = user.ID
		return err
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func (f *directoryFixture) grantMembership(t *testing.T, user model.ID, workspace model.ID) {
	t.Helper()
	if err := f.st.AuthMutate(context.Background(), func(sc store.AuthScope) error {
		_, err := sc.Memberships().Create(context.Background(), model.Membership{
			UserID: user, TargetTenantID: f.tenant, Role: "editor", WorkspaceID: workspace,
		})
		return err
	}); err != nil {
		t.Fatalf("grant membership: %v", err)
	}
}

func (f *directoryFixture) createUserGroup(t *testing.T, members ...model.ID) model.ID { //nolint:unused // used by cmd/olivares/communicationdirectoryeligibility_test.go (//go:build enterprise)
	t.Helper()
	var id model.ID
	if err := f.st.AuthMutate(context.Background(), func(sc store.AuthScope) error {
		group, err := sc.Groups().Create(context.Background(), model.UserGroup{
			TargetTenantID: f.tenant, DisplayName: "group-" + model.NewID().String(),
		})
		if err != nil {
			return err
		}
		id = group.ID
		for _, member := range members {
			if _, err := sc.GroupMembers().Create(context.Background(), model.UserGroupMember{GroupID: id, UserID: member}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("create group: %v", err)
	}
	return id
}
