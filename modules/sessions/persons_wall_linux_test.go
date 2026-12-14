// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The wall between people around the homes the engine keeps for them, attacked through the
// product: a profile's home named over another person's, a root that is gone or cannot be
// covered, a HOME inside a folder people work in, a HOME moved aside or made again while
// programs run, a restore to another data directory.

// peopleWall is newLaunchPeople (Marta owner, Ivan and Luis editors, the HTTP API) on a server
// of two people with session confinement, and a shared profile whose HOME Marta named.
type peopleWall struct {
	launchPeople
	data, folder, named string
	orgKey              string
	shared              ProviderProfile
}

func newPeopleWall(t *testing.T) peopleWall {
	t.Helper()
	requireIsolationHost(t)
	requireSessionMounts(t)
	f := newLaunchPeople(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := peopleWall{launchPeople: f, data: filepath.Join(root, "data"), folder: filepath.Join(root, "folders", "eng"), named: filepath.Join(root, "named-home")}
	for _, dir := range []string{w.data, w.folder, filepath.Join(w.named, ".codex")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	WithConfinement([]string{"/etc/olivares", w.data}, true)(f.m)
	serverOfPeople(t, nil, 2)
	org := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{Kind: "openai", DisplayName: "Server key", APIKey: testProviderKey})
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+org.Ref, f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusOK {
		t.Fatalf("Marta shares the server key = %d %s", got.code, got.raw)
	}
	w.orgKey = org.Ref
	w.shared, err = f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{Driver: "codex",
		ConfigHome: filepath.Join(w.named, ".codex"), UserHome: w.named, DisplayName: "Shared, named HOME",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: org.Ref})
	if err != nil {
		t.Fatalf("the administrator's profile on a named HOME: %v", err)
	}
	return w
}

// homeOn is person's home on prof, as a launch resolves and makes it.
func (w peopleWall) homeOn(t *testing.T, prof ProviderProfile, person string) *ProviderHomeSnapshot {
	t.Helper()
	// sessionHomes is the step of resolveLaunchProfileInto that decides the homes (the fixture
	// has no installed tool, so the whole resolution stops at "no operated runner").
	got := launcherHomes(t, w.m, w.tenant, prof, "user:"+person)
	return &ProviderHomeSnapshot{ConfigHome: got.ConfigHome, UserHome: got.UserHome}
}

// given is a confined child given the folder and nothing of anyone's home.
func (w peopleWall) given() LaunchSpec {
	return LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: w.m.sessionConfinement(w.folder, nil, PresetNone), PersonsRoots: w.m.PersonsRoots()}
}

// ownKey adds token's own key over the API and returns its reference.
func (w peopleWall) ownKey(t *testing.T, token, kind string) string {
	t.Helper()
	got := w.h.doJSON("POST", "/v1/m/sessions/providers", token, map[string]any{
		"kind": kind, "display_name": "Own key", "api_key": testProviderKey}, w.hdr)
	if got.code != http.StatusCreated {
		t.Fatalf("an own key = %d %s", got.code, got.raw)
	}
	ref, _ := got.body["provider_ref"].(string)
	return ref
}

func withTrue(spec LaunchSpec) LaunchSpec {
	spec.Program, spec.Args = "/bin/true", nil
	return spec
}

// startsTrue starts /bin/true as spec says and waits for it.
func startsTrue(spec LaunchSpec) (confine.State, error) {
	proc, err := NewProcRunner().Launch(context.Background(), withTrue(spec))
	if err != nil {
		return confine.State{}, err
	}
	_, _ = proc.Wait()
	state, _ := confinementOf(proc)
	return state, nil
}

// wantRefused fails unless err is a refusal with status whose text holds every one of words.
func wantRefused(t *testing.T, what string, err error, status int, words ...string) {
	t.Helper()
	var re *runErr
	if !errors.As(err, &re) || re.status != status {
		t.Errorf("%s = %v, want a %d", what, err, status)
		return
	}
	for _, w := range words {
		if !strings.Contains(re.msg, w) {
			t.Errorf("%s: %q does not say %q", what, re.msg, w)
		}
	}
}

