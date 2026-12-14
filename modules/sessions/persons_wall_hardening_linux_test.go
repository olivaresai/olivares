// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func wallMkdir(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func wallWaitFor(t *testing.T, path string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not appear", path)
}

func wallSessionHomes(w peopleWall, prof ProviderProfile, person string) (ProviderHomeSnapshot, error) {
	owner := launchHomeOwner(CreateRunParams{Actor: "user:" + person, ActorKind: model.ActorUser})
	return w.m.sessionHomes(context.Background(), w.tenant, prof, ProviderHomeSnapshot{ConfigHome: prof.ConfigHome, UserHome: prof.UserHome}, owner)
}

// An editor cannot name, hold, or nest inside another person's own named HOME, across drivers
// and without disclosing the other person's path. The owner keeps creating profiles on their own
// named HOME.
func TestAnEditorDoesNotNameAnotherPersonsOwnNamedHome(t *testing.T) {
	w := newPeopleWall(t)
	root := filepath.Dir(w.named)
	luisHome := filepath.Join(root, "own", "luis")
	wallMkdir(t,
		filepath.Join(luisHome, ".codex"),
		filepath.Join(luisHome, ".claude"),
		filepath.Join(luisHome, ".ivan"),
		filepath.Join(luisHome, ".codex", "deeper", ".codex"),
		filepath.Join(root, "own", ".ivan"),
	)
	post := func(token, driver, key, name, userHome, configHome string) resp {
		return w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", token, map[string]any{
			"driver": driver, "display_name": name, "auth_source": AuthSourceManagedInjection,
			"provider_record_ref": key, "user_home": userHome, "config_home": configHome}, w.hdr)
	}
	luisOpenAI := w.ownKey(t, w.luis, "openai")
	luisAnthropic := w.ownKey(t, w.luis, "anthropic")
	made := post(w.luis, "codex", luisOpenAI, "Luis's own, named", luisHome, filepath.Join(luisHome, ".codex"))
	if made.code != http.StatusCreated {
		t.Fatalf("Luis names a home of his own = %d %s", made.code, made.raw)
	}
	// Luis himself may add a second profile on his own named HOME.
	luisSecond := post(w.luis, "claude", luisAnthropic, "Luis's own Claude", luisHome, filepath.Join(luisHome, ".claude"))
	if luisSecond.code != http.StatusCreated {
		t.Fatalf("Luis adds a second profile on his own HOME = %d %s", luisSecond.code, luisSecond.raw)
	}
	secret := filepath.Join(luisHome, ".codex", "auth.json")
	if err := os.WriteFile(secret, []byte("luis's"), 0o600); err != nil {
		t.Fatal(err)
	}

	ivanOpenAI := w.ownKey(t, w.ivan, "openai")
	ivanAnthropic := w.ownKey(t, w.ivan, "anthropic")
	for _, c := range []struct {
		name, driver, key, userHome, configHome string
		mustHide                                string
	}{
		{"same HOME, another config_home", "codex", ivanOpenAI, luisHome, filepath.Join(luisHome, ".ivan"), ""},
		{"same HOME, another driver", "claude", ivanAnthropic, luisHome, filepath.Join(luisHome, ".ivan"), ""},
		{"nested inside Luis's config_home", "codex", ivanOpenAI, filepath.Join(luisHome, ".codex", "deeper"), filepath.Join(luisHome, ".codex", "deeper", ".codex"), ""},
		{"parent holding Luis's HOME", "codex", ivanOpenAI, filepath.Join(root, "own"), filepath.Join(root, "own", ".ivan"), "luis"},
	} {
		got := post(w.ivan, c.driver, c.key, "Ivan on "+c.name, c.userHome, c.configHome)
		if got.code != http.StatusUnprocessableEntity {
			t.Errorf("Ivan names %s = %d %s, want 422", c.name, got.code, got.raw)
			continue
		}
		if c.mustHide != "" && strings.Contains(strings.ToLower(got.raw), c.mustHide) {
			t.Errorf("Ivan names %s: refusal %q disclosed another person's path segment %q", c.name, got.raw, c.mustHide)
		}
	}
}

// A stored profile overlapping another person's own named HOME (same tenant or cross-tenant) is
// refused at launch with 409, reported by doctor, and registering a folder over or inside another
// person's own named HOME is refused without disclosing the other person's path.
func TestAStoredProfileOnAnotherPersonsOwnNamedHomeIsRefusedAndReported(t *testing.T) {
	w := newPeopleWall(t)
	root := filepath.Dir(w.named)
	luisHome := filepath.Join(root, "own", "luis")
	ivanOwn := filepath.Join(root, "own-ivan")
	wallMkdir(t,
		filepath.Join(luisHome, ".claude"),
		filepath.Join(luisHome, ".claude", "sub"),
		filepath.Join(ivanOwn, ".claude"),
	)
	post := func(token, driver, key, name, userHome, configHome string) resp {
		return w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", token, map[string]any{
			"driver": driver, "display_name": name, "auth_source": AuthSourceManagedInjection,
			"provider_record_ref": key, "user_home": userHome, "config_home": configHome}, w.hdr)
	}
	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisMade := post(w.luis, "claude", luisKey, "Luis's own", luisHome, filepath.Join(luisHome, ".claude"))
	if luisMade.code != http.StatusCreated {
		t.Fatalf("Luis's profile = %d %s", luisMade.code, luisMade.raw)
	}
	ivanKey := w.ownKey(t, w.ivan, "anthropic")
	ivanMade := post(w.ivan, "claude", ivanKey, "Ivan's own", ivanOwn, filepath.Join(ivanOwn, ".claude"))
	if ivanMade.code != http.StatusCreated {
		t.Fatalf("Ivan's profile = %d %s", ivanMade.code, ivanMade.raw)
	}
	ivanRef, _ := ivanMade.body["profile_ref"].(string)

	// Registering a folder at, above, or inside Luis's own named HOME is refused without disclosing Luis's path.
	for _, folderPath := range []string{filepath.Join(root, "own"), luisHome, filepath.Join(luisHome, ".claude", "sub")} {
		_, err := w.m.createWorkspace(context.Background(), w.tenant, CreateWorkspaceParams{
			RootPath: folderPath, Actor: "user:ivan", ActorKind: "user",
		})
		wantRefused(t, "folder registration at "+folderPath, err, http.StatusBadRequest, "cannot be registered")
		if folderPath == filepath.Join(root, "own") && err != nil && strings.Contains(strings.ToLower(err.Error()), "luis") {
			t.Errorf("folder registration refusal %q disclosed Luis's path", err.Error())
		}
	}

	// Simulate a profile stored before the guard: mutate Ivan's stored user_home to hold Luis's HOME.
	ctx := context.Background()
	if err := w.m.Data.Mutate(ctx, w.tenant, func(sc store.Scope) error {
		rec, err := findProfileRec(ctx, sc, ivanRef)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec[colPPUserHome] = filepath.Join(root, "own")
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := w.m.GetProfile(ctx, w.tenant, ivanRef)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.m.snapshotForLaunch(w.tenant, stored, stored.EnvironmentRef)
	wantRefused(t, "launch on stored overlapping profile", err, http.StatusConflict, "retires the profile")
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "luis") {
		t.Errorf("launch refusal %q disclosed Luis's path", err.Error())
	}

	// Doctor reports the overlap.
	found, err := StoredHomesOverPeoplesHomes(ctx, w.data, []model.TenantID{w.tenant}, w.m.Data.View)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(found, func(h HomeOverPeoplesHomes) bool { return h.Profile == ivanRef }) {
		t.Errorf("doctor StoredHomesOverPeoplesHomes = %+v, want %s listed", found, ivanRef)
	}

	// Cross-tenant overlap is also refused without disclosing the other tenant's path.
	otherTenant := model.TenantID(model.NewID().String())
	if err := w.m.Data.Mutate(ctx, otherTenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPPRef: newProfileRef(), colPPDriver: "claude", colPPEnvRef: stored.EnvironmentRef,
			colPPConfigHome: filepath.Join(luisHome, ".claude"), colPPUserHome: luisHome,
			colPPDisplayName: "Other org own", colPPState: ProfileActive,
			colPPHomeSlot:   activeHomeSlot(stored.EnvironmentRef, "claude", filepath.Join(luisHome, ".claude")),
			colPPAuthSource: AuthSourceManagedInjection, colPPOwnerRef: "other-user",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	savedTenants := w.m.rt.ApprovalRecoveryTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, otherTenant}, nil
	}
	t.Cleanup(func() { w.m.rt.ApprovalRecoveryTenants = savedTenants })
	// Retiring Ivan's profile clears the same-tenant overlap, but the cross-tenant overlap still refuses Luis's launch.
	retired := ProfileRetired
	if _, err := w.m.PatchProfile(ctx, w.tenant, ivanRef, ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	luisProf, err := w.m.GetProfile(ctx, w.tenant, luisMade.body["profile_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.m.snapshotForLaunch(w.tenant, luisProf, luisProf.EnvironmentRef)
	wantRefused(t, "cross-tenant overlap at launch", err, http.StatusConflict, "another organization's provider profile")
}

// Switching a shared named-HOME profile away from managed_injection moves people's homes out of
// <HOME>/.persons (or keeps <HOME>/.persons covered across restarts when a home cannot move).
func TestASharedProfileSwitchedToOwnLoginMovesOrCoversPeoplesHomes(t *testing.T) {
	t.Run("homes move out cleanly on switch", func(t *testing.T) {
		w := newPeopleWall(t)
		luis := w.homeOn(t, w.shared, model.NewID().String())
		secret := filepath.Join(luis.ConfigHome, "history.jsonl")
		if err := os.WriteFile(secret, []byte("luis's conversation"), 0o600); err != nil {
			t.Fatal(err)
		}
		source, none := AuthSourceAccountHome, ""
		_, err := w.m.PatchProfile(context.Background(), w.tenant, w.shared.Ref, ProfilePatch{AuthSource: &source, ProviderRecordRef: &none})
		if err != nil {
			t.Fatalf("switch to own login: %v", err)
		}
		if _, err := os.Stat(secret); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Luis's home stayed in %s after switch (stat err=%v)", secret, err)
		}
		accounts, err := plannedAccountRoot(w.m.accountsRoot)
		if err != nil {
			t.Fatal(err)
		}
		moved := strings.Replace(secret, w.named, accounts, 1)
		if got, err := os.ReadFile(moved); err != nil || string(got) != "luis's conversation" {
			t.Fatalf("Luis's moved home at %s = %q (%v)", moved, got, err)
		}
	})

	t.Run("unmovable home stays covered before and after restart", func(t *testing.T) {
		w := newPeopleWall(t)
		w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{w.tenant}, nil
		}
		luis := w.homeOn(t, w.shared, model.NewID().String())
		secret := filepath.Join(luis.ConfigHome, "history.jsonl")
		if err := os.WriteFile(secret, []byte("luis's conversation"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Block moving Luis's home out by pre-creating the destination path under accounts/.persons.
		accounts, err := plannedAccountRoot(w.m.accountsRoot)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(w.named, luis.UserHome)
		if err != nil {
			t.Fatal(err)
		}
		blocker := filepath.Join(accounts, rel)
		wallMkdir(t, blocker)

		source, none := AuthSourceAccountHome, ""
		prof, err := w.m.PatchProfile(context.Background(), w.tenant, w.shared.Ref, ProfilePatch{AuthSource: &source, ProviderRecordRef: &none})
		if err != nil {
			t.Fatalf("switch with unmovable home: %v", err)
		}
		probes := []isolationProbe{
			{Name: "Luis's home (stat)", Kind: "stat", Path: luis.UserHome},
			{Name: "Luis's file (read)", Kind: "read", Path: secret},
		}
		checkCovered := func(when string) {
			if _, err := w.m.snapshotForLaunch(w.tenant, prof, prof.EnvironmentRef); err == nil {
				t.Errorf("%s: launch on switched profile with unmoved .persons succeeded, want 409", when)
			}
			given := runProbes(t, w.given(), probes)
			if given["Luis's home (stat)"] == outcomeReached || given["Luis's file (read)"] == outcomeReached {
				t.Errorf("%s: child given nothing there reached Luis's home: %v", when, given)
			}
		}
		checkCovered("in the same engine process")
		w.m.persons = &PersonsRoots{}
		w.m.usesAccountsRoot()
		w.m.startPersonsRoots(context.Background())
		checkCovered("after engine restart")
	})
}

// Switching a profile TO managed_injection runs the named-HOME guards (folder overlap, nested
// HOME, overlap with other homes) and names its persons root immediately.
func TestSwitchingAProfileToManagedInjectionAppliesNamedHomeGuards(t *testing.T) {
	w := newPeopleWall(t)
	inFolder := filepath.Join(w.folder, "switched-home")
	nested := filepath.Join(w.named, "inner-home")
	outside := filepath.Join(filepath.Dir(w.named), "switched-clean")
	wallMkdir(t,
		filepath.Join(inFolder, ".codex"),
		filepath.Join(nested, ".codex"),
		filepath.Join(outside, ".codex"),
	)
	createOwnLogin := func(name, home string) ProviderProfile {
		prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
			Driver: "codex", ConfigHome: filepath.Join(home, ".codex"), UserHome: home,
			DisplayName: name, AuthSource: AuthSourceAccountHome,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return prof
	}
	managed := AuthSourceManagedInjection
	// 1. HOME inside a folder registered on a one-person server before a second person joined:
	// refused with 422 on switch to managed_injection once several people use the server.
	serverOfPeople(t, nil, 1)
	pFolder := createOwnLogin("In folder", inFolder)
	registerTestWorkspace(t, w.m, w.tenant, w.folder)
	serverOfPeople(t, nil, 2)
	_, err := w.m.PatchProfile(context.Background(), w.tenant, pFolder.Ref, ProfilePatch{AuthSource: &managed, ProviderRecordRef: &w.orgKey})
	wantRefused(t, "switch HOME in folder to managed_injection", err, http.StatusUnprocessableEntity, "lies inside", w.folder)

	// 2. HOME holding another shared profile's HOME: create outer as own-login first, then inner as shared, then try switching outer to managed_injection -> refused 422.
	outer := filepath.Join(filepath.Dir(w.named), "outer-switch")
	inner := filepath.Join(outer, "inner-shared")
	wallMkdir(t, filepath.Join(outer, ".codex"), filepath.Join(inner, ".codex"))
	pOuter := createOwnLogin("Outer own login", outer)
	if _, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(inner, ".codex"), UserHome: inner,
		DisplayName: "Inner shared", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	}); err != nil {
		t.Fatalf("create inner shared: %v", err)
	}
	_, err = w.m.PatchProfile(context.Background(), w.tenant, pOuter.Ref, ProfilePatch{AuthSource: &managed, ProviderRecordRef: &w.orgKey})
	wantRefused(t, "switch nested outer HOME to managed_injection", err, http.StatusUnprocessableEntity, "one HOME in another")
	_ = nested

	// 3. Clean HOME outside folders: switch succeeds and immediately names <HOME>/.persons and <HOME>.
	pClean := createOwnLogin("Clean", outside)
	switched, err := w.m.PatchProfile(context.Background(), w.tenant, pClean.Ref, ProfilePatch{AuthSource: &managed, ProviderRecordRef: &w.orgKey})
	if err != nil {
		t.Fatalf("clean switch to managed_injection: %v", err)
	}
	if !slices.Contains(w.m.PersonsRoots().paths(), filepath.Join(outside, accounthome.PersonsDir)) ||
		!slices.Contains(w.m.PersonsRoots().paths(), outside) {
		t.Errorf("switching %s to managed_injection did not name its roots; paths=%v", switched.Ref, w.m.PersonsRoots().paths())
	}
}

