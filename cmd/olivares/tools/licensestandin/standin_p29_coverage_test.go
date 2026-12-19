// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

func TestParseLoopbackIPv6AndDefaultOptionsP29(t *testing.T) {
	o, err := parse([]string{"-keys", "/tmp/k", "-public-key", "/tmp/p", "-repo", "/tmp/r"}, io.Discard)
	if err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if o.listen != "127.0.0.1:8787" || o.repo != "/tmp/r" || o.term != 35*24*time.Hour || o.refreshAfter != 12*time.Hour {
		t.Fatalf("parsed options = %+v", o)
	}

	o6, err := parse([]string{"-keys", "k", "-public-key", "p", "-listen", "[::1]:8787"}, io.Discard)
	if err != nil || o6.listen != "[::1]:8787" {
		t.Fatalf("parse IPv6 loopback = (%+v, %v)", o6, err)
	}

	badArgSets := [][]string{
		{"-keys", "k"},
		{"-public-key", "p"},
		{"-keys", "k", "-public-key", "p", "-listen", "127.0.0.1"},
		{"-keys", "k", "-public-key", "p", "-unknown-flag"},
		{"-keys", "k", "-public-key", "p", "-term", "59s"},
		{"-keys", "k", "-public-key", "p", "-refresh-after", "59s"},
	}
	for _, args := range badArgSets {
		if _, err := parse(args, io.Discard); err == nil {
			t.Errorf("parse(%v) succeeded, want error", args)
		}
	}
}

func TestReadKeysCommentsWhitespaceAndDuplicateKeyP29(t *testing.T) {
	input := "   # indented comment\n\n\tengineer\tKEY-1\nbusiness KEY-1\nengineer KEY-2\n"
	keys, err := readKeys(strings.NewReader(input))
	if err != nil {
		t.Fatalf("readKeys: %v", err)
	}
	if len(keys) != 2 || keys["KEY-1"] != license.EditionBusiness || keys["KEY-2"] != license.EditionEngineer {
		t.Fatalf("keys = %v", keys)
	}

	if _, err := readKeys(strings.NewReader("# only comments\n\n   \n")); err == nil {
		t.Error("comments-only keys input should fail")
	}
	if _, err := readKeys(strings.NewReader("engineer KEY-1\nbad-edition KEY-2\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("invalid edition error = %v, want mention of line 2", err)
	}
	if _, err := readKeys(strings.NewReader("engineer\n")); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("wrong field count error = %v, want mention of line 1", err)
	}
}

func TestNewServiceWritesValidBase64Ed25519KeyAndConfigP29(t *testing.T) {
	dir := t.TempDir()
	keysPath := filepath.Join(dir, "keys.txt")
	pubPath := filepath.Join(dir, "pub.b64")
	repoDir := filepath.Join(dir, "repo")
	if err := os.WriteFile(keysPath, []byte("engineer OAI-ENG-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := newService(options{
		keys:         keysPath,
		publicKey:    pubPath,
		repo:         repoDir,
		term:         2 * time.Hour,
		refreshAfter: 10 * time.Minute,
	})
	if err != nil {
		t.Fatalf("newService: %v", err)
	}
	if s.RepoDir != repoDir || s.Term != 2*time.Hour || s.RefreshAfter != 10*time.Minute {
		t.Fatalf("service config = (repo=%q, term=%s, refresh=%s)", s.RepoDir, s.Term, s.RefreshAfter)
	}
	raw, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Errorf("public key file lacks trailing newline: %q", string(raw))
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("decoded public key len = %d, err = %v", len(pub), err)
	}

	if _, err := newService(options{keys: filepath.Join(dir, "missing"), publicKey: pubPath}); err == nil {
		t.Error("missing keys file should fail")
	}
	if _, err := newService(options{keys: keysPath, publicKey: filepath.Join(dir, "no-such-dir", "pub.b64")}); err == nil {
		t.Error("unwritable publicKey path should fail")
	}
}

func TestStatusWriterAndLoggedMiddlewareP29(t *testing.T) {
	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)

	okHandler := logged(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}), logger)
	rec1 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec1.Code)
	}

	notFoundHandler := logged(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}), logger)
	rec2 := httptest.NewRecorder()
	notFoundHandler.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/connect/v2/refresh", nil))
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec2.Code)
	}

	got := buf.String()
	if !strings.Contains(got, "GET /healthz 200") {
		t.Errorf("log missing implicit 200 line: %q", got)
	}
	if !strings.Contains(got, "POST /connect/v2/refresh 404") {
		t.Errorf("log missing explicit 404 line: %q", got)
	}
}

func TestRunFailsFastOnInvalidArgsOrMissingKeysP29(t *testing.T) {
	var stderr bytes.Buffer
	if err := run([]string{"-listen", "0.0.0.0:8787"}, &stderr); err == nil {
		t.Error("run with invalid flags should fail")
	}
	missing := filepath.Join(t.TempDir(), "absent-keys")
	pub := filepath.Join(t.TempDir(), "pub.b64")
	if err := run([]string{"-keys", missing, "-public-key", pub}, &stderr); err == nil {
		t.Error("run with missing keys file should fail")
	}
}
