// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package accounthome

import (
	"errors"
	"path"
	"strings"
	"testing"
)

func TestRootPrecedenceAndRefusalsP37(t *testing.T) {
	// Configured root takes precedence over dataDir and is cleaned.
	got, err := Root("/var/lib/olivares", "  /srv/accounts/../olivares-homes  ")
	if err != nil || got != "/srv/olivares-homes" {
		t.Fatalf("Root(configured) = (%q, %v), want (/srv/olivares-homes, nil)", got, err)
	}

	// Fallback to dataDir appends "accounts".
	got, err = Root("/var/lib/olivares/", "")
	if err != nil || got != "/var/lib/olivares/accounts" {
		t.Fatalf("Root(dataDir) = (%q, %v), want (/var/lib/olivares/accounts, nil)", got, err)
	}

	// Refusal cases all wrap ErrRoot.
	badCases := [][2]string{
		{"", ""},
		{"   ", "\t"},
		{"relative/data", ""},
		{"/var/lib/olivares", "relative/accounts"},
		{"/var/lib/\x00bad", ""},
		{"", "/srv/accounts\x7f"},
	}
	for _, tc := range badCases {
		if _, err := Root(tc[0], tc[1]); !errors.Is(err, ErrRoot) {
			t.Errorf("Root(%q, %q) err = %v, want ErrRoot", tc[0], tc[1], err)
		}
	}
}

func TestCustodyPathsAndRelativeForP37(t *testing.T) {
	c := Custody{Tenant: "t-acme", Environment: "env-prod", AccountRef: "acct-1"}
	rel, err := c.Relative()
	if err != nil || rel != "t-acme/env-prod/acct-1" {
		t.Fatalf("Relative() = (%q, %v)", rel, err)
	}
	parent, err := c.ParentRelative()
	if err != nil || parent != "t-acme/env-prod" {
		t.Fatalf("ParentRelative() = (%q, %v)", parent, err)
	}
	cfg, err := c.ConfigRelative()
	if err != nil || cfg != "t-acme/env-prod/acct-1/config" {
		t.Fatalf("ConfigRelative() = (%q, %v)", cfg, err)
	}
	usr, err := c.UserRelative()
	if err != nil || usr != "t-acme/env-prod/acct-1/home" {
		t.Fatalf("UserRelative() = (%q, %v)", usr, err)
	}

	// RelativeFor handles managed, adopted, and unknown mode.
	managed, err := RelativeFor(ModeManaged, c)
	if err != nil || managed != rel {
		t.Errorf("RelativeFor(managed) = (%q, %v)", managed, err)
	}
	adopted, err := RelativeFor(ModeAdopted, c)
	if err != nil || adopted != "" {
		t.Errorf("RelativeFor(adopted) = (%q, %v), want empty", adopted, err)
	}
	if _, err := RelativeFor("custom", c); !errors.Is(err, ErrMode) {
		t.Errorf("RelativeFor(custom) err = %v, want ErrMode", err)
	}

	// Invalid custody fields propagate ErrComponent across all methods.
	bad := Custody{Tenant: "t-acme", Environment: "../escape", AccountRef: "acct-1"}
	if _, err := bad.ParentRelative(); !errors.Is(err, ErrComponent) {
		t.Errorf("bad.ParentRelative() err = %v, want ErrComponent", err)
	}
	if _, err := bad.ConfigRelative(); !errors.Is(err, ErrComponent) {
		t.Errorf("bad.ConfigRelative() err = %v, want ErrComponent", err)
	}
}

