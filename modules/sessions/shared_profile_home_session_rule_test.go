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
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// The rule a value handed to one session is kept by (shared_profile_home_session.go), over the
// kinds of value, the kinds of home and what finds a session's home afterwards.

// keyProfile makes another key-backed Claude Code profile: a person's own when owner names
// them, and with a HOME an administrator named when named is set.
func (f *sessionValueFixture) keyProfile(t *testing.T, name, owner, named string) ProviderProfile {
	t.Helper()
	rec := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: name, APIKey: testProviderKey, ownerPerson: owner,
	})
	in := CreateProfileInput{Driver: providerDriverClaude, DisplayName: name, AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref}
	if named != "" {
		in.UserHome, in.ConfigHome = named, filepath.Join(named, ".claude")
		if err := os.MkdirAll(in.ConfigHome, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return mustCreateProfile(t, f.m, f.tenant, in)
}

// loginProfile makes a Claude Code profile whose sign-in lives in its home: on the tool's own
// login (source AuthSourceAccountHome), or with no authorized source ("").
func (f *sessionValueFixture) loginProfile(t *testing.T, name, source string) ProviderProfile {
	t.Helper()
	configHome, userHome, _, _ := twoHomes(t)
	return mustCreateProfile(t, f.m, f.tenant, CreateProfileInput{
		Driver: providerDriverClaude, ConfigHome: configHome, UserHome: userHome, DisplayName: name, AuthSource: source,
	})
}

// The other kinds of handed value, as they look on a launch.
var (
	forwardVariable = func(p *CreateRunParams) { p.EnvAllow, p.MayUseSecretEnv = []string{"SESSION_VALUE_TEST_REGION"}, true }
	repositoryRead  = func(p *CreateRunParams) { p.GitRead = "github:acme/private" }
	managedSecret   = func(p *CreateRunParams) { p.Credentials = []string{"deploy-key"} }
	grantedSecret   = func(p *CreateRunParams) {
		p.grantedSecretEnv = []SecretEnvRef{{Env: "GRANTED_TOKEN", Secret: "env/granted", Grant: "grant-1", Host: "api.example"}}
	}
)

// The session's own home is the one it is found in afterwards: the row names it, and a stop
// and a resume, a read of its saved conversation and a move all prove that home. Nothing finds
// it by the launcher's home.
func TestASessionsOwnHomeIsWhereItIsFoundAgain(t *testing.T) {
	ctx := context.Background()
	for name, with := range map[string]func(*CreateRunParams){"an attached secret": attachSecret, "a forwarded variable": forwardVariable} {
		t.Run(name, func(t *testing.T) {
			f := newSessionValueFixture(t)
			actor := "user:" + model.NewID().String()
			_, plain := f.start(t, f.profile.Ref, actor, nil)
			plainHome, _ := homeOf(t, plain)
			run, first := f.start(t, f.profile.Ref, actor, with)
			home, config := homeOf(t, first)
			if home == plainHome {
				t.Fatalf("the session runs in its launcher's shared home %q", home)
			}
			rec, err := f.m.loadRun(ctx, f.tenant, run)
			if err != nil {
				t.Fatal(err)
			}
			if stored := storedProfileSnapshot(rec); stored.UserHome != home || stored.ConfigHome != config {
				t.Fatalf("the row names HOME %q and configuration home %q, want the session's own %q %q", stored.UserHome, stored.ConfigHome, home, config)
			}
			if !ranInSessionHome(f.tenant, rec) {
				t.Fatal("the row does not read as a session in a home of its own")
			}
			// The conversation readers prove the session's own home.
			if err := f.m.provenSourceHome(ctx, f.tenant, rec, storedProfileSnapshot(rec)); err != nil {
				t.Fatalf("the session's saved conversation is not found in its own home: %v", err)
			}
			// Stop and resume, twice, as a second message to a stopped session and a restart do:
			// the row alone says where it continues.
			for i := 0; i < 2; i++ {
				f.end(t, run, actor)
				if _, err := f.m.resumeRunAs(ctx, f.tenant, run, actor, string(model.ActorUser), "", true); err != nil {
					t.Fatalf("resume %d: %v", i+1, err)
				}
				again, againConfig := homeOf(t, f.fr.lastSpec())
				if again != home || againConfig != config {
					t.Fatalf("resume %d runs in HOME %q, want the session's own %q", i+1, again, home)
				}
				refuseReach(t, "the resumed session", f.fr.lastSpec(), plainHome)
			}
			// It is not carried into a home other sessions run in.
			f.end(t, run, actor)
			other := f.keyProfile(t, "Second organization key", "", "")
			_, err = f.m.moveRun(ctx, f.tenant, run, other.Ref, actor, string(model.ActorUser))
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusConflict {
				t.Fatalf("move of a session that ran in its own home = %v, want 409", err)
			}
			// Another run's reference does not prove this home.
			prof, err := f.m.GetProfile(ctx, f.tenant, f.profile.Ref)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.m.provenRunHomes(f.tenant, prof, storedProfileSnapshot(rec), runHomeOwner(rec), model.NewID().String()); !errors.Is(err, errUnprovenRunHome) {
				t.Fatalf("another session proving this session's home = %v, want an unproven home", err)
			}
		})
	}
}

// The table: each kind of handed value on each kind of home. Where the product lays the home
// out and the tool's sign-in is not in it, a launch handed a value of its own gets a home of
// its own, apart from the launcher's and from every other session's; a launch handed nothing
// of its own, or only a secret granted to its launcher (whose value stays in the server),
// shares the launcher's. Where the sign-in lives in the home, the home stays and the launch
// holds a place in it.
func TestSessionHomeByKindOfValueAndKindOfHome(t *testing.T) {
	ctx := context.Background()
	f := newSessionValueFixture(t)
	person := model.NewID().String()
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	homes := []struct {
		name    string
		profile ProviderProfile
		actor   string
		own     bool // a home of its own is possible
	}{
		{"a shared key profile, a person", f.profile, "user:" + person, true},
		{"a shared key profile, an agent", f.profile, "agent:" + model.NewID().String(), true},
		{"a shared key profile on a HOME an administrator named", f.keyProfile(t, "Named", "", named), "user:" + person, true},
		{"a person's own key profile", f.keyProfile(t, "Own key", person, ""), "user:" + person, true},
		{"a profile on the tool's own login", f.loginProfile(t, "Own login", AuthSourceAccountHome), "user:" + person, false},
		{"a profile with no authorized source", f.loginProfile(t, "Legacy", ""), "user:" + person, false},
	}
	values := []struct {
		name   string
		with   func(*CreateRunParams)
		handed bool
	}{
		{"nothing of its own", nil, false},
		{"a secret granted to its launcher", grantedSecret, false},
		{"an attached secret", attachSecret, true},
		{"a repository read credential", repositoryRead, true},
		{"a managed credential", managedSecret, true},
		{"a forwarded variable", forwardVariable, true},
	}
	settle := func(t *testing.T, profile ProviderProfile, actor string, with func(*CreateRunParams)) (CreateRunParams, string, *homeHold) {
		t.Helper()
		p := sessionValueParams(profile.Ref, actor, with)
		if err := f.m.resolveLaunchProfileInto(ctx, f.tenant, &p); err != nil {
			t.Fatalf("launch on %s: %v", profile.Ref, err)
		}
		run := model.NewID().String()
		hold, err := f.m.settleSessionHome(ctx, f.tenant, run, &p)
		if err != nil {
			t.Fatalf("settle the home of a launch on %s: %v", profile.Ref, err)
		}
		t.Cleanup(hold.release)
		return p, run, hold
	}
	for _, h := range homes {
		for _, v := range values {
			t.Run(h.name+"/"+v.name, func(t *testing.T) {
				shared, _, sharedHold := settle(t, h.profile, h.actor, nil)
				sharedHold.release()
				p, run, hold := settle(t, h.profile, h.actor, v.with)
				defer hold.release()
				prof, err := f.m.GetProfile(ctx, f.tenant, h.profile.Ref)
				if err != nil {
					t.Fatal(err)
				}
				owner := launchHomeOwner(p)
				if err := f.m.provenRunHomes(f.tenant, prof, *p.ProviderHome, owner, run); err != nil {
					t.Fatalf("the home the launch was given is not proven for its run: %v", err)
				}
				if !v.handed || !h.own {
					if p.ProviderHome.UserHome != shared.ProviderHome.UserHome || p.ProviderHome.ConfigHome != shared.ProviderHome.ConfigHome {
						t.Fatalf("the launch runs in %q, want the home its launcher's sessions share %q", p.ProviderHome.UserHome, shared.ProviderHome.UserHome)
					}
					if hold == nil {
						t.Fatal("a launch in a shared home holds no place in it")
					}
					return
				}
				if hold != nil {
					t.Fatal("a launch in a home of its own holds a place in a shared one")
				}
				home, config := p.ProviderHome.UserHome, p.ProviderHome.ConfigHome
				if foreign := shared.ProviderHome.UserHome; home == foreign || pathsOverlap(home, foreign) {
					t.Fatalf("the launch's own home %q reaches the home its launcher's other sessions run in, %q", home, foreign)
				}
				for _, dir := range []string{home, config} {
					if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
						t.Fatalf("home %q = %v, %v; want a private directory (0700)", dir, info, err)
					}
				}
				// <persons folder>/<tenant>/.session-<digest>/profile-homes/<profile>
				if filepath.Base(home) != h.profile.Ref || filepath.Base(filepath.Dir(home)) != accounthome.ProfileHomesDir ||
					!strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(home))), ".session-") ||
					filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(home))))) != accounthome.PersonsDir {
					t.Fatalf("the launch's own home %q is not a session's entry of a persons folder", home)
				}
				// What its child is granted reaches nothing of the shared home, and the reverse.
				p.WorkspaceDir, shared.WorkspaceDir = t.TempDir(), t.TempDir()
				refuseReach(t, "the session with a value of its own", f.m.childSpec(p, childDecision{}), shared.ProviderHome.UserHome)
				refuseReach(t, "its launcher's other session", f.m.childSpec(shared, childDecision{}), home)
				// A second such launch gets another home.
				q, _, _ := settle(t, h.profile, h.actor, v.with)
				if q.ProviderHome.UserHome == home || pathsOverlap(q.ProviderHome.UserHome, home) {
					t.Fatalf("two sessions handed a value of their own share %q", home)
				}
				// A launch that continues a conversation of the launcher's home runs where it is.
				imp, _, impHold := settle(t, h.profile, h.actor, func(p *CreateRunParams) {
					v.with(p)
					p.ImportConversationID = moveTestSID
				})
				if imp.ProviderHome.UserHome != shared.ProviderHome.UserHome || impHold == nil {
					t.Fatalf("a launch continuing a conversation runs in %q with place %v, want the launcher's home %q and a place in it",
						imp.ProviderHome.UserHome, impHold, shared.ProviderHome.UserHome)
				}
			})
		}
	}
}

