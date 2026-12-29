// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A node given a store key that is not the key in effect for its store does not
// start (the owner's decision: fail closed). The store
// records a check value of its key, a keyed MAC of a fixed label under it (the probe
// a backup's manifest already records for the key), where every node reads it.

// storeKeyMismatchSentence is what the refusal and `olivares doctor` both say.
const storeKeyMismatchSentence = "secret store key does not match the key in effect for this store"

// otherStoreKey is a store key no estate was sealed under, as the variable holds
// it and as a key file holds it.
func otherStoreKey(t *testing.T) (env string, keyFile []byte) {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	env = base64.StdEncoding.EncodeToString(raw)
	return env, []byte(env + "\n")
}

// storeKeyChecks reads, without starting an engine (a start may write), the rows of
// the secret store whose names no secret can have. The check value of the store's
// key is the only such row.
func (e *rotateEstate) storeKeyChecks(t *testing.T) []model.SecretEntry {
	t.Helper()
	ctx := context.Background()
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cfg, _, err := offlineStoreConfig(cmd, e.dir, "sqlite", "", "")
	if err != nil {
		t.Fatalf("name the store of %s: %v", e.dir, err)
	}
	reader, err := coreengine.OpenAuthReader(ctx, cfg)
	if err != nil {
		t.Fatalf("open the store of %s to read: %v", e.dir, err)
	}
	defer func() { _ = reader.Close() }()
	var checks []model.SecretEntry
	if err := reader.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(ctx, model.Query{Limit: 1000})
		for _, row := range rows {
			if auth.ValidateSecretName(row.Name) != "" {
				checks = append(checks, row)
			}
		}
		return err
	}); err != nil {
		t.Fatalf("read the store: %v", err)
	}
	return checks
}

// recordsKeyCheckOf fails unless the store records exactly one check value, the
// keyed MAC of the key in keyFile, and returns that row. Neither the key nor any
// of its forms is in it.
func (e *rotateEstate) recordsKeyCheckOf(t *testing.T, keyFile []byte) model.SecretEntry {
	t.Helper()
	checks := e.storeKeyChecks(t)
	if len(checks) != 1 {
		t.Fatalf("the store records %d check values of its key, want one", len(checks))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(keyFile)))
	if err != nil || len(raw) != 32 {
		t.Fatalf("the key file does not hold a 32-byte key: %v", err)
	}
	want := dr.SealerKeyProbe(raw, dr.SecretStoreKeyFile)
	row := checks[0]
	if !strings.Contains(row.ValueSealed, want) {
		t.Errorf("the store's check value is not the keyed MAC of the key in effect")
	}
	stored := []byte(row.Name + "|" + row.ValueSealed + "|" + row.Hint + "|" + row.Description)
	for _, form := range rotateKeyForms(t, keyFile) {
		if bytes.Contains(stored, form) {
			t.Error("the store's check value holds the key")
		}
	}
	return row
}

