// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// startedOnce is a data directory after a first start that made its administrator, with the engine
// still open.
func startedOnce(t *testing.T) (string, *engine) {
	t.Helper()
	dir := seededAuditDataDir(t)
	eng := mustStartSealerTest(t, dir, io.Discard)
	if _, err := eng.authr.BootstrapSuperadmin(context.Background(), demoEmail, demoPassword); err != nil {
		t.Fatal(err)
	}
	return dir, eng
}

// settleOver is the start's weighing of one key at path over st, as a store of kind.
func settleOver(dir string, st store.Store, kind store.Engine, spec sealerKeySpec, path string) (sealerKeyFinding, bool) {
	b := &bootState{cfg: bootConfig{DataDir: dir, ServeMode: true}, log: discardLog(), eng: kind, st: st}
	r := sealedReader{}
	if st != nil {
		r = storeSealedReader(st)
	}
	return b.settleSealerKey(context.Background(), spec, path, r)
}

// A count that fails says nothing about what is sealed: whatever is at the key's name, nothing
// too, no new key is made at that start, and the report says why it could not be counted. Before,
// a missing file got a new key «as on a first start», and no later start could tell. While it
// lasts (an organization suspended for months), no backup deletes an earlier one, which may hold
// the key; the start that counts nothing under it makes a new key, and backups are deleted again.
func TestNoKeyIsMadeWhileWhatIsSealedCannotBeCounted(t *testing.T) {
	heldForAKey := func(dir, file string) bool {
		return slices.Contains(dr.SealerKeysNotCarried(dir, unwholeSealerFiles(dir), func(string) string { return "" }), file)
	}
	for _, state := range []string{keyFileMissing, keyFileEmpty, keyFileNotWhole} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			spec, _ := sealerKeySpecFor("totp")
			spec.count = func(context.Context, sealedReader) (int, error) { return 0, errors.New("the store is busy") }
			path := filepath.Join(dir, spec.file)
			if body := map[string]string{keyFileEmpty: "", keyFileNotWhole: "cut"}; state != keyFileMissing {
				if err := os.WriteFile(path, []byte(body[state]), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f, said := settleOver(dir, nil, store.EngineSQLite, spec, path)
			if !said || !f.lost || f.sealed != -1 {
				t.Fatalf("a start that could not count: said=%v lost=%v sealed=%d", said, f.lost, f.sealed)
			}
			if line := f.sentence(dir); !strings.Contains(line, "the store is busy") || !strings.Contains(line, "olivares keys reset-sealer --key totp") {
				t.Fatalf("the report: %s", line)
			}
			if got := sealerKeyFileState(path); got != state {
				t.Fatalf("the key file was %s and is %s", state, got)
			}
			if !heldForAKey(dir, spec.file) {
				t.Fatal("a backup taken now deletes the earlier ones, which may hold the key")
			}
			if _, err := loadOrCreateAEADKey(path); err == nil { // what another process does, which knows only the disk
				t.Fatal("another process makes a new key over what could not be counted")
			}
			spec.count = func(context.Context, sealedReader) (int, error) { return 0, nil }
			settleOver(dir, nil, store.EngineSQLite, spec, path)
			if got := sealerKeyFileState(path); got != keyFileWhole || heldForAKey(dir, spec.file) {
				t.Fatalf("after a start that counted nothing under the key: the file is %s, the earlier backups kept: %v", got, heldForAKey(dir, spec.file))
			}
		})
	}
}