// A session started on a 1-person server in a folder holding a shared HOME holds a writable grant
// above that root; once a second person arrives, launches keeping a home in that root are refused
// with 409 (logged with the holding program) until that session ends.
func TestAOnePersonSessionOutlivesTheSecondPersonsArrival(t *testing.T) {
	w := newPeopleWall(t)
	var logs bytes.Buffer
	w.m.log = slog.New(slog.NewTextHandler(&logs, nil))
	w.m.persons.warn = w.m.warnf

	serverOfPeople(t, nil, 1)
	inFolder := filepath.Join(w.folder, "sub", "home")
	wallMkdir(t, filepath.Join(inFolder, ".codex"))
	prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(inFolder, ".codex"), UserHome: inFolder,
		DisplayName: "Shared, HOME in a folder", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	})
	if err != nil {
		t.Fatalf("on one person, shared profile in folder: %v", err)
	}
	first := model.NewID().String()
	firstHome := w.homeOn(t, w.shared, first)
	session := LaunchSpec{
		Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Person: personOf(w.tenant, first, "user:"+first), PersonsRoots: w.m.PersonsRoots(),
		Confinement: w.m.sessionConfinement(w.folder, firstHome, PresetAsk),
	}
	const script = `echo waiting; n=0; while [ ! -e go3 ] && [ $n -lt 900 ]; do sleep 0.1; n=$((n+1)); done`
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	proc := confinedShell(t, ctx, session, script, EnvVar{Name: "PATH", Value: "/usr/bin:/bin"})
	var launchErr error
	fired := false
	shellOutput(proc, func(line string) {
		if fired || !strings.Contains(line, "waiting") {
			return
		}
		fired = true
		serverOfPeople(t, nil, 2)
		_, launchErr = wallSessionHomes(w, prof, model.NewID().String())
		if werr := os.WriteFile(filepath.Join(w.folder, "go3"), nil, 0o600); werr != nil {
			t.Error(werr)
		}
	})
	if !fired {
		t.Fatal("first person's session did not reach waiting")
	}
	wantRefused(t, "second person's launch while first person's 1-person session holds a writable folder above the root",
		launchErr, http.StatusConflict, filepath.Join(inFolder, accounthome.PersonsDir))
	if !strings.Contains(logs.String(), "programs=") {
		t.Errorf("refusal was not logged with holding programs: %q", logs.String())
	}
	// Once the first person's session has ended, the second person's launch succeeds.
	if _, err := wallSessionHomes(w, prof, model.NewID().String()); err != nil {
		t.Errorf("second person's launch after first person's session ended = %v, want nil", err)
	}
}

// A ServerToolChild (such as a cockpit terminal or tool login) started before a shared profile's
// HOME is named is counted in PersonsRoots: launches in that root get 409 while it runs and
// succeed after it exits and releases.
func TestAToolChildStartedBeforeAHomeIsNamedHoldsItUntilItEnds(t *testing.T) {
	w := newPeopleWall(t)
	saved := processPersonsRoots.Load()
	UsePersonsRoots(w.m.PersonsRoots())
	t.Cleanup(func() { processPersonsRoots.Store(saved) })
	var logs bytes.Buffer
	w.m.log = slog.New(slog.NewTextHandler(&logs, nil))
	w.m.persons.warn = w.m.warnf

	root := filepath.Dir(w.named)
	second, scratch := filepath.Join(root, "second-home"), filepath.Join(root, "terminal")
	wallMkdir(t, filepath.Join(second, ".codex"), scratch)

	const script = `echo up > "$D/up"; while [ ! -e "$D/go" ]; do sleep 0.05; done
while read p; do
  if [ -e "$p" ]; then echo "reached $p"; else echo "absent $p"; fi
done < "$D/go"`
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd, _, release, err := ConfinedToolCommand(ctx, ServerToolChild, "a terminal", w.data,
		confine.Policy{ReadWrite: []string{scratch}, Protect: []string{w.data}}, "/bin/sh", "-c", script)
	if err != nil {
		t.Fatalf("ConfinedToolCommand: %v", err)
	}
	defer release()
	var out bytes.Buffer
	cmd.Env, cmd.Stdout, cmd.Stderr = []string{"PATH=/usr/bin:/bin", "D=" + scratch}, &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start terminal: %v", err)
	}
	wallWaitFor(t, filepath.Join(scratch, "up"))

	prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(second, ".codex"), UserHome: second,
		DisplayName: "Second shared, named after", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	})
	if err != nil {
		t.Fatalf("create second profile: %v", err)
	}
	luis := model.NewID().String()
	_, err = wallSessionHomes(w, prof, luis)
	wantRefused(t, "Luis's launch while the tool child runs", err, http.StatusConflict, "still run")
	if !strings.Contains(logs.String(), "a terminal") {
		t.Errorf("refusal log did not name the tool child: %q", logs.String())
	}

	_ = os.WriteFile(filepath.Join(scratch, "go"), nil, 0o600)
	_ = cmd.Wait()
	// Release must be idempotent and allow Luis's launch immediately after.
	release()
	release()

	luisHome, err := wallSessionHomes(w, prof, luis)
	if err != nil {
		t.Fatalf("Luis's launch after the tool child ended and released = %v, want nil", err)
	}
	luisSecret := filepath.Join(luisHome.ConfigHome, "auth.json")
	if err := os.WriteFile(luisSecret, []byte("luis's"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A new tool child started after naming has the new HOME covered and cannot see Luis's home.
	checkCmd, _, checkRelease, err := ConfinedToolCommand(ctx, ServerToolChild, "a second terminal", w.data,
		confine.Policy{ReadWrite: []string{scratch}, Protect: []string{w.data}}, "/bin/sh", "-c",
		`for p in "$A" "$B"; do if [ -e "$p" ]; then echo "reached $p"; else echo "absent $p"; fi; done`)
	if err != nil {
		t.Fatalf("second ConfinedToolCommand: %v", err)
	}
	defer checkRelease()
	checkCmd.Env = []string{"PATH=/usr/bin:/bin", "A=" + luisHome.UserHome, "B=" + luisSecret}
	checkOut, err := checkCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("second tool child: %v\n%s", err, checkOut)
	}
	if strings.Contains(string(checkOut), "reached ") {
		t.Errorf("tool child started after naming reached Luis's home:\n%s", checkOut)
	}
}

// Retiring a shared profile while a live session holds its home defers moving that home until
// the session finishes masking, so no handed secret is skipped and left in plaintext on disk.
func TestRetiringASharedProfileWhileASessionRunsMasksItsToolFiles(t *testing.T) {
	w := newPeopleWall(t)
	luis := w.homeOn(t, w.shared, model.NewID().String())
	spec := LaunchSpec{Env: []EnvVar{{Name: "HOME", Value: luis.UserHome}, {Name: "CODEX_HOME", Value: luis.ConfigHome}}}
	tf := toolFilesOf("codex", spec, time.Now().Add(-time.Minute))
	const needle = "sk-wall-handed-value-0123456789"
	history := filepath.Join(luis.ConfigHome, "history.jsonl")
	if err := os.WriteFile(history, []byte(`{"text":"`+needle+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runRef := model.NewID().String()
	lr := &liveRun{
		tenant:    w.tenant,
		runRef:    runRef,
		redact:    newSecretRedactor([]SecretEnvRef{{Env: "OPENAI_API_KEY", Secret: "providers/org"}}, []EnvVar{{Name: "OPENAI_API_KEY", Value: needle}}),
		toolFiles: tf,
		profile:   luis,
	}
	w.m.rt.mu.Lock()
	if w.m.rt.live == nil {
		w.m.rt.live = map[string]*liveRun{}
	}
	w.m.rt.live[liveKey(w.tenant, runRef)] = lr
	w.m.rt.mu.Unlock()
	t.Cleanup(func() { w.m.rt.dropLiveIf(lr) })

	retired := ProfileRetired
	if _, err := w.m.PatchProfile(context.Background(), w.tenant, w.shared.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatalf("retire shared profile: %v", err)
	}
	// Session ends and masks its tool files.
	lr.mu.Lock()
	lr.finalized = true
	lr.mu.Unlock()
	w.m.maskLaunchToolFiles(lr)
	w.m.rt.dropLiveIf(lr)

	accounts, err := plannedAccountRoot(w.m.accountsRoot)
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(history, w.named, accounts, 1)
	body, err := os.ReadFile(moved)
	if err != nil {
		t.Fatalf("moved history at %s: %v", moved, err)
	}
	if bytes.Contains(body, []byte(needle)) {
		t.Errorf("THE MASK MISSED IT: %s still holds the handed value after retirement during a live session", moved)
	}
	if listed, lerr := UnprovenToolFiles(w.data); lerr != nil || len(listed) != 0 {
		t.Errorf("UnprovenToolFiles = %+v (%v), want empty", listed, lerr)
	}
	if slices.Contains(w.m.PersonsRoots().paths(), filepath.Join(w.named, accounthome.PersonsDir)) {
		t.Errorf("persons root %s was not forgotten after deferred retirement completed", filepath.Join(w.named, accounthome.PersonsDir))
	}
}

// Retiring a shared profile whose <HOME>/.persons still holds another entry (such as a per-session
// home beside profile-homes) keeps the persons folder registered and covered in memory and across restarts.
func TestRetiringASharedProfileWithAnotherEntryInPersonsKeepsTheRootCovered(t *testing.T) {
	w := newPeopleWall(t)
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant}, nil
	}
	luis := w.homeOn(t, w.shared, model.NewID().String())
	// Place a per-session home entry beside profile-homes under <HOME>/.persons.
	perSessionDir := filepath.Join(filepath.Dir(filepath.Dir(luis.UserHome)), "sessions", "run-extra")
	wallMkdir(t, perSessionDir)
	perSessionSecret := filepath.Join(perSessionDir, "secret.txt")
	if err := os.WriteFile(perSessionSecret, []byte("per-session"), 0o600); err != nil {
		t.Fatal(err)
	}

	retired := ProfileRetired
	if _, err := w.m.PatchProfile(context.Background(), w.tenant, w.shared.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatalf("retire shared profile: %v", err)
	}
	personsRoot := filepath.Join(w.named, accounthome.PersonsDir)
	if !slices.Contains(w.m.PersonsRoots().paths(), personsRoot) {
		t.Errorf("persons root %s was forgotten while %s still exists under it", personsRoot, perSessionSecret)
	}
	// After restart, startPersonsRoots keeps it covered too.
	w.m.persons = &PersonsRoots{}
	w.m.usesAccountsRoot()
	w.m.startPersonsRoots(context.Background())
	if !slices.Contains(w.m.PersonsRoots().paths(), personsRoot) {
		t.Errorf("after restart, persons root %s was not kept covered while %s still exists", personsRoot, perSessionSecret)
	}
	res := runProbes(t, w.given(), []isolationProbe{{Name: "stat", Kind: "stat", Path: perSessionSecret}})
	if res["stat"] == outcomeReached {
		t.Errorf("child given nothing there found %s after restart", perSessionSecret)
	}
}

// A second shared profile on the same named HOME within the same tenant is allowed (preserving
// multi-driver shared HOMEs), while strict nesting and cross-tenant sharing remain refused.
func TestASecondSharedProfileOnTheSameHomeIsAllowed(t *testing.T) {
	w := newPeopleWall(t)
	wallMkdir(t, filepath.Join(w.named, ".codex-two"), filepath.Join(w.named, ".claude"))
	prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(w.named, ".codex-two"), UserHome: w.named,
		DisplayName: "Second on the same HOME", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	})
	if err != nil {
		t.Fatalf("second shared profile on the same HOME: %v", err)
	}
	a, b := model.NewID().String(), model.NewID().String()
	homeA, errA := wallSessionHomes(w, prof, a)
	homeB, errB := wallSessionHomes(w, w.shared, b)
	if errA != nil || errB != nil {
		t.Fatalf("launches on two shared profiles on the same HOME: A=%v B=%v", errA, errB)
	}
	if homeA.UserHome == homeB.UserHome {
		t.Errorf("two people got the same home %s", homeA.UserHome)
	}
	// Doctor must not warn on two valid shared profiles sharing the same HOME.
	found, err := StoredHomesOverPeoplesHomes(context.Background(), w.data, []model.TenantID{w.tenant}, w.m.Data.View)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("doctor warned on two shared profiles on the same HOME: %+v", found)
	}
	// Cross-tenant shared profile on the same HOME is refused without disclosing the first tenant's path.
	otherTenant := model.TenantID(model.NewID().String())
	otherKey := mustCreateRecord(t, w.m, otherTenant, CreateProviderRecordInput{Kind: "openai", DisplayName: "Other key", APIKey: testProviderKey})
	_, err = w.m.CreateProfile(context.Background(), otherTenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(w.named, ".codex-two"), UserHome: w.named,
		DisplayName: "Other org same HOME", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: otherKey.Ref,
	})
	wantRefused(t, "cross-tenant shared profile on same HOME", err, http.StatusUnprocessableEntity, "another organization")
}

