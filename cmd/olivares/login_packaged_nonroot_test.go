// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// On a packaged host /var/lib/olivares is 0750 (olivares:olivares), so a non-root
// administrator cannot read console.json or tls.crt there. The packaged systemd unit
// gives the engine a 0755 runtime discovery directory (/run/olivares) owned by the
// same account where serve publishes only console.json and tls.crt (no secrets).
// `olivares login` with no flags finds the engine there and checks its declared name.
func TestLoginOnTheServerNonRootFindsPackagedEngineViaRuntimeDir(t *testing.T) {
	h := newHarness(t)
	srcDir, port := namedEngine(t, h.h)
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")

	// Simulate a packaged host where /var/lib/olivares exists (owned by the service
	// account) but its console.json is unreachable by this non-root user, while
	// /run/olivares holds the published console.json and tls.crt (0644).
	pkgData := t.TempDir()
	if err := os.Chmod(pkgData, 0o750); err != nil {
		t.Fatal(err)
	}
	rtDir := t.TempDir()
	if err := os.Chmod(rtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{consoleStateFile, tlsCertFile} {
		raw, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rtDir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	prevData, prevRuntime := packagedDataDir, packagedRuntimeDir
	packagedDataDir, packagedRuntimeDir = pkgData, rtDir
	t.Cleanup(func() { packagedDataDir, packagedRuntimeDir = prevData, prevRuntime })

	cfg := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, cfg)

	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("supersecret-e2e\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, err := execRoot(t, "login", "--email", "admin@e2e.test", "--password-file", pw)
	if err != nil {
		t.Fatalf("non-root login on packaged server with no flags: %v\n%s", err, errOut)
	}
	if !strings.Contains(errOut, fmt.Sprintf("127.0.0.1:%s (%s)", port, declaredName)) {
		t.Fatalf("login did not report the discovered packaged engine: %q", errOut)
	}
	saved, _, err := loadCLIConfig()
	if err != nil {
		t.Fatal(err)
	}
	active, ok := saved.context(saved.CurrentContext)
	if !ok || active.Name != declaredName || active.TLSServerName != declaredName ||
		active.Server != "https://127.0.0.1:"+port || active.CACert != filepath.Join(rtDir, tlsCertFile) {
		t.Fatalf("saved context = %+v, want named %s using runtime tls.crt", active, declaredName)
	}
	if out, errOut, err := execRoot(t, "auth", "totp-policy", "get"); err != nil {
		t.Fatalf("subsequent command after non-root packaged login failed: %v\n%s%s", err, out, errOut)
	}
}

// Runtime discovery must fail closed on unsafe directories, symlinks, missing
// packagedDataDir, and must never supply local-operator credentials.
func TestPackagedRuntimeDirRefusesUnsafeDirOrMissingDataDir(t *testing.T) {
	h := newHarness(t)
	srcDir, _ := namedEngine(t, h.h)
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")

	pkgData := t.TempDir()
	if err := os.Chmod(pkgData, 0o750); err != nil {
		t.Fatal(err)
	}
	rtDir := t.TempDir()
	if err := os.Chmod(rtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{consoleStateFile, tlsCertFile} {
		raw, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rtDir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Dropping an operator.token in the runtime directory must never grant local-operator auth.
	if err := ensureLocalOperatorToken(context.Background(), h.authr, h.st, srcDir); err != nil {
		t.Fatal(err)
	}
	tokRaw, err := os.ReadFile(filepath.Join(srcDir, localOperatorTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rtDir, localOperatorTokenFile), tokRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	prevData, prevRuntime := packagedDataDir, packagedRuntimeDir
	packagedDataDir, packagedRuntimeDir = pkgData, rtDir
	t.Cleanup(func() { packagedDataDir, packagedRuntimeDir = prevData, prevRuntime })

	if engine, token, _ := localOperatorEngine(); engine.origin != "" || token != "" {
		t.Fatalf("localOperatorEngine must never read packagedRuntimeDir: got origin=%q token!=empty:%v", engine.origin, token != "")
	}

	// Group/world-writable runtime directory must be refused.
	if err := os.Chmod(rtDir, 0o775); err != nil {
		t.Fatal(err)
	}
	if origin, _, _ := localEngineFor(); origin != "" {
		t.Fatalf("group-writable runtime dir was trusted: origin=%q", origin)
	}
	if err := os.Chmod(rtDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Missing packagedDataDir must refuse runtime discovery.
	packagedDataDir = filepath.Join(t.TempDir(), "missing")
	if origin, _, _ := localEngineFor(); origin != "" {
		t.Fatalf("runtime dir was trusted without packagedDataDir: origin=%q", origin)
	}
	packagedDataDir = pkgData

	// Symlink runtime directory must be refused.
	rtLink := filepath.Join(t.TempDir(), "rt-link")
	if err := os.Symlink(rtDir, rtLink); err != nil {
		t.Fatal(err)
	}
	packagedRuntimeDir = rtLink
	if origin, _, _ := localEngineFor(); origin != "" {
		t.Fatalf("symlink runtime dir was trusted: origin=%q", origin)
	}
	packagedRuntimeDir = rtDir

	// Symlink console.json inside runtime directory must be refused.
	outside := filepath.Join(t.TempDir(), consoleStateFile)
	raw, err := os.ReadFile(filepath.Join(srcDir, consoleStateFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rtDir, consoleStateFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(rtDir, consoleStateFile)); err != nil {
		t.Fatal(err)
	}
	if origin, _, _ := localEngineFor(); origin != "" {
		t.Fatalf("symlink console.json in runtime dir was trusted: origin=%q", origin)
	}
}

// When the engine refuses a wrong TOTP code with a message that has no trailing
// punctuation (such as "TOTP verification failed"), the CLI must separate the
// engine's sentence from its own follow-up guidance with a period.
func TestLoginWrongTOTPCodePunctuation(t *testing.T) {
	for _, name := range []string{"OLIVARES_DATA_DIR", "OLIVARES_SERVER_URL", "OLIVARES_TOKEN", "OLIVARES_TENANT"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "config.yaml"))

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case authLoginPath:
			_, _ = io.WriteString(w, `{"mfa_required":true,"mfa_token":"pending-7684","enrolment_required":false,"pending_expires_in_s":300}`)
		case authTOTPChallengePath:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"TOTP verification failed"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	crt := filepath.Join(t.TempDir(), "engine.crt")
	if err := os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("marta-password-2026\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err := execRoot(t, "login", "--server", srv.URL, "--ca-cert", crt,
		"--email", "marta@brezo.test", "--password-file", pw, "--totp-code", "654321")
	if exitcode.From(err) != exitcode.Auth {
		t.Fatalf("wrong TOTP code = %v, want exitcode.Auth", err)
	}
	if strings.Contains(err.Error(), "failed Sign in") {
		t.Fatalf("wrong TOTP code joined two sentences without punctuation: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "TOTP verification failed. Sign in again") {
		t.Fatalf("wrong TOTP code = %q, want punctuated sentence before Sign in again", err.Error())
	}
}

// The backup-and-restore how-to must tell an operator how `olivares dr status`
// authenticates on the server: either sign in once (`olivares login`) or run it as
// the service account (`sudo -u olivares olivares dr status`).
func TestDRBackupHowToDocumentsDRStatusServerContext(t *testing.T) {
	body, err := os.ReadFile(restoreHowTo)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	idx := strings.Index(text, "olivares dr status")
	if idx < 0 {
		t.Fatalf("%s does not mention olivares dr status", restoreHowTo)
	}
	end := min(len(text), idx+900)
	section := text[idx:end]
	if !strings.Contains(section, "olivares login") || !strings.Contains(section, "sudo -u olivares olivares dr status") {
		t.Fatalf("%s must explain both `olivares login` and `sudo -u olivares olivares dr status` beside `olivares dr status`; got:\n%s", restoreHowTo, section)
	}
}
