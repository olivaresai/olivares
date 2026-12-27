// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// noBarrierData wraps api.ModuleData without exposing store.DispositionBarrier so tests can
// prove fail-closed refusal (503 legal_hold_unavailable) when a store offers no barrier.
type noBarrierData struct{ inner api.ModuleData }

func (d noBarrierData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.View(ctx, tenant, fn)
}

func (d noBarrierData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.Mutate(ctx, tenant, fn)
}

func seedStoppedRunWithWorkspace(t *testing.T, st store.Store, tenant model.TenantID, runRef string, workspace model.ID, wsRef, claimSID string) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec := model.Record{
			colRunRef:              runRef,
			colState:               stateStopped,
			colTransport:           string(TransportStreamJSON),
			colPermissionMode:      "default",
			colIsolation:           string(IsolationNative),
			colLastEventSeq:        int64(0),
			colRunAuthzWorkspaceID: workspace.String(),
		}
		if wsRef != "" {
			rec[colWorkspaceRef] = wsRef
		}
		if claimSID != "" {
			rec[colRunClaimSID] = claimSID
		}
		_, err = runs.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUnderLegalHoldsFailsClosedWithoutDispositionBarrier(t *testing.T) {
	env := newHoldWindowEnv(t, false)
	env.h.m.Data = noBarrierData{inner: env.h.m.Data}
	destroyed := false
	err := env.h.m.underLegalHolds(context.Background(), env.tenant, "fail-closed", func(context.Context) error {
		destroyed = true
		return nil
	})
	if !isLegalHoldUnavailableErr(err) || destroyed {
		t.Fatalf("without DispositionBarrier: err=%v destroyed=%v, want legal_hold_unavailable and destroyed=false", err, destroyed)
	}
}

func TestSessionCleanupHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		// With active hold: refused 423 legal_hold, run stays stopped, checkpoints intact.
		env := newEnv()
		ckptRoot := t.TempDir()
		WithCheckpointRoot(ckptRoot)(env.h.m)
		wsID := workAPICreateWorkspace(t, env.h, env.tenant, "cleanup-hold")
		const runRef, claim = "run-cleanup-held", "osn_01a14509-fee7-7000-8000-000000000101"
		seedStoppedRunWithWorkspace(t, env.h.st, env.tenant, runRef, wsID, "", claim)
		ckptDir, err := env.h.m.checkpointRunDir(env.tenant, runRef)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(ckptDir, 0o700); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(ckptDir, "turns.json")
		if err := os.WriteFile(marker, []byte(`[]`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectSession, claim)); err != nil {
			t.Fatal(err)
		}
		r := env.h.do("POST", "/v1/m/sessions/runs/"+runRef+"/cleanup", env.admin, tenantHdr(env.tenant))
		if !refusedForHold(r) {
			t.Fatalf("cleanup under hold = %d %s, want 423 legal_hold", r.code, r.raw)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("checkpoint marker removed under hold: %v", err)
		}
		rec, err := env.h.m.loadRun(ctx, env.tenant, runRef)
		if err != nil || rec.String(colState) != stateStopped {
			t.Fatalf("held run state changed: state=%q err=%v", rec.String(colState), err)
		}

		// Without hold: cleanup succeeds and removes checkpoints.
		env2 := newEnv()
		ckptRoot2 := t.TempDir()
		WithCheckpointRoot(ckptRoot2)(env2.h.m)
		wsID2 := workAPICreateWorkspace(t, env2.h, env2.tenant, "cleanup-open")
		seedStoppedRunWithWorkspace(t, env2.h.st, env2.tenant, runRef, wsID2, "", claim)
		ckptDir2, err := env2.h.m.checkpointRunDir(env2.tenant, runRef)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(ckptDir2, 0o700); err != nil {
			t.Fatal(err)
		}
		marker2 := filepath.Join(ckptDir2, "turns.json")
		if err := os.WriteFile(marker2, []byte(`[]`), 0o600); err != nil {
			t.Fatal(err)
		}
		r2 := env2.h.do("POST", "/v1/m/sessions/runs/"+runRef+"/cleanup", env2.admin, tenantHdr(env2.tenant))
		if r2.code != http.StatusOK {
			t.Fatalf("cleanup without hold = %d %s, want 200", r2.code, r2.raw)
		}
		if _, err := os.Stat(marker2); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("checkpoint marker still present after cleanup without hold: %v", err)
		}
	})
}

func TestAttachmentEvictionHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		wsID := workAPICreateWorkspace(t, env.h, env.tenant, "att-hold")
		const runRef, claim = "run-att-held", "osn_01a14509-fee7-7000-8000-000000000102"
		seedStoppedRunWithWorkspace(t, env.h.st, env.tenant, runRef, wsID, "", claim)
		dir := t.TempDir()
		oldImg := filepath.Join(dir, "att_old.png")
		if err := os.WriteFile(oldImg, bytes.Repeat([]byte("a"), 16), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectSession, claim)); err != nil {
			t.Fatal(err)
		}
		// Incoming bytes exceed toolRequestMaxBytes so makeAttachmentRoom must evict oldImg.
		err := env.h.m.makeAttachmentRoom(ctx, env.tenant, runRef, dir, toolRequestMaxBytes)
		if !isLegalHoldErr(err) {
			t.Fatalf("makeAttachmentRoom under hold = %v, want 423 legal_hold", err)
		}
		if _, err := os.Stat(oldImg); err != nil {
			t.Fatalf("held attachment was evicted: %v", err)
		}

		// Without hold: eviction proceeds as before.
		env2 := newEnv()
		wsID2 := workAPICreateWorkspace(t, env2.h, env2.tenant, "att-open")
		seedStoppedRunWithWorkspace(t, env2.h.st, env2.tenant, runRef, wsID2, "", claim)
		dir2 := t.TempDir()
		oldImg2 := filepath.Join(dir2, "att_old.png")
		if err := os.WriteFile(oldImg2, bytes.Repeat([]byte("a"), 16), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := env2.h.m.makeAttachmentRoom(ctx, env2.tenant, runRef, dir2, toolRequestMaxBytes); err != nil {
			t.Fatalf("makeAttachmentRoom without hold = %v, want nil", err)
		}
		if _, err := os.Stat(oldImg2); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("oldest attachment was not evicted without hold: %v", err)
		}
	})
}

func TestRetireHomesHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		accountsRoot := t.TempDir()
		env.h.m.accountsRoot = accountsRoot
		userID := model.NewID()
		person := accounthome.Person{Tenant: env.tenant.String(), User: userID.String()}
		homeRel, err := person.HomeRelative()
		if err != nil {
			t.Fatal(err)
		}
		homeAbs := filepath.Join(accountsRoot, filepath.FromSlash(homeRel))
		if err := os.MkdirAll(homeAbs, 0o700); err != nil {
			t.Fatal(err)
		}
		keptFile := filepath.Join(homeAbs, "transcript.txt")
		if err := os.WriteFile(keptFile, []byte("held-home-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectUser, userID.String())); err != nil {
			t.Fatal(err)
		}
		stores, err := env.h.m.endRemovedPerson(ctx, auth.RetirementRequest{Tenant: env.tenant, User: userID}, personRemoval{})
		if err != nil {
			t.Fatalf("endRemovedPerson under hold returned unexpected error: %v", err)
		}
		if len(stores) != 1 || stores[0].Store != "sessions.homes" || stores[0].State != "legal_hold" {
			t.Fatalf("endRemovedPerson stores = %+v, want sessions.homes legal_hold", stores)
		}
		got, err := os.ReadFile(keptFile)
		if err != nil || !bytes.Equal(got, []byte("held-home-bytes")) {
			t.Fatalf("held person home was modified/removed: got=%q err=%v", got, err)
		}
	})
}

func TestTerminalHistoryHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		histRoot := t.TempDir()
		WithTerminalHistoryRoot(histRoot)(env.h.m)
		wsRoot := t.TempDir()
		cr := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": wsRoot}, tenantHdr(env.tenant))
		if cr.code != http.StatusCreated {
			t.Fatalf("register folder = %d %s", cr.code, cr.raw)
		}
		wsRef := cr.body["workspace_ref"].(string)
		tid := hex.EncodeToString(bytes.Repeat([]byte{0xab}, 16))
		hdr := terminalHistoryHeader{FolderRef: wsRef, Actor: "user:admin", Kind: "user", Started: time.Now().Add(-8 * 24 * time.Hour)}
		if err := writeTerminalHistory(histRoot, env.tenant, tid, hdr, []byte("recorded-terminal-output\n")); err != nil {
			t.Fatal(err)
		}
		histPath, err := runDirUnder(histRoot, env.tenant, tid)
		if err != nil {
			t.Fatal(err)
		}
		// Age the file past terminalRestoredFor (7 days) so restoreTerminals wants to expire it.
		oldTime := time.Now().Add(-8 * 24 * time.Hour)
		if err := os.Chtimes(histPath, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectFolder, wsRef)); err != nil {
			t.Fatal(err)
		}
		// 1) Startup expiry must keep the held history file.
		env.h.m.restoreTerminals()
		if _, err := os.Stat(histPath); err != nil {
			t.Fatalf("expired terminal history removed under legal hold: %v", err)
		}
		// 2) Direct forget must also keep the held history file.
		term := &terminal{m: env.h.m, id: tid, tenant: env.tenant, folderRef: wsRef, restored: true}
		env.h.m.terminals.forget(term)
		if _, err := os.Stat(histPath); err != nil {
			t.Fatalf("forget removed terminal history under legal hold: %v", err)
		}

		// Without a hold on a fresh tenant, expired history is removed.
		env2 := newEnv()
		histRoot2 := t.TempDir()
		WithTerminalHistoryRoot(histRoot2)(env2.h.m)
		if err := writeTerminalHistory(histRoot2, env2.tenant, tid, hdr, []byte("unheld-output\n")); err != nil {
			t.Fatal(err)
		}
		histPath2, err := runDirUnder(histRoot2, env2.tenant, tid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(histPath2, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		env2.h.m.restoreTerminals()
		if _, err := os.Stat(histPath2); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired terminal history without hold was not removed: %v", err)
		}
	})
}

func TestACPWriteOverwriteHonorsLegalHold(t *testing.T) {
	if !fileScopeSupported {
		t.Skip("ACP fileScope unsupported on this platform")
	}
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		root := t.TempDir()
		existing := filepath.Join(root, "a.md")
		if err := os.WriteFile(existing, []byte("original"), 0o644); err != nil {
			t.Fatal(err)
		}
		cr := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if cr.code != http.StatusCreated {
			t.Fatalf("register folder = %d %s", cr.code, cr.raw)
		}
		wsRef := cr.body["workspace_ref"].(string)
		ws, err := env.h.m.resolveLaunchWorkspace(ctx, env.tenant, wsRef)
		if err != nil || ws == nil {
			t.Fatalf("resolveLaunchWorkspace: %v", err)
		}
		defer ws.close()
		scope := newFileScope(ws.rootReal, false, PresetAsk, ws, nil, confine.Mounts{})
		if scope == nil {
			t.Fatal("newFileScope returned nil")
		}
		env.h.m.attachFileScopeHoldGuard(scope, env.tenant, "", ws)
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectFolder, wsRef)); err != nil {
			t.Fatal(err)
		}
		// Overwriting an existing file must be refused with 423 legal_hold and keep bytes intact.
		err = scope.writeFile(filepath.Join(ws.rootReal, "a.md"), "clobbered", nil)
		if !isLegalHoldErr(err) {
			t.Fatalf("ACP overwrite under hold = %v, want 423 legal_hold", err)
		}
		if got, rerr := os.ReadFile(existing); rerr != nil || !bytes.Equal(got, []byte("original")) {
			t.Fatalf("ACP overwrite modified held file: got=%q err=%v", got, rerr)
		}
		// Creating a brand-new file destroys nothing and remains allowed under the hold.
		if err := scope.writeFile(filepath.Join(ws.rootReal, "brand-new.md"), "added", nil); err != nil {
			t.Fatalf("ACP new file creation under hold = %v, want nil", err)
		}

		// Without a hold on a fresh tenant, overwriting succeeds.
		env2 := newEnv()
		root2 := t.TempDir()
		existing2 := filepath.Join(root2, "a.md")
		if err := os.WriteFile(existing2, []byte("original"), 0o644); err != nil {
			t.Fatal(err)
		}
		cr2 := env2.h.doJSON("POST", "/v1/m/sessions/workspaces", env2.admin, map[string]any{"root_path": root2}, tenantHdr(env2.tenant))
		if cr2.code != http.StatusCreated {
			t.Fatalf("register folder2 = %d %s", cr2.code, cr2.raw)
		}
		wsRef2 := cr2.body["workspace_ref"].(string)
		ws2, err := env2.h.m.resolveLaunchWorkspace(ctx, env2.tenant, wsRef2)
		if err != nil || ws2 == nil {
			t.Fatalf("resolveLaunchWorkspace again: %v", err)
		}
		defer ws2.close()
		scope2 := newFileScope(ws2.rootReal, false, PresetAsk, ws2, nil, confine.Mounts{})
		env2.h.m.attachFileScopeHoldGuard(scope2, env2.tenant, "", ws2)
		if err := scope2.writeFile(filepath.Join(ws2.rootReal, "a.md"), "updated", nil); err != nil {
			t.Fatalf("ACP overwrite without hold = %v, want nil", err)
		}
		if got, rerr := os.ReadFile(existing2); rerr != nil || !bytes.Equal(got, []byte("updated")) {
			t.Fatalf("ACP overwrite without hold did not update file: got=%q err=%v", got, rerr)
		}
	})
}

