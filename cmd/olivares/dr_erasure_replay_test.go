// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// bootedHarness drives a boot() engine on a real data dir through its own HTTP
// handler, with the e2e helpers: the setup token, the first admin and a tenant.
func bootedHarness(t *testing.T, eng *engine, dir string) *harness {
	t.Helper()
	h := administratorHarness(t, eng, dir)
	h.tenantA = h.createOrg("Acme", "acme")
	return h
}

// administratorHarness is the same with no organization, for a store that has its own.
func administratorHarness(t *testing.T, eng *engine, dir string) *harness {
	t.Helper()
	h := &harness{t: t, h: eng.api.Handler(), st: eng.store, authr: eng.authr}
	tok, _, err := secure.NewSetupToken(filepath.Join(dir, "setup.token")).Ensure()
	if err != nil {
		t.Fatalf("setup token: %v", err)
	}
	if code, raw := h.req("POST", "/v1/setup", "", "", map[string]any{
		"token": tok, "email": "admin@replay.test", "password": "supersecret-replay",
	}); code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	h.adminToken = h.login(t, "admin@replay.test", "supersecret-replay")
	return h
}

func (h *harness) login(t *testing.T, email, password string) string {
	t.Helper()
	var login struct {
		Token string `json:"token"`
	}
	if code := h.reqInto("POST", "/v1/auth/login", "", "", map[string]any{
		"email": email, "password": password,
	}, &login); code != http.StatusOK || login.Token == "" {
		t.Fatalf("login %s = %d", email, code)
	}
	h.stepUp(login.Token)
	return login.Token
}

// excludedIn reports whether the store in dir keeps the erased person out: excluded from the tenant,
// and out of their account. Every ledger must still verify there.
func excludedIn(t *testing.T, dir string, tenant model.TenantID, user model.ID) bool {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := context.Background()
	eng, err := drBoot(ctx, drFlags{dataDir: dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatalf("boot %s: %v", dir, err)
	}
	defer func() { _ = eng.Close() }()
	excluded, err := eng.authr.SubjectExcluded(ctx, tenant, user)
	if err != nil {
		t.Fatalf("subject excluded: %v", err)
	}
	for _, id := range []model.TenantID{tenant, model.SystemTenantID} {
		if err := eng.store.View(ctx, id, func(sc store.Scope) error {
			v, err := sc.Audit().Verify(ctx, 0)
			if err == nil && !v.OK {
				t.Errorf("audit chain of %s does not verify: %s", id, v.Reason)
			}
			return err
		}); err != nil {
			t.Fatalf("verify chain of %s: %v", id, err)
		}
	}
	return excluded && auth.AccountErased(storedUser(t, eng.store, user))
}

// readableInStore fails the test when words can be read in the store's files in dir, wherever in
// them they are: that is what a person who can read the data directory sees.
func readableInStore(t *testing.T, dir, words string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "olivares.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no store file in %s: %v", dir, err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if n := bytes.Count(bytes.ToLower(raw), []byte(strings.ToLower(words))); n > 0 {
			t.Errorf("%s still holds %q %d time(s)", filepath.Base(file), words, n)
		}
	}
}

// erasedEstate is a data dir whose tenant member was erased after bundle was taken.
type erasedEstate struct {
	dir, bundle, passFile string
	// beforeErasure is a copy of the store taken with the bundle.
	beforeErasure string
	tenant        model.TenantID
	subject       model.ID
}

// eraseFunc erases the tenant member email on the engine h drives, whose data dir is
// dataDir, after the backup.
type eraseFunc func(t *testing.T, h *harness, eng *engine, dataDir string, tenant model.TenantID, subject model.ID, email string, approvers ...string)