func TestPersonHomesAndSessionEntriesP37(t *testing.T) {
	p := Person{Tenant: "t-1", User: "u-42"}

	home, err := p.HomeRelative()
	if err != nil || home != ".persons/t-1/u-42/home" {
		t.Fatalf("HomeRelative() = (%q, %v)", home, err)
	}
	launchers, err := p.LaunchersRelative()
	if err != nil || launchers != ".persons/t-1/u-42/own-logins" {
		t.Fatalf("LaunchersRelative() = (%q, %v)", launchers, err)
	}
	gitTrust, err := p.GitTrustRelative()
	if err != nil || gitTrust != ".git-trust/t-1/u-42/git-trust" {
		t.Fatalf("GitTrustRelative() = (%q, %v)", gitTrust, err)
	}
	profHome, err := p.ProfileHomeRelative("prof-a")
	if err != nil || profHome != ".persons/t-1/u-42/profile-homes/prof-a" {
		t.Fatalf("ProfileHomeRelative() = (%q, %v)", profHome, err)
	}

	sessHome, err := p.SessionHomeRelative("sess-9")
	if err != nil {
		t.Fatalf("SessionHomeRelative() err = %v", err)
	}
	sessEntry := path.Base(path.Dir(sessHome))
	if !IsSessionEntry(sessEntry) || path.Base(sessHome) != UserDir {
		t.Fatalf("SessionHomeRelative() = %q (entry %q)", sessHome, sessEntry)
	}
	if IsSessionEntry(sessionHomePrefix) || IsSessionEntry("u-42") {
		t.Errorf("IsSessionEntry accepted non-session entry")
	}

	sessProf, err := p.SessionProfileHomeRelative("sess-9", "prof-a")
	if err != nil {
		t.Fatalf("SessionProfileHomeRelative() err = %v", err)
	}
	if path.Dir(path.Dir(sessProf)) != path.Dir(sessHome) || !strings.HasSuffix(sessProf, "/profile-homes/prof-a") {
		t.Errorf("SessionProfileHomeRelative() = %q, want under %q", sessProf, path.Dir(sessHome))
	}
}

func TestLauncherProfileAndSessionPathsP37(t *testing.T) {
	lp, err := LauncherProfileHomeRelative("t-1", "agent:ci-runner", "prof-1")
	if err != nil {
		t.Fatalf("LauncherProfileHomeRelative err = %v", err)
	}
	if !strings.HasPrefix(lp, ".persons/t-1/.launcher-") || !strings.HasSuffix(lp, "/profile-homes/prof-1") {
		t.Errorf("LauncherProfileHomeRelative = %q", lp)
	}

	lsp1, err := LauncherSessionProfileHomeRelative("t-1", "agent:ci-runner", "s-1", "prof-1")
	if err != nil {
		t.Fatalf("LauncherSessionProfileHomeRelative err = %v", err)
	}
	lsp2, err := LauncherSessionProfileHomeRelative("t-1", "agent:ci-runner", "s-2", "prof-1")
	if err != nil {
		t.Fatalf("LauncherSessionProfileHomeRelative(2) err = %v", err)
	}
	if lsp1 == lsp2 {
		t.Errorf("distinct sessions produced identical paths: %q", lsp1)
	}
	if !IsSessionEntry(path.Base(path.Dir(path.Dir(lsp1)))) {
		t.Errorf("LauncherSessionProfileHomeRelative entry not recognized by IsSessionEntry: %q", lsp1)
	}

	// Empty or control-character launcher is refused.
	if _, err := LauncherProfileHomeRelative("t-1", "", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Errorf("empty launcher err = %v, want ErrComponent", err)
	}
	if _, err := LauncherProfileHomeRelative("t-1", "agent\n1", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Errorf("control-char launcher err = %v, want ErrComponent", err)
	}
	if _, err := LauncherSessionProfileHomeRelative("t-1", "agent:1", ".hidden", "prof-1"); !errors.Is(err, ErrComponent) {
		t.Errorf("dot-prefixed session err = %v, want ErrComponent", err)
	}
}

func TestComponentValidationAndStagingP37(t *testing.T) {
	st, err := Staging("build-2026-01")
	if err != nil || st != ".staging/build-2026-01" {
		t.Fatalf("Staging() = (%q, %v)", st, err)
	}

	invalid := []string{
		"",
		".",
		"..",
		".staging",
		strings.Repeat("a", maxComponent+1),
		"a/b",
		`a\b`,
		"bad\x00char",
		"bad\x7fchar",
	}
	for _, s := range invalid {
		if _, err := Staging(s); !errors.Is(err, ErrComponent) {
			t.Errorf("Staging(%q) err = %v, want ErrComponent", s, err)
		}
	}
}