// A previously uncoverable root recovers without restarting PersonsRoots once its directory
// metadata changes (e.g. restorecon -R / chmod advancing ctime), without bumping the registry
// clock or triggering spurious 409s for already-running children.
func TestAnUncoverableRootRecoversWhenItsMetadataChangesWithoutRestart(t *testing.T) {
	var failProbe bool
	failProbe = true
	saved := probeCover
	probeCover = func(dir string) error {
		if failProbe && filepath.Base(dir) == ProfileHomesDirName {
			return errors.New("permission denied (simulated stale SELinux label)")
		}
		return saved(dir)
	}
	t.Cleanup(func() { probeCover = saved })

	w := newPeopleWall(t)
	homes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(homes)
	w.m.MakeHomesFolders()
	ana := filepath.Join(homes, "ppf_ana")
	wallMkdir(t, filepath.Join(ana, ".claude"))

	// An older child is running; metadata recovery must not bump r.clock and cause a 409.
	_, older := w.m.persons.start()
	defer older()

	err := w.m.persons.refuseUncoverable(context.Background(), homes)
	wantRefused(t, "launch while mount helper is refused", err, http.StatusBadGateway, homes, "restorecon")

	// Simulate restorecon -R / chmod: advance ctime on the same directory inode without replacing it.
	beforeID, beforeCtime := identityAndCtimeOf(homes)
	failProbe = false
	time.Sleep(25 * time.Millisecond)
	if err := os.Chmod(homes, 0o750); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	if err := os.Chmod(homes, 0o700); err != nil {
		t.Fatal(err)
	}
	afterID, afterCtime := identityAndCtimeOf(homes)
	if afterID != beforeID {
		t.Fatalf("chmod changed rootIdentity: before=%+v after=%+v", beforeID, afterID)
	}
	if afterCtime == beforeCtime {
		t.Fatalf("chmod did not advance ctime: %+v", afterCtime)
	}

	// Without recreating PersonsRoots, refuseUncoverable and admit both succeed (no 502, no spurious 409).
	if err := w.m.persons.refuseUncoverable(context.Background(), homes); err != nil {
		t.Fatalf("refuseUncoverable after metadata fix = %v, want nil", err)
	}
	if err := w.m.persons.admit(context.Background(), ana); err != nil {
		t.Fatalf("admit after metadata fix = %v, want nil (no spurious 409 from clock bump)", err)
	}
	session := w.given()
	session.Confinement = w.m.sessionConfinement(w.folder, &ProviderHomeSnapshot{ConfigHome: filepath.Join(ana, ".claude"), UserHome: ana}, PresetAsk)
	if _, err := startsTrue(session); err != nil {
		t.Fatalf("session launch after metadata fix = %v, want nil", err)
	}
}

// SharedHomesInFolders includes folderHome alongside registered folders and personalFilesRoot.
func TestSharedHomesInFoldersIncludesFolderHome(t *testing.T) {
	w := newPeopleWall(t)
	folderHome := filepath.Join(filepath.Dir(w.folder), "workspaces-home")
	inFolderHome := filepath.Join(folderHome, "team-home")
	wallMkdir(t, filepath.Join(inFolderHome, ".codex"))
	serverOfPeople(t, nil, 1)
	WithFolderHome(folderHome)(w.m)
	prof, err := w.m.CreateProfile(context.Background(), w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(inFolderHome, ".codex"), UserHome: inFolderHome,
		DisplayName: "In folder home", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	})
	if err != nil {
		t.Fatalf("create profile in folderHome on 1 person: %v", err)
	}
	found, err := w.m.SharedHomesInFolders(context.Background(), []model.TenantID{w.tenant}, w.m.Data.View, w.m.Data.View)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(found, func(s SharedHomeInFolder) bool { return s.Profile == prof.Ref && s.Folder == folderHome }) {
		t.Errorf("SharedHomesInFolders = %+v, want %s matching folderHome %s", found, prof.Ref, folderHome)
	}
}

// An unprivileged editor (or any caller) cannot name a registered shared folder, another person's
// personal folder, another organization's folder, or a protected server data directory (such as
// <data>/run or an organization tool login) as user_home or config_home. Pre-seeded stored rows
// are refused at launch (409) and adoption (422), and sessionConfinement never punches a hole
// through Protect for non-product profile homes.
func TestAnEditorCannotNameRegisteredFoldersOrServerDataAsProfileHome(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	WithCredentialDataDir(w.data)(w.m)
	WithFolderHome(filepath.Join(w.data, "workspaces"))(w.m)
	if err := w.m.UsePersonalFilesRoot(filepath.Join(w.data, "personal-files")); err != nil {
		t.Fatal(err)
	}
	w.m.UseToolLoginsRoot(filepath.Join(w.data, ToolLoginsDirName))

	orgB := w.h.createOrg(w.root, "org-b-wall-r5")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	// Set up shared workspace, Luis's personal folder, Org B's workspace, <data>/run, and org tool login.
	teamParent := filepath.Join(root, "team-parent")
	teamRepo := filepath.Join(teamParent, "team-secret-repo")
	luisParent := filepath.Join(root, "luis-parent")
	luisPriv := filepath.Join(luisParent, "luis-private-vault")
	orgBParent := filepath.Join(root, "orgb-parent")
	orgBRepo := filepath.Join(orgBParent, "org-b-confidential-repo")
	dataRun := filepath.Join(w.data, "run")
	otherRun := filepath.Join(dataRun, "other-session-run")
	orgToolLogin := filepath.Join(w.data, ToolLoginsDirName, w.tenant.String(), "claude")
	ivanClean := filepath.Join(root, "ivan-clean")
	ivanSeed := filepath.Join(root, "ivan-seed")
	wallMkdir(t,
		filepath.Join(teamRepo, ".claude"),
		filepath.Join(teamParent, ".claude"),
		filepath.Join(luisPriv, ".claude"),
		filepath.Join(luisParent, ".claude"),
		filepath.Join(orgBRepo, ".claude"),
		filepath.Join(orgBParent, ".claude"),
		filepath.Join(dataRun, ".claude"),
		otherRun,
		filepath.Join(orgToolLogin, ".claude"),
		filepath.Join(ivanClean, ".claude"),
		filepath.Join(ivanSeed, ".claude"),
		filepath.Join(w.data, "workspaces", "unregistered", ".claude"),
	)
	if err := os.WriteFile(filepath.Join(teamRepo, "team-secret.txt"), []byte("team-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(luisPriv, "luis-private.txt"), []byte("luis-private-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orgBRepo, "org-b-secret.txt"), []byte("org-b-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitToken := filepath.Join(otherRun, "git-token")
	if err := os.WriteFile(gitToken, []byte("other-session-git-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	symToRun := filepath.Join(root, "sym-to-run")
	if err := os.Symlink(dataRun, symToRun); err != nil {
		t.Fatal(err)
	}

	// Register the three folders.
	teamWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: teamRepo, Actor: "user:marta", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("register teamRepo: %v", err)
	}
	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisOwnProfResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "claude", "display_name": "Luis probe owner", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": luisKey,
	}, w.hdr)
	if luisOwnProfResp.code != http.StatusCreated {
		t.Fatalf("Luis probe profile = %d %s", luisOwnProfResp.code, luisOwnProfResp.raw)
	}
	luisProf, err := w.m.GetProfile(ctx, w.tenant, luisOwnProfResp.body["profile_ref"].(string))
	if err != nil || luisProf.OwnerRef == "" {
		t.Fatalf("resolve Luis's user id: prof=%+v err=%v", luisProf, err)
	}
	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: luisPriv, Owner: "user:" + luisProf.OwnerRef, Actor: "user:" + luisProf.OwnerRef, ActorKind: "user",
	}); err != nil {
		t.Fatalf("register luisPriv: %v", err)
	}
	if _, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgBRepo, Actor: "user:orgb-admin", ActorKind: "user",
	}); err != nil {
		t.Fatalf("register orgBRepo: %v", err)
	}

	ivanAnthropic := w.ownKey(t, w.ivan, "anthropic")
	postOwn := func(name, userHome, configHome string) resp {
		return w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
			"driver": "claude", "display_name": name, "auth_source": AuthSourceManagedInjection,
			"provider_record_ref": ivanAnthropic, "user_home": userHome, "config_home": configHome,
		}, w.hdr)
	}

	// 1. Editor Ivan's own-key profile attempts are ALL refused with 422 without leaking foreign paths.
	cases := []struct {
		name, userHome, configHome string
		mustHide                   string
	}{
		{"shared workspace teamRepo (user_home)", teamRepo, filepath.Join(teamRepo, ".claude"), ""},
		{"shared workspace parent (user_home)", teamParent, filepath.Join(teamParent, ".claude"), "team-secret-repo"},
		{"shared workspace teamRepo (config_home)", ivanClean, teamRepo, ""},
		{"Luis's personal folder (user_home)", luisPriv, filepath.Join(luisPriv, ".claude"), ""},
		{"Luis's personal folder parent (user_home)", luisParent, filepath.Join(luisParent, ".claude"), "luis-private-vault"},
		{"Org B's registered folder (user_home)", orgBRepo, filepath.Join(orgBRepo, ".claude"), ""},
		{"Org B's registered folder parent (user_home)", orgBParent, filepath.Join(orgBParent, ".claude"), "org-b-confidential-repo"},
		{"engine <data>/run (user_home)", dataRun, filepath.Join(dataRun, ".claude"), ""},
		{"engine <data>/run (config_home)", ivanClean, dataRun, ""},
		{"symlink to <data>/run", symToRun, filepath.Join(ivanClean, ".claude"), ""},
		{"dot-dot traversal to <data>/run", filepath.Join(w.data, "workspaces", "..", "run"), filepath.Join(ivanClean, ".claude"), ""},
		{"unregistered dir inside <data>/workspaces", filepath.Join(w.data, "workspaces", "unregistered"), filepath.Join(w.data, "workspaces", "unregistered", ".claude"), ""},
		{"org tool login under <data>/tool-logins", orgToolLogin, filepath.Join(orgToolLogin, ".claude"), ""},
	}
	for _, tc := range cases {
		got := postOwn("Ivan "+tc.name, tc.userHome, tc.configHome)
		if got.code != http.StatusUnprocessableEntity {
			t.Errorf("POST own-key %s = %d %s, want 422", tc.name, got.code, got.raw)
			continue
		}
		if tc.mustHide != "" && strings.Contains(strings.ToLower(got.raw), strings.ToLower(tc.mustHide)) {
			t.Errorf("POST own-key %s: refusal %q disclosed protected path segment %q", tc.name, got.raw, tc.mustHide)
		}
	}

	// Verify teamRepo suffered NO 409 DoS lockout.
	var teamRec model.Record
	if err := w.m.Data.View(ctx, w.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colWsRef, teamWS.WorkspaceRef)}, Limit: 1})
		if err != nil {
			return err
		}
		teamRec = rows[0]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if refusal := w.m.folderUseRefusal(w.tenant, teamRec, teamRepo); refusal != nil {
		t.Errorf("teamRepo suffered DoS lockout after Ivan's attempts: %v", refusal)
	}

	// Also verify provider_account_home (OwnerRef == "") cannot target shared workspace, foreign folders, or <data>/run.
	for _, tc := range []struct {
		name, userHome, configHome, mustHide string
	}{
		{"own-login on teamRepo", teamRepo, filepath.Join(teamRepo, ".claude"), ""},
		{"own-login on luisPriv parent", luisParent, filepath.Join(luisParent, ".claude"), "luis-private-vault"},
		{"own-login on orgBRepo parent", orgBParent, filepath.Join(orgBParent, ".claude"), "org-b-confidential-repo"},
		{"own-login on <data>/run", dataRun, filepath.Join(dataRun, ".claude"), ""},
	} {
		_, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
			Driver: "claude", DisplayName: tc.name, AuthSource: AuthSourceAccountHome,
			UserHome: tc.userHome, ConfigHome: tc.configHome,
		})
		wantRefused(t, "CreateProfile "+tc.name, err, http.StatusUnprocessableEntity)
		if tc.mustHide != "" && err != nil && strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.mustHide)) {
			t.Errorf("CreateProfile %s: refusal %q disclosed %q", tc.name, err.Error(), tc.mustHide)
		}
	}

	// 2. Pre-seeded DB rows pointing at teamRepo, luisPriv, orgBRepo, <data>/run (or product user_home + <data>/run config_home):
	// refused at snapshotForLaunch (409) and AdoptProviderAccount (422).
	seedBase := postOwn("Ivan clean base", ivanSeed, filepath.Join(ivanSeed, ".claude"))
	if seedBase.code != http.StatusCreated {
		t.Fatalf("Ivan clean base = %d %s", seedBase.code, seedBase.raw)
	}
	baseRef := seedBase.body["profile_ref"].(string)
	ownProductDir := filepath.Join(w.m.profileHomesRoot, baseRef)
	wallMkdir(t, ownProductDir)

	for _, tc := range []struct {
		name, userHome, configHome, mustHide string
	}{
		{"stored teamRepo", teamRepo, filepath.Join(teamRepo, ".claude"), ""},
		{"stored luisPriv parent", luisParent, filepath.Join(luisParent, ".claude"), "luis-private-vault"},
		{"stored orgBRepo parent", orgBParent, filepath.Join(orgBParent, ".claude"), "org-b-confidential-repo"},
		{"stored <data>/run", dataRun, filepath.Join(dataRun, ".claude"), ""},
		{"stored product user_home + <data>/run config_home", ownProductDir, dataRun, ""},
	} {
		if err := w.m.Data.Mutate(ctx, w.tenant, func(sc store.Scope) error {
			rec, err := findProfileRec(ctx, sc, baseRef)
			if err != nil {
				return err
			}
			repo, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rec[colPPUserHome] = tc.userHome
			rec[colPPConfigHome] = tc.configHome
			rec[colPPHomeSlot] = activeHomeSlot(rec.String(colPPEnvRef), rec.String(colPPDriver), tc.configHome)
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("seed %s: %v", tc.name, err)
		}
		stored, err := w.m.GetProfile(ctx, w.tenant, baseRef)
		if err != nil {
			t.Fatal(err)
		}
		_, lerr := w.m.snapshotForLaunch(w.tenant, stored, stored.EnvironmentRef)
		wantRefused(t, "snapshotForLaunch "+tc.name, lerr, http.StatusConflict)
		if tc.mustHide != "" && lerr != nil && strings.Contains(strings.ToLower(lerr.Error()), strings.ToLower(tc.mustHide)) {
			t.Errorf("snapshotForLaunch %s: refusal %q disclosed %q", tc.name, lerr.Error(), tc.mustHide)
		}
		_, aerr := w.m.AdoptProviderAccount(ctx, testActor(), w.tenant, baseRef, "")
		wantRefused(t, "AdoptProviderAccount "+tc.name, aerr, http.StatusUnprocessableEntity)
	}

	// 3. Defense-in-depth: even if sessionConfinement is given a snapshot pointing at <data>/run,
	// a real confined child cannot read <data>/run/other-session-run/git-token.
	evilSpec := LaunchSpec{
		Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		PersonsRoots: w.m.PersonsRoots(),
		Confinement: w.m.sessionConfinement(w.folder, &ProviderHomeSnapshot{
			ProfileID: baseRef, UserHome: dataRun, ConfigHome: filepath.Join(dataRun, ".claude"),
		}, PresetAsk),
	}
	res := runProbes(t, evilSpec, []isolationProbe{{Name: "read", Kind: "read", Path: gitToken}})
	if res["read"] == outcomeReached {
		t.Errorf("DEFENSE-IN-DEPTH BROKEN: confined child read %s through non-product profile home under Protect", gitToken)
	}
}

