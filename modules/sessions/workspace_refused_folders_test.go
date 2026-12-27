// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The registered folders the rule refuses are named: each folder already registered that touches
// the server's data or another organization's folder, with the sentence its uses get, and no
// folder that is used. When the serving engine starts it writes each one to its log; an
// offline command (no tenants named for serving) writes nothing.
func TestTheRefusedFoldersAreNamedAndLoggedWhenTheEngineStarts(t *testing.T) {
	n := newOverlapNode(t)
	inRun := filepath.Join(n.data, "run", "kept")
	n.storedFolder(t, inRun)
	n.storedFolder(t, filepath.Join(n.data, "workspaces", "arnela-u", "legal"))
	shared := filepath.Join(n.data, "workspaces", "arnela-u", "shared")
	n.mustRegisterIn(t, n.other, filepath.Join(shared, "theirs"))
	n.storedFolder(t, shared)

	refused, err := n.h.m.RefusedFolders(t.Context(), []model.TenantID{n.tenant, n.other})
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, f := range refused {
		paths[f.Path] = f.Reason
	}
	for root, want := range map[string]string{inRun: filepath.Join(n.data, "run"), shared: "another organization or person"} {
		if reason, ok := paths[root]; !ok || !strings.Contains(reason, want) || !strings.Contains(reason, "register the new path") {
			t.Error("expected folder refusal and registration guidance were missing")
		}
	}
	if _, ok := paths[filepath.Join(n.data, "workspaces", "arnela-u", "legal")]; ok {
		t.Error("a usable folder appeared in the refused folder list")
	}

	var logs bytes.Buffer
	n.h.m.log = slog.New(slog.NewTextHandler(&logs, nil))
	n.h.m.nameRefusedFolders(t.Context(), n.h.m.ApprovalRecoveryTenants)
	if logs.Len() != 0 {
		t.Fatal("offline folder inventory wrote a boot finding")
	}
	n.h.m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{n.tenant, n.other}, nil
	}
	n.h.m.nameRefusedFolders(t.Context(), n.h.m.ApprovalRecoveryTenants)
	for _, root := range []string{inRun, shared} {
		if !strings.Contains(logs.String(), root) {
			t.Error("boot log omitted the expected refused folder")
		}
	}
	if strings.Contains(logs.String(), "path="+filepath.Join(n.data, "workspaces", "arnela-u", "legal")) {
		t.Error("boot log included a usable folder")
	}
}