// Where the tool's sign-in lives in the home, the home cannot be one session's own. The
// sessions running there are then all handed the same: a session handed a value of its own
// starts only while no session handed anything else runs there, a session handed nothing of
// its own does not start beside it, each refusal says why, and the home is the others' again
// once the session ended and its tool's files were masked.
func TestAHomeThatHoldsTheSignInRunsOnlySessionsHandedTheSame(t *testing.T) {
	ctx := context.Background()
	for _, source := range []string{AuthSourceAccountHome, ""} {
		t.Run("source "+source, func(t *testing.T) {
			f := newSessionValueFixture(t)
			prof := f.loginProfile(t, "Sign-in in the home", source)
			actor := "user:" + model.NewID().String()
			refused := func(with func(*CreateRunParams), want *runErr) {
				t.Helper()
				before := launchCount(f.fr)
				_, err := f.m.createRun(ctx, f.tenant, sessionValueParams(prof.Ref, actor, with))
				if !errors.Is(err, want) || want.status != http.StatusConflict {
					t.Fatalf("launch = %v, want 409 %q", err, want.msg)
				}
				if launchCount(f.fr) != before {
					t.Fatal("a refused launch started a child")
				}
			}

			plainRun, plain := f.start(t, prof.Ref, actor, nil)
			plainHome, _ := homeOf(t, plain)
			if plainHome != prof.UserHome {
				t.Fatalf("a session on the profile runs in %q, want the profile's home %q", plainHome, prof.UserHome)
			}
			// A session with nothing of its own is running: one handed a secret waits for it.
			refused(attachSecret, errOwnValueHomeInUse)
			f.end(t, plainRun, actor)

			handedRun, handed := f.start(t, prof.Ref, actor, attachSecret)
			if home, _ := homeOf(t, handed); home != prof.UserHome {
				t.Fatalf("the session with the secret runs in %q, want the profile's home %q, where the sign-in is", home, prof.UserHome)
			}
			// While it runs: nothing of another kind starts beside it, a new one or a stopped one.
			refused(nil, errHomeHeldForOwnValue)
			refused(forwardVariable, errOwnValueHomeInUse)
			if _, err := f.m.resumeRunAs(ctx, f.tenant, plainRun, actor, string(model.ActorUser), "", true); !errors.Is(err, errHomeHeldForOwnValue) {
				t.Fatalf("resume of a session with nothing of its own beside one with a secret = %v, want 409 %q", err, errHomeHeldForOwnValue.msg)
			}
			// One handed the same starts: it holds nothing the other does not.
			sameRun, _ := f.start(t, prof.Ref, actor, attachSecret)
			f.end(t, sameRun, actor)
			refused(nil, errHomeHeldForOwnValue)

			// It ended and its tool's files were masked: the home is the others' again.
			f.end(t, handedRun, actor)
			if _, err := f.m.resumeRunAs(ctx, f.tenant, plainRun, actor, string(model.ActorUser), "", true); err != nil {
				t.Fatalf("resume once the session with the secret ended: %v", err)
			}
			// And the session with the secret waits in turn, on a resume as on a start.
			if _, err := f.m.resumeRunAs(ctx, f.tenant, handedRun, actor, string(model.ActorUser), "", true); !errors.Is(err, errOwnValueHomeInUse) {
				t.Fatalf("resume of the session with the secret beside another = %v, want 409 %q", err, errOwnValueHomeInUse.msg)
			}
			f.end(t, plainRun, actor)
			if _, err := f.m.resumeRunAs(ctx, f.tenant, handedRun, actor, string(model.ActorUser), "", true); err != nil {
				t.Fatalf("resume of the session with the secret once it is alone: %v", err)
			}
		})
	}
}

