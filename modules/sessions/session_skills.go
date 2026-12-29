// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/skillset"
)

// SessionSkillsSource is the composition root's tenant-pinned catalog door. It
// resolves only a persisted admitted run, never caller-supplied target IDs.
type SessionSkillsSource interface {
	// ResolveSessionSkills answers ErrSkillsOff while the skills module does not run.
	ResolveSessionSkills(context.Context, model.TenantID, string) (skillset.Selection, error)
	ReadSessionSkillFiles(context.Context, model.TenantID, skillset.Selection) ([]skillset.DeliveryFile, error)
}

// ErrSkillsOff is what the composition root answers while the skills module does not run:
// a session starts without assigned skills and a folder is not made a wiki. It is asked at
// each use, because an administrator turns modules on and off while the engine runs.
var ErrSkillsOff = errors.New("the skills module does not run")

var pdeclSkillsSelection = func() *model.ColumnDecl {
	none := model.None("immutable skill pin provenance, not a principal or launch grant: session_skills.go:70, session_skills.go:316")
	// An assignment to a person names the account whose session received its skill.
	target := model.KindRef("target_kind", "")
	text := model.Scan(model.ClassThirdPartyText)
	return model.Nested(skillset.Selection{}, model.ClassEvidence,
		model.Leaf("digest", none), model.Leaf("members[].pack_id", none), model.Leaf("members[].pack_revision_id", none), model.Leaf("members[].manifest_digest", none),
		model.Leaf("members[].kind", none), model.Leaf("members[].name", text), model.Leaf("members[].directory", text), model.Leaf("members[].skill_digest", none), model.Leaf("members[].content_digest", none),
		model.Leaf("members[].origins[].target_kind", none), model.Leaf("members[].origins[].target_id", target), model.Leaf("members[].origins[].assignment_id", none),
		model.Leaf("members[].overrides[].target_kind", none), model.Leaf("members[].overrides[].target_id", target), model.Leaf("members[].overrides[].pack_id", none), model.Leaf("members[].overrides[].pack_revision_id", none))
}()

// UseSessionSkills wires native discovery without writing into account homes or
// user repositories. Native launches reserve discovery even before their first pin.
func (m *Module) UseSessionSkills(source SessionSkillsSource, homeRoot string) error {
	root, err := validateSessionWorkspaceRoot(homeRoot, m.dirOwnerCheck())
	if err != nil {
		return err
	}
	if source == nil {
		return errors.New("session skills source is unavailable")
	}
	m.rt.sessionSkills, m.rt.sessionSkillHomesRoot = source, root
	m.nameHomesFolder(root)
	return nil
}

// PinSessionSkillsSelection is called by the trusted composition root in its
// transaction. Each launch or live delivery resolves the current stored targets.
// Target IDs and lineage come from stored rows.
func (m *Module) PinSessionSkillsSelection(ctx context.Context, sc store.Scope, runRef string, catalog SkillsSelectionResolver) (skillset.Selection, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return skillset.Selection{}, err
	}
	rec, err := findRunRec(ctx, repo, runRef)
	if err != nil {
		return skillset.Selection{}, err
	}
	if err := fenceWithin(ctx, sc, rec.String(colRunClaimSID), rec.String(colClaimHolder), rec.Int(colClaimFence), m.now()); err != nil {
		return skillset.Selection{}, err
	}
	targets, err := m.runSkillsTargets(ctx, sc, rec)
	if err != nil {
		return skillset.Selection{}, err
	}
	selection, err := catalog.ResolveStoredSelection(ctx, sc, targets)
	if err != nil {
		return selection, err
	}
	encoded, err := json.Marshal(selection)
	if err != nil {
		return selection, err
	}
	rec[colRunSkillsSelection] = string(encoded)
	_, err = repo.Update(ctx, rec)
	return selection, err
}

// RefuseReferencedSkillsPack fences retirement against live deliveries. Stopped
// conversations resolve current assignments on resume; historical pins are evidence.
func (m *Module) RefuseReferencedSkillsPack(ctx context.Context, sc store.Scope, packID model.ID) error {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return err
	}
	return store.WalkPages(ctx, repo.List, model.Query{Limit: 100, Filters: []model.Filter{eq(colState, stateRunning)}}, math.MaxInt, func(rows []model.Record) error {
		for _, row := range rows {
			saved := row.String(colRunSkillsSelection)
			if saved == "" {
				continue
			}
			var selection skillset.Selection
			if err := json.Unmarshal([]byte(saved), &selection); err != nil {
				return store.ErrStoreUnavailable
			}
			for _, member := range selection.Members {
				if member.PackID == packID.String() {
					return &skillset.ImportError{Code: "pack_in_use", Message: "This skills pack is still delivered to a live conversation. Unassign it before removing it."}
				}
			}
		}
		return nil
	})
}

