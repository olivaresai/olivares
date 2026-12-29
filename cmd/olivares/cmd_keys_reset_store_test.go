// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The way out when the store's key is lost (olivares keys reset-store), and doctor
// reading a store that serve is given only by --dsn. These run as subtests of the store
// key's tests in secret_store_key_check_test.go, so the root package does not grow.

// recordOf returns the record's entries of one action, each with its meta, and the
// stored meta as written.
func (e *rotateEstate) recordOf(t *testing.T, action string) ([]model.AuditEvent, []string) {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	var events []model.AuditEvent
	var raw []string
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != action {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			events, raw = append(events, ev), append(raw, meta)
			return nil
		})
	}); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return events, raw
}

// storedSecrets counts the rows of the secret store that are stored secrets (not the
// check value of the store's key).
func (e *rotateEstate) storedSecrets(t *testing.T) int {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	n := 0
	if err := eng.store.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(ctx, model.Query{Limit: 1000})
		for _, row := range rows {
			if auth.ValidateSecretName(row.Name) == "" {
				n++
			}
		}
		return err
	}); err != nil {
		t.Fatalf("read the stored secrets: %v", err)
	}
	return n
}

// resetStoreRecoversAStoreWhoseKeyIsLost: the store records its key; that key is
// lost (another key file in its place) and the engine refuses to start. Without
// --confirm-lost-key the command changes nothing. With it, it removes every stored
// secret and the check value, says what it removed by name and kind (never a value
// or a key), writes one entry in the record, and the engine then starts with the key
// in effect and records it. Run again, it removes nothing. The record verifies.
// A subtest of TestEngineRefusesAStoreKeyThatIsNotTheKeyInEffect, the refusal it
// is the way out of.
func resetStoreRecoversAStoreWhoseKeyIsLost(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		old := e.keyFile(t, rotateStoreKeyFileName)
		// A start records the store's key. A command's boot is one; a serving engine would
		// keep PostgreSQL's writer lease past its own end, and the reset refuses beside it.
		_ = e.boot(t).Close()
		e.recordsKeyCheckOf(t, old)
		before := e.storedSecrets(t)
		if before < len(e.secrets) {
			t.Fatalf("the estate holds %d stored secrets, want at least %d", before, len(e.secrets))
		}

		// The key is lost: the node now has another one.
		_, fresh := otherStoreKey(t)
		if err := os.WriteFile(filepath.Join(e.dir, rotateStoreKeyFileName), fresh, 0o600); err != nil {
			t.Fatal(err)
		}
		// The engine refuses that key. On PostgreSQL a refused start inside this test process
		// keeps the writer lease a process that exits would let go (the second-node test
		// proves that refusal), so there the refusal is read as doctor reads it.
		if e.postgres {
			if c := doctorSecretStoreKey(context.Background(), e.dir, "", "", func(string) string { return "" }); c.Status != "fail" {
				t.Fatalf("doctor with the key in effect after the loss = %+v, want fail", c)
			}
		} else {
			e.refusesToStart(t, old, fresh)
		}

		args := []string{"keys", "reset-store", "--data-dir", e.dir, "--actor", "marta@contabilidad.example", "--reason", "store key lost with the old server"}
		out, err := runRotateStore(t, args...)
		if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "--"+resetStoreConfirmFlag) {
			t.Fatalf("reset-store without --%s = %v, want a usage refusal naming it\n%s", resetStoreConfirmFlag, err, out)
		}
		e.recordsKeyCheckOf(t, old)
		if got := e.storedSecrets(t); got != before {
			t.Fatalf("the refused reset changed the store: %d stored secrets, want %d", got, before)
		}
		if out, err := runRotateStore(t, "keys", "reset-store", "--data-dir", e.dir, "--"+resetStoreConfirmFlag); err == nil {
			t.Fatalf("reset-store without --actor and --reason ran:\n%s", out)
		}

		out, err = runRotateStore(t, append(args, "--"+resetStoreConfirmFlag)...)
		if err != nil {
			t.Fatalf("reset-store: %v\n%s", err, out)
		}
		for _, s := range e.secrets {
			if !strings.Contains(out, s.name) {
				t.Errorf("the output does not name the removed %s %q:\n%s", s.kind, s.name, out)
			}
			if strings.Contains(out, s.value) {
				t.Errorf("the output holds the value of %q", s.name)
			}
		}
		for _, keyFile := range [][]byte{old, fresh} {
			for _, form := range rotateKeyForms(t, keyFile) {
				if bytes.Contains([]byte(out), form) {
					t.Errorf("the output holds a key:\n%s", out)
				}
			}
		}
		for _, want := range []string{"Removed ", auth.SecretStoreKeyResetAction, "Next: start the engine"} {
			if !strings.Contains(out, want) {
				t.Errorf("the output does not say %q:\n%s", want, out)
			}
		}
		if n := len(e.storeKeyChecks(t)); n != 0 {
			t.Errorf("the store still records %d check values after the reset", n)
		}
		if got := e.storedSecrets(t); got != 0 {
			t.Errorf("%d stored secrets the lost key sealed are still stored", got)
		}
		events, raw := e.recordOf(t, auth.SecretStoreKeyResetAction)
		if len(events) != 1 {
			t.Fatalf("the record holds %d entries of the reset, want one", len(events))
		}
		if events[0].Actor == "" || !strings.Contains(raw[0], "store key lost with the old server") ||
			events[0].Meta["entries_removed"] != float64(before) || events[0].Meta["check_value_cleared"] != true {
			t.Errorf("the reset's entry = %+v", events[0])
		}
		for _, s := range e.secrets {
			if strings.Contains(raw[0], s.value) {
				t.Errorf("the reset's entry holds the value of %q", s.name)
			}
		}

		// The next start records the key in effect, in the record too; a reset then
		// removes nothing; and the engine serves.
		_ = e.boot(t).Close()
		e.recordsKeyCheckOf(t, fresh)
		if recorded, _ := e.recordOf(t, auth.SecretStoreKeyRecordAction); len(recorded) == 0 {
			t.Error("the record holds no entry of the check value recorded after the reset")
		}
		out, err = runRotateStore(t, append(args, "--"+resetStoreConfirmFlag)...)
		if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "nothing is lost") {
			t.Errorf("a second reset = %v, want the refusal that nothing is lost\n%s", err, out)
		}
		e.recordVerifies(t)
		if started, _, err := e.serve(t); !started {
			t.Fatalf("the engine does not start after the reset: %v", err)
		}
	})
}