func TestUnmarkedPersonalFolderIsDeniedAndDiagnosedByReference(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	ctx, m := t.Context(), n.h.m
	area := filepath.Join(n.data, "personal-files")
	if err := m.UsePersonalFilesRoot(area); err != nil {
		t.Fatal(err)
	}
	who := n.h.do(http.MethodGet, "/v1/auth/whoami", n.admin, nil)
	person, err := model.ParseID(who.body["user_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(personalTenantDir(area, n.tenant), person.String())
	ref := n.storedFolder(t, root)
	row, err := m.loadWorkspaceRec(ctx, n.tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	id := recordID(row)
	if err := m.Data.Mutate(ctx, n.tenant, func(sc store.Scope) error {
		r, err := sc.Resources().Get(ctx, id)
		if err != nil {
			return err
		}
		r.Owner = "user:" + person.String()
		_, err = sc.Resources().Update(ctx, r)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ensurePersonalFolder(ctx, n.tenant, auth.Principal{UserID: person}); err == nil {
		t.Fatal("an administrator-assigned registration was adopted as My files")
	}
	const want = "A database carried over from development is unsupported."
	assertDiagnosis := func(surface, msg string) {
		t.Helper()
		if !strings.Contains(msg, ref) || !strings.Contains(msg, want) || !strings.Contains(msg, "integrity finding") ||
			strings.Contains(msg, root) || strings.Contains(msg, "contract.txt") || strings.Contains(msg, "the contract") {
			t.Fatalf("folder %s %s diagnosis lacked the required explanation or exposed private data", ref, surface)
		}
	}
	for _, suffix := range []string{"", "?pagination=cursor&limit=1"} {
		r := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces"+suffix, n.admin, tenantHdr(n.tenant))
		if r.code != http.StatusOK || strings.Contains(r.raw, ref) {
			t.Fatalf("folder %s listing returned %d or included an unusable folder", ref, r.code)
		}
	}
	r := n.use(http.MethodGet, ref, "/files")
	if r.code != http.StatusConflict {
		t.Fatalf("folder use returned %d", r.code)
	}
	assertDiagnosis("file use", r.raw)
	reason, err := m.FolderGrantRefusal(ctx, n.tenant, id.String())
	if err != nil {
		t.Fatal(err)
	}
	assertDiagnosis("grant", reason)
	findings, err := m.RefusedFolders(ctx, []model.TenantID{n.tenant})
	if err != nil || len(findings) != 1 || !findings[0].Integrity || findings[0].Ref != ref || findings[0].Path != "" || findings[0].Name != "" {
		t.Fatalf("folder %s did not produce exactly one reference-only integrity finding", ref)
	}
	var logs bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&logs, nil))
	m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{n.tenant}, nil }
	m.nameRefusedFolders(ctx, m.ApprovalRecoveryTenants)
	assertDiagnosis("boot", logs.String())
	after, err := m.loadWorkspaceRec(ctx, n.tenant, ref)
	if err != nil || after.Int(model.ColVersion) != row.Int(model.ColVersion) || after.String(colWsPersonalRoot) != "" {
		t.Fatalf("folder %s registration changed or could not be read after diagnosis", ref)
	}
	contents, err := os.ReadFile(filepath.Join(root, "contract.txt"))
	if err != nil || string(contents) != "the contract" {
		t.Fatal("checking the registration changed the fixture file")
	}
}

func TestPersonalAllocationRemainsBoundToItsPathAfterOwnershipTransfer(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	ctx, m := t.Context(), n.h.m
	if err := m.UsePersonalFilesRoot(filepath.Join(n.data, "personal-files")); err != nil {
		t.Fatal(err)
	}
	person := func(token string) model.ID {
		t.Helper()
		who := n.h.do(http.MethodGet, "/v1/auth/whoami", token, nil)
		id, err := model.ParseID(who.body["user_id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	from := person(n.admin)
	recipient := n.h.userToken(n.admin, n.tenant, "recipient@folders.test", auth.RoleAdmin)
	to := person(recipient)
	ref, err := m.ensurePersonalFolder(ctx, n.tenant, auth.Principal{UserID: from})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := m.getWorkspace(ctx, n.tenant, ref)
	if err != nil || initial.personalRoot == "" || initial.personalRoot != initial.RootPath {
		t.Fatalf("missing allocation: %v", err)
	}
	inventory, err := m.OwnershipInventory(ctx, n.tenant, from)
	if err != nil {
		t.Fatal(err)
	}
	actor := WorkPrincipal{Actor: "user:" + from.String(), ActorKind: model.ActorUser, ActorRef: from.String(), Admin: true}
	prepared, err := m.PrepareOwnershipTransfer(ctx, n.tenant, actor, from, to, inventory.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.h.st.Mutate(ctx, n.tenant, func(sc store.Scope) error { return m.ApplyOwnershipTransfer(ctx, n.tenant, sc, prepared) }); err != nil {
		t.Fatal(err)
	}
	after, err := m.getWorkspace(ctx, n.tenant, ref)
	if err != nil || after.personalRoot != initial.RootPath {
		t.Fatalf("transfer changed the original allocation: %v", err)
	}
	ws, err := m.resolveWorkspace(ctx, n.tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	ws.close()
	if reason, err := m.FolderGrantRefusal(ctx, n.tenant, initial.ResourceID.String()); err != nil || reason != "" {
		t.Fatalf("transferred folder %s failed the grant check", ref)
	}
	replacement, err := m.ensurePersonalFolder(ctx, n.tenant, auth.Principal{UserID: from})
	if err != nil || replacement == ref || replacement == "" {
		t.Fatalf("could not allocate a distinct folder after transfer: %v", err)
	}
	if r := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files", recipient, tenantHdr(n.tenant)); r.code != http.StatusOK {
		t.Fatalf("opening transferred folder %s returned %d for its recipient", ref, r.code)
	}
	originalOwner := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files", n.admin, tenantHdr(n.tenant))
	if originalOwner.code != http.StatusNotFound {
		t.Fatalf("former owner's folder use returned %d", originalOwner.code)
	}
	if err := m.Data.Mutate(ctx, n.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		row, err := repo.Get(ctx, initial.ResourceID)
		if err != nil {
			return err
		}
		row[colWsRootPath] = filepath.Join(initial.RootPath, "moved")
		_, err = repo.Update(ctx, row)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if reason, err := m.FolderGrantRefusal(ctx, n.tenant, initial.ResourceID.String()); err != nil || !strings.Contains(reason, "integrity finding") {
		t.Fatalf("folder %s with a changed path lacked an integrity refusal", ref)
	}
}
