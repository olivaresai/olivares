// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
)

// `olivares license install` preserves its 1.0.0 JSON default on both a real pseudo-terminal and
// non-interactive stdout (first byte `{`), and prints a concise two-line human summary only when
// the caller explicitly asks for `-o text`.
func TestLicenseInstallTerminalSummaryAndJSONContract(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	validBlob := signTestLicense(t, license.Claims{
		Licensee:  "Acme Ltd",
		Plan:      "business",
		IssuedAt:  now,
		ExpiresAt: now.Add(365 * 24 * time.Hour),
	})
	expiredBlob := signTestLicense(t, license.Claims{
		Licensee:  "Old Corp",
		Plan:      "business",
		IssuedAt:  now.Add(-48 * time.Hour),
		ExpiresAt: now.Add(-24 * time.Hour),
	})

	writeLic := func(t *testing.T, name, blob string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(blob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	runOnPTY := func(t *testing.T, args ...string) (string, string) {
		t.Helper()
		master, slave := openPTY(t, 120, 40)
		var outBuf bytes.Buffer
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = io.Copy(&outBuf, master)
		}()
		var errBuf bytes.Buffer
		root := newRootCmd()
		root.SetOut(slave)
		root.SetErr(&errBuf)
		root.SetArgs(args)
		err := root.Execute()
		_ = slave.Close()
		<-done
		if err != nil {
			t.Fatalf("PTY %v failed: %v\nstdout=%s\nstderr=%s", args, err, outBuf.String(), errBuf.String())
		}
		return strings.ReplaceAll(outBuf.String(), "\r\n", "\n"), errBuf.String()
	}

	t.Run("default stdout on a PTY keeps 1.0.0 JSON contract", func(t *testing.T) {
		dir := t.TempDir()
		licPath := writeLic(t, "business.license", validBlob)
		stdout, stderr := runOnPTY(t, "license", "install", licPath, "--data-dir", dir)
		if len(stdout) == 0 || stdout[0] != '{' {
			t.Fatalf("default PTY stdout first byte = %q, want '{':\n%s", stdout, stdout)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("default PTY stdout is not valid JSON: %v\n%s", err, stdout)
		}
		if got["status"] != "valid" || got["installed"] != licenseDataDirPath(dir) {
			t.Fatalf("default PTY report = %v", got)
		}
		if !strings.Contains(stderr, "Apply to a running engine WITHOUT a restart") {
			t.Fatalf("default PTY stderr missing reload guidance:\n%s", stderr)
		}
	})

	t.Run("default stdout off a PTY keeps 1.0.0 JSON contract", func(t *testing.T) {
		dir := t.TempDir()
		licPath := writeLic(t, "business.license", validBlob)
		code, stdout, stderr, err := runCLIExit(t, "license", "install", licPath, "--data-dir", dir)
		if code != exitcode.OK || err != nil {
			t.Fatalf("piped install failed: %d %v %s", code, err, stderr)
		}
		if len(stdout) == 0 || stdout[0] != '{' {
			t.Fatalf("default piped stdout first byte = %q, want '{':\n%s", stdout, stdout)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("piped install did not print valid JSON: %v\n%s", err, stdout)
		}
		if got["status"] != "valid" || got["installed"] != licenseDataDirPath(dir) {
			t.Fatalf("piped install report = %v", got)
		}
	})

	t.Run("explicit -o json on a PTY prints JSON", func(t *testing.T) {
		dir := t.TempDir()
		licPath := writeLic(t, "business.license", validBlob)
		stdout, _ := runOnPTY(t, "license", "install", licPath, "--data-dir", dir, "-o", "json")
		if len(stdout) == 0 || stdout[0] != '{' {
			t.Fatalf("-o json PTY stdout first byte = %q, want '{':\n%s", stdout, stdout)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("-o json on PTY did not print valid JSON: %v\n%s", err, stdout)
		}
		if got["status"] != "valid" || got["installed"] != licenseDataDirPath(dir) {
			t.Fatalf("-o json report = %v", got)
		}
	})

	t.Run("explicit -o text prints concise two-line summary on PTY and off PTY", func(t *testing.T) {
		for _, onPTY := range []bool{true, false} {
			name := "piped"
			if onPTY {
				name = "PTY"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				licPath := writeLic(t, "business.license", validBlob)
				var stdout, stderr string
				if onPTY {
					stdout, stderr = runOnPTY(t, "license", "install", licPath, "--data-dir", dir, "-o", "text")
				} else {
					code, out, errOut, err := runCLIExit(t, "license", "install", licPath, "--data-dir", dir, "-o", "text")
					if code != exitcode.OK || err != nil {
						t.Fatalf("-o text piped failed: %d %v %s", code, err, errOut)
					}
					stdout, stderr = out, errOut
				}
				lines := strings.Split(strings.TrimSpace(stdout), "\n")
				if len(lines) != 2 {
					t.Fatalf("-o text stdout had %d lines, want 2:\n%s", len(lines), stdout)
				}
				if strings.Contains(stdout, "{") {
					t.Fatalf("-o text stdout leaked JSON:\n%s", stdout)
				}
				for _, want := range []string{"Installed the Olivares AI Business license", licenseDataDirPath(dir), "Acme Ltd", "status valid"} {
					if !strings.Contains(stdout, want) {
						t.Fatalf("-o text stdout missing %q:\n%s", want, stdout)
					}
				}
				if !strings.Contains(stderr, "Apply to a running engine WITHOUT a restart") {
					t.Fatalf("-o text stderr missing reload guidance:\n%s", stderr)
				}
			})
		}
	})

	t.Run("explicit -o text with expired license does not claim Community", func(t *testing.T) {
		dir := t.TempDir()
		licPath := writeLic(t, "expired.license", expiredBlob)
		stdout, stderr := runOnPTY(t, "license", "install", licPath, "--data-dir", dir, "-o", "text")
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 2 {
			t.Fatalf("expired -o text stdout had %d lines, want 2:\n%s", len(lines), stdout)
		}
		if strings.Contains(stdout, "Community") {
			t.Fatalf("expired license summary falsely claimed Community:\n%s", stdout)
		}
		if !strings.Contains(stdout, "Installed the license at") || !strings.Contains(stdout, "status expired") {
			t.Fatalf("expired license summary unexpected:\n%s", stdout)
		}
		if !strings.Contains(stderr, "EXPIRED") {
			t.Fatalf("expired license stderr missing expiry note:\n%s", stderr)
		}
	})

	t.Run("help describes default JSON and -o text summary", func(t *testing.T) {
		code, stdout, stderr, err := runCLIExit(t, "license", "install", "--help")
		if code != exitcode.OK || err != nil {
			t.Fatalf("license install --help failed: %d %v %s", code, err, stderr)
		}
		for _, want := range []string{"JSON", "-o text"} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("license install --help missing %q:\n%s", want, stdout)
			}
		}
	})
}