// storeGivenOnlyByDSN leaves the estate as serve finds it with --engine and --dsn and
// nothing in the data directory that names its store: the SQLite file moved out of
// the data directory, or PostgreSQL's saved configuration set aside. It returns the
// --engine and --dsn serve is given.
func (e *rotateEstate) storeGivenOnlyByDSN(t *testing.T) (engine, dsn string) {
	t.Helper()
	if !e.postgres {
		elsewhere := filepath.Join(t.TempDir(), "store")
		if err := os.Mkdir(elsewhere, 0o700); err != nil {
			t.Fatal(err)
		}
		matches, _ := filepath.Glob(filepath.Join(e.dir, "olivares.db*"))
		for _, m := range matches {
			if err := os.Rename(m, filepath.Join(elsewhere, filepath.Base(m))); err != nil {
				t.Fatal(err)
			}
		}
		return "sqlite", filepath.Join(elsewhere, "olivares.db")
	}
	saved := filepath.Join(e.dir, "postgres")
	app, err := os.ReadFile(filepath.Join(saved, "app.dsn"))
	if err != nil {
		t.Fatal(err)
	}
	aside := filepath.Join(t.TempDir(), "postgres")
	if err := os.Rename(saved, aside); err != nil {
		t.Fatal(err)
	}
	// Put it back for the cleanup that drops the estate's database.
	t.Cleanup(func() { _ = os.Rename(aside, saved) })
	t.Setenv("OLIVARES_TEST_SERVE_DSN", strings.TrimSpace(string(app)))
	return "postgres", "env:OLIVARES_TEST_SERVE_DSN"
}

