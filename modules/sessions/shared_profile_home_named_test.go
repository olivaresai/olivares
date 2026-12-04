// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A key-backed profile whose homes an administrator named (config_home and user_home given when
// the profile was made) is shared like any other key-backed profile: each person who launches on
// it gets a directory of their own under that home, private (0700) and made without following a
// link, and only that directory is granted to the session.

// namedProfileFixture is sharedProfileFixture with a profile whose homes the administrator named.
func namedProfileFixture(t *testing.T, driver string) (*sharedProfileFixture, string) {
	t.Helper()
	f := newSharedProfileFixture(t, driver)
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := standardConfigDir(driver)
	config := filepath.Join(named, rel)
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	prof, err := f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{
		Driver: driver, DisplayName: "Named " + driver, ConfigHome: config, UserHome: named,
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: f.profile.ProviderRecordRef,
	})
	if err != nil {
		t.Fatalf("create the profile on the administrator's home: %v", err)
	}
	f.profile = prof
	return f, named
}

func TestANamedHomeGivesEachPersonTheirOwnDirectoryUnderIt(t *testing.T) {
	for _, driver := range []string{providerDriverClaude, providerDriverCodex, providerDriverOpenCode} {
		t.Run(driver, func(t *testing.T) {
			f, named := namedProfileFixture(t, driver)
			ivan, pedro := model.NewID().String(), model.NewID().String()
			a, b := f.launch(t, ivan).ProviderHome, f.launch(t, pedro).ProviderHome
			if a.UserHome == b.UserHome || a.ConfigHome == b.ConfigHome {
				t.Fatalf("two people on one named home share HOME %q", b.UserHome)
			}
			for _, home := range []*ProviderHomeSnapshot{a, b} {
				if home.UserHome == named || !within(named, home.UserHome) || !within(home.UserHome, home.ConfigHome) {
					t.Fatalf("a launch runs in %q (configuration %q), want a directory of its own under the named home %q", home.UserHome, home.ConfigHome, named)
				}
				for _, dir := range []string{home.UserHome, home.ConfigHome} {
					info, err := os.Lstat(dir)
					if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
						t.Fatalf("%q = %v, %v; want a private directory (0700)", dir, info, err)
					}
				}
			}
			policy := f.m.sessionConfinement(t.TempDir(), b, PresetAsk)
			for _, grant := range append(append([]string{}, policy.ReadWrite...), policy.ReadOnly...) {
				if grant == named || grant == f.profile.ConfigHome || pathsOverlap(grant, a.UserHome) {
					t.Fatalf("Pedro's session is granted %q, which reaches Ivan's home or the whole named home", grant)
				}
			}
		})
	}
}

// A link where a person's directory under the named home would be is not followed: the launch is
// refused rather than given a directory somewhere else.
func TestANamedHomeLinkIsNotFollowed(t *testing.T) {
	f, named := namedProfileFixture(t, providerDriverOpenCode)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(named, ".persons")); err != nil {
		t.Fatal(err)
	}
	p := CreateRunParams{ProviderProfileRef: f.profile.Ref, Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser}
	if err := f.m.resolveLaunchProfileInto(context.Background(), f.tenant, &p); err == nil {
		t.Fatalf("a launch through a link under the named home was given %q, want a refusal", p.ProviderHome.UserHome)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("the launch made %d entries where the link points", len(entries))
	}
}