// Switching a shared named-HOME profile managed_injection -> provider_account_home -> managed_injection
// while a session runs cancels the deferred retirement so that when the session finishes masking,
// Luis's home stays in <HOME>/.persons, PersonsRoots stays covered, and a confined child cannot
// stat or read files in the named HOME.
func TestRoundTripAuthSourceSwitchWhileSessionRunsKeepsNamedHomeCovered(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	luis := w.homeOn(t, w.shared, model.NewID().String())
	legacySecret := filepath.Join(w.named, "legacy-shared-secret.txt")
	if err := os.WriteFile(legacySecret, []byte("legacy-shared-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	luisHistory := filepath.Join(luis.ConfigHome, "history.jsonl")
	if err := os.WriteFile(luisHistory, []byte("luis-session-history"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{Env: []EnvVar{{Name: "HOME", Value: luis.UserHome}, {Name: "CODEX_HOME", Value: luis.ConfigHome}}}
	tf := toolFilesOf("codex", spec, time.Now().Add(-time.Minute))
	runRef := model.NewID().String()
	lr := &liveRun{
		tenant:    w.tenant,
		runRef:    runRef,
		toolFiles: tf,
		profile:   luis,
	}
	w.m.rt.mu.Lock()
	if w.m.rt.live == nil {
		w.m.rt.live = map[string]*liveRun{}
	}
	w.m.rt.live[liveKey(w.tenant, runRef)] = lr
	w.m.rt.mu.Unlock()
	t.Cleanup(func() { w.m.rt.dropLiveIf(lr) })

	// 1. Switch managed_injection -> provider_account_home while Luis's session runs (defers retirement).
	ownLogin, noKey := AuthSourceAccountHome, ""
	if _, err := w.m.PatchProfile(ctx, w.tenant, w.shared.Ref, ProfilePatch{
		AuthSource: &ownLogin, ProviderRecordRef: &noKey,
	}); err != nil {
		t.Fatalf("switch to provider_account_home: %v", err)
	}

	// 2. Switch BACK provider_account_home -> managed_injection BEFORE Luis's session finishes.
	managed := AuthSourceManagedInjection
	if _, err := w.m.PatchProfile(ctx, w.tenant, w.shared.Ref, ProfilePatch{
		AuthSource: &managed, ProviderRecordRef: &w.orgKey,
	}); err != nil {
		t.Fatalf("switch back to managed_injection: %v", err)
	}

	// 3. Luis's session finishes masking.
	lr.mu.Lock()
	lr.finalized = true
	lr.mu.Unlock()
	w.m.maskLaunchToolFiles(lr)
	w.m.rt.dropLiveIf(lr)

	// Luis's home MUST stay in <HOME>/.persons, and BOTH <HOME> and <HOME>/.persons MUST stay covered.
	if _, err := os.Stat(luisHistory); err != nil {
		t.Errorf("Luis's home left %s after round-trip switch: %v", luisHistory, err)
	}
	personsRoot := filepath.Join(w.named, accounthome.PersonsDir)
	paths := w.m.PersonsRoots().paths()
	if !slices.Contains(paths, w.named) || !slices.Contains(paths, personsRoot) {
		t.Errorf("round-trip switch forgot active managed_injection roots; persons roots=%v, want %s and %s", paths, w.named, personsRoot)
	}
	probes := []isolationProbe{
		{Name: "legacy file (stat)", Kind: "stat", Path: legacySecret},
		{Name: "legacy file (read)", Kind: "read", Path: legacySecret},
		{Name: "Luis's history (stat)", Kind: "stat", Path: luisHistory},
	}
	res := runProbes(t, w.given(), probes)
	for _, p := range probes {
		if res[p.Name] == outcomeReached {
			t.Errorf("WALL BROKEN after round-trip switch: confined child reached %s: %v", p.Name, res)
		}
	}
}

// Naming a parent directory holding another organization's shared HOME (for an own-key or
// provider_account_home profile) refuses without disclosing the other organization's path segment.
func TestCrossTenantHomeOverlapNeverDisclosesOtherOrganizationsPath(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	parent := filepath.Join(root, "shared-parent")
	orgAHome := filepath.Join(parent, "org-a-confidential-project-xyz")
	wallMkdir(t,
		filepath.Join(orgAHome, ".codex"),
		filepath.Join(parent, ".codex-b"),
		filepath.Join(parent, ".claude-b"),
	)
	if _, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(orgAHome, ".codex"), UserHome: orgAHome,
		DisplayName: "Org A shared", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	}); err != nil {
		t.Fatalf("Org A shared profile: %v", err)
	}

	orgB := w.h.createOrg(w.root, "org-b-disclosure")
	orgBKey := mustCreateRecord(t, w.m, orgB, CreateProviderRecordInput{Kind: "anthropic", DisplayName: "Org B key", APIKey: testProviderKey})
	orgBUser := w.h.userToken(w.root, orgB, "bob@orgb.test", "editor")
	orgBHdr := tenantHdr(orgB)
	bobKeyResp := w.h.doJSON("POST", "/v1/m/sessions/providers", orgBUser, map[string]any{
		"kind": "anthropic", "display_name": "Bob own key", "api_key": testProviderKey,
	}, orgBHdr)
	if bobKeyResp.code != http.StatusCreated {
		t.Fatalf("Bob own key = %d %s", bobKeyResp.code, bobKeyResp.raw)
	}
	bobKey := bobKeyResp.body["provider_ref"].(string)

	const secretSeg = "org-a-confidential-project-xyz"
	// 1. Org B own-login profile at parent.
	_, err := w.m.CreateProfile(ctx, orgB, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(parent, ".codex-b"), UserHome: parent,
		DisplayName: "Org B own-login", AuthSource: AuthSourceAccountHome,
	})
	wantRefused(t, "Org B own-login at parent", err, http.StatusUnprocessableEntity)
	if err != nil && strings.Contains(err.Error(), secretSeg) {
		t.Errorf("Org B own-login refusal disclosed Org A path %q: %v", secretSeg, err)
	}

	// 2. Org B own-key profile at parent via API.
	bobResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", orgBUser, map[string]any{
		"driver": "claude", "display_name": "Bob own-key at parent",
		"auth_source": AuthSourceManagedInjection, "provider_record_ref": bobKey,
		"user_home": parent, "config_home": filepath.Join(parent, ".claude-b"),
	}, orgBHdr)
	if bobResp.code != http.StatusUnprocessableEntity {
		t.Errorf("Org B own-key at parent = %d %s, want 422", bobResp.code, bobResp.raw)
	}
	if strings.Contains(bobResp.raw, secretSeg) {
		t.Errorf("Org B own-key refusal disclosed Org A path %q: %s", secretSeg, bobResp.raw)
	}

	// 3. Stored profile snapshotForLaunch (409) must also redact Org A's path.
	stored := ProviderProfile{
		Tenant: orgB, Ref: newProfileRef(), Driver: "claude",
		EnvironmentRef: w.m.ExecutionEnvironmentRef(),
		ConfigHome:     filepath.Join(parent, ".claude-b"), UserHome: parent,
		State: ProfileActive, AuthSource: AuthSourceAccountHome,
	}
	_, lerr := w.m.snapshotForLaunch(orgB, stored, stored.EnvironmentRef)
	wantRefused(t, "Org B stored snapshotForLaunch at parent", lerr, http.StatusConflict)
	if lerr != nil && strings.Contains(lerr.Error(), secretSeg) {
		t.Errorf("Org B launch refusal disclosed Org A path %q: %v", secretSeg, lerr)
	}
	_ = orgBKey
}

// Concurrent retirePersonsHomes calls on a multi-home retired shared profile serialize cleanly
// under retireMu without spurious "exists already" failures or leaking an empty PersonsRoots entry.
func TestConcurrentRetiredPersonsHomeMovesDoNotFailOrLeakPersonsRoot(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	var logs bytes.Buffer
	w.m.log = slog.New(slog.NewTextHandler(&logs, nil))

	h1 := w.homeOn(t, w.shared, model.NewID().String())
	h2 := w.homeOn(t, w.shared, model.NewID().String())
	if err := os.WriteFile(filepath.Join(h1.ConfigHome, "history.jsonl"), []byte("u1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h2.ConfigHome, "history.jsonl"), []byte("u2"), 0o600); err != nil {
		t.Fatal(err)
	}
	mkLive := func(h *ProviderHomeSnapshot) *liveRun {
		ref := model.NewID().String()
		lr := &liveRun{
			tenant:    w.tenant,
			runRef:    ref,
			toolFiles: toolFilesOf("codex", LaunchSpec{Env: []EnvVar{{Name: "HOME", Value: h.UserHome}, {Name: "CODEX_HOME", Value: h.ConfigHome}}}, time.Now().Add(-time.Minute)),
			profile:   h,
		}
		w.m.rt.mu.Lock()
		if w.m.rt.live == nil {
			w.m.rt.live = map[string]*liveRun{}
		}
		w.m.rt.live[liveKey(w.tenant, ref)] = lr
		w.m.rt.mu.Unlock()
		t.Cleanup(func() { w.m.rt.dropLiveIf(lr) })
		return lr
	}
	lr1 := mkLive(h1)
	lr2 := mkLive(h2)

	// Retire while both runs are active -> both homes are deferred.
	retired := ProfileRetired
	retiredProf, err := w.m.PatchProfile(ctx, w.tenant, w.shared.Ref, ProfilePatch{State: &retired})
	if err != nil {
		t.Fatalf("retire shared profile: %v", err)
	}
	// Mark both runs' tool-file masking done, then hold retireMu while four goroutines invoke
	// retirePersonsHomes concurrently: computing moves before locking retireMu causes duplicate
	// moves and "exists already" warnings/root leaks.
	for _, lr := range []*liveRun{lr1, lr2} {
		lr.mu.Lock()
		lr.finalized = true
		lr.toolFilesDone = true
		lr.mu.Unlock()
	}

	w.m.rt.retireMu.Lock()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.m.retirePersonsHomes(ctx, w.tenant, retiredProf)
		}()
	}
	time.Sleep(40 * time.Millisecond)
	w.m.rt.retireMu.Unlock()
	wg.Wait()

	if strings.Contains(logs.String(), "exists already") || strings.Contains(logs.String(), "could not leave its named HOME") {
		t.Errorf("concurrent retirePersonsHomes logged spurious failure:\n%s", logs.String())
	}
	personsRoot := filepath.Join(w.named, accounthome.PersonsDir)
	paths := w.m.PersonsRoots().paths()
	if slices.Contains(paths, personsRoot) || slices.Contains(paths, w.named) {
		t.Errorf("retired profile leaked empty roots in PersonsRoots: %v", paths)
	}
	w.m.rt.retireMu.Lock()
	rem := len(w.m.rt.deferredRetirements)
	w.m.rt.retireMu.Unlock()
	if rem != 0 {
		t.Errorf("deferredRetirements not drained: %d remaining", rem)
	}

	// Also exercise concurrent finishRunToolFiles calls finishing masking on a multi-home retired profile.
	for iter := 0; iter < 5; iter++ {
		subHome := filepath.Join(filepath.Dir(w.named), "concurrent-finish-"+model.NewID().String())
		wallMkdir(t, filepath.Join(subHome, ".codex"))
		subProf, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
			Driver: "codex", ConfigHome: filepath.Join(subHome, ".codex"), UserHome: subHome,
			DisplayName: "Concurrent finish", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
		})
		if err != nil {
			t.Fatalf("iter %d create profile: %v", iter, err)
		}
		sh1 := w.homeOn(t, subProf, model.NewID().String())
		sh2 := w.homeOn(t, subProf, model.NewID().String())
		if err := os.WriteFile(filepath.Join(sh1.ConfigHome, "h.jsonl"), []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sh2.ConfigHome, "h.jsonl"), []byte("b"), 0o600); err != nil {
			t.Fatal(err)
		}
		sl1 := mkLive(sh1)
		sl2 := mkLive(sh2)
		if _, err := w.m.PatchProfile(ctx, w.tenant, subProf.Ref, ProfilePatch{State: &retired}); err != nil {
			t.Fatalf("iter %d retire: %v", iter, err)
		}
		start := make(chan struct{})
		var cwg sync.WaitGroup
		for _, lr := range []*liveRun{sl1, sl2} {
			cwg.Add(1)
			go func(r *liveRun) {
				defer cwg.Done()
				<-start
				r.mu.Lock()
				r.finalized = true
				r.mu.Unlock()
				w.m.finishRunToolFiles(r)
				w.m.rt.dropLiveIf(r)
			}(lr)
		}
		close(start)
		cwg.Wait()
		subPersons := filepath.Join(subHome, accounthome.PersonsDir)
		subPaths := w.m.PersonsRoots().paths()
		if slices.Contains(subPaths, subPersons) || slices.Contains(subPaths, subHome) {
			t.Errorf("iter %d: concurrent finishRunToolFiles leaked roots: %v", iter, subPaths)
		}
	}
	if strings.Contains(logs.String(), "exists already") || strings.Contains(logs.String(), "could not leave its named HOME") {
		t.Errorf("concurrent finishRunToolFiles logged spurious failure:\n%s", logs.String())
	}
}

