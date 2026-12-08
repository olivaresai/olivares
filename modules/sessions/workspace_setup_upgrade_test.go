// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Replay the registration before these nullable fields existed. The engine's
// additive extension reconciler owns their migration on both database engines.
type beforeWorkspaceSetupRegistry struct{ store.ExtensionRegistry }

func (r beforeWorkspaceSetupRegistry) Register(d model.EntityDescriptor) error {
	if d.Kind == workspaceKind {
		fields := make([]model.FieldSpec, 0, len(d.Fields))
		for _, f := range d.Fields {
			switch f.Name {
			case colWsSetupCommand, colWsSetupHash, colWsSetupActor, colWsSetupAt, colWsSetupSetBy, colWsSetupNotice, colWsProjectConfigNotice:
			default:
				fields = append(fields, f)
			}
		}
		d.Fields = fields
	}
	return r.ExtensionRegistry.Register(d)
}

// beforeOwnedApprovalUpgradeRegistry replays the published 1.0.0 schema: setup and
// project-config approval columns exist, while the upgrade provenance/notice columns do not.
type beforeOwnedApprovalUpgradeRegistry struct{ store.ExtensionRegistry }

func (r beforeOwnedApprovalUpgradeRegistry) Register(d model.EntityDescriptor) error {
	if d.Kind == workspaceKind {
		fields := make([]model.FieldSpec, 0, len(d.Fields))
		for _, f := range d.Fields {
			switch f.Name {
			case colWsSetupSetBy, colWsSetupNotice, colWsProjectConfigNotice:
			default:
				fields = append(fields, f)
			}
		}
		d.Fields = fields
	}
	return r.ExtensionRegistry.Register(d)
}

func TestWorkspaceSetupUpgradeSQLite(t *testing.T) {
	exerciseWorkspaceSetupUpgrade(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "upgrade.db"), Debug: true})
}
func TestWorkspaceSetupUpgradePostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skip("PostgreSQL split-owner fixture unavailable")
	}
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	exerciseWorkspaceSetupUpgrade(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, Debug: true})
}
func exerciseWorkspaceSetupUpgrade(t *testing.T, cfg store.Config) {
	t.Helper()
	ctx := t.Context()
	m := New()
	st, err := engine.Open(ctx, cfg, func(reg store.ExtensionRegistry) error { return m.RegisterSchema(beforeWorkspaceSetupRegistry{reg}) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if st != nil {
			_ = st.Close()
		}
	})
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "Setup upgrade", Slug: "setup-upgrade", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	folder, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{RootPath: t.TempDir(), Actor: "user:upgrade", ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	m = New()
	st, err = engine.Open(ctx, cfg, m.RegisterSchema)
	if err != nil {
		t.Fatalf("additive upgrade: %v", err)
	}
	m.UseData(api.NewModuleData(st))
	got, err := m.getWorkspace(ctx, tenant, folder.WorkspaceRef)
	if err != nil || got.RootPath != folder.RootPath || got.SetupCommand != "" || got.SetupApproval != nil {
		t.Fatalf("upgraded folder=%+v err=%v", got, err)
	}
	command := "npm ci "
	if _, err = m.configureWorkspaceSetup(ctx, tenant, folder.WorkspaceRef, &command, "", "user:upgrade", "user"); err != nil {
		t.Fatal(err)
	}
	hash := sha256Hex([]byte(command))
	approved, err := m.configureWorkspaceSetup(ctx, tenant, folder.WorkspaceRef, nil, hash, "user:upgrade", "user")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	m = New()
	st, err = engine.Open(ctx, cfg, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	got, err = m.getWorkspace(ctx, tenant, folder.WorkspaceRef)
	if err != nil || got.SetupCommand != command || got.SetupApproval == nil || *got.SetupApproval != *approved.SetupApproval {
		t.Fatalf("reopened approval=%+v err=%v", got, err)
	}
}

func TestOwnedFolderApprovalUpgradeSQLite(t *testing.T) {
	exerciseOwnedFolderApprovalUpgrade(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "owned-upgrade.db"), Debug: true})
}

func TestOwnedFolderApprovalUpgradePostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skip("PostgreSQL split-owner fixture unavailable")
	}
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	exerciseOwnedFolderApprovalUpgrade(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, Debug: true})
}

