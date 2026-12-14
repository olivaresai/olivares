// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The way back from Olivares AI Business to Community: the add-ons the license turned on by
// itself go with the license, an operator's own add-on stays and is named with the command that
// turns it off, and nothing on the way boots an engine.

// licensedDefaultEntries are three of the catalog's licensed defaults, as the Business build
// writes them on a licensed deployment that decided nothing.
func licensedDefaultEntries(dir string) []ActivationEntry {
	cfg := filepath.Join(dir, "enterprise-activation.d")
	return []ActivationEntry{
		{Addon: "server-tool-egress", Env: "OLIVARES_SERVERTOOL_EGRESS_CONFIG", Value: filepath.Join(cfg, "server-tool-egress.json"), State: ActivationActive, Source: ActivationSourceLicense},
		{Addon: "tool-pinning", Env: "OLIVARES_TOOL_PIN_CONFIG", Value: filepath.Join(cfg, "tool-pinning.json"), State: ActivationActive, Source: ActivationSourceLicense},
		{Addon: "retention-governor", Env: "OLIVARES_RETENTION_GOVERNOR_CONFIG", Value: filepath.Join(cfg, "retention-governor.json"), State: ActivationActive, Source: ActivationSourceLicense},
	}
}

// operatorEntry is an add-on an operator turned on with `olivares enterprise enable`.
func operatorEntry(dir string) ActivationEntry {
	return ActivationEntry{Addon: "hook-firewall", Env: "OLIVARES_HOOK_FIREWALL_CONFIG",
		Value: filepath.Join(dir, "enterprise-activation.d", "hook-firewall.json"), State: ActivationActive}
}

// hermeticLicense hides a license the developer's shell exports.
func hermeticLicense(t *testing.T) {
	t.Helper()
	for _, k := range []string{"OLIVARES_LICENSE", "OLIVARES_LICENSE_PATH"} {
		t.Setenv(k, "")
	}
}