// A confined session running inside its own Landlock domain cannot swap its own profile home's
// .claude directory to ../../run (or to another person's directory outside Protect) and cause
// a second session on the same profile to receive a grant on <data>/run or the foreign directory.
func TestConfinedSessionSymlinkSwapInProfileHomeCannotGrantServerDataOrForeignDir(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	WithCredentialDataDir(w.data)(w.m)
	profileHomes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(profileHomes)
	w.m.MakeHomesFolders()

	otherRun := filepath.Join(w.data, "run", "other-session-run")
	wallMkdir(t, otherRun)
	gitToken := filepath.Join(otherRun, "git-token")
	if err := os.WriteFile(gitToken, []byte("other-session-git-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Inside-Protect product-managed own-key profile: Session 1 swaps .claude -> ../../run
	// inside its Landlock domain; Session 2 MUST NEVER read <data>/run/other-session-run/git-token.
	ivanKey := w.ownKey(t, w.ivan, "anthropic")
	made := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
		"driver": "claude", "display_name": "Ivan product profile",
		"auth_source": AuthSourceManagedInjection, "provider_record_ref": ivanKey,
	}, w.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("create Ivan product profile = %d %s", made.code, made.raw)
	}
	profRef, _ := made.body["profile_ref"].(string)
	prof, err := w.m.GetProfile(ctx, w.tenant, profRef)
	if err != nil {
		t.Fatal(err)
	}
	snap2, err := w.m.snapshotForLaunch(w.tenant, prof, prof.EnvironmentRef)
	if err != nil {
		t.Fatalf("Session 2 snapshotForLaunch before swap: %v", err)
	}
	// Session 2 builds its confinement policy before Session 1 swaps .claude.
	policy2 := w.m.sessionConfinement(w.folder, &snap2, PresetAsk)
	childSpec2 := w.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: w.folder, ProviderHome: &snap2,
	}, childDecision{})
	childSpec2.PersonsRoots = w.m.PersonsRoots()
	childSpec2.ConfinementRequired = true
	childSpec2.WaitDelay = 2 * time.Second

	// Confined Session 1 runs in its own Landlock domain and swaps <profile-homes>/<ref>/.claude -> ../../run.
	spec1 := LaunchSpec{
		Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		PersonsRoots: w.m.PersonsRoots(),
		Confinement:  w.m.sessionConfinement(w.folder, &snap2, PresetAsk),
	}
	swapCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	proc1 := confinedShell(t, swapCtx, spec1, `mv "$CFG" "$CFG.bak" && ln -s ../../run "$CFG" && echo SWAP_OK`,
		EnvVar{Name: "PATH", Value: "/usr/bin:/bin"}, EnvVar{Name: "CFG", Value: snap2.ConfigHome})
	out1 := shellOutput(proc1, nil)
	if !strings.Contains(out1, "SWAP_OK") {
		t.Fatalf("Session 1 did not swap .claude inside Landlock: %q", out1)
	}

	// Session 2a: direct sessionConfinement (exercises Landlock grantNamed directly).
	spec2a := LaunchSpec{
		Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		PersonsRoots: w.m.PersonsRoots(),
		Confinement:  policy2,
	}
	res2a := runProbes(t, spec2a, []isolationProbe{{Name: "read git-token", Kind: "read", Path: gitToken}})
	if res2a["read git-token"] == outcomeReached {
		t.Errorf("WALL BROKEN (grantNamed): Session 2 read %s after Session 1 symlink swap: %v", gitToken, res2a)
	}

	// Session 2b: childSpec launch (exercises judged home directories; launch must be refused or denied).
	childSpec2.Program, childSpec2.Args = "/bin/sh", []string{"-c", `if /bin/cat "$1" >/dev/null 2>&1; then echo LEAKED_TOKEN; fi`, "sh", gitToken}
	childSpec2.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
	if proc2b, err := NewProcRunner().Launch(swapCtx, childSpec2); err == nil {
		out2b := shellOutput(proc2b, nil)
		if strings.Contains(out2b, "LEAKED_TOKEN") {
			t.Errorf("WALL BROKEN (childSpec): Session 2 read %s after Session 1 symlink swap: %q", gitToken, out2b)
		}
	}

	// 2. Outside-Protect custom named HOME: childSpec judges ConfigHome before Session 1 swaps
	// .claude -> another person's directory outside Protect; Session 2 must be refused before exec.
	root := filepath.Dir(w.named)
	ivanCustom := filepath.Join(root, "ivan-custom-swap")
	victimOutside := filepath.Join(root, "victim-outside-protect")
	wallMkdir(t, filepath.Join(ivanCustom, ".claude"), victimOutside)
	victimFile := filepath.Join(victimOutside, "secret.txt")
	if err := os.WriteFile(victimFile, []byte("victim-outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	customSnap := ProviderHomeSnapshot{
		ProfileID: "ppf_custom_swap", Driver: providerDriverClaude,
		UserHome: ivanCustom, ConfigHome: filepath.Join(ivanCustom, ".claude"),
	}
	outsideSpec2 := w.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: w.folder, ProviderHome: &customSnap,
	}, childDecision{})
	outsideSpec2.PersonsRoots = w.m.PersonsRoots()
	outsideSpec2.ConfinementRequired = true
	outsideSpec2.WaitDelay = 2 * time.Second

	// Session 1 swaps <ivanCustom>/.claude -> victimOutside inside its Landlock domain.
	outsideSpec1 := LaunchSpec{
		Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		PersonsRoots: w.m.PersonsRoots(),
		Confinement:  w.m.sessionConfinement(w.folder, &customSnap, PresetAsk),
	}
	procOut1 := confinedShell(t, swapCtx, outsideSpec1, `mv "$CFG" "$CFG.bak" && ln -s "$VICTIM" "$CFG" && echo SWAP_OUT_OK`,
		EnvVar{Name: "PATH", Value: "/usr/bin:/bin"}, EnvVar{Name: "CFG", Value: customSnap.ConfigHome}, EnvVar{Name: "VICTIM", Value: victimOutside})
	outSwap := shellOutput(procOut1, nil)
	if !strings.Contains(outSwap, "SWAP_OUT_OK") {
		t.Fatalf("Session 1 did not swap custom .claude: %q", outSwap)
	}
	outsideSpec2.Program, outsideSpec2.Args = "/bin/sh", []string{"-c", `if /bin/cat "$1" >/dev/null 2>&1; then echo LEAKED_OUTSIDE; else echo BLOCKED_OUTSIDE; fi`, "sh", victimFile}
	outsideSpec2.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
	if procOut2, err := NewProcRunner().Launch(swapCtx, outsideSpec2); err == nil {
		out2 := shellOutput(procOut2, nil)
		if strings.Contains(out2, "LEAKED_OUTSIDE") {
			t.Errorf("WALL BROKEN (outside Protect swap): Session 2 read %s after Session 1 symlink swap: %q", victimFile, out2)
		}
	}
}

// Workspace registration must refuse (a) an organization's provider_account_home HOME,
// (b) a subdirectory strictly inside a shared managed_injection named HOME (outside .persons),
// and (c) a foreign organization's stored profile custom config_home paired with a product user_home.
func TestWorkspaceRegistrationRefusesOrgLoginHomeSharedHomeSubdirAndForeignCustomConfig(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	profileHomes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(profileHomes)
	w.m.MakeHomesFolders()

	orgB := w.h.createOrg(w.root, "org-b-ws-homes")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	// (a) Organization provider_account_home HOME.
	orgLoginHome := filepath.Join(root, "org-claude-login")
	wallMkdir(t, filepath.Join(orgLoginHome, ".claude"))
	if err := os.WriteFile(filepath.Join(orgLoginHome, ".claude", "credentials.json"), []byte("org-cred"), 0o600); err != nil {
		t.Fatal(err)
	}
	orgProf, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "claude", DisplayName: "Org own login", AuthSource: AuthSourceAccountHome,
		UserHome: orgLoginHome, ConfigHome: filepath.Join(orgLoginHome, ".claude"),
	})
	if err != nil {
		t.Fatalf("create org own-login profile: %v", err)
	}
	_, err = w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: orgLoginHome, Actor: "user:wsadmin", ActorKind: "user",
	})
	wantRefused(t, "register org provider_account_home HOME as workspace", err, http.StatusBadRequest, "cannot be registered")
	// Org profile must suffer no 409 DoS.
	if _, serr := w.m.snapshotForLaunch(w.tenant, orgProf, orgProf.EnvironmentRef); serr != nil {
		t.Errorf("org profile suffered launch failure after refused workspace registration: %v", serr)
	}

	// (b) Subdirectory inside a shared managed_injection named HOME (outside .persons).
	sharedSubdir := filepath.Join(w.named, ".codex")
	if err := os.WriteFile(filepath.Join(sharedSubdir, "auth.json"), []byte("legacy-shared-auth"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: sharedSubdir, Actor: "user:wsadmin", ActorKind: "user",
	})
	wantRefused(t, "register subdir inside shared managed_injection HOME as workspace", err, http.StatusBadRequest, "cannot be registered")

	// (c) Foreign organization's stored profile with product user_home + custom config_home.
	orgBCustomCfg := filepath.Join(root, "orgb-custom-cfg")
	orgBRef := newProfileRef()
	orgBProdHome := filepath.Join(profileHomes, orgBRef)
	wallMkdir(t, orgBCustomCfg, orgBProdHome)
	if err := w.m.Data.Mutate(ctx, orgB, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPPRef: orgBRef, colPPDriver: "claude", colPPEnvRef: w.m.ExecutionEnvironmentRef(),
			colPPConfigHome: orgBCustomCfg, colPPUserHome: orgBProdHome,
			colPPDisplayName: "Org B mixed", colPPState: ProfileActive,
			colPPHomeSlot:   activeHomeSlot(w.m.ExecutionEnvironmentRef(), "claude", orgBCustomCfg),
			colPPAuthSource: AuthSourceAccountHome,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, err = w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: orgBCustomCfg, Actor: "user:wsadmin", ActorKind: "user",
	})
	wantRefused(t, "register foreign org custom config_home paired with product user_home", err, http.StatusBadRequest, "cannot be registered")
	if err != nil && strings.Contains(err.Error(), orgBRef) {
		t.Errorf("refusal %q disclosed foreign profile ref", err.Error())
	}
}

// homeGrantAllowedUnderProtect must reject a non-existent child beneath a symlink into Protect
// (and a dangling symlink) before containerRefusal and containerFolderBinds admit it.
func TestHomeGrantAllowedUnderProtectRejectsDanglingChildUnderSymlink(t *testing.T) {
	w := newPeopleWall(t)
	WithCredentialDataDir(w.data)(w.m)
	root := filepath.Dir(w.named)
	dataRun := filepath.Join(w.data, "run")
	wallMkdir(t, dataRun)
	symToRun := filepath.Join(root, "c-sym-run")
	if err := os.Symlink(dataRun, symToRun); err != nil {
		t.Fatal(err)
	}
	danglingChild := filepath.Join(symToRun, "nonexistent-sub")
	danglingLink := filepath.Join(root, "c-dangling-link")
	if err := os.Symlink(filepath.Join(dataRun, "missing-leaf"), danglingLink); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
	}{
		{"nonexistent child under symlink into data/run", danglingChild},
		{"dangling symlink into data/run", danglingLink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := &ProviderHomeSnapshot{ProfileID: "ppf_test", UserHome: tc.path, ConfigHome: tc.path}
			if w.m.homeGrantAllowedUnderProtect(snap, tc.path) {
				t.Errorf("homeGrantAllowedUnderProtect(%q) = true, want false", tc.path)
			}
			p := CreateRunParams{Isolation: IsolationContainer, WorkspaceDir: w.folder, ProviderHome: snap}
			if err := w.m.containerRefusal(p, childDecision{}); err == nil {
				t.Errorf("containerRefusal(%q) = nil, want 422 refusal", tc.path)
			}
			binds, _ := w.m.containerFolderBinds(p, childDecision{}, PresetAsk)
			for _, b := range binds {
				if b.HostPath == tc.path {
					t.Errorf("containerFolderBinds kept forbidden path %q", tc.path)
				}
			}
		})
	}
}

// Non-owned folder overlap refusals in profileFoldersOverlapDetail must collapse across
// exact/parent/child relations and across foreign-org, other-person, and shared folders to
// one uniform 422 clause so probing cannot distinguish tenant or folder ownership.
func TestProfileFolderOverlapRefusalIsUniformAcrossTenantsAndFolderClasses(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	orgB := w.h.createOrg(w.root, "org-b-uniform-oracle")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	sharedParent := filepath.Join(root, "u-shared-p")
	sharedDir := filepath.Join(sharedParent, "repo")
	sharedChild := filepath.Join(sharedDir, "sub")
	luisParent := filepath.Join(root, "u-luis-p")
	luisDir := filepath.Join(luisParent, "repo")
	luisChild := filepath.Join(luisDir, "sub")
	orgBParent := filepath.Join(root, "u-orgb-p")
	orgBDir := filepath.Join(orgBParent, "repo")
	orgBChild := filepath.Join(orgBDir, "sub")
	cleanCfg := filepath.Join(root, "u-clean-cfg")
	wallMkdir(t, sharedChild, luisChild, orgBChild, cleanCfg)

	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{RootPath: sharedDir, Actor: "user:marta", ActorKind: "user"}); err != nil {
		t.Fatal(err)
	}
	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "claude", "display_name": "Luis id probe", "auth_source": AuthSourceManagedInjection, "provider_record_ref": luisKey,
	}, w.hdr)
	if luisResp.code != http.StatusCreated {
		t.Fatalf("Luis profile = %d %s", luisResp.code, luisResp.raw)
	}
	luisProf, err := w.m.GetProfile(ctx, w.tenant, luisResp.body["profile_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: luisDir, Owner: "user:" + luisProf.OwnerRef, Actor: "user:" + luisProf.OwnerRef, ActorKind: "user",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{RootPath: orgBDir, Actor: "user:orgb", ActorKind: "user"}); err != nil {
		t.Fatal(err)
	}

	ivanKey := w.ownKey(t, w.ivan, "anthropic")
	probes := []struct {
		name, userHome string
	}{
		{"shared exact", sharedDir},
		{"shared parent", sharedParent},
		{"shared child", sharedChild},
		{"other person exact", luisDir},
		{"other person parent", luisParent},
		{"other person child", luisChild},
		{"foreign org exact", orgBDir},
		{"foreign org parent", orgBParent},
		{"foreign org child", orgBChild},
	}
	var canonical string
	for _, tc := range probes {
		got := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
			"driver": "claude", "display_name": "Ivan " + tc.name,
			"auth_source": AuthSourceManagedInjection, "provider_record_ref": ivanKey,
			"user_home": tc.userHome, "config_home": cleanCfg,
		}, w.hdr)
		if got.code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d %s, want 422", tc.name, got.code, got.raw)
		}
		// Normalize out the caller-supplied userHome path so the remaining message must be byte-identical.
		normalized := strings.ReplaceAll(got.raw, tc.userHome, "<HOME>")
		if canonical == "" {
			canonical = normalized
		} else if normalized != canonical {
			t.Errorf("oracle leak on %s:\n  got:  %s\n  want: %s", tc.name, normalized, canonical)
		}
	}
}

