// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceAccountValidationTable(t *testing.T) {
	cases := []struct {
		name    string
		u       *user.User
		wantUID int
		wantGID int
		wantErr string
	}{
		{
			name:    "nil user rejected",
			u:       nil,
			wantErr: "no account entry",
		},
		{
			name:    "non-numeric uid rejected",
			u:       &user.User{Username: "baduid", Uid: "abc", Gid: "1000"},
			wantErr: "no ordinary numeric ids",
		},
		{
			name:    "non-numeric gid rejected",
			u:       &user.User{Username: "badgid", Uid: "1000", Gid: "xyz"},
			wantErr: "no ordinary numeric ids",
		},
		{
			name:    "negative uid rejected",
			u:       &user.User{Username: "neguid", Uid: "-1", Gid: "1000"},
			wantErr: "no ordinary numeric ids",
		},
		{
			name:    "negative gid rejected",
			u:       &user.User{Username: "neggid", Uid: "1000", Gid: "-2"},
			wantErr: "no ordinary numeric ids",
		},
		{
			name:    "root uid rejected",
			u:       &user.User{Username: "root", Uid: "0", Gid: "0"},
			wantErr: "is root",
		},
		{
			name:    "valid non-root account accepted",
			u:       &user.User{Username: "olivares", Uid: "987", Gid: "986"},
			wantUID: 987,
			wantGID: 986,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uid, gid, err := ServiceAccount(tc.u)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ServiceAccount err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ServiceAccount unexpected err: %v", err)
			}
			if uid != tc.wantUID || gid != tc.wantGID {
				t.Errorf("ServiceAccount = (%d, %d), want (%d, %d)", uid, gid, tc.wantUID, tc.wantGID)
			}
		})
	}
}

func TestLookupServiceAccountAndProductEnv(t *testing.T) {
	t.Run("LookupServiceAccount rejects root uid 0", func(t *testing.T) {
		if _, _, err := LookupServiceAccount(0); err == nil {
			t.Fatal("LookupServiceAccount(0) succeeded, want error")
		}
	})

	t.Run("LookupServiceAccount rejects nonexistent uid", func(t *testing.T) {
		if _, _, err := LookupServiceAccount(99999999); err == nil {
			t.Fatal("LookupServiceAccount(99999999) succeeded, want error")
		}
	})

	t.Run("ProductEnv returns exact fixed environment", func(t *testing.T) {
		env := ProductEnv("/var/lib/olivares", "cycle-123")
		want := []string{
			"PATH=/usr/sbin:/usr/bin",
			"LC_ALL=C",
			"HOME=/var/lib/olivares",
			"INVOCATION_ID=cycle-123",
		}
		if len(env) != len(want) {
			t.Fatalf("ProductEnv len = %d, want %d", len(env), len(want))
		}
		for i := range want {
			if env[i] != want[i] {
				t.Errorf("ProductEnv[%d] = %q, want %q", i, env[i], want[i])
			}
		}
	})
}

func TestChannelHelpersAndValidation(t *testing.T) {
	t.Run("RepositoryIDs matches Suites", func(t *testing.T) {
		ids := RepositoryIDs()
		if len(ids) != len(Suites) {
			t.Fatalf("RepositoryIDs len = %d, want %d", len(ids), len(Suites))
		}
		for i, s := range Suites {
			if ids[i] != "olivares-"+s {
				t.Errorf("RepositoryIDs[%d] = %q, want %q", i, ids[i], "olivares-"+s)
			}
		}
	})

	t.Run("ChannelPaths table", func(t *testing.T) {
		cases := []struct {
			manager string
			want    []string
		}{
			{manager: ManagerAPT, want: []string{APTSources, APTAuth}},
			{manager: ManagerDNF, want: []string{DNFRepo}},
			{manager: ManagerZypper, want: []string{ZypperRepo, ZypperCredentials}},
			{manager: "pacman", want: nil},
		}
		for _, tc := range cases {
			got := ChannelPaths(tc.manager)
			if len(got) != len(tc.want) {
				t.Errorf("ChannelPaths(%q) = %v, want %v", tc.manager, got, tc.want)
				continue
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("ChannelPaths(%q)[%d] = %q, want %q", tc.manager, i, got[i], tc.want[i])
				}
			}
		}
	})

	t.Run("ChannelFiles rejects unknown manager and invalid credentials", func(t *testing.T) {
		if _, err := ChannelFiles("unknown", "https://license.example.com", "user", "pass"); err == nil {
			t.Error("ChannelFiles accepted unknown manager")
		}

		badCreds := []struct {
			name string
			user string
			pass string
		}{
			{name: "empty user", user: "", pass: "pass"},
			{name: "empty pass", user: "user", pass: ""},
			{name: "space in user", user: "bad user", pass: "pass"},
			{name: "newline in pass", user: "user", pass: "bad\npass"},
			{name: "hash in pass", user: "user", pass: "bad#pass"},
			{name: "DEL byte in user", user: "bad\x7fuser", pass: "pass"},
			{name: "oversized pass", user: "user", pass: strings.Repeat("p", 8193)},
		}
		for _, tc := range badCreds {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ChannelFiles(ManagerAPT, "https://license.example.com", tc.user, tc.pass); err == nil {
					t.Errorf("ChannelFiles accepted invalid credential (%s)", tc.name)
				}
			})
		}
	})

	t.Run("ChannelFiles renders zypper repo and root-only credentials", func(t *testing.T) {
		files, err := ChannelFiles(ManagerZypper, "https://license.example.com", "zuser", "zpass")
		if err != nil {
			t.Fatalf("ChannelFiles(zypper): %v", err)
		}
		if len(files) != 3 {
			t.Fatalf("zypper files len = %d, want 3", len(files))
		}
		if files[1].Path != ZypperCredentials || files[1].Mode != 0o600 {
			t.Errorf("zypper creds file = (%q, %o), want (%q, 0600)", files[1].Path, files[1].Mode, ZypperCredentials)
		}
		if !strings.Contains(string(files[1].Content), "username=zuser\npassword=zpass\n") {
			t.Errorf("zypper creds content missing credentials: %q", string(files[1].Content))
		}
		if files[2].Path != ZypperRepo || strings.Contains(string(files[2].Content), "zpass") {
			t.Errorf("zypper repo file must not leak password: %q", files[2].Path)
		}
	})
}

func TestOriginValidationEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "valid https", raw: "https://license.example.com", want: "https://license.example.com"},
		{name: "valid https with trailing slash", raw: "https://license.example.com/", want: "https://license.example.com"},
		{name: "valid https with port", raw: "https://license.example.com:8443", want: "https://license.example.com:8443"},
		{name: "plain http refused", raw: "http://license.example.com", wantErr: true},
		{name: "ftp scheme refused", raw: "ftp://license.example.com", wantErr: true},
		{name: "userinfo refused", raw: "https://user:pass@license.example.com", wantErr: true},
		{name: "query refused", raw: "https://license.example.com?a=1", wantErr: true},
		{name: "fragment refused", raw: "https://license.example.com#frag", wantErr: true},
		{name: "non-root path refused", raw: "https://license.example.com/v1", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Origin(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Errorf("Origin(%q) = %q, want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Origin(%q) unexpected err: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("Origin(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestReplaceAndReadHandoffGuards(t *testing.T) {
	t.Run("Replace fails on nonexistent directory", func(t *testing.T) {
		err := Replace(filepath.Join(t.TempDir(), "missing"), "file.conf", []byte("x"), 0o600, -1, -1)
		if err == nil {
			t.Fatal("Replace succeeded on nonexistent directory")
		}
	})

	t.Run("Replace cleans stale tmp file and writes atomically", func(t *testing.T) {
		dir := t.TempDir()
		stale := filepath.Join(dir, ".target.conf.tmp")
		if err := os.WriteFile(stale, []byte("stale"), 0o600); err != nil {
			t.Fatalf("write stale: %v", err)
		}
		if err := Replace(dir, "target.conf", []byte("fresh"), 0o640, -1, -1); err != nil {
			t.Fatalf("Replace: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "target.conf"))
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if string(got) != "fresh" {
			t.Errorf("content = %q, want fresh", string(got))
		}
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Errorf("stale tmp still exists: %v", err)
		}
	})

	t.Run("readHandoff rejects invalid cycle/invocation and bad directory custody", func(t *testing.T) {
		validHex := strings.Repeat("a", 32)
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatalf("chmod: %v", err)
		}

		// Bad hex IDs.
		if _, err := ReadAPTHandoff(dir, "NOTHEX", validHex, os.Getuid()); err == nil {
			t.Error("ReadAPTHandoff accepted invalid cycle")
		}
		if _, err := ReadDNFHandoff(dir, validHex, "short", os.Getuid()); err == nil {
			t.Error("ReadDNFHandoff accepted invalid invocation")
		}

		// Symlink directory refused.
		linkDir := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, linkDir); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := ReadAPTHandoff(linkDir, validHex, validHex, os.Getuid()); err == nil {
			t.Error("ReadAPTHandoff accepted symlink directory")
		}

		// Wrong directory permissions (0755 instead of 0700).
		wideDir := t.TempDir()
		if err := os.Chmod(wideDir, 0o755); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		if _, err := ReadDNFHandoff(wideDir, validHex, validHex, os.Getuid()); err == nil {
			t.Error("ReadDNFHandoff accepted 0755 directory")
		}

		// Group-readable handoff file refused.
		handoffPath := filepath.Join(dir, validHex+".json")
		if err := os.WriteFile(handoffPath, []byte(`{}`), 0o640); err != nil {
			t.Fatalf("write handoff: %v", err)
		}
		if _, err := ReadAPTHandoff(dir, validHex, validHex, os.Getuid()); err == nil {
			t.Error("ReadAPTHandoff accepted group-readable handoff file")
		}
	})
}
