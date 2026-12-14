// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// waitingChild starts, through the sessions runner, a confined child of Bruno's given only folder,
// with the engine's roots of people's homes as Module.launch hands them, that waits for
// <folder>/go and then reports, for each path, whether it exists in its view (stat).
func waitingChild(t *testing.T, m *Module, folder string, paths []string) (func() string, context.CancelFunc) {
	t.Helper()
	spec := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Person:      personOf("tenant-acme", "bruno", "user:bruno"),
		Confinement: m.sessionConfinement(folder, nil, PresetNone), PersonsRoots: m.PersonsRoots()}
	script := `while [ ! -e "$GO" ]; do sleep 0.05; done; for p in "$@"; do if [ -e "$p" ]; then echo "reached $p"; else echo "absent $p"; fi; done`
	spec.Program, spec.Args = "/bin/sh", append([]string{"-c", script, "probe"}, paths...)
	spec.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}, {Name: "GO", Value: filepath.Join(folder, "go")}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("Bruno's child: %v", err)
	}
	return func() string {
		if err := os.WriteFile(filepath.Join(folder, "go"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		code, err := proc.Wait()
		if code != 0 || err != nil {
			t.Fatalf("Bruno's child exited %d: %v\n%s", code, err, out.String())
		}
		return out.String()
	}, cancel
}

// A FRESH SERVER'S FOLDERS OF HOMES ARE COVERED FOR A CHILD STARTED BEFORE ANYBODY'S FIRST HOME.
//
// The review's attack: on a fresh server of two people (no own-key profile, no tool sign-in, no
// skills session yet) Bruno opens a terminal or a long session; then Ana adds her own-key profile,
// the organization signs a tool in and a skills session starts. Bruno's running child must not
// find any of those homes, by path, in the three folders of homes. Control: the folders made by
// hand before the child starts.
func TestAHomesFolderMadeAfterAChildStartedHidesItsHomes(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	for _, made := range []string{"by hand before", "by the engine as it binds them, before"} {
		t.Run("folders made "+made+" the child starts", func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(root, "data")
			folder := filepath.Join(root, "folders", "eng")
			for _, dir := range []string{folder, filepath.Join(data, "accounts")} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(made, "by hand") {
				for _, dir := range DataDirHomesFolders(data) {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			}
			m := New(WithConfinement([]string{"/etc/olivares", data}, true), WithCredentialDataDir(data))
			m.UseAccountsRoot(filepath.Join(data, "accounts"))
			m.UseProfileHomesRoot(filepath.Join(data, ProfileHomesDirName))
			m.UseToolLoginsRoot(filepath.Join(data, ToolLoginsDirName))
			m.rt.sessionSkillHomesRoot = filepath.Join(data, SessionSkillHomesDirName) // as UseSessionSkills binds it
			m.nameHomesFolder(m.rt.sessionSkillHomesRoot)
			m.startPersonsRoots(context.Background()) // production startup prepares the homes folders before any child starts
			for _, dir := range DataDirHomesFolders(data) {
				info, err := os.Stat(dir)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
					t.Fatalf("homes folder %s not prepared 0700 by startPersonsRoots: info=%v err=%v", dir, info, err)
				}
			}
			serverOfPeople(t, nil, 2)
			anaHome := filepath.Join(data, ProfileHomesDirName, "ppf_ana")
			anaCred := filepath.Join(anaHome, ".claude", ".credentials.json")
			otherLogin := filepath.Join(data, ToolLoginsDirName, "tenant-other", "claude")
			anaSession := filepath.Join(data, SessionSkillHomesDirName, "sess-ana", "home")
			finish, cancel := waitingChild(t, m, folder, []string{anaHome, anaCred, otherLogin, anaSession})
			defer cancel()
			for _, dir := range []string{filepath.Dir(anaCred), otherLogin, anaSession} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(anaCred, []byte("ana's"), 0o600); err != nil {
				t.Fatal(err)
			}
			out := finish()
			t.Logf("Bruno's child, folders made %s it started:\n%s", made, out)
			if strings.Contains(out, "reached ") {
				t.Errorf("Bruno's child finds, by stat, homes made after it started in the folders of homes (%s)", made)
			}
		})
	}
}

