// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/skillset"
)

type sessionSkillsFixture struct {
	selection skillset.Selection
	files     []skillset.DeliveryFile
	err       error
}

func (f sessionSkillsFixture) ResolveSessionSkills(context.Context, model.TenantID, string) (skillset.Selection, error) {
	return f.selection, f.err
}
func (f sessionSkillsFixture) ReadSessionSkillFiles(context.Context, model.TenantID, skillset.Selection) ([]skillset.DeliveryFile, error) {
	return f.files, f.err
}

func TestRuntimeSkillsDeliveryIsNativeIsolatedAndAudited(t *testing.T) {
	for _, mode := range []string{"default", "plan"} {
		t.Run(mode, func(t *testing.T) {
			driver := providerDriverClaude
			runner := &fakeRunner{initSID: "native-skills"}
			m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
			m.UseExecutionEnvironmentRef(testEnvRef)
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: driver, ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "skills", AuthSource: AuthSourceAccountHome})
			selection := skillset.Selection{Digest: "selection", Members: []skillset.SelectedMember{{Name: "research", PackID: model.NewID().String(), RevisionID: model.NewID().String(), ManifestDigest: "pack-sha", ContentDigest: "skill-sha"}}}
			body := []byte("---\nname: research\ndescription: Review primary sources.\n---\nRead support.md.\n")
			if err := m.UseSessionSkills(sessionSkillsFixture{selection: selection, files: []skillset.DeliveryFile{{Path: "research/SKILL.md", Bytes: body, Mode: 0444}, {Path: "research/support.md", Bytes: []byte("support"), Mode: 0444}}}, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			// prepareSessionLaunch is the common create/resume/work launch seam.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// The module stores and audits the run through its public launch interface.
			run, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: mode, ProviderProfileRef: profile.Ref, Actor: "user:u1", ActorKind: model.ActorUser})
			if err != nil {
				t.Fatal(err)
			}
			spec := runner.lastSpec()
			home := ""
			for _, env := range spec.Env {
				if env.Name == "HOME" {
					home = env.Value
				}
				if env.Name == m.configHomeEnvForDriver(driver) && env.Value != profile.ConfigHome {
					t.Fatal("profile configuration home changed")
				}
			}
			if home == "" || home == profile.UserHome || pathsOverlap(home, spec.Dir) {
				t.Fatalf("unisolated skill home: %q", home)
			}
			location := filepath.Join(home, ".claude", "skills")
			got, err := os.ReadFile(filepath.Join(location, "research", "SKILL.md"))
			if err != nil || string(got) != string(body) {
				t.Fatalf("native SKILL.md: %q %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(location, "research", "support.md")); err != nil || string(got) != "support" {
				t.Fatalf("support: %q %v", got, err)
			}
			if driver == providerDriverClaude && !slices.Contains(spec.Args, "--plugin-dir") {
				t.Fatal("Claude native plugin discovery was not wired")
			}
			if !spec.ConfinementRequired || !spec.ConfinementRequireTruncateProtection || len(spec.Confinement.Sealed) == 0 {
				t.Fatal("assigned skills are not sealed")
			}
			count := 0
			err = st.View(t.Context(), tenant, func(sc store.Scope) error {
				return sc.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, raw string, _ []byte) error {
					if ev.Action == "sessions.skills.delivered" {
						count++
						var meta struct {
							RunRef  string                    `json:"run_ref"`
							SHA     string                    `json:"sha256"`
							Members []skillset.SelectedMember `json:"members"`
						}
						if err := json.Unmarshal([]byte(raw), &meta); err != nil || meta.RunRef != run.RunRef || meta.SHA != selection.Digest || len(meta.Members) != 1 || meta.Members[0].RevisionID != selection.Members[0].RevisionID || meta.Members[0].PackID != selection.Members[0].PackID || ev.TargetKind != runKind {
							t.Fatalf("wrong audit target: %+v", ev)
						}
					}
					return nil
				})
			})
			if err != nil || count != 1 {
				t.Fatalf("delivery audit count=%d err=%v", count, err)
			}
			t.Run("sealed files", func(t *testing.T) {
				confine.RequireLandlock(t, 3)
				probe := spec
				probe.Program = "/bin/sh"
				probe.Args = []string{"-c", `cat "$HOME/.claude/skills/research/support.md" || exit 10; if printf changed > "$HOME/.claude/skills/research/support.md"; then exit 11; fi; if rm "$HOME/.claude/skills/research/SKILL.md"; then exit 12; fi; if rm -rf "$HOME/.claude"; then exit 13; fi; if mv "$HOME/.claude" "$HOME/replaced"; then exit 14; fi; echo cache > "$HOME/.cache/native-cache" || exit 15; echo write-denied`}
				if mode == "plan" {
					probe.Args[1] += `; if printf changed > workspace-write; then exit 16; fi`
				}
				proc, err := NewProcRunner().Launch(t.Context(), probe)
				if err != nil {
					t.Fatal(err)
				}
				var output strings.Builder
				for f := range proc.Output() {
					output.Write(f.Data)
				}
				if exit, _ := proc.Wait(); exit != 0 || !strings.Contains(output.String(), "write-denied") {
					t.Fatalf("sealed native files: exit=%d %s", exit, output.String())
				}
			})
		})
	}
}