// On a PostgreSQL store other nodes may use, a node whose store key file is empty, cut short or
// missing was not given the key the store records: that record belongs to the node that holds the
// key, which would be refused at its next start without it. It stays, and this node says what to do.
func TestASharedStoreKeepsTheRecordOfItsKey(t *testing.T) {
	for _, state := range []string{keyFileEmpty, keyFileNotWhole, keyFileMissing} {
		t.Run(state, func(t *testing.T) {
			dir, eng := startedOnce(t)
			path := filepath.Join(dir, secretStoreKeyFile)
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch state {
			case keyFileEmpty:
				err = os.Truncate(path, 0)
			case keyFileNotWhole:
				err = os.WriteFile(path, good[:10], 0o600)
			default:
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			spec, _ := sealerKeySpecFor("secret-store")
			f, said := settleOver(dir, eng.store, store.EnginePostgres, spec, path)
			if _, recorded, err := auth.SecretStoreHoldings(context.Background(), eng.store); err != nil || !recorded {
				t.Fatalf("the record of the other node's key was removed (recorded=%v, %v)", recorded, err)
			}
			if !said || !f.lost || f.minted {
				t.Fatalf("said=%v lost=%v minted=%v", said, f.lost, f.minted)
			}
			line := f.sentence(dir)
			if node, reset := strings.Index(line, "set "+spec.env), strings.Index(line, "keys reset-store"); node < 0 || reset < node || strings.Contains(line, "0 stored secret") {
				t.Fatalf("the report must name the other nodes' key first: %s", line)
			}
			if got := sealerKeyFileState(path); got != state {
				t.Fatalf("the key file was %s and is %s", state, got)
			}
			// Given the key the store records, the node works.
			if err := os.WriteFile(path, good, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, said := settleOver(dir, eng.store, store.EnginePostgres, spec, path); said {
				t.Fatal("a report over the key that was put back")
			}
			sealer, err := newSecretSealer(dir, func(string) string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			if _, err := auth.CheckSecretStoreKey(context.Background(), eng.store, sealer); err != nil {
				t.Fatalf("the store refuses its own key: %v", err)
			}
		})
	}
}

// Servers that share a data directory can start at the same moment. One that looks for the store's key
// before another makes it, and at the store after that one recorded the key, does not take it for
// lost: its secret store would be off until its next start.
func TestAKeyAnotherServerMakesDuringThisStartIsNotLost(t *testing.T) {
	dir, eng := startedOnce(t)
	path := filepath.Join(dir, secretStoreKeyFile)
	made, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{keyFileMissing, keyFileEmpty} {
		t.Run(state, func(t *testing.T) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if state == keyFileEmpty {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			spec, _ := sealerKeySpecFor("secret-store")
			count := spec.count
			spec.count = func(ctx context.Context, r sealedReader) (int, error) {
				if got := sealerKeyFileState(path); got != state {
					t.Errorf("the start counts over a key file that is %s, want %s", got, state)
				}
				if err := errors.Join(os.RemoveAll(path), os.WriteFile(path, made, 0o600)); err != nil {
					t.Error(err)
				}
				return count(ctx, r)
			}
			if f, said := settleOver(dir, eng.store, store.EnginePostgres, spec, path); said {
				t.Fatalf("a start beside the one that made the key reports: %s", f.sentence(dir))
			}
			if _, err := loadOrCreateAEADKey(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// beforeTheRecord reads a store as it was before a node recorded the check value of its key.
type beforeTheRecord struct{ store.Store }

func (s beforeTheRecord) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthView(ctx, func(as store.AuthScope) error { return fn(noSecretsYet{as}) })
}

type noSecretsYet struct{ store.AuthScope }

func (noSecretsYet) Secrets() store.Repository[model.SecretEntry] { return noSecretRows{} }

type noSecretRows struct {
	store.Repository[model.SecretEntry]
}

func (noSecretRows) List(context.Context, model.Query) ([]model.SecretEntry, model.Page, error) {
	return nil, model.Page{}, nil
}

// A node with a data directory of its own does not reset the record that another node of the store
// makes in the moment after this one counted. This one is refused later, when it confirms its key.
func TestARecordAnotherNodeMakesDuringThisStartStays(t *testing.T) {
	dir, eng := startedOnce(t)
	sealer, err := newSecretSealer(dir, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	own := t.TempDir()
	spec, _ := sealerKeySpecFor("secret-store")
	b := &bootState{cfg: bootConfig{DataDir: own, ServeMode: true}, log: discardLog(), eng: store.EnginePostgres, st: eng.store}
	if f, said := b.settleSealerKey(context.Background(), spec, filepath.Join(own, spec.file), sealedReader{auth: beforeTheRecord{eng.store}}); said {
		t.Errorf("the start reports: %s", f.sentence(own))
	}
	if _, err := auth.CheckSecretStoreKey(context.Background(), eng.store, sealer); err != nil {
		t.Fatalf("the record of the other node's key was reset: %v", err)
	}
}

// A start whose audit key was retired is refused before it weighs the sealer keys: a new key for
// the secret store is an entry in the ledger, and one that the retired key signs never verifies.
func TestARefusedStartReplacesNoSealerKey(t *testing.T) {
	dir, keys := t.TempDir(), t.TempDir()
	oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
	oldKey, currentKey := retiredKeyFile(t, oldFile), retiredKeyFile(t, currentFile)
	start := func(keyFile string, serve bool) (*engine, error) {
		t.Helper()
		prepareCompositionTestBoot(t)
		t.Setenv(envAuditKeyFile, keyFile)
		return boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog(), ServeMode: serve})
	}
	stop := func(eng *engine, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
	}
	stop(start(oldFile, true)) // the first start: the store records its key
	eng, err := start(currentFile, false)
	if err != nil {
		t.Fatal(err)
	}
	retireAuditKeyIn(t, eng.store, model.SystemTenantID, newRecoveryTestKMS(t), oldKey, currentKey)
	stop(eng, nil)
	path := filepath.Join(dir, secretStoreKeyFile)
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}

	entries := ledgerEntryCount(t, dir)
	eng, err = start(oldFile, true)
	if eng != nil {
		_ = eng.Close()
	}
	if exitcode.From(err) != exitcode.Refused {
		t.Fatalf("a start with a retired audit key = %v (exit %d), want exit %d", err, exitcode.From(err), exitcode.Refused)
	}
	if after := ledgerEntryCount(t, dir); after != entries {
		t.Errorf("the refused start left %d entries in the ledger, want the %d of before", after, entries)
	}
	if got := sealerKeyFileState(path); got != keyFileEmpty {
		t.Errorf("the refused start left the key file %s, want it %s", got, keyFileEmpty)
	}

	stop(start(currentFile, true))
	if got := sealerKeyFileState(path); got != keyFileWhole {
		t.Errorf("the start with the current audit key left the key file %s, want it %s", got, keyFileWhole)
	}
}

// Two starts at once over one unusable key leave one key, and both seal with it.
func TestTwoStartsOverAnEmptyKeyKeepOneKey(t *testing.T) {
	_, eng := startedOnce(t)
	spec, _ := sealerKeySpecFor("totp")
	for range 100 {
		dir := t.TempDir()
		path := filepath.Join(dir, spec.file)
		if err := os.WriteFile(path, []byte("cut"), 0o600); err != nil {
			t.Fatal(err)
		}
		var keys [2][]byte
		var errs [2]error
		var wg sync.WaitGroup
		gate := make(chan struct{})
		for i := range keys {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				settleOver(dir, eng.store, store.EngineSQLite, spec, path)
				keys[i], errs[i] = loadOrCreateAEADKey(path)
			}()
		}
		close(gate)
		wg.Wait()
		disk, err := readAEADKeyFile(path)
		if err := errors.Join(err, errs[0], errs[1]); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(keys[0], disk) || !bytes.Equal(keys[1], disk) {
			t.Fatal("a start seals with a key that is not the one on the disk")
		}
		aside, _ := filepath.Glob(path + ".unusable-*")
		for _, p := range aside {
			if _, err := readAEADKeyFile(p); err == nil {
				t.Fatalf("a whole key was set aside as %s", p)
			}
		}
	}
}

// A whole key is never set aside, whoever asks.
func TestAWholeKeyIsNotSetAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), dr.TOTPSeedKeyFile)
	if _, err := loadOrCreateAEADKey(path); err != nil {
		t.Fatal(err)
	}
	if aside, err := setAsideKeyFile(path); err == nil || aside != "" {
		t.Fatalf("set aside as %q, %v", aside, err)
	}
	if _, err := readAEADKeyFile(path); err != nil {
		t.Fatal(err)
	}
}

// reset-sealer and reset-store over a key nothing was sealed under: the command's own start puts
// the new key there, and it stops at that, with one key made and nothing set aside or removed.
func TestResetOverAKeyNothingWasSealedUnderMakesOneKey(t *testing.T) {
	for _, tc := range []struct {
		file, want string
		args       []string
	}{
		{totpSeedKeyFile, "nothing was sealed under it", []string{"keys", "reset-sealer", "--key", "totp"}},
		{secretStoreKeyFile, "Nothing was stored under the lost key", []string{"keys", "reset-store"}},
	} {
		for _, gone := range []bool{false, true} {
			dir, eng := startedOnce(t)
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, tc.file)
			err := os.Truncate(path, 0)
			if gone {
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			out, err := runCLI(t, append(tc.args, "--data-dir", dir, "--confirm-lost-key", "--actor", "ops-oncall", "--reason", "power cut")...)
			if err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("%v gone=%v: %v\n%s", tc.args, gone, err, out)
			}
			if _, err := readAEADKeyFile(path); err != nil {
				t.Fatalf("the key after the reset: %v", err)
			}
			if aside, _ := filepath.Glob(path + ".unusable-*"); len(aside) != 0 {
				t.Fatalf("a key was set aside: %v", aside)
			}
			log := new(bytes.Buffer)
			eng = mustStartSealerTest(t, dir, log)
			if on := sealersOf(t, eng); !on["totp"] || !on["secret-store"] {
				t.Fatalf("after %v: %v\n%s", tc.args, on, log)
			}
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// reset-store changes nothing before it knows that no other node serves the store.
func TestResetStoreOnAStandbyChangesNothing(t *testing.T) {
	e := newRotateEstate(t, true) // one process holds a SQLite store
	leader := e.boot(t)
	defer func() { _ = leader.Close() }()
	path := filepath.Join(e.dir, secretStoreKeyFile)
	if err := os.WriteFile(path, []byte("cut"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runRotateStore(t, "keys", "reset-store", "--data-dir", e.dir, "--confirm-lost-key", "--actor", "ops-oncall", "--reason", "standby")
	if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "another node is serving this store") {
		t.Fatalf("reset-store beside a serving node: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "cut" {
		t.Fatalf("the key file was changed before the refusal: %q, %v", b, err)
	}
	if aside, _ := filepath.Glob(path + ".unusable-*"); len(aside) != 0 {
		t.Fatalf("the key file was set aside before the refusal: %v", aside)
	}
}

// A server whose keys a power cut emptied goes on taking backups, from the console and from the
// command: the bundle leaves out each file that holds no key, names it and says what that means,
// and carries every whole key.
func TestABackupLeavesOutAKeyThatHoldsNothing(t *testing.T) {
	const passphrase = "a long enough passphrase"
	// A bundle is opened by the version that made it or a later one, and "dev" orders with none.
	stamped := version
	version = "1.9.0"
	t.Cleanup(func() { version = stamped })
	dir := firstStartWithASecret(t)
	powerCut(t, dir)
	// The start replaces the three keys nothing was sealed under; the secret store's is lost.
	eng := mustStartSealerTest(t, dir, io.Discard)
	h := eng.api.Handler()
	bundles := map[string]string{"console": filepath.Join(t.TempDir(), "console.drbundle")}
	if err := os.WriteFile(bundles["console"], consoleBackupBundle(t, h, consoleLogin(t, h), passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	bundles["command"] = filepath.Join(t.TempDir(), "command.drbundle")
	out, err := runCLI(t, "dr", "backup", "--data-dir", dir, "--out", bundles["command"], "--passphrase-file", passFile)
	if err != nil {
		t.Fatalf("no backup while a sealer key is empty: %v\n%s", err, out)
	}
	if strings.Contains(out, "run dr backup with the OLIVARES_*_KEY variables") {
		t.Fatalf("the backup blames a variable for an empty key file:\n%s", out)
	}
	for from, bundle := range bundles {
		m, _, err := openVerifiedBundle(bundle, t.TempDir(), kekFlags{passphraseFile: passFile}, false)
		if err != nil {
			t.Fatalf("%s: %v", from, err)
		}
		carried := map[string]bool{}
		for _, k := range m.Keys {
			carried[k.Name] = true
		}
		if carried[secretStoreKeyFile] || !carried[totpSeedKeyFile] || !carried[federationSecretKeyFile] || !carried[eventingSecretKeyFile] {
			t.Errorf("%s: the bundle carries %v", from, carried)
		}
		named := false
		for _, n := range m.NotIncluded {
			named = named || n.Name == secretStoreKeyFile && strings.Contains(n.Reason, "holds no whole key") && strings.Contains(n.Reason, "olivares doctor")
		}
		if !named {
			t.Errorf("%s: the bundle does not name the key it leaves out: %+v", from, m.NotIncluded)
		}
	}
}

// doctor names a key file that is gone while the store keeps what it sealed. It calls the key lost,
// and gives the command that starts over, only once a start of the engine has said so: until then
// the engine may have the key from its own environment. It says nothing of a key that a start will
// simply make.
func TestDoctorTellsALostKeyFromOneNotMadeYet(t *testing.T) {
	none := func(string) string { return "" }
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: t.TempDir()}, none); c.Status != "pass" {
		t.Fatalf("doctor before a first start = %+v", c)
	}
	dir := firstStartWithASecret(t)
	if err := os.Remove(filepath.Join(dir, totpSeedKeyFile)); err != nil {
		t.Fatal(err)
	}
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none); c.Status != "pass" {
		t.Fatalf("doctor over a missing key with nothing sealed under it = %+v", c)
	}
	if err := os.Remove(filepath.Join(dir, secretStoreKeyFile)); err != nil {
		t.Fatal(err)
	}
	c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none)
	if c.Status != "unknown" || c.Required || !strings.Contains(c.Detail, "1 stored secret(s)") ||
		!strings.Contains(c.Remediation, secretStoreKeyEnv) || strings.Contains(c.Detail+c.Remediation, "keys reset-") {
		t.Fatalf("doctor over a missing key that sealed a secret, before a start = %+v", c)
	}
	if err := mustStartSealerTest(t, dir, io.Discard).Close(); err != nil {
		t.Fatal(err)
	}
	c = doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none)
	if c.Status != "fail" || !c.Required || !strings.Contains(c.Detail, "1 stored secret(s)") || !strings.Contains(c.Remediation, "olivares keys reset-store") {
		t.Fatalf("doctor over a key that a start found lost = %+v", c)
	}
}

// A server whose key file is gone starts with the feature off and records the loss. Given the key in
// its environment it works, and the record goes: doctor and the backups of a command would go on
// taking the key for lost.
func TestAStartWithTheKeyInItsEnvironmentForgetsTheLoss(t *testing.T) {
	dir := firstStartWithASecret(t)
	path := filepath.Join(dir, secretStoreKeyFile)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{"", strings.TrimSpace(string(key))} {
		t.Setenv(secretStoreKeyEnv, given)
		eng := mustStartSealerTest(t, dir, io.Discard)
		if works := eng.secretStore.SealerWired(); works != (given != "") {
			t.Errorf("the key in the environment: %v, the secret store works: %v", given != "", works)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		if recorded := fileExistsAt(path + lostKeyMarkerExt); recorded != (given == "") {
			t.Errorf("the key in the environment: %v, the key is recorded as lost: %v", given != "", recorded)
		}
	}
}

// A key file that is there and that the engine refuses, or that this account cannot read, is no
// pass: doctor names it, and hides nothing it has to say of the others.
func TestDoctorNamesAKeyFileTheEngineRefuses(t *testing.T) {
	none := func(string) string { return "" }
	dir := firstStartWithASecret(t)
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none); c.Status != "pass" {
		t.Fatalf("doctor over four whole keys = %+v", c)
	}
	open := filepath.Join(dir, totpSeedKeyFile)
	if err := os.Chmod(open, 0o644); err != nil {
		t.Fatal(err)
	}
	refused := open + " is there, but the engine refuses it"
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none); c.Status != "fail" ||
		!strings.Contains(c.Detail, refused) || !strings.Contains(c.Remediation, "chmod 0600 "+shellQuote(open)) {
		t.Fatalf("doctor over a key file that other accounts can read = %+v", c)
	}
	if err := os.Truncate(filepath.Join(dir, secretStoreKeyFile), 0); err != nil {
		t.Fatal(err)
	}
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none); c.Status != "fail" ||
		!strings.Contains(c.Detail, "1 stored secret(s)") || !strings.Contains(c.Detail, refused) {
		t.Fatalf("doctor over a refused key file beside a lost key = %+v", c)
	}
	if os.Geteuid() == 0 {
		return // root reads every file
	}
	closed := filepath.Join(t.TempDir(), totpSeedKeyFile)
	if err := os.WriteFile(closed, nil, 0); err != nil {
		t.Fatal(err)
	}
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: filepath.Dir(closed)}, none); c.Status != "unknown" || !strings.Contains(c.Detail, closed) {
		t.Fatalf("doctor over a key file this account cannot read = %+v", c)
	}
}

