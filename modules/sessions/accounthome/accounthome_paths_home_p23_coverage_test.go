// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package accounthome

import (
	"errors"
	"strings"
	"testing"
)

func TestRootResolutionP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		dataDir    string
		configured string
		want       string
		wantErr    bool
	}{
		{
			name:       "configured takes precedence over dataDir",
			dataDir:    "/var/lib/olivares",
			configured: "  /srv/accounts/custom/  ",
			want:       "/srv/accounts/custom",
		},
		{
			name:    "derives accounts subdir from dataDir",
			dataDir: "/var/lib/olivares/",
			want:    "/var/lib/olivares/accounts",
		},
		{
			name:    "both empty fails",
			wantErr: true,
		},
		{
			name:       "whitespace only fails",
			dataDir:    "   ",
			configured: "\t",
			wantErr:    true,
		},
		{
			name:       "relative configured root fails",
			configured: "relative/accounts",
			wantErr:    true,
		},
		{
			name:    "relative dataDir fails",
			dataDir: "./data",
			wantErr: true,
		},
		{
			name:       "control character in configured root fails",
			configured: "/srv/acc\x00ounts",
			wantErr:    true,
		},
		{
			name:    "DEL control character in dataDir fails",
			dataDir: "/var/lib/olivares\x7f",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Root(tc.dataDir, tc.configured)
			if tc.wantErr {
				if !errors.Is(err, ErrRoot) {
					t.Fatalf("Root(%q, %q) err = %v, want ErrRoot", tc.dataDir, tc.configured, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Root(%q, %q) unexpected err = %v", tc.dataDir, tc.configured, err)
			}
			if got != tc.want {
				t.Fatalf("Root(%q, %q) = %q, want %q", tc.dataDir, tc.configured, got, tc.want)
			}
		})
	}
}

func TestCustodyPathsAndValidationP23(t *testing.T) {
	t.Parallel()

	valid := Custody{Tenant: "tenant-1", Environment: "env-prod", AccountRef: "acct-99"}
	if got, err := valid.Relative(); err != nil || got != "tenant-1/env-prod/acct-99" {
		t.Fatalf("Relative() = (%q, %v), want tenant-1/env-prod/acct-99", got, err)
	}
	if got, err := valid.ParentRelative(); err != nil || got != "tenant-1/env-prod" {
		t.Fatalf("ParentRelative() = (%q, %v), want tenant-1/env-prod", got, err)
	}
	if got, err := valid.ConfigRelative(); err != nil || got != "tenant-1/env-prod/acct-99/config" {
		t.Fatalf("ConfigRelative() = (%q, %v), want tenant-1/env-prod/acct-99/config", got, err)
	}
	if got, err := valid.UserRelative(); err != nil || got != "tenant-1/env-prod/acct-99/home" {
		t.Fatalf("UserRelative() = (%q, %v), want tenant-1/env-prod/acct-99/home", got, err)
	}

	badValues := []string{
		"",
		".",
		"..",
		".staging",
		"a/b",
		`a\b`,
		"bad\x00name",
		"bad\nname",
		"bad\x7fname",
		strings.Repeat("a", maxComponent+1),
	}

	for _, bad := range badValues {
		for _, c := range []Custody{
			{Tenant: bad, Environment: "env", AccountRef: "acct"},
			{Tenant: "ten", Environment: bad, AccountRef: "acct"},
			{Tenant: "ten", Environment: "env", AccountRef: bad},
		} {
			if _, err := c.Relative(); !errors.Is(err, ErrComponent) {
				t.Fatalf("Custody(%+v).Relative() err = %v, want ErrComponent", c, err)
			}
			if _, err := c.ParentRelative(); !errors.Is(err, ErrComponent) {
				t.Fatalf("Custody(%+v).ParentRelative() err = %v, want ErrComponent", c, err)
			}
		}
	}
}