func TestRuntimeSkillsNoAssignmentReservesDiscoveryAndErrorsRefuseSpawn(t *testing.T) {
	for _, cause := range []error{nil, errors.New("catalog unavailable")} {
		runner := &fakeRunner{initSID: "no-skills"}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
		ref := ensureRuntimeTestProfileRef(t, m, tenant)
		if err := m.UseSessionSkills(sessionSkillsFixture{err: cause}, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		_, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: ref, Actor: "user:u1", ActorKind: model.ActorUser})
		if cause != nil {
			if err == nil || len(runner.specs) != 0 {
				t.Fatalf("catalog error spawned child: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(runner.lastSpec().Args, "--plugin-dir") {
			t.Fatal("unassigned launch did not reserve native discovery")
		}
		profile, err := m.GetProfile(t.Context(), tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		for _, env := range runner.lastSpec().Env {
			if env.Name == "HOME" && env.Value == profile.UserHome {
				t.Fatal("unassigned HOME was not isolated")
			}
		}
	}
}

// An account skills directory is child-writable. Its symlink target must never
// become a new named confinement grant, even if the engine can read it.
func TestRuntimeSkillsAccountSymlinkDoesNotExpandConfinement(t *testing.T) {
	runner := &fakeRunner{initSID: "account-skills-symlink"}
	protected := t.TempDir()
	target := filepath.Join(protected, "files")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "private.txt"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	account := t.TempDir()
	original := filepath.Join(account, ".claude", "skills")
	if err := os.MkdirAll(filepath.Dir(original), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, original); err != nil {
		t.Fatal(err)
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{protected}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: filepath.Dir(original), UserHome: account, DisplayName: "skills", AuthSource: AuthSourceAccountHome})
	if err := m.UseSessionSkills(sessionSkillsFixture{}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile.Ref, Actor: "user:u1", ActorKind: model.ActorUser}); err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	for _, env := range spec.Env {
		if env.Name == envUserHome {
			entries, err := os.ReadDir(filepath.Join(env.Value, ".claude", "skills"))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() == "private.txt" {
					t.Fatal("account skills symlink leaked a protected filename")
				}
			}
		}
	}
	if !slices.Contains(spec.Confinement.ReadWrite, account) {
		t.Fatal("account home lost its existing grant")
	}
	for _, grant := range append(slices.Clone(spec.Confinement.ReadOnly), spec.Confinement.ReadWrite...) {
		real, err := filepath.EvalSymlinks(grant)
		if err != nil {
			t.Fatal(err)
		}
		if pathWithin(real, protected) {
			t.Fatalf("account skills symlink expanded confinement: %s -> %s", grant, real)
		}
	}
}

func TestRuntimeSkillsAccountSymlinkEntryRemainsDiscoverable(t *testing.T) {
	runner := &fakeRunner{initSID: "account-skill-entry"}
	account := t.TempDir()
	source := filepath.Join(account, "pack", "research")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(account, ".claude", "skills", "research")
	if err := os.MkdirAll(filepath.Dir(original), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, original); err != nil {
		t.Fatal(err)
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: t.TempDir(), UserHome: account, DisplayName: "skills", AuthSource: AuthSourceAccountHome})
	if err := m.UseSessionSkills(sessionSkillsFixture{}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile.Ref, Actor: "user:u1", ActorKind: model.ActorUser}); err != nil {
		t.Fatal(err)
	}
	home := ""
	for _, env := range runner.lastSpec().Env {
		if env.Name == envUserHome {
			home = env.Value
		}
	}
	if home == "" || home == account {
		t.Fatal("unassigned launch did not reserve discovery HOME")
	}
	if got, err := os.Readlink(filepath.Join(home, ".claude", "skills", "research")); err != nil || got != original {
		t.Fatalf("symlinked account skill missing from discovery: %q %v", got, err)
	}
}