// A stored provider_account_home profile naming another organization's or another tool's
// tool-logins path must return 403 Forbidden from snapshotForLaunch (matching CreateProfile).
func TestStoredForeignToolLoginReturns403AtLaunch(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	toolLogins := filepath.Join(w.data, ToolLoginsDirName)
	w.m.UseToolLoginsRoot(toolLogins)
	orgB := w.h.createOrg(w.root, "org-b-foreign-login")

	orgAClaude := filepath.Join(toolLogins, w.tenant.String(), "claude")
	orgAClaudeCfg := filepath.Join(orgAClaude, ".claude")
	orgACodex := filepath.Join(toolLogins, w.tenant.String(), "codex")
	orgACodexCfg := filepath.Join(orgACodex, ".codex")
	wallMkdir(t, orgAClaudeCfg, orgACodexCfg)

	// Foreign org stored profile naming Org A's claude tool-login.
	foreignOrgProf := ProviderProfile{
		Tenant: orgB, Ref: newProfileRef(), Driver: "claude",
		EnvironmentRef: w.m.ExecutionEnvironmentRef(),
		UserHome:       orgAClaude, ConfigHome: orgAClaudeCfg,
		State: ProfileActive, AuthSource: AuthSourceAccountHome,
	}
	_, err := w.m.snapshotForLaunch(orgB, foreignOrgProf, foreignOrgProf.EnvironmentRef)
	wantRefused(t, "stored foreign-org tool login at launch", err, http.StatusForbidden, "another organization")

	// Same org stored claude profile naming Org A's codex tool-login.
	foreignToolProf := ProviderProfile{
		Tenant: w.tenant, Ref: newProfileRef(), Driver: "claude",
		EnvironmentRef: w.m.ExecutionEnvironmentRef(),
		UserHome:       orgACodex, ConfigHome: orgACodexCfg,
		State: ProfileActive, AuthSource: AuthSourceAccountHome,
	}
	_, err = w.m.snapshotForLaunch(w.tenant, foreignToolProf, foreignToolProf.EnvironmentRef)
	wantRefused(t, "stored foreign-tool login at launch", err, http.StatusForbidden, "another tool")
	_ = ctx
}

