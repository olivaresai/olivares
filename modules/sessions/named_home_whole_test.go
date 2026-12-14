// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// namedCover is the cover the runner gives a child with policy, on an engine whose roots are the
// accounts root's persons folder and the named HOMEs homes (each with its persons folder), as
// nameStoredPersonsRoots names them.
func namedCover(t *testing.T, persons string, homes []string, policy confine.Policy) []confine.DirIsolate {
	t.Helper()
	r := &PersonsRoots{}
	_ = r.name(persons, personsEntryDepth, nil)
	for i, home := range homes {
		k := &rootKeeper{tenant: "tenant-1", ref: "ppf_" + string(rune('a'+i)), home: home}
		_ = r.nameFor(filepath.Join(home, accounthome.PersonsDir), personsEntryDepth, nil, k)
		r.nameHome(home, k)
	}
	roots, done := r.start()
	defer done()
	got, _, err := personsCover(LaunchSpec{}, policy, roots)
	if err != nil {
		t.Fatalf("personsCover: %v", err)
	}
	return got
}

// A HOME an administrator named for a shared profile, which may lie where every confined child may
// read, is covered whole in every child: a child given nothing there sees none of it, what an
// earlier release kept beside its persons folder included; a launcher's child keeps only its own
// entry; the owner's child, whose session runs in the HOME itself, keeps the HOME and sees no
// launcher's entry.
func TestPersonsCoverCoversANamedHomeWholeInEveryChild(t *testing.T) {
	f := newCoverFixture(t)
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	namedPersons := filepath.Join(named, accounthome.PersonsDir)
	mine := filepath.Join(namedPersons, "tenant-1", "ana", "profile-homes", "ppf_2")
	for _, dir := range []string{mine, filepath.Join(namedPersons, "tenant-1", "bruno", "profile-homes", "ppf_2"), filepath.Join(named, ".local", "share", "opencode"), f.persons} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	for _, c := range []struct {
		name   string
		policy confine.Policy
		want   []confine.DirIsolate
	}{
		{"a child given nothing there (another person's terminal)", confine.Policy{ReadWrite: []string{folder}},
			[]confine.DirIsolate{{Root: f.persons}, {Root: named}}},
		{"a launcher's session on the profile", confine.Policy{ReadWrite: []string{folder, mine, filepath.Join(mine, ".config")}},
			[]confine.DirIsolate{{Root: f.persons}, {Root: named, Keep: filepath.Join(namedPersons, "tenant-1", "ana", "profile-homes", "ppf_2")}}},
		{"the owner's session in the HOME itself", confine.Policy{ReadWrite: []string{folder, named, filepath.Join(named, ".config")}},
			[]confine.DirIsolate{{Root: f.persons}, {Root: namedPersons}}},
	} {
		got := namedCover(t, f.persons, []string{named}, c.policy)
		slices.SortFunc(c.want, func(a, b confine.DirIsolate) int { return strings.Compare(a.Root, b.Root) })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: cover %+v, want %+v", c.name, got, c.want)
		}
	}
	// A named HOME this host does not have has nothing to hide.
	if got := namedCover(t, f.persons, []string{filepath.Join(named, "missing")}, confine.Policy{}); !slices.Equal(got, []confine.DirIsolate{{Root: f.persons}}) {
		t.Fatalf("a missing named HOME: cover %+v", got)
	}
}

