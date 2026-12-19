// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

type p20ExitErr struct{ code int }

func (e p20ExitErr) Error() string { return "exit status" }
func (e p20ExitErr) ExitCode() int { return e.code }

func TestParsingHelpersP20(t *testing.T) {
	t.Parallel()

	if got := firstLine("\n  \n  1.2.3-1 \n2.0.0\n"); got != "1.2.3-1" {
		t.Fatalf("firstLine() = %q, want 1.2.3-1", got)
	}
	if got := firstLine(" \n\t\n "); got != "" {
		t.Fatalf("firstLine(blank) = %q, want empty", got)
	}

	aptOut := "olivares-business:\n  Installed: (none)\n  Candidate: 1.0.3-1\n  Version table:\n"
	if got := aptCandidate(aptOut); got != "1.0.3-1" {
		t.Fatalf("aptCandidate(valid) = %q, want 1.0.3-1", got)
	}
	if got := aptCandidate("  Candidate: (none)\n"); got != "" {
		t.Fatalf("aptCandidate(none) = %q, want empty", got)
	}

	zypOut := "Repository : olivares-entitled\nName       : olivares-business\nVersion    : 1.0.3-2\n"
	if got := zypperInfoVersion(zypOut); got != "1.0.3-2" {
		t.Fatalf("zypperInfoVersion() = %q, want 1.0.3-2", got)
	}
	if got := zypperInfoVersion("Name: olivares-business\n"); got != "" {
		t.Fatalf("zypperInfoVersion(missing) = %q, want empty", got)
	}

	if !isExitCode(p20ExitErr{code: 104}, 104) || isExitCode(p20ExitErr{code: 1}, 104) || isExitCode(errors.New("plain"), 1) {
		t.Fatal("isExitCode check failed")
	}

	code, err := olderThanEngine("1.0.1", "1.0.2", "business")
	if code != activation.SwitchErrPaidPackageOlder || err == nil || !strings.Contains(err.Error(), "Olivares AI Business 1.0.2") {
		t.Fatalf("olderThanEngine() = (%q, %v)", code, err)
	}
}

func TestClassifySwapErrorAndSanitizeSummaryP20(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		stderr string
		want   string
	}{
		{name: "apt lock", stderr: "E: Could not get lock /var/lib/dpkg/lock-frontend", want: activation.SwitchErrPackageManagerBusy},
		{name: "zypper lock", stderr: "System management is locked by the application with pid 1234", want: activation.SwitchErrPackageManagerBusy},
		{name: "gpg failure", stderr: "W: GPG error: NO_PUBKEY 12345", want: activation.SwitchErrSignatureVerificationFailed},
		{name: "network failure", stderr: "Err:1 Failed to fetch https://example.invalid/repo", want: activation.SwitchErrNetworkUnreachable},
		{name: "timeout failure", stderr: "Curl error (28): Timeout was reached", want: activation.SwitchErrNetworkUnreachable},
		{name: "generic failure", stderr: "unexpected dependency conflict", want: activation.SwitchErrPackageSwapFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := classifySwapError(tc.stderr); got != tc.want {
				t.Fatalf("classifySwapError(%q) = %q, want %q", tc.stderr, got, tc.want)
			}
		})
	}

	raw := `  failed with "och2.secret-token-123" and OAI-KEY-999 and 'ort_refresh_xyz'  `
	san := sanitizeSummary(raw)
	for _, secret := range []string{"och2.", "OAI-", "ort_"} {
		if strings.Contains(san, secret) {
			t.Fatalf("sanitizeSummary leaked %q in %q", secret, san)
		}
	}
	if strings.Count(san, "[redacted]") != 3 {
		t.Fatalf("sanitizeSummary = %q, want 3 redactions", san)
	}

	long := strings.Repeat("a", 600)
	if got := sanitizeSummary(long); len(got) != 512 {
		t.Fatalf("len(sanitizeSummary(long)) = %d, want 512", len(got))
	}
}