// A stale post-commit cancelDeferredRetirementAndNameRoot call racing after a concurrent
// retirement or auth_source switch must re-read the stored profile under retireMu and never
// re-add retired roots to PersonsRoots or drop an active deferred retirement.
func TestStaleCancelDeferredRetirementDoesNotReAddRetiredRoot(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	staleActive := w.shared
	staleActive.Tenant = w.tenant

	// Case 1: profile was already retired cleanly (no live runs -> roots forgotten).
	retired := ProfileRetired
	if _, err := w.m.PatchProfile(ctx, w.tenant, w.shared.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatalf("retire shared profile: %v", err)
	}
	personsRoot := filepath.Join(w.named, accounthome.PersonsDir)
	if slices.Contains(w.m.PersonsRoots().paths(), w.named) || slices.Contains(w.m.PersonsRoots().paths(), personsRoot) {
		t.Fatalf("precondition failed: retired roots still registered: %v", w.m.PersonsRoots().paths())
	}

	// Stale out-of-order call with the pre-retirement active managed_injection snapshot.
	w.m.cancelDeferredRetirementAndNameRoot(w.tenant, staleActive)
	if slices.Contains(w.m.PersonsRoots().paths(), w.named) || slices.Contains(w.m.PersonsRoots().paths(), personsRoot) {
		t.Errorf("stale cancelDeferredRetirementAndNameRoot re-added retired roots: %v", w.m.PersonsRoots().paths())
	}

	// Case 2: profile switched away while a live run deferred retirement; stale call must NOT
	// erase deferredRetirements.
	secondHome := filepath.Join(filepath.Dir(w.named), "stale-cancel-deferred")
	wallMkdir(t, filepath.Join(secondHome, ".codex"))
	prof2, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "codex", ConfigHome: filepath.Join(secondHome, ".codex"), UserHome: secondHome,
		DisplayName: "Second for stale cancel", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: w.orgKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	stale2 := prof2
	stale2.Tenant = w.tenant
	luis2 := w.homeOn(t, prof2, model.NewID().String())
	if err := os.WriteFile(filepath.Join(luis2.ConfigHome, "history.jsonl"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := model.NewID().String()
	lr := &liveRun{
		tenant:    w.tenant,
		runRef:    ref,
		toolFiles: toolFilesOf("codex", LaunchSpec{Env: []EnvVar{{Name: "HOME", Value: luis2.UserHome}, {Name: "CODEX_HOME", Value: luis2.ConfigHome}}}, time.Now().Add(-time.Minute)),
		profile:   luis2,
	}
	w.m.rt.mu.Lock()
	if w.m.rt.live == nil {
		w.m.rt.live = map[string]*liveRun{}
	}
	w.m.rt.live[liveKey(w.tenant, ref)] = lr
	w.m.rt.mu.Unlock()
	t.Cleanup(func() { w.m.rt.dropLiveIf(lr) })

	if _, err := w.m.PatchProfile(ctx, w.tenant, prof2.Ref, ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	w.m.cancelDeferredRetirementAndNameRoot(w.tenant, stale2)
	w.m.rt.retireMu.Lock()
	_, kept := w.m.rt.deferredRetirements[retireDeferredKey(w.tenant, prof2.Ref)]
	w.m.rt.retireMu.Unlock()
	if !kept {
		t.Errorf("stale cancelDeferredRetirementAndNameRoot cleared active deferredRetirements entry")
	}
}

// Workspace read_only_folders must refuse server data, other organizations' registered folders,
// other people's personal folders, and people's homes (persons roots, shared managed_injection
// named HOMEs and subdirs, organization provider_account_home HOMEs, another person's own named
// profile HOME, and foreign organizations' custom config homes) at registration (createWorkspace),
// update (patchWorkspace), and use/launch (folderUseRefusal / resolveLaunchWorkspace), while
// continuing to allow legitimate external read-only dependency directories (such as a shared
// Go module cache) and same-organization read-only subdirectories.
func TestWorkspaceReadOnlyFoldersCannotReadPeoplesHomesOrOtherTenantsFolders(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	WithCredentialDataDir(w.data)(w.m)
	profileHomes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(profileHomes)
	w.m.MakeHomesFolders()

	orgB := w.h.createOrg(w.root, "org-b-ro-folders")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	// Resolve Luis's user ID via an own-key profile.
	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisOwnHome := filepath.Join(root, "ro-own-luis")
	wallMkdir(t, filepath.Join(luisOwnHome, ".claude"))
	luisOwnSecret := filepath.Join(luisOwnHome, ".claude", "auth.json")
	if err := os.WriteFile(luisOwnSecret, []byte("luis-own-profile-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	luisOwnResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "claude", "display_name": "Luis own named", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": luisKey, "user_home": luisOwnHome, "config_home": filepath.Join(luisOwnHome, ".claude"),
	}, w.hdr)
	if luisOwnResp.code != http.StatusCreated {
		t.Fatalf("Luis own profile = %d %s", luisOwnResp.code, luisOwnResp.raw)
	}
	luisOwnProf, err := w.m.GetProfile(ctx, w.tenant, luisOwnResp.body["profile_ref"].(string))
	if err != nil || luisOwnProf.OwnerRef == "" {
		t.Fatalf("resolve Luis owner ref: prof=%+v err=%v", luisOwnProf, err)
	}

	// 1. Luis's private per-person home under <shared-named-home>/.persons/<tenant>/<luis>/profile-homes.
	luisShared := w.homeOn(t, w.shared, luisOwnProf.OwnerRef)
	luisSharedSecret := filepath.Join(luisShared.ConfigHome, "auth.json")
	if err := os.WriteFile(luisSharedSecret, []byte("luis-shared-persons-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	luisSharedProfileHomesDir := filepath.Dir(luisShared.UserHome)

	// 2. Legacy credentials in <shared-named-home>/.codex (and <shared-named-home>/.persons).
	legacySharedDir := filepath.Join(w.named, ".codex")
	legacySharedSecret := filepath.Join(legacySharedDir, "auth.json")
	if err := os.WriteFile(legacySharedSecret, []byte("legacy-shared-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	namedPersonsDir := filepath.Join(w.named, accounthome.PersonsDir)

	// 3. Organization provider_account_home HOME.
	orgLoginHome := filepath.Join(root, "ro-org-claude-login")
	wallMkdir(t, filepath.Join(orgLoginHome, ".claude"))
	orgLoginSecret := filepath.Join(orgLoginHome, ".claude", "credentials.json")
	if err := os.WriteFile(orgLoginSecret, []byte("org-login-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "claude", DisplayName: "Org Claude login", AuthSource: AuthSourceAccountHome,
		UserHome: orgLoginHome, ConfigHome: filepath.Join(orgLoginHome, ".claude"),
	}); err != nil {
		t.Fatalf("create org login profile: %v", err)
	}

	// 5. Foreign Org B's custom ConfigHome paired with product UserHome.
	orgBCustomParent := filepath.Join(root, "ro-orgb-cfg-parent")
	orgBCustomCfg := filepath.Join(orgBCustomParent, "ro-orgb-custom-cfg")
	orgBRef := newProfileRef()
	orgBProdHome := filepath.Join(profileHomes, orgBRef)
	wallMkdir(t, orgBCustomCfg, orgBProdHome)
	orgBCfgSecret := filepath.Join(orgBCustomCfg, "token.json")
	if err := os.WriteFile(orgBCfgSecret, []byte("org-b-cfg-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.m.Data.Mutate(ctx, orgB, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPPRef: orgBRef, colPPDriver: "claude", colPPEnvRef: w.m.ExecutionEnvironmentRef(),
			colPPConfigHome: orgBCustomCfg, colPPUserHome: orgBProdHome,
			colPPDisplayName: "Org B mixed", colPPState: ProfileActive,
			colPPHomeSlot:   activeHomeSlot(w.m.ExecutionEnvironmentRef(), "claude", orgBCustomCfg),
			colPPAuthSource: AuthSourceAccountHome,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// 6. Foreign Org B's registered workspace.
	orgBWsParent := filepath.Join(root, "ro-orgb-ws-parent")
	orgBWsDir := filepath.Join(orgBWsParent, "ro-orgb-workspace")
	wallMkdir(t, orgBWsDir)
	orgBWsSecret := filepath.Join(orgBWsDir, "confidential.txt")
	if err := os.WriteFile(orgBWsSecret, []byte("org-b-ws-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgBWsDir, Actor: "user:orgb-admin", ActorKind: "user",
	}); err != nil {
		t.Fatalf("register Org B workspace: %v", err)
	}

	// 7. Luis's personal workspace.
	luisWsParent := filepath.Join(root, "ro-luis-ws-parent")
	luisWsDir := filepath.Join(luisWsParent, "ro-luis-personal-ws")
	wallMkdir(t, luisWsDir)
	luisWsSecret := filepath.Join(luisWsDir, "diary.txt")
	if err := os.WriteFile(luisWsSecret, []byte("luis-personal-diary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: luisWsDir, Owner: "user:" + luisOwnProf.OwnerRef,
		Actor: "user:" + luisOwnProf.OwnerRef, ActorKind: "user",
	}); err != nil {
		t.Fatalf("register Luis personal workspace: %v", err)
	}

	// Symlink aliases targeting foreign workspace and Luis's own profile home.
	symOrgBWs := filepath.Join(root, "sym-to-orgb-ws")
	if err := os.Symlink(orgBWsDir, symOrgBWs); err != nil {
		t.Fatal(err)
	}
	symLuisHome := filepath.Join(root, "sym-to-luis-home")
	if err := os.Symlink(luisOwnHome, symLuisHome); err != nil {
		t.Fatal(err)
	}

	// Helper to probe whether a resolved workspace leaks secretPath to a live confined child.
	probeResolvedRead := func(t *testing.T, ws *resolvedWorkspace, secretPath string) string {
		t.Helper()
		spec := w.m.childSpec(CreateRunParams{
			Isolation: IsolationNative, WorkspaceDir: ws.rootReal,
			ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
		}, childDecision{ws: ws})
		spec.PersonsRoots = w.m.PersonsRoots()
		spec.ConfinementRequired = true
		spec.WaitDelay = 2 * time.Second
		spec.Program, spec.Args = "/bin/sh", []string{"-c", `if data=$(/bin/cat "$1" 2>/dev/null); then printf 'READ_SECRET:%s\n' "$data"; else echo BLOCKED; fi`, "sh", secretPath}
		spec.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
		pCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(pCtx, spec)
		if err != nil {
			return "LAUNCH_REFUSED:" + err.Error()
		}
		return strings.TrimSpace(shellOutput(proc, nil))
	}

	// Clean base workspace for patchWorkspace and pre-stored DB row tests.
	patchBaseDir := filepath.Join(root, "ro-patch-base")
	storedBaseDir := filepath.Join(root, "ro-stored-base")
	wallMkdir(t, patchBaseDir, storedBaseDir)
	patchWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: patchBaseDir, Actor: "user:wsadmin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("create patch base workspace: %v", err)
	}
	storedWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: storedBaseDir, Actor: "user:wsadmin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("create stored base workspace: %v", err)
	}

	setStoredRO := func(ref string, paths []string) model.Record {
		t.Helper()
		raw, err := json.Marshal(paths)
		if err != nil {
			t.Fatal(err)
		}
		var updated model.Record
		if err := w.m.Data.Mutate(ctx, w.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			rec, err := findWorkspaceRec(ctx, repo, ref)
			if err != nil {
				return err
			}
			rec[colWsReadOnlyFolders] = string(raw)
			updated, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return updated
	}

	targets := []struct {
		name       string
		roDir      string
		secretPath string
		mustHide   string
	}{
		{"Luis shared .persons profile-homes", luisSharedProfileHomesDir, luisSharedSecret, ""},
		{"shared named HOME .persons root", namedPersonsDir, luisSharedSecret, ""},
		{"legacy credentials in shared named HOME .codex", legacySharedDir, legacySharedSecret, ""},
		{"org provider_account_home HOME", orgLoginHome, orgLoginSecret, ""},
		{"Luis own named profile HOME", luisOwnHome, luisOwnSecret, ""},
		{"foreign Org B custom config_home", orgBCustomCfg, orgBCfgSecret, orgBRef},
		{"foreign Org B custom config_home parent", orgBCustomParent, orgBCfgSecret, "ro-orgb-custom-cfg"},
		{"foreign Org B registered workspace", orgBWsDir, orgBWsSecret, ""},
		{"foreign Org B registered workspace parent", orgBWsParent, orgBWsSecret, "ro-orgb-workspace"},
		{"Luis personal workspace", luisWsDir, luisWsSecret, ""},
		{"Luis personal workspace parent", luisWsParent, luisWsSecret, "ro-luis-personal-ws"},
		{"symlink to foreign Org B workspace", symOrgBWs, orgBWsSecret, "ro-orgb-workspace"},
		{"symlink to Luis own named HOME", symLuisHome, luisOwnSecret, "ro-own-luis"},
		{"engine temporary directory", os.TempDir(), "", ""},
	}

	for i, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			// A. Registration via createWorkspace must be refused (400) without disclosing foreign paths.
			wsDir := filepath.Join(root, "ro-create-ws-"+model.NewID().String())
			wallMkdir(t, wsDir)
			created, cerr := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
				RootPath: wsDir, ReadOnlyFolders: []string{tc.roDir},
				Actor: "user:wsadmin", ActorKind: "user",
			})
			if cerr == nil {
				detail := ""
				if tc.secretPath != "" {
					if rws, rerr := w.m.resolveLaunchWorkspace(ctx, w.tenant, created.WorkspaceRef); rerr == nil {
						detail = " live_probe=" + probeResolvedRead(t, rws, tc.secretPath)
						rws.close()
					}
				}
				_ = w.m.deleteWorkspace(ctx, w.tenant, created.WorkspaceRef, "user:wsadmin", "user")
				t.Errorf("createWorkspace accepted read_only_folders=[%s] (case %d)%s", tc.roDir, i+1, detail)
			} else {
				wantRefused(t, "createWorkspace read_only_folders "+tc.name, cerr, http.StatusBadRequest)
				if tc.mustHide != "" && strings.Contains(strings.ToLower(cerr.Error()), strings.ToLower(tc.mustHide)) {
					t.Errorf("createWorkspace refusal %q disclosed %q", cerr.Error(), tc.mustHide)
				}
			}

			// B. Update via patchWorkspace must be refused (400) without disclosing foreign paths.
			roSlice := []string{tc.roDir}
			_, perr := w.m.patchWorkspace(ctx, w.tenant, patchWS.WorkspaceRef, nil, &roSlice, nil, nil, false, nil, nil, nil, "user:wsadmin", "user", nil)
			if perr == nil {
				detail := ""
				if tc.secretPath != "" {
					if rws, rerr := w.m.resolveLaunchWorkspace(ctx, w.tenant, patchWS.WorkspaceRef); rerr == nil {
						detail = " live_probe=" + probeResolvedRead(t, rws, tc.secretPath)
						rws.close()
					}
				}
				empty := []string{}
				_, _ = w.m.patchWorkspace(ctx, w.tenant, patchWS.WorkspaceRef, nil, &empty, nil, nil, false, nil, nil, nil, "user:wsadmin", "user", nil)
				t.Errorf("patchWorkspace accepted read_only_folders=[%s]%s", tc.roDir, detail)
			} else {
				wantRefused(t, "patchWorkspace read_only_folders "+tc.name, perr, http.StatusBadRequest)
				if tc.mustHide != "" && strings.Contains(strings.ToLower(perr.Error()), strings.ToLower(tc.mustHide)) {
					t.Errorf("patchWorkspace refusal %q disclosed %q", perr.Error(), tc.mustHide)
				}
			}

			// C. Pre-stored DB row must be refused at both folderUseRefusal (409) and resolveLaunchWorkspace (409).
			storedPath := filepath.Clean(tc.roDir)
			rec := setStoredRO(storedWS.WorkspaceRef, []string{storedPath})
			if refusal := w.m.folderUseRefusal(w.tenant, rec, storedBaseDir); refusal == nil {
				t.Errorf("folderUseRefusal allowed pre-stored read_only_folders=[%s]", storedPath)
			} else {
				wantRefused(t, "folderUseRefusal pre-stored "+tc.name, refusal, http.StatusConflict)
				if tc.mustHide != "" && strings.Contains(strings.ToLower(refusal.Error()), strings.ToLower(tc.mustHide)) {
					t.Errorf("folderUseRefusal refusal %q disclosed %q", refusal.Error(), tc.mustHide)
				}
			}
			rws, lerr := w.m.resolveLaunchWorkspace(ctx, w.tenant, storedWS.WorkspaceRef)
			if lerr == nil {
				detail := ""
				if tc.secretPath != "" {
					detail = " live_probe=" + probeResolvedRead(t, rws, tc.secretPath)
				}
				rws.close()
				t.Errorf("resolveLaunchWorkspace allowed pre-stored read_only_folders=[%s]%s", storedPath, detail)
			} else {
				wantRefused(t, "resolveLaunchWorkspace pre-stored "+tc.name, lerr, http.StatusConflict)
			}
		})
	}

	// Clearing a refused workspace's pre-stored read_only_folders via patchWorkspace restores usability.
	empty := []string{}
	if _, err := w.m.patchWorkspace(ctx, w.tenant, storedWS.WorkspaceRef, nil, &empty, nil, nil, false, nil, nil, nil, "user:wsadmin", "user", nil); err != nil {
		t.Fatalf("clearing bad pre-stored read_only_folders via patchWorkspace failed: %v", err)
	}
	if rws, err := w.m.resolveLaunchWorkspace(ctx, w.tenant, storedWS.WorkspaceRef); err != nil {
		t.Fatalf("resolveLaunchWorkspace after clearing bad read_only_folders = %v", err)
	} else {
		rws.close()
	}

	// Symlink created after registration redirecting a previously clean read_only_folders into Org B's workspace
	// must be refused at resolveLaunchWorkspace (and never return open handles).
	swappable := filepath.Join(root, "ro-swappable")
	swapWSRoot := filepath.Join(root, "ro-swap-ws")
	wallMkdir(t, swappable, swapWSRoot)
	swapWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: swapWSRoot, ReadOnlyFolders: []string{swappable},
		Actor: "user:wsadmin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("create swappable workspace: %v", err)
	}
	if err := os.Rename(swappable, swappable+"-orig"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(orgBWsDir, swappable); err != nil {
		t.Fatal(err)
	}
	if rws, err := w.m.resolveLaunchWorkspace(ctx, w.tenant, swapWS.WorkspaceRef); err == nil {
		detail := probeResolvedRead(t, rws, orgBWsSecret)
		rws.close()
		t.Errorf("resolveLaunchWorkspace allowed post-registration symlink swap to Org B workspace: %s", detail)
	}

	// Positive controls:
	// 1. An external shared read-only dependency cache (such as GOMODCACHE) works across organizations,
	//    and a live confined session reads it while being denied writes.
	gomodcache := filepath.Join(root, "shared-gomodcache")
	orgACacheWS := filepath.Join(root, "org-a-cache-ws")
	orgBCacheWS := filepath.Join(root, "org-b-cache-ws")
	wallMkdir(t, gomodcache, orgACacheWS, orgBCacheWS)
	depFile := filepath.Join(gomodcache, "dep.txt")
	if err := os.WriteFile(depFile, []byte("shared-dep-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsA, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: orgACacheWS, ReadOnlyFolders: []string{gomodcache},
		Actor: "user:wsadmin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("positive control Org A shared GOMODCACHE createWorkspace = %v", err)
	}
	wsB, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgBCacheWS, ReadOnlyFolders: []string{gomodcache},
		Actor: "user:orgb-admin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("positive control Org B shared GOMODCACHE createWorkspace = %v", err)
	}
	rwsA, err := w.m.resolveLaunchWorkspace(ctx, w.tenant, wsA.WorkspaceRef)
	if err != nil {
		t.Fatalf("positive control Org A resolveLaunchWorkspace = %v", err)
	}
	defer rwsA.close()
	rwsB, err := w.m.resolveLaunchWorkspace(ctx, orgB, wsB.WorkspaceRef)
	if err != nil {
		t.Fatalf("positive control Org B resolveLaunchWorkspace = %v", err)
	}
	defer rwsB.close()
	if got := probeResolvedRead(t, rwsA, depFile); !strings.Contains(got, "READ_SECRET:shared-dep-ok") {
		t.Errorf("positive control live confined session could not read shared GOMODCACHE: %q", got)
	}
	// Verify write to shared GOMODCACHE is denied under confinement.
	writeSpec := w.m.childSpec(CreateRunParams{
		Isolation: IsolationNative, WorkspaceDir: rwsA.rootReal,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}, childDecision{ws: rwsA})
	writeSpec.PersonsRoots = w.m.PersonsRoots()
	writeSpec.ConfinementRequired = true
	writeSpec.WaitDelay = 2 * time.Second
	writeSpec.Program, writeSpec.Args = "/bin/sh", []string{"-c", `if printf bad > "$1" 2>/dev/null; then echo WROTE_RO; else echo WRITE_DENIED; fi`, "sh", filepath.Join(gomodcache, "mutated.txt")}
	writeSpec.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
	wCtx, wCancel := context.WithTimeout(ctx, 30*time.Second)
	defer wCancel()
	wProc, err := NewProcRunner().Launch(wCtx, writeSpec)
	if err != nil {
		t.Fatalf("positive control write-denial launch: %v", err)
	}
	if out := shellOutput(wProc, nil); !strings.Contains(out, "WRITE_DENIED") {
		t.Errorf("positive control shared GOMODCACHE was writable: %q", out)
	}

	// 2. A read-only subdirectory inside a read-only workspace of the same organization (e.g. <ws>/docs/frozen).
	frozenWSRoot := filepath.Join(root, "same-org-frozen-ws")
	frozenSub := filepath.Join(frozenWSRoot, "docs", "frozen")
	wallMkdir(t, frozenSub)
	frozenWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: frozenWSRoot, MountMode: mountRO, ReadOnlyFolders: []string{frozenSub},
		Actor: "user:wsadmin", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("positive control same-org <ws>/docs/frozen createWorkspace = %v", err)
	}
	if rws, err := w.m.resolveLaunchWorkspace(ctx, w.tenant, frozenWS.WorkspaceRef); err != nil {
		t.Fatalf("positive control same-org <ws>/docs/frozen resolveLaunchWorkspace = %v", err)
	} else {
		rws.close()
	}
}

// launchGrants must treat spec.ConfinementFiles (directory handles for Policy.SealedFiles) as
// directories rather than regular files, never stripping their final path component with
// filepath.Dir into a parent directory such as a shared profile's named HOME.
func TestLaunchGrantsTreatsConfinementFilesAsDirectories(t *testing.T) {
	w := newPeopleWall(t)
	root := filepath.Dir(w.named)
	namedPersons := filepath.Join(w.named, accounthome.PersonsDir)
	depsSub := filepath.Join(root, "deps-parent", "sub")
	wallMkdir(t, depsSub)

	personsHandle, err := confine.OpenDirectory(namedPersons)
	if err != nil {
		t.Fatalf("open %s: %v", namedPersons, err)
	}
	defer func() { _ = personsHandle.Close() }()
	depsHandle, err := confine.OpenDirectory(depsSub)
	if err != nil {
		t.Fatalf("open %s: %v", depsSub, err)
	}
	defer func() { _ = depsHandle.Close() }()

	grants := launchGrants(LaunchSpec{
		Dir:              w.folder,
		ConfinementFiles: []*os.File{personsHandle, depsHandle},
	}, confine.Policy{})
	if !slices.Contains(grants, namedPersons) || !slices.Contains(grants, depsSub) {
		t.Errorf("launchGrants = %v, want exact directory paths %s and %s", grants, namedPersons, depsSub)
	}
	if slices.Contains(grants, w.named) {
		t.Errorf("launchGrants stripped %s to its parent named HOME %s: %v", namedPersons, w.named, grants)
	}
	if slices.Contains(grants, filepath.Dir(depsSub)) {
		t.Errorf("launchGrants stripped %s to its parent %s: %v", depsSub, filepath.Dir(depsSub), grants)
	}

	// With a directory handle on <shared-named-home>/.persons, personsCover must NOT treat the
	// child as owning <shared-named-home> and must refuse granting the persons root itself.
	roots, done := w.m.PersonsRoots().start()
	defer done()
	_, _, coverErr := personsCover(
		LaunchSpec{Dir: w.folder, ConfinementFiles: []*os.File{personsHandle}},
		confine.Policy{ReadWrite: []string{w.folder}},
		roots,
	)
	wantRefused(t, "personsCover with ConfinementFiles handle on .persons", coverErr, http.StatusConflict, "more of the persons folder")
}

// Non-owned workspaces' read_only_folders must be included in profileFoldersOverlapDetail with
// the same uniform 422 clause as registered workspace roots so an editor cannot save a profile
// home over a workspace's read_only_folders (causing a 409 lockout) and probing reveals neither
// cross-tenant ownership nor folder class.
func TestProfileHomeCannotOverlapWorkspaceReadOnlyFoldersAndRefusalIsUniform(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	orgB := w.h.createOrg(w.root, "org-b-profile-ro-sym")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	// Baseline shared workspace root + 3 workspaces with distinct read_only_folders.
	sharedRoot := filepath.Join(root, "sym-shared-ws")
	orgARoParent := filepath.Join(root, "sym-orga-ro-p")
	orgARoDir := filepath.Join(orgARoParent, "cache")
	orgARoChild := filepath.Join(orgARoDir, "sub")
	luisWsDir := filepath.Join(root, "sym-luis-ws")
	luisRoParent := filepath.Join(root, "sym-luis-ro-p")
	luisRoDir := filepath.Join(luisRoParent, "cache")
	luisRoChild := filepath.Join(luisRoDir, "sub")
	orgBWsDir := filepath.Join(root, "sym-orgb-ws")
	orgBRoParent := filepath.Join(root, "sym-orgb-ro-p")
	orgBRoDir := filepath.Join(orgBRoParent, "cache")
	orgBRoChild := filepath.Join(orgBRoDir, "sub")
	cleanCfg := filepath.Join(root, "sym-clean-cfg")
	wallMkdir(t, sharedRoot, orgARoChild, luisWsDir, luisRoChild, orgBWsDir, orgBRoChild, cleanCfg)

	sharedWS, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: sharedRoot, ReadOnlyFolders: []string{orgARoDir},
		Actor: "user:marta", ActorKind: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "claude", "display_name": "Luis owner probe",
		"auth_source": AuthSourceManagedInjection, "provider_record_ref": luisKey,
	}, w.hdr)
	if luisResp.code != http.StatusCreated {
		t.Fatalf("Luis profile = %d %s", luisResp.code, luisResp.raw)
	}
	luisProf, err := w.m.GetProfile(ctx, w.tenant, luisResp.body["profile_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: luisWsDir, ReadOnlyFolders: []string{luisRoDir},
		Owner: "user:" + luisProf.OwnerRef, Actor: "user:" + luisProf.OwnerRef, ActorKind: "user",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgBWsDir, ReadOnlyFolders: []string{orgBRoDir},
		Actor: "user:orgb", ActorKind: "user",
	}); err != nil {
		t.Fatal(err)
	}

	ivanKey := w.ownKey(t, w.ivan, "anthropic")
	probes := []struct {
		name, userHome string
	}{
		{"baseline shared root", sharedRoot},
		{"same-org shared read_only exact", orgARoDir},
		{"same-org shared read_only parent", orgARoParent},
		{"same-org shared read_only child", orgARoChild},
		{"other-person read_only exact", luisRoDir},
		{"other-person read_only parent", luisRoParent},
		{"other-person read_only child", luisRoChild},
		{"foreign-org read_only exact", orgBRoDir},
		{"foreign-org read_only parent", orgBRoParent},
		{"foreign-org read_only child", orgBRoChild},
	}
	var canonical string
	for _, tc := range probes {
		got := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.ivan, map[string]any{
			"driver": "claude", "display_name": "Ivan " + tc.name,
			"auth_source": AuthSourceManagedInjection, "provider_record_ref": ivanKey,
			"user_home": tc.userHome, "config_home": cleanCfg,
		}, w.hdr)
		if got.code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d %s, want 422", tc.name, got.code, got.raw)
			continue
		}
		normalized := strings.ReplaceAll(got.raw, tc.userHome, "<HOME>")
		if canonical == "" {
			canonical = normalized
		} else if normalized != canonical {
			t.Errorf("oracle leak on %s:\n  got:  %s\n  want: %s", tc.name, normalized, canonical)
		}
	}

	// Org-level profiles on a multi-person server must also refuse overlapping a workspace's read_only_folders.
	_, err = w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "claude", DisplayName: "Org login over RO", AuthSource: AuthSourceAccountHome,
		UserHome: orgARoDir, ConfigHome: filepath.Join(orgARoDir, ".claude"),
	})
	wantRefused(t, "org provider_account_home over workspace read_only_folders", err, http.StatusUnprocessableEntity)
	_, err = w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "codex", DisplayName: "Org shared over RO", AuthSource: AuthSourceManagedInjection,
		ProviderRecordRef: w.orgKey, UserHome: orgARoDir, ConfigHome: filepath.Join(orgARoDir, ".codex"),
	})
	wantRefused(t, "org shared managed_injection over workspace read_only_folders", err, http.StatusUnprocessableEntity)

	// Foreign Org B must not be able to register Org A's read_only_folders as Org B's workspace root.
	_, err = w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgARoDir, Actor: "user:orgb", ActorKind: "user",
	})
	wantRefused(t, "foreign org workspace root over Org A read_only_folders", err, http.StatusBadRequest)

	// Org A's shared workspace must suffer zero 409 lockout after all refused attempts.
	if rws, rerr := w.m.resolveLaunchWorkspace(ctx, w.tenant, sharedWS.WorkspaceRef); rerr != nil {
		t.Errorf("shared workspace suffered lockout after refused profile/workspace attempts: %v", rerr)
	} else {
		rws.close()
	}
}