// The service can have a key from its configuration only, which the shell that runs doctor does not
// have. Such a key is not lost, and while doctor cannot use that configuration it does not say that
// one is.
func TestDoctorTakesTheKeysOfTheService(t *testing.T) {
	o, none := doctorOptions{dataDir: firstStartWithASecret(t)}, func(string) string { return "" }
	file := filepath.Join(o.dataDir, secretStoreKeyFile)
	key, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	_, setEnv := serverEnvEstate(t, o.dataDir)
	setEnv("OLIVARES_PUBLIC_URL=https://olivares.example.test\n")
	if c := doctorSealerKeys(context.Background(), o, none); c.Status != "unknown" || c.Required || !strings.Contains(c.Detail, "1 stored secret(s)") {
		t.Fatalf("doctor over a key that nothing here supplies = %+v", c)
	}
	envFile := setEnv(secretStoreKeyEnv + "=" + string(key))
	if c := doctorSealerKeys(context.Background(), o, none); c.Status != "pass" {
		t.Fatalf("doctor over a key that the service's configuration supplies = %+v", c)
	}
	if err := os.Chmod(envFile, 0o666); err != nil {
		t.Fatal(err)
	}
	if c := doctorSealerKeys(context.Background(), o, none); c.Status != "unknown" || !c.Required ||
		!strings.Contains(c.Detail, envFile+" was not used (it is writable by group or others") || !strings.Contains(c.Remediation, envFile) {
		t.Fatalf("doctor over a configuration it does not trust = %+v", c)
	}
}

