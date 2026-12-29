// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// A value handed to one session stays in that session.
//
// Every session a person starts on a provider profile ran in one home, so what a tool wrote
// of a value handed to one of them (its conversation, its history) lay in reach of the
// person's other sessions there while both ran. A launch handed a value of its own now runs in
// a home of its own; where the home cannot be the session's own, the sessions running in it
// are all handed the same.

// sessionValueFixture is a node with a shared key-backed Claude Code profile, a runner that
// records each launch, and a vault holding one secret that agents use.
type sessionValueFixture struct {
	*sharedProfileFixture
	fr    *fakeRunner
	vault *fakeVault
}

func newSessionValueFixture(t *testing.T, opts ...Option) *sessionValueFixture {
	t.Helper()
	vault := newFakeVault()
	fr := &fakeRunner{}
	base := []Option{WithRunner(fr), WithCredentialSource(staticCred()), WithProviderSecretVault(vault)}
	f := newSharedProfileFixture(t, providerDriverClaude, append(base, opts...)...)
	vault.mu.Lock()
	vault.values[f.tenant.String()+"|env/github"] = secretCanary
	vault.mu.Unlock()
	return &sessionValueFixture{sharedProfileFixture: f, fr: fr, vault: vault}
}

// params is a launch on profile by actor, as the API makes it.
func sessionValueParams(profile, actor string, with func(*CreateRunParams)) CreateRunParams {
	p := CreateRunParams{
		ProviderProfileRef: profile, Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: actor, ActorKind: model.ActorUser,
	}
	if strings.HasPrefix(actor, "agent:") {
		p.ActorKind, p.AgentRef = model.ActorAgent, actor
	}
	if with != nil {
		with(&p)
	}
	return p
}

// start launches a session and returns its run and what its child was given.
func (f *sessionValueFixture) start(t *testing.T, profile, actor string, with func(*CreateRunParams)) (string, LaunchSpec) {
	t.Helper()
	before := launchCount(f.fr)
	dto, err := f.m.createRun(context.Background(), f.tenant, sessionValueParams(profile, actor, with))
	if err != nil || launchCount(f.fr) != before+1 {
		t.Fatalf("launch by %s on %s: %v (launches %d, were %d)", actor, profile, err, launchCount(f.fr), before)
	}
	return dto.RunRef, f.fr.lastSpec()
}

// end stops run and waits until its end was handled: its tool's files masked, its place in
// its home given back.
func (f *sessionValueFixture) end(t *testing.T, run, actor string) {
	t.Helper()
	lr, ok := f.m.rt.getLive(f.tenant, run)
	if !ok {
		t.Fatalf("%s is not running", run)
	}
	if _, err := f.m.stopRun(context.Background(), f.tenant, run, actor, string(model.ActorUser)); err != nil {
		t.Fatalf("stop %s: %v", run, err)
	}
	select {
	case <-lr.finalizedCh:
	case <-time.After(testHangBound):
		t.Fatalf("the end of %s was not handled", run)
	}
}

// homeOf is the HOME and the Claude Code configuration home a child was given.
func homeOf(t *testing.T, spec LaunchSpec) (userHome, configHome string) {
	t.Helper()
	env := envMap(spec.Env)
	if env[envUserHome] == "" || env[envClaudeConfigDir] == "" {
		t.Fatalf("the launch names no HOME or no %s: %v", envClaudeConfigDir, env)
	}
	return env[envUserHome], env[envClaudeConfigDir]
}

// refuseReach fails when a grant of spec reaches path.
func refuseReach(t *testing.T, who string, spec LaunchSpec, path string) {
	t.Helper()
	for _, grant := range grantsOf(spec) {
		if pathsOverlap(grant, path) {
			t.Fatalf("%s is granted %q, which reaches %q", who, grant, path)
		}
	}
}

// attachSecret is a launch an administrator attached the secret to.
func attachSecret(p *CreateRunParams) {
	p.SecretEnv, p.MayUseSecretEnv = append([]SecretEnvRef(nil), githubSecretEnv...), true
	p.asks.secretStepUp = stepUpMet.secretStepUp
}