func TestSFTPHoldRefusesWritableFolderUnderLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		root := t.TempDir()
		cr := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if cr.code != http.StatusCreated {
			t.Fatalf("register folder = %d %s", cr.code, cr.raw)
		}
		wsRef := cr.body["workspace_ref"].(string)
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectFolder, wsRef)); err != nil {
			t.Fatal(err)
		}
		writableCred := &sftpCredential{
			mc:        api.ModuleContext{Tenant: env.tenant},
			folderRef: wsRef,
			readOnly:  false,
		}
		if err := env.h.m.sftpHoldRefused(writableCred); !isLegalHoldErr(err) {
			t.Fatalf("writable SFTP under hold = %v, want 423 legal_hold", err)
		}
		roCred := &sftpCredential{
			mc:        api.ModuleContext{Tenant: env.tenant},
			folderRef: wsRef,
			readOnly:  true,
		}
		if err := env.h.m.sftpHoldRefused(roCred); err != nil {
			t.Fatalf("read-only SFTP under hold = %v, want nil", err)
		}
	})
}

func TestToolFileMaskingAndGiveUpHonorLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		dataDir := t.TempDir()
		env.h.m.rt.hookDataDir = dataDir
		runRef := string(model.NewID())
		wsID := workAPICreateWorkspace(t, env.h, env.tenant, "mask-hold")
		seedStoppedRunWithWorkspace(t, env.h.st, env.tenant, runRef, wsID, "", "")

		homeDir := t.TempDir()
		toolFile := filepath.Join(homeDir, "transcript.jsonl")
		if err := os.WriteFile(toolFile, []byte(`{"token":"super-secret-value-123456"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		runDir := filepath.Join(dataDir, "run", runRef)
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			t.Fatal(err)
		}
		manifest := filepath.Join(runDir, toolFilesManifestName)
		if err := os.WriteFile(manifest, []byte(`{"tenant":"`+env.tenant.String()+`","run":"`+runRef+`","files":["`+filepath.ToSlash(toolFile)+`"],"since":"2020-01-01T00:00:00Z"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
			t.Fatal(err)
		}
		// GiveUpRunMask must refuse with 423 legal_hold and keep both the tool file and manifest.
		if _, err := env.h.m.GiveUpRunMask(ctx, env.tenant, runRef, false); !isLegalHoldErr(err) {
			t.Fatalf("GiveUpRunMask under tenant hold = %v, want 423 legal_hold", err)
		}
		if _, err := os.Stat(manifest); err != nil {
			t.Fatalf("manifest removed under legal hold: %v", err)
		}
		if got, err := os.ReadFile(toolFile); err != nil || !bytes.Contains(got, []byte("super-secret-value-123456")) {
			t.Fatalf("tool file altered under legal hold: got=%q err=%v", got, err)
		}
	})
}

func TestProviderSignOutHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		env.h.m.UseExecutionEnvironmentRef(testEnvRef)
		env.h.m.accountsRoot = t.TempDir()
		accRef := profileRefPrefix + model.NewID().String()
		custody := accounthome.Custody{Tenant: env.tenant.String(), Environment: testEnvRef, AccountRef: accRef}
		cfgRel, err := custody.ConfigRelative()
		if err != nil {
			t.Fatal(err)
		}
		usrRel, err := custody.UserRelative()
		if err != nil {
			t.Fatal(err)
		}
		cfgAbs := filepath.Join(env.h.m.accountsRoot, filepath.FromSlash(cfgRel))
		usrAbs := filepath.Join(env.h.m.accountsRoot, filepath.FromSlash(usrRel))
		if err := os.MkdirAll(cfgAbs, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(usrAbs, 0o700); err != nil {
			t.Fatal(err)
		}
		recordFile := filepath.Join(cfgAbs, "session-history.json")
		if err := os.WriteFile(recordFile, []byte(`{"conversation":"kept"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		ownerID := model.NewID()
		if err := env.h.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			profiles, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			_, err = profiles.Create(ctx, model.Record{
				colPPRef:            accRef,
				colPPAccountName:    "Held Account",
				colPPDisplayName:    "Held Account",
				colPPDriver:         providerDriverClaude,
				colPPState:          ProfileActive,
				colPPEnvRef:         testEnvRef,
				colPPHomeSlot:       activeHomeSlot(testEnvRef, providerDriverClaude, cfgAbs),
				colPPHomeMode:       AccountHomeManaged,
				colPPConfigHome:     cfgAbs,
				colPPUserHome:       usrAbs,
				colPPOwnerRef:       ownerID.String(),
				colPPHomeGeneration: int64(1),
				colPPIsolationLevel: AccountIsolationShared,
				colPPAuthSource:     AuthSourceAccountHome,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectUser, ownerID.String())); err != nil {
			t.Fatal(err)
		}
		actor := auth.Principal{Kind: auth.KindUser, UserID: ownerID}
		if _, err := env.h.m.SignOutProviderAccount(ctx, actor, env.tenant, accRef); !isLegalHoldErr(err) {
			t.Fatalf("SignOutProviderAccount under hold = %v, want 423 legal_hold", err)
		}
		if got, err := os.ReadFile(recordFile); err != nil || !bytes.Equal(got, []byte(`{"conversation":"kept"}`)) {
			t.Fatalf("held provider account home was emptied: got=%q err=%v", got, err)
		}
	})
}

func TestCheckpointRewindGuardHonorsLegalHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		setupRewind := func(t *testing.T, env *holdWindowEnv, name, runRef, claim string) (string, string, model.Record, sessionGit, *resolvedWorkspace) {
			t.Helper()
			WithCheckpointRoot(t.TempDir())(env.h.m)
			root := t.TempDir()
			target := filepath.Join(root, "doc.txt")
			if err := os.WriteFile(target, []byte("before-turn"), 0o644); err != nil {
				t.Fatal(err)
			}
			cr := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
			if cr.code != http.StatusCreated {
				t.Fatalf("register folder = %d %s", cr.code, cr.raw)
			}
			wsRef := cr.body["workspace_ref"].(string)
			ws, err := env.h.m.resolveLaunchWorkspace(ctx, env.tenant, wsRef)
			if err != nil || ws == nil {
				t.Fatalf("resolveLaunchWorkspace: %v", err)
			}
			seedStoppedRunWithWorkspace(t, env.h.st, env.tenant, runRef, ws.id, wsRef, claim)
			ckptDir, err := env.h.m.checkpointRunDir(env.tenant, runRef)
			if err != nil {
				ws.close()
				t.Fatal(err)
			}
			repo, err := ensureCheckpointRepo(ctx, ckptDir)
			if err != nil {
				ws.close()
				t.Fatal(err)
			}
			startTree, err := checkpointSnapshot(ctx, repo, ws, true)
			if err != nil {
				ws.close()
				t.Fatal(err)
			}
			if err := writeCheckpointTurns(ckptDir, []checkpointTurn{{
				Seq:    1,
				Prompt: name,
				At:     time.Now().UTC().Format(time.RFC3339),
				Start:  startTree,
			}}); err != nil {
				ws.close()
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("after-turn"), 0o644); err != nil {
				ws.close()
				t.Fatal(err)
			}
			rec, err := env.h.m.loadRun(ctx, env.tenant, runRef)
			if err != nil {
				ws.close()
				t.Fatal(err)
			}
			g := sessionGit{module: env.h.m, dir: ws.rootReal, workspace: ws, tenant: env.tenant, record: rec}
			return target, ckptDir, rec, g, ws
		}

		// 1) Under active session hold, real rewind refuses with 423 legal_hold and leaves files untouched.
		env := newEnv()
		const runRef, claim = "run-rewind-held", "osn_01a14509-fee7-7000-8000-000000000103"
		target, ckptDir, rec, g, ws := setupRewind(t, env, "turn-held", runRef, claim)
		defer ws.close()
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectSession, claim)); err != nil {
			t.Fatal(err)
		}
		mc := api.ModuleContext{Tenant: env.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}}
		if _, err := env.h.m.rewind(ctx, mc, rec, g, ckptDir, 1, "start"); !isLegalHoldErr(err) {
			t.Fatalf("rewind under session hold = %v, want 423 legal_hold", err)
		}
		if got, rerr := os.ReadFile(target); rerr != nil || !bytes.Equal(got, []byte("after-turn")) {
			t.Fatalf("held file changed: got=%q err=%v", got, rerr)
		}

		// 2) Without a hold on a fresh tenant, real rewind restores doc.txt cleanly.
		env2 := newEnv()
		target2, ckptDir2, rec2, g2, ws2 := setupRewind(t, env2, "turn-open", runRef, claim)
		defer ws2.close()
		mc2 := api.ModuleContext{Tenant: env2.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}}
		if _, err := env2.h.m.rewind(ctx, mc2, rec2, g2, ckptDir2, 1, "start"); err != nil {
			t.Fatalf("rewind without hold = %v, want nil", err)
		}
		if got, rerr := os.ReadFile(target2); rerr != nil || !bytes.Equal(got, []byte("before-turn")) {
			t.Fatalf("unheld file not rewound: got=%q err=%v", got, rerr)
		}
	})
}

func TestTerminalHistoryCorruptHeaderFailsClosedUnderHoldGate(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		histRoot := t.TempDir()
		WithTerminalHistoryRoot(histRoot)(env.h.m)
		tid := hex.EncodeToString(bytes.Repeat([]byte{0xcd}, 16))
		histPath, err := runDirUnder(histRoot, env.tenant, tid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(histPath), 0o700); err != nil {
			t.Fatal(err)
		}
		// Corrupt/truncated header (not valid JSON and missing newline).
		if err := os.WriteFile(histPath, []byte(`{"folder_ref":"truncated`), 0o600); err != nil {
			t.Fatal(err)
		}
		oldTime := time.Now().Add(-8 * 24 * time.Hour)
		if err := os.Chtimes(histPath, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		// Direct removal and startup restore must fail closed and preserve the unreadable file while holdGate != nil.
		if err := env.h.m.removeTerminalHistoryFile(context.Background(), env.tenant, histPath); err == nil {
			t.Fatal("a history whose header cannot be read was reported as removed")
		}
		if _, err := os.Stat(histPath); err != nil {
			t.Fatalf("corrupt terminal history was deleted while hold gate is active: %v", err)
		}
		env.h.m.restoreTerminals()
		if _, err := os.Stat(histPath); err != nil {
			t.Fatalf("restoreTerminals deleted corrupt terminal history while hold gate is active: %v", err)
		}
	})
}

func TestSFTPHoldRefusedFailsClosedOnLookupErrorAndHonorsUserHold(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		ctx := context.Background()
		env := newEnv()
		// 1) Workspace lookup error fails closed (503 legal_hold_unavailable), never nil.
		missingCred := &sftpCredential{
			mc:        api.ModuleContext{Tenant: env.tenant},
			folderRef: "ws-does-not-exist",
			readOnly:  false,
		}
		if err := env.h.m.sftpHoldRefused(missingCred); !isLegalHoldUnavailableErr(err) {
			t.Fatalf("sftpHoldRefused on missing workspace = %v, want 503 legal_hold_unavailable", err)
		}

		// 2) User hold blocks writable SFTP both when workspace resolves and when workspace lookup fails.
		root := t.TempDir()
		cr := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if cr.code != http.StatusCreated {
			t.Fatalf("register folder = %d %s", cr.code, cr.raw)
		}
		wsRef := cr.body["workspace_ref"].(string)
		userID := model.NewID()
		if err := holdtest.Place(ctx, env.h.st, env.tenant, holdtest.Subject(holdSubjectUser, userID.String())); err != nil {
			t.Fatal(err)
		}
		userCred := &sftpCredential{
			mc:        api.ModuleContext{Tenant: env.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: userID}},
			folderRef: wsRef,
			readOnly:  false,
		}
		if err := env.h.m.sftpHoldRefused(userCred); !isLegalHoldErr(err) {
			t.Fatalf("sftpHoldRefused under user hold = %v, want 423 legal_hold", err)
		}
		userMissingWsCred := &sftpCredential{
			mc:        api.ModuleContext{Tenant: env.tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: userID}},
			folderRef: "ws-missing-but-user-held",
			readOnly:  false,
		}
		if err := env.h.m.sftpHoldRefused(userMissingWsCred); !isLegalHoldErr(err) {
			t.Fatalf("sftpHoldRefused under user hold with missing workspace = %v, want 423 legal_hold", err)
		}
	})
}