func TestHasV2ActivationStateAndResolveRootOriginP20(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if HasV2ActivationState(dir) {
		t.Fatal("HasV2ActivationState(empty dir) should be false")
	}
	if err := os.WriteFile(filepath.Join(dir, activation.RefreshStateFile), []byte("{}"), 0o600); err != nil {
		t.Fatalf("write refresh state: %v", err)
	}
	if HasV2ActivationState(dir) {
		t.Fatal("HasV2ActivationState(only refresh state) should be false")
	}
	if err := os.WriteFile(filepath.Join(dir, activation.ChannelCredentialFile), []byte("tok"), 0o600); err != nil {
		t.Fatalf("write channel cred: %v", err)
	}
	if !HasV2ActivationState(dir) {
		t.Fatal("HasV2ActivationState(both files) should be true")
	}

	// Missing service env file -> default origin
	cfg := Config{ServiceEnvPath: filepath.Join(dir, "missing.env")}
	got, err := resolveRootOrigin(cfg, false)
	if err != nil || got != strings.TrimRight(activation.DefaultBaseURL, "/") {
		t.Fatalf("resolveRootOrigin(missing) = (%q, %v)", got, err)
	}

	// Custom HTTPS origin with comments and trailing slash
	envPath := filepath.Join(dir, "service.env")
	content := "# comment\nOTHER=1\n" + activation.EnvBaseURL + "=\"https://licenses.example.com/base/\"\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write service env: %v", err)
	}
	got, err = resolveRootOrigin(Config{ServiceEnvPath: envPath}, false)
	if err != nil || got != "https://licenses.example.com/base" {
		t.Fatalf("resolveRootOrigin(custom https) = (%q, %v)", got, err)
	}

	// Loopback HTTP allowed only when allowLoopbackHTTP is true
	loopEnv := filepath.Join(dir, "loop.env")
	if err := os.WriteFile(loopEnv, []byte(activation.EnvBaseURL+"=http://127.0.0.1:18443/\n"), 0o600); err != nil {
		t.Fatalf("write loop env: %v", err)
	}
	if _, err := resolveRootOrigin(Config{ServiceEnvPath: loopEnv}, false); err == nil {
		t.Fatal("resolveRootOrigin(http loopback, allow=false) should fail")
	}
	if got, err := resolveRootOrigin(Config{ServiceEnvPath: loopEnv}, true); err != nil || got != "http://127.0.0.1:18443" {
		t.Fatalf("resolveRootOrigin(http loopback, allow=true) = (%q, %v)", got, err)
	}

	// Bad origins: query string, ftp scheme
	for _, bad := range []string{"https://licenses.example.com?x=1", "ftp://licenses.example.com"} {
		p := filepath.Join(dir, "bad.env")
		if err := os.WriteFile(p, []byte(activation.EnvBaseURL+"="+bad+"\n"), 0o600); err != nil {
			t.Fatalf("write bad env: %v", err)
		}
		if _, err := resolveRootOrigin(Config{ServiceEnvPath: p}, true); err == nil {
			t.Fatalf("resolveRootOrigin(%q) should fail", bad)
		}
	}
}