// forgetStoreKeyCheck leaves the estate as a store made before the check value
// existed: its secrets, and no check value.
func (e *rotateEstate) forgetStoreKeyCheck(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	eng := e.boot(t)
	err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(ctx, model.Query{Limit: 1000})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if auth.ValidateSecretName(row.Name) != "" {
				if err := as.Secrets().Delete(ctx, row.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	_ = eng.Close()
	if err != nil {
		t.Fatalf("remove the check value: %v", err)
	}
	if n := len(e.storeKeyChecks(t)); n != 0 {
		t.Fatalf("the store still records %d check values", n)
	}
}

// refusesToStart fails unless a start of the engine on the estate is refused: no
// listener, a non-zero exit, the sentence and what to do, and no form of any of
// the keys in the refusal.
func (e *rotateEstate) refusesToStart(t *testing.T, keyFiles ...[]byte) {
	t.Helper()
	started, binds, err := e.serve(t)
	if started || binds != 0 {
		t.Fatalf("the engine started with a store key that is not the key in effect (%d listeners held)", binds)
	}
	if err == nil || exitcode.From(err) == 0 {
		t.Fatalf("the refused start must fail with a non-zero exit: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{storeKeyMismatchSentence, secretStoreKeyEnv} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not say %q: %s", want, msg)
		}
	}
	for _, keyFile := range keyFiles {
		for _, form := range rotateKeyForms(t, keyFile) {
			if bytes.Contains([]byte(msg), form) {
				t.Errorf("the refusal holds a key: %s", msg)
			}
		}
	}
}

// TestEngineRefusesAStoreKeyThatIsNotTheKeyInEffect: the store records its key's
// check value; a node given another key in OLIVARES_SECRET_STORE_KEY does not
// start and seals nothing, and a command run with that key seals no secret either.
func TestEngineRefusesAStoreKeyThatIsNotTheKeyInEffect(t *testing.T) {
	t.Run("ResetStoreRecoversAStoreWhoseKeyIsLost", resetStoreRecoversAStoreWhoseKeyIsLost)
	e := newRotateEstate(t, false)
	key := e.keyFile(t, rotateStoreKeyFileName)
	e.recordsKeyCheckOf(t, key)
	rows := e.sealedRows(t)

	wrongEnv, wrong := otherStoreKey(t)
	t.Setenv(secretStoreKeyEnv, wrongEnv)
	e.refusesToStart(t, key, wrong)

	eng := e.boot(t)
	actor, err := auth.NewLocalOperator(auth.LocalOperator{Subject: "fixture", Via: viaCLISecrets, Reason: "must be refused"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.secretStore.Put(context.Background(), actor, auth.GlobalSecretScope, "ops/sealed-with-the-wrong-key", "must not be sealed", ""); err == nil {
		t.Error("a command given a key that is not the key in effect sealed a new secret")
	}
	_ = eng.Close()

	t.Setenv(secretStoreKeyEnv, "")
	if got := e.sealedRows(t); got != rows {
		t.Error("a node given the wrong key changed the stored secrets")
	}
	e.recordsKeyCheckOf(t, key)
	e.opensEverySecret(t, key, "the key in effect")
}

// TestEngineStartsWithTheKeyInEffect: the same key, from the file or from the
// variable, starts the engine, and the start changes nothing.
func TestEngineStartsWithTheKeyInEffect(t *testing.T) {
	e := newRotateEstate(t, false)
	key := e.keyFile(t, rotateStoreKeyFileName)
	check := e.recordsKeyCheckOf(t, key)
	if started, _, err := e.serve(t); !started {
		t.Fatalf("the engine does not start with the key in effect: %v", err)
	}
	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(key)))
	if started, _, err := e.serve(t); !started {
		t.Fatalf("the engine does not start with the key in effect from the variable: %v", err)
	}
	if again := e.recordsKeyCheckOf(t, key); again.ID != check.ID || again.ValueSealed != check.ValueSealed {
		t.Error("a start with the key in effect changed the check value")
	}
	e.engineOpensEverySecret(t)
}

// TestStoreWithoutKeyCheckUpgradesWithTheRightKey: a store made before the check
// value existed starts when the key opens a stored secret, and records the check
// value then; a second start changes nothing. A store with no secret records it at
// its first start.
func TestStoreWithoutKeyCheckUpgradesWithTheRightKey(t *testing.T) {
	t.Run("with secrets", func(t *testing.T) {
		e := newRotateEstate(t, false)
		key := e.keyFile(t, rotateStoreKeyFileName)
		e.forgetStoreKeyCheck(t)
		rows := e.sealedRows(t)
		e.forgetStoreKeyCheck(t)
		if started, _, err := e.serve(t); !started {
			t.Fatalf("a store without a check value does not start with the right key: %v", err)
		}
		check := e.recordsKeyCheckOf(t, key)
		if started, _, err := e.serve(t); !started {
			t.Fatalf("the second start: %v", err)
		}
		if again := e.recordsKeyCheckOf(t, key); again.ID != check.ID || again.ValueSealed != check.ValueSealed {
			t.Error("the second start changed the check value")
		}
		if got := e.sealedRows(t); got != rows {
			t.Error("the upgrade changed a stored secret")
		}
		e.engineOpensEverySecret(t)
	})
	t.Run("no secret yet", func(t *testing.T) {
		clearSealerKeyEnv(t)
		e := &rotateEstate{dir: t.TempDir()}
		seedDataDir(t, e.dir)
		if started, _, err := e.serve(t); !started {
			t.Fatalf("a store with no secret does not start: %v", err)
		}
		e.recordsKeyCheckOf(t, e.keyFile(t, rotateStoreKeyFileName))
	})
}

// TestStoreWithoutKeyCheckRefusesAWrongKey: a store made before the check value
// existed does not start with a key that opens none of its secrets, and records no
// check value of that key.
func TestStoreWithoutKeyCheckRefusesAWrongKey(t *testing.T) {
	e := newRotateEstate(t, false)
	key := e.keyFile(t, rotateStoreKeyFileName)
	e.forgetStoreKeyCheck(t)
	rows := e.sealedRows(t)
	e.forgetStoreKeyCheck(t)

	wrongEnv, wrong := otherStoreKey(t)
	t.Setenv(secretStoreKeyEnv, wrongEnv)
	e.refusesToStart(t, key, wrong)
	if n := len(e.storeKeyChecks(t)); n != 0 {
		t.Errorf("the refused start recorded %d check values", n)
	}

	t.Setenv(secretStoreKeyEnv, "")
	if got := e.sealedRows(t); got != rows {
		t.Error("the refused start changed a stored secret")
	}
}

// TestRotationRecordsTheNewKeysCheck: after `olivares keys rotate-store` the store
// records the check value of the new key, in the same transaction that sealed the
// secrets again, and the engine starts with the new key only.
func TestRotationRecordsTheNewKeysCheck(t *testing.T) {
	onRotateStores(t, func(t *testing.T, e *rotateEstate) {
		oldKey := e.keyFile(t, rotateStoreKeyFileName)
		if out, err := runRotateStore(t, e.rotateArgs(t)...); err != nil {
			t.Fatalf("rotate: %v\n%s", err, out)
		}
		newKey := e.keyFile(t, rotateStoreKeyFileName)
		e.recordsKeyCheckOf(t, newKey)
		if started, _, err := e.serve(t); !started {
			t.Fatalf("the engine does not start with the new key: %v", err)
		}
		t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(oldKey)))
		e.refusesToStart(t, oldKey, newKey)
	})
}

