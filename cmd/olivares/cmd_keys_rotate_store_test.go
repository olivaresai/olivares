// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// `olivares keys rotate-store`: IT changes the key the secret
// store seals under, with the engine stopped. These tests pin what the product
// promises about it, independently of the command's own names: the files, the flags
// and the record's action are spelled here as IT and the verifier meet them.
const (
	rotateStoreKeyFileName     = "secret-store.key"
	rotateStoreNextKeyFileName = "secret-store-next.key"
	rotateStoreRecordAction    = "secret.store_key.rotate"
	rotateStoreNoBackup        = "--no-backup-risk-losing-every-secret"
	rotateStoreConfirmNodes    = "--confirm-every-node-gets-the-next-key"
	rotateStorePGMaintenance   = "ARCH_ROTATE_STORE_MAINTENANCE"
)

// The variables of the helper process an interruption test ends (dbinit_rerun_test.go
// has the same shape): where to stop, the file that says it got there, the command.
const (
	rotateStoreChildStopAtEnv = "OLIVARES_TEST_ROTATE_STORE_STOP_AT"
	rotateStoreChildReadyEnv  = "OLIVARES_TEST_ROTATE_STORE_READY"
	rotateStoreChildArgsEnv   = "OLIVARES_TEST_ROTATE_STORE_ARGS"
	// The helper process of a PostgreSQL leg stands in for the backup check too.
	rotateStoreChildPGBackupEnv = "OLIVARES_TEST_ROTATE_STORE_PG_BACKUP_STAND_IN"
)

// rotateSecret is one stored secret of the estate and the value it must still open
// to. A vault item seals a document, so its value is looked for inside what opens.
type rotateSecret struct {
	kind  string
	scope model.TenantID
	name  string
	value string
	vault bool
}

// rotateEstate is a data directory with one stored secret of each kind, on SQLite or
// on the PostgreSQL the lab provides.
type rotateEstate struct {
	dir      string
	postgres bool
	secrets  []rotateSecret
}

// onRotateStores runs fn on a SQLite estate and on a PostgreSQL one. The PostgreSQL
// leg skips, by name, where no server is configured.
func onRotateStores(t *testing.T, fn func(t *testing.T, e *rotateEstate)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, newRotateEstate(t, false)) })
	t.Run("postgresql", func(t *testing.T) { fn(t, newRotateEstate(t, true)) })
}

func newRotateEstate(t *testing.T, postgres bool) *rotateEstate {
	t.Helper()
	clearSealerKeyEnv(t)
	e := &rotateEstate{postgres: postgres}
	if postgres {
		maintenance := pgMaintenanceForTest(t, rotateStorePGMaintenance)
		e.dir = filepath.Join(t.TempDir(), "estate")
		// The lab's PostgreSQL keeps its data in memory: a database per estate that
		// outlived its test filled it. Registered before db init, so a failed init
		// is cleaned up too.
		t.Cleanup(func() { dropRotateEstateDatabase(maintenance, e.dir) })
		if out, err := runDB(t, "init", "--superuser-dsn", "env:"+rotateStorePGMaintenance, "--data-dir", e.dir); err != nil {
			t.Fatalf("db init: %v\n%s", err, out)
		}
		standInForPostgresBackupCheck(t)
		t.Setenv(rotateStoreChildPGBackupEnv, "1")
	} else {
		e.dir = t.TempDir()
		seedDataDir(t, e.dir)
	}
	e.seed(t)
	return e
}