// THE DEFECT. One person runs two sessions at once on the organization's profile, and an
// administrator attached a secret to one of them. The tool of that session writes the value
// into its conversation and its history, as tools do. The other session is given none of
// those files: the session with the secret runs in a home of its own, typed and covered like
// the person's own, and the person's sessions without one keep sharing theirs.
func TestAValueHandedToOneSessionStaysOutOfReachOfTheLaunchersOtherSessions(t *testing.T) {
	f := newSessionValueFixture(t)
	person := model.NewID().String()
	actor := "user:" + person

	_, plain := f.start(t, f.profile.Ref, actor, nil)
	_, handed := f.start(t, f.profile.Ref, actor, attachSecret)
	if got, _ := specEnvValue(handed, "GITHUB_TOKEN"); got != secretCanary {
		t.Fatalf("GITHUB_TOKEN in the session's environment = %q, want the attached secret", got)
	}
	if _, set := specEnvValue(plain, "GITHUB_TOKEN"); set {
		t.Fatal("the session nothing was attached to holds the secret")
	}
	plainHome, plainConfig := homeOf(t, plain)
	handedHome, handedConfig := homeOf(t, handed)

	// What the tool of the session with the secret writes while it runs.
	written := []string{
		filepath.Join(handedConfig, "projects", "-work-folder", "8f1c2d.jsonl"),
		filepath.Join(handedConfig, "history.jsonl"),
		filepath.Join(handedHome, ".claude.json"),
	}
	for _, path := range written {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"display":"echo $GITHUB_TOKEN -> `+secretCanary+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The other session, running at the same time, is given none of them.
	for _, path := range written {
		refuseReach(t, "the person's other session", plain, path)
	}
	if handedHome == plainHome || handedConfig == plainConfig || pathsOverlap(handedHome, plainHome) {
		t.Fatalf("the session with the secret runs in HOME %q, its launcher's other session in %q: one tool home for both", handedHome, plainHome)
	}
	// Nor is the session with the secret given the home of the others.
	refuseReach(t, "the session with the secret", handed, plainHome)
	refuseReach(t, "the session with the secret", handed, f.profile.UserHome)

	// Its home is its own entry of the persons folder: private, typed as a person's own home
	// for a profile is (.../<entry>/profile-homes/<profile>), and the only entry its child sees.
	persons := filepath.Join(f.data, "accounts", accounthome.PersonsDir)
	entry := filepath.Dir(filepath.Dir(handedHome))
	if filepath.Dir(entry) != filepath.Join(persons, f.tenant.String()) || !strings.HasPrefix(filepath.Base(entry), ".session-") ||
		filepath.Base(filepath.Dir(handedHome)) != accounthome.ProfileHomesDir || filepath.Base(handedHome) != f.profile.Ref {
		t.Fatalf("the session's own home = %q, want <persons folder>/<tenant>/.session-<digest>/%s/%s", handedHome, accounthome.ProfileHomesDir, f.profile.Ref)
	}
	for _, dir := range []string{handedHome, handedConfig} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("home %q = %v, %v; want a private directory (0700)", dir, info, err)
		}
	}
	for who, spec := range map[string]LaunchSpec{"the session with the secret": handed, "the person's other session": plain} {
		if spec.Confinement == nil {
			t.Fatalf("%s is not confined", who)
		}
		// The runner covers what the launch names (Module.launch, procRunner.command).
		roots, done := f.m.PersonsRoots().start()
		cover, uncovered, err := personsCover(spec, *spec.Confinement, roots)
		done()
		if err != nil || len(uncovered) > 0 {
			t.Fatalf("%s: the persons folder cannot be covered: %v %+v", who, err, uncovered)
		}
		for _, c := range cover {
			if c.Root != persons {
				continue
			}
			if who == "the session with the secret" && c.Keep != entry && !within(entry, c.Keep) {
				t.Fatalf("%s sees the entry %q of the persons folder, want its own %q", who, c.Keep, entry)
			}
			if who != "the session with the secret" && !within(f.personsDir(person), c.Keep) && c.Keep != f.personsDir(person) {
				t.Fatalf("%s sees the entry %q of the persons folder, want the person's %q", who, c.Keep, f.personsDir(person))
			}
		}
	}

	// A session handed nothing of its own keeps sharing the person's home for the profile.
	_, third := f.start(t, f.profile.Ref, actor, nil)
	if home, _ := homeOf(t, third); home != plainHome {
		t.Fatalf("a third session with nothing attached runs in %q, want the person's home for the profile %q", home, plainHome)
	}
	for _, path := range written {
		refuseReach(t, "a session started later", third, path)
	}
	// A second session with a secret has a home of its own too, not the first one's.
	_, second := f.start(t, f.profile.Ref, actor, attachSecret)
	if home, _ := homeOf(t, second); home == handedHome || home == plainHome {
		t.Fatalf("a second session with a secret runs in %q, which is another session's home", home)
	}
	for _, path := range written {
		refuseReach(t, "a second session with a secret", second, path)
	}
}