// RunAssignmentTargets is the stored target tree of an admitted run, the one its
// skills are pinned from, for other assignments (MCP servers) to read the same
// tree. sc is the composition root's tenant scope; runRef comes from the run's
// authenticated session credential, never from a caller.
func (m *Module) RunAssignmentTargets(ctx context.Context, sc store.Scope, runRef string) ([]skillset.StoredTarget, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return nil, err
	}
	rec, err := findRunRec(ctx, repo, runRef)
	if err != nil {
		return nil, err
	}
	return m.runSkillsTargets(ctx, sc, rec)
}

func (m *Module) runSkillsTargets(ctx context.Context, sc store.Scope, rec model.Record) ([]skillset.StoredTarget, error) {
	var out []skillset.StoredTarget
	workspaceID := model.ID(rec.String(colRunAuthzWorkspaceID))
	if !workspaceID.IsZero() {
		workspace, err := sc.Workspaces().Get(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "workspace", ID: workspaceID.String()}, Version: workspace.Version, WorkspaceID: workspaceID})
	}
	if profile := rec.String(colRunProfileID); profile != "" {
		stored, err := m.ReadSkillsTarget(ctx, sc, "profile", profile, false)
		if err != nil {
			return nil, err
		}
		out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "profile", ID: profile}, Version: stored.Version})
	}
	if folder := rec.String(colWorkspaceRef); folder != "" {
		stored, err := m.ReadSkillsTarget(ctx, sc, "folder", folder, false)
		if err != nil {
			return nil, err
		}
		out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "folder", ID: folder}, Version: stored.Version})
	}
	// Edit files and run commands is the engine's own rules, not a stored template: it
	// carries no skills.
	if template := rec.String(colTemplateID); template != "" && template != EditsAndCommandsRef {
		stored, err := m.ReadSkillsTarget(ctx, sc, "template", template, false)
		if err != nil {
			return nil, err
		}
		out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "template", ID: template}, Version: stored.Version, WorkspaceID: stored.WorkspaceID})
	}
	if agentRef := rec.String(colRunAgentRef); agentRef != "" {
		agents, page, err := sc.Agents().List(ctx, model.Query{Limit: 2, Filters: []model.Filter{eq("external_id", agentRef)}})
		if err != nil {
			return nil, err
		}
		if page.HasMore || len(agents) > 1 {
			return nil, store.ErrConflict
		}
		// An admitted external identity need not have a catalog agent target.
		if len(agents) == 0 {
			out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "session", ID: rec.String(colRunRef)}, Version: rec.Int(model.ColVersion), WorkspaceID: workspaceID})
			return out, nil
		}
		agent := agents[0]
		effective := agent.WorkspaceID
		if effective.IsZero() {
			def, err := sc.DefaultWorkspace(ctx)
			if err != nil {
				return nil, err
			}
			effective = def.ID
		}
		if effective != workspaceID {
			return nil, store.ErrConflict
		}
		out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "agent", ID: agent.ID.String()}, Version: agent.Version, WorkspaceID: workspaceID})
		members, page, err := sc.AgentGroupMembers().List(ctx, model.Query{Limit: skillset.MaxSelectionGroups + 1, Filters: []model.Filter{eq("agent_id", agent.ID.String())}})
		if err != nil {
			return nil, err
		}
		if page.HasMore || len(members) > skillset.MaxSelectionGroups {
			return nil, store.ErrConflict
		}
		for _, member := range members {
			group, err := sc.AgentGroups().Get(ctx, member.GroupID)
			if err != nil {
				return nil, err
			}
			effective := group.WorkspaceID
			if effective.IsZero() {
				def, err := sc.DefaultWorkspace(ctx)
				if err != nil {
					return nil, err
				}
				effective = def.ID
			}
			if effective != workspaceID {
				continue
			}
			out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "agent_group", ID: group.ID.String()}, Version: group.Version, WorkspaceID: workspaceID})
		}
	}
	out = append(out, skillset.StoredTarget{Target: skillset.Target{Kind: "session", ID: rec.String(colRunRef)}, Version: rec.Int(model.ColVersion), WorkspaceID: workspaceID})
	return out, nil
}