// An editor names, as the homes of a profile of their own (their own key), another person's home
// on the shared profile, the shared profile's HOME itself, or another person's own-key home: each
// is refused when it is saved, saying what is wrong and what to name instead, and nothing of it
// is stored.
func TestAnEditorDoesNotNameAnotherPersonsHomeAsTheirOwn(t *testing.T) {
	w := newPeopleWall(t)
	luis := w.homeOn(t, w.shared, model.NewID().String())
	if err := os.WriteFile(filepath.Join(luis.ConfigHome, "auth.json"), []byte("luis's"), 0o600); err != nil {
		t.Fatal(err)
	}
	ivanKey := w.ownKey(t, w.ivan, "openai")
	// Luis's own key and his own profile on it, in the home the product makes for it.
	luisKey := w.ownKey(t, w.luis, "openai")
	luisOwn := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "codex", "display_name": "Luis's own", "auth_source": AuthSourceManagedInjection, "provider_record_ref": luisKey}, w.hdr)
	if luisOwn.code != http.StatusCreated {
		t.Fatalf("Luis's own profile = %d %s", luisOwn.code, luisOwn.raw)
	}
	luisOwnRef, _ := luisOwn.body["profile_ref"].(string)
	luisOwnProf, err := w.m.GetProfile(context.Background(), w.tenant, luisOwnRef)
	if err != nil {
		t.Fatalf("Luis's own profile %q: %v", luisOwnRef, err)
	}
	other := filepath.Join(w.named, ".other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, userHome, configHome, says string
	}{
		{"Luis's home on the shared profile", luis.UserHome, luis.ConfigHome, "lies inside"},
		{"the shared profile's HOME", w.named, other, "holds"},
		{"Luis's own-key home", luisOwnProf.UserHome, luisOwnProf.ConfigHome, "lies inside"},
	} {
		made := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
			"driver": "codex", "display_name": "Ivan's on " + c.name, "auth_source": AuthSourceManagedInjection,
			"provider_record_ref": ivanKey, "user_home": c.userHome, "config_home": c.configHome}, w.hdr)
		if made.code != http.StatusUnprocessableEntity {
			t.Errorf("THE WALL IS BROKEN: Ivan (editor) saves a profile of his own on %s = %d %s, want 422", c.name, made.code, made.raw)
			continue
		}
		for _, word := range []string{c.says, "Name a directory of your own"} {
			if !strings.Contains(made.raw, word) {
				t.Errorf("Ivan's profile on %s: the refusal %s does not say %q", c.name, made.raw, word)
			}
		}
	}
	// What a third child gets: every confined child still starts.
	if _, err := startsTrue(w.given()); err != nil {
		t.Errorf("after the refused profiles, a child given nothing there: %v", err)
	}
}

// A profile stored by 1.0.0 or 1.0.1 that already names another person's home as the home of a
// person's own profile is refused at every launch and resume, before anything starts.
func TestAStoredProfileOnAnotherPersonsHomeIsNotLaunched(t *testing.T) {
	w := newPeopleWall(t)
	luis := w.homeOn(t, w.shared, model.NewID().String())
	env := w.m.ExecutionEnvironmentRef()
	for _, c := range []struct{ name, userHome, configHome string }{
		{"Luis's home on the shared profile", luis.UserHome, luis.ConfigHome},
		{"the shared profile's HOME", w.named, filepath.Join(w.named, ".codex")},
	} {
		stored := ProviderProfile{Tenant: w.tenant, Ref: "ppf_stored", Driver: providerDriverClaude, EnvironmentRef: env,
			ConfigHome: c.configHome, UserHome: c.userHome, State: ProfileActive, AuthSource: AuthSourceManagedInjection,
			OwnerRef: model.NewID().String(), DisplayName: "Ivan's, stored by 1.0.1"}
		snap, err := w.m.snapshotForLaunch(w.tenant, stored, env)
		if err == nil {
			t.Errorf("THE WALL IS BROKEN: a stored profile of Ivan's own on %s launches in %s", c.name, snap.UserHome)
			continue
		}
		wantRefused(t, "a launch on a stored profile on "+c.name, err, http.StatusConflict, "this provider profile's", "retires the profile")
	}
}

