// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// TestARetiredAuditKeySignsNoDisasterRecoveryEntry: the old signing key is put back after a
// rotation, and the server is stopped. A backup and a drill each write one entry in this
// installation's ledger, so with that key they stop first and name both keys; with the current
// one they work. Before, each signed its entry with the retired key, and `olivares audit
// verify` called the ledger corrupt for good.
func TestARetiredAuditKeySignsNoDisasterRecoveryEntry(t *testing.T) {
	stampVersion(t)
	dir, keys, bundles := t.TempDir(), t.TempDir(), t.TempDir()
	oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
	oldKey := retiredKeyFile(t, oldFile).Public().(ed25519.PublicKey)
	currentKey := retiredKeyFile(t, currentFile)
	passphrase, offBox := passphraseFile(t), newRecoveryTestKMS(t)
	backup := func(name string, more ...string) []string {
		return append([]string{"backup", "--data-dir", dir, "--out", filepath.Join(bundles, name), "--passphrase-file", passphrase}, more...)
	}
	drill := []string{"drill", "--from", filepath.Join(bundles, "earlier.drbundle"), "--data-dir", dir, "--passphrase-file", passphrase}

	t.Setenv(envAuditKeyFile, oldFile)
	seedDataDir(t, dir)
	if out, err := runDR(t, backup("earlier.drbundle")...); err != nil {
		t.Fatalf("a backup before the rotation: %v\n%s", err, out)
	}

	retired := rotateStoppedInstallation(t, dir, oldFile, currentFile, offBox)
	entries := ledgerEntryCount(t, dir)

	t.Setenv(envAuditKeyFile, oldFile)
	for name, args := range map[string][]string{
		"a backup": backup("refused-1.drbundle"),
		"a backup that need not verify the ledger": backup("refused-2.drbundle", "--allow-unverified"),
		"a drill": drill,
	} {
		out, err := runDR(t, args...)
		if got := exitcode.From(err); err == nil || got != exitcode.Refused {
			t.Errorf("%s with the retired key = %v (exit %d), want Refused (%d)\n%s", name, err, got, exitcode.Refused, out)
			continue
		}
		for _, want := range []string{retired.PriorFingerprint, retired.NewFingerprint, envAuditKeyFile, oldFile} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the refusal does not name %q: %v", name, want, err)
			}
		}
	}
	if left, err := filepath.Glob(filepath.Join(bundles, "refused-*")); err != nil || len(left) != 0 {
		t.Errorf("the refused backups left %v (%v)", left, err)
	}
	if after := ledgerEntryCount(t, dir); after != entries {
		t.Errorf("the refused commands left %d entries in the ledger, want the %d of before", after, entries)
	}
	if out, err := runDR(t, append(drill, "--no-record")...); err != nil {
		t.Errorf("a drill that writes nothing here was held back: %v\n%s", err, out)
	}

	// The backup's own check of the ledger knows the key in use alone, hence the flag.
	t.Setenv(envAuditKeyFile, currentFile)
	if out, err := runDR(t, backup("after.drbundle", "--allow-unverified")...); err != nil {
		t.Errorf("a backup with the current key: %v\n%s", err, out)
	}
	if after := ledgerEntryCount(t, dir); after != entries+1 {
		t.Errorf("the backup with the current key left %d entries in the ledger, want %d", after, entries+1)
	}

	auditorVerifies(t, dir, offBox, oldKey, currentKey.Public().(ed25519.PublicKey), retired.PriorLastSeq)
}

// auditorVerifies is the verdict on the installation's own ledger in dir of an auditor who pins
// every key, the retired one up to the last entry it may have signed.
func auditorVerifies(t *testing.T, dir string, offBox audit.CheckpointKey, retired, current ed25519.PublicKey, lastSeq int64) {
	t.Helper()
	der, err := offBox.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	out, err := runAuditVerifyCLI(t, "--data-dir", dir, "--tenant", model.SystemTenantID.String(), "--strict",
		"--pubkey", string(offBox.Algorithm())+":"+b64(der), "--pubkey", b64(retired), "--pubkey", b64(current),
		"--event-pubkey", b64(current), "--event-pubkey", fmt.Sprintf("%s@%d", b64(retired), lastSeq))
	assertAuditVerifyOK(t, out, err)
}

