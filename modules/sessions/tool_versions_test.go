// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestToolRemovalNamesLiveSessionAndAllowsAfterCollection(t *testing.T) {
	m := New()
	lr := &liveRun{tenant: model.SystemTenantID, runRef: "run-in-use", program: "/tools/claude/old/claude"}
	m.rt.putLive(lr)
	release, err := m.LockUnusedTool(lr.program)
	if err == nil || release != nil || err.Error() != "tool_in_use: session run-in-use uses this release" {
		t.Fatalf("removal = %v", err)
	}
	lr.mu.Lock()
	lr.finalized, lr.processReaped = true, true
	lr.mu.Unlock()
	release, err = m.LockUnusedTool(lr.program)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestStoredToolPinsAreScopedAndPreserveTenantSettings(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			ctx := context.Background()
			tenant := ensureTenant(t, st, "pins")
			other := ensureTenant(t, st, "other-pins")
			ws, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: "Pinned folder", RootPath: t.TempDir(), Actor: "admin", ActorKind: model.ActorUser})
			if err != nil {
				t.Fatal(err)
			}
			var agent model.Agent
			err = st.Mutate(ctx, tenant, func(sc store.Scope) error {
				_, err := sc.SetOrgSettings(ctx, map[string]any{"unrelated": "keep"})
				if err != nil {
					return err
				}
				agent, err = sc.Agents().Create(ctx, model.Agent{Name: "Pinned agent", ExternalID: "agent-a", Kind: "codex", Status: model.StatusActive})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			pin := ToolVersionPin{Driver: "codex", WorkspaceRef: ws.WorkspaceRef, Version: "0.1"}
			if err := m.SetToolVersionPin(ctx, tenant, pin, "admin", model.ActorUser); err != nil {
				t.Fatal(err)
			}
			if got, err := m.ToolVersion(ctx, tenant, "codex", ws.WorkspaceRef, ""); err != nil || got != "0.1" {
				t.Fatalf("workspace pin = %q %v", got, err)
			}
			if got, err := m.ToolVersion(ctx, other, "codex", ws.WorkspaceRef, ""); err != nil || got != "" {
				t.Fatalf("cross-tenant pin = %q %v", got, err)
			}
			pin.AgentRef = string(agent.ID)
			pin.Version = "0.2"
			if err := m.SetToolVersionPin(ctx, tenant, pin, "admin", model.ActorUser); err != nil {
				t.Fatal(err)
			}
			if got, err := m.ToolVersion(ctx, tenant, "codex", ws.WorkspaceRef, string(agent.ID)); err != nil || got != "0.2" {
				t.Fatalf("agent override = %q %v", got, err)
			}
			pin.Version = ""
			if err := m.SetToolVersionPin(ctx, tenant, pin, "admin", model.ActorUser); err != nil {
				t.Fatal(err)
			}
			if got, err := m.ToolVersion(ctx, tenant, "codex", ws.WorkspaceRef, string(agent.ID)); err != nil || got != "0.1" {
				t.Fatalf("clear pin = %q %v", got, err)
			}
			if err := m.SetToolVersionPin(ctx, other, pin, "admin", model.ActorUser); err == nil {
				t.Fatal("cross-tenant target accepted")
			}
			if err := st.View(ctx, tenant, func(sc store.Scope) error {
				org, err := sc.Org(ctx)
				if err == nil && org.Settings["unrelated"] != "keep" {
					t.Fatal("pin replaced unrelated settings")
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				org, err := sc.Org(ctx)
				if err != nil {
					return err
				}
				org.Settings["tool_versions"] = "corrupt"
				_, err = sc.SetOrgSettings(ctx, org.Settings)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := m.ToolVersion(ctx, tenant, "codex", ws.WorkspaceRef, ""); err == nil {
				t.Fatal("corrupt pin state downgraded to default")
			}
		})
	}
}

// What the organization selects is what every session starts that no other selection covers:
// one with no folder, one of an agent, one in a folder somebody registers later.
func TestTheOrganizationsVersionCoversWhatNoOtherSelectionDoes(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			ctx := context.Background()
			tenant, other := ensureTenant(t, st, "whole"), ensureTenant(t, st, "another")
			folder := func(name string) string {
				t.Helper()
				ws, err := m.createWorkspace(ctx, tenant, CreateWorkspaceParams{Name: name, RootPath: t.TempDir(), Actor: "admin", ActorKind: model.ActorUser})
				if err != nil {
					t.Fatal(err)
				}
				return ws.WorkspaceRef
			}
			var agent model.Agent
			if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
				var err error
				agent, err = sc.Agents().Create(ctx, model.Agent{Name: "Selected", ExternalID: "selected", Kind: "codex", Status: model.StatusActive})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			choose := func(pin ToolVersionPin) error {
				return m.SetToolVersionPin(ctx, tenant, pin, "admin", model.ActorUser)
			}
			starts := func(in model.TenantID, driver, folder, agent, want string) {
				t.Helper()
				if got, err := m.ToolVersion(ctx, in, driver, folder, agent); err != nil || got != want {
					t.Fatalf("%s in folder %q as agent %q starts %q (%v), want %q", driver, folder, agent, got, err, want)
				}
			}
			first, id := folder("First"), agent.ID.String()
			selections := []ToolVersionPin{
				{Driver: "codex", WorkspaceRef: first, Version: "0.1"},
				{Driver: "codex", AgentRef: id, Version: "0.2"},
				{Driver: "codex", Organization: true, Version: "0.3"},
			}
			for _, pin := range selections {
				if err := choose(pin); err != nil {
					t.Fatal(err)
				}
			}
			later := folder("Registered later")

			starts(tenant, "codex", "", "", "0.3")
			starts(tenant, "codex", "", "another agent", "0.3")
			starts(tenant, "codex", later, "", "0.3")
			starts(tenant, "codex", first, "", "0.1")
			starts(tenant, "codex", first, id, "0.2")
			starts(tenant, "codex", "", id, "0.2")
			starts(tenant, "claude", later, "", "")
			starts(other, "codex", "", "", "")
			if pins, err := m.ToolVersionPins(ctx, tenant); err != nil || !slices.Equal(pins, selections) {
				t.Fatalf("stored selections = %+v (%v), want %+v", pins, err, selections)
			}

			// It names one target: the whole organization, or a folder or an agent.
			for name, pin := range map[string]ToolVersionPin{
				"no target":                        {Driver: "codex", Version: "0.4"},
				"the organization beside a folder": {Driver: "codex", Organization: true, WorkspaceRef: first, Version: "0.4"},
				"the organization beside an agent": {Driver: "codex", Organization: true, AgentRef: id, Version: "0.4"},
			} {
				if err := choose(pin); err == nil || !strings.Contains(err.Error(), "or the whole organization") {
					t.Errorf("%s: %v, want a refusal that names the targets", name, err)
				}
			}

			// A release from before the organization could select refuses a list entry that names
			// neither a folder nor an agent, and with it every start: the list never holds one.
			settings := func() (listed []ToolVersionPin, own any) {
				t.Helper()
				if err := st.View(ctx, tenant, func(sc store.Scope) error {
					org, err := sc.Org(ctx)
					if err != nil {
						return err
					}
					b, err := json.Marshal(org.Settings["tool_versions"])
					if err != nil {
						return err
					}
					own = org.Settings["tool_version_defaults"]
					return json.Unmarshal(b, &listed)
				}); err != nil {
					t.Fatal(err)
				}
				return listed, own
			}
			if listed, own := settings(); !slices.Equal(listed, selections[:2]) || own == nil {
				t.Fatalf("the stored list = %+v and the organization's own = %v, want %+v and its version apart", listed, own, selections[:2])
			}
			if err := choose(ToolVersionPin{Driver: "codex", Organization: true}); err != nil {
				t.Fatal(err)
			}
			starts(tenant, "codex", "", "", "")
			starts(tenant, "codex", later, "", "")
			starts(tenant, "codex", first, "", "0.1")
			if listed, own := settings(); !slices.Equal(listed, selections[:2]) || own != nil {
				t.Fatalf("after clearing it the stored list = %+v and the organization's own = %v, want %+v and none", listed, own, selections[:2])
			}
		})
	}
}