// copyDataDir copies a node's data directory to make another node of the same
// store, as IT provisions one: the same files, the same modes.
func copyDataDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(dst, info.Mode().Perm())
		case !info.Mode().IsRegular():
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = src.Close() }()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, src); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
	if err != nil {
		t.Fatalf("copy the data directory: %v", err)
	}
}

// TestSecondPostgreSQLNodeWithAnotherStoreKeyDoesNotStart: two nodes of one
// PostgreSQL store, the key from OLIVARES_SECRET_STORE_KEY. The first starts; the
// second, given another value, does not serve the store and seals nothing; the first
// still starts. It skips where no PostgreSQL is configured.
func TestSecondPostgreSQLNodeWithAnotherStoreKeyDoesNotStart(t *testing.T) {
	a := newRotateEstate(t, true)
	key := a.keyFile(t, rotateStoreKeyFileName)
	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(key)))
	if started, _, err := a.serve(t); !started {
		t.Fatalf("the first node does not start: %v", err)
	}
	a.recordsKeyCheckOf(t, key)
	rows := a.sealedRows(t)

	b := &rotateEstate{dir: filepath.Join(t.TempDir(), "node-b"), postgres: true, secrets: a.secrets}
	copyDataDir(t, a.dir, b.dir)
	wrongEnv, wrong := otherStoreKey(t)
	t.Setenv(secretStoreKeyEnv, wrongEnv)
	b.refusesToStart(t, key, wrong)

	t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(key)))
	if got := a.sealedRows(t); got != rows {
		t.Error("the second node changed the stored secrets")
	}
	a.recordsKeyCheckOf(t, key)
	if started, _, err := a.serve(t); !started {
		t.Fatalf("the first node does not start after the second was refused: %v", err)
	}
	// Read with the key itself: an engine started now may be a standby until the
	// last node's leadership lapses, and a standby opens no vault item.
	a.opensEverySecret(t, key, "the first node's key")
}

// TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect: `olivares doctor` compares the key
// this host would use with the store, says the refusal's sentence and what to do,
// and changes nothing: on a store without a check value it records none.
func TestDoctorSaysTheStoreKeyIsNotTheKeyInEffect(t *testing.T) {
	t.Run("DoctorReadsAStoreGivenOnlyByDSN", doctorReadsAStoreGivenOnlyByDSN)
	t.Run("DoctorPassesItsStoreFlagsToTheStoreKeyCheck", doctorPassesItsStoreFlagsToTheStoreKeyCheck)
	t.Run("DoctorReadsTheKeyOfTheServiceConfiguration", doctorReadsTheKeyOfTheServiceConfiguration)
	t.Run("DoctorReadsTheStoreOfTheServiceConfiguration", doctorReadsTheStoreOfTheServiceConfiguration)
	e := newRotateEstate(t, false)
	key := e.keyFile(t, rotateStoreKeyFileName)
	getenv := func(string) string { return "" }
	if c := doctorSecretStoreKey(context.Background(), e.dir, "", "", getenv); c.Status != "pass" || !c.Required {
		t.Errorf("doctor with the key in effect = %+v", c)
	}

	wrongEnv, wrong := otherStoreKey(t)
	withWrong := func(name string) string {
		if name == secretStoreKeyEnv {
			return wrongEnv
		}
		return ""
	}
	c := doctorSecretStoreKey(context.Background(), e.dir, "", "", withWrong)
	if c.Status != "fail" || !c.Required || !strings.Contains(c.Detail, storeKeyMismatchSentence) ||
		!strings.Contains(c.Remediation, secretStoreKeyEnv) {
		t.Errorf("doctor with another key = %+v", c)
	}
	for _, keyFile := range [][]byte{key, wrong} {
		for _, form := range rotateKeyForms(t, keyFile) {
			if bytes.Contains([]byte(c.Detail+c.Remediation), form) {
				t.Errorf("doctor's check holds a key: %+v", c)
			}
		}
	}

	e.forgetStoreKeyCheck(t)
	if c := doctorSecretStoreKey(context.Background(), e.dir, "", "", withWrong); c.Status != "fail" {
		t.Errorf("doctor with another key on a store without a check value = %+v", c)
	}
	if c := doctorSecretStoreKey(context.Background(), e.dir, "", "", getenv); c.Status != "pass" {
		t.Errorf("doctor with the key in effect on a store without a check value = %+v", c)
	}
	if n := len(e.storeKeyChecks(t)); n != 0 {
		t.Errorf("doctor recorded %d check values", n)
	}
}