// TestARetiredAuditKeySignsNoRestoreEntry: a server went on with the old signing key after a
// rotation, and its backup is needed. That backup restores with the old key alone, and the
// ledger in it retires that key. A restore that replaces an installation records itself in that
// ledger, so it stops, and what it would replace stays as it was; into an empty data directory
// it records nothing and restores. Before, the first one signed its entry with the retired key,
// and `olivares audit verify` called the restored ledger corrupt for good.
func TestARetiredAuditKeySignsNoRestoreEntry(t *testing.T) {
	stampVersion(t)
	dir, keys, bundles, empty := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
	earlier, late := filepath.Join(bundles, "earlier.drbundle"), filepath.Join(bundles, "late.drbundle")
	passphrase := passphraseFile(t)
	restore := func(bundle, target string, more ...string) []string {
		return append([]string{"restore", "--in", bundle, "--data-dir", target, "--passphrase-file", passphrase}, more...)
	}
	declared := []string{"--operator", "ada@acme.example", "--reason", "the disk failed"}

	retiredKeyFile(t, oldFile)
	t.Setenv(envAuditKeyFile, oldFile)
	seedDataDir(t, dir)
	before := ledgerEntryCount(t, dir)
	if out, err := runDR(t, "backup", "--data-dir", dir, "--out", earlier, "--passphrase-file", passphrase); err != nil {
		t.Fatalf("a backup before the rotation: %v\n%s", err, out)
	}
	retired := rotateStoppedInstallation(t, dir, oldFile, currentFile, newRecoveryTestKMS(t))

	// The unit still names the old key: the server runs on it, and is backed up.
	t.Setenv(envAuditKeyFile, oldFile)
	writeUnrecordedBundle(t, dir, late, passphrase)
	entries := ledgerEntryCount(t, dir)
	tree := targetTree(t, dir)
	for _, mode := range []string{"--in-place", "--force"} {
		out, err := runDR(t, restore(late, dir, append(declared, mode)...)...)
		if got := exitcode.From(err); err == nil || got != exitcode.Refused {
			t.Errorf("a restore %s with the retired key = %v (exit %d), want Refused (%d)\n%s", mode, err, got, exitcode.Refused, out)
			continue
		}
		for _, want := range []string{retired.PriorFingerprint, retired.NewFingerprint, oldFile, "an empty target"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("a restore %s: the refusal does not name %q: %v", mode, want, err)
			}
		}
		if after := targetTree(t, dir); !slices.Equal(after, tree) {
			t.Errorf("the refused restore %s changed the installation:\n%s", mode, treeDiff(tree, after))
		}
	}

	if out, err := runDR(t, restore(late, empty)...); err != nil {
		t.Fatalf("the backup of a server that ran on the retired key does not restore into an empty data directory: %v\n%s", err, out)
	}
	if after := ledgerEntryCount(t, empty); after != entries {
		t.Errorf("the restore into an empty data directory left %d entries in the ledger, want the %d of the backup", after, entries)
	}
	// The ledger of a backup taken before the rotation retires no key: its restore is recorded.
	if out, err := runDR(t, restore(earlier, empty, append(declared, "--in-place")...)...); err != nil {
		t.Fatalf("a backup taken while the old key was in use does not restore with it: %v\n%s", err, out)
	}
	if after := ledgerEntryCount(t, empty); after != before+1 {
		t.Errorf("the restore of the earlier backup left %d entries in the ledger, want the %d of the backup and its own", after, before)
	}
}