func newErasedEstate(t *testing.T, erase eraseFunc) erasedEstate {
	t.Helper()
	ctx := context.Background()
	e := erasedEstate{dir: t.TempDir()}

	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: e.dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	h := bootedHarness(t, eng, e.dir)
	var subject struct {
		ID string `json:"id"`
	}
	if code := h.reqInto("POST", "/v1/users", h.adminToken, "", map[string]any{
		"email": "maria@replay.test", "password": strings.Repeat("s", 16), "tenant": h.tenantA, "role": "viewer",
	}, &subject); code != http.StatusCreated || subject.ID == "" {
		t.Fatalf("create subject = %d", code)
	}
	e.subject = model.ID(subject.ID)
	_, approverB := h.createApprover(t, "approver-b@replay.test")
	_, approverC := h.createApprover(t, "approver-c@replay.test")
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	e.tenant = tenantAID(t, h)
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	e.passFile = filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(e.passFile, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.bundle = filepath.Join(t.TempDir(), "before-erasure.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", e.dir, "--engine", "sqlite", "--out", e.bundle, "--passphrase-file", e.passFile); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	e.beforeErasure = filepath.Join(t.TempDir(), "olivares.db")
	if err := dr.CopyFile(filepath.Join(e.dir, "olivares.db"), e.beforeErasure); err != nil {
		t.Fatal(err)
	}

	prepareCompositionTestBoot(t)
	eng, err = boot(ctx, bootConfig{DataDir: e.dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("reboot: %v", err)
	}
	h.h, h.st, h.authr = eng.api.Handler(), eng.store, eng.authr
	erase(t, h, eng, e.dir, e.tenant, e.subject, "maria@replay.test", approverB, approverC)
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !excludedIn(t, e.dir, e.tenant, e.subject) {
		t.Fatal("the erasure did not remove the subject from the tenant")
	}
	tombs, err := os.ReadFile(filepath.Join(e.dir, erasureTombstoneFile))
	if err != nil || strings.Count(string(tombs), "\n") != 1 {
		t.Fatalf("tombstone log = %q err=%v, want one line", tombs, err)
	}
	if strings.Contains(string(tombs), "maria") {
		t.Fatalf("the tombstone log holds the subject in clear: %s", tombs)
	}
	return e
}

// A person erased after the backup was taken must not come back when that
// backup is restored: the restore reapplies the erasure, says so, and the
// chain still verifies. Backup and restore are every edition's and so is the right of an erased
// person to stay erased: the engine that
// restores here carries no compliance module in a Community build, and the
// erasure is the one a Business engine leaves (its tombstone and its account
// leg), recorded through the stored records every edition keeps.
func TestDRRestoreReappliesAnErasureTheBackupPredates(t *testing.T) {
	prevVersion := version
	version = "1.9.0" // the DR manifest refuses an unstamped producer (TestDRBackupVerifyRestoreCLI)
	t.Cleanup(func() { version = prevVersion })
	for _, mode := range []string{"--force", "--in-place"} {
		t.Run(mode, func(t *testing.T) {
			e := newErasedEstate(t, eraseAsStored)
			out, err := runDR(t, "restore", "--in", e.bundle, "--data-dir", e.dir, "--engine", "sqlite",
				"--passphrase-file", e.passFile, mode, "--operator", "dpo@replay.test", "--reason", "INC-RESTORE")
			if err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			if !strings.Contains(out, "erasure replay: 1 reapplied, 0 already in the backup") {
				t.Errorf("the restore report does not say the erasure was reapplied:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(e.dir, dr.ErasureReplayMarker)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the replay marker is still there after a complete replay: %v", err)
			}
			// The bundle holds the person's row; the store the restore leaves holds none of it.
			readableInStore(t, e.dir, "maria@replay.test")
			if !excludedIn(t, e.dir, e.tenant, e.subject) {
				t.Fatal("the erased subject came back with the restore")
			}
		})
	}
}

// The console restore promotes the store and leaves only the marker: the serve
// boot that loads the estate applies the erasure before it serves, in every
// edition.
func TestServeBootReappliesAnErasureAfterAConsoleRestore(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	e := newErasedEstate(t, eraseAsStored)
	// What runRestore leaves (core/api/dr_handler.go): the marker, then the store.
	if err := dr.MarkErasureReplay(e.dir); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(filepath.Join(e.dir, "olivares.db"+suffix)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	restored := filepath.Join(e.dir, "olivares.db")
	if err := dr.CopyFile(e.beforeErasure, restored); err != nil {
		t.Fatal(err)
	}
	// Text of the person that a version before this one deleted and left in the file's free pages.
	const leftover = "maria@replay.test told the assistant"
	raw, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	tamperExec(t, raw, "PRAGMA secure_delete = OFF")
	tamperExec(t, raw, "CREATE TABLE deleted_before (words TEXT)")
	for i := range 200 {
		tamperExec(t, raw, "INSERT INTO deleted_before VALUES (?)", strings.Repeat(fmt.Sprintf("%s, part %d. ", leftover, i), 40))
	}
	tamperExec(t, raw, "DROP TABLE deleted_before")
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if before, err := os.ReadFile(restored); err != nil || !bytes.Contains(before, []byte(leftover)) {
		t.Fatalf("the restored store does not hold the text to clear (%v): this test would prove nothing", err)
	}

	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: e.dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("serve boot after the restore: %v", err)
	}
	// Read while the engine runs, as its data directory is on a server.
	readableInStore(t, e.dir, "maria@replay.test")
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !excludedIn(t, e.dir, e.tenant, e.subject) {
		t.Fatal("the erased subject came back after the console restore and the restart")
	}
	if _, err := os.Stat(filepath.Join(e.dir, dr.ErasureReplayMarker)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the replay marker is still there after the boot replayed: %v", err)
	}
}

// eraseAsStored leaves what a completed erasure of a user leaves outside the
// governed workflow: the account leg on the live store and the tombstone in the
// data dir, through the stored records (modules/schema/compliance) and the
// composition's account eraser, which every edition carries.
func eraseAsStored(t *testing.T, _ *harness, eng *engine, dataDir string, tenant model.TenantID, subject model.ID, email string, _ ...string) {
	t.Helper()
	ctx := context.Background()
	accounts := &accountEraserAdapter{log: discardLogger()}
	accounts.use(eng.store, eng.authr)
	refs := []string{email, "user:" + subject.String()}
	if out, err := accounts.EraseAccount(ctx, tenant, refs, "user:dpo", "user"); err != nil || out.Erased != 1 || !strings.Contains(out.Detail, accountAnonymizedNote) {
		t.Fatalf("account leg = %+v err=%v, want the account, which no other organization holds, anonymized", out, err)
	}
	records := complianceschema.NewRecords(nil, nil, accounts, &erasureTombstoneLog{dir: dataDir})
	key := complianceschema.SubjectKey{ID: model.NewID(), Kind: complianceschema.ErasureSubjectUser, Ref: email, Aliases: refs[1:]}
	if err := records.RecordTombstone(tenant, model.NewID(), key, complianceschema.AffectedClasses(key.Kind)); err != nil {
		t.Fatalf("record the tombstone: %v", err)
	}
}
