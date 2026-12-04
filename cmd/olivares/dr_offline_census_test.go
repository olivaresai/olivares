// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

type drCensusFixture struct{ sdk.Module }

func (drCensusFixture) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "dr-census-fixture"}
}

func (drCensusFixture) RegisterSchema(reg store.ExtensionRegistry) error {
	desc := censusFixtureDescriptor("fixture.dr_receipt", model.KindText, model.None("fixture receipt: dr_offline_census_test.go:1"))
	desc.AppendOnly = true
	return reg.Register(desc)
}

// fullerCensusDataDir is a data directory whose store another edition wrote: one more real
// module schema than this binary registers, as a fuller edition does.
func fullerCensusDataDir(t *testing.T) string {
	t.Helper()
	prepareCompositionTestBoot(t)
	previous := version
	version = "1.9.0"
	t.Cleanup(func() { version = previous })
	dir := t.TempDir()
	ctx := context.Background()
	b := &bootState{cfg: bootConfig{DataDir: dir, Engine: "sqlite", Version: version, NoIngest: true, Logger: discardLog()}}
	defer b.unwind()
	for _, phase := range []func(context.Context) error{b.configure, b.loadSigningCustody, b.buildRuntime} {
		if err := phase(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Register an additional real module schema before store creation, exactly
	// as a fuller edition does. Never edit bootstrap receipts to manufacture it.
	if err := b.rt.AddModule(drCensusFixture{}, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := b.openStore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.st.System(ctx, func(sc store.SystemScope) error {
		if _, err := sc.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		_, err := sc.CreateOrg(ctx, model.Org{Name: "Offline census", Slug: "offline-census", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := b.signer.CheckpointAll(ctx, b.st); err != nil {
		t.Fatal(err)
	}
	b.unwind()
	if eng, err := drBoot(ctx, drFlags{dataDir: dir, engineKind: "sqlite"}); err == nil {
		_ = eng.Close()
		t.Fatal("runtime admission accepted a foreign module census")
	} else if !strings.Contains(err.Error(), "bootstrap history is not an exact compiled") {
		t.Fatalf("unexpected runtime refusal: %v", err)
	}
	return dir
}

// A backup run with the engine stopped records its ledger entry in the store, as this binary.
// A store another edition wrote (a fuller module census) cannot be opened by it to write that
// entry, so the backup refuses before it touches anything, and names the step.
func TestDROfflineBackupOfAnotherEditionsStoreRefusesBeforeTouchingIt(t *testing.T) {
	dir := fullerCensusDataDir(t)
	before, err := os.ReadFile(filepath.Join(dir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(t.TempDir(), "kek")
	if err := os.WriteFile(key, bytes.Repeat([]byte{0x41}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", dir, "--out", bundle, "--kek-key-file", key)
	if err == nil {
		t.Fatalf("an offline backup of another edition's store was not refused:\n%s", out)
	}
	const step = "run the backup with the olivares of the edition that wrote this store, or start its engine so it records the backup"
	if !strings.Contains(out+err.Error(), step) {
		t.Fatalf("the refusal does not name the step %q: %v\n%s", step, err, out)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("a refused backup left a bundle: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a refused offline backup changed the store's bytes")
	}
}

func TestDROfflineReaderNeverMintsMissingSigningKey(t *testing.T) {
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	seedDataDir(t, dir)
	key := filepath.Join(dir, "audit-signing.key")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	reader, err := drReadBoot(t.Context(), dir, filepath.Join(dir, "olivares.db"))
	if err == nil {
		_ = reader.Close()
		t.Fatal("offline DR accepted missing signing custody")
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatalf("offline DR minted a signing key: %v", err)
	}
}

// A bundle the fuller edition's olivares took of its own store (the step a refusal names) is
// verified offline by this binary: verify reads the bundle's snapshot without admitting the
// store's module census.
func TestDROfflineVerifyOfAnotherEditionsBundle(t *testing.T) {
	dir := fullerCensusDataDir(t)
	key := filepath.Join(t.TempDir(), "kek")
	if err := os.WriteFile(key, bytes.Repeat([]byte{0x41}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	// The fuller edition's olivares registers the module this binary lacks.
	base := drBackupSchemaRegistrar
	drBackupSchemaRegistrar = func(log *slog.Logger) (func(store.ExtensionRegistry) error, error) {
		register, err := base(log)
		if err != nil {
			return nil, err
		}
		return func(reg store.ExtensionRegistry) error {
			if err := register(reg); err != nil {
				return err
			}
			return drCensusFixture{}.RegisterSchema(reg)
		}, nil
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", dir, "--out", bundle, "--kek-key-file", key)
	drBackupSchemaRegistrar = base
	if err != nil {
		t.Fatalf("the fuller edition's own backup: %v\n%s", err, out)
	}
	if out, err := runDR(t, "verify", "--in", bundle, "--kek-key-file", key); err != nil {
		t.Fatalf("offline verify of another edition's bundle: %v\n%s", err, out)
	}
}