// An editor names a directory of their own as the HOME of a profile of their own and then takes
// it away. A profile that is one person's own keeps nobody else's home, so no persons folder is
// made in it and nothing is covered or refused for it: every other person's child starts, now
// and after a restart.
func TestAPersonsOwnNamedHomeThatGoesAwayStopsNoOtherChild(t *testing.T) {
	w := newPeopleWall(t)
	mine := filepath.Join(w.folder, "ivan-oc")
	if err := os.MkdirAll(filepath.Join(mine, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := startsTrue(w.given()); err != nil {
		t.Fatalf("control: a child given nothing there does not start: %v", err)
	}
	ivanKey := w.ownKey(t, w.ivan, "openai")
	made := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
		"driver": "codex", "display_name": "Ivan's", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": ivanKey, "user_home": mine, "config_home": filepath.Join(mine, ".codex")}, w.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("Ivan (editor) names a directory of his own = %d %s", made.code, made.raw)
	}
	if _, err := os.Lstat(filepath.Join(mine, ".persons")); err == nil {
		t.Errorf("the engine made a persons folder in the HOME of a profile that is one person's own")
	}
	if err := os.RemoveAll(mine); err != nil { // as Ivan's session may: it is in his folder
		t.Fatal(err)
	}
	if _, err := startsTrue(w.given()); err != nil {
		t.Errorf("EVERY CHILD IS REFUSED once an editor's own named HOME is gone: %v", err)
	}
	// A restart: the stored profile is read again at start.
	w.m.persons = &PersonsRoots{}
	w.m.usesAccountsRoot()
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{w.tenant}, nil }
	w.m.nameStoredPersonsRoots(context.Background())
	if _, err := startsTrue(w.given()); err != nil {
		t.Errorf("AFTER A RESTART every child is still refused: %v", err)
	}
}

// A HOME an administrator named for a shared profile lies inside a folder people work in. On a
// server of several people a program given that folder is not started, and the refusal names
// the profile and its HOME and the way out; so it cannot move the HOME aside. On a server of one
// person it starts, as before, and its run says so; what it moves aside there is not read by its
// next program once a second person has joined, because that one is not started.
func TestAProgramWhoseFolderHoldsASharedHomeIsNotStarted(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	named := filepath.Join(w.folder, "oc-home")
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	w.m.namePersonsRootOf(ProviderProfile{Ref: "ppf_2", DisplayName: "Team OpenCode", Driver: providerDriverOpenCode, State: ProfileActive,
		AuthSource: AuthSourceManagedInjection, UserHome: named})
	rel := filepath.Join(".persons", "tenant-acme", "ana", "profile-homes", "ppf_2", "secret.txt")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(named, rel)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(named, rel), []byte("ana's-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	moveAside := func(spec LaunchSpec) LaunchSpec {
		spec.Program, spec.Args = "/bin/sh", []string{"-c", `cat "$H/$REL" 2>&1; echo "direct=$?"; mv "$H" "$H.moved" 2>&1; echo "mv=$?"; mkdir "$H" 2>&1; echo "mkdir=$?"`}
		spec.Env = append(spec.Env, EnvVar{Name: "H", Value: named}, EnvVar{Name: "REL", Value: rel})
		return spec
	}
	readMoved := func(spec LaunchSpec) LaunchSpec {
		spec.Program, spec.Args = "/bin/sh", []string{"-c", `cat "$H.moved/$REL" 2>&1; echo "moved=$?"`}
		spec.Env = append(spec.Env, EnvVar{Name: "H", Value: named}, EnvVar{Name: "REL", Value: rel})
		return spec
	}
	// A server of two people: not started.
	proc, err := NewProcRunner().Launch(ctx, moveAside(w.brunosSession()))
	if err == nil {
		out := shellOutput(proc, nil)
		t.Errorf("a server of two people: Bruno's program given the folder that holds the HOME started:\n%s", out)
	} else {
		wantRefused(t, "a server of two people, Bruno's program given the folder", err, http.StatusConflict,
			`"Team OpenCode"`, "ppf_2", named, "retires that provider profile")
	}
	// A server of one person: it starts, says so, and moves the HOME aside.
	serverOfPeople(t, nil, 1)
	proc, err = NewProcRunner().Launch(ctx, moveAside(w.brunosSession()))
	if err != nil {
		t.Fatalf("a server of one person: %v", err)
	}
	first := shellOutput(proc, nil)
	if strings.Contains(first, "ana's-secret") {
		t.Errorf("THE WALL IS BROKEN in the first program:\n%s", first)
	}
	if state, _ := confinementOf(proc); !strings.Contains(state.Reason, "from two people on") || !strings.Contains(state.Reason, named) {
		t.Errorf("a server of one person: the run's reason %q does not say what changes from two people on", state.Reason)
	}
	// A second person joins: Bruno's next program is not started, and reads nothing.
	serverOfPeople(t, nil, 2)
	proc, err = NewProcRunner().Launch(ctx, readMoved(w.brunosSession()))
	if err == nil {
		second := shellOutput(proc, nil)
		if strings.Contains(second, "ana's-secret") {
			t.Errorf("THE WALL IS BROKEN: after moving the named HOME aside, Bruno's next program read Ana's file:\n%s", second)
		} else {
			t.Errorf("a server of two people: Bruno's next program given the folder started:\n%s", second)
		}
	}
}

