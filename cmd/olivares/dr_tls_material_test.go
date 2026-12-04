// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/secure"
)

// TestDRRestoredServerKeepsItsCertificateAndAuthority is journey 1's restore on a clean S2
// for a server people already reach by its name: the browsers trust the server's own
// authority, or the company certificate an administrator uploaded in the console. The
// bundle carried neither, so S2 made a new authority and every browser refused it, with
// no word from the product.
//
// The bundle carries the data directory's TLS files sealed under its key, the
// restore puts them back with the engine's modes (certificates 0644, keys 0600), and a
// bundle without them still restores and says that the server will present a new
// authority. A file the data directory only links to is not read: a backup run as root
// must not seal whatever the link points at.
func TestDRRestoredServerKeepsItsCertificateAndAuthority(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })

	src := t.TempDir()
	seedDataDir(t, src)
	if _, _, err := secure.EnsureTLSCert(filepath.Join(src, "tls.crt"), filepath.Join(src, "tls.key")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "not-the-servers.key")
	if err := os.WriteFile(outside, []byte("secret of another account\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(src, "tls.key.local")); err != nil {
		t.Fatal(err)
	}
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "s.drbundle")
	backupOut, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, backupOut)
	}
	// The linked file is named as left out, so a linked half of a pair is never restored
	// silently.
	if !strings.Contains(backupOut, filepath.Join(src, "tls.key.local")+" (a TLS file that is not a regular file") {
		t.Errorf("the backup does not name the linked TLS file it left out:\n%s", backupOut)
	}
	s2 := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf); err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore on S2: %v\n%s", err, out)
	}
	for name, mode := range map[string]os.FileMode{"tls.crt": 0o644, "tls.key": 0o600, "tls.crt.ca": 0o644, "tls.key.ca": 0o600} {
		want, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(s2, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("S2's %s is not S's (%v)", name, err)
			continue
		}
		if info, _ := os.Stat(filepath.Join(s2, name)); info.Mode().Perm() != mode {
			t.Errorf("S2's %s has mode %04o, want %04o", name, info.Mode().Perm(), mode)
		}
	}
	if _, err := os.Lstat(filepath.Join(s2, "tls.key.local")); err == nil {
		t.Error("a TLS file the data directory only linked to was carried")
	}

	// A bundle without TLS files (one from before this release) still restores, and
	// says what IT then does.
	bare := t.TempDir()
	seedDataDir(t, bare)
	old := filepath.Join(t.TempDir(), "bare.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", bare, "--engine", "sqlite", "--out", old, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup without TLS files: %v\n%s", err, out)
	}
	out, err := runDR(t, "restore", "--in", old, "--data-dir", t.TempDir(), "--engine", "sqlite", "--passphrase-file", pf)
	if err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore of a bundle without TLS files: %v\n%s", err, out)
	}
	if !strings.Contains(out, "carries no TLS certificate") {
		t.Errorf("the restore of a bundle without TLS files does not say so:\n%s", out)
	}
}