type sessionSkillDelivery struct {
	tenant model.TenantID
	runRef string
	runCtx context.Context
	params CreateRunParams
	spec   LaunchSpec
	dir    string
	digest string
}

// RefreshSessionSkills re-resolves this tenant's active discovery trees after a
// committed catalog change. Unchanged selections do not rewrite files or audit.
func (m *Module) RefreshSessionSkills(ctx context.Context, tenant model.TenantID) error {
	m.rt.skillsMu.Lock()
	defer m.rt.skillsMu.Unlock()
	var errs []error
	for _, delivery := range m.rt.skillDeliveries {
		if delivery.tenant != tenant || delivery.runCtx.Err() != nil {
			continue
		}
		spec := delivery.spec
		if spec.Confinement != nil {
			policy := *spec.Confinement
			spec.Confinement = &policy
		}
		if err := m.deliverSessionSkills(ctx, delivery.runCtx, tenant, delivery.runRef, delivery.params, &spec, delivery); err != nil {
			errs = append(errs, fmt.Errorf("refresh session skills %s: %w", delivery.runRef, err))
		} else if live, ok := m.rt.getLive(tenant, delivery.runRef); ok {
			live.commands.dirty.Store(true)
		}
	}
	return errors.Join(errs...)
}

func (m *Module) prepareSessionSkills(ctx, runCtx context.Context, tenant model.TenantID, runRef string, p CreateRunParams, spec *LaunchSpec) error {
	m.rt.skillsMu.Lock()
	defer m.rt.skillsMu.Unlock()
	return m.deliverSessionSkills(ctx, runCtx, tenant, runRef, p, spec, nil)
}