// A selection names an agent by its id, and a session the agent starts with its own token
// carries the agent's external identity. The selection reaches that session too, unless two
// agents have the identity: then it is not known which of them started it.
func TestAnAgentsVersionCoversTheSessionsItStartsItself(t *testing.T) {
	const identity = "agent:reports"
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			ctx := context.Background()
			var logs bytes.Buffer
			m.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
			tenant, other := ensureTenant(t, st, "own-token"), ensureTenant(t, st, "same-identity")
			register := func(in model.TenantID, name string) (id string) {
				t.Helper()
				if err := st.Mutate(ctx, in, func(sc store.Scope) error {
					agent, err := sc.Agents().Create(ctx, model.Agent{Name: name, ExternalID: identity, Kind: "codex", Status: model.StatusActive})
					id = agent.ID.String()
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return id
			}
			starts := func(in model.TenantID, driver, want string) {
				t.Helper()
				if got, err := m.ToolVersion(ctx, in, driver, "", identity); err != nil || got != want {
					t.Fatalf("the agent's own %s session starts %q (%v), want %q", driver, got, err, want)
				}
			}
			for _, pin := range []ToolVersionPin{
				{Driver: "codex", AgentRef: register(tenant, "Reports"), Version: "0.2"},
				{Driver: "codex", Organization: true, Version: "0.1"},
			} {
				if err := m.SetToolVersionPin(ctx, tenant, pin, "admin", model.ActorUser); err != nil {
					t.Fatal(err)
				}
			}
			register(other, "Reports of another organization")
			starts(tenant, "codex", "0.2")
			starts(tenant, "claude", "")
			starts(other, "codex", "")

			if strings.Contains(logs.String(), "several agents") {
				t.Errorf("the log has %q for an identity of one agent", logs.String())
			}
			register(tenant, "Reports again")
			starts(tenant, "codex", "0.1")
			if got := logs.String(); !strings.Contains(got, "several agents have this external identity") || !strings.Contains(got, identity) {
				t.Errorf("the log = %q, want it to name the identity that several agents have", got)
			}
		})
	}
}