// doctorReadsAStoreGivenOnlyByDSN: for a store serve is given only by --dsn,
// doctor without it cannot name the store and says what to pass; with the same
// --engine and --dsn it compares the key with the store's. A subtest of
// TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect.
func doctorReadsAStoreGivenOnlyByDSN(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		ctx := context.Background()
		if started, _, err := e.serve(t); !started {
			t.Fatalf("the engine does not start: %v", err)
		}
		key := e.keyFile(t, rotateStoreKeyFileName)
		e.recordsKeyCheckOf(t, key)
		engine, dsn := e.storeGivenOnlyByDSN(t)
		none := func(string) string { return "" }

		c := doctorSecretStoreKey(ctx, e.dir, "", "", none)
		if c.Status != "unknown" || !strings.Contains(c.Remediation, "--dsn") {
			t.Errorf("doctor without --dsn = %+v, want unknown and the flags to pass", c)
		}
		c = doctorSecretStoreKey(ctx, e.dir, engine, dsn, none)
		if c.Status != "pass" || !c.Required || !strings.Contains(c.Detail, "is the store's") {
			t.Errorf("doctor with serve's --engine %s and --dsn = %+v, want pass", engine, c)
		}
		wrongEnv, _ := otherStoreKey(t)
		withWrong := func(name string) string {
			if name == secretStoreKeyEnv {
				return wrongEnv
			}
			return ""
		}
		if c := doctorSecretStoreKey(ctx, e.dir, engine, dsn, withWrong); c.Status != "fail" {
			t.Errorf("doctor with --dsn and another key = %+v, want fail", c)
		}
	})
}

// serviceConfiguration makes the estate a package install whose env file holds the lines.
func (e *rotateEstate) serviceConfiguration(t *testing.T, lines ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "olivares.env")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	orig := installConfigFor
	t.Cleanup(func() { installConfigFor = orig })
	installConfigFor = func(dir string) string {
		if dir == e.dir {
			return file
		}
		return ""
	}
	return file
}

