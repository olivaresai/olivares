// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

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
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
)

func TestParseCarriesEveryFlagToTheService(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "keys")
	if err := os.WriteFile(keyFile, []byte("# comment\nOLV-FILE=engineer\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	signing := filepath.Join(dir, "signing")
	if err := os.WriteFile(signing, []byte(hex.EncodeToString(seed)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := parse([]string{
		"--listen", "127.0.0.1:18443", "--addr-file", filepath.Join(dir, "addr"),
		"--key", "OLV-A=business", "--key-file", keyFile, "--signing-key-file", signing,
		"--download-dir", dir, "--lease", "5m", "--refresh-after", "1m", "--term", "48h",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	s := c.service
	if c.listen != "127.0.0.1:18443" || s.Keys["OLV-A"] != "business" || s.Keys["OLV-FILE"] != "engineer" {
		t.Fatalf("listen %q keys %v", c.listen, s.Keys)
	}
	if !bytes.Equal(s.Signer, ed25519.NewKeyFromSeed(seed)) {
		t.Fatal("the signing key file is not the signer")
	}
	if s.DownloadDir != dir || s.Lease != 5*time.Minute || s.RefreshAfter != time.Minute || s.Term != 48*time.Hour {
		t.Fatalf("download %q lease %s refresh %s term %s", s.DownloadDir, s.Lease, s.RefreshAfter, s.Term)
	}
}

func TestParseRefusesWhatItCannotServe(t *testing.T) {
	for name, args := range map[string][]string{
		"no key":          {},
		"unknown edition": {"--key", "OLV-A=community"},
		"no edition":      {"--key", "OLV-A"},
		"missing signer":  {"--key", "OLV-A=business", "--signing-key-file", filepath.Join(t.TempDir(), "absent")},
	} {
		if _, err := parse(args, io.Discard); err == nil {
			t.Errorf("%s: parse accepted %v", name, args)
		}
	}
	if _, err := parse([]string{"--upstream", "http://127.0.0.1:1"}, io.Discard); err != nil && !strings.Contains(err.Error(), "development key") {
		t.Errorf("--upstream alone needs no key: %v", err)
	}
}

func TestReadSigningKeyTakesASeedOrAPrivateKeyInHexOrBase64(t *testing.T) {
	dir := t.TempDir()
	seed := bytes.Repeat([]byte{9}, ed25519.SeedSize)
	want := ed25519.NewKeyFromSeed(seed)
	for name, text := range map[string]string{
		"hex seed":       hex.EncodeToString(seed),
		"base64 seed":    base64.StdEncoding.EncodeToString(seed),
		"hex private":    hex.EncodeToString(want),
		"base64 private": base64.StdEncoding.EncodeToString(want),
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := readSigningKey(p)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte(hex.EncodeToString(seed[:16])), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSigningKey(short); err == nil {
		t.Error("a 16-byte key was accepted")
	}
}

func TestSignalsToggleDownAndRefuse(t *testing.T) {
	s := activationtest.New(map[string]string{"OLV-A": "business"})
	state := func() (down bool, refuse string) {
		s.Set(func(s *activationtest.Service) { down, refuse = s.Down, s.Refuse })
		return
	}
	var out bytes.Buffer
	toggle(s, syscall.SIGUSR1, &out)
	if down, _ := state(); !down {
		t.Fatal("SIGUSR1 did not turn the service down")
	}
	toggle(s, syscall.SIGUSR1, &out)
	if down, _ := state(); down {
		t.Fatal("a second SIGUSR1 did not bring it back")
	}
	toggle(s, syscall.SIGUSR2, &out)
	if _, refuse := state(); refuse != "license_inactive" {
		t.Fatalf("SIGUSR2 refuse %q", refuse)
	}
	toggle(s, syscall.SIGUSR2, &out)
	if _, refuse := state(); refuse != "" {
		t.Fatalf("a second SIGUSR2 left refuse %q", refuse)
	}
	if got := out.String(); !strings.Contains(got, "down=true") || !strings.Contains(got, `refuse="license_inactive"`) {
		t.Fatalf("switches not printed: %q", got)
	}
}