// A session on the server's own login has HOME in a folder the product made and its configuration
// home in ~/.claude, where Claude Code keeps the person's skills. They reach the session's discovery
// folder beside those of HOME, at the launch and at each refresh; an assigned skill keeps its name.
// They are the server user's: a session has them no more once that login is closed to its organization.
func TestRuntimeSkillsOfTheConfigurationHomeReachTheSession(t *testing.T) {
	engineHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", engineHome)
	config := filepath.Join(engineHome, ".claude")
	write := func(dir, skill string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, skill), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, skill, "SKILL.md"), []byte("---\nname: "+skill+"\ndescription: d\n---\n"+dir+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, skill)
	}
	own := write(filepath.Join(config, "skills"), "release-notes")
	write(filepath.Join(config, "skills"), "assigned")
	write(filepath.Join(config, "skills"), "both")

	runner := &fakeRunner{initSID: "configuration-home-skills"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(t.TempDir())
	m.UseToolLoginsRoot(t.TempDir())
	login := &loginStub{installed: map[string]bool{providerDriverClaude: true}, signedIn: map[string]bool{providerDriverClaude: true}}
	m.ToolLogin = login.status
	m.ServerToolLogin = func(context.Context, model.TenantID, string) (string, string) { return config, "" }
	var open atomic.Bool
	open.Store(true)
	m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return open.Load() }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resolved, err := m.ResolveProfile(ctx, tenant, providerDriverClaude)
	if err != nil {
		t.Fatal(err)
	}
	profile := resolved.Profile
	if profile.ConfigHome != config || profile.UserHome == "" || profile.UserHome == engineHome {
		t.Fatalf("homes = %q %q, want the server's own login on a HOME the product made", profile.ConfigHome, profile.UserHome)
	}
	ofHome := write(filepath.Join(profile.UserHome, ".claude", "skills"), "both")

	const body = "---\nname: assigned\ndescription: d\n---\nthe assigned one\n"
	source := &sessionSkillsFixture{
		selection: skillset.Selection{Digest: "first", Members: []skillset.SelectedMember{{Name: "assigned", PackID: model.NewID().String(), RevisionID: model.NewID().String()}}},
		files:     []skillset.DeliveryFile{{Path: "assigned/SKILL.md", Bytes: []byte(body), Mode: 0o444}},
	}
	if err := m.UseSessionSkills(source, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile.Ref, Actor: "user:u1", ActorKind: model.ActorUser}); err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	discovery := ""
	for i, arg := range spec.Args {
		if arg == "--plugin-dir" {
			discovery = filepath.Join(spec.Args[i+1], "skills")
		}
	}
	if discovery == "" {
		t.Fatalf("Claude Code was given no discovery folder: %q", spec.Args)
	}
	if !slices.Contains(spec.Confinement.ReadWrite, config) {
		t.Errorf("the session may not read %s: %v", config, spec.Confinement.ReadWrite)
	}
	check := func(when string) {
		t.Helper()
		got, err := os.Readlink(filepath.Join(discovery, "release-notes"))
		if open.Load() && (err != nil || got != own) {
			t.Errorf("%s: the skill of ~/.claude/skills leads to %q, %v; want %s", when, got, err, own)
		}
		if !open.Load() && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: a skill of the server's user reached a session it does not serve: %q, %v", when, got, err)
		}
		if got, err := os.Readlink(filepath.Join(discovery, "both")); err != nil || got != ofHome {
			t.Errorf("%s: the skill that both homes have leads to %q, %v; want the one of HOME", when, got, err)
		}
		if got, err := os.ReadFile(filepath.Join(discovery, "assigned", "SKILL.md")); err != nil || string(got) != body {
			t.Errorf("%s: the assigned skill = %q, %v; want its own content", when, got, err)
		}
	}
	refresh := func(digest string) {
		t.Helper()
		source.selection.Digest = digest
		if err := m.RefreshSessionSkills(t.Context(), tenant); err != nil {
			t.Fatal(err)
		}
	}
	check("at the launch")
	refresh("second")
	check("after a refresh")
	open.Store(false)
	refresh("third")
	check("after the server login closed")
}