func TestPendingSharedHomeMaskAndGiveUpHonorLegalHold(t *testing.T) {
	const secretVal = "shared-home-secret-token-998877"
	for _, tc := range []struct {
		name    string
		holdFor func(accRef string, launcherID model.ID, claimSID string) holdtest.Hold
	}{
		{
			name: "provider_account hold",
			holdFor: func(accRef string, _ model.ID, _ string) holdtest.Hold {
				return holdtest.Subject(holdSubjectProviderAccount, accRef)
			},
		},
		{
			name: "user hold",
			holdFor: func(_ string, launcherID model.ID, _ string) holdtest.Hold {
				return holdtest.Subject(holdSubjectUser, launcherID.String())
			},
		},
		{
			name: "session hold",
			holdFor: func(_ string, _ model.ID, claimSID string) holdtest.Hold {
				return holdtest.Subject(holdSubjectSession, claimSID)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
				ctx := context.Background()
				env := newEnv()
				env.h.m.UseExecutionEnvironmentRef(testEnvRef)
				dataDir := t.TempDir()
				env.h.m.rt.hookDataDir = dataDir
				env.h.m.accountsRoot = t.TempDir()
				env.h.m.rt.MaskSealer = newKeptSealer(t)

				accRef := profileRefPrefix + model.NewID().String()
				custody := accounthome.Custody{Tenant: env.tenant.String(), Environment: testEnvRef, AccountRef: accRef}
				cfgRel, err := custody.ConfigRelative()
				if err != nil {
					t.Fatal(err)
				}
				usrRel, err := custody.UserRelative()
				if err != nil {
					t.Fatal(err)
				}
				cfgAbs := filepath.Join(env.h.m.accountsRoot, filepath.FromSlash(cfgRel))
				usrAbs := filepath.Join(env.h.m.accountsRoot, filepath.FromSlash(usrRel))
				if err := os.MkdirAll(cfgAbs, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(usrAbs, 0o700); err != nil {
					t.Fatal(err)
				}
				toolFile := filepath.Join(cfgAbs, "transcript.jsonl")
				if err := os.WriteFile(toolFile, []byte(`{"token":"`+secretVal+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}

				launcherID := model.NewID()
				const sessionRunRef, claimSID = "run-on-shared-acct", "osn_01a14509-fee7-7000-8000-000000000205"
				wsID := workAPICreateWorkspace(t, env.h, env.tenant, "shared-mask-ws")
				if err := env.h.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
					profiles, err := sc.Ext(providerProfileKind)
					if err != nil {
						return err
					}
					if _, err := profiles.Create(ctx, model.Record{
						colPPRef:            accRef,
						colPPAccountName:    "Shared Account",
						colPPDisplayName:    "Shared Account",
						colPPDriver:         providerDriverClaude,
						colPPState:          ProfileActive,
						colPPEnvRef:         testEnvRef,
						colPPHomeSlot:       activeHomeSlot(testEnvRef, providerDriverClaude, cfgAbs),
						colPPHomeMode:       AccountHomeManaged,
						colPPConfigHome:     cfgAbs,
						colPPUserHome:       usrAbs,
						colPPHomeGeneration: int64(1),
						colPPIsolationLevel: AccountIsolationShared,
						colPPAuthSource:     AuthSourceAccountHome,
					}); err != nil {
						return err
					}
					runs, err := sc.Ext(runKind)
					if err != nil {
						return err
					}
					_, err = runs.Create(ctx, model.Record{
						colRunRef:              sessionRunRef,
						colState:               stateStopped,
						colTransport:           string(TransportStreamJSON),
						colPermissionMode:      "default",
						colIsolation:           string(IsolationNative),
						colLastEventSeq:        int64(0),
						colRunAuthzWorkspaceID: wsID.String(),
						colRunProfileID:        accRef,
						colRunLauncherUserID:   launcherID.String(),
						colRunClaimSID:         claimSID,
					})
					return err
				}); err != nil {
					t.Fatal(err)
				}

				// Keep a pending shared-home mask (Listed == forwardedValuesByHandRun).
				if !env.h.m.keepPendingMask(ctx, env.tenant, forwardedValuesByHandRun, []string{toolFile}, []string{secretVal}) {
					t.Fatal("keepPendingMask returned false")
				}
				dirs := env.h.m.accountDirsOf(env.tenant, forwardedValuesByHandRun)
				if len(dirs) != 1 {
					t.Fatalf("accountDirsOf = %v, want 1 dir", dirs)
				}

				if err := holdtest.Place(ctx, env.h.st, env.tenant, tc.holdFor(accRef, launcherID, claimSID)); err != nil {
					t.Fatal(err)
				}

				// 1) maskLeftToolFiles must refuse under the hold and leave toolFile untouched.
				if ok := env.h.m.maskLeftToolFiles(dirs[0]); ok {
					t.Fatalf("maskLeftToolFiles under %s = true, want false", tc.name)
				}
				if got, err := os.ReadFile(toolFile); err != nil || !bytes.Contains(got, []byte(secretVal)) {
					t.Fatalf("maskLeftToolFiles modified held file under %s: got=%q err=%v", tc.name, got, err)
				}

				// 2) GiveUpRunMask must refuse with 423 legal_hold and keep both manifest and toolFile intact.
				if _, err := env.h.m.GiveUpRunMask(ctx, env.tenant, forwardedValuesByHandRun, false); !isLegalHoldErr(err) {
					t.Fatalf("GiveUpRunMask under %s = %v, want 423 legal_hold", tc.name, err)
				}
				if _, err := os.Stat(filepath.Join(dirs[0], toolFilesManifestName)); err != nil {
					t.Fatalf("manifest removed under %s: %v", tc.name, err)
				}
				if got, err := os.ReadFile(toolFile); err != nil || !bytes.Contains(got, []byte(secretVal)) {
					t.Fatalf("GiveUpRunMask modified held file under %s: got=%q err=%v", tc.name, got, err)
				}
			})
		})
	}

	t.Run("unresolvable ownership fails closed", func(t *testing.T) {
		holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
			ctx := context.Background()
			env := newEnv()
			// Local environment unset => shared profile ownership cannot be resolved.
			err := env.h.m.guardSharedHomesHold(ctx, env.tenant, forwardedValuesByHandRun, []string{"/nonexistent/shared/home/file"}, "the tool's files", "held")
			if !isLegalHoldUnavailableErr(err) {
				t.Fatalf("guardSharedHomesHold with unresolvable ownership = %v, want 503 legal_hold_unavailable", err)
			}
		})
	})
}