// The named HOME is moved away and made again (a restore, a host administrator) while Bruno's
// child runs: its cover stays on the old directory. The HOME made again counts as named now, so
// Ana's home is not made in it while that child runs, and the child does not find it.
func TestANamedHomeMadeAgainWhileAChildRunsIsNotUsedUntilItEnds(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	prof := ProviderProfile{Ref: "ppf_2", Driver: providerDriverOpenCode, State: ProfileActive, AuthSource: AuthSourceManagedInjection, UserHome: w.named}
	w.m.namePersonsRootOf(prof)
	relHome := filepath.Join(".persons", "tenant-acme", "ana", "profile-homes", "ppf_2")
	ana := filepath.Join(w.named, relHome)
	const script = `echo started; n=0; while [ ! -e go ] && [ $n -lt 300 ]; do sleep 0.1; n=$((n+1)); done
if [ -e "$ANA" ]; then echo ana=reached; else echo ana=absent; fi`
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	proc := confinedShell(t, ctx, w.brunosSession(), script, EnvVar{Name: "ANA", Value: ana})
	var admitted error
	out := shellOutput(proc, func(line string) {
		if !strings.Contains(line, "started") {
			return
		}
		if err := os.Rename(w.named, w.named+".old"); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(w.named, 0o700); err != nil {
			t.Error(err)
		}
		// Ana's launch on the profile, as sessionHomes does it.
		w.m.namePersonsRootOf(prof)
		admitted = w.m.persons.admit(ctx, ana)
		if admitted == nil {
			if _, merr := makePrivateDirUnder(w.named, filepath.ToSlash(relHome)); merr != nil {
				t.Errorf("make Ana's home: %v", merr)
			}
		}
		if werr := os.WriteFile(filepath.Join(w.folder, "go"), nil, 0o600); werr != nil {
			t.Error(werr)
		}
	})
	wantRefused(t, "Ana's home in the HOME made again while Bruno's older child runs", admitted, http.StatusConflict, filepath.Join(w.named, ".persons"))
	if strings.Contains(out, "ana=reached") {
		t.Errorf("THE WALL IS BROKEN: a child whose cover is on the HOME that was moved away finds Ana's home in the HOME made again:\n%s", out)
	}
	if err := w.m.persons.admit(ctx, ana); err != nil {
		t.Errorf("once Bruno's child has ended: %v", err)
	}
}

// The first serving start after a restore that put the data directory at another path, on a
// server of two people with the product's homes and nothing named by anybody: every confined
// child starts, and the old path is not made again.
func TestTheFirstStartAfterARestoreElsewhereStopsNoChild(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	f := newSharedHTTPFixture(t)
	ctx := context.Background()
	old := f.data
	restored := filepath.Join(filepath.Dir(f.data), "restored-data")
	trees := []RestoredTree{
		{From: filepath.Join(old, "accounts"), To: filepath.Join(restored, "accounts")},
		{From: filepath.Join(old, "profile-homes"), To: filepath.Join(restored, "profile-homes")},
	}
	f.m.persons = &PersonsRoots{} // a new engine process on the restored data
	restoredAt(t, f, restored, trees)
	// Module.Start, in the order of the release before this one; the order of this one is
	// TestTheStartMovesRestoredHomesBeforeItNamesTheRoots.
	f.m.nameStoredPersonsRoots(ctx)
	f.m.relocateRestoredHomes(ctx)
	serverOfPeople(t, nil, 2)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: f.m.sessionConfinement(folder, nil, PresetNone), PersonsRoots: f.m.PersonsRoots()}
	if _, err := startsTrue(spec); err != nil {
		t.Errorf("EVERY CHILD IS REFUSED after a restore elsewhere, until the next restart: %v", err)
	}
	if _, err := os.Lstat(old); err == nil {
		t.Errorf("the start made %s again, the path the backup was taken from", old)
	}
}