// The reference of a launch may be the id of one agent and the external identity of another.
// It is the first one's: the other does not take the version selected for it, nor lend its own.
func TestAnAgentsIDComesBeforeAnExternalIdentityOfTheSameText(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			defer st.Close()
			ctx := context.Background()
			tenant := ensureTenant(t, st, "same-text")
			register := func(name, identity string) (id string) {
				t.Helper()
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					agent, err := sc.Agents().Create(ctx, model.Agent{Name: name, ExternalID: identity, Kind: "codex", Status: model.StatusActive})
					id = agent.ID.String()
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return id
			}
			first := register("First", "agent:first")
			second := register("Second", first)
			for id, version := range map[string]string{first: "0.1", second: "0.2"} {
				if err := m.SetToolVersionPin(ctx, tenant, ToolVersionPin{Driver: "codex", AgentRef: id, Version: version}, "admin", model.ActorUser); err != nil {
					t.Fatal(err)
				}
			}
			for ref, want := range map[string]string{first: "0.1", "agent:first": "0.1", second: "0.2"} {
				if got, err := m.ToolVersion(ctx, tenant, "codex", "", ref); err != nil || got != want {
					t.Errorf("a session as %q starts %q (%v), want %q", ref, got, err, want)
				}
			}
		})
	}
}