type droppedSkillAuditStore struct {
	store.Store
	dropped *bool
}
type droppedSkillAuditScope struct {
	store.Scope
	dropped *bool
}
type droppedSkillAudit struct {
	store.AuditLog
	dropped *bool
}

func (s droppedSkillAuditStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return s.Store.Mutate(ctx, tenant, func(sc store.Scope) error { return fn(droppedSkillAuditScope{sc, s.dropped}) })
}
func (s droppedSkillAuditScope) Audit() store.AuditLog {
	return droppedSkillAudit{s.Scope.Audit(), s.dropped}
}
func (a droppedSkillAudit) Append(ctx context.Context, draft model.AuditDraft) (model.AuditEvent, error) {
	if draft.Action == "sessions.skills.delivered" {
		*a.dropped = true
		return model.AuditEvent{}, nil
	}
	return a.AuditLog.Append(ctx, draft)
}

func TestRuntimeSkillsDroppedAuditRefusesSpawnAndCleansHome(t *testing.T) {
	runner := &fakeRunner{initSID: "dropped-audit"}
	m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	dropped := false
	m.UseData(api.NewModuleData(droppedSkillAuditStore{st, &dropped}))
	root := t.TempDir()
	if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{{Name: "research"}}}, files: []skillset.DeliveryFile{{Path: "research/SKILL.md", Bytes: []byte("fixture"), Mode: 0444}}}, root); err != nil {
		t.Fatal(err)
	}
	_, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: ref, Actor: "user:u1", ActorKind: model.ActorUser})
	if !dropped || err == nil || !strings.Contains(err.Error(), "assigned skills delivery failed; the session was not started") || len(runner.specs) != 0 {
		t.Fatalf("dropped audit spawned child: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed delivery home retained: %v %v", entries, err)
	}
}

func TestRuntimeSkillsUnsupportedToolDegradesGracefully(t *testing.T) {
	runner := &fakeRunner{initSID: "unsupported-skills"}
	m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()))
	run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{{Name: "research"}}}}, root); err != nil {
		t.Fatal(err)
	}
	if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		row, err := findRunRec(t.Context(), repo, run.RunRef)
		if err != nil {
			return err
		}
		row[colRunProfileDriver] = "ollama"
		_, err = repo.Update(t.Context(), row)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	if err := m.prepareSessionSkills(t.Context(), t.Context(), tenant, run.RunRef, CreateRunParams{}, &spec); err != nil {
		t.Fatalf("unsupported local tool should degrade gracefully, got %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("unsupported tool created a delivery home: %v %v", entries, err)
	}
}

// Local tools with no native delivery for non-skill members (agents, commands, rules)
// degrade gracefully instead of aborting launch with 503, while remote nodes still
// refuse centrally assigned skill files with 409.
func TestRuntimeSkillsRefusalsAndGracefulDegradation(t *testing.T) {
	t.Run("agent on Codex degrades gracefully", func(t *testing.T) {
		runner := &fakeRunner{initSID: "degraded-agent"}
		m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
		run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		member := skillset.SelectedMember{Kind: "agent", Name: "agent:review"}
		file := skillset.DeliveryFile{Kind: "agent", Path: "review.md", Bytes: []byte("---\nname: review\n---\nRead."), Mode: 0444}
		if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{member}}, files: []skillset.DeliveryFile{file}}, root); err != nil {
			t.Fatal(err)
		}
		if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			row, err := findRunRec(t.Context(), repo, run.RunRef)
			if err != nil {
				return err
			}
			row[colRunProfileDriver] = "codex"
			_, err = repo.Update(t.Context(), row)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		spec := runner.lastSpec()
		if err := m.prepareSessionSkills(t.Context(), t.Context(), tenant, run.RunRef, CreateRunParams{}, &spec); err != nil {
			t.Fatalf("agent on Codex should degrade gracefully, got %v", err)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("degraded agent created a delivery home: %v %v", entries, err)
		}
	})
	t.Run("skill on a remote node refuses with 409", func(t *testing.T) {
		runner := &fakeRunner{initSID: "refused-remote"}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
		run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		member := skillset.SelectedMember{Name: "research"}
		file := skillset.DeliveryFile{Path: "research/SKILL.md", Bytes: []byte("---\nname: research\n---\nRead."), Mode: 0444}
		if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{member}}, files: []skillset.DeliveryFile{file}}, root); err != nil {
			t.Fatal(err)
		}
		spec := runner.lastSpec()
		spec.RunOn = "node-a"
		err = m.prepareSessionSkills(t.Context(), t.Context(), tenant, run.RunRef, CreateRunParams{}, &spec)
		refusal := launchFailedErr("assigned skills delivery", err)
		if err == nil || refusal.status != http.StatusConflict || refusal.Error() != "remote sessions do not support centrally assigned skill files" {
			t.Fatalf("refusal = %v (%d), want 409 remote refusal", refusal, refusal.status)
		}
	})
}