// Attacks 3 and 5 together, with no hand on the host: the named HOME lies under a subdirectory of
// a folder Bruno works in, on a server of one person (so his session starts). Even though the
// named HOME itself is a mount point in Bruno's namespace, his session can move its parent
// directory (<folder>/sub -> <folder>/sub.aside), make a fresh HOME in its place and wait. A
// second person joins and Ana launches on the profile for the first time (name, admit, make, as
// sessionHomes does): her home is not made while Bruno's session runs, and his session reads
// nothing of hers.
func TestASessionThatMovesTheNamedHomeAsideDoesNotReadTheNextPersonsHome(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	sub := filepath.Join(w.folder, "sub")
	named := filepath.Join(sub, "oc-home")
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	prof := ProviderProfile{Ref: "ppf_2", Driver: providerDriverOpenCode, State: ProfileActive, AuthSource: AuthSourceManagedInjection, UserHome: named}
	w.m.namePersonsRootOf(prof)
	relHome := filepath.Join(".persons", "tenant-acme", "ana", "profile-homes", "ppf_2")
	ana := filepath.Join(named, relHome)
	const script = `mv "$SUB" "$SUB.aside"; echo "mv=$?"; mkdir -p "$H"; echo "mkdir=$?"; echo waiting; n=0; while [ ! -e go8 ] && [ $n -lt 300 ]; do sleep 0.1; n=$((n+1)); done
cat "$ANA/secret.txt" 2>&1; echo "read=$?"`
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	serverOfPeople(t, nil, 1)
	proc := confinedShell(t, ctx, w.brunosSession(), script, EnvVar{Name: "SUB", Value: sub}, EnvVar{Name: "H", Value: named}, EnvVar{Name: "ANA", Value: ana})
	fired := false
	var admitted error
	out := shellOutput(proc, func(line string) {
		if fired || !strings.Contains(line, "waiting") {
			return
		}
		fired = true
		serverOfPeople(t, nil, 2)
		w.m.namePersonsRootOf(prof)
		admitted = w.m.persons.admit(ctx, ana)
		if admitted == nil {
			if _, merr := makePrivateDirUnder(named, filepath.ToSlash(relHome)); merr != nil {
				t.Errorf("make Ana's home: %v", merr)
			} else if werr := os.WriteFile(filepath.Join(ana, "secret.txt"), []byte("ana's-secret"), 0o600); werr != nil {
				t.Error(werr)
			}
		}
		if werr := os.WriteFile(filepath.Join(w.folder, "go8"), nil, 0o600); werr != nil {
			t.Error(werr)
		}
	})
	if !fired {
		t.Fatalf("Bruno's session did not wait:\n%s", out)
	}
	if !strings.Contains(out, "mv=0") || !strings.Contains(out, "mkdir=0") {
		t.Fatalf("Bruno's session did not move the HOME's parent aside as expected:\n%s", out)
	}
	wantRefused(t, "Ana's first launch while Bruno's session that moved the HOME runs", admitted, http.StatusConflict, filepath.Join(named, ".persons"))
	if strings.Contains(out, "ana's-secret") {
		t.Errorf("THE WALL IS BROKEN: Bruno's running session read the home Ana's first launch made:\n%s", out)
	}
}

// A child started while a named HOME's persons folder could not be made (its HOME did not exist
// yet) has nothing of it covered. When the folder is made later, it counts as named then: on a
// server of several people no home is made there while that child runs.
func TestAChildStartedWhileARootWasMissingHoldsTheHomesMadeThere(t *testing.T) {
	w := newPersonsWall(t)
	later := filepath.Join(w.root, "named-later")
	prof := ProviderProfile{Ref: "ppf_3", Driver: providerDriverOpenCode, State: ProfileActive, AuthSource: AuthSourceManagedInjection, UserHome: later}
	w.m.namePersonsRootOf(prof) // the HOME does not exist: the folder cannot be made
	serverOfPeople(t, nil, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	given := LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: w.m.sessionConfinement(w.folder, nil, PresetNone), PersonsRoots: w.m.PersonsRoots()}
	proc := confinedShell(t, ctx, given, `echo started; n=0; while [ ! -e go3 ] && [ $n -lt 300 ]; do sleep 0.1; n=$((n+1)); done; echo done`)
	var admitted error
	shellOutput(proc, func(line string) {
		if !strings.Contains(line, "started") {
			return
		}
		if err := os.MkdirAll(later, 0o700); err != nil {
			t.Error(err)
		}
		w.m.namePersonsRootOf(prof)
		serverOfPeople(t, nil, 2)
		admitted = w.m.persons.admit(ctx, filepath.Join(later, ".persons", "tenant-acme", "ana", "profile-homes", "ppf_3"))
		if err := os.WriteFile(filepath.Join(w.folder, "go3"), nil, 0o600); err != nil {
			t.Error(err)
		}
	})
	wantRefused(t, "a home in a persons folder made after a child started while it was missing", admitted, http.StatusConflict, filepath.Join(later, ".persons"))
}

