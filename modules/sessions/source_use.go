// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A source binding (Olivares AI Engineer) allows or forbids a model, a provider or an MCP
// server for a department, a folder, a person, a group, a role, an agent or one session.
// The session's own uses are decided here, with the facts of the session the product
// launched: at launch for the model and provider it starts on, at each request its tool
// sends to a provider for the model that request names (egress.Policy.UseModel), and at the
// MCP doors for each server (the composition root's mcp management). The preview of a
// session asks the same question with the same facts (SessionSourceUse).

// Kinds of source a session uses that a binding can name.
const (
	SourceKindModel    = "model"
	SourceKindProvider = "provider"
	SourceKindMCP      = "mcp"
	SourceKindProfile  = "profile"
	SourceKindTool     = "tool"
)

// SourceUse is where a session uses sources: the person it acts for, its session, its
// department, its folder and its agent.
type SourceUse struct {
	// Person is the person the session acts for. A launch with an authenticated caller
	// carries the caller; otherwise only PersonID is known and the port loads the person.
	Person   auth.Principal
	PersonID model.ID
	// Session is the session's launch id (its core Session's external id); "" before the
	// session exists.
	Session string
	// Workspace is a department the use names itself; zero for a session, which its folder
	// and its person place.
	Workspace model.ID
	// Folder is the registered folder the session works in (its Resource id); zero for none.
	Folder model.ID
	// Agent is the external id of the agent the session runs as; "" for none.
	Agent string
}

// SourceVerdict is the bindings' answer on one use of a source. Binding names the binding
// that refused it (its id), when one binding did: for the record, never for the person. A
// refusal without one is a use the source's allow bindings do not name.
type SourceVerdict struct {
	Allowed bool
	// Assigned says an allow binding names this use: it is not merely a source nobody bound.
	Assigned bool
	Reason   string
	Binding  string
}

// SourceAccess decides one use of a bound source. An error is a refusal (deny-closed): the
// bindings could not be read.
type SourceAccess interface {
	MayUseSource(ctx context.Context, tenant model.TenantID, use SourceUse, kind, ref string) (SourceVerdict, error)
}

// errSourceUnread is the refusal when the bindings cannot be read.
var errSourceUnread = &runErr{http.StatusServiceUnavailable, "your organization's source bindings could not be read, so this session cannot use its sources; try again, and ask an administrator if it persists"}

// sourceKindName is how a refusal names a kind of source.
func sourceKindName(kind string) string {
	switch kind {
	case SourceKindModel:
		return "model"
	case SourceKindProvider:
		return "provider"
	case SourceKindMCP:
		return "MCP server"
	case SourceKindProfile:
		return "provider profile"
	case SourceKindTool:
		return "AI tool"
	}
	return "source"
}

// SourceRefusal is the sentence a person reads when a binding refuses a source: what was
// refused and what to do. It names the source the person asked for and nothing of the
// bindings: which one refused, and whom else they name, is the administrators' to read in
// the record.
func SourceRefusal(kind, ref string) string {
	name := sourceKindName(kind)
	return "Your organization does not let you use the " + name + " " + ref + " here. Choose another " + name + ", or ask an administrator to change its source binding."
}

// sourceBindingRefusedCode is the stable code of a source binding's refusal; source_type and
// source_ref name the source the person asked for, so a client can say it in its own language.
const sourceBindingRefusedCode = "source_binding_refused"

// sourceRefusalErr is the 403 a person's launch, resume or tool call gets when a binding
// refuses the source kind ref.
func sourceRefusalErr(kind, ref string) error {
	return &detailedRunErr{
		codedRunErr: &codedRunErr{forbiddenErr(SourceRefusal(kind, ref)), sourceBindingRefusedCode},
		fields:      map[string]string{"source_type": kind, "source_ref": ref},
	}
}

// sessionSources are the sources a session runs on: its model, its provider record, its
// provider profile and its AI tool. Every one a binding can name is decided at launch, at
// resume and at each request the session sends to its provider.
type sessionSources struct {
	model, providerRecord, profile, driver string
}

// launchSources are the sources a launch or resume starts on.
func launchSources(p *CreateRunParams) sessionSources {
	out := sessionSources{model: p.Model}
	if home := p.ProviderHome; home != nil {
		out.providerRecord, out.profile, out.driver = home.ProviderRecordRef, home.ProfileID, home.Driver
	}
	if out.profile == "" {
		out.profile = p.ProviderProfileRef
	}
	return out
}

