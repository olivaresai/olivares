// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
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
	"github.com/olivaresai/olivares/core/license/activation"
)

func TestParseRefusesANonLoopbackListenAddress(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8787", "192.0.2.1:8787", ":8787", "example.com:8787"} {
		if _, err := parse([]string{"-keys", "k", "-public-key", "p", "-listen", addr}, io.Discard); err == nil {
			t.Errorf("-listen %s was accepted", addr)
		}
	}
	if _, err := parse([]string{"-keys", "k", "-public-key", "p", "-listen", "127.0.0.1:0"}, io.Discard); err != nil {
		t.Errorf("-listen 127.0.0.1:0 was refused: %v", err)
	}
	if _, err := parse([]string{"-listen", "127.0.0.1:0"}, io.Discard); err == nil {
		t.Error("a run without -keys and -public-key was accepted")
	}
}

func TestParseTerm(t *testing.T) {
	base := []string{"-keys", "k", "-public-key", "p"}
	o, err := parse(base, io.Discard)
	if err != nil || o.term != 35*24*time.Hour {
		t.Fatalf("default term = %s, %v; want 35 days", o.term, err)
	}
	if o, err = parse(append(base, "-term", "2m"), io.Discard); err != nil || o.term != 2*time.Minute {
		t.Fatalf("-term 2m = %s, %v", o.term, err)
	}
	if _, err = parse(append(base, "-term", "30s"), io.Discard); err == nil {
		t.Fatal("a term under a minute was accepted")
	}
	if o, err = parse(append(base, "-refresh-after", "1m"), io.Discard); err != nil || o.refreshAfter != time.Minute {
		t.Fatalf("-refresh-after 1m = %s, %v", o.refreshAfter, err)
	}
	if _, err = parse(append(base, "-refresh-after", "5s"), io.Discard); err == nil {
		t.Fatal("a refresh-after under a minute was accepted")
	}
}

func TestReadKeys(t *testing.T) {
	keys, err := readKeys(strings.NewReader("# test keys\nbusiness OAI-B\n\nengineer OAI-E\n"))
	if err != nil {
		t.Fatal(err)
	}
	if keys["OAI-B"] != license.EditionBusiness || keys["OAI-E"] != license.EditionEngineer || len(keys) != 2 {
		t.Fatalf("keys = %v", keys)
	}
	for _, bad := range []string{"", "enterprise OAI-X\n", "business\n", "business OAI-X extra\n"} {
		if _, err := readKeys(strings.NewReader(bad)); err == nil {
			t.Errorf("keys file %q was accepted", bad)
		}
	}
}

// The program's service activates a key, signs with the key whose public half it wrote, serves the door to the
// credential it issued, and its log names no key or credential.
func TestServiceActivatesAndServesTheDoorWithItsOwnKey(t *testing.T) {
	dir := t.TempDir()
	keysPath, pubPath, repo := filepath.Join(dir, "keys"), filepath.Join(dir, "pub"), filepath.Join(dir, "repo")
	if err := os.WriteFile(keysPath, []byte("business OAI-GATE-B\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "apt", "dists", "entitled-stable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "apt", "dists", "entitled-stable", "InRelease"), []byte("release\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newService(options{keys: keysPath, publicKey: pubPath, repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	srv := httptest.NewServer(logged(s, log.New(&logs, "", 0)))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	act, err := activation.NewClient(srv.URL, "1.0.2").Activate(ctx, activation.ActivateRequest{
		Key: "OAI-GATE-B", Fingerprint: strings.Repeat("a", 64), Hostname: "gate", Version: "1.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := license.VerifyEnvelope(act.License, pub)
	if err != nil {
		t.Fatalf("the license does not verify with the written public key: %v", err)
	}
	if got := v.Edition(v.Status(time.Now())); got != license.EditionBusiness {
		t.Fatalf("edition = %q", got)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/connect/v2/apt/dists/entitled-stable/InRelease", nil)
	req.SetBasicAuth(act.PackageCredential.Username, act.PackageCredential.Password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("door answered %d", resp.StatusCode)
	}
	text := logs.String()
	for _, want := range []string{"POST /connect/v2/activate 200", "GET /connect/v2/apt/dists/entitled-stable/InRelease 200"} {
		if !strings.Contains(text, want) {
			t.Errorf("log lacks %q:\n%s", want, text)
		}
	}
	for _, secret := range []string{"OAI-GATE-B", act.PackageCredential.Password, act.RefreshToken} {
		if strings.Contains(text, secret) {
			t.Errorf("log carries a secret")
		}
	}
}