// A launch that did not start a session holds no place: a refused or failed launch leaves the
// home to the others.
func TestALaunchThatStartsNoSessionHoldsNoPlaceInItsHome(t *testing.T) {
	ctx := context.Background()
	f := newSessionValueFixture(t)
	prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
	actor := "user:" + model.NewID().String()
	f.fr.failNextLaunch(errors.New("the tool did not start"))
	if _, err := f.m.createRun(ctx, f.tenant, sessionValueParams(prof.Ref, actor, attachSecret)); err == nil {
		t.Fatal("a launch whose tool did not start reported a session")
	}
	f.fr.failNextLaunch(nil)
	run, _ := f.start(t, prof.Ref, actor, nil)
	f.end(t, run, actor)
	f.m.rt.homes.mu.Lock()
	left := len(f.m.rt.homes.runs)
	f.m.rt.homes.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d homes are still held with no session running", left)
	}
}

// An engine that stops with sessions running, as a package update does, brings them back at
// its next start. A session in a home of its own comes back in that home, by its row alone,
// and its launcher's other session in the launcher's own: neither is given the other's.
func TestAnEngineRestartResumesASessionInItsOwnHome(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	f := newSessionValueFixture(t, WithSessionWorkspaceRoot(root))
	f.m.QueuedCredentialCapture = sealCredential
	launcher := model.NewID()
	launch := func(sid string, with func(*CreateRunParams)) (string, string) {
		t.Helper()
		f.fr.initSID = sid
		p := sessionValueParams(f.profile.Ref, "user:"+launcher.String(), with)
		p.queuedCredential = launchCredential(launcher)
		run, err := createRestartableTestRun(t, f.m, ctx, f.tenant, p)
		if err != nil {
			t.Fatalf("launch %s: %v", sid, err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := f.m.getRun(ctx, f.tenant, run.RunRef); return d.ClaudeSessionID == sid })
		home, _ := homeOf(t, f.fr.lastSpec())
		return run.RunRef, home
	}
	plainRun, plainHome := launch("restart-plain", nil)
	handedRun, handedHome := launch("restart-handed", attachSecret)
	if handedHome == plainHome {
		t.Fatalf("the session with the secret runs in its launcher's shared home %q", plainHome)
	}
	if err := f.m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	before := launchCount(f.fr)
	f.fr.initSID = ""

	restarted := restartModule(t, f.m, f.st, f.tenant, WithSessionWorkspaceRoot(root), WithConfinement([]string{f.data}, false),
		WithRunner(f.fr), WithCredentialSource(staticCred()), WithProviderSecretVault(f.vault))
	restarted.UseProfileHomesRoot(filepath.Join(f.data, "profile-homes"))
	restarted.UseAccountsRoot(filepath.Join(f.data, "accounts"))
	restarted.WorkAuthorizer = allowRunAdmin{} // the launcher may still give its session its secret
	if err := restarted.Start(ctx); err != nil {
		t.Fatalf("restart = %v", err)
	}
	for _, ref := range []string{plainRun, handedRun} {
		waitFor(t, "run "+ref+" running again", func() bool {
			d, err := restarted.getRun(ctx, f.tenant, ref)
			return err == nil && d.ProcessState == stateRunning
		})
	}
	restarted.rt.approvalWG.Wait()
	f.fr.mu.Lock()
	specs := append([]LaunchSpec(nil), f.fr.specs[before:]...)
	f.fr.mu.Unlock()
	if len(specs) != 2 {
		t.Fatalf("the restarted engine launched %d children, want the two sessions", len(specs))
	}
	resumedIn := map[string]LaunchSpec{}
	for _, spec := range specs {
		resumedIn[spec.RunRef] = spec
	}
	for ref, want := range map[string]string{plainRun: plainHome, handedRun: handedHome} {
		spec, ok := resumedIn[ref]
		if !ok {
			t.Fatalf("the restarted engine did not launch %s again", ref)
		}
		if home, _ := homeOf(t, spec); home != want {
			t.Fatalf("after the restart %s runs in HOME %q, want the home it ran in before, %q", ref, home, want)
		}
	}
	if got, _ := specEnvValue(resumedIn[handedRun], "GITHUB_TOKEN"); got != secretCanary {
		t.Fatalf("after the restart the session's GITHUB_TOKEN = %q, want its secret", got)
	}
	refuseReach(t, "the launcher's other session, after the restart", resumedIn[plainRun], handedHome)
	refuseReach(t, "the session with the secret, after the restart", resumedIn[handedRun], plainHome)
}

