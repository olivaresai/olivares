// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
)

func TestKeyFlagsSetAndStringP30(t *testing.T) {
	keys := keyFlags{}
	if got := keys.String(); got != "0 keys" {
		t.Fatalf("empty keyFlags.String() = %q, want %q", got, "0 keys")
	}

	for _, valid := range []string{
		"  TEST-LIC-001=engineer  ",
		"TEST-LIC-002=business",
		"TEST-LIC-003=enterprise",
	} {
		if err := keys.Set(valid); err != nil {
			t.Fatalf("Set(%q) unexpected error: %v", valid, err)
		}
	}
	if got := keys.String(); got != "3 keys" {
		t.Fatalf("keyFlags.String() = %q, want %q", got, "3 keys")
	}
	if keys["TEST-LIC-001"] != "engineer" || keys["TEST-LIC-002"] != "business" || keys["TEST-LIC-003"] != "enterprise" {
		t.Fatalf("unexpected parsed map: %v", keys)
	}

	for _, bad := range []string{"", "=business", "OLV-NO-EQ", "OLV-BAD=free"} {
		if err := keys.Set(bad); err == nil {
			t.Errorf("Set(%q) accepted invalid flag value", bad)
		}
	}
}

func TestParseKeyFileErrorsAndCommentsP30(t *testing.T) {
	dir := t.TempDir()
	seed := bytes.Repeat([]byte{3}, ed25519.SeedSize)
	signing := filepath.Join(dir, "signer.key")
	if err := os.WriteFile(signing, []byte(hex.EncodeToString(seed)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := parse([]string{"--key-file", filepath.Join(dir, "missing"), "--signing-key-file", signing}, io.Discard); err == nil {
		t.Fatal("expected error for missing --key-file")
	}

	badKeyFile := filepath.Join(dir, "bad-keys")
	if err := os.WriteFile(badKeyFile, []byte("# header\nINVALID_LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := parse([]string{"--key-file", badKeyFile, "--signing-key-file", signing}, io.Discard); err == nil || !strings.Contains(err.Error(), badKeyFile) {
		t.Fatalf("expected error referencing %q, got %v", badKeyFile, err)
	}

	goodKeyFile := filepath.Join(dir, "good-keys")
	if err := os.WriteFile(goodKeyFile, []byte("# comment\n\n  OLV-ENT-1=enterprise \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := parse([]string{
		"--allow-public",
		"--repo-dir", dir,
		"--key-file", goodKeyFile,
		"--signing-key-file", signing,
	}, io.Discard)
	if err != nil {
		t.Fatalf("parse valid flags: %v", err)
	}
	if !cfg.allowPublic || cfg.service.RepoDir != dir || cfg.service.Keys["OLV-ENT-1"] != "enterprise" {
		t.Fatalf("unexpected parsed config: allowPublic=%t repoDir=%q keys=%v", cfg.allowPublic, cfg.service.RepoDir, cfg.service.Keys)
	}
}

func TestReadSigningKeyInvalidInputsP30(t *testing.T) {
	dir := t.TempDir()
	if _, err := readSigningKey(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("expected error for nonexistent signing key file")
	}

	for name, content := range map[string]string{
		"not-hex-or-base64": "!!!not-encoded!!!",
		"empty":             "   \n",
		"48-bytes-hex":      hex.EncodeToString(bytes.Repeat([]byte{1}, 48)),
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSigningKey(p); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}

	seed := bytes.Repeat([]byte{5}, ed25519.SeedSize)
	padded := filepath.Join(dir, "padded-b64")
	if err := os.WriteFile(padded, []byte("  "+base64.StdEncoding.EncodeToString(seed)+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readSigningKey(padded)
	if err != nil || !bytes.Equal(got, ed25519.NewKeyFromSeed(seed)) {
		t.Fatalf("padded base64 seed failed: err=%v", err)
	}
}

func TestToggleIgnoresUnknownSignalsAndCyclesStateP30(t *testing.T) {
	svc := activationtest.New(map[string]string{"OLV-TEST-KEY": "business"})
	var out bytes.Buffer

	toggle(svc, syscall.SIGHUP, &out)
	var down bool
	var refuse string
	svc.Set(func(s *activationtest.Service) { down, refuse = s.Down, s.Refuse })
	if down || refuse != "" || out.Len() != 0 {
		t.Fatalf("SIGHUP mutated state: down=%t refuse=%q out=%q", down, refuse, out.String())
	}

	toggle(svc, syscall.SIGUSR1, &out)
	toggle(svc, syscall.SIGUSR2, &out)
	svc.Set(func(s *activationtest.Service) { down, refuse = s.Down, s.Refuse })
	if !down || refuse != "license_inactive" {
		t.Fatalf("expected down=true and refuse=license_inactive, got down=%t refuse=%q", down, refuse)
	}
	if !strings.Contains(out.String(), "down=true") || !strings.Contains(out.String(), `refuse="license_inactive"`) {
		t.Fatalf("unexpected toggle log: %q", out.String())
	}
}