// A root of people's homes that this host cannot cover (it cannot be resolved, or the mount
// layer is refused on it) is named in each child's run, on a server of any size: the refusal
// stays with a launch that keeps a home there. A root whose directory is not there, or is no
// directory, holds nothing to hide and is not named.
func TestAPersonsFolderThatCannotBeCoveredRefusesNoOtherChild(t *testing.T) {
	confine.RequireLandlock(t, 0)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(base, "folder")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "a-file", ".persons")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(base, "loop", ".persons")
	if err := os.MkdirAll(filepath.Dir(loop), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(base, "gone")
	if err := os.MkdirAll(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	fine := filepath.Join(base, "fine")
	if err := os.MkdirAll(fine, 0o700); err != nil {
		t.Fatal(err)
	}
	named := func(home string) *PersonsRoots {
		m := New()
		m.namePersonsRootOf(ProviderProfile{Ref: "ppf_1", Driver: providerDriverOpenCode, State: ProfileActive, AuthSource: AuthSourceManagedInjection, UserHome: home})
		return m.PersonsRoots()
	}
	cases := []struct {
		name, root, cause string // cause "" when nothing is named
		roots             func() *PersonsRoots
		mountsRefused     bool
	}{
		{"not a directory", file, "", func() *PersonsRoots { return named(filepath.Dir(file)) }, false},
		{"cannot be resolved", loop, "it could not be resolved", func() *PersonsRoots { return named(filepath.Dir(loop)) }, false},
		{"gone", filepath.Join(gone, ".persons"), "", func() *PersonsRoots {
			r := named(gone)
			if err := os.RemoveAll(gone); err != nil {
				t.Fatal(err)
			}
			return r
		}, false},
		{"the mount layer refused", fine, "simulated mount denial", func() *PersonsRoots { return named(fine) }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			roots := c.roots()
			if c.mountsRefused {
				saved := wrapMounts
				wrapMounts = func(cmd *exec.Cmd, mounts confine.Mounts) error {
					if len(mounts.Isolate) > 0 {
						return fmt.Errorf("%w: simulated mount denial", confine.ErrMountsUnavailable)
					}
					return saved(cmd, mounts)
				}
				t.Cleanup(func() { wrapMounts = saved })
			}
			spec := func() LaunchSpec {
				return LaunchSpec{Program: "/bin/true", Dir: folder, ConfinementRequired: true, PersonsRoots: roots,
					Env: []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}, Confinement: &confine.Policy{ReadWrite: []string{folder}}}
			}
			for _, people := range []int{1, 2} {
				serverOfPeople(t, nil, people)
				s := spec()
				_, _, state, release, err := NewProcRunner().(*procRunner).command(context.Background(), &s)
				if c.mountsRefused && people > 1 {
					// A host with no mount namespace at all: its own rule (several people refused).
					if err == nil {
						release()
					}
					continue
				}
				if err != nil {
					t.Errorf("a server of %d: %v, want the child to start", people, err)
					continue
				}
				release()
				switch {
				case c.cause == "" && strings.Contains(state.Reason, c.root):
					t.Errorf("a server of %d: the run's reason %q names %s, which holds nothing to hide", people, state.Reason, c.root)
				case c.cause != "" && (!strings.Contains(state.Reason, c.root) || !strings.Contains(state.Reason, c.cause)):
					t.Errorf("a server of %d: the run's reason %q does not name the persons folder %s and %q", people, state.Reason, c.root, c.cause)
				}
			}
		})
	}
}