// runSources are the sources a stored run runs on.
func runSources(rec model.Record) sessionSources {
	return sessionSources{
		model: rec.String(colRunModelRef), providerRecord: rec.String(colRunProviderRecordRef),
		profile: rec.String(colRunProfileID), driver: rec.String(colRunProfileDriver),
	}
}

// refuseSource asks the port for one source; nil when it may be used or no port is wired
// (a build without source bindings). A refusal is written in the record: who, which source,
// which binding.
func (m *Module) refuseSource(ctx context.Context, tenant model.TenantID, use SourceUse, kind, ref string) error {
	_, err := m.decideSource(ctx, tenant, use, kind, ref, false)
	return err
}

// decideSource is refuseSource that also says whether an allow binding names this use of the
// source. With onlyForbids, not being on the source's allow list is no refusal.
func (m *Module) decideSource(ctx context.Context, tenant model.TenantID, use SourceUse, kind, ref string, onlyForbids bool) (assigned bool, err error) {
	ref = strings.TrimSpace(ref)
	if m.rt.SourceAccess == nil || ref == "" {
		return false, nil
	}
	verdict, err := m.rt.SourceAccess.MayUseSource(launchConfig(ctx), tenant, use, kind, ref)
	if err != nil {
		if !auth.CallerLeft(ctx) {
			m.warnf("sessions: source bindings could not be read", "kind", kind, "err", redactErr(err))
		}
		return false, errSourceUnread
	}
	if !verdict.Allowed && (!onlyForbids || verdict.Binding != "") {
		m.recordSourceRefused(ctx, tenant, use, kind, ref, verdict)
		return false, sourceRefusalErr(kind, ref)
	}
	return verdict.Allowed && verdict.Assigned, nil
}

// refuseSessionSources decides every source s names for use: the model, the provider record
// by its reference and by its name (a binding may name either), the provider profile (and the
// provider key a profile binding may name in its place) and the AI tool. An assignment on the
// key adds people, as in keyAdmits: a use the profile is assigned to is refused by a forbid on
// the key, not by an allow list on it that names others.
func (m *Module) refuseSessionSources(ctx context.Context, tenant model.TenantID, use SourceUse, s sessionSources) error {
	if m.rt.SourceAccess == nil {
		return nil
	}
	if err := m.refuseSource(ctx, tenant, use, SourceKindModel, modelGrantRef(s.model)); err != nil {
		return err
	}
	if err := m.refuseProviderSource(ctx, tenant, use, s.providerRecord); err != nil {
		return err
	}
	assigned, err := m.decideSource(ctx, tenant, use, SourceKindProfile, s.profile, false)
	if err != nil {
		return err
	}
	if _, err := m.decideSource(ctx, tenant, use, SourceKindProfile, s.providerRecord, assigned); err != nil {
		return err
	}
	return m.refuseSource(ctx, tenant, use, SourceKindTool, s.driver)
}

// refuseLaunchSources decides the sources a launch or resume will start on, for the person it
// acts for, in its folder, before anything is claimed or written. A model the launch leaves to
// its tool is decided at its first request (UseModel).
//
// resumed is the stored run a resume continues, nil for a new launch: the resume acts for its
// launcher and is the same session, so a binding on that session decides it. A new launch acts
// for its caller (or a queued launch's captured account).
func (m *Module) refuseLaunchSources(ctx context.Context, tenant model.TenantID, p *CreateRunParams, ws *resolvedWorkspace, resumed model.Record) error {
	if m.rt.SourceAccess == nil {
		return nil
	}
	agentRef := p.AgentRef
	if agentRef == "" && p.ActorKind == model.ActorAgent {
		agentRef = p.Actor
	}
	use := SourceUse{Agent: agentRef}
	if resumed != nil {
		use = runSourceUse(resumed)
	}
	if use.PersonID.IsZero() {
		use.PersonID = launchPersonID(p)
	}
	if principal, ok := api.RequestPrincipal(ctx); ok && !principal.UserID.IsZero() && (use.PersonID.IsZero() || use.PersonID == principal.UserID) {
		use.Person, use.PersonID = principal, principal.UserID
	}
	use.Folder = ""
	if ws != nil {
		use.Folder = ws.id
	}
	return m.refuseSessionSources(ctx, tenant, use, launchSources(p))
}

