// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ToolVersionPin selects a managed release for a registered folder, for an agent, or for the
// whole organization: every session and terminal no other selection covers, those with no
// folder among them. An empty version clears that selection. Agent selections outrank folder
// selections, and both outrank the organization's.
type ToolVersionPin struct {
	Driver       string `json:"driver"`
	WorkspaceRef string `json:"workspace_ref,omitempty"`
	AgentRef     string `json:"agent_ref,omitempty"`
	Organization bool   `json:"organization,omitempty"`
	Version      string `json:"version"`
}

// The organization's own selections stand apart from the list of the others: a release from
// before they existed refuses a list entry that names no folder and no agent, and every
// launch with it, so going back one release would stop the organization. It ignores this key.
const (
	settingToolVersions = "tool_versions"
	settingToolDefaults = "tool_version_defaults"
)

var errToolVersionSettings = errors.New("tool version settings are invalid")

// toolSetting reads one stored setting into out, strictly: a value of another shape is an
// error, never "nothing selected".
func toolSetting(settings map[string]any, key string, out any) error {
	v, ok := settings[key]
	if !ok {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if string(b) == "null" {
		return errToolVersionSettings
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%w: %w", errToolVersionSettings, err)
	}
	return nil
}

// toolPins returns the selections for a workspace or an agent, as the settings list them. The
// organization's own version is stored apart, because the list may not hold it: a list that did
// would be refused by the next read, and every session start with it. So this may be written back
// as it is, and to read or change every selection is for readToolVersions and writeToolVersions.
func toolPins(settings map[string]any) ([]ToolVersionPin, error) {
	pins := []ToolVersionPin{}
	if err := toolSetting(settings, settingToolVersions, &pins); err != nil {
		return nil, err
	}
	for _, p := range pins {
		if p.Driver == "" || p.Version == "" || p.Organization || (p.WorkspaceRef == "" && p.AgentRef == "") {
			return nil, errToolVersionSettings
		}
	}
	return pins, nil
}

// readToolVersions returns every version selection that settings hold, the organization's own
// among them. Only writeToolVersions puts them back.
func readToolVersions(settings map[string]any) ([]ToolVersionPin, error) {
	pins, err := toolPins(settings)
	if err != nil {
		return nil, err
	}
	defaults := map[string]string{}
	if err := toolSetting(settings, settingToolDefaults, &defaults); err != nil {
		return nil, err
	}
	for _, driver := range slices.Sorted(maps.Keys(defaults)) {
		if driver == "" || defaults[driver] == "" {
			return nil, errToolVersionSettings
		}
		pins = append(pins, ToolVersionPin{Driver: driver, Organization: true, Version: defaults[driver]})
	}
	return pins, nil
}

// writeToolVersions puts pins into settings where readToolVersions finds them.
func writeToolVersions(settings map[string]any, pins []ToolVersionPin) {
	listed, defaults := make([]ToolVersionPin, 0, len(pins)), map[string]string{}
	for _, p := range pins {
		if p.Organization {
			defaults[p.Driver] = p.Version
		} else {
			listed = append(listed, p)
		}
	}
	settings[settingToolVersions] = listed
	if len(defaults) == 0 {
		delete(settings, settingToolDefaults)
	} else {
		settings[settingToolDefaults] = defaults
	}
}

func (m *Module) ToolVersionPins(ctx context.Context, tenant model.TenantID) ([]ToolVersionPin, error) {
	var pins []ToolVersionPin
	if m.Data == nil {
		return nil, errors.New("tool version store unavailable")
	}
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		pins, err = readToolVersions(org.Settings)
		return err
	})
	return pins, err
}

func (m *Module) SetToolVersionPin(ctx context.Context, tenant model.TenantID, pin ToolVersionPin, actor, actorKind string) error {
	facts, ok := driverfacts.Lookup(pin.Driver)
	targeted := pin.WorkspaceRef != "" || pin.AgentRef != ""
	if !ok || !facts.Session || targeted == pin.Organization || len(pin.Version) > 128 || strings.ContainsAny(pin.Version, "/\\\x00") {
		return badRequest("Choose a session tool, either a registered workspace or agent or the whole organization, and an installed version.")
	}
	if m.Data == nil {
		return errors.New("tool version store unavailable")
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		if pin.WorkspaceRef != "" {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			if _, err := findWorkspaceRec(ctx, repo, pin.WorkspaceRef); err != nil {
				return err
			}
		}
		if pin.AgentRef != "" {
			id, err := model.ParseID(pin.AgentRef)
			if err != nil {
				return badRequest("Choose an agent in this organization.")
			}
			agent, err := sc.Agents().Get(ctx, id)
			if err != nil {
				return err
			}
			if agent.Status != model.StatusActive {
				return badRequest("Choose an active agent.")
			}
		}
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		pins, err := readToolVersions(org.Settings)
		if err != nil {
			return err
		}
		next := make([]ToolVersionPin, 0, len(pins)+1)
		for _, old := range pins {
			if old.Driver != pin.Driver || old.WorkspaceRef != pin.WorkspaceRef || old.AgentRef != pin.AgentRef {
				next = append(next, old)
			}
		}
		if pin.Version != "" {
			next = append(next, pin)
		}
		if org.Settings == nil {
			org.Settings = map[string]any{}
		}
		writeToolVersions(org.Settings, next)
		if _, err := sc.SetOrgSettings(ctx, org.Settings, org.Version); err != nil {
			return err
		}
		action := "sessions.tool.version_pinned"
		if pin.Version == "" {
			action = "sessions.tool.version_unpinned"
		}
		meta := map[string]any{"driver": pin.Driver, "version": pin.Version, "workspace_ref": pin.WorkspaceRef, "agent_ref": pin.AgentRef}
		if pin.Organization {
			meta["organization"] = true
		}
		ev, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: actor, ActorKind: actorKind, Action: action, TargetKind: "sessions.tool", Meta: meta})
		if err == nil && ev.Seq == 0 {
			return errors.New("tool version audit was not retained")
		}
		return err
	})
}