func TestCheckPostgresSnapshotReadyP20(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, "olivares.env")

	// Non-postgres returns nil
	if err := checkPostgresSnapshotReady(Config{DataDir: dir, EnvFilePath: filepath.Join(dir, "none.env")}); err != nil {
		t.Fatalf("checkPostgresSnapshotReady(sqlite) = %v, want nil", err)
	}

	// Postgres without admin-dsn or allow-privileged fails
	if err := os.WriteFile(envPath, []byte(`OLIVARES_EXTRA_ARGS="--engine=postgres --dsn=postgres://host/db"`+"\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	if err := checkPostgresSnapshotReady(Config{
		DataDir:     dir,
		EnvFilePath: envPath,
		LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
	}); err == nil {
		t.Fatal("checkPostgresSnapshotReady(pg without admin-dsn) should fail")
	}

	// Postgres with --allow-privileged-db-role succeeds when pg_dump exists
	if err := os.WriteFile(envPath, []byte(`OLIVARES_EXTRA_ARGS="--engine postgres --allow-privileged-db-role"`+"\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	if err := checkPostgresSnapshotReady(Config{
		DataDir:     dir,
		EnvFilePath: envPath,
		LookPath:    func(string) (string, error) { return "/usr/bin/pg_dump", nil },
	}); err != nil {
		t.Fatalf("checkPostgresSnapshotReady(pg allow-priv) = %v, want nil", err)
	}

	// Managed postgres dir with admin.dsn but missing pg_dump fails
	pgDir := filepath.Join(dir, "postgres")
	if err := os.MkdirAll(pgDir, 0o700); err != nil {
		t.Fatalf("mkdir postgres: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pgDir, "admin.dsn"), []byte("postgres://admin@localhost/olivares"), 0o600); err != nil {
		t.Fatalf("write admin.dsn: %v", err)
	}
	if err := checkPostgresSnapshotReady(Config{
		DataDir:     dir,
		EnvFilePath: filepath.Join(dir, "none.env"),
		LookPath:    func(string) (string, error) { return "", errors.New("not found") },
	}); err == nil {
		t.Fatal("checkPostgresSnapshotReady(managed pg without pg_dump) should fail")
	}
}

func TestRunPackageSwapAndNonRootP20(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Non-root returns ErrPermission
	if _, err := Run(ctx, Config{EUID: func() int { return 1000 }}); !errors.Is(err, ErrPermission) {
		t.Fatalf("Run(non-root) err = %v, want ErrPermission", err)
	}

	// Nil executors
	if code, err := runPackageSwap(ctx, Config{}, entitledrepo.ManagerAPT, "business"); err == nil || code != activation.SwitchErrPackageSwapFailed {
		t.Fatalf("runPackageSwap(nil exec) = (%q, %v)", code, err)
	}

	// Unsupported manager
	baseCfg := Config{
		Exec:   func(context.Context, string, ...string) (string, error) { return "", nil },
		Output: func(context.Context, string, ...string) (string, string, error) { return "", "", nil },
	}
	if code, err := runPackageSwap(ctx, baseCfg, "pacman", "business"); err == nil || code != activation.SwitchErrUnsupportedPackageManager {
		t.Fatalf("runPackageSwap(pacman) = (%q, %v)", code, err)
	}

	// APT older paid package refused
	aptOlderCfg := Config{
		Exec: func(context.Context, string, ...string) (string, error) { return "", nil },
		Output: func(_ context.Context, name string, args ...string) (string, string, error) {
			switch name {
			case "dpkg-query":
				return "1.0.3-1\n", "", nil
			case "apt-cache":
				return "  Candidate: 1.0.2-1\n", "", nil
			case "dpkg":
				return "", "", nil // exit 0 => offered lt running
			default:
				return "", "", errors.New("unexpected command")
			}
		},
	}
	if code, err := runPackageSwap(ctx, aptOlderCfg, entitledrepo.ManagerAPT, "business"); err == nil || code != activation.SwitchErrPaidPackageOlder {
		t.Fatalf("runPackageSwap(apt older) = (%q, %v)", code, err)
	}

	// Zypper exit 104 => older paid package refused
	zypOlderCfg := Config{
		Exec: func(context.Context, string, ...string) (string, error) { return "", nil },
		Output: func(_ context.Context, name string, args ...string) (string, string, error) {
			switch name {
			case "rpm":
				return "1.0.3\n", "", nil
			case "zypper":
				if len(args) > 1 && args[1] == "info" {
					return "Version : 1.0.2-1\n", "", nil
				}
				return "", "", p20ExitErr{code: 104}
			default:
				return "", "", errors.New("unexpected command")
			}
		},
	}
	if code, err := runPackageSwap(ctx, zypOlderCfg, entitledrepo.ManagerZypper, "enterprise"); err == nil || code != activation.SwitchErrPaidPackageOlder {
		t.Fatalf("runPackageSwap(zypper older) = (%q, %v)", code, err)
	}
}