// AN EDITOR DOES NOT NAME ANOTHER PERSON'S OWN-KEY HOME, OR ANY HOME OF THE SERVER'S FOLDERS OF
// HOMES, FOR A PROFILE OF THEIR OWN.
//
// The review's attack: Ivan (editor) saves a profile on his own key whose user_home is Luis's
// own-key HOME (<data>/profile-homes/<Luis's profile>), with a configuration home of his own or
// with Luis's under another driver; and the same with a HOME in the sessions' private HOMEs or in
// another organization's tool logins. Each is refused with 422, whatever the driver, naming the
// folder; nothing is saved.
func TestAnEditorDoesNotNameAHomeOfTheServersFoldersOfHomes(t *testing.T) {
	f := newLaunchPeople(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	ivanConf := filepath.Join(root, "ivan", ".codex")
	skills := filepath.Join(data, SessionSkillHomesDirName)
	logins := filepath.Join(data, ToolLoginsDirName)
	anaSession := filepath.Join(skills, "sess-ana", "home")
	otherLogin := filepath.Join(logins, "tenant-other", "codex")
	for _, dir := range []string{ivanConf, anaSession, otherLogin} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.m.UseToolLoginsRoot(logins)
	f.m.rt.sessionSkillHomesRoot = skills
	f.m.nameHomesFolder(skills)
	serverOfPeople(t, nil, 2)
	luisKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luis, map[string]any{
		"kind": "openai", "display_name": "Luis's key", "api_key": testProviderKey}, f.hdr)
	luisMade := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.luis, map[string]any{
		"driver": "codex", "display_name": "Luis's", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": luisKey.body["provider_ref"]}, f.hdr)
	if luisMade.code != http.StatusCreated {
		t.Fatalf("Luis's own-key profile = %d %s", luisMade.code, luisMade.raw)
	}
	luis, err := f.m.GetProfile(context.Background(), f.tenant, luisMade.body["profile_ref"].(string))
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]any{}
	for _, kind := range []string{"openai", "anthropic"} {
		k := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
			"kind": kind, "display_name": "Ivan's " + kind, "api_key": testProviderKey}, f.hdr)
		if k.code != http.StatusCreated {
			t.Fatalf("Ivan adds his %s key = %d %s", kind, k.code, k.raw)
		}
		keys[kind] = k.body["provider_ref"]
	}
	for _, c := range []struct {
		name, driver, kind, userHome, configHome, folder string
	}{
		{"Luis's own-key HOME, Ivan's own configuration home", "codex", "openai", luis.UserHome, ivanConf, filepath.Dir(luis.UserHome)},
		{"Luis's own-key HOME and configuration home, another driver", "claude", "anthropic", luis.UserHome, luis.ConfigHome, filepath.Dir(luis.UserHome)},
		{"a session's private HOME", "codex", "openai", anaSession, ivanConf, skills},
		{"another organization's tool login", "codex", "openai", otherLogin, ivanConf, logins},
	} {
		made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.ivan, map[string]any{
			"driver": c.driver, "display_name": "Ivan's " + c.name, "auth_source": AuthSourceManagedInjection,
			"provider_record_ref": keys[c.kind], "user_home": c.userHome, "config_home": c.configHome}, f.hdr)
		if made.code != http.StatusUnprocessableEntity || !strings.Contains(made.raw, c.folder) {
			t.Errorf("%s: Ivan's profile = %d %s, want 422 naming %s", c.name, made.code, made.raw, c.folder)
		}
	}
	// Luis's own profile keeps its own HOME: the rule refuses nobody their own.
	if o := f.m.peoplesHomesOverlap(luis); o != nil {
		t.Errorf("Luis's own profile is judged over its own home: %+v", o)
	}

	// A profile of Ivan's that an earlier release stored on Luis's own-key HOME: olivares doctor's
	// reader lists it (and nothing of Luis's own), and a launch on it is refused.
	// Claude, which this fixture runs: the launch reaches the homes' check.
	ivanOwn, ivanClaude := filepath.Join(root, "ivan", "home"), filepath.Join(root, "ivan", ".claude")
	for _, dir := range []string{ivanOwn, ivanClaude} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ok := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.ivan, map[string]any{
		"driver": "claude", "display_name": "Ivan's, stored by 1.0.1", "auth_source": AuthSourceManagedInjection,
		"provider_record_ref": keys["anthropic"], "user_home": ivanOwn, "config_home": ivanClaude}, f.hdr)
	if ok.code != http.StatusCreated {
		t.Fatalf("Ivan's own profile = %d %s", ok.code, ok.raw)
	}
	ref := ok.body["profile_ref"].(string)
	ctx := context.Background()
	if err := f.m.Data.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		rec, err := findProfileRec(ctx, sc, ref)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec[colPPUserHome] = luis.UserHome
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	found, err := StoredHomesOverPeoplesHomes(ctx, filepath.Dir(f.m.profileHomesRoot), []model.TenantID{f.tenant}, f.m.Data.View)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Profile != ref || found[0].Home != luis.UserHome || !strings.Contains(found[0].Clause, "another profile's home") {
		t.Errorf("olivares doctor's listing = %+v, want Ivan's stored profile on Luis's home alone", found)
	}
	stored, err := f.m.GetProfile(ctx, f.tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.snapshotForLaunch(f.tenant, stored, stored.EnvironmentRef); err == nil || !strings.Contains(err.Error(), "retires the profile") {
		t.Errorf("a launch on Ivan's stored profile on Luis's home = %v, want the refusal with the way out", err)
	}
}