// doctorReadsTheKeyOfTheServiceConfiguration: the service's key is moved from the data
// directory to its env file. A doctor run by hand compares that key with the store, with no
// key file there and with a new one a later command left; a variable of its own wins over
// the file, and a file it cannot trust is an unknown, never a verdict. A subtest of
// TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect.
func doctorReadsTheKeyOfTheServiceConfiguration(t *testing.T) {
	ctx := context.Background()
	none := func(string) string { return "" }
	e := newRotateEstate(t, false)
	_ = e.boot(t).Close() // a start records the check value of the key
	key := e.keyFile(t, rotateStoreKeyFileName)
	keyFile := filepath.Join(e.dir, rotateStoreKeyFileName)
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	config := e.serviceConfiguration(t, secretStoreKeyEnv+"="+strings.TrimSpace(string(key)), "OLIVARES_EXTRA_ARGS=--listen=:8443")

	passes := func(when string) {
		t.Helper()
		c := doctorSecretStoreKey(ctx, e.dir, "", "", none)
		if c.Status != "pass" || !c.Required || !strings.Contains(c.Detail, secretStoreKeyEnv+" in "+config) {
			t.Errorf("doctor %s = %+v, want pass, naming the file", when, c)
		}
	}
	passes("with no key file")
	wrongEnv, wrong := otherStoreKey(t)
	if err := os.WriteFile(keyFile, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	passes("with another key file")
	own := func(name string) string {
		if name == secretStoreKeyEnv {
			return wrongEnv
		}
		return ""
	}
	if c := doctorSecretStoreKey(ctx, e.dir, "", "", own); c.Status != "fail" || strings.Contains(c.Detail, config) {
		t.Errorf("doctor with another key in its own environment = %+v, want fail", c)
	}

	if err := os.Chmod(config, 0o666); err != nil { //nolint:gosec // the untrusted file under test
		t.Fatal(err)
	}
	if c := doctorSecretStoreKey(ctx, e.dir, "", "", none); c.Status != "unknown" || !strings.Contains(c.Detail, config) {
		t.Errorf("doctor with a service configuration others can write = %+v, want unknown, naming it", c)
	}
}

// doctorReadsTheStoreOfTheServiceConfiguration: the service's env file names its store too,
// while the data directory still holds the SQLite store of the first start, sealed under
// another key. Doctor compares the service's key with the service's store. When its flags name
// the first store, that store is compared with its own key. A subtest of
// TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect.
func doctorReadsTheStoreOfTheServiceConfiguration(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		ctx := context.Background()
		none := func(string) string { return "" }
		_ = e.boot(t).Close()
		key := strings.TrimSpace(string(e.keyFile(t, rotateStoreKeyFileName)))
		engine, dsn := e.storeGivenOnlyByDSN(t)

		first := newRotateEstate(t, false)
		_ = first.boot(t).Close()
		lines := []string{secretStoreKeyEnv + "=" + key}
		if name, ok := strings.CutPrefix(dsn, "env:"); ok {
			// The DSN is a reference to a variable that only the env file sets.
			lines = append(lines, name+"_OF_THE_SERVICE="+os.Getenv(name))
			dsn += "_OF_THE_SERVICE"
		}
		first.serviceConfiguration(t, append(lines, "OLIVARES_EXTRA_ARGS=--engine="+engine+" --dsn="+dsn)...)

		if c := doctorSecretStoreKey(ctx, first.dir, "", "", none); c.Status != "pass" || !c.Required {
			t.Errorf("doctor on the service's store = %+v, want pass", c)
		}
		if engine != "sqlite" {
			if c := doctorSecretStoreKey(ctx, first.dir, "sqlite", "", none); c.Status != "pass" || strings.Contains(c.Detail, secretStoreKeyEnv) {
				t.Errorf("doctor --engine sqlite = %+v, want the first store and its own key", c)
			}
		}
	})
}

// doctorPassesItsStoreFlagsToTheStoreKeyCheck: `olivares doctor` takes --engine and
// --dsn as serve does, and the store-key check reads the store they name. A subtest of
// TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect.
func doctorPassesItsStoreFlagsToTheStoreKeyCheck(t *testing.T) {
	cmd := newDoctorCmd()
	for _, name := range []string{"engine", "dsn"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("doctor has no --%s", name)
		}
	}
	o, deps := doctorFixture(t)
	o.engine, o.dsn = "postgres", "env:OLIVARES_DSN"
	var gotEngine, gotDSN string
	deps.storeKey = func(_ context.Context, _, engine, dsn string, _ func(string) string) doctorCheck {
		gotEngine, gotDSN = engine, dsn
		return doctorCheck{Name: "secret-store-key", Status: "pass"}
	}
	if _, _, err := runDoctor(context.Background(), o, deps); err != nil {
		t.Fatal(err)
	}
	if gotEngine != "postgres" || gotDSN != "env:OLIVARES_DSN" {
		t.Errorf("the store-key check read --engine %q --dsn %q", gotEngine, gotDSN)
	}
	// Without the flags it names no store: the check finds the service's.
	o.engine, o.dsn = "sqlite", ""
	if _, _, err := runDoctor(context.Background(), o, deps); err != nil {
		t.Fatal(err)
	}
	if gotEngine != "" || gotDSN != "" {
		t.Errorf("with no store flags the store-key check read --engine %q --dsn %q", gotEngine, gotDSN)
	}
}