// The look of `olivares upgrade` at the registered folders, and that of doctor at the homes, boot
// without the environment of the service. A key that it gives the service, or may give, is not
// lost: they report no fault, and leave no key file and no record of a loss beside the store. They
// report one that a start of the engine recorded.
func TestACommandDoesNotCallAKeyOfTheServiceLost(t *testing.T) {
	dir := firstStartWithASecret(t)
	file := filepath.Join(dir, secretStoreKeyFile)
	key, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	env := secretStoreKeyEnv + "=" + string(key)
	other := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)) + "\n"
	_, setEnv := serverEnvEstate(t, dir)
	for _, c := range []struct {
		name, env, file   string
		mode              os.FileMode
		lost, says, opens bool
	}{
		{name: "nothing here supplies it", mode: 0o640},
		{name: "nothing here supplies it, and a start recorded the loss", mode: 0o640, lost: true, says: true},
		{name: "the configuration supplies it", env: env, mode: 0o640},
		{name: "the configuration supplies it, and 1.0.5 left another key", env: env, file: other, mode: 0o640},
		{name: "the configuration and the file hold it", env: env, file: string(key), mode: 0o640, opens: true},
		{name: "the configuration is not trusted", mode: 0o666},
	} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if c.file != "" {
			if err := os.WriteFile(file, []byte(c.file), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.RemoveAll(file + lostKeyMarkerExt); err != nil {
			t.Fatal(err)
		}
		if c.lost {
			if err := os.WriteFile(file+lostKeyMarkerExt, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(setEnv(c.env), c.mode); err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		prepareCompositionTestBoot(t)
		eng, err := boot(context.Background(), bootConfig{
			DataDir: dir, Version: version, ReadOnly: true, NoIngest: true,
			Logger: slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelError})),
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if opens := eng.secretStore.SealerWired(); opens != c.opens {
			t.Errorf("%s: the boot works with the store's key: %v, want %v", c.name, opens, c.opens)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		if said := strings.Contains(log.String(), "secret-store"); said != c.says {
			t.Errorf("%s: the boot reported a fault of the key: %v, want %v\n%s", c.name, said, c.says, log.String())
		}
		if now, err := os.ReadFile(file); string(now) != c.file {
			t.Errorf("%s: a boot that only reads changed the key file: %d bytes, %v", c.name, len(now), err)
		}
		if recorded := fileExistsAt(file + lostKeyMarkerExt); recorded != c.lost {
			t.Errorf("%s: after a boot that only reads the key is recorded as lost: %v, want %v", c.name, recorded, c.lost)
		}
	}
}

// A server that has its keys from a drop-in of its unit, and no stored secret yet, starts again after
// a command run by hand, which does not have them. The store goes on recording the engine's key: a
// command that writes recorded one of its own in its place, and the next start of the engine refused
// its key. A command that only reads leaves no key file.
func TestACommandLeavesTheStoreItsRecordOfTheKey(t *testing.T) {
	dir := seededAuditDataDir(t)
	supply := func(value string) {
		for _, spec := range sealerKeySpecs {
			t.Setenv(spec.env, value)
		}
	}
	start := func(after string) {
		t.Helper()
		supply(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
		eng, err := startSealerTest(t, dir, io.Discard)
		if err != nil {
			t.Fatalf("the start %s: %v", after, err)
		}
		if on := eng.secretStore.SealerWired(); !on {
			t.Errorf("the start %s has no secret store", after)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
	}
	start("on a new data directory")
	keyFiles := func() (found []string) {
		for _, spec := range sealerKeySpecs {
			if state := sealerKeyFileState(filepath.Join(dir, spec.file)); state != keyFileMissing {
				found = append(found, spec.file+" "+state)
			}
		}
		return found
	}
	for _, c := range []struct {
		name  string
		cfg   bootConfig
		empty bool // an empty key file of the store is there
	}{
		{name: "after a command that only reads", cfg: bootConfig{ReadOnly: true}},
		{name: "after a command that writes", cfg: bootConfig{NoImplicitInstall: true}},
		{name: "after a command that only reads beside an empty key file", cfg: bootConfig{ReadOnly: true}, empty: true},
		{name: "after a command that writes beside an empty key file", cfg: bootConfig{NoImplicitInstall: true}, empty: true},
	} {
		var want []string
		for _, spec := range sealerKeySpecs {
			if err := os.RemoveAll(filepath.Join(dir, spec.file)); err != nil {
				t.Fatal(err)
			}
		}
		if c.empty {
			if err := os.WriteFile(filepath.Join(dir, secretStoreKeyFile), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			want = []string{secretStoreKeyFile + " " + keyFileEmpty}
		}
		supply("")
		var log bytes.Buffer
		c.cfg.DataDir, c.cfg.Engine, c.cfg.Version, c.cfg.NoIngest = dir, "sqlite", version, true
		c.cfg.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))
		prepareCompositionTestBoot(t)
		eng, err := boot(context.Background(), c.cfg)
		if err != nil {
			t.Fatalf("%s: the command: %v", c.name, err)
		}
		if eng.secretStore.SealerWired() {
			t.Errorf("%s: the command works with a key that is not the store's", c.name)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		// How the engine reports a fault of a key. A module may still say what it cannot read without it.
		if said := log.String(); strings.Contains(said, `msg="secret-store: `) || strings.Contains(said, `msg="sealer keys: `) {
			t.Errorf("%s: the command reported a fault of the key:\n%s", c.name, said)
		}
		found := keyFiles()
		if !c.cfg.ReadOnly { // it makes the three others, which the engine does not read
			found = slices.DeleteFunc(found, func(f string) bool { return !strings.HasPrefix(f, secretStoreKeyFile) })
		}
		if !slices.Equal(found, want) {
			t.Errorf("%s: the key files are %q, want %q", c.name, found, want)
		}
		start(c.name)
	}
}

// A boot that only reads, or that verifies a backup or a restore, replaces no key and records no
// reset, whatever is at the key's name: the store it reads must end where its bundle says.
func TestADRVerifyBootReplacesNoSealerKey(t *testing.T) {
	dir, eng := startedOnce(t)
	for name, cfg := range map[string]bootConfig{"verify": {DRVerify: true}, "read-only": {ReadOnly: true}} {
		for _, spec := range sealerKeySpecs {
			for _, body := range []string{"", "cut"} {
				path := filepath.Join(dir, spec.file)
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg.DataDir = dir
				b := &bootState{cfg: cfg, log: discardLog(), eng: store.EngineSQLite, st: eng.store}
				f, said := b.settleSealerKey(context.Background(), spec, path, storeSealedReader(eng.store))
				if !said || f.minted || f.setAside != "" {
					t.Fatalf("%s %s %q: said=%v minted=%v set aside=%q", name, spec.purpose, body, said, f.minted, f.setAside)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != body {
					t.Fatalf("%s %s: the file was %q and is %q (%v)", name, spec.purpose, body, got, err)
				}
			}
		}
	}
	if _, recorded, err := auth.SecretStoreHoldings(context.Background(), eng.store); err != nil || !recorded {
		t.Fatalf("the record of the store's key was removed (recorded=%v, %v)", recorded, err)
	}
}

// While a backup lacks a sealer key, an earlier bundle may be the only copy of it: no retention
// deletes one, here or offsite, and the document says so. With the key back, retention runs.
func TestNoBackupIsPrunedWhileASealerKeyIsLost(t *testing.T) {
	dir := firstStartWithASecret(t)
	path := filepath.Join(dir, secretStoreKeyFile)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	passphrase := l3Passphrase(t)
	holder := filepath.Join(t.TempDir(), "holder.drbundle")
	if _, stderr, err := execRootOwnProcess(t, "dr", "backup", "--data-dir", dir, "--out", holder, "--passphrase-file", passphrase); err != nil {
		t.Fatalf("the backup that holds the key: %v\n%s", err, stderr)
	}
	for _, tc := range []struct {
		name    string
		lose    func() error
		earlier string // the bundle the earlier local one is a copy of; none: a file that is no bundle
		env     string
		prune   bool
	}{
		{"empty", func() error { return os.Truncate(path, 0) }, "", "", false},
		{"missing, and recorded lost", func() error {
			return errors.Join(os.Remove(path), os.WriteFile(path+lostKeyMarkerExt, nil, 0o600))
		}, "", "", false},
		// Deleted under a running server: no start has recorded the loss.
		{"missing, and the earlier bundle holds it", func() error { return os.Remove(path + lostKeyMarkerExt) }, holder, "", false},
		// The variable may be one only the server has: no earlier bundle ever held the key.
		{"missing, and no earlier bundle holds it", func() error { return nil }, "", "", true},
		{"missing, and supplied by its variable", func() error { return nil }, holder, strings.TrimSpace(string(key)), true},
		{"back", func() error { return os.WriteFile(path, key, 0o600) }, holder, "", true},
	} {
		if err := tc.lose(); err != nil {
			t.Fatal(err)
		}
		t.Setenv(secretStoreKeyEnv, tc.env)
		for _, retention := range []string{"--gfs-keep-last=1", "--retain-days=7"} {
			out := t.TempDir()
			stale := filepath.Join(out, "aa-stale.drbundle")
			l3StaleBundle(t, stale)
			if tc.earlier != "" {
				b, err := os.ReadFile(tc.earlier)
				if err := errors.Join(err, os.WriteFile(stale, b, 0o600), os.Chtimes(stale, l3StaleTime(), l3StaleTime())); err != nil {
					t.Fatal(err)
				}
			}
			_, mock, offsite := newMockOffsite(t)
			mock.mu.Lock()
			mock.objects["aa-old.drbundle"] = []byte("old")
			mock.mu.Unlock()
			stdout, stderr, err := execRootOwnProcess(t, append([]string{"dr", "backup", "--data-dir", dir, "--out", filepath.Join(out, "zz-new.drbundle"),
				"--passphrase-file", passphrase, retention, "-o", "json"}, offsite...)...)
			if err != nil {
				t.Fatalf("%s, %s: %v\n%s", tc.name, retention, err, stderr)
			}
			var doc drBackupResult
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatal(err)
			}
			gfs := strings.HasPrefix(retention, "--gfs")
			var skipped []string
			if !tc.prune {
				if skipped = []string{"local"}; gfs {
					skipped = append(skipped, "offsite")
				}
			}
			if !slices.Equal(doc.Retention.Skipped, skipped) {
				t.Errorf("%s, %s: retention.skipped = %v, want %v", tc.name, retention, doc.Retention.Skipped, skipped)
			}
			if said := strings.Contains(stderr, "retention skipped") && strings.Contains(stderr, secretStoreKeyFile); said == tc.prune {
				t.Errorf("%s, %s: the command says why it keeps the backups: %v\n%s", tc.name, retention, said, stderr)
			}
			if _, err := os.Stat(stale); errors.Is(err, os.ErrNotExist) != tc.prune {
				t.Errorf("%s, %s: the earlier local bundle: %v, want it deleted: %v", tc.name, retention, err, tc.prune)
			}
			mock.mu.Lock()
			_, kept := mock.objects["aa-old.drbundle"]
			mock.mu.Unlock()
			if kept == (tc.prune && gfs) {
				t.Errorf("%s, %s: the earlier offsite bundle kept: %v", tc.name, retention, kept)
			}
		}
	}
}

// While a key file is gone the server goes on with the key its start read, so nothing says it is
// lost before the next start, which will not have it. The server's own backup names the file, and
// the expired backup that may carry the key is kept until the file is back.
func TestTheScheduleKeepsExpiredBackupsWhileAKeyFileIsGone(t *testing.T) {
	ctx := context.Background()
	dir := firstStartWithASecret(t)
	eng := mustStartSealerTest(t, dir, io.Discard)
	if err := eng.api.SeedDefaultBackupSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	h := eng.api.Handler()
	if code, _, raw := doDemoViewJSON(t, h, http.MethodPut, "/v1/console/dr/schedule", consoleLogin(t, h), "",
		map[string]any{"enabled": true, "cron": "* * * * *", "retain_days": 30, "verify_cron": ""}); code != http.StatusOK {
		t.Fatalf("set the schedule = %d %s", code, raw)
	}
	now := time.Now().UTC()
	backups := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	expired := filepath.Join(backups, "expired.drbundle")
	f, err := os.OpenFile(expired, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := dr.NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(dr.WriteAuthenticatedBundle(f, dr.BundleInput{
		Manifest: &dr.Manifest{CreatedAt: now.AddDate(-1, 0, 0).Format(time.RFC3339), EngineKind: "sqlite",
			Store: dr.StoreSnapshot{Method: dr.MethodPITR, File: "external"}},
		KEK: cipher.Params(),
	}, cipher), f.Close()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, secretStoreKeyFile)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name   string
		change func() error
		gone   bool
	}{
		{"gone", func() error { return os.Remove(path) }, true},
		{"back", func() error { return os.WriteFile(path, key, 0o600) }, false},
	} {
		if err := tc.change(); err != nil {
			t.Fatal(err)
		}
		if ran, err := eng.api.RunDueScheduledBackup(ctx, now.Add(time.Duration(2*i+2)*time.Minute)); err != nil || !ran {
			t.Fatalf("the backup due with the key file %s: ran=%v, %v", tc.name, ran, err)
		}
		if _, err := os.Stat(expired); (err == nil) != tc.gone {
			t.Fatalf("the expired backup with the key file %s: %v, want it kept: %v", tc.name, err, tc.gone)
		}
		bundles, err := filepath.Glob(filepath.Join(backups, "olivares-*.drbundle"))
		if err != nil || len(bundles) == 0 {
			t.Fatalf("the backup folder with the key file %s: %v, %v", tc.name, bundles, err)
		}
		named := slices.ContainsFunc(l3Manifest(t, slices.Max(bundles)).NotIncluded, func(n dr.NotIncluded) bool {
			return n.Name == secretStoreKeyFile && strings.Contains(n.Reason, "it is missing") && strings.Contains(n.Reason, "olivares doctor")
		})
		if named != tc.gone {
			t.Fatalf("the backup with the key file %s names it as missing: %v", tc.name, named)
		}
	}
}