func (m *Module) ToolVersion(ctx context.Context, tenant model.TenantID, driver, workspace, agent string) (string, error) {
	// Business: a candidate ring gives its group's members the version under trial,
	// whatever pin they would otherwise resolve. Community's hook returns "".
	if version, err := m.ringToolVersion(ctx, tenant, driver, workspace, agent); err != nil || version != "" {
		return version, err
	}
	if m.Data == nil {
		return "", errors.New("tool version store unavailable")
	}
	var version string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		pins, err := readToolVersions(org.Settings)
		if err != nil {
			return err
		}
		ref, shared, err := selectionAgent(ctx, sc, pins, driver, agent)
		if err != nil {
			return err
		}
		if shared {
			m.warnf("sessions: several agents have this external identity, so no version selected for an agent applies to the sessions it starts",
				"tenant", tenant.String(), "driver", driver, "external_id", agent)
		}
		version = selectedVersion(pins, driver, workspace, ref)
		return nil
	})
	return version, err
}

// selectedVersion is the version that pins select for a session of driver in workspace, started
// as agent (selectionAgent): the agent's own for that workspace, then the agent's, then the
// workspace's, then the organization's. "" is none.
func selectedVersion(pins []ToolVersionPin, driver, workspace, agent string) string {
	var organization, folder, own, scoped string
	for _, p := range pins {
		if p.Driver != driver {
			continue
		}
		if p.Organization {
			organization = p.Version
		}
		if p.AgentRef == "" && p.WorkspaceRef == workspace && workspace != "" {
			folder = p.Version
		}
		if agent != "" && p.AgentRef == agent && (p.WorkspaceRef == "" || p.WorkspaceRef == workspace) {
			if p.WorkspaceRef != "" {
				scoped = p.Version
			} else {
				own = p.Version
			}
		}
	}
	return cmp.Or(scoped, own, folder, organization)
}

// selectionAgent is the reference by which the selections of driver know the agent of a
// session: its id. A session that the agent starts with its own token carries the agent's
// external identity instead. An id is taken as an id first, so an agent whose external
// identity is the id of another one does not take that agent's place. An identity of no agent
// stays as it came, and so does one that several agents have (shared), because it does not say
// which of them started the session: no selection has it.
func selectionAgent(ctx context.Context, sc store.Scope, pins []ToolVersionPin, driver, agent string) (ref string, shared bool, err error) {
	ofAnAgent := func(p ToolVersionPin) bool { return p.Driver == driver && p.AgentRef != "" }
	if agent == "" || !slices.ContainsFunc(pins, ofAnAgent) {
		return agent, false, nil
	}
	if id, notID := model.ParseID(agent); notID == nil {
		if _, err := sc.Agents().Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
			return agent, false, err
		}
	}
	agents, _, err := sc.Agents().List(ctx, model.Query{Limit: 2, Filters: []model.Filter{eq("external_id", agent)}})
	if err != nil || len(agents) == 0 {
		return agent, false, err
	}
	if len(agents) > 1 {
		return agent, true, nil
	}
	return agents[0].ID.String(), false, nil
}

func (m *Module) explicitToolProgram(driver string) string {
	if driver == providerDriverClaude && m.rt.programPinned {
		return m.rt.program
	}
	return m.rt.driverPrograms[driver]
}

func (m *Module) versionProgram(ctx context.Context, driver, version string) (string, error) {
	if p := m.explicitToolProgram(driver); p != "" {
		return p, nil
	}
	if m.rt.VersionProgramResolver == nil {
		return "", errors.New("pinned tool version resolver is unavailable")
	}
	p, err := m.rt.VersionProgramResolver(ctx, driver, version)
	if err == nil && p == "" {
		err = errors.New("pinned tool version is not installed; install it or clear the version pin")
	}
	return p, err
}

func (m *Module) resolveRunProgram(ctx context.Context, tenant model.TenantID, p CreateRunParams) (string, error) {
	program, _, err := m.resolveRunProgramProbed(ctx, tenant, p)
	return program, err
}