// A session that is deleted takes the home of its own with it, by the retirement that removes
// a removed person's homes: nobody resumes it any more. The home of the session's terminals,
// in the same entry of the persons folder, stays, and so does its launcher's home for the
// profile, also when a session that ran there is deleted.
func TestADeletedSessionTakesItsOwnHomeWithIt(t *testing.T) {
	ctx := context.Background()
	f := newSessionValueFixture(t)
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("kept by the tool\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(run, actor string) {
		t.Helper()
		f.end(t, run, actor)
		if _, err := f.m.cleanupRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
			t.Fatalf("release %s: %v", run, err)
		}
		if err := f.m.deleteRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
			t.Fatalf("delete %s: %v", run, err)
		}
	}
	for name, profile := range map[string]ProviderProfile{
		"under the accounts root":             f.profile,
		"under a HOME an administrator named": f.keyProfile(t, "Named", "", named),
	} {
		t.Run(name, func(t *testing.T) {
			actor := "user:" + model.NewID().String()
			plainRun, plain := f.start(t, profile.Ref, actor, nil)
			_, plainConfig := homeOf(t, plain)
			run, handed := f.start(t, profile.Ref, actor, attachSecret)
			home, config := homeOf(t, handed)
			entry := filepath.Dir(filepath.Dir(home))
			ownHistory, sharedHistory := filepath.Join(config, "history.jsonl"), filepath.Join(plainConfig, "history.jsonl")
			terminals := filepath.Join(entry, accounthome.UserDir, "notes.txt")
			for _, path := range []string{ownHistory, sharedHistory, terminals} {
				write(path)
			}

			remove(run, actor)
			if _, err := os.Lstat(filepath.Dir(home)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the deleted session's own home is still there: %q (%v)", home, err)
			}
			if _, err := os.Stat(terminals); err != nil {
				t.Fatalf("the home of the session's terminals went with its tool home: %v", err)
			}
			if _, err := os.Stat(sharedHistory); err != nil {
				t.Fatalf("the launcher's home for the profile was touched: %v", err)
			}
			// With no home of its terminals beside it, the session's whole entry goes.
			bare, bareLaunch := f.start(t, profile.Ref, actor, attachSecret)
			bareHome, bareConfig := homeOf(t, bareLaunch)
			write(filepath.Join(bareConfig, "history.jsonl"))
			remove(bare, actor)
			if bareEntry := filepath.Dir(filepath.Dir(bareHome)); bareEntry == entry {
				t.Fatalf("two sessions share the entry %q", entry)
			} else if _, err := os.Lstat(bareEntry); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the deleted session's entry, holding nothing else, is still there: %q (%v)", bareEntry, err)
			}
			// A session that ran in its launcher's home leaves that home where it is.
			remove(plainRun, actor)
			if _, err := os.Stat(sharedHistory); err != nil {
				t.Fatalf("deleting a session removed its launcher's home for the profile: %v", err)
			}
		})
	}
}