func writeActivationManifestFile(t *testing.T, dir string, m *ActivationManifest) {
	t.Helper()
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ActivationManifestPath(dir), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func journalRecords(t *testing.T, dir string) []activationAuditRecord {
	t.Helper()
	recs, err := readActivationAuditJournal(filepath.Join(dir, activationAuditJournalFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func ledgerActions(t *testing.T, st store.Store) map[string]model.AuditEvent {
	t.Helper()
	out := map[string]model.AuditEvent{}
	err := st.Custody(context.Background(), model.SystemTenantID, func(sc store.CustodyScope) error {
		return sc.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			out[ev.Action] = ev
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A Community start with no license in force, over the data a Business server left (the manifest
// the licensed defaults wrote, in the format of 1.0.2 and in the one 1.0.0 and 1.0.1 wrote),
// starts: the add-ons the license turned on are off, the change is in the audit log before the
// engine serves, and the deployment settings record says the same.
//
// Red before the fix: the start refused with «OLIVARES_SERVERTOOL_EGRESS_CONFIG configures an
// Olivares AI Business capability … `olivares enterprise disable <preset>`» (exit 9).
func TestCommunityStartsOnTheDataTheLicensedDefaultsWereLeftIn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy bool
	}{{"entries marked", false}, {"manifest written before entries were marked", true}} {
		t.Run(tc.name, func(t *testing.T) {
			clearBusinessProtectionEnv(t)
			hermeticLicense(t)
			dir := t.TempDir()
			m := &ActivationManifest{Version: activationManifestVersion, Preset: ActivationSourceLicense,
				UpdatedBy: activationLicenseActor, UpdatedAt: time.Unix(1_700_000_000, 0).UTC().Format(time.RFC3339),
				Modules: []string{"retention-governor", "server-tool-egress", "tool-pinning"}, Entries: licensedDefaultEntries(dir)}
			if tc.legacy {
				for i := range m.Entries {
					m.Entries[i].Source = ""
				}
			}
			writeActivationManifestFile(t, dir, m)

			eng, err := bootAsEdition(t, "community", true, dir)
			if err != nil {
				t.Fatalf("the Community start over the licensed defaults = %v (exit %d), want it to start", err, exitcode.From(err))
			}
			got, err := LoadActivationManifest(dir)
			if err != nil || len(got.Entries) != 0 || len(got.Modules) != 0 || got.Preset != "" || got.UpdatedBy != activationReleaseActor {
				t.Fatalf("manifest after the start = %+v (%v), want no entry, no module, no preset, written by %s", got, err, activationReleaseActor)
			}
			recs := journalRecords(t, dir)
			if len(recs) != 1 || recs[0].Action != "enterprise.activation.released" || recs[0].Actor != activationReleaseActor {
				t.Fatalf("journal = %+v, want one enterprise.activation.released by %s", recs, activationReleaseActor)
			}

			// What serve does before any listener starts: the journal goes to the ledger, the
			// record follows the node's file, and the start is still not refused.
			if err := reconcileBeforeServing(context.Background(), eng, discardLog()); err != nil {
				var restart *selfRestartError
				if !errors.As(err, &restart) {
					t.Fatalf("reconcileBeforeServing = %v", err)
				}
			}
			ev, ok := ledgerActions(t, eng.store)["enterprise.activation.released"]
			if !ok || ev.Actor != activationReleaseActor || ev.ActorKind != model.ActorSystem {
				t.Fatalf("ledger event = %+v (found %v), want enterprise.activation.released by the system", ev, ok)
			}
			if _, err := os.Stat(filepath.Join(dir, activationAuditJournalFile)); !os.IsNotExist(err) {
				t.Errorf("the journal is still there after it was appended (%v)", err)
			}
			doc, found, err := newProductSettings(eng.store, dir).load(context.Background())
			// The record holds no activation the license turned on: none at all, since the node's
			// file, released, has nothing to import.
			if err != nil || (found && doc.Activation != nil && len(doc.Activation.Entries) != 0) {
				t.Fatalf("deployment settings activation = %+v (found %v, %v), want nothing active", doc.Activation, found, err)
			}
		})
	}
}

// An add-on an operator turned on stays on: the Community start refuses as it always did, and the
// refusal names that add-on and the exact command that turns it off, never a placeholder. What the
// license turned on is released all the same.
func TestCommunityStartRefusesAnOperatorsAddonAndNamesItsCommand(t *testing.T) {
	clearBusinessProtectionEnv(t)
	hermeticLicense(t)
	dir := t.TempDir()
	writeActivationManifestFile(t, dir, &ActivationManifest{Version: activationManifestVersion, Preset: "full", UpdatedBy: "root@host",
		Entries: append(licensedDefaultEntries(dir), operatorEntry(dir))})

	_, err := bootAsEdition(t, "community", true, dir)
	if err == nil || exitcode.From(err) != exitcode.Edition {
		t.Fatalf("the Community start = %v (exit %d), want the Edition refusal", err, exitcode.From(err))
	}
	msg := err.Error()
	for _, want := range []string{"OLIVARES_HOOK_FIREWALL_CONFIG", "hook-firewall", "activation manifest",
		"`sudo olivares enterprise disable hook-firewall --data-dir " + shellQuote(dir) + " --yes`"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q does not name %q", msg, want)
		}
	}
	for _, never := range []string{"<preset>", "server-tool-egress", "OLIVARES_SERVERTOOL_EGRESS_CONFIG"} {
		if strings.Contains(msg, never) {
			t.Errorf("refusal %q names %q", msg, never)
		}
	}
	got, err := LoadActivationManifest(dir)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Addon != "hook-firewall" {
		t.Fatalf("manifest after the refused start = %+v (%v), want the operator's hook-firewall alone", got, err)
	}
}

// A license that is in force keeps what it turned on: the Community binary refuses, says the
// license turned those add-ons on and names the two ways out. Nothing is written.
func TestCommunityStartKeepsLicensedDefaultsWhileTheLicenseIsInForce(t *testing.T) {
	clearBusinessProtectionEnv(t)
	hermeticLicense(t)
	dir := t.TempDir()
	now := time.Now()
	blob := signTestLicense(t, license.Claims{Licensee: "Acme", Plan: "business", IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(30 * 24 * time.Hour)})
	if err := os.WriteFile(licenseDataDirPath(dir), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if inForce, err := licenseInForce(dir); !inForce || err != nil {
		t.Skipf("this build does not trust the development license key (in force %v, %v)", inForce, err)
	}
	m := &ActivationManifest{Version: activationManifestVersion, Preset: ActivationSourceLicense, UpdatedBy: activationLicenseActor, Entries: licensedDefaultEntries(dir)}
	writeActivationManifestFile(t, dir, m)
	before, _ := os.ReadFile(ActivationManifestPath(dir))

	_, err := bootAsEdition(t, "community", true, dir)
	if err == nil || exitcode.From(err) != exitcode.Edition {
		t.Fatalf("the Community start under a license in force = %v, want the Edition refusal", err)
	}
	for _, want := range []string{"license on this server turned on", "server-tool-egress", "`sudo olivares activate`", "`sudo olivares deactivate`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not say %q", err, want)
		}
	}
	if after, _ := os.ReadFile(ActivationManifestPath(dir)); !bytes.Equal(before, after) {
		t.Error("the manifest changed under a license in force")
	}
}

// A deployment settings record that still lists the licensed defaults, newer than this node's
// file, would put them back in the file at reconciliation: with no license in force the start
// releases them again and brings the record in step, so the start serves.
func TestCommunityStartReleasesTheLicensedDefaultsOfTheRecordToo(t *testing.T) {
	clearBusinessProtectionEnv(t)
	hermeticLicense(t)
	dir := t.TempDir()
	eng, err := bootAsEdition(t, "community", true, dir)
	if err != nil {
		t.Fatal(err)
	}
	p := newProductSettings(eng.store, dir)
	p.now = func() time.Time { return time.Now().Add(time.Hour) }
	rec := &ActivationManifest{Preset: ActivationSourceLicense, Entries: licensedDefaultEntries(dir)}
	if err := p.SaveActivation(context.Background(), operator(t), rec, nil); err != nil {
		t.Fatal(err)
	}
	writeActivationManifestFile(t, dir, &ActivationManifest{Version: activationManifestVersion, UpdatedAt: time.Unix(1_700_000_000, 0).UTC().Format(time.RFC3339)})

	err = reconcileBeforeServing(context.Background(), eng, discardLog())
	var restart *selfRestartError
	if err != nil && !errors.As(err, &restart) {
		t.Fatalf("reconcileBeforeServing = %v, want the start to go on (a restart at most)", err)
	}
	if got, _ := LoadActivationManifest(dir); len(got.Entries) != 0 {
		t.Fatalf("node file after the start = %+v, want the licensed defaults off", got.Entries)
	}
	doc, _, err := p.load(context.Background())
	if err != nil || doc.Activation == nil || slices.ContainsFunc(doc.Activation.Entries, ActivationEntry.fromLicense) {
		t.Fatalf("record after the start = %+v (%v), want no licensed default", doc.Activation, err)
	}
}

// `olivares deactivate` releases the license and, with it, what the license turned on; it says so
// in one sentence, names what an operator turned on that stays with the command that turns it off,
// and journals the change for the audit log. It boots no engine (no store file appears).
func TestDeactivateTurnsOffWhatTheLicenseTurnedOn(t *testing.T) {
	hermeticLicense(t)
	key := strings.Join([]string{"OAI", "DEA11", "DEA22", "DEA33", "DEA44", "DEA55"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{key: license.EditionBusiness}))
	defer srv.Close()
	t.Setenv(activation.EnvBaseURL, srv.URL)
	dir := t.TempDir()
	act, err := activation.NewClient(srv.URL, "1.0.2").Activate(context.Background(), activation.ActivateRequest{
		Key:         key,
		Fingerprint: "fp-deactivate-1",
		Hostname:    "host",
		Version:     "1.0.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{InstanceID: act.InstanceID, RefreshToken: act.RefreshToken, Edition: license.EditionBusiness, State: activation.StateActive}); err != nil {
		t.Fatal(err)
	}
	writeActivationManifestFile(t, dir, &ActivationManifest{Version: activationManifestVersion, Preset: "full", UpdatedBy: "root@host",
		Entries: append(licensedDefaultEntries(dir), operatorEntry(dir))})

	var stdout, stderr bytes.Buffer
	cmd := &cobra.Command{Use: "deactivate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := runDeactivateCmd(cmd, []string{"-"}, dir, ""); err != nil {
		t.Fatalf("deactivate = %v (stderr %s)", err, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"now off: retention-governor, server-tool-egress, tool-pinning (recorded in the audit log)",
		"stay on: hook-firewall",
		"`sudo olivares enterprise disable hook-firewall --data-dir " + shellQuote(dir) + " --yes`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("deactivate said %q, want %q in it", out, want)
		}
	}
	got, err := LoadActivationManifest(dir)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Addon != "hook-firewall" || got.Preset != "full" {
		t.Fatalf("manifest after deactivate = %+v (%v), want the operator's hook-firewall alone under its preset", got, err)
	}
	recs := journalRecords(t, dir)
	if len(recs) != 1 || recs[0].Meta["via"] != "deactivate" {
		t.Fatalf("journal = %+v, want the release by deactivate", recs)
	}
	if _, err := os.Stat(filepath.Join(dir, coreStoreFile)); !os.IsNotExist(err) {
		t.Errorf("deactivate created the store (%v): it must not boot an engine", err)
	}
}

// The manifest a command writes as root into the service's data directory is given to the
// service's account before it gets its name: stopped at any step of the write, the path holds the
// previous manifest or the new one, whole, and the new one already belongs to the service.
//
// Red before the fix: the new manifest was renamed into place first and given away at the end, so
// a command stopped after the rename left a file of root's, mode 0600, that the service could not
// open ("permission denied: Community cannot tell which Olivares AI Business capabilities this
// manifest activates").
func TestManifestWriteStoppedAtEachStepLeavesAFileTheServiceReads(t *testing.T) {
	type stopped struct{}
	for _, step := range []string{"staged", "given", "written", "synced", "closed", "renamed"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			old := &ActivationManifest{Version: activationManifestVersion, Preset: "starter", Entries: []ActivationEntry{operatorEntry(dir)}}
			writeActivationManifestFile(t, dir, old)
			var givenIno []uint64
			var order []string
			t.Cleanup(dataowner.SetTestHost(dataowner.Host{
				AsRoot:   func() bool { return true },
				DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
				GiveFile: func(f *os.File, uid, gid int) error {
					info, err := f.Stat()
					if err != nil {
						return err
					}
					givenIno = append(givenIno, info.Sys().(*syscall.Stat_t).Ino)
					return nil
				},
			}))
			prevStep := writeAtomicStep
			t.Cleanup(func() { writeAtomicStep = prevStep })
			writeAtomicStep = func(s, path string) {
				if path != ActivationManifestPath(dir) {
					return
				}
				order = append(order, s)
				if s == step {
					panic(stopped{})
				}
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(stopped); !ok {
							panic(r)
						}
					}
				}()
				_ = SaveActivationManifest(dir, &ActivationManifest{Preset: "full", Entries: []ActivationEntry{operatorEntry(dir), licensedDefaultEntries(dir)[0]}}, time.Now())
			}()
			if slices.Index(order, "given") > slices.Index(order, "renamed") && slices.Contains(order, "renamed") {
				t.Fatalf("steps %v: the file was given away after it was renamed into place", order)
			}
			got, err := LoadActivationManifest(dir)
			if err != nil {
				t.Fatalf("stopped at %s: the manifest cannot be read: %v", step, err)
			}
			info, err := os.Stat(ActivationManifestPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			ino := info.Sys().(*syscall.Stat_t).Ino
			switch got.Preset {
			case "starter":
				// the previous manifest, as it was
			case "full":
				if !slices.Contains(givenIno, ino) {
					t.Fatalf("stopped at %s: the new manifest is in place but was not given to the service's account", step)
				}
			default:
				t.Fatalf("stopped at %s: the manifest is %+v, neither the previous one nor the new one", step, got)
			}
		})
	}
}

// The audit records a command journaled with no engine reach the ledger at the next start, with
// the operator who made the change, and the journal is gone once they are in.
func TestOfflineActivationChangesReachTheLedgerAtTheNextStart(t *testing.T) {
	clearBusinessProtectionEnv(t)
	hermeticLicense(t)
	dir := t.TempDir()
	eng, err := bootAsEdition(t, "community", true, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordActivationAudit(dir, "root@host", "enterprise.activation.disabled", map[string]any{"preset": "full", "deactivated": []string{"hook-firewall"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	drainActivationAuditJournal(context.Background(), eng.store, dir, discardLog())
	ev, ok := ledgerActions(t, eng.store)["enterprise.activation.disabled"]
	if !ok || ev.Actor != "root@host" || ev.ActorKind != model.ActorUser {
		t.Fatalf("ledger event = %+v (found %v), want the operator's disable", ev, ok)
	}
	for _, name := range []string{activationAuditJournalFile, activationAuditDrainingFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", name, err)
		}
	}
}
