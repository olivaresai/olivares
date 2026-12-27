// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/secure/securetest"
)

// CreateSecretFile is on the disk, bytes and name, when it returns; it never replaces a file,
// and it leaves no staging file behind.
func TestCreateSecretFileIsDurableAndNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.key")
	disk := securetest.Watch(t)
	if err := secure.CreateSecretFile(path, []byte("first\n")); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, path)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v; want 0600", info.Mode().Perm(), err)
	}
	err := secure.CreateSecretFile(path, []byte("second\n"))
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create = %v, want fs.ErrExist", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "first\n" {
		t.Fatalf("the file was replaced: %q", b)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".olivares-secret-") {
			t.Fatalf("staging file %s left behind", e.Name())
		}
	}
}

// A cut before the directory's flush loses the name; a cut before the file's flush leaves it
// empty. The model says so, so a writer that skips either flush fails the inventory test.
func TestPowerCutModelLosesWhatWasNotFlushed(t *testing.T) {
	dir := t.TempDir()
	disk := securetest.Watch(t)
	unflushed := filepath.Join(dir, "plain.key")
	if err := os.WriteFile(unflushed, []byte("key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if present, _ := disk.AfterPowerCut(unflushed); present {
		t.Fatal("a name nobody flushed survived the cut")
	}
	if err := secure.SyncDir(dir); err != nil {
		t.Fatal(err)
	}
	if present, content := disk.AfterPowerCut(unflushed); !present || len(content) != 0 {
		t.Fatalf("after the directory's flush only: present=%v content=%q, want the name over no bytes", present, content)
	}
}

// The identifier the DNS credentials of a certificate are kept under is on the disk, its name too,
// before a credential is stored with it.
func TestACMENamespaceSurvivesAPowerCut(t *testing.T) {
	dir := t.TempDir()
	disk := securetest.Watch(t)
	id, err := secure.ACMECredentialNamespace(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the directory holds %v, %v", entries, err)
	}
	disk.MustSurvive(t, filepath.Join(dir, entries[0].Name()))
	if again, err := secure.ACMECredentialNamespace(dir, false); err != nil || again != id {
		t.Fatalf("read back %q, %v; want %q", again, err, id)
	}
}

// Of two holders one waits for the other, and the lock leaves no file.
func TestLockDirIsHeldByOneAtATime(t *testing.T) {
	dir := t.TempDir()
	unlock := secure.LockDir(dir)
	got := make(chan func())
	go func() { got <- secure.LockDir(dir) }()
	select {
	case <-got:
		t.Fatal("the lock was given twice")
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	select {
	case second := <-got:
		second()
	case <-time.After(5 * time.Second):
		t.Fatal("the lock was not given on")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the lock left %v, %v", entries, err)
	}
	secure.LockDir(filepath.Join(dir, "absent"))()
}

// Every TLS file a change of the served certificate leaves is on the disk when it is done: a new
// authority for a saved address, an uploaded company pair, and the way back to the server's own.
func TestTLSChangesSurviveAPowerCut(t *testing.T) {
	const host, other = "olivares.example.test", "server.example.test"
	pairIn := func(dir, name string) (cert, key string) {
		t.Helper()
		cert, key = filepath.Join(dir, "tls-cert.pem"), filepath.Join(dir, "tls-key.pem")
		if _, _, err := secure.EnsureTLSCertForHost(cert, key, name, false); err != nil {
			t.Fatal(err)
		}
		return cert, key
	}
	cert, key := pairIn(t.TempDir(), other)
	theirCert, theirKey := pairIn(t.TempDir(), host)
	disk := securetest.Watch(t)
	served := func(what string, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if present, content := disk.AfterPowerCut(path); !present || len(content) == 0 {
				t.Fatalf("%s: a power cut now loses %s (named=%v, %d bytes)", what, filepath.Base(path), present, len(content))
			}
			disk.MustSurvive(t, path)
		}
	}

	if _, replaced, err := secure.CoverHostWithNewLocalCA(cert, key, host); err != nil || !replaced {
		t.Fatalf("a new authority: replaced=%v, %v", replaced, err)
	}
	served("a new authority", cert, cert+".ca", key+".ca")

	chain, err := os.ReadFile(theirCert)
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.ReadFile(theirKey)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := secure.ValidateTLSPair(chain, private, host, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := secure.InstallTLSPair(cert, key, pair, time.Now()); err != nil {
		t.Fatal(err)
	}
	served("an uploaded pair", cert, key)

	if err := secure.RevertToLocalTLS(cert, key, host, time.Now()); err != nil {
		t.Fatal(err)
	}
	served("the server's own pair again", cert, key)
}