// A launch that waits for an approval is stored with the home it will run in, and runs in it
// once approved: the session's own, for a launch handed a value of its own.
func TestAQueuedLaunchRunsInTheHomeItWasStoredWith(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gate := &controlledLaunchApproval{}
	fr := &fakeRunner{}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithConfinement([]string{data}, false), WithRunner(fr),
		WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()), WithLaunchGate(gate))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Organization key"))
	shared := true
	if _, err := m.PatchProviderRecord(context.Background(), tenant, rec.Ref, ProviderRecordPatch{Shared: &shared, Actor: testActor()}); err != nil {
		t.Fatal(err)
	}
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: providerDriverClaude, DisplayName: "Organization", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	queued := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": prof.Ref, "name": "queued", "transport": "stream-json", "env_allow": []string{"SESSION_VALUE_TEST_REGION"},
	}, tenantHdr(tenant))
	ref, _ := queued.body["run_ref"].(string)
	if queued.code != http.StatusAccepted || ref == "" || launchCount(fr) != 0 {
		t.Fatalf("launch = %d %s (launches %d); want 202 waiting for its approval", queued.code, queued.raw, launchCount(fr))
	}
	row, err := m.loadRun(context.Background(), tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	stored := storedProfileSnapshot(row)
	if !ranInSessionHome(tenant, row) {
		t.Fatalf("the waiting launch is stored on %q, want a home of its own", stored.UserHome)
	}
	gate.approved.Store(true)
	waitFor(t, "the approved launch to start", func() bool { return launchCount(fr) == 1 })
	if home, config := homeOf(t, fr.lastSpec()); home != stored.UserHome || config != stored.ConfigHome {
		t.Fatalf("the approved launch runs in %q, want the home it was stored with %q", home, stored.UserHome)
	}
}