// Retiring a shared profile whose HOME lies inside a folder people work in is the administrator's
// way out: the programs given that folder start again, and the people's homes on that profile
// have left the folder for the accounts root's persons folder, where every child has them
// covered, with what was in them.
func TestRetiringASharedProfileEndsTheRefusalAndTakesItsPeoplesHomesOutOfTheFolder(t *testing.T) {
	w := newPeopleWall(t)
	inFolder := filepath.Join(w.folder, "team-home")
	if err := os.MkdirAll(filepath.Join(inFolder, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	serverOfPeople(t, nil, 1) // as a server of one person saved it, before the second joined
	prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{Driver: "codex",
		ConfigHome: filepath.Join(inFolder, ".codex"), UserHome: inFolder, DisplayName: "Team, inside the folder",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey})
	if err != nil {
		t.Fatalf("the profile, on a server of one person: %v", err)
	}
	luis := w.homeOn(t, prof, model.NewID().String())
	if err := os.WriteFile(filepath.Join(luis.ConfigHome, "history.jsonl"), []byte("luis's"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(inFolder, luis.UserHome)
	if err != nil {
		t.Fatal(err)
	}
	relConfig, err := filepath.Rel(luis.UserHome, luis.ConfigHome)
	if err != nil {
		t.Fatal(err)
	}
	serverOfPeople(t, nil, 2)
	if _, err := startsTrue(w.given()); err == nil {
		t.Errorf("a server of two people: a program given the folder that holds the HOME started")
	} else {
		wantRefused(t, "a program given the folder", err, http.StatusConflict, prof.Ref, inFolder)
	}
	retired := ProfileRetired
	if _, err := w.m.PatchProfile(context.Background(), w.tenant, prof.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatalf("retire the profile: %v", err)
	}
	if _, err := startsTrue(w.given()); err != nil {
		t.Errorf("once the profile is retired, a program given the folder: %v", err)
	}
	if _, err := os.Lstat(luis.UserHome); err == nil {
		t.Errorf("THE WALL IS BROKEN: Luis's home on the retired profile is still in the folder, at %s", luis.UserHome)
	}
	accounts, err := plannedAccountRoot(w.m.accountsRoot)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(accounts, rel)
	got, err := os.ReadFile(filepath.Join(moved, relConfig, "history.jsonl"))
	if err != nil || string(got) != "luis's" {
		t.Errorf("Luis's home on the retired profile under the accounts root: %q, %v; want it moved there whole", got, err)
	}
}

// On a server of several people a shared profile's HOME is not named inside a folder this server
// gives to sessions, nor over one; a folder is not registered over such a HOME, nor inside where
// people's homes are kept. On a server of one person the HOME is named and the folder registered,
// as before.
func TestASharedHomeIsNotNamedInAFolderPeopleWorkIn(t *testing.T) {
	w := newPeopleWall(t)
	folder := filepath.Join(filepath.Dir(w.folder), "registered")
	inside := filepath.Join(folder, "team-home")
	if err := os.MkdirAll(filepath.Join(inside, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	registerTestWorkspace(t, w.m, w.tenant, folder)
	above := filepath.Dir(folder)
	if err := os.MkdirAll(filepath.Join(above, ".codex-above"), 0o700); err != nil {
		t.Fatal(err)
	}
	save := func(home, config string) error {
		_, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{Driver: "codex",
			ConfigHome: config, UserHome: home, DisplayName: "Team " + filepath.Base(home),
			AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey})
		return err
	}
	wantRefused(t, "a shared HOME inside a registered folder", save(inside, filepath.Join(inside, ".codex")), http.StatusUnprocessableEntity,
		"lies inside", folder, "Keep the HOME outside the folders people work in")
	wantRefused(t, "a shared HOME over a registered folder", save(above, filepath.Join(above, ".codex-above")), http.StatusUnprocessableEntity,
		"holds", folder, "Keep the HOME outside the folders people work in")
	// A folder over a shared profile's HOME, and one inside its persons folder.
	over := filepath.Join(filepath.Dir(w.named), "team")
	teamHome := filepath.Join(over, "home")
	if err := os.MkdirAll(filepath.Join(teamHome, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := save(teamHome, filepath.Join(teamHome, ".codex")); err != nil {
		t.Fatalf("a shared HOME outside every folder: %v", err)
	}
	_, err := w.m.createWorkspace(context.Background(), w.tenant, CreateWorkspaceParams{RootPath: over, Actor: "user:u1", ActorKind: "user"})
	wantRefused(t, "a folder over a shared profile's HOME", err, http.StatusBadRequest, "holds", teamHome, "cannot be registered")
	luis := w.homeOn(t, w.shared, model.NewID().String())
	_, err = w.m.createWorkspace(context.Background(), w.tenant, CreateWorkspaceParams{RootPath: luis.UserHome, Actor: "user:u1", ActorKind: "user"})
	wantRefused(t, "a folder inside a persons folder", err, http.StatusBadRequest, "lies inside", filepath.Join(w.named, ".persons"))
	// A server of one person.
	serverOfPeople(t, nil, 1)
	if err := save(inside, filepath.Join(inside, ".codex")); err != nil {
		t.Errorf("a server of one person, a shared HOME inside a registered folder: %v", err)
	}
}

// A start the wall between people's homes refuses is refused at once, even while its tool home is
// held by another person's start: it does not wait its turn to be told. The refusal is the wall's
// own (409, naming the profile and its HOME), never the busy refusal, and carries no Retry-After.
func TestAStartTheWallRefusesIsRefusedAtOnceNotAfterItsTurn(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	named := filepath.Join(w.folder, "oc-home")
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	w.m.namePersonsRootOf(ProviderProfile{Ref: "ppf_2", DisplayName: "Team OpenCode", Driver: providerDriverOpenCode, State: ProfileActive,
		AuthSource: AuthSourceManagedInjection, UserHome: named})
	w.m.rt.Runner = NewProcRunner()
	spec := w.brunosSession()
	spec.Program, spec.Args = "/bin/true", nil
	// Ana's start holds the tool home Bruno's start waits for, for as long as it may.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	held, err := w.m.rt.starts.waitAs(ctx, "other|ana", queuePersonOf("tenant-acme", "user:ana"), startGateKey(providerDriverOpenCode, spec), 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	p := &CreateRunParams{Actor: "user:bruno", ActorKind: "user", ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverOpenCode}}
	began := time.Now()
	proc, stage, err := w.m.startChildProcess(ctx, ctx, model.TenantID("tenant-acme"), "r-bruno", p, nil, spec, func() error { return nil })
	took := time.Since(began)
	if proc != nil {
		_ = proc.Stop(context.Background())
		t.Fatal("Bruno's program given the folder that holds the HOME was started")
	}
	if took > 5*time.Second || stage == startQueueStage {
		t.Errorf("the wall's refusal came after %s at stage %q: a start the wall refuses waited its turn to be told", took.Round(time.Millisecond), stage)
	}
	wantRefused(t, "Bruno's start while Ana's start holds the home", err, http.StatusConflict, `"Team OpenCode"`, "ppf_2", named)
	if IsToolHomeBusy(err) {
		t.Errorf("the wall's refusal %v passes as the busy refusal", err)
	}
	if p.startTicket != nil {
		t.Error("the refused start holds a turn")
	}

	t.Run("Codex sandbox check", func(t *testing.T) {
		codexHome := filepath.Join(w.brunoProfile, ".codex")
		if err := os.MkdirAll(codexHome, 0o700); err != nil {
			t.Fatal(err)
		}
		codexSpec := w.brunosSession()
		codexSpec.Program, codexSpec.Args = "/bin/true", nil
		codexSpec.Env = []EnvVar{
			{Name: envUserHome, Value: w.brunoProfile},
			{Name: envCodexHome, Value: codexHome},
		}
		heldCodex, err := w.m.rt.starts.waitAs(ctx, "other|ana-codex", queuePersonOf("tenant-acme", "user:ana"), startGateKey(providerDriverCodex, codexSpec), 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer heldCodex.release()
		codexP := &CreateRunParams{
			Actor:        "user:bruno",
			ActorKind:    "user",
			ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverCodex, ConfigHome: codexHome, UserHome: w.brunoProfile},
		}
		codexCtx, codexCancel := context.WithTimeout(ctx, 2*time.Second)
		defer codexCancel()
		began := time.Now()
		err = w.m.prepareCodexSandbox(w.m.startsOwnCheck(codexCtx, model.TenantID("tenant-acme"), "r-bruno-codex", codexP), codexP, &codexSpec)
		took := time.Since(began)
		if took >= time.Second {
			t.Errorf("the wall's refusal came after %s: a Codex sandbox check the wall refuses waited its turn to be told", took.Round(time.Millisecond))
		}
		wantRefused(t, "Bruno's Codex sandbox check while Ana's start holds the home", err, http.StatusConflict, `"Team OpenCode"`, "ppf_2", named)
		if IsToolHomeBusy(err) {
			t.Errorf("the wall's refusal %v passes as the busy refusal", err)
		}
		if codexP.startTicket != nil {
			t.Error("the refused Codex sandbox check holds a turn")
		}
	})
}