func (m *Module) deliverSessionSkills(ctx, runCtx context.Context, tenant model.TenantID, runRef string, p CreateRunParams, spec *LaunchSpec, existing *sessionSkillDelivery) error {
	if m.rt.sessionSkills == nil {
		return nil
	}
	selection, err := m.rt.sessionSkills.ResolveSessionSkills(ctx, tenant, runRef)
	if errors.Is(err, ErrSkillsOff) {
		return nil
	}
	if err != nil {
		return err
	}
	if existing != nil && existing.digest == selection.Digest {
		return nil
	}
	if spec.RunOn != "" && len(selection.Members) == 0 {
		return nil
	}
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return err
	}
	driver := rec.String(colRunProfileDriver)
	if spec.RunOn != "" && len(selection.Members) > 0 {
		refusal := skillset.RefuseDelivery(driver, true, []string{selection.Members[0].Kind})
		return &runErr{refusal.Status, refusal.Reason}
	}
	kinds := make([]string, 0, len(selection.Members))
	for _, member := range selection.Members {
		kinds = append(kinds, member.Kind)
	}
	if refusal := skillset.RefuseDelivery(driver, false, kinds); refusal != nil {
		// Degrade gracefully when a workspace or folder holds skills or components that this
		// session's tool has no documented native delivery for: record a warning and audit
		// note, keep any deliverable SKILL.md members, and launch without aborting with 503.
		var kept, skipped []skillset.SelectedMember
		for _, member := range selection.Members {
			if skillset.DeliverableMemberKind(driver, member.Kind) {
				kept = append(kept, member)
			} else {
				skipped = append(skipped, member)
			}
		}
		m.warnf("sessions: skipping unsupported assigned skill content for tool",
			"run_ref", runRef, "driver", driver, "reason", refusal.Reason, "skipped", len(skipped))
		if rec.String(model.ColID) != "" {
			actor, actorKind := p.Actor, p.ActorKind
			if actor == "" {
				actor = "system:sessions"
			}
			if actorKind == "" {
				actorKind = model.ActorSystem
			}
			_ = m.authorizedMutate(ctx, tenant, Lease{SID: rec.String(colRunClaimSID), Holder: rec.String(colClaimHolder), Fence: rec.Int(colClaimFence)}, func(sc store.Scope) error {
				_, aerr := sc.Audit().Append(ctx, model.AuditDraft{
					Actor: actor, ActorKind: actorKind, Action: "sessions.skills.degraded",
					TargetKind: runKind, TargetID: model.ID(rec.String(model.ColID)),
					Meta: map[string]any{"run_ref": runRef, "driver": driver, "reason": refusal.Reason, "skipped": skipped},
				})
				return aerr
			})
		}
		if len(kept) == 0 {
			return nil
		}
		selection.Members = kept
	}
	if driver == providerDriverClaude || driver == providerDriverOpenCode {
		// Skills and commands share the tool's slash namespace; agents do not.
		// Refuse an ambiguous native alias instead of letting the tool hide one
		// (OpenCode 1.19.3 skips a skill whose name a command already has).
		slashNames := map[string]string{}
		for _, member := range selection.Members {
			if member.Kind != "" && member.Kind != "command" {
				continue
			}
			name := strings.TrimPrefix(member.Name, "command:")
			if kind, exists := slashNames[name]; exists && kind != member.Kind {
				return &runErr{503, fmt.Sprintf("assigned skill and command use the same %s slash name %q", toolDisplayName(driver), name)}
			}
			slashNames[name] = member.Kind
		}
	}
	facts, known := driverfacts.Lookup(driver)
	if len(selection.Members) == 0 && (!known || facts.SkillsDir == "" || spec.Isolation != IsolationNative || spec.Confinement == nil) {
		return nil
	}
	if spec.Confinement == nil {
		return &runErr{503, "assigned skills require filesystem confinement"}
	}
	if spec.Isolation != IsolationNative {
		return &runErr{503, "assigned skills require a native tool HOME"}
	}
	files, err := m.rt.sessionSkills.ReadSessionSkillFiles(ctx, tenant, selection)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(slices.Clone(files), func(f skillset.DeliveryFile) bool {
		return !skillset.DeliverableMemberKind(driver, f.Kind)
	})
	if len(files) == 0 && len(selection.Members) != 0 {
		return errors.New("assigned skills have no verified files")
	}
	var agents []string // a skill's @name of one starts it (openCodeSkill)
	for _, file := range files {
		if file.Kind == "agent" {
			agents = append(agents, strings.TrimSuffix(path.Base(file.Path), ".md"))
		}
	}
	for i, file := range files {
		switch file.Kind {
		case "": // portable skills keep their documented driver-specific folder
			if driver == providerDriverOpenCode && path.Base(file.Path) == "SKILL.md" {
				if err := openCodeSkill(spec.Dir, file.Path, file.Bytes, agents); err != nil {
					return err
				}
			}
		case "agent", "command", "rule":
			if file.Kind == "rule" {
				if file.Imports {
					return &runErr{503, fmt.Sprintf("assigned rules with file imports cannot be delivered to %s in a governed session; copy the referenced instructions into the rule", facts.Name)}
				}
				if file.Scoped {
					return &runErr{503, fmt.Sprintf("assigned path-scoped rules cannot be delivered to %s in a governed session", facts.Name)}
				}
			} else if driver == providerDriverOpenCode {
				if files[i].Bytes, err = openCodeComponent(file.Kind, file.Path, file.Bytes); err != nil {
					return err
				}
			}
		default:
			return errors.New("invalid verified instruction kind")
		}
	}
	root, err := validateSessionWorkspaceRoot(m.rt.sessionSkillHomesRoot, m.dirOwnerCheck())
	if err != nil {
		return err
	}
	if pathsOverlap(root, spec.Dir) {
		return errors.New("skill HOME root overlaps the session workspace")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir := ""
	if existing != nil {
		dir = existing.dir
	} else {
		dir, err = os.MkdirTemp(root, runRef+"-")
		if err != nil {
			return err
		}
	}
	cleanup := func() {
		if err := os.RemoveAll(dir); err != nil {
			m.warnf("sessions: skill HOME cleanup failed", "run_ref", runRef, "error", redactErr(err))
		}
	}
	keep := false
	defer func() {
		if !keep && existing == nil {
			cleanup()
		}
	}()
	home := filepath.Join(dir, "home")
	destination := filepath.Join(home, filepath.FromSlash(facts.SkillsDir))
	native := filepath.Dir(destination)
	components := native
	if driver == providerDriverOpenCode {
		components = filepath.Join(home, openCodeComponentsDir)
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		return err
	}
	if driver == providerDriverGemini && existing == nil {
		// Gemini resolves both configuration and global skills from GEMINI_CLI_HOME.
		// Keep the selected, already-validated configuration via a link, rather
		// than copying credentials into the temporary discovery home.
		if p.ProviderHome == nil || p.ProviderHome.ConfigHome == "" {
			return errors.New("Gemini CLI skill delivery needs the selected configuration home") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Gemini CLI
		}
		if err := os.Symlink(p.ProviderHome.ConfigHome, filepath.Join(home, geminiConfigDirName)); err != nil {
			return err
		}
	}
	// HOME itself is read-only, so a child cannot replace its discovery directory.
	// Writable caches are siblings; the account's configuration home keeps its
	// existing grant. A writable HOME ancestor would reopen the skill tree.
	for _, cache := range []string{".cache", ".local"} {
		path := filepath.Join(home, cache)
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, path)
		spec.ConfinementJudgedHomes = append(spec.ConfinementJudgedHomes, judgedHomeDir(path))
	}
	// Keep discovery directory inodes: the child's confinement is attached to
	// them. Only the engine can replace their contents.
	for _, base := range []string{destination, filepath.Join(components, "agents"), filepath.Join(components, "commands"), filepath.Join(components, "rules")} {
		if err := os.MkdirAll(base, 0700); err != nil {
			return err
		}
		if existing != nil {
			entries, err := os.ReadDir(base)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if err := os.RemoveAll(filepath.Join(base, entry.Name())); err != nil {
					return err
				}
			}
		}
	}
	var rules []string
	for _, file := range files {
		if !fs.ValidPath(file.Path) || strings.Contains(file.Path, "\\") || file.Mode&0222 != 0 {
			return errors.New("invalid verified skill file")
		}
		base := destination
		if file.Kind != "" {
			folder := map[string]string{"agent": "agents", "command": "commands", "rule": "rules"}[file.Kind]
			base = filepath.Join(components, folder)
		}
		name := filepath.Join(base, filepath.FromSlash(file.Path))
		if file.Kind == "rule" {
			rules = append(rules, name)
		}
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, file.Mode.Perm())
		if err != nil {
			return err
		}
		_, writeErr := f.Write(file.Bytes)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	// Keep the account's own discovery entries visible. Assigned names take
	// precedence; removing a pin reveals the original entry again. Account paths
	// use their existing home grants: a child-writable discovery path must never
	// add a grant that could follow a symlink outside that home.
	if home := p.ProviderHome; home != nil {
		if err := m.linkAccountSkills(ctx, tenant, runRef, driver, home.UserHome, facts.SkillsDir, destination); err != nil {
			return err
		}
		// Claude Code keeps the account's skills in its configuration home, which is not under
		// HOME on the server's own login. A governed launch leaves that home's settings out
		// (--setting-sources), and its skills with them.
		if driver == providerDriverClaude && filepath.Join(home.ConfigHome, "skills") != filepath.Join(home.UserHome, filepath.FromSlash(facts.SkillsDir)) {
			if err := m.linkAccountSkills(ctx, tenant, runRef, driver, home.ConfigHome, "skills", destination); err != nil {
				return err
			}
		}
	}
	if driver == providerDriverClaude && existing == nil {
		// Session-only native discovery works even when governed launches disable
		// mutable project settings. The login/configuration HOME stays unchanged.
		if err := os.MkdirAll(filepath.Join(native, ".claude-plugin"), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(native, ".claude-plugin", "plugin.json"), []byte(`{"name":"olivares"}`), 0444); err != nil {
			return err
		}
		spec.Args = append(spec.Args, "--plugin-dir", native)
		// Rules have no plugin slot. Claude's explicit additional-directory
		// memory discovery reads this private HOME's .claude/rules, without
		// enabling mutable project settings or changing the account config.
		// https://code.claude.com/docs/en/memory#load-from-additional-directories
		spec.Args = append(spec.Args, "--add-dir", home)
		spec.Env = append(spec.Env, EnvVar{Name: "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD", Value: "1"})
	}
	if driver == providerDriverOpenCode && len(rules) > 0 {
		if err := addOpenCodeInstructions(spec, rules); err != nil {
			return err
		}
	}
	if components != native {
		spec.Confinement.Sealed = append(spec.Confinement.Sealed, components)
		spec.ConfinementSealedTrees = append(spec.ConfinementSealedTrees, components)
	}
	for i := range spec.Env {
		if spec.Env[i].Name == envUserHome || driver == providerDriverGemini && spec.Env[i].Name == facts.ConfigHomeEnv {
			spec.Env[i].Value = home
		}
	}
	spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, home)
	spec.Confinement.Sealed = append(spec.Confinement.Sealed, native)
	spec.ConfinementSealedTrees = append(spec.ConfinementSealedTrees, native)
	spec.ConfinementRequired, spec.ConfinementRequireTruncateProtection = true, true
	err = m.authorizedMutate(ctx, tenant, Lease{SID: rec.String(colRunClaimSID), Holder: rec.String(colClaimHolder), Fence: rec.Int(colClaimFence)}, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		current, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		if current.String(colRuntimeLaunchID) != rec.String(colRuntimeLaunchID) {
			return store.ErrConflict
		}
		ev, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: p.Actor, ActorKind: p.ActorKind, Action: "sessions.skills.delivered", TargetKind: runKind, TargetID: model.ID(rec.String(model.ColID)), Meta: map[string]any{"run_ref": runRef, "runtime_launch_id": rec.String(colRuntimeLaunchID), "sha256": selection.Digest, "members": selection.Members}})
		if err == nil && ev.Seq == 0 {
			return errors.New("session skills delivery audit was not persisted")
		}
		return err
	})
	if err != nil {
		return err
	}
	keep = true
	if existing != nil {
		existing.digest = selection.Digest
		return nil
	}
	if m.rt.skillDeliveries == nil {
		m.rt.skillDeliveries = make(map[string]*sessionSkillDelivery)
	}
	// Refresh needs discovery facts, not the launched process's environment,
	// credentials or mutable launch slices.
	deliverySpec := LaunchSpec{Dir: spec.Dir, RunOn: spec.RunOn, Isolation: spec.Isolation, Confinement: &confine.Policy{}}
	deliveryParams := CreateRunParams{ProviderHome: p.ProviderHome, Actor: p.Actor, ActorKind: p.ActorKind}
	delivery := &sessionSkillDelivery{tenant: tenant, runRef: runRef, runCtx: runCtx, params: deliveryParams, spec: deliverySpec, dir: dir, digest: selection.Digest}
	key := liveKey(tenant, runRef)
	m.rt.skillDeliveries[key] = delivery
	context.AfterFunc(runCtx, func() {
		m.rt.skillsMu.Lock()
		defer m.rt.skillsMu.Unlock()
		if m.rt.skillDeliveries[key] == delivery {
			delete(m.rt.skillDeliveries, key)
		}
		cleanup()
	})
	return nil
}