func TestRuntimeSkillsDocumentedFoldersPreserveConfiguration(t *testing.T) {
	for _, driver := range []string{"codex", "grok", "gemini-cli", "opencode", "qwen-code"} {
		t.Run(driver, func(t *testing.T) {
			runner := &fakeRunner{initSID: "driver-skills"}
			m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
			run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				row, err := findRunRec(t.Context(), repo, run.RunRef)
				if err != nil {
					return err
				}
				row[colRunProfileDriver] = driver
				_, err = repo.Update(t.Context(), row)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			facts, _ := driverfacts.Lookup(driver)
			config := t.TempDir()
			if driver == "gemini-cli" {
				config = filepath.Join(config, ".gemini")
				if err := os.Mkdir(config, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(config, "settings.json"), []byte(`{"security":{"auth":{"selectedType":"gemini-api-key"}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			spec := runner.lastSpec()
			configEnv := config
			if driver == "gemini-cli" {
				configEnv = filepath.Dir(config)
			}
			spec.Env = []EnvVar{{Name: "HOME", Value: t.TempDir()}, {Name: facts.ConfigHomeEnv, Value: configEnv}}
			spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, config)
			if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{{Name: "research"}}}, files: []skillset.DeliveryFile{{Path: "research/SKILL.md", Bytes: []byte("verified"), Mode: 0444}}}, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := m.prepareSessionSkills(t.Context(), ctx, tenant, run.RunRef, CreateRunParams{Actor: "user:u1", ActorKind: model.ActorUser, ProviderHome: &ProviderHomeSnapshot{Driver: driver, ConfigHome: config}}, &spec); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{}
			for _, item := range spec.Env {
				env[item.Name] = item.Value
			}
			skillsDir := filepath.Join(env["HOME"], filepath.FromSlash(facts.SkillsDir))
			if got, err := os.ReadFile(filepath.Join(skillsDir, "research", "SKILL.md")); err != nil || string(got) != "verified" {
				t.Fatalf("discovery file = %q %v", got, err)
			}
			if !slices.Contains(spec.Confinement.Sealed, filepath.Dir(skillsDir)) {
				t.Fatal("discovery directory is not sealed")
			}
			if driver == "gemini-cli" {
				if env[facts.ConfigHomeEnv] != env["HOME"] {
					t.Fatal("Gemini discovery home differs from HOME")
				}
				if got, err := filepath.EvalSymlinks(filepath.Join(env["HOME"], ".gemini")); err != nil || got != config {
					t.Fatalf("Gemini selected configuration = %q %v", got, err)
				}
				spec.BoundProvider.Kind = ProviderKindGemini
				if err := checkGeminiBoundProviderConfig(&spec); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(config, "settings.json"), []byte(`{"security":{"auth":{"selectedType":"oauth-personal"}}}`), 0600); err != nil {
					t.Fatal(err)
				}
				if err := checkGeminiBoundProviderConfig(&spec); err == nil {
					t.Fatal("linked configuration bypasses Gemini authentication guard")
				}
			} else if env[facts.ConfigHomeEnv] != config {
				t.Fatal("selected configuration home changed")
			}
		})
	}
}

func TestRuntimeComponentsUseClaudePluginAndExplicitRulesDirectory(t *testing.T) {
	runner := &fakeRunner{initSID: "native-components"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "components", AuthSource: AuthSourceAccountHome})
	selection := skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{{Name: "agent:review", Kind: "agent"}, {Name: "command:review", Kind: "command"}, {Name: "rule:common/testing", Kind: "rule"}}}
	files := []skillset.DeliveryFile{{Kind: "agent", Path: "review.md", Bytes: []byte("agent"), Mode: 0444}, {Kind: "command", Path: "review.md", Bytes: []byte("command"), Mode: 0444}, {Kind: "rule", Path: "selection.md", Bytes: []byte("project rule"), Mode: 0444}}
	if err := m.UseSessionSkills(sessionSkillsFixture{selection: selection, files: files}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	_, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile.Ref, Actor: "user:u1", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	plugin := ""
	for i, a := range spec.Args {
		if a == "--plugin-dir" {
			plugin = spec.Args[i+1]
		}
	}
	for _, name := range []string{"agents/review.md", "commands/review.md", "rules/selection.md"} {
		b, err := os.ReadFile(filepath.Join(plugin, name))
		if err != nil || len(b) == 0 {
			t.Fatalf("native %s: %s %v", name, b, err)
		}
	}
	if !slices.Contains(spec.Args, "--add-dir") {
		t.Fatal("rules directory not explicitly discovered")
	}
	if !slices.ContainsFunc(spec.Env, func(e EnvVar) bool { return e.Name == "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD" && e.Value == "1" }) {
		t.Fatal("additional directory rules disabled")
	}
}

func TestRuntimeComponentsRefuseUnsupportedToolsAndScopedRulesBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		driver, kind    string
		scoped, imports bool
		reason          string
	}{
		{"claude", "rule", true, false, "path-scoped rules"},
		{"claude", "rule", false, true, "rules with file imports"},
		{"claude", "unknown", false, false, "invalid verified instruction kind"},
	} {
		t.Run(tc.driver+"-"+tc.kind, func(t *testing.T) {
			runner := &fakeRunner{initSID: "refused-components"}
			m, st, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()))
			run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				row, err := findRunRec(t.Context(), repo, run.RunRef)
				if err != nil {
					return err
				}
				row[colRunProfileDriver] = tc.driver
				_, err = repo.Update(t.Context(), row)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			src := sessionSkillsFixture{selection: skillset.Selection{Members: []skillset.SelectedMember{{Kind: tc.kind, Name: tc.kind + ":review"}}}, files: []skillset.DeliveryFile{{Kind: tc.kind, Scoped: tc.scoped, Imports: tc.imports, Path: "review.md", Bytes: []byte("instructions"), Mode: 0444}}}
			if err := m.UseSessionSkills(src, root); err != nil {
				t.Fatal(err)
			}
			spec := LaunchSpec{Dir: t.TempDir(), Isolation: IsolationNative, Confinement: &confine.Policy{}}
			err = m.prepareSessionSkills(t.Context(), t.Context(), tenant, run.RunRef, CreateRunParams{}, &spec)
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("missing named refusal: %v", err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unsupported delivery wrote files: %v %v", entries, err)
			}
		})
	}
}

func TestRuntimeComponentsRefuseASkillAndCommandWithOneNativeAlias(t *testing.T) {
	runner := &fakeRunner{initSID: "ambiguous-components"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	root := t.TempDir()
	src := sessionSkillsFixture{selection: skillset.Selection{Members: []skillset.SelectedMember{{Name: "review"}, {Kind: "command", Name: "command:review"}}}, files: []skillset.DeliveryFile{{Path: "review/SKILL.md", Bytes: []byte("skill"), Mode: 0444}, {Kind: "command", Path: "review.md", Bytes: []byte("command"), Mode: 0444}}}
	if err := m.UseSessionSkills(src, root); err != nil {
		t.Fatal(err)
	}
	_, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: ref, Actor: "user:u1", ActorKind: model.ActorUser})
	if err == nil || len(runner.specs) != 0 {
		t.Fatalf("ambiguous alias spawned a child: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("ambiguous delivery wrote files: %v %v", entries, err)
	}
}

func TestDetectedSkillsReadNativeHomesWithoutRegistration(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return true }
	m.UseExecutionEnvironmentRef(testEnvRef)
	home := t.TempDir()
	t.Setenv("HOME", home)
	body := []byte("---\nname: research\ndescription: Review sources.\n---\nRead only.\n")
	for _, dir := range []string{".claude/skills/research", ".claude/plugins/cache/example/one/skills/research", ".agents/skills/research"} {
		dir = filepath.Join(home, dir)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 6 {
		t.Fatalf("detected: %+v, err=%v; want Claude folder, plugin and four .agents drivers", got, err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(body))
	for _, skill := range got {
		if skill.Name != "research" || skill.Description != "Review sources." || skill.Hash != hash || skill.Path == "" {
			t.Fatalf("metadata: %+v", skill)
		}
	}

	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	dir := filepath.Join(profile.ConfigHome, "skills", "research")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0600); err != nil {
		t.Fatal(err)
	}
	got, err = m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 7 {
		t.Fatalf("profile scan: %+v %v", got, err)
	}
	if !slices.ContainsFunc(got, func(s skillset.DetectedSkill) bool { return s.ProfileRef == profile.Ref && s.Hash == hash }) {
		t.Fatal("active profile's native skill missing")
	}
	if err := os.Remove(filepath.Join(home, ".claude/skills/research/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	got, err = m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 6 {
		t.Fatalf("rescan: %+v %v", got, err)
	}
}

// A session on the engine user's own login runs its tool with that tool's own configuration home,
// HOME/<ConfigDir> (the AI tools module's serverLoginDir), so the skills that home keeps are the
// login's too: Codex's ~/.codex/skills and OpenCode's ~/.config/opencode/skills, beside the HOME
// folder each tool documents. Claude Code's ~/.claude is both, and is listed once.
func TestDetectedSkillsReadTheServerLoginsConfigHome(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return true }
	m.UseExecutionEnvironmentRef(testEnvRef)
	home := t.TempDir()
	t.Setenv("HOME", home)
	body := []byte("---\nname: brief\ndescription: Write the brief.\n---\nShort.\n")
	for _, dir := range []string{".codex/skills/brief", ".config/opencode/skills/brief", ".claude/skills/brief"} {
		dir = filepath.Join(home, dir)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	for driver, rel := range map[string]string{
		"codex":    ".codex/skills/brief/SKILL.md",
		"opencode": ".config/opencode/skills/brief/SKILL.md",
		"claude":   ".claude/skills/brief/SKILL.md",
	} {
		path := filepath.Join(resolved, rel)
		n := 0
		for _, skill := range got {
			if skill.Path == path && skill.Driver == driver {
				n++
				if skill.Source != "tool_folder" || skill.ProfileRef != "" || skill.Name != "brief" {
					t.Fatalf("%s: %+v", driver, skill)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %s listed %d times, want once: %+v", driver, path, n, got)
		}
	}
}

func TestDetectedSkillsReadLinkedPackEntries(t *testing.T) {
	for _, scope := range []string{"engine", "profile", "plugin"} {
		t.Run(scope, func(t *testing.T) {
			m, _, tenant, _ := newRuntimeHarness(t)
			m.UseExecutionEnvironmentRef(testEnvRef)
			home := t.TempDir()
			t.Setenv("HOME", home)
			m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return scope != "profile" }
			folder := filepath.Join(home, ".claude", "skills")
			switch scope {
			case "profile":
				profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
				home = profile.ConfigHome
				folder = filepath.Join(home, "skills")
			case "plugin":
				folder = filepath.Join(home, ".claude", "plugins", "cache", "pack", "skills")
			}
			target := filepath.Join(home, ".local", "share", "agent-skill-packs", "pack", "skills", "research")
			body := []byte("---\nname: research\ndescription: Linked pack instructions.\n---\nRead.\n")
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "SKILL.md"), body, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(folder, 0700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(folder, "research")
			for _, absolute := range []bool{true, false} {
				destination := target
				if !absolute {
					var err error
					destination, err = filepath.Rel(folder, target)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(destination, link); err != nil {
					t.Fatal(err)
				}
				got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
				if err != nil || len(got) != 1 {
					t.Fatalf("absolute=%v: detected %+v, %v; want linked pack skill", absolute, got, err)
				}
				if got[0].Path != filepath.Join(link, "SKILL.md") || got[0].Hash != fmt.Sprintf("%x", sha256.Sum256(body)) {
					t.Fatalf("linked metadata: %+v", got[0])
				}
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			}
			// An in-home target must not redirect through another link.
			alias := filepath.Join(home, "alias")
			if err := os.Symlink(target, alias); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(alias, link); err != nil {
				t.Fatal(err)
			}
			got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
			if err != nil || len(got) != 0 {
				t.Fatalf("indirect link: %+v, %v", got, err)
			}
		})
	}
}

func TestDetectedSkillsRefuseLinkedPaths(t *testing.T) {
	for _, location := range []string{"config", "tool", "entry", "file", "plugin"} {
		t.Run(location, func(t *testing.T) {
			m, _, tenant, _ := newRuntimeHarness(t)
			m.UseExecutionEnvironmentRef(testEnvRef)
			t.Setenv("HOME", t.TempDir())
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
			protected := t.TempDir()
			target := filepath.Join(protected, "skills", "private", "SKILL.md")
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("---\nname: private\ndescription: Private instructions.\n---\nSecret metadata.\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var link string
			switch location {
			case "config":
				link, target = filepath.Join(profile.ConfigHome, "skills"), filepath.Join(protected, "skills")
			case "tool":
				link, target = filepath.Join(profile.UserHome, ".claude"), protected
			case "entry":
				link, target = filepath.Join(profile.ConfigHome, "skills", "private"), filepath.Dir(target)
			case "file":
				link = filepath.Join(profile.ConfigHome, "skills", "private", "SKILL.md")
			case "plugin":
				link, target = filepath.Join(profile.ConfigHome, "plugins", "pack"), protected
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
			if err != nil || len(got) != 0 {
				t.Fatalf("linked %s exposed metadata: %+v, %v", location, got, err)
			}
		})
	}
}

func TestDetectedSkillsScopeEngineHome(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	m.UseExecutionEnvironmentRef(testEnvRef)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "skills", "operator")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: operator\ndescription: Operator instructions.\n---\nPrivate.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// A missing or closed policy must never expose the engine user's home.
	for _, open := range []bool{false, true, false} {
		m.ServerLoginOpen = func(_ context.Context, caller model.TenantID) bool { return open && caller == tenant }
		got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
		want := 0
		if open {
			want = 1
		}
		if err != nil || len(got) != want {
			t.Fatalf("open=%v: got %+v, %v", open, got, err)
		}
	}
	m.ServerLoginOpen = func(_ context.Context, caller model.TenantID) bool { return caller == tenant }
	got, err := m.DetectSkills(t.Context(), api.ModuleContext{Tenant: model.TenantID("other-tenant")}, skillset.ParseDetectedSkill)
	if err != nil || len(got) != 0 {
		t.Fatalf("other tenant: %+v, %v", got, err)
	}
	m.ServerLoginOpen = nil
	got, err = m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 0 {
		t.Fatalf("no policy: %+v, %v", got, err)
	}
}

func TestDetectedSkillsBoundScanAndSkipBadEntries(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	m.UseExecutionEnvironmentRef(testEnvRef)
	t.Setenv("HOME", t.TempDir())
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	root := filepath.Join(profile.ConfigHome, "skills")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("broken", filepath.Join(root, "broken")); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(profile.UserHome, ".claude", "skills", "good")
	if err := os.MkdirAll(good, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte("---\nname: good\ndescription: Good instructions.\n---\nRead.\n")
	if err := os.WriteFile(filepath.Join(good, "SKILL.md"), body, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 1 {
		t.Errorf("bad entry denied healthy metadata: %+v, %v", got, err)
	}
	if err := os.Remove(filepath.Join(root, "broken")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= skillset.MaxFiles; i++ {
		name := fmt.Sprintf("skill-%d", i)
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: Instructions.\n---\nRead.\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err = m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) > skillset.MaxFiles {
		t.Fatalf("unbounded scan: rows=%d, %v", len(got), err)
	}
}

// skillsReader is the caller the console's detected-skills read is made for: an administrator
// of profiles under the engine's own authorizer. An organization login nobody was
// assigned is its administrators' alone, so a caller who is nobody lists none of its homes and
// the scan would find nothing to judge; the rule itself (mayListProfile) is unchanged.
func skillsReader(m *Module, tenant model.TenantID) api.ModuleContext {
	m.WorkAuthorizer = auth.NewAuthorizer(nil)
	return api.ModuleContext{Tenant: tenant, Principal: superadminActor()}
}
