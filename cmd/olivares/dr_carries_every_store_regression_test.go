// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/pem"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
)

// Every test in this file uses only symbols present on main before this fix (runDR, seedDataDir,
// exitcode.From, dr.ExtractBundle, standard library) so copying this file onto main compiles
// cleanly and every test fails by assertion on main while passing with this fix.

func writeRegressionPassphrase(t *testing.T) string {
	t.Helper()
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR regression passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return pf
}

// TestDRRegressionCarriesServersOwnStateFilesAndUpgradeAuditLog proves that ACME settings,
// the SFTP host key, the offline activation audit journals, and upgrade-audit.log travel sealed
// in the bundle and restore byte-identical with mode 0600. Fails by assertion on main.
func TestDRRegressionCarriesServersOwnStateFilesAndUpgradeAuditLog(t *testing.T) {
	prev := version
	version = "1.9.0"
	t.Cleanup(func() { version = prev })

	src := t.TempDir()
	seedDataDir(t, src)
	files := map[string][]byte{
		"acme.json":                                  []byte(`{"directory":"https://acme.invalid/dir","email":"ops@example.invalid"}`),
		"acme-account.key":                           pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("regression-acme-account")}),
		"acme-credential-namespace":                  []byte("01JREGRESSIONACME0000000000\n"),
		"sftp-host-key":                              pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: []byte("regression-sftp-host")}),
		"enterprise-activation.audit.jsonl":          []byte(`{"id":"r1","at":"2026-12-21T00:00:00Z","actor":"cli","actor_kind":"system","action":"activation.reg"}` + "\n"),
		"enterprise-activation.audit.draining.jsonl": []byte(`{"id":"r0","at":"2026-12-20T00:00:00Z","actor":"cli","actor_kind":"system","action":"activation.reg"}` + "\n"),
		"upgrade-audit.log":                          []byte("2026-12-21T00:00:00Z\tforce-rollback\tfrom=1.0.6\tto=1.0.5\ttarget=olivares\tby=root\n"),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(src, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	pf := writeRegressionPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "state.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s did not restore byte-identical: err=%v got=%q", name, err, got)
			continue
		}
		if info, err := os.Stat(filepath.Join(dst, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v (err=%v), want 0600", name, info, err)
		}
	}
}

