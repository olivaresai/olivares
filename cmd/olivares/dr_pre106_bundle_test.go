// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// drBundleOf backs up a server with its own certificate and none of the files the versions before
// 1.0.6 left out, as edition: "" writes the manifest those versions wrote.
func drBundleOf(t *testing.T, edition, pf string) (bundle string, cert []byte) {
	t.Helper()
	src := t.TempDir()
	seedDataDir(t, src)
	if _, _, err := secure.EnsureTLSCert(filepath.Join(src, "tls.crt"), filepath.Join(src, "tls.key")); err != nil {
		t.Fatal(err)
	}
	cert, err := os.ReadFile(filepath.Join(src, "tls.crt"))
	if err != nil {
		t.Fatal(err)
	}
	previous := thisEdition
	thisEdition.name = edition
	defer func() { thisEdition = previous }()
	bundle = filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	return bundle, cert
}

func stampedDRVersion(t *testing.T) {
	t.Helper()
	previous := version
	version = "1.9.0"
	t.Cleanup(func() { version = previous })
}

// A bundle from 1.0.0 to 1.0.5 holds the server's certificate and not the ACME files that renew it. A
// restore over a running server took them for the machine's own and set them aside, so nothing renewed
// the certificate any more. They stay, and the restore says so. A bundle of 1.0.6 on carries them when
// the server has them, so one without them still sets this machine's aside.
func TestARestoreOfABundleFromBefore106LeavesTheACMEFiles(t *testing.T) {
	stampedDRVersion(t)
	pf := drEntriesPassphrase(t)
	for _, tc := range []struct {
		name, edition string
		stay          bool
	}{{"before 1.0.6", "", true}, {"from 1.0.6 on", "community", false}} {
		bundle, cert := drBundleOf(t, tc.edition, pf)
		for _, mode := range []string{"--force", "--in-place"} {
			t.Run(tc.name+" "+mode, func(t *testing.T) {
				dst := t.TempDir()
				seedDataDir(t, dst)
				if _, _, err := secure.EnsureTLSCert(filepath.Join(dst, "tls.crt"), filepath.Join(dst, "tls.key")); err != nil {
					t.Fatal(err)
				}
				for _, name := range acmeCustodyFiles {
					if err := os.WriteFile(filepath.Join(dst, name), []byte("this server's "+name), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
					"--files-root", filepath.Join(t.TempDir(), "files"), mode, "--operator", "IT", "--reason", "restore an old bundle")
				if err != nil {
					t.Fatalf("restore: %v\n%s", err, out)
				}
				if got, err := os.ReadFile(filepath.Join(dst, "tls.crt")); err != nil || string(got) != string(cert) {
					t.Errorf("the bundle's certificate is not the restored server's: %v", err)
				}
				for _, name := range acmeCustodyFiles {
					got, err := os.ReadFile(filepath.Join(dst, name))
					if stays := err == nil && string(got) == "this server's "+name; stays != tc.stay {
						t.Errorf("%s in place = %v, want %v (%v)", name, stays, tc.stay, err)
					}
					aside, _ := filepath.Glob(filepath.Join(dst, name+".pre-restore-*"))
					if (len(aside) == 0) != tc.stay {
						t.Errorf("%s set aside as %v, want it to stay: %v", name, aside, tc.stay)
					}
				}
				if said := strings.Contains(out, "leaves this server's own "+strings.Join(acmeCustodyFiles, ", ")+" in place"); said != tc.stay {
					t.Errorf("the restore says that the ACME files stay = %v, want %v:\n%s", said, tc.stay, out)
				}
			})
		}
	}
}

// The versions before 1.0.6 left files of the server out of a bundle without a word, and a restore or
// a check of such a bundle ended well without one either. Both now name every such file, once, and
// say to put copies back before the first start; a bundle of 1.0.6 on gets no such warning.
func TestABundleFromBefore106SaysWhatItDoesNotHold(t *testing.T) {
	stampedDRVersion(t)
	pf := drEntriesPassphrase(t)
	const says = "made by a version before 1.0.6"
	run := func(t *testing.T, bundle string) map[string]string {
		t.Helper()
		outs := map[string]string{}
		for name, args := range map[string][]string{
			"restore": {"restore", "--in", bundle, "--data-dir", t.TempDir(), "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files")},
			"verify":  {"verify", "--in", bundle, "--passphrase-file", pf},
		} {
			out, err := runDR(t, args...)
			if err != nil {
				t.Fatalf("%s: %v\n%s", name, err, out)
			}
			outs[name] = out
		}
		return outs
	}

	old, _ := drBundleOf(t, "", pf)
	for name, out := range run(t, old) {
		if n := strings.Count(out, says); n != 1 {
			t.Errorf("%s of a bundle from before 1.0.6 warns %d times, want once:\n%s", name, n, out)
		}
		for _, file := range append([]string{sessionSFTPHostKeyFile, upgradeAuditLogFile}, acmeCustodyFiles...) {
			if !strings.Contains(out, file) {
				t.Errorf("%s does not name %s:\n%s", name, file, out)
			}
		}
		if !strings.Contains(out, "before you start the restored server") {
			t.Errorf("%s does not say when to put the copies back:\n%s", name, out)
		}
	}
	current, _ := drBundleOf(t, "community", pf)
	for name, out := range run(t, current) {
		if strings.Contains(out, says) {
			t.Errorf("%s of a bundle of this version warns as for an older one:\n%s", name, out)
		}
	}
}

// The activation records belong to the paid editions: Olivares AI Community names them only for a
// bundle that holds a license. A file the bundle carries is never named, and the console's restore
// says the same as the command.
func TestWhatABundleFromBefore106LacksFollowsTheEditionAndTheBundle(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	dir := t.TempDir()
	console := consoleDRConfig(bootConfig{DataDir: dir}, store.EngineSQLite, nil, nil, nil, nil)
	for _, tc := range []struct {
		name, edition string
		m             dr.Manifest
		journals      bool
	}{
		{"community", "community", dr.Manifest{}, false},
		{"community, a licensed server's bundle", "community", dr.Manifest{License: &dr.LicenseCustody{}}, true},
		{"licensed build", "enterprise", dr.Manifest{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thisEdition.name = tc.edition
			tc.m.EngineKind = string(store.EngineSQLite)
			tc.m.Keys = []dr.KeyRef{{Name: sessionSFTPHostKeyFile}}
			lines := strings.Join(drMissingFiles(&tc.m, dir), "\n")
			if got := strings.Contains(lines, activationAuditJournalFile) && strings.Contains(lines, activationAuditDrainingFile); got != tc.journals {
				t.Errorf("names the activation records = %v, want %v: %s", got, tc.journals, lines)
			}
			if strings.Contains(lines, sessionSFTPHostKeyFile) {
				t.Errorf("names a file the bundle carries: %s", lines)
			}
			if got := strings.Join(console.NotCarried(&tc.m), "\n"); !strings.Contains(got, lines) {
				t.Errorf("the console says %q, the command %q", got, lines)
			}
		})
	}
	thisEdition.name = "community"
	if lines := console.NotCarried(&dr.Manifest{Edition: "community", EngineKind: string(store.EngineSQLite)}); len(lines) != 0 {
		t.Errorf("a bundle of this version: %v", lines)
	}
}
