// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// drBackupReachability runs the check `dr backup` makes before it records its entry
// through the engine serving dataDir, as a process with this euid started by sudoUser.
func drBackupReachability(t *testing.T, euid int, sudoUser, dataDir, origin string) error {
	t.Helper()
	restore := processEUID
	processEUID = func() int { return euid }
	t.Cleanup(func() { processEUID = restore })
	t.Setenv("SUDO_USER", sudoUser)
	cmd := &cobra.Command{Use: "backup"}
	flags := &authClientFlags{}
	flags.addPersistent(cmd)
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	cmd.SetContext(context.Background())
	return drBackupEngineReachable(cmd, flags, dataDir, origin)
}

// Measured on Community 1.0.0 (Debian 13 package): `sudo olivares dr backup` with the
// engine running refused «no credential reaches it: run `olivares login --server
// https://127.0.0.1:8443`». That signs in the person's own account, which the backup run
// as root never reads; and `sudo olivares login --server https://127.0.0.1:8443` itself
// failed, exit 6, because that form does not trust the certificate the engine generated.
// On the engine's host the hint is now `sudo olivares login`, the engine-host form, and
// following it is enough for the backup to reach the engine.
func TestDRBackupSignInHintUnderSudoIsTheCommandThatWorks(t *testing.T) {
	t.Run("the engine this host records", func(t *testing.T) {
		srv, _ := loginEngine(t)
		dataDir := os.Getenv("OLIVARES_DATA_DIR")
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		origin := "https://" + u.Host
		for _, tc := range []struct {
			name     string
			euid     int
			sudoUser string
			want     string
		}{
			{name: "sudo-as-root", euid: 0, sudoUser: "docuser", want: "run `sudo olivares login` and sign in as a superadmin (or pass --token-file"},
			{name: "root-shell", euid: 0, sudoUser: "", want: "run `olivares login` and sign in as a superadmin (or pass --token-file"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := drBackupReachability(t, tc.euid, tc.sudoUser, dataDir, origin)
				if err == nil {
					t.Fatal("a backup with no credential for the running engine was not refused")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("refusal %q does not say %q", err, tc.want)
				}
			})
		}

		// The hint, as a script types it: after it, the same check passes.
		pw := filepath.Join(t.TempDir(), "pw")
		if err := os.WriteFile(pw, []byte("correct horse\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, stderr, err := execRoot(t, "login", "--email", "ana@example.com", "--password-file", pw); err != nil {
			t.Fatalf("olivares login: %v\n%s", err, stderr)
		}
		if err := drBackupReachability(t, 0, "docuser", dataDir, origin); err != nil {
			t.Fatalf("after the hinted sign-in the backup still cannot reach the engine: %v", err)
		}

		// After `olivares logout` the saved sign-in keeps the engine and its trust: the
		// hint is the same command, and it works again.
		if _, stderr, err := execRoot(t, "logout"); err != nil {
			t.Fatalf("olivares logout: %v\n%s", err, stderr)
		}
		err = drBackupReachability(t, 0, "docuser", dataDir, origin)
		if err == nil || !strings.Contains(err.Error(), "run `sudo olivares login` and sign in as a superadmin (or pass --token-file") {
			t.Fatalf("refusal after logout = %v, want the bare sign-in under sudo", err)
		}
		if _, stderr, err := execRoot(t, "login", "--email", "ana@example.com", "--password-file", pw); err != nil {
			t.Fatalf("olivares login after logout: %v\n%s", err, stderr)
		}
		if err := drBackupReachability(t, 0, "docuser", dataDir, origin); err != nil {
			t.Fatalf("after the hinted sign-in the backup still cannot reach the engine: %v", err)
		}

		// A sign-in through another local address of the same engine (localhost) from a fresh
		// CLI config reaches it too, and after logout the hint is still the bare sign-in.
		t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "local-alias-config.yaml"))
		localAlias := "https://localhost:" + u.Port()
		if _, stderr, err := execRoot(t, "login", "--email", "ana@example.com", "--password-file", pw, "--server", localAlias); err != nil {
			t.Fatalf("olivares login --server %s: %v\n%s", localAlias, err, stderr)
		}
		if err := drBackupReachability(t, 0, "docuser", dataDir, origin); err != nil {
			t.Fatalf("sign-in via %s should reach the engine serving %s: %v", localAlias, origin, err)
		}
		if _, stderr, err := execRoot(t, "logout"); err != nil {
			t.Fatalf("olivares logout after %s: %v\n%s", localAlias, err, stderr)
		}
		err = drBackupReachability(t, 0, "docuser", dataDir, origin)
		if err == nil || !strings.Contains(err.Error(), "run `sudo olivares login` and sign in as a superadmin (or pass --token-file") {
			t.Fatalf("refusal after logout from %s = %v, want the bare sign-in under sudo", localAlias, err)
		}
	})

	t.Run("an engine this host does not record", func(t *testing.T) {
		host := t.TempDir()
		stubPackageHostPaths(t, filepath.Join(host, "absent.env"), filepath.Join(host, "absent-var-lib"), nil)
		t.Chdir(t.TempDir())
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("OLIVARES_DATA_DIR", "")
		t.Setenv("OLIVARES_TOKEN", "")
		t.Setenv("OLIVARES_SERVER_URL", "")
		t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
		const origin = "https://127.0.0.1:8443"
		err := drBackupReachability(t, 0, "docuser", "/srv/olivares", origin)
		if err == nil || !strings.Contains(err.Error(), "run `sudo olivares login --server "+origin+"` and sign in as a superadmin") {
			t.Fatalf("refusal = %v, want the --server form under sudo", err)
		}
	})

	t.Run("sudoReach", func(t *testing.T) { checkSudoReach(t) })
}

// checkSudoReach holds the prefix that reaches the account a command runs as, from the
// account sudo was run from.
func checkSudoReach(t *testing.T) {
	for _, tc := range []struct {
		euid              int
		sudoUser, account string
		want              string
	}{
		{euid: 1000, sudoUser: "", account: "docuser", want: ""},
		{euid: 0, sudoUser: "", account: "root", want: ""},
		{euid: 0, sudoUser: "docuser", account: "root", want: "sudo "},
		{euid: 998, sudoUser: "docuser", account: "olivares", want: "sudo -u olivares "},
		{euid: 1000, sudoUser: "docuser", account: "docuser", want: ""},
		{euid: 998, sudoUser: "docuser", account: "", want: ""},
	} {
		if got := sudoReach(tc.euid, tc.sudoUser, tc.account); got != tc.want {
			t.Errorf("sudoReach(%d, %q, %q) = %q, want %q", tc.euid, tc.sudoUser, tc.account, got, tc.want)
		}
	}
}