// A stored selection that does not say what it selects is an error, and so is one of another
// shape: never "nothing selected", which would start another version.
func TestStoredVersionSelectionsAreReadStrictly(t *testing.T) {
	entry := func(fields map[string]any) map[string]any {
		return map[string]any{"tool_versions": []any{fields}}
	}
	for name, settings := range map[string]map[string]any{
		"an entry with no target":          entry(map[string]any{"driver": "codex", "version": "0.1"}),
		"the organization inside the list": entry(map[string]any{"driver": "codex", "version": "0.1", "workspace_ref": "folder", "organization": true}),
		"an entry with no version":         entry(map[string]any{"driver": "codex", "workspace_ref": "folder"}),
		"an entry with no tool":            entry(map[string]any{"version": "0.1", "workspace_ref": "folder"}),
		"the organization with no version": {"tool_version_defaults": map[string]any{"codex": ""}},
		"the organization with no tool":    {"tool_version_defaults": map[string]any{"": "0.1"}},
		"the organization's of a list":     {"tool_version_defaults": []any{"codex"}},
		"the organization's of nothing":    {"tool_version_defaults": nil},
	} {
		if pins, err := readToolVersions(settings); !errors.Is(err, errToolVersionSettings) {
			t.Errorf("%s reads as %+v (%v), want an error", name, pins, err)
		}
	}
}

// The licensed ring of an earlier release reads the list with toolPins and writes back what it
// made of it. That takes nothing from the organization's own version and leaves all of it readable.
func TestTheListWrittenBackKeepsTheOrganizationsVersion(t *testing.T) {
	folder := ToolVersionPin{Driver: "codex", WorkspaceRef: "folder", Version: "0.1"}
	organization := ToolVersionPin{Driver: "codex", Organization: true, Version: "0.2"}
	settings := map[string]any{}
	writeToolVersions(settings, []ToolVersionPin{organization, folder})
	listed, err := toolPins(settings)
	if err != nil || !slices.Equal(listed, []ToolVersionPin{folder}) {
		t.Fatalf("the list = %+v (%v), want the folder's alone", listed, err)
	}
	folder.Version = "0.3"
	settings["tool_versions"] = []ToolVersionPin{folder}
	if pins, err := readToolVersions(settings); err != nil || !slices.Equal(pins, []ToolVersionPin{folder, organization}) {
		t.Errorf("after the list is written back = %+v (%v), want the folder's new version and the organization's", pins, err)
	}
}

func TestVersionResolverRefusesUnavailablePinAndHonorsOverride(t *testing.T) {
	unavailable := errors.New("pinned release is not installed")
	m := New(WithProviderDriver(NewCodexDriver()), WithProgramResolver(func(string) string { return "/latest/codex" }, func(context.Context, string, string) (string, error) { return "", unavailable }))
	if _, err := m.versionProgram(context.Background(), "codex", "0.1"); !errors.Is(err, unavailable) {
		t.Fatalf("pin downgraded: %v", err)
	}
	override := New(WithProviderDriver(NewCodexDriver()), WithDriverProgram("codex", "/override/codex"), WithProgramResolver(nil, func(context.Context, string, string) (string, error) {
		t.Fatal("override consulted stored pin")
		return "", unavailable
	}))
	if got, err := override.versionProgram(context.Background(), "codex", "0.1"); err != nil || got != "/override/codex" {
		t.Fatalf("override = %q %v", got, err)
	}
}

func TestToolRemovalRecognizesExecutableAliases(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "tool")
	if err := os.WriteFile(original, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(original, alias); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(root, "linked")
	if err := os.Link(original, linked); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	for _, path := range []string{alias, linked, "tool"} {
		m := New()
		m.rt.putLive(&liveRun{tenant: model.SystemTenantID, runRef: "alias-use", program: path})
		if unlock, err := m.LockUnusedTool(original); !errors.Is(err, ErrToolInUse) {
			if unlock != nil {
				unlock()
			}
			t.Fatalf("alias %s was admitted: %v", path, err)
		}
	}
}