// resolveRunProgramProbed is resolveRunProgram that also answers what the version probe
// ran when the profile names its binary path: the launch holds the child to that file.
func (m *Module) resolveRunProgramProbed(ctx context.Context, tenant model.TenantID, p CreateRunParams) (string, *ProbedProgram, error) {
	if err := m.toolUpdateRefusal(p); err != nil {
		return "", nil, err
	}
	driver := launchDriverKey(p)
	// A superadmin's choice for this profile: refused where the deployment pins the tool,
	// otherwise still detected and version-probed, or the launch is refused.
	if p.profileBinaryPath != "" {
		probed, err := m.profileBinaryProgram(ctx, driver, p.profileBinaryPath)
		if err != nil {
			return "", nil, err
		}
		return probed.Path, &probed, nil
	}
	program, err := m.resolveNodeProgram(ctx, tenant, p, driver)
	return program, nil, err
}

// resolveNodeProgram is the node's own resolution: the deployment pin, a stored version
// selection, the managed install, then PATH.
func (m *Module) resolveNodeProgram(ctx context.Context, tenant model.TenantID, p CreateRunParams, driver string) (string, error) {
	if override := m.explicitToolProgram(driver); override != "" {
		return override, nil
	}
	// Standalone integrations keep their existing resolver contract. The engine wires both.
	if m.rt.VersionProgramResolver != nil {
		agent := p.AgentRef
		if agent == "" && p.ActorKind == model.ActorAgent {
			agent = p.Actor
		}
		// The selection is the organization's launch configuration (launchConfig): a person
		// confined to a department reads no organization row in their own Scope.
		version, err := m.ToolVersion(launchConfig(ctx), tenant, driver, p.WorkspaceRef, agent)
		if err != nil {
			m.warnf("sessions: stored tool version selection could not be read", "tenant", tenant.String(), "driver", driver, "error", redactErr(err))
			return "", &runErr{503, "Stored tool version selection could not be read; repair the organization settings before starting this session"}
		}
		if version != "" {
			program, err := m.versionProgram(ctx, driver, version)
			if err != nil {
				return "", badRequest(fmt.Sprintf("Pinned %s version %s is unavailable; install it from AI tools or clear the version selection of the workspace, the agent or the organization", driver, version))
			}
			return program, nil
		}
	}
	if d, ok := m.driverFor(driver); ok {
		program := m.driverProgram(d)
		if program == "" {
			name, exe := driver, d.DefaultProgram()
			if facts, ok := driverfacts.Lookup(driver); ok {
				name, exe = facts.Name, facts.Program
			}
			return "", &runErr{503, name + " is not installed on this node; install it from AI tools or pin its official " + exe + " executable"}
		}
		return program, nil
	}
	return m.claudeProgram(), nil
}

var ErrToolInUse = errors.New("tool_in_use")

// LiveToolSessions names the live sessions on this server whose process runs program.
func (m *Module) LiveToolSessions(program string) []string {
	m.rt.mu.Lock()
	live := make([]*liveRun, 0, len(m.rt.live))
	for _, lr := range m.rt.live {
		live = append(live, lr)
	}
	m.rt.mu.Unlock()
	var refs []string
	for _, lr := range live {
		if !lr.collectionConfirmed() && (sameToolProgram(lr.program, program) || sameToolIdentity(lr.programIdentity, program)) {
			refs = append(refs, lr.runRef)
		}
	}
	return refs
}

// LockUnusedTool holds launch admission until the caller finishes removing a release.
// Retained attach tails are safe only after the runtime confirms collection.
func (m *Module) LockUnusedTool(program string) (func(), error) {
	if !m.rt.toolMu.TryLock() {
		return nil, fmt.Errorf("%w: a tool operation is active or its child collection is unconfirmed", ErrToolInUse)
	}
	if refs := m.LiveToolSessions(program); len(refs) > 0 {
		m.rt.toolMu.Unlock()
		return nil, fmt.Errorf("%w: session %s uses this release", ErrToolInUse, refs[0])
	}
	return m.rt.toolMu.Unlock, nil
}

func sameToolProgram(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if path, err := exec.LookPath(a); err == nil {
		a = path
	}
	if path, err := exec.LookPath(b); err == nil {
		b = path
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	pa, ea := filepath.EvalSymlinks(a)
	pb, eb := filepath.EvalSymlinks(b)
	if ea == nil && eb == nil && pa == pb {
		return true
	}
	fa, ea := os.Stat(a)
	fb, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(fa, fb)
}

// Freeze aliases before exec: PATH and symlink changes must not rewrite the
// identity of a child already started from an older managed release.
func toolProgramIdentity(program string) (string, fs.FileInfo) {
	path, err := exec.LookPath(program)
	if err != nil {
		return program, nil
	}
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		path = canonical
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	identity, _ := os.Stat(path)
	return path, identity
}

func sameToolIdentity(identity fs.FileInfo, program string) bool {
	if identity == nil {
		return false
	}
	_, candidate := toolProgramIdentity(program)
	return candidate != nil && os.SameFile(identity, candidate)
}