// A HOME NAMED INSIDE ANOTHER NAMED HOME IS NO WAY INTO THE OUTER ONE.
//
// Profile A's HOME is home-a; profile B's, stored by an earlier release, is home-a/home-b. Bruno's
// session on B runs in home-a/home-b/.persons/<tenant>/bruno/…: inside home-a, but in a named
// HOME's persons folder, so it is not home-a's owner. It keeps its own entry and nothing else of
// home-a (the shared database an earlier release left there). Ana's session on A keeps her entry
// of home-a's persons folder and nothing of home-b's.
func TestANamedHomeInsideAnotherIsNoWayIntoTheOuterOne(t *testing.T) {
	f := newCoverFixture(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outer := filepath.Join(base, "opt", "olivares", "home-a")
	inner := filepath.Join(outer, "home-b")
	bruno := filepath.Join(inner, accounthome.PersonsDir, "tenant-1", "bruno", "profile-homes", "ppf_b")
	ana := filepath.Join(outer, accounthome.PersonsDir, "tenant-1", "ana", "profile-homes", "ppf_a")
	legacy := filepath.Join(outer, ".local", "share", "opencode")
	for _, dir := range []string{bruno, ana, legacy, f.persons} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	for _, c := range []struct {
		name   string
		grants []string
		want   []confine.DirIsolate
	}{
		{"inner: Bruno's session on B", []string{folder, bruno, filepath.Join(bruno, ".config")},
			[]confine.DirIsolate{{Root: f.persons}, {Root: outer, Keep: bruno}}},
		{"outer: Ana's session on A", []string{folder, ana, filepath.Join(ana, ".config")},
			[]confine.DirIsolate{{Root: f.persons}, {Root: outer, Keep: ana}}},
	} {
		got := namedCover(t, f.persons, []string{outer, inner}, confine.Policy{ReadWrite: c.grants})
		slices.SortFunc(c.want, func(a, b confine.DirIsolate) int { return strings.Compare(a.Root, b.Root) })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: cover %+v, want %+v (the outer HOME's shared state, or the other HOME's people, in its view)", c.name, got, c.want)
		}
		for _, iso := range got {
			if iso.Keep != "" && pathWithin(legacy, iso.Keep) {
				t.Errorf("%s keeps %s, which holds the outer HOME's shared state", c.name, iso.Keep)
			}
		}
	}
}

// A shared profile whose named HOME lies inside, or holds, another shared profile's named HOME is
// refused when saved, with 422 and the reason; one stored that way is listed for olivares doctor.
func TestANamedHomeInsideAnotherIsRefusedWhenSaved(t *testing.T) {
	f, named := namedProfileFixture(t, providerDriverOpenCode)
	inner := filepath.Join(named, "home-b")
	outer := filepath.Dir(named)
	for _, home := range []string{inner, outer} {
		rel, _ := standardConfigDir(providerDriverOpenCode)
		if err := os.MkdirAll(filepath.Join(home, rel), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{
			Driver: providerDriverOpenCode, DisplayName: "Nested " + filepath.Base(home), ConfigHome: filepath.Join(home, rel), UserHome: home,
			AuthSource: AuthSourceManagedInjection, ProviderRecordRef: f.profile.ProviderRecordRef})
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity || !strings.Contains(re.msg, named) || !strings.Contains(re.msg, "one HOME in another") {
			t.Errorf("a named HOME at %s, beside %s: %v, want 422 naming it", home, named, err)
		}
	}
}

// A named HOME is named to every confined child's cover from the moment the profile is made, and at
// every start (nameStoredPersonsRoots). What an earlier release kept in it for everyone, beside the
// persons folder and the empty configuration directory made with the profile, has no one owner: it
// is not moved, and an administrator is told where it is; nothing is said of a named home that
// holds only what the product made there.
func TestANamedHomeIsCoveredAndItsSharedStateIsNamedToAnAdministrator(t *testing.T) {
	f, named := namedProfileFixture(t, providerDriverOpenCode)
	isHome := func(r *PersonsRoots) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		i := r.index(named)
		return i >= 0 && r.roots[i].home
	}
	if !isHome(f.m.PersonsRoots()) {
		t.Fatalf("the engine does not cover the named home %s whole from the profile's making", named)
	}
	f.launch(t, model.NewID().String())
	var logs bytes.Buffer
	fresh := &Module{log: slog.New(slog.NewTextHandler(&logs, nil)), persons: &PersonsRoots{}, profileHomesRoot: f.m.profileHomesRoot}
	fresh.namePersonsRootOf(f.profile)
	fresh.noteNamedProfileHome(f.tenant, f.profile)
	if !isHome(fresh.persons) {
		t.Fatalf("an engine that starts does not cover the named home %s whole", named)
	}
	if strings.Contains(logs.String(), "still holds") {
		t.Fatalf("a named home that holds only the persons folder and the empty configuration directory was reported: %s", logs.String())
	}
	legacy := filepath.Join(named, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("kept for everyone"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh.noteNamedProfileHome(f.tenant, f.profile)
	if out := logs.String(); !strings.Contains(out, "still holds") || !strings.Contains(out, named) || !strings.Contains(out, "entry=.local") {
		t.Fatalf("the shared state in the named home was not named to an administrator: %q", out)
	}
	if raw, err := os.ReadFile(legacy); err != nil || string(raw) != "kept for everyone" {
		t.Fatalf("the shared state was changed (%q, %v); it has no one owner and stays where it is", raw, err)
	}
}