// TestDRRegressionWildcardProbeNeverSilentlyDropsFiles reproduces the reviewer's nine-file
// wildcard probe: upgrade-audit.log must restore byte-identical with mode 0600, and the eight
// invented wildcard-matching files (*.key, .*, *.log, tls.*, olivares.db*, *.token, *.sealed,
// *.crt) must NEVER be silently dropped — each must be refused (exit 7) and named by backup,
// verify, and the manifest's not_included list. Fails by assertion on main.
func TestDRRegressionWildcardProbeNeverSilentlyDropsFiles(t *testing.T) {
	prev := version
	version = "1.9.0"
	t.Cleanup(func() { version = prev })

	src := t.TempDir()
	seedDataDir(t, src)
	unknownNames := []string{
		"rvdr-store.key",
		".rvdr-store.db",
		"rvdr-journal.log",
		"tls.rvdr-state",
		"olivares.db.rvdr-copy",
		"rvdr.token",
		"rvdr.sealed",
		"rvdr.crt",
	}
	allNames := append(append([]string{}, unknownNames...), "upgrade-audit.log")
	for _, n := range allNames {
		if err := os.WriteFile(filepath.Join(src, n), []byte("payload-"+n+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	pf := writeRegressionPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "probe.drbundle")
	bout, berr := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if code := exitcode.From(berr); code != exitcode.Degraded {
		t.Fatalf("backup with wildcard-matching unknown files: exit %d (%v), want %d\n%s", code, berr, exitcode.Degraded, bout)
	}
	vout, verr := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf)
	if code := exitcode.From(verr); code != exitcode.Degraded {
		t.Fatalf("verify of wildcard-probe bundle: exit %d (%v), want %d\n%s", code, verr, exitcode.Degraded, vout)
	}
	dst := t.TempDir()
	rout, rerr := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force")
	if rerr != nil {
		t.Fatalf("restore: %v\n%s", rerr, rout)
	}

	// upgrade-audit.log MUST come back byte-identical with mode 0600.
	gotLog, err := os.ReadFile(filepath.Join(dst, "upgrade-audit.log"))
	if err != nil || string(gotLog) != "payload-upgrade-audit.log\n" {
		t.Fatalf("upgrade-audit.log did not restore byte-identical: err=%v got=%q", err, gotLog)
	}
	if info, err := os.Stat(filepath.Join(dst, "upgrade-audit.log")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("upgrade-audit.log mode = %v (err=%v), want 0600", info, err)
	}

	// Every other file must be named by backup, verify, and restore (never silently dropped).
	bMsg := bout + "\n" + berr.Error()
	vMsg := vout + "\n" + verr.Error()
	for _, n := range unknownNames {
		if _, statErr := os.Stat(filepath.Join(dst, n)); statErr == nil {
			t.Errorf("unknown file %s was unexpectedly restored", n)
		}
		if !strings.Contains(bMsg, n) {
			t.Errorf("backup did not name unknown file %s", n)
		}
		if !strings.Contains(vMsg, n) {
			t.Errorf("verify did not name unknown file %s", n)
		}
		if !strings.Contains(rout, n) {
			t.Errorf("restore did not name left-out unknown file %s", n)
		}
	}
}

// TestDRRegressionPropertyEveryDataDirEntryClassifiedPartition walks a data directory populated
// with random and adversarial names spanning every wildcard shape (.key, .log, .crt, .token,
// .sealed, tls.*, olivares.db*, dotfiles, known left-out files, carried files, and random folders)
// and asserts that carried ∪ left-out-named ∪ refused-unknown = every entry in the data directory
// with zero silent drops. Fails by assertion on main.
func TestDRRegressionPropertyEveryDataDirEntryClassifiedPartition(t *testing.T) {
	prev := version
	version = "1.9.0"
	t.Cleanup(func() { version = prev })

	src := t.TempDir()
	seedDataDir(t, src)

	// Mix of real carried files, real left-out files, and random adversarial names across every
	// wildcard shape that previously caused silent drops.
	rng := rand.New(rand.NewPCG(106, 8611))
	suffixes := []string{".key", ".log", ".crt", ".crt.ca", ".token", ".sealed", ".db", ".txt", ".json", ".bin"}
	prefixes := []string{"", ".", "tls.", "olivares.db.", "acme-", "sftp-", "custom-"}

	for _, knownLeftOut := range []string{"setup.token", "operator.token", "console.json", "olivares.log", "dr-recovery.key", "aquota.user"} {
		if err := os.WriteFile(filepath.Join(src, knownLeftOut), []byte("leftout-"+knownLeftOut), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "upgrade-audit.log"), []byte("carried-upgrade-audit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Generate 40 random files + 10 random directories.
	for i := range 40 {
		pre := prefixes[rng.IntN(len(prefixes))]
		suf := suffixes[rng.IntN(len(suffixes))]
		name := fmt.Sprintf("%srand%02d%s", pre, i, suf)
		if err := os.WriteFile(filepath.Join(src, name), []byte("rand-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 10 {
		name := fmt.Sprintf("randdir-%02d", i)
		if err := os.MkdirAll(filepath.Join(src, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, name, "item.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}

	pf := writeRegressionPassphrase(t)
	bundle := filepath.Join(t.TempDir(), "prop.drbundle")
	out, berr := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if code := exitcode.From(berr); code != exitcode.Degraded {
		t.Fatalf("property backup with random unknown entries: exit %d (%v), want %d\n%s", code, berr, exitcode.Degraded, out)
	}

	// Extract manifest to inspect exact partition.
	extractDir := t.TempDir()
	f, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := dr.ExtractBundle(f, extractDir)
	_ = f.Close()
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	carried := map[string]bool{
		"olivares.db":         true,
		"olivares.db-wal":     true,
		"olivares.db-shm":     true,
		"olivares.db-journal": true,
	}
	for _, kr := range m.Keys {
		carried[filepath.Base(kr.Name)] = true
	}
	if m.License != nil {
		for _, lf := range m.License.Files {
			if !strings.Contains(lf.Name, "/") {
				carried[lf.Name] = true
			}
		}
	}
	for _, tr := range m.Trees {
		if tr.Kind == dr.TreeKindData {
			carried[tr.Name] = true
		}
	}
	leftOutNamed := map[string]bool{}
	refusedUnknown := map[string]bool{}
	for _, n := range m.NotIncluded {
		if n.Kind == "unknown" {
			refusedUnknown[n.Name] = true
		} else {
			leftOutNamed[n.Name] = true
		}
	}

	// Restore and verify every carried regular file came back.
	dst := t.TempDir()
	if rout, rerr := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", filepath.Join(t.TempDir(), "files"), "--force"); rerr != nil {
		t.Fatalf("restore: %v\n%s", rerr, rout)
	}

	for _, e := range entries {
		name := e.Name()
		inCarried := carried[name]
		inLeftOut := leftOutNamed[name]
		inRefused := refusedUnknown[name]
		count := 0
		if inCarried {
			count++
		}
		if inLeftOut {
			count++
		}
		if inRefused {
			count++
		}
		if count == 0 {
			t.Errorf("SILENT DROP: %q (dir=%v) is neither carried, left-out-named, nor refused-unknown", name, e.IsDir())
		}
		if count > 1 {
			t.Errorf("OVERLAP: %q classified in multiple sets (carried=%v leftOut=%v refused=%v)", name, inCarried, inLeftOut, inRefused)
		}
		if inCarried && !e.IsDir() && name != "olivares.db-wal" && name != "olivares.db-shm" && name != "olivares.db-journal" {
			if _, statErr := os.Stat(filepath.Join(dst, name)); statErr != nil {
				t.Errorf("carried file %q did not appear in restored data dir: %v", name, statErr)
			}
		}
	}
}
