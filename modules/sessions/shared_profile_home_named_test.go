// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	// The persons folder made when the profile was saved is replaced by a link.
	if err := os.Remove(filepath.Join(named, ".persons")); err != nil {
		t.Fatal(err)
	}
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

// hasPersonsRoot reports whether m keeps root as a root of people's homes.
func hasPersonsRoot(m *Module, root string) bool {
	roots, done := m.persons.start()
	done()
	for _, r := range roots {
		if r.path == root {
			return true
		}
	}
	return false
}

// The persons folder of a HOME an administrator named exists before any child can find a home
// in it: it is made when the profile is saved, and at start for every stored profile (an
// engine upgraded from 1.0.0 or 1.0.1, which made it at the first launch, has it then), and
// from then on it is covered for every confined child.
func TestANamedHomesPersonsFolderIsMadeWhenSavedAndAtStart(t *testing.T) {
	f, named := namedProfileFixture(t, providerDriverOpenCode)
	persons := filepath.Join(named, ".persons")
	if info, err := os.Lstat(persons); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("after the profile was saved, %s = %v, %v; want a private directory", persons, info, err)
	}
	if !hasPersonsRoot(f.m, persons) {
		t.Fatalf("after the profile was saved, %s is not a root of people's homes", persons)
	}
	// A new engine on the stored profile, its persons folder not made yet (as 1.0.1 left it).
	if err := os.Remove(persons); err != nil {
		t.Fatal(err)
	}
	f.m.persons = &PersonsRoots{}
	f.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	f.m.nameStoredPersonsRoots(context.Background())
	if info, err := os.Lstat(persons); err != nil || !info.IsDir() {
		t.Fatalf("at start, %s = %v, %v; want it made again", persons, info, err)
	}
	if !hasPersonsRoot(f.m, persons) {
		t.Fatalf("at start, %s is not a root of people's homes", persons)
	}
}

// A HOME named while children run: a child started before the naming does not have its persons
// folder covered, so on a server of several people nobody's home is made or used there until
// that child has ended; the launch says so, and nothing is made. A server of one person is not
// held, and once the child has ended the launch starts.
func TestAHomeNamedWhileAChildRunsIsUsedOnceItHasEnded(t *testing.T) {
	f := newSharedProfileFixture(t, providerDriverOpenCode)
	_, older := f.m.persons.start() // a confined child that runs: a session, a terminal
	defer older()
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := standardConfigDir(providerDriverOpenCode)
	if err := os.MkdirAll(filepath.Join(named, rel), 0o700); err != nil {
		t.Fatal(err)
	}
	prof, err := f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{
		Driver: providerDriverOpenCode, DisplayName: "Named later", ConfigHome: filepath.Join(named, rel), UserHome: named,
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: f.profile.ProviderRecordRef,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.profile = prof
	people := func(n int) {
		saved := serverPeople.Load()
		UseServerPeople(func(context.Context, int) (int, bool, error) { return n, n > 1, nil })
		t.Cleanup(func() { serverPeople.Store(saved) })
	}
	people(2)
	ana := model.NewID().String()
	p := CreateRunParams{ProviderProfileRef: prof.Ref, Actor: "user:" + ana, ActorKind: model.ActorUser}
	err = f.m.resolveLaunchProfileInto(context.Background(), f.tenant, &p)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, filepath.Join(named, ".persons")) {
		t.Fatalf("a launch in a HOME named while a child runs = %v, want a 409 naming its persons folder", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(named, ".persons")); len(entries) != 0 {
		t.Fatalf("the refused launch made %d entries in the named HOME's persons folder", len(entries))
	}
	people(1)
	f.launch(t, model.NewID().String())
	people(2)
	older()
	if home := f.launch(t, ana).ProviderHome; home == nil || !within(named, home.UserHome) {
		t.Fatalf("once the child has ended, Ana's launch runs in %+v, want her home under %s", home, named)
	}
}