func TestPersonPathsP23(t *testing.T) {
	t.Parallel()

	p := Person{Tenant: "t1", User: "u42"}

	if got, err := p.HomeRelative(); err != nil || got != ".persons/t1/u42/home" {
		t.Fatalf("HomeRelative() = (%q, %v)", got, err)
	}
	if got, err := p.LaunchersRelative(); err != nil || got != ".persons/t1/u42/own-logins" {
		t.Fatalf("LaunchersRelative() = (%q, %v)", got, err)
	}
	if got, err := p.GitTrustRelative(); err != nil || got != ".git-trust/t1/u42/git-trust" {
		t.Fatalf("GitTrustRelative() = (%q, %v)", got, err)
	}
	if got, err := p.ProfileHomeRelative("prof-1"); err != nil || got != ".persons/t1/u42/profile-homes/prof-1" {
		t.Fatalf("ProfileHomeRelative() = (%q, %v)", got, err)
	}

	s1, err := p.SessionHomeRelative("sess-a")
	if err != nil {
		t.Fatalf("SessionHomeRelative(sess-a) err = %v", err)
	}
	s2, err := p.SessionHomeRelative("sess-b")
	if err != nil {
		t.Fatalf("SessionHomeRelative(sess-b) err = %v", err)
	}
	if s1 == s2 {
		t.Fatalf("distinct sessions must not share a home: %q", s1)
	}
	parts := strings.Split(s1, "/")
	if len(parts) != 4 || parts[0] != PersonsDir || parts[1] != "t1" || !IsSessionEntry(parts[2]) || parts[3] != UserDir {
		t.Fatalf("unexpected SessionHomeRelative layout: %q", s1)
	}

	sp, err := p.SessionProfileHomeRelative("sess-a", "prof-1")
	if err != nil {
		t.Fatalf("SessionProfileHomeRelative() err = %v", err)
	}
	wantPrefix := ".persons/t1/" + parts[2] + "/profile-homes/prof-1"
	if sp != wantPrefix {
		t.Fatalf("SessionProfileHomeRelative() = %q, want %q", sp, wantPrefix)
	}

	if _, err := (Person{Tenant: "", User: "u42"}).GitTrustRelative(); !errors.Is(err, ErrComponent) {
		t.Fatalf("empty tenant GitTrustRelative err = %v, want ErrComponent", err)
	}
	if _, err := p.ProfileHomeRelative("../escape"); !errors.Is(err, ErrComponent) {
		t.Fatalf("invalid profile err = %v, want ErrComponent", err)
	}
	if _, err := p.SessionProfileHomeRelative("sess-a", ".dot"); !errors.Is(err, ErrComponent) {
		t.Fatalf("dot profile err = %v, want ErrComponent", err)
	}
}

func TestLauncherPathsAndSessionEntryP23(t *testing.T) {
	t.Parallel()

	lp1, err := LauncherProfileHomeRelative("t1", "agent:bot-1", "prof-1")
	if err != nil {
		t.Fatalf("LauncherProfileHomeRelative() err = %v", err)
	}
	lp2, err := LauncherProfileHomeRelative("t1", "agent:bot-1", "prof-1")
	if err != nil || lp1 != lp2 {
		t.Fatalf("LauncherProfileHomeRelative() not deterministic: %q vs %q (%v)", lp1, lp2, err)
	}
	lpOther, err := LauncherProfileHomeRelative("t1", "agent:bot-2", "prof-1")
	if err != nil || lpOther == lp1 {
		t.Fatalf("distinct launchers must not collide: %q vs %q (%v)", lp1, lpOther, err)
	}
	if !strings.HasPrefix(lp1, ".persons/t1/.launcher-") || !strings.HasSuffix(lp1, "/profile-homes/prof-1") {
		t.Fatalf("unexpected LauncherProfileHomeRelative: %q", lp1)
	}

	lsp, err := LauncherSessionProfileHomeRelative("t1", "agent:bot-1", "sess-1", "prof-1")
	if err != nil {
		t.Fatalf("LauncherSessionProfileHomeRelative() err = %v", err)
	}
	if !strings.HasPrefix(lsp, ".persons/t1/.session-") || !strings.HasSuffix(lsp, "/profile-homes/prof-1") {
		t.Fatalf("unexpected LauncherSessionProfileHomeRelative: %q", lsp)
	}

	if _, err := LauncherProfileHomeRelative("t1", "", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("empty launcher err = %v, want ErrComponent", err)
	}
	if _, err := LauncherProfileHomeRelative("t1", "bad\x01launcher", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("control-char launcher err = %v, want ErrComponent", err)
	}
	if _, err := LauncherSessionProfileHomeRelative("t1", "agent:bot-1", "../bad", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("invalid session err = %v, want ErrComponent", err)
	}

	for _, tc := range []struct {
		name string
		want bool
	}{
		{".session-abc123", true},
		{".session-", false},
		{".launcher-abc123", false},
		{"session-abc123", false},
		{"", false},
	} {
		if got := IsSessionEntry(tc.name); got != tc.want {
			t.Fatalf("IsSessionEntry(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestStagingAndRelativeForP23(t *testing.T) {
	t.Parallel()

	if got, err := Staging("op-2026-01"); err != nil || got != ".staging/op-2026-01" {
		t.Fatalf("Staging() = (%q, %v), want .staging/op-2026-01", got, err)
	}
	if _, err := Staging(".hidden"); !errors.Is(err, ErrComponent) {
		t.Fatalf("Staging(.hidden) err = %v, want ErrComponent", err)
	}

	c := Custody{Tenant: "t1", Environment: "e1", AccountRef: "a1"}
	if got, err := RelativeFor(ModeManaged, c); err != nil || got != "t1/e1/a1" {
		t.Fatalf("RelativeFor(managed) = (%q, %v), want t1/e1/a1", got, err)
	}
	if got, err := RelativeFor(ModeAdopted, Custody{}); err != nil || got != "" {
		t.Fatalf("RelativeFor(adopted) = (%q, %v), want empty nil", got, err)
	}
	if _, err := RelativeFor("external", c); !errors.Is(err, ErrMode) {
		t.Fatalf("RelativeFor(external) err = %v, want ErrMode", err)
	}
}