// TestDRRestoredCompanyCertificateForceOverPrebootedS2AndRefusesSymlinkDest pins the real
// J1.7 company-certificate restore path on a pre-booted replacement host S2 (--force),
// verifies stale extra TLS files (.local, .ca.rotated) are moved aside when restoring an
// own-authority bundle, and verifies --force never writes through or chmods a symlink in the
// data directory: it refuses the restore.
func TestDRRestoredCompanyCertificateForceOverPrebootedS2AndRefusesSymlinkDest(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// S: own authority plus an uploaded company certificate (local pair set aside as .local).
	s := t.TempDir()
	seedDataDir(t, s)
	if _, _, err := secure.EnsureTLSCert(filepath.Join(s, "tls.crt"), filepath.Join(s, "tls.key")); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"tls.crt", "tls.crt.local"}, {"tls.key", "tls.key.local"}} {
		if err := os.Rename(filepath.Join(s, pair[0]), filepath.Join(s, pair[1])); err != nil {
			t.Fatal(err)
		}
	}
	companyCert := []byte("-----BEGIN CERTIFICATE-----\nCOMPANY-CHAIN-S\n-----END CERTIFICATE-----\n")
	companyKey := []byte("-----BEGIN PRIVATE KEY-----\nCOMPANY-KEY-S\n-----END PRIVATE KEY-----\n")
	rotatedCA := []byte(`{"at":"2026-11-20T00:00:00Z"}` + "\n")
	if err := os.WriteFile(filepath.Join(s, "tls.crt"), companyCert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s, "tls.key"), companyKey, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s, "tls.crt.ca.rotated"), rotatedCA, 0o600); err != nil {
		t.Fatal(err)
	}
	companyBundle := filepath.Join(t.TempDir(), "company.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", s, "--engine", "sqlite", "--out", companyBundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup S with company cert: %v\n%s", err, out)
	}

	// S2: clean install that already booted once (holds its own distinct CA and leaf).
	s2 := t.TempDir()
	seedDataDir(t, s2)
	if _, _, err := secure.EnsureTLSCert(filepath.Join(s2, "tls.crt"), filepath.Join(s2, "tls.key")); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "restore", "--in", companyBundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf, "--operator", "it@example.com", "--reason", "replacement server", "--force"); err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore company cert onto pre-booted S2: %v\n%s", err, out)
	}
	for name, mode := range map[string]os.FileMode{
		"tls.crt":       0o644,
		"tls.key":       0o600,
		"tls.crt.local": 0o644,
		"tls.key.local": 0o600,
		"tls.crt.ca":    0o644,
		"tls.key.ca":    0o600,
		// The engine writes the rotated authority's record owner-only (secure.stageCARotation).
		"tls.crt.ca.rotated": 0o600,
	} {
		want, err := os.ReadFile(filepath.Join(s, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(s2, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("S2 %s after --force restore does not match S (%v)", name, err)
			continue
		}
		if info, _ := os.Stat(filepath.Join(s2, name)); info.Mode().Perm() != mode {
			t.Errorf("S2 %s mode = %04o, want %04o", name, info.Mode().Perm(), mode)
		}
	}

	// Restoring an own-authority bundle (no .local, no .ca.rotated) onto S2 with --force
	// must move S2's stale extra TLS files aside rather than mixing two TLS identities.
	s3 := t.TempDir()
	seedDataDir(t, s3)
	if _, _, err := secure.EnsureTLSCert(filepath.Join(s3, "tls.crt"), filepath.Join(s3, "tls.key")); err != nil {
		t.Fatal(err)
	}
	ownCABundle := filepath.Join(t.TempDir(), "ownca.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", s3, "--engine", "sqlite", "--out", ownCABundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup S3 own CA: %v\n%s", err, out)
	}
	if out, err := runDR(t, "restore", "--in", ownCABundle, "--data-dir", s2, "--engine", "sqlite", "--passphrase-file", pf, "--operator", "it@example.com", "--reason", "restore own CA", "--force"); err != nil || !strings.Contains(out, "restore verified") {
		t.Fatalf("restore own-CA bundle onto S2: %v\n%s", err, out)
	}
	for _, stale := range []string{"tls.crt.local", "tls.key.local", "tls.crt.ca.rotated"} {
		if _, err := os.Lstat(filepath.Join(s2, stale)); !os.IsNotExist(err) {
			t.Errorf("stale %s remained in S2 after restoring an own-CA bundle (err=%v)", stale, err)
		}
	}

	// Security control: --force restore must never write through or chmod a symlinked
	// destination inside dataDir.
	s4 := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("do not touch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s4, "tls.crt")); err != nil {
		t.Fatal(err)
	}
	out, err := runDR(t, "restore", "--in", companyBundle, "--data-dir", s4, "--engine", "sqlite", "--passphrase-file", pf, "--operator", "it@example.com", "--reason", "symlink test", "--force")
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("restore --force over symlinked tls.crt = (%v)\n%s, want symbolic link refusal", err, out)
	}
	gotOutside, rerr := os.ReadFile(outside)
	if rerr != nil || string(gotOutside) != "do not touch\n" {
		t.Fatalf("outside symlink target was modified: %q (%v)", string(gotOutside), rerr)
	}
	if info, serr := os.Stat(outside); serr != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("outside symlink target mode changed: %v (%v)", info, serr)
	}
}