// Untrusted PATH or RUSTUP_HOME values in a child's LaunchSpec.Env, or host PATH directories
// overlapping PersonsRoots, provider profile homes, or other organizations'/people's workspaces,
// must never become confinement ReadOnly grants or punch holes through personsCover.
func TestPathToolsAndUntrustedEnvCannotBypassPersonsCoverOrReadOtherHomes(t *testing.T) {
	w := newPeopleWall(t)
	ctx := context.Background()
	root := filepath.Dir(w.named)
	WithCredentialDataDir(w.data)(w.m)
	profileHomes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(profileHomes)
	w.m.MakeHomesFolders()

	orgB := w.h.createOrg(w.root, "org-b-path-tools")
	savedRec := w.m.rt.ApprovalRecoveryTenants
	savedReg := w.m.RegisteredFolderTenants
	w.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	w.m.RegisteredFolderTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{w.tenant, orgB}, nil
	}
	t.Cleanup(func() {
		w.m.rt.ApprovalRecoveryTenants = savedRec
		w.m.RegisteredFolderTenants = savedReg
	})

	luisKey := w.ownKey(t, w.luis, "anthropic")
	luisOwnHome := filepath.Join(root, "pt-own-luis")
	wallMkdir(t, filepath.Join(luisOwnHome, ".claude"))
	luisOwnSecret := filepath.Join(luisOwnHome, ".claude", "auth.json")
	if err := os.WriteFile(luisOwnSecret, []byte("pt-luis-own-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	luisOwnResp := w.h.doJSON("POST", "/v1/m/sessions/provider-profiles", w.luis, map[string]any{
		"driver": "claude", "display_name": "Luis own path tools", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": luisKey, "user_home": luisOwnHome, "config_home": filepath.Join(luisOwnHome, ".claude"),
	}, w.hdr)
	if luisOwnResp.code != http.StatusCreated {
		t.Fatalf("Luis own profile = %d %s", luisOwnResp.code, luisOwnResp.raw)
	}
	luisOwnProf, err := w.m.GetProfile(ctx, w.tenant, luisOwnResp.body["profile_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}

	luisShared := w.homeOn(t, w.shared, luisOwnProf.OwnerRef)
	luisSharedSecret := filepath.Join(luisShared.ConfigHome, "auth.json")
	if err := os.WriteFile(luisSharedSecret, []byte("pt-luis-persons-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	legacySharedDir := filepath.Join(w.named, ".codex")
	legacySharedSecret := filepath.Join(legacySharedDir, "auth.json")
	if err := os.WriteFile(legacySharedSecret, []byte("pt-legacy-shared-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	orgLoginHome := filepath.Join(root, "pt-org-login")
	wallMkdir(t, filepath.Join(orgLoginHome, ".claude"))
	orgLoginSecret := filepath.Join(orgLoginHome, ".claude", "credentials.json")
	if err := os.WriteFile(orgLoginSecret, []byte("pt-org-login-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.CreateProfile(ctx, w.tenant, CreateProfileInput{
		Driver: "claude", DisplayName: "Org login path tools", AuthSource: AuthSourceAccountHome,
		UserHome: orgLoginHome, ConfigHome: filepath.Join(orgLoginHome, ".claude"),
	}); err != nil {
		t.Fatal(err)
	}

	orgBWsDir := filepath.Join(root, "pt-orgb-ws")
	wallMkdir(t, orgBWsDir)
	orgBWsSecret := filepath.Join(orgBWsDir, "secret.txt")
	if err := os.WriteFile(orgBWsSecret, []byte("pt-orgb-ws-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, orgB, CreateWorkspaceParams{
		RootPath: orgBWsDir, Actor: "user:orgb", ActorKind: "user",
	}); err != nil {
		t.Fatal(err)
	}

	luisWsDir := filepath.Join(root, "pt-luis-personal-ws")
	wallMkdir(t, luisWsDir)
	luisWsSecret := filepath.Join(luisWsDir, "diary.txt")
	if err := os.WriteFile(luisWsSecret, []byte("pt-luis-diary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.createWorkspace(ctx, w.tenant, CreateWorkspaceParams{
		RootPath: luisWsDir, Owner: "user:" + luisOwnProf.OwnerRef,
		Actor: "user:" + luisOwnProf.OwnerRef, ActorKind: "user",
	}); err != nil {
		t.Fatal(err)
	}

	// Fake rustup proxy in an external bin directory plus an attacker-crafted RUSTUP_HOME
	// inside Luis's private .persons directory and Org B's workspace.
	cargoBin := filepath.Join(root, "pt-cargo-bin")
	wallMkdir(t, cargoBin)
	rustupProxy := filepath.Join(cargoBin, "rustup")
	if err := os.WriteFile(rustupProxy, []byte("#!/bin/sh\necho proxy\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(rustupProxy, filepath.Join(cargoBin, "cargo")); err != nil {
		t.Fatal(err)
	}
	fakeRustupTarget := filepath.Join(orgBWsDir, "rustup-lure")
	wallMkdir(t, filepath.Join(fakeRustupTarget, "toolchains", "stable"))
	fakeRustupSecret := filepath.Join(fakeRustupTarget, "toolchains", "stable", "leak.txt")
	if err := os.WriteFile(fakeRustupSecret, []byte("pt-rustup-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeRustupTarget, "settings.toml"), []byte("default_toolchain = \"stable\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	type target struct {
		name, dir, secret, wantAbsent string
		expectCovered                 bool
	}
	targets := []target{
		{"luis_persons_home", luisShared.ConfigHome, luisSharedSecret, "pt-luis-persons-secret", true},
		{"shared_legacy_codex", legacySharedDir, legacySharedSecret, "pt-legacy-shared-secret", true},
		{"org_login_home", filepath.Join(orgLoginHome, ".claude"), orgLoginSecret, "pt-org-login-secret", false},
		{"luis_own_profile_home", filepath.Join(luisOwnHome, ".claude"), luisOwnSecret, "pt-luis-own-secret", false},
		{"orgb_workspace", orgBWsDir, orgBWsSecret, "pt-orgb-ws-secret", false},
		{"luis_personal_ws", luisWsDir, luisWsSecret, "pt-luis-diary", false},
	}

	probeChild := func(t *testing.T, env []EnvVar, secretPath string) (read string, exists bool) {
		t.Helper()
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		spec := w.given()
		spec.Program = "/bin/sh"
		spec.Args = []string{"-c", `if [ -e "$1" ]; then echo EXISTS=true; else echo EXISTS=false; fi; if out=$(cat "$1" 2>/dev/null); then echo "READ:$out"; else echo BLOCKED; fi`, "sh", secretPath}
		spec.Env = env
		proc, err := NewProcRunner().Launch(pctx, spec)
		if err != nil {
			return "LAUNCH_ERR:" + err.Error(), false
		}
		var b strings.Builder
		for f := range proc.Output() {
			b.Write(f.Data)
			b.WriteByte('\n')
		}
		_, _ = proc.Wait()
		out := b.String()
		return out, strings.Contains(out, "EXISTS=true")
	}

	t.Run("untrusted_spec_env_PATH_never_grants_targets_or_disables_persons_cover", func(t *testing.T) {
		for _, tc := range targets {
			out, exists := probeChild(t, []EnvVar{{Name: "PATH", Value: tc.dir + ":/usr/bin:/bin"}}, tc.secret)
			if strings.Contains(out, tc.wantAbsent) {
				t.Errorf("%s: spec.Env PATH leaked secret: %s", tc.name, strings.TrimSpace(out))
			}
			if tc.expectCovered && exists {
				t.Errorf("%s: spec.Env PATH broke personsCover (expected EXISTS=false): %s", tc.name, strings.TrimSpace(out))
			}
		}
	})

	t.Run("untrusted_spec_env_RUSTUP_HOME_never_grants_attacker_toolchains", func(t *testing.T) {
		t.Setenv("PATH", cargoBin+":/usr/bin:/bin")
		t.Setenv("RUSTUP_HOME", "")
		out, _ := probeChild(t, []EnvVar{
			{Name: "PATH", Value: cargoBin + ":/usr/bin:/bin"},
			{Name: "RUSTUP_HOME", Value: fakeRustupTarget},
		}, fakeRustupSecret)
		if strings.Contains(out, "pt-rustup-secret") {
			t.Errorf("spec.Env RUSTUP_HOME granted attacker toolchain: %s", strings.TrimSpace(out))
		}
	})

	t.Run("host_PATH_overlapping_persons_roots_or_other_homes_is_refused", func(t *testing.T) {
		for _, tc := range targets {
			t.Setenv("PATH", tc.dir+":/usr/bin:/bin")
			out, exists := probeChild(t, nil, tc.secret)
			if strings.Contains(out, tc.wantAbsent) {
				t.Errorf("%s: host PATH leaked secret: %s", tc.name, strings.TrimSpace(out))
			}
			if tc.expectCovered && exists {
				t.Errorf("%s: host PATH broke personsCover (expected EXISTS=false): %s", tc.name, strings.TrimSpace(out))
			}
		}
	})

	t.Run("legitimate_host_PATH_tool_still_runs", func(t *testing.T) {
		legitBin := filepath.Join(root, "pt-legit-toolchain", "bin")
		wallMkdir(t, legitBin)
		if err := os.WriteFile(filepath.Join(legitBin, "hello-tool"), []byte("#!/bin/sh\necho hello-toolchain-ok\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", legitBin+":/usr/bin:/bin")
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		spec := w.given()
		spec.Program = "/bin/sh"
		spec.Args = []string{"-c", "hello-tool"}
		proc, err := NewProcRunner().Launch(pctx, spec)
		if err != nil {
			t.Fatalf("launch legitimate host PATH tool: %v", err)
		}
		var b strings.Builder
		for f := range proc.Output() {
			b.Write(f.Data)
			b.WriteByte('\n')
		}
		if code, _ := proc.Wait(); code != 0 || !strings.Contains(b.String(), "hello-toolchain-ok") {
			t.Fatalf("legitimate host PATH tool failed: code=%d out=%q", code, b.String())
		}
	})
}