// TestARestoreWithARetiredAuditKeyLeavesItsEntriesToTheNextStart: the backup of a server that went
// on with a retired signing key restores into an empty target, on another machine. There a restore
// has two things to record: an erasure that the backup predates, when the operator brought the
// erasure log, and the new path of an add-on's configuration. It signed both with the retired key,
// and `olivares audit verify` called the restored ledger corrupt for good. It now signs nothing,
// and the start with the current key back does both.
func TestARestoreWithARetiredAuditKeyLeavesItsEntriesToTheNextStart(t *testing.T) {
	for name, mode := range map[string][]string{"restore": nil, "restore --in-place": {"--in-place"}} {
		t.Run(name, func(t *testing.T) {
			stampVersion(t)
			ctx := context.Background()
			dir, keys, bundles, target := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
			oldKey, currentKey := retiredKeyFile(t, oldFile), retiredKeyFile(t, currentFile)
			passphrase, offBox := passphraseFile(t), newRecoveryTestKMS(t)
			t.Setenv(envAuditKeyFile, oldFile)
			seedDataDir(t, dir)
			organization := onlyOrganization(t, dir)

			// An add-on whose configuration the console keeps in the data directory. This clock is
			// ahead of the one of the machine that restores.
			const addon = "OLIVARES_CONFIGURATION_FIXTURE"
			managed := func(dataDir string) string {
				return filepath.Join(dataDir, drActivationConfigTree, "published-configuration", "config.json")
			}
			if err := os.MkdirAll(filepath.Dir(managed(dir)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(managed(dir), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			onStoppedServer(t, dir, func(eng *engine) {
				settings := newProductSettings(eng.store, dir)
				settings.now = func() time.Time { return time.Now().Add(time.Hour) }
				if err := settings.SaveActivation(ctx, operator(t), activationWith(
					ActivationEntry{Addon: "configuration-fixture", Env: addon, Value: managed(dir), State: ActivationActive}), nil); err != nil {
					t.Fatal(err)
				}
			})
			retired := rotateStoppedInstallation(t, dir, oldFile, currentFile, offBox)

			// The unit still names the old key: the server runs on it, and is backed up.
			t.Setenv(envAuditKeyFile, oldFile)
			late := filepath.Join(bundles, "late.drbundle")
			writeUnrecordedBundle(t, dir, late, passphrase)
			entries := ledgerEntryCount(t, dir)

			// The other machine holds only the erasure log, with one erasure of after the backup.
			records := complianceschema.NewRecords(nil, nil, nil, &erasureTombstoneLog{dir: target})
			key := complianceschema.SubjectKey{ID: model.NewID(), Kind: complianceschema.ErasureSubjectUser, Ref: "maria@replay.test"}
			if err := records.RecordTombstone(organization, model.NewID(), key, complianceschema.AffectedClasses(key.Kind)); err != nil {
				t.Fatal(err)
			}

			out, err := runDR(t, append([]string{"restore", "--in", late, "--data-dir", target, "--passphrase-file", passphrase}, mode...)...)
			if err != nil {
				t.Fatalf("the backup of a server that ran on the retired key does not restore into an empty target: %v\n%s", err, out)
			}
			if !strings.Contains(out, retiredRestoreKeyNote) {
				t.Errorf("the restore does not say what it left to the next start:\n%s", out)
			}
			if after := ledgerEntryCount(t, target); after != entries {
				t.Fatalf("the restore left %d entries in the ledger, want the %d of the backup: it signed with the retired key", after, entries)
			}

			t.Setenv(envAuditKeyFile, currentFile)
			prepareCompositionTestBoot(t)
			eng, err := boot(ctx, bootConfig{DataDir: target, Engine: "sqlite", Version: "test", Logger: discardLog()})
			if err != nil {
				t.Fatalf("the start with the current key back: %v", err)
			}
			settings := newProductSettings(eng.store, target)
			if restart, err := settings.reconcileActivation(ctx, quietLog()); err != nil || restart {
				t.Errorf("the start does not take the activation of the restore as it is: restart %v, %v", restart, err)
			}
			if activation, err := settings.Activation(ctx); err != nil {
				t.Error(err)
			} else if got := activation.activeOverlay()[addon]; got != managed(target) {
				t.Errorf("the deployment settings name %q for the add-on, want its restored file %q", got, managed(target))
			}
			if err := eng.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(target, dr.ErasureReplayMarker)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the start did not apply the erasure again: its marker is still there (%v)", err)
			}
			for _, action := range []string{"compliance.erasure.replay", "deployment.settings.import"} {
				if n := ledgerActionCount(t, target, action); n != 1 {
					t.Errorf("the ledgers hold %d entries %s after the start, want 1", n, action)
				}
			}
			auditorVerifies(t, target, offBox, oldKey.Public().(ed25519.PublicKey), currentKey.Public().(ed25519.PublicKey), retired.PriorLastSeq)
		})
	}
}

// TestDisasterRecoveryWithASuspendedOrganization: the ledger of an organization whose service is
// suspended is one this installation still writes, so the check of the signing key reads it. The
// check asked a store that refuses such an organization, and the drill and the restore stopped
// there: on PostgreSQL a restore stops then with the database already replaced.
func TestDisasterRecoveryWithASuspendedOrganization(t *testing.T) {
	stampVersion(t)
	dir, other, keys, bundles := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	oldFile, currentFile := filepath.Join(keys, "old.key"), filepath.Join(keys, "current.key")
	bundle, passphrase := filepath.Join(bundles, "backup.drbundle"), passphraseFile(t)
	oldKey, currentKey := retiredKeyFile(t, oldFile), retiredKeyFile(t, currentFile)
	t.Setenv(envAuditKeyFile, oldFile)
	seedDataDir(t, dir)
	organization := onlyOrganization(t, dir)
	onStoppedServer(t, dir, func(eng *engine) { suspendOrganization(t, eng, organization) })
	if out, err := runDR(t, "backup", "--data-dir", dir, "--out", bundle, "--passphrase-file", passphrase); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	drill := []string{"drill", "--from", bundle, "--data-dir", dir, "--passphrase-file", passphrase}
	restore := func(target string, more ...string) []string {
		return append([]string{"restore", "--in", bundle, "--data-dir", target, "--passphrase-file", passphrase}, more...)
	}
	declared := []string{"--operator", "ada@acme.example", "--reason", "the disk failed"}
	for _, run := range []struct {
		name string
		args []string
	}{
		{"a drill", drill},
		{"a restore into an empty directory", restore(other)},
		{"a restore --in-place", restore(other, append(declared, "--in-place")...)},
		{"a restore --force", restore(dir, append(declared, "--force")...)},
	} {
		if out, err := runDR(t, run.args...); err != nil {
			t.Errorf("%s of an installation with a suspended organization: %v\n%s", run.name, err, out)
		}
	}

	// The transition that retires the key is on record in that organization's ledger alone.
	t.Setenv(envAuditKeyFile, currentFile)
	onStoppedServer(t, dir, func(eng *engine) {
		retireAuditKeyIn(t, eng.store, organization, newRecoveryTestKMS(t), oldKey, currentKey)
	})
	t.Setenv(envAuditKeyFile, oldFile)
	entries := ledgerEntryCount(t, dir)
	out, err := runDR(t, drill...)
	if got := exitcode.From(err); err == nil || got != exitcode.Refused || !strings.Contains(err.Error(), organization.String()) {
		t.Errorf("a drill with a key that the suspended organization's ledger retired = %v (exit %d), want Refused (%d) naming that organization\n%s", err, got, exitcode.Refused, out)
	}
	if after := ledgerEntryCount(t, dir); after != entries {
		t.Errorf("the refused drill left %d entries in the ledger, want the %d of before", after, entries)
	}
}

// onStoppedServer opens dir's installation as an offline command does, and closes it after use.
func onStoppedServer(t *testing.T, dir string, use func(*engine)) {
	t.Helper()
	prepareCompositionTestBoot(t)
	eng, err := drBoot(context.Background(), drFlags{dataDir: dir, engineKind: string(store.EngineSQLite)})
	if err != nil {
		t.Fatal(err)
	}
	use(eng)
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
}

// onlyOrganization is the organization that seedDataDir made in dir.
func onlyOrganization(t *testing.T, dir string) (tenant model.TenantID) {
	t.Helper()
	onStoppedServer(t, dir, func(eng *engine) {
		if err := eng.store.System(context.Background(), func(sys store.SystemScope) error {
			orgs, err := sys.ListOrgs(context.Background())
			for _, org := range orgs {
				if !org.TenantID.IsSystem() {
					tenant = org.TenantID
				}
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
	if tenant.IsZero() {
		t.Fatalf("no organization in %s", dir)
	}
	return tenant
}

func suspendOrganization(t *testing.T, eng *engine, tenant model.TenantID) {
	t.Helper()
	if err := eng.store.System(context.Background(), func(sys store.SystemScope) error {
		_, err := sys.SetOrgStatus(context.Background(), tenant, model.StatusSuspended)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// rotateStoppedInstallation retires the key of oldFile in the installation's own ledger in dir,
// as a key transition does, with the server stopped and the key of currentFile in place.
func rotateStoppedInstallation(t *testing.T, dir, oldFile, currentFile string, offBox audit.CheckpointKey) audit.KeyRetirement {
	t.Helper()
	ctx := context.Background()
	oldKey, currentKey := retiredKeyFile(t, oldFile), retiredKeyFile(t, currentFile)
	t.Setenv(envAuditKeyFile, currentFile)
	var retired []audit.KeyRetirement
	onStoppedServer(t, dir, func(eng *engine) {
		retireAuditKeyIn(t, eng.store, model.SystemTenantID, offBox, oldKey, currentKey)
		if err := eng.store.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
			var err error
			retired, err = audit.FindKeyRetirements(ctx, sc.Audit(), oldKey.Public().(ed25519.PublicKey))
			return err
		}); err != nil || len(retired) != 1 {
			t.Fatalf("the ledger holds %d transitions of the old key (%v), want 1", len(retired), err)
		}
	})
	return retired[0]
}

// writeUnrecordedBundle writes the bundle of dir's installation, with the configuration of its
// add-ons, and leaves its ledger as it is.
// With the server stopped, `olivares dr backup` refuses a retired key; a server of an earlier
// version ran on one, and its own backups are bundles like this.
func writeUnrecordedBundle(t *testing.T, dir, out, passphrase string) {
	t.Helper()
	prepareCompositionTestBoot(t)
	cipher, err := kekFlags{passphraseFile: passphrase}.backupCipher()
	if err != nil {
		t.Fatal(err)
	}
	sealed, refs, probes, err := sealSigningKeys(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	m, snapshot, err := backupSQLite(context.Background(), drFlags{dataDir: dir, engineKind: string(store.EngineSQLite)}, t.TempDir(), refs, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m.SealerProbes = probes
	trees, _, err := dr.CollectTrees(cipher, []dr.TreeSource{{
		Kind: dr.TreeKindData, Name: drActivationConfigTree, Path: filepath.Join(dir, drActivationConfigTree),
	}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = dr.WriteAuthenticatedBundle(f, dr.BundleInput{Manifest: m, KEK: cipher.Params(), SnapshotPath: snapshot, SealedKeys: sealed, Trees: trees}, cipher)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}