// dropRotateEstateDatabase removes the database `db init` provisioned for the estate
// in dir, named by the application DSN it saved there. Best effort: a database it
// cannot name or drop is the lab's to remove with the server.
func dropRotateEstateDatabase(maintenance, dir string) {
	raw, err := os.ReadFile(filepath.Join(dir, "postgres", "app.dsn"))
	if err != nil {
		return
	}
	app, err := url.Parse(strings.TrimSpace(string(raw)))
	if err != nil {
		return
	}
	name := strings.TrimPrefix(app.Path, "/")
	if name == "" || strings.ContainsAny(name, `"\`) {
		return
	}
	db, err := sql.Open("pgx", maintenance)
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()
	_, _ = db.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
}

// boot opens the estate as a start of the engine does, short of serving.
func (e *rotateEstate) boot(t *testing.T) *engine {
	t.Helper()
	prepareCompositionTestBoot(t)
	resetBootProcessScope(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: e.dir, Version: version, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("start on %s: %v", e.dir, err)
	}
	return eng
}

// seed stores one secret of each kind the product keeps in the sealed store.
func (e *rotateEstate) seed(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, err := sys.CreateOrg(ctx, model.Org{Name: "Contabilidad", Slug: "contabilidad", Status: model.StatusActive})
		tenant = o.TenantID
		return err
	}); err != nil {
		t.Fatalf("create the organization: %v", err)
	}
	actor, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "fixture", Via: viaCLISecrets, Reason: "seed the estate"})
	if err != nil {
		t.Fatal(err)
	}
	person, folder := model.NewID().String(), model.NewID().String()
	e.secrets = []rotateSecret{
		{kind: "deployment-wide secret", scope: auth.GlobalSecretScope, name: "ops/deploy-token"},
		{kind: "secret that agents use", scope: tenant, name: "env/FACTURAS_TOKEN"},
		{kind: "MCP credential", scope: tenant, name: "mcp/github"},
		{kind: "session credential", scope: tenant, name: "credential/claude"},
		{kind: "connection credential", scope: auth.GlobalSecretScope, name: "connection/conta"},
		{kind: "git-host credential", scope: auth.GlobalSecretScope, name: "git-host/github.example"},
		{kind: "provider key", scope: tenant, name: "sessions/provider/anthropic-contabilidad"},
		{kind: "personal vault item", scope: tenant, name: "vault/" + person + "/bank", vault: true},
		{kind: "shared vault item", scope: tenant, name: "vault/" + folder + "/wifi", vault: true},
	}
	for i := range e.secrets {
		s := &e.secrets[i]
		s.value = "planted-secret-" + strconv.Itoa(i) + "-" + model.NewID().String()
		switch {
		case s.vault:
			_, err = eng.secretStore.PutVault(ctx, actor, s.scope, s.name, auth.VaultItem{Type: auth.VaultLogin, Username: "ana", Password: s.value}, s.kind)
		case s.kind == "provider key":
			_, err = providerSecretVault{store: eng.secretStore}.Seal(ctx, actor, s.scope, s.name, []byte(s.value))
		default:
			_, err = eng.secretStore.Put(ctx, actor, s.scope, s.name, s.value, s.kind)
		}
		if err != nil {
			t.Fatalf("store the %s %s: %v", s.kind, s.name, err)
		}
	}
}

// keyFile is the content of a key file of the estate: what IT copies to keep a key.
func (e *rotateEstate) keyFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return b
}

func (e *rotateEstate) hasFile(name string) bool {
	_, err := os.Lstat(filepath.Join(e.dir, name))
	return err == nil
}

// rotateSealerFromKeyFile builds the store's sealer over a copy of a key file, the
// way an engine given that key builds it.
func rotateSealerFromKeyFile(t *testing.T, keyFile []byte) auth.SecretSealer {
	t.Helper()
	sealer, err := newSecretSealer(t.TempDir(), func(name string) string {
		if name == secretStoreKeyEnv {
			return strings.TrimSpace(string(keyFile))
		}
		return ""
	})
	if err != nil {
		t.Fatalf("build a sealer over a copy of the key: %v", err)
	}
	return sealer
}

// rows reads every stored secret as the database holds it. A row whose name no
// secret can have is not a stored secret (the check value of the store's key).
func (e *rotateEstate) rows(t *testing.T) []model.SecretEntry {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	var rows []model.SecretEntry
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		page, _, err := as.Secrets().List(ctx, model.Query{Limit: 1000})
		for _, row := range page {
			if auth.ValidateSecretName(row.Name) == "" {
				rows = append(rows, row)
			}
		}
		return err
	}); err != nil {
		t.Fatalf("read the stored secrets: %v", err)
	}
	if len(rows) < len(e.secrets) {
		t.Fatalf("the store holds %d secrets, fewer than the %d the estate stored", len(rows), len(e.secrets))
	}
	return rows
}

// opensEverySecret fails unless every stored row opens under the key, and every
// secret of the estate opens to the value it was stored with.
func (e *rotateEstate) opensEverySecret(t *testing.T, keyFile []byte, which string) {
	t.Helper()
	ctx := context.Background()
	sealer := rotateSealerFromKeyFile(t, keyFile)
	opened := map[string][]byte{}
	for _, row := range e.rows(t) {
		value, err := sealer.Open(ctx, row.Scope, row.ValueSealed)
		if err != nil {
			t.Errorf("%s does not open %q: %v", which, row.Name, err)
			continue
		}
		opened[row.Scope.String()+"|"+row.Name] = value
	}
	for _, s := range e.secrets {
		value, ok := opened[s.scope.String()+"|"+s.name]
		switch {
		case !ok:
			t.Errorf("the %s %q is not among what %s opens", s.kind, s.name, which)
		case s.vault && !bytes.Contains(value, []byte(s.value)):
			t.Errorf("the %s %q opened to another document than the one stored", s.kind, s.name)
		case !s.vault && string(value) != s.value:
			t.Errorf("the %s %q opened to another value than the one stored", s.kind, s.name)
		}
	}
}

// opensEverySecretExcept fails unless the key opens every stored row but the one
// named except, which it was never expected to open.
func (e *rotateEstate) opensEverySecretExcept(t *testing.T, keyFile []byte, except string) {
	t.Helper()
	ctx := context.Background()
	sealer := rotateSealerFromKeyFile(t, keyFile)
	for _, row := range e.rows(t) {
		_, err := sealer.Open(ctx, row.Scope, row.ValueSealed)
		if row.Name == except && err == nil {
			t.Errorf("%q opens with the key in effect, so the fixture did not seal it elsewhere", row.Name)
		}
		if row.Name != except && err != nil {
			t.Errorf("after the refusal %q no longer opens with the key in effect: %v", row.Name, err)
		}
	}
}

// opensNothing fails if the key opens any stored row.
func (e *rotateEstate) opensNothing(t *testing.T, keyFile []byte, which string) {
	t.Helper()
	ctx := context.Background()
	sealer := rotateSealerFromKeyFile(t, keyFile)
	for _, row := range e.rows(t) {
		if _, err := sealer.Open(ctx, row.Scope, row.ValueSealed); err == nil {
			t.Errorf("%s still opens %q", which, row.Name)
		}
	}
}

// engineOpensEverySecret starts the engine on the estate and reads each secret
// through the store the product uses (a vault item is revealed, as its owner would).
func (e *rotateEstate) engineOpensEverySecret(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	if !eng.secretStore.SealerWired() {
		t.Fatal("the engine started without a sealer for the secret store")
	}
	reader, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "fixture", Via: viaCLISecrets, Reason: "read back"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range e.secrets {
		var value []byte
		if s.vault {
			value, err = eng.secretStore.Reveal(ctx, reader, s.scope, s.name)
		} else {
			value, err = eng.secretStore.Resolve(ctx, s.scope, s.name)
		}
		if err != nil {
			t.Errorf("the engine does not open the %s %q: %v", s.kind, s.name, err)
			continue
		}
		if !bytes.Contains(value, []byte(s.value)) {
			t.Errorf("the engine opened the %s %q to another value than the one stored", s.kind, s.name)
		}
	}
}

// engineOpensNoSecret starts the engine on the estate and fails unless its store is
// closed: no sealer, so nothing is opened and nothing can be written.
func (e *rotateEstate) engineOpensNoSecret(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if _, err := newSecretSealer(e.dir, func(string) string { return "" }); err == nil ||
		!strings.Contains(err.Error(), "olivares keys rotate-store") {
		t.Errorf("a start beside an interrupted rotation built a sealer, or did not name the command: %v", err)
	}
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	if eng.secretStore.SealerWired() {
		t.Fatal("the engine started with a sealer beside an interrupted rotation")
	}
	actor, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "fixture", Via: viaCLISecrets, Reason: "must be refused"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range e.secrets {
		if _, err := eng.secretStore.Resolve(ctx, s.scope, s.name); !errors.Is(err, auth.ErrNoSecretSealer) && !errors.Is(err, auth.ErrBadSecretName) {
			t.Errorf("the engine answered for the %s %q beside an interrupted rotation: %v", s.kind, s.name, err)
		}
	}
	if _, err := eng.secretStore.Put(ctx, actor, auth.GlobalSecretScope, "ops/written-meanwhile", "must not be sealed", ""); !errors.Is(err, auth.ErrNoSecretSealer) {
		t.Errorf("the engine sealed a new secret beside an interrupted rotation: %v", err)
	}
}

// record returns the record's entries of a rotation of the store's key, each with
// its meta. A walk of the record carries no meta (the stored canonical string is
// the authority), so the meta is read through the store's canonical walker.
func (e *rotateEstate) record(t *testing.T) []model.AuditEvent {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	var events []model.AuditEvent
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != rotateStoreRecordAction {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			events = append(events, ev)
			return nil
		})
	}); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return events
}

// recordVerifies fails unless `olivares audit verify` passes on the chain the
// rotation wrote to.
func (e *rotateEstate) recordVerifies(t *testing.T) {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	out, err := runCLI(t, "audit", "verify", "--data-dir", e.dir, "--tenant", model.SystemTenantID.String())
	if err != nil {
		t.Fatalf("audit verify after the rotation: %v\n%s", err, out)
	}
}

// backup takes a backup of the estate, as `olivares dr backup` writes it.
func (e *rotateEstate) backup(t *testing.T, passFile, name string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), name+".drbundle")
	if out, err := runDR(t, "backup", "--data-dir", e.dir, "--out", bundle, "--passphrase-file", passFile); err != nil {
		t.Fatalf("backup %s: %v\n%s", name, err, out)
	}
	return bundle
}

// rotateArgs is the command IT runs on this estate. SQLite takes a real backup
// first. A PostgreSQL bundle needs pg_dump of the server's major and a role that
// reads past row-level security, which the leg's estate does not have, so the
// PostgreSQL leg names a bundle the stand-in for the check accepts
// (standInForPostgresBackupCheck); the check itself is tested on SQLite.
func (e *rotateEstate) rotateArgs(t *testing.T) []string {
	t.Helper()
	args := []string{"keys", "rotate-store", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "scheduled rotation"}
	pf := l3Passphrase(t)
	if e.postgres {
		return append(args, "--backup", filepath.Join(t.TempDir(), "before-rotation.drbundle"), "--passphrase-file", pf)
	}
	return append(args, "--backup", e.backup(t, pf, "before-rotation"), "--passphrase-file", pf)
}

// standInForPostgresBackupCheck replaces the check of the backup named with
// --backup for the rest of the test: the bundle is taken as checked, made now, with
// its ledger not restored. Without --backup the real check refuses, as it does.
func standInForPostgresBackupCheck(t *testing.T) {
	t.Helper()
	check := rotateStoreCheckBackup
	t.Cleanup(func() { rotateStoreCheckBackup = check })
	rotateStoreCheckBackup = func(r *rotateStoreRun, ctx context.Context, needsKeyFile bool) (rotateStoreBackup, error) {
		if r.f.backup == "" {
			return check(r, ctx, needsKeyFile)
		}
		return rotateStoreBackup{path: r.f.backup, madeAt: time.Now().UTC().Format(time.RFC3339)}, nil
	}
}

// runRotateStore runs the real root command, one invocation as one process would.
func runRotateStore(t *testing.T, args ...string) (string, error) {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	return runCLI(t, args...)
}

// unchanged fails unless the estate still stands on the key it had: the key file is
// the same, no next key lies beside it, every secret opens with it and the record
// holds no rotation.
func (e *rotateEstate) unchanged(t *testing.T, keyBefore []byte) {
	t.Helper()
	if got := e.keyFile(t, rotateStoreKeyFileName); !bytes.Equal(got, keyBefore) {
		t.Error("the store's key file changed")
	}
	if e.hasFile(rotateStoreNextKeyFileName) {
		t.Errorf("%s was left in the data directory", rotateStoreNextKeyFileName)
	}
	e.opensEverySecret(t, keyBefore, "the key in effect before the command")
	if entries := e.record(t); len(entries) != 0 {
		t.Errorf("the record holds %d entries of a rotation that did not happen", len(entries))
	}
}

// TestStoreKeyRotationKeepsEverySecret: after the rotation one entry of each kind
// (a deployment-wide secret, env/, mcp/, credential/, connection/, git-host/, a
// provider key, a personal and a shared vault item) opens with its value unchanged,
// through the engine and under the new key file, and the signed record verifies.
func TestStoreKeyRotationKeepsEverySecret(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		oldKey := e.keyFile(t, rotateStoreKeyFileName)
		e.opensEverySecret(t, oldKey, "the key in effect before the rotation")

		out, err := runRotateStore(t, e.rotateArgs(t)...)
		if err != nil {
			t.Fatalf("keys rotate-store: %v\n%s", err, out)
		}
		newKey := e.keyFile(t, rotateStoreKeyFileName)
		if bytes.Equal(newKey, oldKey) {
			t.Fatalf("the store's key file is the same after the rotation:\n%s", out)
		}
		if e.hasFile(rotateStoreNextKeyFileName) {
			t.Errorf("%s was left in the data directory after a finished rotation", rotateStoreNextKeyFileName)
		}
		if fi, err := os.Stat(filepath.Join(e.dir, rotateStoreKeyFileName)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("the new key file is not mode 0600: %v %v", fi, err)
		}
		e.opensEverySecret(t, newKey, "the new key")
		e.engineOpensEverySecret(t)
		e.recordVerifies(t)
		if !strings.Contains(out, "olivares dr backup") || !strings.Contains(out, "start the engine") {
			t.Errorf("the output does not give the next command (a new backup, then the engine):\n%s", out)
		}
	})
}

// TestStoreKeyRotationSealsAgainTheValuesASessionKeeps: the values a session's run keeps sealed
// for the mask of its tool's files open with the new key after a rotation, and with the old key
// no more, so the next start and a backup still mask them; none is ever in the clear.
func TestStoreKeyRotationSealsAgainTheValuesASessionKeeps(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		const value = "fwd-Rt5Wq8Zn2Lk7Vb4Xc9Mp3Hs6"
		ctx := context.Background()
		run := model.NewID().String()
		keptSealedAccount(t, e.dir, "tenant-a", run, filepath.Join(e.dir, "profile-homes", "p1"), value)
		oldKey := e.keyFile(t, rotateStoreKeyFileName)

		out, err := runRotateStore(t, e.rotateArgs(t)...)
		if err != nil {
			t.Fatalf("keys rotate-store: %v\n%s", err, out)
		}
		if !strings.Contains(out, "The values that 1 session(s) keep sealed for the mask of their tools' files were sealed again with the new key.") {
			t.Errorf("the output does not say the session's kept values were sealed again:\n%s", out)
		}
		if strings.Contains(out, value) {
			t.Fatal("the rotation's output holds a session's value")
		}
		got, err := sessions.KeptRunValues(ctx, e.dir, rotateSealerFromKeyFile(t, e.keyFile(t, rotateStoreKeyFileName)))
		if err != nil || len(got) != 1 || string(got[0]) != value {
			t.Fatalf("the new key opens %d kept value(s) (%v), want the session's one", len(got), err)
		}
		if _, err := sessions.KeptRunValues(ctx, e.dir, rotateSealerFromKeyFile(t, oldKey)); !errors.Is(err, auth.ErrNoSecretSealer) {
			t.Fatalf("the old key still opens the session's kept values (%v)", err)
		}
		raw, err := os.ReadFile(filepath.Join(e.dir, "run", run, "tool-files.json"))
		if err != nil || bytes.Contains(raw, []byte(value)) {
			t.Fatalf("the run's account after the rotation (%v) holds the value in the clear", err)
		}
	})
}

// TestOldStoreKeyOpensNothing: a sealer built from a copy of the old key opens no
// stored secret after the rotation.
func TestOldStoreKeyOpensNothing(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		oldKey := e.keyFile(t, rotateStoreKeyFileName)
		e.opensEverySecret(t, oldKey, "the copy of the old key, before the rotation")

		if out, err := runRotateStore(t, e.rotateArgs(t)...); err != nil {
			t.Fatalf("keys rotate-store: %v\n%s", err, out)
		}
		if bytes.Equal(e.keyFile(t, rotateStoreKeyFileName), oldKey) {
			t.Fatal("the store's key file is the same after the rotation")
		}
		e.opensNothing(t, oldKey, "the copy of the old key")
	})
}

// TestRotationStatesTheBackupTakenBeforeIt: without a backup, or with a bundle that
// does not verify or is another server's, nothing is changed and the sentence gives
// the backup command; with it, the output names the bundle and its time before the
// first change and again at the end, and the record's entry names it.
func TestRotationStatesTheBackupTakenBeforeIt(t *testing.T) {
	e := newRotateEstate(t, false)
	other := newRotateEstate(t, false)
	pf := l3Passphrase(t)
	keyBefore := e.keyFile(t, rotateStoreKeyFileName)
	base := []string{"keys", "rotate-store", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "scheduled rotation"}
	wantCommand := "olivares dr backup --data-dir " + e.dir

	refused := func(what string, args ...string) {
		t.Helper()
		out, err := runRotateStore(t, append(append([]string{}, base...), args...)...)
		if err == nil {
			t.Fatalf("%s: the rotation ran:\n%s", what, out)
		}
		if msg := err.Error() + out; !strings.Contains(msg, wantCommand) {
			t.Errorf("%s: the sentence does not give the backup command %q:\n%s", what, wantCommand, msg)
		}
		if !strings.Contains(err.Error(), "nothing was changed") {
			t.Errorf("%s: the sentence does not say that nothing was changed: %v", what, err)
		}
		e.unchanged(t, keyBefore)
	}
	refused("without a backup")
	// There is no way past the backup: no flag rotates without one.
	if out, err := runRotateStore(t, append(append([]string{}, base...), rotateStoreNoBackup)...); err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("%s must not be a flag of the command (owner decision 4 has no rotation without a backup): %v\n%s", rotateStoreNoBackup, err, out)
	}
	e.unchanged(t, keyBefore)

	good := e.backup(t, pf, "before-rotation")
	wrongPass := filepath.Join(t.TempDir(), "other-passphrase")
	if err := os.WriteFile(wrongPass, []byte("not the passphrase of this bundle\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a bundle that does not verify", "--backup", good, "--passphrase-file", wrongPass)
	refused("another server's bundle", "--backup", other.backup(t, pf, "another-server"), "--passphrase-file", pf)

	out, err := runRotateStore(t, append(append([]string{}, base...), "--backup", good, "--passphrase-file", pf)...)
	if err != nil {
		t.Fatalf("keys rotate-store with the backup taken first: %v\n%s", err, out)
	}
	statement := "Backup taken before this rotation: " + good + ", made "
	first, last := strings.Index(out, statement), strings.LastIndex(out, statement)
	rotated := strings.Index(out, "The store's key was rotated")
	if first < 0 || rotated < 0 || first > rotated {
		t.Fatalf("the output does not name the bundle and its time before the first change:\n%s", out)
	}
	if last <= rotated {
		t.Fatalf("the output does not name the bundle and its time again at the end:\n%s", out)
	}
	if made := strings.TrimPrefix(out[first:], statement); len(made) < len("2006-01-02T15:04:05Z") {
		t.Fatalf("the statement gives no time for the bundle:\n%s", out)
	} else if _, perr := time.Parse(time.RFC3339, made[:len("2006-01-02T15:04:05Z")]); perr != nil {
		t.Fatalf("the statement's time is not a time: %v\n%s", perr, out)
	}
	entries := e.record(t)
	if len(entries) != 1 {
		t.Fatalf("the record holds %d entries of the rotation, want one", len(entries))
	}
	if entries[0].Meta["backup"] != good {
		t.Errorf("the record's entry does not name the bundle %s: %v", good, entries[0].Meta)
	}
}

// TestRotationRefusesWhileAnEngineHoldsTheDataDirectory: with a listener at the
// address the engine recorded in the data directory, the command says one sentence
// and changes nothing.
func TestRotationRefusesWhileAnEngineHoldsTheDataDirectory(t *testing.T) {
	e := newRotateEstate(t, false)
	keyBefore := e.keyFile(t, rotateStoreKeyFileName)
	args := e.rotateArgs(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	if err := writeConsoleState(e.dir, consoleState{
		Version: consoleStateVersion, BootedAt: time.Now().UTC(),
		Browse: "https://" + listener.Addr().String(), Listen: listener.Addr().String(),
	}); err != nil {
		t.Fatalf("record the address a serving engine records: %v", err)
	}

	out, err := runRotateStore(t, args...)
	if err == nil {
		t.Fatalf("the rotation ran beside a serving engine:\n%s", out)
	}
	if got := exitcode.From(err); got != exitcode.Conflict {
		t.Errorf("exit code = %d, want %d (the request contradicts the current state)", got, exitcode.Conflict)
	}
	msg := err.Error()
	if !strings.Contains(msg, "an engine is serving this data directory") || !strings.Contains(msg, "nothing was changed") ||
		strings.Count(strings.TrimSpace(msg), "\n") != 0 {
		t.Errorf("the refusal is not one sentence that says an engine is serving and nothing was changed: %q", msg)
	}
	e.unchanged(t, keyBefore)

	// With the listener gone the same command runs: the refusal was about the engine.
	_ = listener.Close()
	if out, err := runRotateStore(t, args...); err != nil {
		t.Fatalf("the rotation after the engine stopped: %v\n%s", err, out)
	}
}

// TestRotationWithAnEntryNeitherKeyOpensChangesNothing: one stored secret sealed
// under a key this server does not hold stops the command before anything is
// written; the sentence names the entry and never a value.
func TestRotationWithAnEntryNeitherKeyOpensChangesNothing(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		ctx := context.Background()
		keyBefore := e.keyFile(t, rotateStoreKeyFileName)
		args := e.rotateArgs(t)

		// A row sealed elsewhere, as a restore without its key leaves one.
		foreign := make([]byte, 32)
		for i := range foreign {
			foreign[i] = byte(i + 1)
		}
		stray := rotateSealerFromKeyFile(t, []byte(base64.StdEncoding.EncodeToString(foreign)))
		sealed, err := stray.Seal(ctx, auth.GlobalSecretScope, []byte("value-sealed-on-another-server"))
		if err != nil {
			t.Fatal(err)
		}
		eng := e.boot(t)
		err = eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
			_, cerr := as.Secrets().Create(ctx, model.SecretEntry{Scope: auth.GlobalSecretScope, Name: "ops/sealed-elsewhere", ValueSealed: sealed})
			return cerr
		})
		_ = eng.Close()
		if err != nil {
			t.Fatalf("store the stray entry: %v", err)
		}

		out, err := runRotateStore(t, args...)
		if err == nil {
			t.Fatalf("the rotation ran over an entry no key opens:\n%s", out)
		}
		msg := err.Error() + out
		if !strings.Contains(msg, "ops/sealed-elsewhere") || !strings.Contains(msg, "nothing was changed") {
			t.Errorf("the sentence does not name the entry and say nothing was changed:\n%s", msg)
		}
		if strings.Contains(msg, "value-sealed-on-another-server") {
			t.Errorf("the sentence repeats a value:\n%s", msg)
		}
		if got := e.keyFile(t, rotateStoreKeyFileName); !bytes.Equal(got, keyBefore) {
			t.Error("the store's key file changed")
		}
		if e.hasFile(rotateStoreNextKeyFileName) {
			t.Errorf("%s was left in the data directory", rotateStoreNextKeyFileName)
		}
		// Every other entry still opens with the key in effect; the stray one never did.
		e.opensEverySecretExcept(t, keyBefore, "ops/sealed-elsewhere")
		if entries := e.record(t); len(entries) != 0 {
			t.Errorf("the record holds %d entries of a rotation that did not happen", len(entries))
		}
	})
}

// rotateKeyForms is every form a key could be written in by mistake: its key-file
// text, raw bytes, standard and URL-safe base64 (with and without padding) and hex.
func rotateKeyForms(t *testing.T, keyFile []byte) [][]byte {
	t.Helper()
	text := strings.TrimSpace(string(keyFile))
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(raw) != 32 {
		t.Fatalf("the key file does not hold a 32-byte key: %v", err)
	}
	return [][]byte{
		[]byte(text), raw,
		[]byte(base64.RawStdEncoding.EncodeToString(raw)),
		[]byte(base64.URLEncoding.EncodeToString(raw)),
		[]byte(base64.RawURLEncoding.EncodeToString(raw)),
		[]byte(hex.EncodeToString(raw)),
		[]byte(url.QueryEscape(text)),
	}
}

// TestRotationIsInTheRecord: the record holds exactly one entry of the rotation,
// with who ran it, when and how many entries were sealed again; neither key, in
// any form, is in that entry or in the command's output.
func TestRotationIsInTheRecord(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		oldKey := e.keyFile(t, rotateStoreKeyFileName)
		before := time.Now().Add(-time.Minute)
		out, err := runRotateStore(t, e.rotateArgs(t)...)
		if err != nil {
			t.Fatalf("keys rotate-store: %v\n%s", err, out)
		}
		newKey := e.keyFile(t, rotateStoreKeyFileName)

		entries := e.record(t)
		if len(entries) != 1 {
			t.Fatalf("the record holds %d entries of the rotation, want exactly one", len(entries))
		}
		ev := entries[0]
		if !strings.Contains(ev.Actor, "marta@contabilidad.example") || ev.Meta["actor_subject"] != "marta@contabilidad.example" {
			t.Errorf("the entry does not name who ran the rotation: actor %q, meta %v", ev.Actor, ev.Meta)
		}
		if ev.Meta["actor_via"] != "cli:keys" {
			t.Errorf("the entry does not say the rotation came from the keys command: %v", ev.Meta["actor_via"])
		}
		if ev.OccurredAt.IsZero() || ev.OccurredAt.Time().Before(before) {
			t.Errorf("the entry does not say when: %v", ev.OccurredAt)
		}
		if got := int(metaNumber(ev.Meta["entries_resealed"])); got != len(e.secrets) {
			t.Errorf("entries_resealed = %v, want the %d secrets of the estate", ev.Meta["entries_resealed"], len(e.secrets))
		}
		if ev.Meta["actor_reason"] != "scheduled rotation" {
			t.Errorf("the entry does not carry the reason given: %v", ev.Meta)
		}
		encoded, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		for which, keyFile := range map[string][]byte{"the old key": oldKey, "the new key": newKey} {
			for _, form := range rotateKeyForms(t, keyFile) {
				if bytes.Contains(encoded, form) {
					t.Errorf("the record's entry holds %s", which)
				}
				if bytes.Contains([]byte(out), form) {
					t.Errorf("the command's output holds %s", which)
				}
			}
		}
		for _, s := range e.secrets {
			if bytes.Contains(encoded, []byte(s.value)) || strings.Contains(out, s.value) {
				t.Errorf("the value of %q is in the record's entry or in the output", s.name)
			}
		}
		e.recordVerifies(t)
		e.keepEvidence(t, oldKey, newKey, out, encoded)

		// Running the command again is a second rotation, with its own entry: the
		// first one's is not rewritten.
		if out, err := runRotateStore(t, e.rotateArgs(t)...); err != nil {
			t.Fatalf("a second rotation: %v\n%s", err, out)
		}
		if entries := e.record(t); len(entries) != 2 {
			t.Fatalf("after a second rotation the record holds %d entries, want two", len(entries))
		}
		e.recordVerifies(t)
	})
}

// rotateStoreEvidenceEnv names a directory the verifier's secret search
// (scripts/secret-search) is then run over. When it is set, the SQLite leg of
// TestRotationIsInTheRecord leaves there what a rotation leaves on a server: a copy of
// the data directory, the command's output and the record's entry; and beside them
// the values to look for (both keys, three stored secrets and one value planted on
// purpose in planted/, so that zero findings elsewhere means the search can find).
const rotateStoreEvidenceEnv = "OLIVARES_TEST_ROTATE_STORE_EVIDENCE"

func (e *rotateEstate) keepEvidence(t *testing.T, oldKey, newKey []byte, output string, recordEntry []byte) {
	t.Helper()
	dir := os.Getenv(rotateStoreEvidenceEnv)
	if dir == "" || e.postgres {
		return
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("keep the evidence in %s: %v", dir, err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "planted"), 0o700))
	must(os.CopyFS(filepath.Join(dir, "data"), os.DirFS(e.dir)))
	must(os.WriteFile(filepath.Join(dir, "output.txt"), []byte(output), 0o600))
	must(os.WriteFile(filepath.Join(dir, "record-entry.json"), recordEntry, 0o600))
	const canary = "planted-on-purpose-so-the-search-finds-one"
	must(os.WriteFile(filepath.Join(dir, "planted", "canary.txt"), []byte("a value planted on purpose: "+canary+"\n"), 0o600))
	values := "old-store-key=" + strings.TrimSpace(string(oldKey)) + "\n" +
		"new-store-key=" + strings.TrimSpace(string(newKey)) + "\n" +
		"planted-canary=" + canary + "\n"
	for i, s := range e.secrets[:3] {
		values += "stored-secret-" + strconv.Itoa(i) + "=" + s.value + "\n"
	}
	must(os.WriteFile(filepath.Join(dir, "values"), []byte(values), 0o600))
}

// metaNumber reads a count from a record entry's meta, whatever number type the
// store handed back.
func metaNumber(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return -1
}

// TestRotationWithTheKeyInTheEnvironmentWaitsForIT: when the key comes from the
// variable the command writes the new key to the 0600 file IT names and to no
// output, seals nothing until IT confirms, and then seals every secret again under
// the key in that file.
func TestRotationWithTheKeyInTheEnvironmentWaitsForIT(t *testing.T) {
	clearSealerKeyEnv(t)
	oldRaw := make([]byte, 32)
	for i := range oldRaw {
		oldRaw[i] = byte(200 - i)
	}
	oldKey := []byte(base64.StdEncoding.EncodeToString(oldRaw) + "\n")
	e := &rotateEstate{dir: t.TempDir()}
	// The store is made under the key in the variable: its first start records that
	// key's check value, so a seed under another key would refuse it.
	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(oldKey)))
	seedDataDir(t, e.dir)
	e.seed(t)
	e.opensEverySecret(t, oldKey, "the key in the variable")
	pf := l3Passphrase(t)
	nextFile := filepath.Join(t.TempDir(), "next-store-key")
	base := []string{"keys", "rotate-store", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "scheduled rotation"}
	with := func(args ...string) []string { return append(append([]string{}, base...), args...) }

	out, err := runRotateStore(t, base...)
	if err == nil || !strings.Contains(err.Error(), "--next-key-file") {
		t.Fatalf("without a file for the new key the command must stop and name --next-key-file: %v\n%s", err, out)
	}
	e.opensEverySecret(t, oldKey, "the key in the variable")

	out, err = runRotateStore(t, with("--next-key-file", nextFile)...)
	if err != nil {
		t.Fatalf("writing the new key: %v\n%s", err, out)
	}
	fi, err := os.Stat(nextFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the new key is not in a 0600 file: %v %v", fi, err)
	}
	newKey, err := os.ReadFile(nextFile)
	if err != nil {
		t.Fatal(err)
	}
	notPrinted := func(out string) {
		t.Helper()
		for which, keyFile := range map[string][]byte{"the old key": oldKey, "the new key": newKey} {
			for _, form := range rotateKeyForms(t, keyFile) {
				if bytes.Contains([]byte(out), form) {
					t.Errorf("the output holds %s:\n%s", which, out)
				}
			}
		}
	}
	notPrinted(out)
	if !strings.Contains(out, rotateStoreConfirmNodes) || !strings.Contains(out, secretStoreKeyEnv) {
		t.Errorf("the output does not give the next command and the variable to set:\n%s", out)
	}
	e.opensEverySecret(t, oldKey, "the key in the variable, after the new key was written")
	e.opensNothing(t, newKey, "the new key, before IT confirmed")

	// Again without the confirmation: still nothing is sealed, and the file is kept.
	out, err = runRotateStore(t, with("--next-key-file", nextFile)...)
	if err != nil {
		t.Fatalf("the command run again without the confirmation: %v\n%s", err, out)
	}
	notPrinted(out)
	if again, _ := os.ReadFile(nextFile); !bytes.Equal(again, newKey) {
		t.Fatal("the new key file was rewritten")
	}
	e.opensEverySecret(t, oldKey, "the key in the variable, without the confirmation")
	if entries := e.record(t); len(entries) != 0 {
		t.Fatalf("the record holds %d entries of a rotation IT has not confirmed", len(entries))
	}

	// With the confirmation and the backup taken first.
	bundle := e.backup(t, pf, "before-rotation")
	out, err = runRotateStore(t, with("--next-key-file", nextFile, rotateStoreConfirmNodes, "--backup", bundle, "--passphrase-file", pf)...)
	if err != nil {
		t.Fatalf("the confirmed rotation: %v\n%s", err, out)
	}
	notPrinted(out)
	if !strings.Contains(out, "Backup taken before this rotation: "+bundle) || !strings.Contains(out, "Set "+secretStoreKeyEnv+" on every node from "+nextFile) {
		t.Errorf("the output does not state the backup and the variable to set from the file:\n%s", out)
	}
	e.opensEverySecret(t, newKey, "the key in the file")
	e.opensNothing(t, oldKey, "the old key of the variable")
	if entries := e.record(t); len(entries) != 1 {
		t.Fatalf("the record holds %d entries of the rotation, want one", len(entries))
	}
	if e.hasFile(rotateStoreNextKeyFileName) {
		t.Errorf("a rotation of a key from the variable left %s in the data directory", rotateStoreNextKeyFileName)
	}

	// The engine, started with the variable set from the file, opens every secret.
	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(newKey)))
	e.engineOpensEverySecret(t)
	e.recordVerifies(t)
}

// In environment-key mode, when an interrupted rotation resumes with state.Current == 0 &&
// state.Next > 0 (stored secrets already rekeyed, run accounts still sealed under the old key),
// rerunning `keys rotate-store --next-key-file` reseals remaining run accounts.
func TestStoreKeyRotationFromEnvironmentResumesResealingRunValues(t *testing.T) {
	clearSealerKeyEnv(t)
	oldRaw := make([]byte, 32)
	for i := range oldRaw {
		oldRaw[i] = byte(210 - i)
	}
	oldKey := []byte(base64.StdEncoding.EncodeToString(oldRaw) + "\n")
	e := &rotateEstate{dir: t.TempDir()}
	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(oldKey)))
	seedDataDir(t, e.dir)
	e.seed(t)
	pf := l3Passphrase(t)
	nextFile := filepath.Join(t.TempDir(), "next-store-key")
	base := []string{"keys", "rotate-store", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "scheduled rotation"}
	with := func(args ...string) []string { return append(append([]string{}, base...), args...) }

	if out, err := runRotateStore(t, with("--next-key-file", nextFile)...); err != nil {
		t.Fatalf("writing next key: %v\n%s", err, out)
	}
	newKey, err := os.ReadFile(nextFile)
	if err != nil {
		t.Fatal(err)
	}
	bundle := e.backup(t, pf, "before-env-resume")
	if out, err := runRotateStore(t, with("--next-key-file", nextFile, rotateStoreConfirmNodes, "--backup", bundle, "--passphrase-file", pf)...); err != nil {
		t.Fatalf("first rotation: %v\n%s", err, out)
	}

	// Simulate an interrupted rotation where stored secrets are already under newKey (Current==0,
	// Next>0) while a run account is still sealed under oldKey.
	const value = "fwd-EnvResume9Lm4Wq7Zx2Kp8"
	run := model.NewID().String()
	oldSealer := rotateSealerFromKeyFile(t, oldKey)
	sealed, err := oldSealer.Seal(context.Background(), model.TenantID("\x00run-handed-values|tenant-a|"+run), []byte(`{"values":["`+value+`"]}`))
	if err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(e.dir, "run", run)
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	acct := `{"tenant":"tenant-a","run":"` + run + `","roots":["` + filepath.Join(e.dir, "profile-homes", "p1") + `"],"since":"2026-12-10T00:00:00Z","sealed":"` + sealed + `"}`
	if err := os.WriteFile(filepath.Join(runDir, "tool-files.json"), []byte(acct), 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-run rotate-store in environment-key mode while OLIVARES_SECRET_STORE_KEY still holds oldKey.
	out, err := runRotateStore(t, with("--next-key-file", nextFile)...)
	if err != nil {
		t.Fatalf("resumed env rotation: %v\n%s", err, out)
	}
	if !strings.Contains(out, "The values that 1 session(s) keep sealed for the mask of their tools' files were sealed again with the new key.") {
		t.Fatalf("resumed env rotation output did not report resealing run values:\n%s", out)
	}
	if strings.Contains(out, value) {
		t.Fatal("resumed env rotation output leaked session value")
	}
	got, err := sessions.KeptRunValues(context.Background(), e.dir, rotateSealerFromKeyFile(t, newKey))
	if err != nil || len(got) != 1 || string(got[0]) != value {
		t.Fatalf("new key opens %d kept value(s) (%v), want 1", len(got), err)
	}
	if _, err := sessions.KeptRunValues(context.Background(), e.dir, oldSealer); !errors.Is(err, auth.ErrNoSecretSealer) {
		t.Fatalf("old key still opens kept values after resumed env rotation: %v", err)
	}
}

// TestStoreKeyRotationIsACommandOnly: the rotation is a command IT runs on the
// server, like `olivares dr`. No REST route and no gRPC method reaches it.
func TestStoreKeyRotationIsACommandOnly(t *testing.T) {
	mentions := func(name string) bool {
		n := strings.ToLower(strings.NewReplacer("-", "", "_", "", "/", "", ".", "").Replace(name))
		for _, word := range []string{"rotatestore", "storekey", "rekey", "secretstorekey"} {
			if strings.Contains(n, word) {
				return true
			}
		}
		return false
	}
	routes := walkEveryRoute(t)
	for route := range routes {
		if mentions(route) {
			t.Errorf("a REST route reaches the rotation of the store's key: %s", route)
		}
	}
	methods := 0
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.Contains(string(fd.Package()), "olivares") {
			return true
		}
		services := fd.Services()
		for i := 0; i < services.Len(); i++ {
			ms := services.Get(i).Methods()
			for j := 0; j < ms.Len(); j++ {
				methods++
				if full := string(ms.Get(j).FullName()); mentions(full) {
					t.Errorf("a gRPC method reaches the rotation of the store's key: %s", full)
				}
			}
		}
		return true
	})
	if methods == 0 {
		t.Fatal("the walk found no gRPC method of this product; it would pass with nothing checked")
	}
	root := newRootCmd()
	if cmd, _, err := root.Find([]string{"keys", "rotate-store"}); err != nil || cmd.Name() != "rotate-store" {
		t.Fatalf("the command itself is missing: `olivares keys rotate-store` does not resolve (%v)", err)
	}
}

// TestBackupAfterRotationRestoresWithTheNewKey: a backup taken after the rotation
// restores and opens with the new key; the backup taken before it still restores,
// with the old key it carries; and a restore that is given the other key names the
// store's key in one sentence instead of saying custody is intact.
func TestBackupAfterRotationRestoresWithTheNewKey(t *testing.T) {
	e := newRotateEstate(t, false)
	pf := l3Passphrase(t)
	oldKey := e.keyFile(t, rotateStoreKeyFileName)
	before := e.backup(t, pf, "before-rotation")
	out, err := runRotateStore(t, "keys", "rotate-store", "--data-dir", e.dir, "--backup", before, "--passphrase-file", pf,
		"--actor", "marta@contabilidad.example", "--reason", "scheduled rotation")
	if err != nil {
		t.Fatalf("keys rotate-store: %v\n%s", err, out)
	}
	newKey := e.keyFile(t, rotateStoreKeyFileName)
	after := e.backup(t, pf, "after-rotation")

	restore := func(bundle string) (*rotateEstate, string) {
		t.Helper()
		dst := &rotateEstate{dir: filepath.Join(t.TempDir(), "restored"), secrets: e.secrets}
		out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst.dir, "--engine", "sqlite", "--passphrase-file", pf)
		if err != nil {
			t.Fatalf("restore %s: %v\n%s", bundle, err, out)
		}
		return dst, out
	}
	const intact = "restore verified: ledger continuity and key custody intact"

	// The backup taken after the rotation holds the new key and opens with it.
	restored, out := restore(after)
	if !strings.Contains(out, intact) {
		t.Fatalf("the backup taken after the rotation must restore with custody intact:\n%s", out)
	}
	if !bytes.Equal(restored.keyFile(t, rotateStoreKeyFileName), newKey) {
		t.Fatal("the backup taken after the rotation did not bring back the new key")
	}
	restored.opensEverySecret(t, newKey, "the new key, on the estate restored from the backup taken after")
	restored.opensNothing(t, oldKey, "the old key, on the estate restored from the backup taken after")
	restored.engineOpensEverySecret(t)

	// The backup taken before it still restores, with the old key it carries.
	restored, out = restore(before)
	if !strings.Contains(out, intact) {
		t.Fatalf("the backup taken before the rotation must still restore with custody intact:\n%s", out)
	}
	if !bytes.Equal(restored.keyFile(t, rotateStoreKeyFileName), oldKey) {
		t.Fatal("the backup taken before the rotation did not bring back the old key")
	}
	restored.opensEverySecret(t, oldKey, "the old key, on the estate restored from the backup taken before")
	restored.opensNothing(t, newKey, "the new key, on the estate restored from the backup taken before")
	restored.engineOpensEverySecret(t)

	// Given the other key, each restore names the store's key and what a rotation
	// means for the bundle, and never says custody is intact.
	for _, tc := range []struct {
		what   string
		bundle string
		key    []byte
	}{
		{"the backup taken before, with the new key", before, newKey},
		{"the backup taken after, with the old key", after, oldKey},
	} {
		t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(tc.key)))
		_, out := restore(tc.bundle)
		t.Setenv(secretStoreKeyEnv, "")
		if strings.Contains(out, "key custody intact") {
			t.Errorf("%s: the restore said custody is intact:\n%s", tc.what, out)
		}
		if !strings.Contains(out, "secret-store.key (OLIVARES_SECRET_STORE_KEY): OLIVARES_SECRET_STORE_KEY is not the source's key") ||
			!strings.Contains(out, "a backup taken before a rotation of the store's key opens only with the key in effect before it") {
			t.Errorf("%s: the restore does not name the store's key and the rotation:\n%s", tc.what, out)
		}
	}
}

// stopRotationAt runs the command in a process of its own and ends that process, with
// no chance to clean up, when it reaches stopAt: a step the command reports, or
// "entry-sealed-N", after N entries were written inside the transaction and before
// its commit.
func stopRotationAt(t *testing.T, stopAt string, args ...string) {
	t.Helper()
	stopChildTestAt(t, "TestRotateStoreChildProcess", stopAt, args...)
}

// stopChildTestAt is stopRotationAt for the test that stands in for a command as a process.
func stopChildTestAt(t *testing.T, childTest, stopAt string, args ...string) {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "reached")
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^"+childTest+"$", "-test.count=1", "-test.v")
	child.Env = append(os.Environ(), "OLIVARES_CLI_TRAMPOLINE=",
		rotateStoreChildStopAtEnv+"="+stopAt, rotateStoreChildReadyEnv+"="+ready, rotateStoreChildArgsEnv+"="+string(encoded))
	var out bytes.Buffer
	child.Stdout, child.Stderr = &out, &out
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- child.Wait() }()
	deadline := time.After(3 * time.Minute)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("the rotation ended (%v) before it reached %q:\n%s", err, stopAt, out.String())
		case <-deadline:
			_ = child.Process.Kill()
			<-ended
			t.Fatalf("the rotation did not reach %q in time:\n%s", stopAt, out.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatalf("end the process at %q: %v", stopAt, err)
	}
	<-ended
}

// rotateHaltingSealer ends the process when the transaction asks it to seal the
// entry after the first `after`: those were already written, and nothing committed.
type rotateHaltingSealer struct {
	auth.SecretSealer
	after  int
	sealed int
	halt   func()
}

func (s *rotateHaltingSealer) Seal(ctx context.Context, scope model.TenantID, plaintext []byte) (string, error) {
	if s.sealed == s.after {
		s.halt()
	}
	s.sealed++
	return s.SecretSealer.Seal(ctx, scope, plaintext)
}

// TestRotateStoreChildProcess is the process stopRotationAt ends. Alone it skips.
func TestRotateStoreChildProcess(t *testing.T) {
	stopAt, ready := os.Getenv(rotateStoreChildStopAtEnv), os.Getenv(rotateStoreChildReadyEnv)
	if stopAt == "" || ready == "" {
		t.Skip("the process an interruption test ends")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(rotateStoreChildArgsEnv)), &args); err != nil {
		t.Fatalf("the command to run: %v", err)
	}
	version = "1.10.1" // a backup is checked only by a release-stamped binary (clearSealerKeyEnv)
	if os.Getenv(rotateStoreChildPGBackupEnv) == "1" {
		standInForPostgresBackupCheck(t)
	}
	halt := func() {
		if err := os.WriteFile(ready, []byte(stopAt), 0o600); err != nil {
			t.Errorf("report the stop at %s: %v", stopAt, err)
		}
		select {} // the parent ends this process here
	}
	if n, ok := strings.CutPrefix(stopAt, "entry-sealed-"); ok {
		after, err := strconv.Atoi(n)
		if err != nil {
			t.Fatalf("stop point %q: %v", stopAt, err)
		}
		build := rotateStoreSealer
		rotateStoreSealer = func(key []byte) (auth.SecretSealer, error) {
			inner, err := build(key)
			if err != nil {
				return nil, err
			}
			return &rotateHaltingSealer{SecretSealer: inner, after: after, halt: halt}, nil
		}
	} else {
		rotateStoreStep = func(step string) {
			if step == stopAt {
				halt()
			}
		}
	}
	out, err := runRotateStore(t, args...)
	t.Fatalf("the rotation ended before the point the test ends it at (%s): %v\n%s", stopAt, err, out)
}

// TestInterruptedRotationRecovers ends the process at each durable step and once
// inside the transaction, after some entries were written and before the commit.
// In every case the store is whole under one known key: before the commit the
// database rolled back and the old key opens every secret; after it the new key
// does. A start of the engine in between opens and writes no secret and names the
// command; the command run again says which of the two happened and finishes, and
// the record holds one entry.
func TestInterruptedRotationRecovers(t *testing.T) {
	type stop struct {
		at       string
		sealed   bool // the transaction committed before the stop
		switched bool // the key file is already the new key
	}
	for _, tc := range []stop{
		{at: "next-key-written"},
		{at: "entry-sealed-3"},
		{at: "secrets-sealed-again", sealed: true},
		{at: "key-switched", sealed: true, switched: true},
	} {
		t.Run(tc.at, func(t *testing.T) {
			onRotateStores(t, func(t *testing.T, e *rotateEstate) {
				oldKey := e.keyFile(t, rotateStoreKeyFileName)
				args := e.rotateArgs(t)
				stopRotationAt(t, tc.at, args...)

				if tc.switched {
					// Nothing is left to finish: the engine starts on the new key.
					if e.hasFile(rotateStoreNextKeyFileName) {
						t.Fatalf("%s is still there after the key was switched", rotateStoreNextKeyFileName)
					}
					newKey := e.keyFile(t, rotateStoreKeyFileName)
					e.opensEverySecret(t, newKey, "the new key")
					e.opensNothing(t, oldKey, "the old key")
					e.engineOpensEverySecret(t)
				} else {
					if !e.hasFile(rotateStoreNextKeyFileName) {
						t.Fatalf("the interrupted rotation left no %s", rotateStoreNextKeyFileName)
					}
					if !bytes.Equal(e.keyFile(t, rotateStoreKeyFileName), oldKey) {
						t.Fatal("the key file changed before the switch")
					}
					nextKey := e.keyFile(t, rotateStoreNextKeyFileName)
					if tc.sealed {
						e.opensEverySecret(t, nextKey, "the new key, after the commit")
						e.opensNothing(t, oldKey, "the old key, after the commit")
					} else {
						e.opensEverySecret(t, oldKey, "the old key, before the commit")
						e.opensNothing(t, nextKey, "the new key, before the commit")
					}
					// The next start of the engine serves no secret and names the command.
					e.engineOpensNoSecret(t)

					// The command, run again, says which of the two happened and finishes.
					out, err := runRotateStore(t, args...)
					if err != nil {
						t.Fatalf("the command run again after the stop at %s: %v\n%s", tc.at, err, out)
					}
					want := "interrupted before any secret was sealed again"
					if tc.sealed {
						want = "interrupted after every secret was sealed again"
					}
					if !strings.Contains(out, want) {
						t.Errorf("the command run again does not say the rotation was %s:\n%s", want, out)
					}
					if e.hasFile(rotateStoreNextKeyFileName) {
						t.Errorf("%s is still there after the rotation finished", rotateStoreNextKeyFileName)
					}
					newKey := e.keyFile(t, rotateStoreKeyFileName)
					if !bytes.Equal(newKey, nextKey) {
						t.Error("the finished rotation did not make the interrupted run's new key the store's key")
					}
					e.opensEverySecret(t, newKey, "the new key, after the command finished")
					e.opensNothing(t, oldKey, "the old key, after the command finished")
					e.engineOpensEverySecret(t)
					if !e.postgres && !strings.Contains(out, "Backup taken before this rotation: ") {
						t.Errorf("the finished rotation does not state the backup taken before it:\n%s", out)
					}
				}
				if entries := e.record(t); len(entries) != 1 {
					t.Errorf("the record holds %d entries of the rotation, want exactly one", len(entries))
				}
				e.recordVerifies(t)
			})
		})
	}
}

// TestInterruptedRotationCanBeAbandonedBeforeAnySecretIsSealedAgain: --abandon
// returns to the old key, with every secret readable, when no secret was sealed with
// the new one; once they were, it refuses and names the way to finish.
func TestInterruptedRotationCanBeAbandonedBeforeAnySecretIsSealedAgain(t *testing.T) {
	abandon := func(e *rotateEstate) []string {
		return []string{"keys", "rotate-store", "--abandon", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "rotation abandoned"}
	}
	t.Run("before any secret was sealed again", func(t *testing.T) {
		onRotateStores(t, func(t *testing.T, e *rotateEstate) {
			oldKey := e.keyFile(t, rotateStoreKeyFileName)
			stopRotationAt(t, "entry-sealed-3", e.rotateArgs(t)...)
			e.engineOpensNoSecret(t)

			out, err := runRotateStore(t, abandon(e)...)
			if err != nil {
				t.Fatalf("keys rotate-store --abandon: %v\n%s", err, out)
			}
			if !strings.Contains(out, "interrupted before any secret was sealed again") || !strings.Contains(out, "start the engine") {
				t.Errorf("the output does not say what was found and the next step:\n%s", out)
			}
			e.unchanged(t, oldKey)
			e.engineOpensEverySecret(t)
			e.recordVerifies(t)
		})
	})
	t.Run("after every secret was sealed again", func(t *testing.T) {
		onRotateStores(t, func(t *testing.T, e *rotateEstate) {
			oldKey := e.keyFile(t, rotateStoreKeyFileName)
			stopRotationAt(t, "secrets-sealed-again", e.rotateArgs(t)...)
			nextKey := e.keyFile(t, rotateStoreNextKeyFileName)

			out, err := runRotateStore(t, abandon(e)...)
			if err == nil || !strings.Contains(err.Error(), "without --abandon") {
				t.Fatalf("--abandon over secrets sealed with the new key must refuse and name the way to finish: %v\n%s", err, out)
			}
			if !bytes.Equal(e.keyFile(t, rotateStoreNextKeyFileName), nextKey) || !bytes.Equal(e.keyFile(t, rotateStoreKeyFileName), oldKey) {
				t.Fatal("the refused --abandon changed a key file")
			}
			e.opensEverySecret(t, nextKey, "the new key, after the refused --abandon")
		})
	})
	t.Run("with no rotation under way", func(t *testing.T) {
		e := newRotateEstate(t, false)
		oldKey := e.keyFile(t, rotateStoreKeyFileName)
		out, err := runRotateStore(t, abandon(e)...)
		if err != nil || !strings.Contains(out, "nothing to abandon") {
			t.Fatalf("--abandon with no rotation under way = %v:\n%s", err, out)
		}
		e.unchanged(t, oldKey)
	})
}

// TestRotationRefusesWithoutSayingWhoAndWhy: the record's entry names who rotated
// the key and why, so without --actor and --reason nothing is changed.
func TestRotationRefusesWithoutSayingWhoAndWhy(t *testing.T) {
	e := newRotateEstate(t, false)
	keyBefore := e.keyFile(t, rotateStoreKeyFileName)
	pf := l3Passphrase(t)
	bundle := e.backup(t, pf, "before-rotation")
	for _, attribution := range [][]string{nil, {"--actor", "marta@contabilidad.example"}, {"--reason", "scheduled rotation"}} {
		args := append([]string{"keys", "rotate-store", "--data-dir", e.dir, "--backup", bundle, "--passphrase-file", pf}, attribution...)
		out, err := runRotateStore(t, args...)
		if err == nil || !strings.Contains(err.Error(), "--actor") {
			t.Fatalf("with %v the rotation must stop and name --actor and --reason: %v\n%s", attribution, err, out)
		}
		e.unchanged(t, keyBefore)
	}
}

// isSQLiteSidecar reports whether p is a transient SQLite coordination or journal sidecar.
func isSQLiteSidecar(p string) bool {
	base := filepath.Base(p)
	return strings.HasSuffix(base, "-shm") || strings.HasSuffix(base, "-wal") || strings.HasSuffix(base, "-journal")
}

// files is every file of the data directory, each with its mode and a digest of what
// it holds: what a refused start must leave as it found it.
func (e *rotateEstate) files(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if isSQLiteSidecar(p) && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		info, err := d.Info()
		if err != nil {
			if isSQLiteSidecar(p) && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(e.dir, p)
		sum := ""
		if info.Mode().IsRegular() {
			body, err := os.ReadFile(p)
			if err != nil {
				if isSQLiteSidecar(p) && errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			sum = hex.EncodeToString(func() []byte { h := sha256.Sum256(body); return h[:] }())
		}
		fmt.Fprintf(&b, "%s %v %s\n", rel, info.Mode(), sum)
		return nil
	})
	if err != nil {
		t.Fatalf("list the data directory: %v", err)
	}
	return b.String()
}

// sealedRows is every stored secret as the database holds it, sealed.
func (e *rotateEstate) sealedRows(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, row := range e.rows(t) {
		fmt.Fprintf(&b, "%s|%s|%s\n", row.Scope, row.Name, row.ValueSealed)
	}
	return b.String()
}

// serve starts the engine on the estate the way `olivares serve` does, which is
// also what the service, a restart and a node that is not the leader run. started
// says whether it got as far as holding its listeners and announcing itself; such a
// start is stopped there, before it serves. binds counts the listeners it acquired.
// An engine that asks to restart itself (the first start of an estate applies its
// module profile and does) is started again, as main executes it again.
func (e *rotateEstate) serve(t *testing.T) (started bool, binds int, err error) {
	t.Helper()
	errStarted := errors.New("the engine started; this test stops it before it serves")
	for range 3 {
		prepareCompositionTestBoot(t)
		resetBootProcessScope(t)
		opts := serveOptions{insecure: true, listen: bindAnnounceFreeAddr(t), grpcListen: bindAnnounceFreeAddr(t), dataDir: e.dir}
		opts.bindListener = func(ctx context.Context, addr string, reuse bool) (net.Listener, error) {
			binds++
			return bindServeListener(ctx, addr, reuse)
		}
		err = runEngine(context.Background(), io.Discard, opts, func(context.Context, io.Writer, *engine, consoleAddress) error {
			started = true
			return errStarted
		})
		if !errors.Is(err, errSelfRestart) {
			break
		}
	}
	if errors.Is(err, errStarted) {
		err = nil
	}
	return started, binds, err
}

// TestEngineRefusesToStartBesideAnInterruptedRotation: with a rotation of the
// store's key left half-done, the engine does not start. It says in one sentence
// what is half-done and the command that finishes or abandons it, exits non-zero,
// holds no listener and changes nothing. Once the command has finished or
// abandoned the rotation, the engine starts. The process is ended at the points
// TestInterruptedRotationRecovers uses, before and after the commit.
func TestEngineRefusesToStartBesideAnInterruptedRotation(t *testing.T) {
	for _, tc := range []struct {
		at      string
		abandon bool // resolved with --abandon rather than finished
	}{
		{at: "next-key-written", abandon: true},
		{at: "entry-sealed-3"},
		{at: "secrets-sealed-again"},
	} {
		t.Run(tc.at, func(t *testing.T) {
			onRotateStores(t, func(t *testing.T, e *rotateEstate) {
				args := e.rotateArgs(t)
				stopRotationAt(t, tc.at, args...)
				rows := e.sealedRows(t)
				files := e.files(t)

				started, binds, err := e.serve(t)
				if started || binds != 0 {
					t.Fatalf("the engine started beside an interrupted rotation (%d listeners held)", binds)
				}
				if err == nil || exitcode.From(err) == 0 {
					t.Fatalf("a start beside an interrupted rotation must fail with a non-zero exit: %v", err)
				}
				msg := err.Error()
				for _, want := range []string{"half-done", rotateStoreNextKeyFileName, "olivares keys rotate-store", "--abandon"} {
					if !strings.Contains(msg, want) {
						t.Errorf("the refusal does not say %q: %s", want, msg)
					}
				}
				if strings.Contains(msg, "\n") {
					t.Errorf("the refusal is not one sentence: %q", msg)
				}
				if got := e.files(t); got != files {
					t.Errorf("the refused start changed the data directory:\nbefore\n%s\nafter\n%s", files, got)
				}
				if got := e.sealedRows(t); got != rows {
					t.Error("the refused start changed a stored secret")
				}

				resolve := args
				if tc.abandon {
					resolve = []string{"keys", "rotate-store", "--abandon", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "rotation abandoned"}
				}
				if out, err := runRotateStore(t, resolve...); err != nil {
					t.Fatalf("resolve the interrupted rotation: %v\n%s", err, out)
				}
				if started, _, err := e.serve(t); !started {
					t.Fatalf("the engine does not start once the rotation was resolved: %v", err)
				}
			})
		})
	}
}

// TestInterruptedWriteOfTheNewKeyIsResolved: the new key reaches its name whole or
// not at all. Ended while the key is being written, the run leaves no
// secret-store-next.key; the next run removes what it staged and rotates, and
// --abandon has nothing to give up. A next key file that is empty or cut short (a
// disk that lost it, a hand edit) is resolved too: the store shows that the key in
// effect still opens every secret, so nothing was sealed with the lost key, and
// both the run and --abandon go on from there. Once the secrets were sealed with
// it, a damaged next key cannot be passed over: both refuse, change nothing and
// name the backup taken before the rotation.
func TestInterruptedWriteOfTheNewKeyIsResolved(t *testing.T) {
	abandon := func(e *rotateEstate) []string {
		return []string{"keys", "rotate-store", "--abandon", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "rotation abandoned"}
	}
	staged := func(t *testing.T, e *rotateEstate) []string {
		t.Helper()
		var names []string
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range entries {
			if strings.HasPrefix(d.Name(), ".secret-store-next") {
				names = append(names, d.Name())
			}
		}
		return names
	}
	rotatedWhole := func(t *testing.T, e *rotateEstate, oldKey []byte) {
		t.Helper()
		if e.hasFile(rotateStoreNextKeyFileName) {
			t.Errorf("%s is still there after the rotation", rotateStoreNextKeyFileName)
		}
		if left := staged(t, e); len(left) != 0 {
			t.Errorf("the rotation left what an interrupted run staged: %v", left)
		}
		newKey := e.keyFile(t, rotateStoreKeyFileName)
		if bytes.Equal(newKey, oldKey) {
			t.Fatal("the store's key did not change")
		}
		e.opensEverySecret(t, newKey, "the new key")
		e.opensNothing(t, oldKey, "the old key")
		e.engineOpensEverySecret(t)
		e.recordVerifies(t)
	}
	damage := map[string]func(t *testing.T, path string){
		"empty": func(t *testing.T, path string) {
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
		},
		"cut short": func(t *testing.T, path string) {
			if err := os.Truncate(path, 20); err != nil {
				t.Fatal(err)
			}
		},
	}

	t.Run("ended while the new key is written", func(t *testing.T) {
		onRotateStores(t, func(t *testing.T, e *rotateEstate) {
			oldKey := e.keyFile(t, rotateStoreKeyFileName)
			args := e.rotateArgs(t)
			stopRotationAt(t, "next-key-staged", args...)
			if e.hasFile(rotateStoreNextKeyFileName) {
				t.Fatalf("%s exists before its key was whole", rotateStoreNextKeyFileName)
			}
			e.opensEverySecret(t, oldKey, "the key in effect")
			e.engineOpensEverySecret(t)

			out, err := runRotateStore(t, abandon(e)...)
			if err != nil || !strings.Contains(out, "nothing to abandon") {
				t.Fatalf("--abandon after the stop = %v:\n%s", err, out)
			}
			if out, err := runRotateStore(t, args...); err != nil {
				t.Fatalf("the command run again: %v\n%s", err, out)
			}
			rotatedWhole(t, e, oldKey)
		})
	})
	for name, cut := range damage {
		t.Run("a next key file "+name+", run again", func(t *testing.T) {
			onRotateStores(t, func(t *testing.T, e *rotateEstate) {
				oldKey := e.keyFile(t, rotateStoreKeyFileName)
				args := e.rotateArgs(t)
				stopRotationAt(t, "next-key-written", args...)
				cut(t, filepath.Join(e.dir, rotateStoreNextKeyFileName))

				out, err := runRotateStore(t, args...)
				if err != nil {
					t.Fatalf("the command run again over a next key file %s: %v\n%s", name, err, out)
				}
				if !strings.Contains(out, "interrupted before any secret was sealed again") {
					t.Errorf("the command does not say what it found:\n%s", out)
				}
				rotatedWhole(t, e, oldKey)
			})
		})
		t.Run("a next key file "+name+", abandoned", func(t *testing.T) {
			onRotateStores(t, func(t *testing.T, e *rotateEstate) {
				oldKey := e.keyFile(t, rotateStoreKeyFileName)
				stopRotationAt(t, "next-key-written", e.rotateArgs(t)...)
				cut(t, filepath.Join(e.dir, rotateStoreNextKeyFileName))

				out, err := runRotateStore(t, abandon(e)...)
				if err != nil {
					t.Fatalf("--abandon over a next key file %s: %v\n%s", name, err, out)
				}
				if !strings.Contains(out, "interrupted before any secret was sealed again") || !strings.Contains(out, "start the engine") {
					t.Errorf("the output does not say what was found and the next step:\n%s", out)
				}
				e.unchanged(t, oldKey)
				e.engineOpensEverySecret(t)
				e.recordVerifies(t)
			})
		})
	}
	t.Run("a next key file cut short after the secrets were sealed with it", func(t *testing.T) {
		onRotateStores(t, func(t *testing.T, e *rotateEstate) {
			oldKey := e.keyFile(t, rotateStoreKeyFileName)
			args := e.rotateArgs(t)
			stopRotationAt(t, "secrets-sealed-again", args...)
			next := filepath.Join(e.dir, rotateStoreNextKeyFileName)
			damage["cut short"](t, next)
			cutKey := e.keyFile(t, rotateStoreNextKeyFileName)
			rows := e.sealedRows(t)

			for _, run := range [][]string{args, abandon(e)} {
				out, err := runRotateStore(t, run...)
				if err == nil || !strings.Contains(err.Error(), "olivares dr restore") || !strings.Contains(err.Error(), "nothing was changed") {
					t.Fatalf("%v over a damaged next key the secrets are sealed with must refuse and name the restore: %v\n%s", run, err, out)
				}
				if !bytes.Equal(e.keyFile(t, rotateStoreKeyFileName), oldKey) || !bytes.Equal(e.keyFile(t, rotateStoreNextKeyFileName), cutKey) {
					t.Fatal("the refused run changed a key file")
				}
				if got := e.sealedRows(t); got != rows {
					t.Fatal("the refused run changed a stored secret")
				}
			}
		})
	})
}