// refuseProviderSource decides the provider record a session runs on, named by its reference
// and by its name: a binding may name either.
func (m *Module) refuseProviderSource(ctx context.Context, tenant model.TenantID, use SourceUse, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	if err := m.refuseSource(ctx, tenant, use, SourceKindProvider, ref); err != nil {
		return err
	}
	rec, err := m.GetProviderRecord(launchConfig(ctx), tenant, ref)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil // the launch refuses a provider it cannot find on its own
		}
		return errSourceUnread
	}
	if name := strings.TrimSpace(rec.DisplayName); name != "" && name != ref {
		return m.refuseSource(ctx, tenant, use, SourceKindProvider, name)
	}
	return nil
}

// recordSourceRefused writes a refused use in the record: the person, the session, the
// source and the binding that refused it. The refusal stands whether or not it was written.
func (m *Module) recordSourceRefused(ctx context.Context, tenant model.TenantID, use SourceUse, kind, ref string, verdict SourceVerdict) {
	if m.Data == nil {
		return
	}
	actor, actorKind := "engine:sessions", model.ActorSystem
	switch {
	case !use.Person.UserID.IsZero():
		actor, actorKind = use.Person.Actor(), use.Person.ActorKind()
	case !use.PersonID.IsZero():
		actor, actorKind = "user:"+use.PersonID.String(), model.ActorUser
	}
	meta := map[string]any{"source_type": kind, "source_ref": ref, "reason": verdict.Reason}
	if verdict.Binding != "" {
		meta["binding_id"] = verdict.Binding
	}
	if use.Session != "" {
		meta["session"] = use.Session
	}
	if !use.Folder.IsZero() {
		meta["folder"] = use.Folder.String()
	}
	if use.Agent != "" {
		meta["agent"] = use.Agent
	}
	wctx := api.EngineAuthority(context.WithoutCancel(ctx))
	err := m.runtimeData(wctx).Mutate(wctx, tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(wctx, model.AuditDraft{
			Actor: actor, ActorKind: actorKind, Action: "sessions.source.refused",
			TargetKind: model.Kind("sourcescope.binding"), TargetID: model.ID(verdict.Binding), Meta: meta,
		})
		return err
	})
	if err != nil {
		m.warnf("sessions: a source a binding refused was not recorded", "kind", kind, "err", redactErr(err))
	}
}

// launchPersonID is the account a launch acts for when no caller is at hand: the queued
// launch's captured credential, or the person its questions are about.
func launchPersonID(p *CreateRunParams) model.ID {
	if !p.queuedCredential.UserID.IsZero() {
		return p.queuedCredential.UserID
	}
	if id, err := model.ParseID(p.asks.person.User); err == nil && id.String() == p.asks.person.User {
		return id
	}
	return ""
}

// RunSourceUse reads where the run runRef uses sources, from its stored row: its launcher,
// its launch, its folder and its agent. found is false when no run of tenant has runRef. It
// reads with the engine's authority: it is a decision, not a read for a caller.
func (m *Module) RunSourceUse(ctx context.Context, tenant model.TenantID, runRef string) (use SourceUse, found bool, err error) {
	use, _, found, err = m.runUse(ctx, tenant, runRef)
	return use, found, err
}

// runSourceUse is a run row's SourceUse, its folder as the row names it (the folder's
// registration ref, not yet its Resource id: runFolderUse places it).
func runSourceUse(rec model.Record) SourceUse {
	session := rec.String(colRuntimeLaunchID)
	if session == "" {
		// A stopped run keeps the core Session its last attempt opened: that is the session.
		session = rec.String(colRunCoreSessionID)
	}
	// The run's authorization lineage is not its department (a launch from the console is
	// claimed under the organization's): the session is placed by its folder and its person,
	// exactly as its launch was decided (refuseLaunchSources).
	use := SourceUse{Session: session, Agent: rec.String(colRunAgentRef)}
	if id, err := model.ParseID(runLauncher(rec).User); err == nil {
		use.PersonID = id
	}
	return use
}

// runFolderUse is runSourceUse with the run's folder placed: the run names the folder it
// works in by its registration ref (colWorkspaceRef), which the bindings do not know; a
// folder binding names its Resource id, the registration's own id. A ref no registration
// holds is kept as it is, so the bindings find no folder by it and refuse a bound source.
func runFolderUse(ctx context.Context, sc store.Scope, rec model.Record) (SourceUse, error) {
	use := runSourceUse(rec)
	ref := strings.TrimSpace(rec.String(colWorkspaceRef))
	if ref == "" {
		return use, nil
	}
	repo, err := sc.Ext(workspaceKind)
	if err != nil {
		return SourceUse{}, err
	}
	rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colWsRef, ref)}, Limit: 1})
	if err != nil {
		return SourceUse{}, err
	}
	use.Folder = model.ID(ref)
	if len(rows) > 0 {
		use.Folder = model.ID(rows[0].String(model.ColID))
	}
	return use, nil
}