func exerciseOwnedFolderApprovalUpgrade(t *testing.T, cfg store.Config) {
	t.Helper()
	ctx := t.Context()

	// Phase 1: open with the published 1.0.0 schema and seed planted approvals on owned folders,
	// plus self-approved and shared-folder approvals that must survive the upgrade intact.
	m := New()
	st, err := engine.Open(ctx, cfg, func(reg store.ExtensionRegistry) error {
		return m.RegisterSchema(beforeOwnedApprovalUpgradeRegistry{reg})
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if st != nil {
			_ = st.Close()
		}
	})
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "Owned upgrade", Slug: "owned-upgrade", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var adminUser, superUser, ivanUser, elenaUser model.User
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if adminUser, err = as.Users().Create(ctx, model.User{Email: "admin@owned-upgrade.test", DisplayName: "Admin", Status: model.StatusActive}); err != nil {
			return err
		}
		if superUser, err = as.Users().Create(ctx, model.User{Email: "root@owned-upgrade.test", DisplayName: "Root", Status: model.StatusActive, IsSuperadmin: true}); err != nil {
			return err
		}
		if ivanUser, err = as.Users().Create(ctx, model.User{Email: "ivan@owned-upgrade.test", DisplayName: "Ivan", Status: model.StatusActive}); err != nil {
			return err
		}
		if elenaUser, err = as.Users().Create(ctx, model.User{Email: "elena@owned-upgrade.test", DisplayName: "Elena", Status: model.StatusActive}); err != nil {
			return err
		}
		for _, mem := range []model.Membership{
			{UserID: adminUser.ID, TargetTenantID: tenant, Role: auth.RoleAdmin},
			{UserID: ivanUser.ID, TargetTenantID: tenant, Role: auth.RoleEditor},
			{UserID: elenaUser.ID, TargetTenantID: tenant, Role: auth.RoleEditor},
		} {
			if _, err := as.Memberships().Create(ctx, mem); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adminActor := personalOwnerPrefix + adminUser.ID.String()
	superActor := personalOwnerPrefix + superUser.ID.String()
	ivanOwner := personalOwnerPrefix + ivanUser.ID.String()
	elenaOwner := personalOwnerPrefix + elenaUser.ID.String()

	m.UseData(api.NewModuleData(st))
	personalRoot := filepath.Join(t.TempDir(), "personal")
	if err := m.UsePersonalFilesRoot(personalRoot); err != nil {
		t.Fatal(err)
	}
	mustMkdir := func(path string) string {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		realPath, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return realPath
	}
	ivanHomeDir := mustMkdir(filepath.Join(personalTenantDir(personalRoot, tenant), ivanUser.ID.String()))
	elenaHomeDir := mustMkdir(filepath.Join(personalTenantDir(personalRoot, tenant), elenaUser.ID.String()))
	ivanOwnedDir := mustMkdir(filepath.Join(t.TempDir(), "ivan-owned"))
	ivanUnapprovedDir := mustMkdir(filepath.Join(t.TempDir(), "ivan-unapproved"))
	sharedDir := mustMkdir(filepath.Join(t.TempDir(), "shared"))

	// Write a flagged Claude settings file in Ivan's home, Elena's home, and sharedDir
	// so project-config launch checks exercise real flagged files.
	writeFlagged := func(dir string) string {
		if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(`{"hooks":{"PreToolUse":[{"command":"echo hi"}]}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_, hash, err := readProjectConfig(dir)
		if err != nil || hash == "" {
			t.Fatalf("readProjectConfig(%s) = %q, %v", dir, hash, err)
		}
		return hash
	}
	ivanHomePCHash := writeFlagged(ivanHomeDir)
	elenaHomePCHash := writeFlagged(elenaHomeDir)
	sharedPCHash := writeFlagged(sharedDir)

	ivanHome, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: personalFolderName, RootPath: ivanHomeDir, Owner: ivanOwner, Actor: ivanOwner, ActorKind: model.ActorUser, personal: true})
	if err != nil {
		t.Fatal(err)
	}
	ivanOwned, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: "Ivan share", RootPath: ivanOwnedDir, Owner: ivanOwner, Actor: adminActor, ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	ivanUnapproved, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: "Ivan notes", RootPath: ivanUnapprovedDir, Owner: ivanOwner, Actor: superActor, ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	elenaHome, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: personalFolderName, RootPath: elenaHomeDir, Owner: elenaOwner, Actor: elenaOwner, ActorKind: model.ActorUser, personal: true})
	if err != nil {
		t.Fatal(err)
	}
	sharedWs, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: "Shared", RootPath: sharedDir, Actor: adminActor, ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate 1.0.0 writes directly using 1.0.0 columns (setup_set_by / *_notice do not exist yet).
	seed100 := func(ref, cmd, setter, setupApprover, pcHash, pcApprover string) {
		t.Helper()
		if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			rec, err := lockWorkspaceRec(ctx, repo, ref)
			if err != nil {
				return err
			}
			wsID := model.ID(rec.String(model.ColID))
			if cmd != "" {
				rec[colWsSetupCommand] = cmd
				if err := appendWorkspaceAudit(ctx, sc, wsMutationInput{
					workspaceID: wsID, workspaceRef: ref, op: "configure-setup",
					path: rec.String(colWsRootPath), contentHash: sha256Hex([]byte(cmd)),
					actor: setter, actorKind: model.ActorUser,
				}); err != nil {
					return err
				}
			}
			if setupApprover != "" {
				rec[colWsSetupHash] = sha256Hex([]byte(cmd))
				rec[colWsSetupActor] = setupApprover
				rec[colWsSetupAt] = model.NewTimestamp(m.now()).String()
			}
			if pcApprover != "" {
				rec[colWsProjectConfigHash] = pcHash
				rec[colWsProjectConfigActor] = pcApprover
				rec[colWsProjectConfigAt] = model.NewTimestamp(m.now()).String()
			}
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed100(ivanHome.WorkspaceRef, "echo planted-home", adminActor, adminActor, ivanHomePCHash, adminActor)
	seed100(ivanOwned.WorkspaceRef, "echo planted-owned", adminActor, adminActor, "", "")
	seed100(ivanUnapproved.WorkspaceRef, "echo planted-super", superActor, "", "", "")
	seed100(elenaHome.WorkspaceRef, "echo elena-own", elenaOwner, elenaOwner, elenaHomePCHash, elenaOwner)
	seed100(sharedWs.WorkspaceRef, "echo shared-cmd", adminActor, adminActor, sharedPCHash, adminActor)

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Phase 2: upgrade in place to the new schema, verify defense-in-depth BEFORE migration,
	// then run m.Start(ctx) (which runs reconcileOwnedFolderApprovals).
	m = New()
	st, err = engine.Open(ctx, cfg, m.RegisterSchema)
	if err != nil {
		t.Fatalf("upgrade open: %v", err)
	}
	m.UseData(api.NewModuleData(st))
	if err := m.UsePersonalFilesRoot(personalRoot); err != nil {
		t.Fatal(err)
	}
	m.UseActorRoles(storeActorRoles(st))
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{tenant}, nil }

	// Even before Start runs the migration, non-owner approvals on owned folders must not count.
	wsBefore, err := m.resolveWorkspace(ctx, tenant, ivanHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspaceSetupStartError(wsBefore, false); statusOf(err) != http.StatusConflict {
		t.Fatalf("defense-in-depth before migration: setup start = %v, want 409", err)
	}
	pcBefore := m.checkProjectConfig(ctx, tenant, CreateRunParams{
		WorkspaceDir: wsBefore.rootReal, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, wsBefore)
	wsBefore.close()
	if statusOf(pcBefore.refusal) != http.StatusConflict {
		t.Fatalf("defense-in-depth before migration: project-config = %v, want 409", pcBefore.refusal)
	}

	// Now run the startup upgrade migration.
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start after upgrade: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	// Verify Ivan's planted folders: commands preserved, approvals cleared, notices set.
	gotIvanHome, err := m.getWorkspace(ctx, tenant, ivanHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if gotIvanHome.SetupCommand != "echo planted-home" || gotIvanHome.SetupApproved || gotIvanHome.SetupApproval != nil ||
		gotIvanHome.SetupNotice != "not approved, set by admin before the upgrade" {
		t.Fatalf("upgraded ivanHome = %+v", gotIvanHome)
	}
	recIvanHome, err := m.loadWorkspaceRec(ctx, tenant, ivanHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if storedProjectConfigApproval(recIvanHome) != nil || recIvanHome.String(colWsProjectConfigNotice) != "not approved, set by admin before the upgrade" {
		t.Fatalf("upgraded ivanHome project-config approval=%v notice=%q", storedProjectConfigApproval(recIvanHome), recIvanHome.String(colWsProjectConfigNotice))
	}

	gotIvanOwned, err := m.getWorkspace(ctx, tenant, ivanOwned.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if gotIvanOwned.SetupCommand != "echo planted-owned" || gotIvanOwned.SetupApproved || gotIvanOwned.SetupApproval != nil ||
		gotIvanOwned.SetupNotice != "not approved, set by admin before the upgrade" {
		t.Fatalf("upgraded ivanOwned = %+v", gotIvanOwned)
	}

	gotIvanUnapproved, err := m.getWorkspace(ctx, tenant, ivanUnapproved.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if gotIvanUnapproved.SetupCommand != "echo planted-super" || gotIvanUnapproved.SetupApproved ||
		gotIvanUnapproved.SetupNotice != "not approved, set by superadmin before the upgrade" {
		t.Fatalf("upgraded ivanUnapproved = %+v", gotIvanUnapproved)
	}

	// Verify Elena's self-approved home and the shared folder stayed approved with no notice.
	gotElena, err := m.getWorkspace(ctx, tenant, elenaHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if gotElena.SetupCommand != "echo elena-own" || !gotElena.SetupApproved || gotElena.SetupNotice != "" {
		t.Fatalf("upgraded elenaHome should remain approved: %+v", gotElena)
	}
	wsElena, err := m.resolveWorkspace(ctx, tenant, elenaHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspaceSetupStartError(wsElena, false); err != nil {
		t.Fatalf("elena self-approved setup refused after upgrade: %v", err)
	}
	if v := m.checkProjectConfig(ctx, tenant, CreateRunParams{
		WorkspaceDir: wsElena.rootReal, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, wsElena); v.refusal != nil {
		t.Fatalf("elena self-approved project-config refused after upgrade: %v", v.refusal)
	}
	wsElena.close()

	gotShared, err := m.getWorkspace(ctx, tenant, sharedWs.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if gotShared.SetupCommand != "echo shared-cmd" || !gotShared.SetupApproved || gotShared.SetupNotice != "" {
		t.Fatalf("upgraded shared folder should remain approved: %+v", gotShared)
	}

	// Verify the audit chain and exact count of upgrade-approval-reset events (3: Ivan's 3 folders only).
	countResetAudits := func() int {
		t.Helper()
		count := 0
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			report, err := sc.Audit().Verify(ctx, 0)
			if err != nil {
				return err
			}
			if !report.OK {
				t.Fatalf("audit chain failed verification: %s", report.Reason)
			}
			return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
				if ev.Action == "sessions.workspace."+opUpgradeApprovalReset {
					count++
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if got := countResetAudits(); got != 3 {
		t.Fatalf("upgrade-approval-reset audit count after first start = %d, want 3", got)
	}

	// Phase 3: idempotency — restart again and confirm zero new audit entries and intact state.
	_ = m.Stop(ctx)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	m = New()
	st, err = engine.Open(ctx, cfg, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	m.UseData(api.NewModuleData(st))
	if err := m.UsePersonalFilesRoot(personalRoot); err != nil {
		t.Fatal(err)
	}
	m.UseActorRoles(storeActorRoles(st))
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{tenant}, nil }
	if err := m.Start(ctx); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	if got := countResetAudits(); got != 3 {
		t.Fatalf("upgrade-approval-reset audit count after second start = %d, want 3 (idempotent)", got)
	}

	// Phase 4: owner recovery — Ivan approves one command (clearing notice, unblocking start)
	// and clears another.
	approved, err := m.configureWorkspaceSetup(ctx, tenant, ivanHome.WorkspaceRef, nil, sha256Hex([]byte("echo planted-home")), ivanOwner, model.ActorUser)
	if err != nil {
		t.Fatalf("ivan approves setup command: %v", err)
	}
	if !approved.SetupApproved || approved.SetupNotice != "" {
		t.Fatalf("after owner approval = %+v, want approved and empty notice", approved)
	}
	wsAfter, err := m.resolveWorkspace(ctx, tenant, ivanHome.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspaceSetupStartError(wsAfter, false); err != nil {
		t.Fatalf("owner-approved setup refused: %v", err)
	}
	wsAfter.close()

	empty := ""
	cleared, err := m.configureWorkspaceSetup(ctx, tenant, ivanOwned.WorkspaceRef, &empty, "", ivanOwner, model.ActorUser)
	if err != nil {
		t.Fatalf("ivan clears setup command: %v", err)
	}
	if cleared.SetupCommand != "" || cleared.SetupApproved || cleared.SetupNotice != "" {
		t.Fatalf("after owner clear = %+v, want empty command and empty notice", cleared)
	}
}