// linkAccountSkills links the entries of home/dir, a skills folder of the account, into the
// session's discovery folder, except the names that folder already has. A folder that cannot be read
// is left out of the session, with a warning.
func (m *Module) linkAccountSkills(ctx context.Context, tenant model.TenantID, runRef, driver, home, dir, destination string) error {
	if home == "" {
		return nil
	}
	entries, err := m.accountSkills(ctx, tenant, driver, home, dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.warnf("sessions: account skills discovery skipped", "run_ref", runRef, "error", redactErr(err))
		}
		return nil
	}
	for _, entry := range entries {
		name := filepath.Join(destination, entry.Name())
		if _, err := os.Lstat(name); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Symlink(filepath.Join(home, filepath.FromSlash(dir), entry.Name()), name); err != nil {
			return err
		}
	}
	return nil
}

// accountSkills lists home/dir. The homes of the server's own user are open only where its login is
// (ServerLoginOpen).
func (m *Module) accountSkills(ctx context.Context, tenant model.TenantID, driver, home, dir string) ([]fs.DirEntry, error) {
	engineHome, err := os.UserHomeDir()
	if err == nil {
		engineHome, err = filepath.EvalSymlinks(engineHome)
	}
	if err != nil {
		return nil, err
	}
	engineConfig := ""
	if rel, ok := standardConfigDir(driver); ok {
		engineConfig = filepath.Join(engineHome, rel)
		if resolved, err := filepath.EvalSymlinks(engineConfig); err == nil {
			engineConfig = resolved
		}
	}
	if (home == engineHome || home == engineConfig) && (m.ServerLoginOpen == nil || !m.ServerLoginOpen(ctx, tenant)) {
		return nil, errors.New("server home skills are not available to this organization")
	}
	// The driver-owned path has fixed depth. Open each component as a real
	// directory so neither intermediate nor final links can expose names.
	account, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(dir, "/") {
		next, openErr := openRealDir(account, part)
		if err := errors.Join(openErr, account.Close()); err != nil {
			if next != nil {
				_ = next.Close()
			}
			return nil, err
		}
		account = next
	}
	entries, err := readDirBounded(ctx, account, skillset.MaxFiles)
	return entries, errors.Join(err, account.Close())
}

// SkillsSelectionResolver resolves what a run's stored targets select: the skills
// catalog's read inside the caller's transaction (modules/skills
// Module.ResolveStoredSelection), which the composition root supplies to
// PinSessionSkillsSelection. The sessions module names nothing else of the catalog.
type SkillsSelectionResolver interface {
	ResolveStoredSelection(context.Context, store.Scope, []skillset.StoredTarget) (skillset.Selection, error)
}
