// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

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
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The refusals of the wall between people stay where the homes are: a root the mount helper is
// refused on refuses the launches that keep a home there, not the server; the start moves restored
// homes before it names the roots; each refusal is written to the engine's log with the programs
// that hold it; the registry knows a root's directory by its identity; olivares doctor's listing.

// A root the mount helper is refused on (an SELinux policy that lets the engine mount only on the
// persons folder's type, and a named HOME whose persons folder has another): every child starts
// and its run names the folder and the cause; a launch that would keep a home there is refused on
// a server of several people, saying what an administrator does; on a server of one person it is
// used, as before.
func TestARootTheMountHelperIsRefusedOnRefusesOnlyTheLaunchesThatKeepAHomeThere(t *testing.T) {
	saved := probeCover
	probeCover = func(dir string) error {
		// The named HOME is covered whole, its persons folder with it: the helper is refused on both.
		if filepath.Base(dir) == "named-home" || (filepath.Base(dir) == accounthome.PersonsDir && filepath.Base(filepath.Dir(dir)) == "named-home") {
			return errors.New("permission denied (a simulated SELinux denial)")
		}
		return saved(dir)
	}
	t.Cleanup(func() { probeCover = saved })
	w := newPeopleWall(t)
	root := w.named
	state, err := startsTrue(w.given())
	if err != nil {
		t.Fatalf("a server of two people, a child given nothing there: %v", err)
	}
	if !strings.Contains(state.Reason, root) || !strings.Contains(state.Reason, "the mount helper was refused on it") {
		t.Errorf("the child's run reason %q does not name %s and the refused mount helper", state.Reason, root)
	}
	owner := launchHomeOwner(CreateRunParams{Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser})
	homes := ProviderHomeSnapshot{ConfigHome: w.shared.ConfigHome, UserHome: w.shared.UserHome}
	_, err = w.m.sessionHomes(context.Background(), w.tenant, w.shared, homes, owner)
	wantRefused(t, "a launch that keeps a home in a persons folder the mount helper is refused on", err, http.StatusBadGateway,
		root, "the mount helper was refused on it", "restorecon")
	serverOfPeople(t, nil, 1)
	if _, err := w.m.sessionHomes(context.Background(), w.tenant, w.shared, homes, owner); err != nil {
		t.Errorf("a server of one person: %v", err)
	}
}

// The first start after a restore that put the data directory elsewhere moves the homes the store
// names before it names the roots of people's homes from the profiles: no root is named at the
// path the backup was taken from, and that path is not made again.
func TestTheStartMovesRestoredHomesBeforeItNamesTheRoots(t *testing.T) {
	f := newSharedHTTPFixture(t)
	old := f.data
	restored := filepath.Join(filepath.Dir(f.data), "restored-data")
	trees := []RestoredTree{
		{From: filepath.Join(old, "accounts"), To: filepath.Join(restored, "accounts")},
		{From: filepath.Join(old, "profile-homes"), To: filepath.Join(restored, "profile-homes")},
	}
	f.m.persons = &PersonsRoots{}
	done := restoredAt(t, f, restored, trees)
	f.m.startPersonsRoots(context.Background())
	if *done != 1 {
		t.Errorf("the restore's record was said done %d times, want once", *done)
	}
	for _, root := range f.m.persons.paths() {
		if pathWithin(root, old) {
			t.Errorf("the start named %s, a root at the path the backup was taken from", root)
		}
	}
	if _, err := os.Lstat(old); err == nil {
		t.Errorf("the start made %s again", old)
	}
}

// syncBuffer is a log destination the test reads while the engine writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Each refusal of the wall is one line of the engine's log, naming the root, the home or the
// program it refused and the programs that hold it.
func TestEachRefusalOfTheWallIsLoggedWithTheProgramsThatHoldIt(t *testing.T) {
	w := newPersonsWall(t)
	var logged syncBuffer
	w.m.log = slog.New(slog.NewTextHandler(&logged, nil))
	prof := ProviderProfile{Ref: "ppf_2", DisplayName: "Team OpenCode", Driver: providerDriverOpenCode, State: ProfileActive,
		AuthSource: AuthSourceManagedInjection, UserHome: w.named}
	w.m.namePersonsRootOf(prof)
	_, end := w.m.persons.startFor("run run_held")
	defer end()
	if err := os.Rename(w.named, w.named+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.named, 0o700); err != nil {
		t.Fatal(err)
	}
	w.m.namePersonsRootOf(prof)
	ana := filepath.Join(w.named, accounthome.PersonsDir, "tenant-acme", "ana", "profile-homes", "ppf_2")
	if err := w.m.persons.admit(context.Background(), ana); err == nil {
		t.Fatal("a home in a HOME made again while a program runs was used")
	}
	line := logged.String()
	for _, want := range []string{"a home was not used", filepath.Join(w.named, accounthome.PersonsDir), ana, "run run_held"} {
		if !strings.Contains(line, want) {
			t.Errorf("the log %q does not name %q", line, want)
		}
	}
	end()
	// A program whose folder holds a shared profile's HOME, on a server of several people.
	inFolder := filepath.Join(w.folder, "oc-home")
	if err := os.MkdirAll(inFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	w.m.namePersonsRootOf(ProviderProfile{Ref: "ppf_3", DisplayName: "In the folder", Driver: providerDriverOpenCode, State: ProfileActive,
		AuthSource: AuthSourceManagedInjection, UserHome: inFolder})
	spec := w.brunosSession()
	spec.RunRef = "run_refused"
	if _, err := startsTrue(spec); err == nil {
		t.Fatal("a program whose folder holds a shared profile's HOME started on a server of two people")
	}
	line = logged.String()
	for _, want := range []string{"a confined program was not started", "run run_refused", inFolder} {
		if !strings.Contains(line, want) {
			t.Errorf("the log %q does not name %q", line, want)
		}
	}
}

// The registry knows each root's directory by its identity: a root whose directory is renamed
// away and made again, or removed and made again (whatever inode it is given), counts as named
// at that moment, so no home is used in it while a program started before runs; a root whose
// directory did not change holds nobody.
func TestARootWhoseDirectoryIsAnotherOneCountsAsNamedNow(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	serverOfPeople(t, nil, 2)
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		change func(root string) error
	}{
		{"unchanged", func(string) error { return nil }},
		{"renamed away and made again", func(root string) error {
			if err := os.Rename(root, root+".old"); err != nil {
				return err
			}
			return os.Mkdir(root, 0o700)
		}},
		{"removed and made again", func(root string) error {
			if err := os.Remove(root); err != nil {
				return err
			}
			return os.Mkdir(root, 0o700)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := filepath.Join(base, strings.ReplaceAll(c.name, " ", "-"), accounthome.PersonsDir)
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			r := &PersonsRoots{}
			_ = r.name(root, personsEntryDepth, nil)
			_, end := r.start()
			defer end()
			if err := c.change(root); err != nil {
				t.Fatal(err)
			}
			err := r.admit(ctx, filepath.Join(root, "t", "ana", "profile-homes", "p"))
			if c.name == "unchanged" {
				if err != nil {
					t.Errorf("a root whose directory did not change: %v", err)
				}
				return
			}
			wantRefused(t, "a home in a root whose directory is another one", err, http.StatusConflict, root)
			end()
			if err := r.admit(ctx, filepath.Join(root, "t", "ana")); err != nil {
				t.Errorf("once the program started before has ended: %v", err)
			}
		})
	}
}

