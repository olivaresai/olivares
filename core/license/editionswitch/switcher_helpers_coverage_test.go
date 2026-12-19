// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/license/activation"
)

type stubExitCodeError struct{ code int }

func (e stubExitCodeError) Error() string { return fmt.Sprintf("exit status %d", e.code) }
func (e stubExitCodeError) ExitCode() int { return e.code }

func TestPackageOutputParsersAndExitCode(t *testing.T) {
	t.Parallel()

	if got := firstLine("\n  \n  1.0.3-1 \n1.0.2-1\n"); got != "1.0.3-1" {
		t.Fatalf("firstLine() = %q, want 1.0.3-1", got)
	}
	if got := firstLine("   \n\t\n"); got != "" {
		t.Fatalf("firstLine(blank) = %q, want empty", got)
	}

	policy := "olivares-business:\n  Installed: (none)\n  Candidate: 1.0.3-1\n  Version table:\n"
	if got := aptCandidate(policy); got != "1.0.3-1" {
		t.Fatalf("aptCandidate() = %q, want 1.0.3-1", got)
	}
	if got := aptCandidate("  Candidate: (none)\n"); got != "" {
		t.Fatalf("aptCandidate((none)) = %q, want empty", got)
	}
	if got := aptCandidate("no candidate line"); got != "" {
		t.Fatalf("aptCandidate(missing) = %q, want empty", got)
	}

	zypperInfo := "Information for package olivares-business:\nName           : olivares-business\nVersion        : 1.0.3-1.x86_64\n"
	if got := zypperInfoVersion(zypperInfo); got != "1.0.3-1.x86_64" {
		t.Fatalf("zypperInfoVersion() = %q, want 1.0.3-1.x86_64", got)
	}
	if got := zypperInfoVersion("Name: olivares-business\n"); got != "" {
		t.Fatalf("zypperInfoVersion(missing) = %q, want empty", got)
	}

	if !isExitCode(stubExitCodeError{code: 104}, 104) {
		t.Fatal("isExitCode(104, 104) = false, want true")
	}
	if !isExitCode(fmt.Errorf("wrap: %w", stubExitCodeError{code: 1}), 1) {
		t.Fatal("isExitCode(wrapped 1, 1) = false, want true")
	}
	if isExitCode(stubExitCodeError{code: 2}, 1) {
		t.Fatal("isExitCode(2, 1) = true, want false")
	}
	if isExitCode(errors.New("plain"), 1) {
		t.Fatal("isExitCode(plain, 1) = true, want false")
	}
}

func TestClassifySwapErrorOlderThanEngineAndSanitizeSummary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		stderr string
		want   string
	}{
		{"E: Could not get lock /var/lib/dpkg/lock-frontend", activation.SwitchErrPackageManagerBusy},
		{"Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend)", activation.SwitchErrPackageManagerBusy},
		{"System management is locked by the application with pid 1234", activation.SwitchErrPackageManagerBusy},
		{"W: GPG error: NO_PUBKEY ABCDEF", activation.SwitchErrSignatureVerificationFailed},
		{"Package signature verification failed", activation.SwitchErrSignatureVerificationFailed},
		{"W: Failed to fetch https://repo.example/Packages", activation.SwitchErrNetworkUnreachable},
		{"curl: (6) Could not resolve host: repo.example", activation.SwitchErrNetworkUnreachable},
		{"Error: Cannot download repomd.xml", activation.SwitchErrNetworkUnreachable},
		{"unexpected dpkg dependency error", activation.SwitchErrPackageSwapFailed},
	}
	for _, tc := range cases {
		if got := classifySwapError(tc.stderr); got != tc.want {
			t.Errorf("classifySwapError(%q) = %q, want %q", tc.stderr, got, tc.want)
		}
	}

	if !containsAny("alpha beta", []string{"gamma", "beta"}) {
		t.Fatal("containsAny() = false, want true")
	}
	if containsAny("alpha beta", []string{"gamma", "delta"}) {
		t.Fatal("containsAny() = true, want false")
	}

	code, err := olderThanEngine("1.0.1", "1.0.3", "business")
	if code != activation.SwitchErrPaidPackageOlder || err == nil {
		t.Fatalf("olderThanEngine() = (%q, %v), want %q and error", code, err, activation.SwitchErrPaidPackageOlder)
	}
	if !strings.Contains(err.Error(), "Olivares AI Business 1.0.3") || !strings.Contains(err.Error(), "1.0.1") {
		t.Fatalf("olderThanEngine message unexpected: %q", err.Error())
	}

	raw := `  auth failed with "och2.secretpayload.sig" and 'OAI-1234-5678' plus ort_tokvalue!  `
	sanitized := sanitizeSummary(raw)
	for _, leaked := range []string{"och2.", "secretpayload", "OAI-", "1234-5678", "ort_", "tokvalue"} {
		if strings.Contains(sanitized, leaked) {
			t.Errorf("sanitizeSummary leaked %q in %q", leaked, sanitized)
		}
	}
	if strings.Count(sanitized, "[redacted]") != 3 {
		t.Fatalf("sanitizeSummary = %q, want 3 [redacted] markers", sanitized)
	}

	long := strings.Repeat("x", 600)
	if got := sanitizeSummary(long); len(got) != 512 {
		t.Fatalf("len(sanitizeSummary(600)) = %d, want 512", len(got))
	}
}

