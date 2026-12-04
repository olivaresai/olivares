// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/secure"
)

type setupKeys struct{ cert, key, ca, audit string }

// setupKeyFixtures stands up the files the postgres-prod profile asks IT for, made the
// standard way, and the current account as the service account that reads them.
func setupKeyFixtures(t *testing.T) setupKeys {
	t.Helper()
	asServiceUser(t, os.Getuid(), os.Getgid())
	dir := t.TempDir()
	k := setupKeys{
		cert: filepath.Join(dir, "tls.crt"), key: filepath.Join(dir, "tls.key"),
		audit: filepath.Join(dir, "audit-ed25519.pem"),
	}
	if _, _, err := secure.EnsureTLSCert(k.cert, k.key); err != nil {
		t.Fatal(err)
	}
	k.ca = k.cert // the cert file carries its authority
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	// What `openssl genpkey -algorithm ed25519` writes, at the 0640 the profile asks for.
	writeMode(t, k.audit, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o640)
	return k
}

func asServiceUser(t *testing.T, uid, gid int) {
	t.Helper()
	orig, origGroups := setupServiceUser, setupServiceGroups
	t.Cleanup(func() { setupServiceUser, setupServiceGroups = orig, origGroups })
	setupServiceUser = func() (*user.User, error) {
		return &user.User{Username: "olivares", Uid: strconv.Itoa(uid), Gid: strconv.Itoa(gid)}, nil
	}
	setupServiceGroups = func(*user.User) ([]string, error) { return nil, nil }
}

func writeMode(t *testing.T, path string, body []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, body, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// postgresProdAnswers are the answers up to the TLS questions, then tail.
func postgresProdAnswers(tail ...string) []string {
	return append([]string{
		"3", "", "", "", "", "", "apppw", "", "ownerpw", "", "adminpw", "",
		"", "", "",
	}, tail...)
}

// TestSetupPostgresProdChecksKeyFilesAsTheEngineReadsThem: setup accepted
// an Ed25519 audit key and a TLS key the engine then refused, so the server it had just
// configured crash-looped. Each file is now checked the way the engine reads it, as the
// service account, and asked again with the fix; the audit key IT makes with openssl is
// the form the engine loads.
func TestSetupPostgresProdChecksKeyFilesAsTheEngineReadsThem(t *testing.T) {
	keys := setupKeyFixtures(t)
	dir := filepath.Dir(keys.key)

	// A TLS key the group can read (root:olivares 0640, as REAL-USE gave it).
	groupKey := filepath.Join(dir, "group-tls.key")
	body, err := os.ReadFile(keys.key)
	if err != nil {
		t.Fatal(err)
	}
	writeMode(t, groupKey, body, 0o640)
	// The base64 form of a seed only, and junk: neither is a key the engine reads.
	seedOnly := filepath.Join(dir, "seed.key")
	writeMode(t, seedOnly, []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))+"\n"), 0o640)
	// A world-readable key: the engine refuses it.
	worldKey := filepath.Join(dir, "world.pem")
	audit, err := os.ReadFile(keys.audit)
	if err != nil {
		t.Fatal(err)
	}
	writeMode(t, worldKey, audit, 0o644)

	p, out := scriptedPrompter(postgresProdAnswers(
		keys.cert, groupKey, // refused: group bit on the TLS key
		keys.key, // accepted
		keys.ca,
		seedOnly,   // refused: not a key the engine reads
		worldKey,   // refused: world-readable
		keys.audit, // accepted: PKCS#8 PEM at 0640
		"",
	))
	plan, err := buildPlanInteractive(dummyCmd(), p, t.TempDir())
	if err != nil || p.err != nil {
		t.Fatalf("buildPlanInteractive: %v / %v\n%s", err, p.err, out)
	}
	if plan.TLSKey != keys.key || plan.AuditSigningKeyFile != keys.audit {
		t.Fatalf("plan kept a refused file: tls key %q audit %q", plan.TLSKey, plan.AuditSigningKeyFile)
	}
	for _, want := range []string{
		"sudo chmod 0600 " + groupKey,
		seedOnly + ": secure: value is not an Ed25519 private key",
		worldKey + ": permissions 644 are world-readable",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("setup did not say %q:\n%s", want, out)
		}
	}

	// The key setup wrote into the plan is the key the engine boots with.
	t.Setenv(envAuditKeyFile, plan.AuditSigningKeyFile)
	if _, err := loadAuditSigningKey(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("the engine cannot load the audit key setup accepted: %v", err)
	}
}

// TestSetupRefusesAKeyTheServiceAccountCannotRead: a file the engine's account cannot
// open is refused with the command that gives it access, whatever root can read.
func TestSetupRefusesAKeyTheServiceAccountCannotRead(t *testing.T) {
	keys := setupKeyFixtures(t)
	asServiceUser(t, os.Getuid()+1, os.Getgid()+1)
	if err := checkAuditKeyFile(keys.audit); err == nil || !strings.Contains(err.Error(), "&& sudo chmod g+r "+keys.audit) {
		t.Fatalf("audit key the service account cannot read: %v", err)
	}
	if err := checkTLSKeyFile(keys.key); err == nil || !strings.Contains(err.Error(), "sudo chown olivares "+keys.key) {
		t.Fatalf("TLS key the service account cannot read: %v", err)
	}
}

// TestSetupRefusesAKeyInADirectoryTheServiceAccountCannotEnter: a key the account could
// read is still out of its reach behind a directory it cannot search, and the server
// would crash-loop on it as on an unreadable file. Setup names that directory.
func TestSetupRefusesAKeyInADirectoryTheServiceAccountCannotEnter(t *testing.T) {
	keys := setupKeyFixtures(t)
	dir := filepath.Dir(keys.audit)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Another account in the file's group: the 0640 key itself is readable to it.
	asServiceUser(t, os.Getuid()+1, os.Getgid())
	err := checkAuditKeyFile(keys.audit)
	if err == nil || !strings.Contains(err.Error(), "cannot enter ") || !strings.Contains(err.Error(), "chmod g+x ") {
		t.Fatalf("a key behind a directory the account cannot search: %v", err)
	}
}

// TestServiceAccountClassIsTheKernels: the owner's bits when it owns the file, else
// the group's for any of its groups (supplementary ones too), else the others'.
func TestServiceAccountClassIsTheKernels(t *testing.T) {
	groups := map[int]bool{100: true, 200: true}
	for _, c := range []struct {
		name     string
		uid, gid int
		perm     os.FileMode
		bit      os.FileMode
		want     bool
	}{
		{"owner reads", 10, 0, 0o400, 0o4, true},
		{"owner without its bit is not saved by the group's", 10, 100, 0o040, 0o4, false},
		{"primary group", 0, 100, 0o040, 0o4, true},
		{"supplementary group", 0, 200, 0o040, 0o4, true},
		{"group without its bit is not saved by the others'", 0, 200, 0o004, 0o4, false},
		{"other", 0, 300, 0o004, 0o4, true},
		{"search a directory through the group", 0, 200, 0o710, 0o1, true},
		{"no search bit for its class", 0, 300, 0o770, 0o1, false},
	} {
		if got := accountMay(10, groups, c.uid, c.gid, c.perm, c.bit); got != c.want {
			t.Errorf("%s: accountMay = %v, want %v", c.name, got, c.want)
		}
	}
}