type pinAuditFaultData struct {
	api.ModuleData
	dropped bool
}
type pinAuditFaultScope struct {
	store.Scope
	dropped bool
}
type pinAuditFaultLog struct {
	store.AuditLog
	dropped bool
}

func (s pinAuditFaultScope) Audit() store.AuditLog {
	return pinAuditFaultLog{s.Scope.Audit(), s.dropped}
}
func (a pinAuditFaultLog) Append(ctx context.Context, draft model.AuditDraft) (model.AuditEvent, error) {
	if strings.HasPrefix(draft.Action, "sessions.tool.") {
		if a.dropped {
			return model.AuditEvent{}, nil
		}
		return model.AuditEvent{}, errors.New("synthetic pin audit failure")
	}
	return a.AuditLog.Append(ctx, draft)
}
func (d pinAuditFaultData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.ModuleData.Mutate(ctx, tenant, func(sc store.Scope) error { return fn(pinAuditFaultScope{sc, d.dropped}) })
}
func TestToolPinRollsBackWhenAuditFailsOrIsDropped(t *testing.T) {
	for _, dropped := range []bool{false, true} {
		m := New()
		h := newHarness(t, m)
		tenant := h.createOrg(h.adminLogin(), fmt.Sprintf("pin-audit-%v", dropped))
		ws, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{Name: "Audit", RootPath: t.TempDir(), Actor: "admin", ActorKind: model.ActorUser})
		if err != nil {
			t.Fatal(err)
		}
		pin := ToolVersionPin{Driver: "claude", WorkspaceRef: ws.WorkspaceRef, Version: "2.1.261"}
		data := m.Data
		m.Data = pinAuditFaultData{data, dropped}
		if err := m.SetToolVersionPin(t.Context(), tenant, pin, "admin", model.ActorUser); err == nil {
			t.Fatal("missing audit admitted")
		}
		m.Data = data
		if got, err := m.ToolVersion(t.Context(), tenant, "claude", ws.WorkspaceRef, ""); err != nil || got != "" {
			t.Fatalf("failed audit retained pin: %q %v", got, err)
		}
	}
}

// Pause a real launch decision after executable selection but before registration.
// Removal cannot slip through the empty live registry in that interval.
type toolAdmissionRunner struct {
	Runner
	entered, release chan struct{}
}

func (r *toolAdmissionRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	close(r.entered)
	select {
	case <-r.release:
		return r.Runner.Launch(ctx, spec)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func TestToolRemovalRefusesDuringLaunchRegistration(t *testing.T) {
	runner := &toolAdmissionRunner{Runner: &fakeRunner{initSID: "pin-admission"}, entered: make(chan struct{}), release: make(chan struct{})}
	m := New(WithRunner(runner), WithProgram("/selected/claude"), WithSessionWorkspaceRoot(t.TempDir()), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "tool-admission")
	profile := ensureRuntimeTestProfileRef(t, m, tenant)
	started := make(chan error, 1)
	go func() {
		_, err := m.createRun(t.Context(), tenant, CreateRunParams{ProviderProfileRef: profile, Isolation: IsolationNative, Transport: TransportStreamJSON, Actor: "admin", ActorKind: model.ActorUser})
		started <- err
	}()
	select {
	case <-runner.entered:
	case <-time.After(testHangBound):
		t.Fatal("launch did not reach runner")
	}
	removed := make(chan error, 1)
	go func() {
		unlock, err := m.LockUnusedTool("/selected/claude")
		if unlock != nil {
			unlock()
		}
		removed <- err
	}()
	select {
	case err := <-removed:
		if !errors.Is(err, ErrToolInUse) {
			t.Errorf("removal passed launch admission: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("removal queued behind an active launch")
	}
	close(runner.release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	unlock, err := m.LockUnusedTool("/selected/claude")
	if unlock != nil {
		unlock()
	}
	if !errors.Is(err, ErrToolInUse) {
		t.Fatalf("registered launch not retained: %v", err)
	}
}