func TestQueryInstalledVersionAndConfigDefaults(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	var emptyCfg Config
	def := emptyCfg.defaults()
	if def.DataDir != DefaultDataDir || def.RootFS != "/" || def.LockPath != DefaultLockPath ||
		def.EtcTrustPath != DefaultEtcTrustPath || def.ServiceEnvPath != DefaultServiceEnvPath ||
		def.EnvFilePath != DefaultEnvFilePath || def.LookPath == nil || def.EUID == nil ||
		def.Now == nil || def.Sleep == nil || def.EmbeddedKeys == nil {
		t.Fatalf("defaults() left unexpected zero fields: %+v", def)
	}

	okCfg := Config{
		Output: func(context.Context, string, ...string) (string, string, error) {
			return "\n 1.0.3-2 \n", "", nil
		},
	}
	ver, code, err := installedVersion(ctx, okCfg, "dpkg-query", "-W", CommunityPackage)
	if err != nil || code != "" || ver != "1.0.3-2" {
		t.Fatalf("installedVersion(ok) = (%q, %q, %v), want 1.0.3-2", ver, code, err)
	}

	emptyOutCfg := Config{
		Output: func(context.Context, string, ...string) (string, string, error) {
			return "   \n", "", nil
		},
	}
	if _, code, err := installedVersion(ctx, emptyOutCfg, "dpkg-query", "-W", CommunityPackage); err == nil || code != activation.SwitchErrPackageSwapFailed {
		t.Fatalf("installedVersion(empty) = (%q, %v), want SwitchErrPackageSwapFailed", code, err)
	}

	failCfg := Config{
		Output: func(context.Context, string, ...string) (string, string, error) {
			return "", "Connection refused", errors.New("exit 1")
		},
	}
	if _, code, err := query(ctx, failCfg, "dnf", "repoquery"); err == nil || code != activation.SwitchErrNetworkUnreachable {
		t.Fatalf("query(network error) = (%q, %v), want SwitchErrNetworkUnreachable", code, err)
	}
}

func TestCheckPostgresSnapshotReady(t *testing.T) {
	t.Parallel()

	t.Run("sqlite with missing env file succeeds", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfg := Config{
			DataDir:     dir,
			EnvFilePath: filepath.Join(dir, "missing.env"),
			LookPath:    func(string) (string, error) { return "", errors.New("not found") },
		}
		if err := checkPostgresSnapshotReady(cfg); err != nil {
			t.Fatalf("checkPostgresSnapshotReady(sqlite) error = %v", err)
		}
	})

	t.Run("postgres without admin-dsn fails", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		envPath := filepath.Join(dir, "olivares.env")
		if err := os.WriteFile(envPath, []byte("OLIVARES_EXTRA_ARGS=\"--engine=postgres --dsn=postgres://app@localhost/db\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := Config{
			DataDir:     dir,
			EnvFilePath: envPath,
			LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
		}
		if err := checkPostgresSnapshotReady(cfg); err == nil || !strings.Contains(err.Error(), "--admin-dsn") {
			t.Fatalf("checkPostgresSnapshotReady(no admin-dsn) = %v, want --admin-dsn error", err)
		}
	})

	t.Run("postgres with admin-dsn checks pg_dump presence", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		envPath := filepath.Join(dir, "olivares.env")
		if err := os.WriteFile(envPath, []byte("OLIVARES_EXTRA_ARGS='--engine postgres --admin-dsn file:/etc/olivares/admin.dsn'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		missingDump := Config{
			DataDir:     dir,
			EnvFilePath: envPath,
			LookPath:    func(string) (string, error) { return "", errors.New("not found") },
		}
		if err := checkPostgresSnapshotReady(missingDump); err == nil || !strings.Contains(err.Error(), "pg_dump") {
			t.Fatalf("missing pg_dump = %v, want pg_dump error", err)
		}

		withDump := Config{
			DataDir:     dir,
			EnvFilePath: envPath,
			LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
		}
		if err := checkPostgresSnapshotReady(withDump); err != nil {
			t.Fatalf("with admin-dsn and pg_dump error = %v", err)
		}
	})

	t.Run("managed postgres dir with saved admin.dsn and allow-privileged-db-role", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pgDir := filepath.Join(dir, "postgres")
		if err := os.MkdirAll(pgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pgDir, "admin.dsn"), []byte("postgres://admin@localhost/db"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := Config{
			DataDir:     dir,
			EnvFilePath: filepath.Join(dir, "missing.env"),
			LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
		}
		if err := checkPostgresSnapshotReady(cfg); err != nil {
			t.Fatalf("managed pgDir with admin.dsn error = %v", err)
		}

		envPath := filepath.Join(dir, "priv.env")
		if err := os.WriteFile(envPath, []byte("OLIVARES_EXTRA_ARGS=--engine=postgres --allow-privileged-db-role=true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgPriv := Config{
			DataDir:     t.TempDir(),
			EnvFilePath: envPath,
			LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
		}
		if err := checkPostgresSnapshotReady(cfgPriv); err != nil {
			t.Fatalf("allow-privileged-db-role=true error = %v", err)
		}
	})
}