// A profile an earlier release stored with a home in a folder of homes not its own is refused
// at every launch and resume (snapshotForLaunch), whatever its driver; its own home is not.
func TestAStoredProfileInAFolderOfHomesIsNotLaunched(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := DataDirHomesFolders(data)
	m := New()
	m.UseProfileHomesRoot(folders[0])
	m.UseToolLoginsRoot(folders[1])
	m.rt.sessionSkillHomesRoot = folders[2]
	m.nameHomesFolder(folders[2])
	// Real profile references: a profile's own home is judged by its reference (validProfileRef).
	ivan, luis := profileRefPrefix+string(model.NewID()), profileRefPrefix+string(model.NewID())
	for _, c := range []struct {
		name    string
		prof    ProviderProfile
		refused bool
	}{
		{"another profile's own-key HOME", ProviderProfile{Ref: ivan, Tenant: "tenant-acme", Driver: "claude", AuthSource: AuthSourceManagedInjection, OwnerRef: "ivan",
			UserHome: filepath.Join(folders[0], luis), ConfigHome: filepath.Join(data, "ivan", ".claude")}, true},
		{"a session's private HOME", ProviderProfile{Ref: ivan, Tenant: "tenant-acme", Driver: "opencode", AuthSource: AuthSourceAccountHome,
			UserHome: filepath.Join(folders[2], "sess-1", "home"), ConfigHome: filepath.Join(folders[2], "sess-1", "home", ".config", "opencode")}, true},
		{"another organization's tool login", ProviderProfile{Ref: ivan, Tenant: "tenant-acme", Driver: "codex", AuthSource: AuthSourceAccountHome,
			UserHome: filepath.Join(data, "ivan"), ConfigHome: filepath.Join(folders[1], "tenant-other", "codex", ".codex")}, true},
		{"its own product HOME", ProviderProfile{Ref: ivan, Tenant: "tenant-acme", Driver: "claude", AuthSource: AuthSourceManagedInjection, OwnerRef: "ivan",
			UserHome: filepath.Join(data, "ivan"), ConfigHome: filepath.Join(folders[0], ivan, ".claude")}, false},
		{"its organization's own tool login", ProviderProfile{Ref: ivan, Tenant: "tenant-acme", Driver: "codex", AuthSource: AuthSourceAccountHome,
			UserHome: filepath.Join(data, "ivan"), ConfigHome: filepath.Join(folders[1], "tenant-acme", "codex", ".codex")}, false},
	} {
		o := m.peoplesHomesOverlap(c.prof)
		if (o != nil) != c.refused {
			t.Errorf("%s: overlap %+v, want refused=%v", c.name, o, c.refused)
			continue
		}
		if o != nil && !strings.Contains(errStoredHomeOverPeoplesHomes(o).Error(), "retires the profile") {
			t.Errorf("%s: the launch refusal names no way out: %v", c.name, errStoredHomeOverPeoplesHomes(o))
		}
	}
}

// A HOMES FOLDER THIS HOST CANNOT COVER (A STALE SELINUX LABEL) STOPS ONLY THE LAUNCHES THAT KEEP A
// HOME IN IT.
//
// The own-key profile homes folder keeps a label the mount helper may not mount on (a relabel
// interrupted, a hand chcon, a restore that dropped labels); the probe stands for that host. A
// child given nothing there starts on a server of two people and its run names the folder and the
// cause; a child given Ana's own-key home there is refused with 502 naming restorecon; on a server
// of one person it starts.
func TestAHomesFolderTheHostCannotCoverRefusesOnlyTheLaunchesThatKeepAHomeThere(t *testing.T) {
	saved := probeCover
	probeCover = func(dir string) error {
		if filepath.Base(dir) == ProfileHomesDirName {
			return errors.New("permission denied (a simulated stale SELinux label)")
		}
		return saved(dir)
	}
	t.Cleanup(func() { probeCover = saved })
	w := newPeopleWall(t)
	homes := filepath.Join(w.data, ProfileHomesDirName)
	w.m.UseProfileHomesRoot(homes)
	w.m.MakeHomesFolders()
	anaID := newProfileRef()
	ana := filepath.Join(homes, anaID)
	if err := os.MkdirAll(filepath.Join(ana, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	state, err := startsTrue(w.given())
	if err != nil {
		t.Fatalf("a server of two people, a child given nothing there: %v", err)
	}
	if !strings.Contains(state.Reason, homes) || !strings.Contains(state.Reason, "the mount helper was refused on it") {
		t.Errorf("the child's run reason %q does not name %s and the refused mount helper", state.Reason, homes)
	}
	session := w.given()
	session.Confinement = w.m.sessionConfinement(w.folder, &ProviderHomeSnapshot{ProfileID: anaID, ConfigHome: filepath.Join(ana, ".claude"), UserHome: ana}, PresetAsk)
	_, err = startsTrue(session)
	wantRefused(t, "Ana's session in her own-key home", err, http.StatusBadGateway, homes, "the mount helper was refused on it", "restorecon")
	serverOfPeople(t, nil, 1)
	if _, err := startsTrue(session); err != nil {
		t.Errorf("a server of one person: %v", err)
	}
}