// olivares doctor's listing: every stored shared profile whose HOME lies inside a registered
// folder, or holds one, with its organization, its HOME and the folder; a retired one and one
// whose HOME is elsewhere (the fixture's shared profile) are not listed.
func TestSharedHomesInFoldersListsEveryStoredProfileInThatState(t *testing.T) {
	w := newPeopleWall(t)
	serverOfPeople(t, nil, 1) // as a server of one person saved them
	ctx := context.Background()
	base := filepath.Dir(w.folder)
	folder := filepath.Join(base, "work")
	inside := filepath.Join(folder, "team-home")
	over := filepath.Join(base, "over")
	overFolder := filepath.Join(over, "nested")
	retiredHome := filepath.Join(folder, "retired-home")
	for _, dir := range []string{inside, over, overFolder, retiredHome} {
		if err := os.MkdirAll(filepath.Join(dir, ".codex"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	registerTestWorkspace(t, w.m, w.tenant, folder)
	registerTestWorkspace(t, w.m, w.tenant, overFolder)
	save := func(home, name string) ProviderProfile {
		prof, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{Driver: "codex", ConfigHome: filepath.Join(home, ".codex"),
			UserHome: home, DisplayName: name, AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey})
		if err != nil {
			t.Fatalf("the profile %s: %v", name, err)
		}
		return prof
	}
	in := save(inside, "Inside")
	holds := save(over, "Holds")
	gone := save(retiredHome, "Retired")
	retired := ProfileRetired
	if _, err := w.m.PatchProfile(ctx, w.tenant, gone.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	found, err := w.m.SharedHomesInFolders(ctx, []model.TenantID{w.tenant}, w.m.Data.View, w.m.Data.View)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range found {
		got = append(got, f.Profile+" "+f.Home+" "+f.Folder)
		if f.Tenant != w.tenant {
			t.Errorf("%s listed for organization %s", f.Profile, f.Tenant)
		}
	}
	want := []string{in.Ref + " " + inside + " " + folder, holds.Ref + " " + over + " " + overFolder}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("listed %q, want %q", got, want)
	}
}

// A runner outside the engine (a fleet node) names the folder it keeps each run's homes in with
// NewPersonsRoots: the folder is made the owner's only, and a child it starts sees there only
// its own run's entry, not another run's.
func TestARunnersFolderOfHomesShowsEachChildOnlyItsOwnEntry(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "runtime-homes")
	roots, err := NewPersonsRoots(1, root)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the folder of homes = %v, %v; want it made, the owner's only", info, err)
	}
	mine, theirs := filepath.Join(root, "run_b", "HOME"), filepath.Join(root, "run_a", "HOME")
	folder := filepath.Join(base, "folder")
	for _, dir := range []string{mine, theirs, folder} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(theirs, "secret.txt"), []byte("run a's"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true, PersonsRoots: roots,
		Confinement: &confine.Policy{ReadWrite: []string{folder, mine}}}
	got := runProbes(t, spec, []isolationProbe{
		{Name: "another run's home (stat)", Kind: "stat", Path: theirs},
		{Name: "another run's entry (stat)", Kind: "stat", Path: filepath.Dir(theirs)},
		{Name: "its own home (list)", Kind: "list", Path: mine},
	})
	for _, name := range []string{"another run's home (stat)", "another run's entry (stat)"} {
		if got[name] != outcomeAbsent {
			t.Errorf("%s = %s, want %s", name, got[name], outcomeAbsent)
		}
	}
	if got["its own home (list)"] != outcomeReached {
		t.Errorf("its own home (list) = %s, want %s", got["its own home (list)"], outcomeReached)
	}
	if _, err := NewPersonsRoots(0, root); err == nil {
		t.Error("a root whose entries lie no directory down was accepted")
	}
	if _, err := NewPersonsRoots(1, "runtime-homes"); err == nil {
		t.Error("a relative root was accepted")
	}
}