func TestSanitizeSummaryBoundariesAndFailureLines(t *testing.T) {
	t.Parallel()

	t.Run("cuts multiline apt signature error at line boundary instead of mid-URL", func(t *testing.T) {
		raw := "W: OpenPGP signature verification failed: https://licenses-sandbox.olivares.ai/connect/v2/apt entitled-security InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key FCC86361B6C9C73B30C2F975C12B579407389F15, which is needed to verify signature.\n" +
			"E: The repository 'https://licenses-sandbox.olivares.ai/connect/v2/apt entitled-security InRelease' is not signed.\n" +
			"W: OpenPGP signature verification failed: https://licenses-sandbox.olivares.ai/connect/v2/apt entitled InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key FCC86361B6C9C73B30C2F975C12B579407389F15."
		got := sanitizeSummary(raw)
		if len(got) > 512 {
			t.Fatalf("len = %d, want <= 512", len(got))
		}
		if !strings.Contains(got, "Missing key FCC86361B6C9C73B30C2F975C12B579407389F15") {
			t.Fatalf("missing key detail dropped: %q", got)
		}
		if !strings.Contains(got, "is not signed.") {
			t.Fatalf("error line dropped: %q", got)
		}
		if strings.Contains(got, "oliva.") || strings.HasSuffix(got, "oliva") || strings.Contains(got, "oliva…") {
			t.Fatalf("cut mid-URL: %q", got)
		}
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("missing truncation marker: %q", got)
		}
	})

	t.Run("cuts single line at word boundary before URL", func(t *testing.T) {
		raw := strings.Repeat("word ", 96) + "https://licenses.olivares.ai/connect/v2/apt/dists/entitled/InRelease"
		got := sanitizeSummary(raw)
		if len(got) > 512 || !strings.HasSuffix(got, "…") {
			t.Fatalf("got (len=%d) = %q", len(got), got)
		}
		if strings.Contains(got, "https://") {
			t.Fatalf("cut mid-URL: %q", got)
		}
	})

	t.Run("keeps later error line when leading output is non-error noise", func(t *testing.T) {
		noise := strings.Repeat("Hit:1 https://deb.debian.org/debian bookworm InRelease and extra padding text here\n", 8)
		raw := noise + "E: Unable to locate package olivares-business"
		got := sanitizeSummary(raw)
		if len(got) > 512 {
			t.Fatalf("len = %d, want <= 512", len(got))
		}
		if !strings.Contains(got, "E: Unable to locate package olivares-business") {
			t.Fatalf("error line dropped: %q", got)
		}
		if !strings.Contains(got, "…") {
			t.Fatalf("missing omission marker: %q", got)
		}
	})

	t.Run("keeps valid UTF-8 when cutting unbroken multibyte text", func(t *testing.T) {
		raw := strings.Repeat("\u2603", 200) // 600 bytes (3-byte UTF-8 runes)
		got := sanitizeSummary(raw)
		if len(got) > 512 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
			t.Fatalf("got (len=%d, valid=%v) = %q", len(got), utf8.ValidString(got), got)
		}
	})

	t.Run("does not double-mark nested sanitizeSummary calls", func(t *testing.T) {
		inner := sanitizeSummary(strings.Repeat("a", 600))
		outer := sanitizeSummary("apt-get update failed: exit status 100 (" + inner + ")")
		if len(outer) > 512 || strings.Contains(outer, "……") || !strings.HasSuffix(outer, "…") {
			t.Fatalf("outer (len=%d) = %q", len(outer), outer)
		}
	})
}
