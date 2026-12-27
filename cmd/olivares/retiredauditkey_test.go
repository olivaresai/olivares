// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// TestAStartWithARetiredAuditKeyIsRefused: the old signing key put back after a rotation. The
// ledger records which key took its place and since when, so the start exits Refused naming
// both, before it signs anything, and the current key starts. Before, the server started
// without a word and signed, and `olivares audit verify` called the ledger corrupt for good.
func TestAStartWithARetiredAuditKeyIsRefused(t *testing.T) {
	ctx := context.Background()
	for name, chain := range map[string]func(*testing.T, *engine) model.TenantID{
		"recorded in the installation's ledger": func(*testing.T, *engine) model.TenantID { return model.SystemTenantID },
		"recorded in one organization's ledger": retiredKeyOrganization,
		"recorded in the ledger of an organization whose service is suspended": func(t *testing.T, eng *engine) model.TenantID {
			tenant := retiredKeyOrganization(t, eng)
			suspendOrganization(t, eng, tenant)
			return tenant
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, keys := t.TempDir(), t.TempDir()
			oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
			oldKey, currentKey := retiredKeyFile(t, oldFile), retiredKeyFile(t, currentFile)
			start := func(keyFile string, cfg bootConfig) (*engine, error) {
				t.Helper()
				prepareCompositionTestBoot(t)
				t.Setenv(envAuditKeyFile, keyFile)
				cfg.DataDir, cfg.Engine, cfg.Version, cfg.Logger = dir, "sqlite", "test", discardLog()
				return boot(ctx, cfg)
			}

			eng, err := start(oldFile, bootConfig{ServeMode: true})
			if err != nil {
				t.Fatalf("first start: %v", err)
			}
			tenant := chain(t, eng)
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
			// The rotation, with the server stopped and the new key in place.
			eng, err = start(currentFile, bootConfig{})
			if err != nil {
				t.Fatalf("start with the new key: %v", err)
			}
			retireAuditKeyIn(t, eng.store, tenant, newRecoveryTestKMS(t), oldKey, currentKey)
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
			entries := ledgerEntryCount(t, dir)

			for mode, cfg := range map[string]bootConfig{
				"the server":          {ServeMode: true},
				"a command":           {},
				"a read-only command": {ReadOnly: true, NoIngest: true},
			} {
				eng, err := start(oldFile, cfg)
				if eng != nil {
					_ = eng.Close()
				}
				if err == nil {
					t.Fatalf("%s started with a retired signing key", mode)
				}
				if got := exitcode.From(err); got != exitcode.Refused {
					t.Fatalf("%s exits %d, want Refused (%d): %v", mode, got, exitcode.Refused, err)
				}
				for _, want := range []string{
					audit.KeyFingerprint(oldKey.Public().(ed25519.PublicKey)),
					audit.KeyFingerprint(currentKey.Public().(ed25519.PublicKey)),
					envAuditKeyFile, oldFile, keyRotationRunbook,
				} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s: the refusal does not name %q: %v", mode, want, err)
					}
				}
				if tenant != model.SystemTenantID && !strings.Contains(err.Error(), tenant.String()) {
					t.Errorf("%s: the refusal does not name the organization %s: %v", mode, tenant, err)
				}
			}
			if after := ledgerEntryCount(t, dir); after != entries {
				t.Fatalf("the refused starts left %d entries in the ledger, want the %d of before", after, entries)
			}

			// A bundle taken while that key was in use restores with it, so the boot of a
			// disaster-recovery command goes on; the ones that write here ask on their own.
			eng, err = start(oldFile, bootConfig{DRVerify: true, NoIngest: true})
			if err != nil {
				t.Fatalf("a disaster recovery command with the retired key: %v", err)
			}
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}

			eng, err = start(currentFile, bootConfig{ServeMode: true})
			if err != nil {
				t.Fatalf("start with the current key back: %v", err)
			}
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func retiredKeyOrganization(t *testing.T, eng *engine) model.TenantID {
	t.Helper()
	var tenant model.TenantID
	if err := eng.store.System(context.Background(), func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(context.Background(), model.Org{Name: "Rotated", Slug: "rotated", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return tenant
}

func retiredKeyFile(t *testing.T, path string) ed25519.PrivateKey {
	t.Helper()
	key, _, err := secure.LoadOrCreateSigningKey(path)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// retireAuditKeyIn records in tenant's ledger, as `olivares audit key-transition` does, that
// prior signs nothing after its current tail and that next takes its place.
func retireAuditKeyIn(t *testing.T, st store.Store, tenant model.TenantID, offBox audit.CheckpointKey, prior, next ed25519.PrivateKey) {
	t.Helper()
	ctx := context.Background()
	signer, err := audit.NewSigner(next, audit.WithCheckpointKey(offBox))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Custody(ctx, tenant, func(sc store.CustodyScope) error {
		head, ok, err := sc.Audit().Head(ctx)
		if err != nil {
			return err
		}
		if !ok {
			t.Fatalf("the ledger of %s is empty", tenant)
		}
		_, _, err = audit.RecordKeyRotation(ctx, sc.Audit(), signer, audit.KeyRotationEvidence{
			Tenant:           tenant.String(),
			PriorFingerprint: audit.KeyFingerprint(prior.Public().(ed25519.PublicKey)),
			PriorLastSeq:     head.Seq,
			NewFingerprint:   audit.KeyFingerprint(next.Public().(ed25519.PublicKey)),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// ledgerEntryCount counts the audit entries of every chain in a stopped server's store.
func ledgerEntryCount(t *testing.T, dir string) int {
	t.Helper()
	return countLedgerEntries(t, dir, "SELECT COUNT(*) FROM audit_events")
}

// ledgerActionCount counts the ones that record action.
func ledgerActionCount(t *testing.T, dir, action string) int {
	t.Helper()
	return countLedgerEntries(t, dir, "SELECT COUNT(*) FROM audit_events WHERE action = ?", action)
}

func countLedgerEntries(t *testing.T, dir, query string, args ...any) int {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