// SessionSourceUse finds a launched session by any reference the console shows for it (its
// run reference, launch id, core session id or session id) and answers where it uses
// sources, for the preview of a session's bindings.
func (m *Module) SessionSourceUse(ctx context.Context, tenant model.TenantID, ref string) (use SourceUse, found bool, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return SourceUse{}, false, nil
	}
	err = m.runtimeData(ctx).View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for _, col := range []string{colRunRef, colRuntimeLaunchID, colRunCoreSessionID, colRunClaimSID} {
			if col == colRuntimeLaunchID {
				if id, perr := model.ParseID(ref); perr != nil || id.String() != ref {
					continue // a UUID column compares only a UUID
				}
			}
			recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(col, ref)}, Limit: 1})
			if err != nil {
				return err
			}
			if len(recs) > 0 {
				use, err = runFolderUse(ctx, sc, recs[0])
				found = err == nil
				return err
			}
		}
		return nil
	})
	return use, found, err
}

// useModelFor is the per-request question of a run's proxy: may the run use the model a
// request to its provider names, and the provider, profile and tool it runs on. A request
// that names no model the proxy can read is decided on the session's own model, the one its
// launch was decided on. It reads the run and the bindings each time, with no cache, so a
// binding written, changed, disabled or deleted while the session runs decides its next
// request.
func (m *Module) useModelFor(tenant model.TenantID, runRef string) func(context.Context, string) error {
	if m.rt.SourceAccess == nil {
		return nil
	}
	return func(ctx context.Context, modelRef string) error {
		use, sources, found, err := m.runUse(ctx, tenant, runRef)
		if err != nil {
			return errSourceUnread
		}
		if !found {
			return forbiddenErr("this session is no longer known to the server")
		}
		if strings.TrimSpace(modelRef) != "" {
			sources.model = modelRef
		}
		return m.refuseSessionSources(ctx, tenant, use, sources)
	}
}

// runUse is RunSourceUse with the sources the run runs on.
func (m *Module) runUse(ctx context.Context, tenant model.TenantID, runRef string) (use SourceUse, sources sessionSources, found bool, err error) {
	err = m.runtimeData(ctx).View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 1})
		if err != nil || len(recs) == 0 {
			return err
		}
		if use, err = runFolderUse(ctx, sc, recs[0]); err != nil {
			return err
		}
		sources, found = runSources(recs[0]), true
		return nil
	})
	return use, sources, found, err
}

// MayRunUseSource decides the run runRef's use of the source (kind, ref) on the bindings as
// they are now, for the MCP call doors and the other uses of the composition root. An error is
// a refusal that could not be decided (deny-closed); allowed false is the bindings' refusal,
// written in the record.
func (m *Module) MayRunUseSource(ctx context.Context, tenant model.TenantID, runRef, kind, ref string) (bool, error) {
	return m.mayRunSource(ctx, tenant, runRef, kind, ref, true)
}

// MayRunSeeSource is MayRunUseSource for discovery/list filtering (MCP launch reach and
// tools/list enumeration): it enforces the exact same bindings without writing spurious
// sessions.source.refused audit records for servers the session did not try to call.
func (m *Module) MayRunSeeSource(ctx context.Context, tenant model.TenantID, runRef, kind, ref string) (bool, error) {
	return m.mayRunSource(ctx, tenant, runRef, kind, ref, false)
}

func (m *Module) mayRunSource(ctx context.Context, tenant model.TenantID, runRef, kind, ref string, recordRefusal bool) (bool, error) {
	if m.rt.SourceAccess == nil || strings.TrimSpace(ref) == "" {
		return true, nil
	}
	use, found, err := m.RunSourceUse(ctx, tenant, runRef)
	if err != nil || !found {
		return false, err
	}
	ref = strings.TrimSpace(ref)
	verdict, err := m.rt.SourceAccess.MayUseSource(launchConfig(ctx), tenant, use, kind, ref)
	if err != nil {
		return false, err
	}
	if !verdict.Allowed && recordRefusal {
		m.recordSourceRefused(ctx, tenant, use, kind, ref, verdict)
	}
	return verdict.Allowed, nil
}