// What a launch is handed of its own is named the same for two launches handed the same, in
// any order, and differently for any other.
func TestHandedOwnValuesNamesWhatALaunchIsHanded(t *testing.T) {
	both := func(p *CreateRunParams) { attachSecret(p); forwardVariable(p); repositoryRead(p); managedSecret(p) }
	reordered := func(p *CreateRunParams) { managedSecret(p); repositoryRead(p); forwardVariable(p); attachSecret(p) }
	name := func(with func(*CreateRunParams)) string {
		return handedOwnValues(sessionValueParams("p", "user:u", with))
	}
	if name(nil) != "" || name(grantedSecret) != "" {
		t.Fatalf("a launch handed nothing of its own is named %q and %q", name(nil), name(grantedSecret))
	}
	if name(both) == "" || name(both) != name(reordered) {
		t.Fatalf("two launches handed the same are named %q and %q", name(both), name(reordered))
	}
	seen := map[string]string{}
	for kind, with := range map[string]func(*CreateRunParams){
		"secret": attachSecret, "variable": forwardVariable, "repository": repositoryRead, "credential": managedSecret, "all": both,
		"another secret": func(p *CreateRunParams) {
			p.SecretEnv = []SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/other"}}
		},
	} {
		got := name(with)
		if other, dup := seen[got]; dup || got == "" {
			t.Fatalf("%s is named %q, as %s is", kind, got, other)
		}
		seen[got] = kind
	}
}
