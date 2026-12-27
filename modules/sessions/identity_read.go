// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SessionIdentitySnapshot describes an already persisted identity. Reading it
// neither creates/touches aliases nor follows a merge into a different identity.
type SessionIdentitySnapshot struct {
	TenantID                model.TenantID
	SID, Origin, MergedInto string
	WorkspaceID             model.ID
	Version                 int64
}

type SessionIdentityReader interface {
	ReadSessionIdentity(context.Context, model.TenantID, string) (SessionIdentitySnapshot, error)
}

func (m *Module) ReadSessionIdentity(ctx context.Context, tenant model.TenantID, sid string) (SessionIdentitySnapshot, error) {
	if m == nil || m.Data == nil {
		return SessionIdentitySnapshot{}, errors.New("sessions: identity reader has no data handle")
	}
	if tenant == "" || !validCanonicalSID(sid) {
		return SessionIdentitySnapshot{}, store.ErrNotFound
	}
	var out SessionIdentitySnapshot
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		var err error
		out, err = ReadSessionIdentityInScope(ctx, sc, sid)
		return err
	})
	return out, err
}

// ReadSessionIdentityInScope reads the exact SID from an existing tenant View.
// A consumer composing core and private evidence can keep identity version and
// lineage facts in that View instead of nesting a second store transaction.
func ReadSessionIdentityInScope(ctx context.Context, sc store.Scope, sid string) (SessionIdentitySnapshot, error) {
	if sc == nil || sc.Tenant().IsZero() || !validCanonicalSID(sid) {
		return SessionIdentitySnapshot{}, store.ErrNotFound
	}
	rec, found, err := findIdentity(ctx, sc, sid)
	if err != nil {
		return SessionIdentitySnapshot{}, err
	}
	if !found {
		return SessionIdentitySnapshot{}, store.ErrNotFound
	}
	out := SessionIdentitySnapshot{TenantID: model.TenantID(rec.String(model.ColTenantID)), SID: rec.String(colSID), Origin: rec.String(colOrigin), MergedInto: rec.String(colMergedInto), WorkspaceID: model.ID(rec.String(colIDWorkspaceID)), Version: rec.Int(model.ColVersion)}
	if out.TenantID != sc.Tenant() || out.SID != sid || out.Version < 1 {
		return SessionIdentitySnapshot{}, errors.New("sessions: noncanonical identity snapshot")
	}
	return out, nil
}

// RunLaunchSnapshot is the presented, authority-free view of one run's launch
// identity. A work item id is a REFERENCE and authorizes nothing; the lineage is
// not presented at all, because a caller that may read this row has already been
// confined to the workspace that owns it.
type RunLaunchSnapshot struct {
	RunRef          string
	RuntimeLaunchID model.ID
	Lifecycle       string
	WorkItemID      model.ID
}

// RunLaunchReader is the narrow port a presentation consumer depends on. The
// caller names the run by the Run arm's run_ref and names the stored workspace
// its own route authorized; the reader confines itself to that workspace.
type RunLaunchReader interface {
	ReadRunLaunch(context.Context, model.TenantID, model.ID, string) (RunLaunchSnapshot, error)
}

var _ RunLaunchReader = (*Module)(nil)

// ReadRunLaunch presents one run's launch identity through the CONFINED reader.
//
// ⛔ IT NEVER REPAIRS AND IT NEVER INVENTS A LINEAGE. A run whose authorization
// workspace is still NULL is hidden by the descriptor's unset-is-hidden rule, so
// it is indistinguishable here from an absent or foreign run — all three are
// ErrNotFound, and telling them apart would be an existence probe. A run that IS
// lawfully visible but whose identity facts cannot establish the authority this
// presentation rests on refuses with ErrRunAuthorityUnavailable instead, because
// "I may not say" and "there is nothing" are different answers and a caller acts
// on them differently.
//
// Presenting an empty work item for a run whose lineage is missing would be the
// third, worst answer: a valid-looking row built out of absent evidence.
func (m *Module) ReadRunLaunch(
	ctx context.Context,
	tenant model.TenantID,
	workspace model.ID,
	runRef string,
) (RunLaunchSnapshot, error) {
	if m == nil || m.Data == nil {
		return RunLaunchSnapshot{}, errors.New("sessions: run launch reader has no data handle")
	}
	if tenant.IsZero() || workspace.IsZero() || runRef == "" {
		return RunLaunchSnapshot{}, store.ErrNotFound
	}
	var out RunLaunchSnapshot
	err := m.Data.View(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspace(ctx, raw, workspace)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{eq(colRunRef, runRef)},
			Limit:   1,
		})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return store.ErrNotFound
		}
		out, err = runLaunchFromRecord(rows[0], runRef)
		return err
	})
	if errors.Is(err, store.ErrWorkspaceConfinement) {
		// A request already confined to ANOTHER workspace asked about this one.
		// That is the foreign case, and it answers exactly like it.
		return RunLaunchSnapshot{}, store.ErrNotFound
	}
	if err != nil {
		return RunLaunchSnapshot{}, err
	}
	return out, nil
}

// ErrRunAuthorityUnavailable reports a run that IS lawfully visible and whose
// presented authority could not be established. It is deliberately not
// ErrNotFound: concealment answers for rows the caller may not see, and using it
// here would hide a real availability problem behind an existence answer.
var ErrRunAuthorityUnavailable = errors.New("sessions: run authority is unavailable")

// runLaunchFromRecord decodes the presented facts and refuses an incoherent row.
func runLaunchFromRecord(rec model.Record, runRef string) (RunLaunchSnapshot, error) {
	if rec.String(colRunRef) != runRef {
		return RunLaunchSnapshot{}, ErrRunAuthorityUnavailable
	}
	// The row reached us through the lineage filter, so it carries one. Reading it
	// back is the belt-and-braces half: a value the declared encoding cannot read
	// is a fault, and a faulty row is refused rather than presented.
	if _, err := model.ParseID(rec.String(colRunAuthzWorkspaceID)); err != nil {
		return RunLaunchSnapshot{}, ErrRunAuthorityUnavailable
	}
	out := RunLaunchSnapshot{
		RunRef:          runRef,
		RuntimeLaunchID: model.ID(rec.String(colRuntimeLaunchID)),
		Lifecycle:       rec.String(colState),
		WorkItemID:      model.ID(rec.String(colRunWorkItemID)),
	}
	if out.Lifecycle == "" {
		return RunLaunchSnapshot{}, ErrRunAuthorityUnavailable
	}
	return out, nil
}

// RunLaunchTargetSnapshot is the presented, authority-free view of WHERE one run
// was launched: the provider profile it was launched under, the driver that
// profile names, and the execution environment it was resolved against. Each is
// a REFERENCE and authorizes nothing, and the three provider facts are empty
// TOGETHER on a run launched under no profile at all.
//
// The two provider HOME paths and the authorized authentication source are
// deliberately absent. The schema states the homes are exposed only on the
// authorized configuration read, and the auth source is a decision somebody made
// before the launch rather than a selector a launch is named by. An omitted field
// is cheaper to add later than a presented one is to withdraw from a public type.
type RunLaunchTargetSnapshot struct {
	RunRef                 string
	ProviderProfileID      string
	ProviderDriver         string
	ProviderEnvironmentRef string
}

// RunLaunchTargetReader is the sibling narrow port of RunLaunchReader, for a
// presentation consumer that must say what a run was launched AT without holding
// the run. The caller names the run by the Run arm's run_ref and names the stored
// workspace its own route authorized; the reader confines itself to that
// workspace. It is one method, and it embeds nothing.
type RunLaunchTargetReader interface {
	ReadRunLaunchTarget(context.Context, model.TenantID, model.ID, string) (RunLaunchTargetSnapshot, error)
}

var _ RunLaunchTargetReader = (*Module)(nil)

// ReadRunLaunchTarget presents one run's launch target through the CONFINED
// reader, under the concealment rules ReadRunLaunch states above and one refusal
// of its own, stated below.
//
// ⛔ IT NEVER REPAIRS AND IT NEVER INVENTS A LINEAGE. Absent, foreign and
// lineage-unset runs are one answer — store.ErrNotFound — and a request already
// confined to another workspace is answered exactly as a foreign one, because
// telling those apart is an existence probe. A run that IS lawfully visible but
// whose row cannot establish the authority this presentation rests on refuses
// with ErrRunAuthorityUnavailable instead: "I may not say" and "there is nothing"
// are different answers and a caller acts on them differently.
//
// THE ONE REFUSAL A STORED ROW CAN ACTUALLY REACH is a run that NAMES a provider
// profile and carries no driver. It is this port's rule and not one of
// ReadRunLaunch's, because these are this port's fields: the profile columns are
// written and cleared as ONE stamp, and a profile cannot be registered without a
// driver, so such a row cannot have come from a launch and cannot name a target.
// It answers ErrRunAuthorityUnavailable rather than a target assembled out of
// half a stamp. A run launched under NO profile is the opposite case and not a
// fault: it is presented, with the three provider fields empty. The two coherence
// checks shared with the sibling — a reference mismatch, an unreadable lineage —
// are belt-and-braces, because the equality filter and the confinement filter
// mean no stored row arrives at them.
//
// The confined lookup is written out rather than shared with ReadRunLaunch.
// Sharing would mean rewriting that method's body, and a read whose refusals a
// consumer already depends on is not worth disturbing to save nine lines.
func (m *Module) ReadRunLaunchTarget(
	ctx context.Context,
	tenant model.TenantID,
	workspace model.ID,
	runRef string,
) (RunLaunchTargetSnapshot, error) {
	if m == nil || m.Data == nil {
		return RunLaunchTargetSnapshot{}, errors.New("sessions: run launch target reader has no data handle")
	}
	if tenant.IsZero() || workspace.IsZero() || runRef == "" {
		return RunLaunchTargetSnapshot{}, store.ErrNotFound
	}
	var out RunLaunchTargetSnapshot
	err := m.Data.View(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspace(ctx, raw, workspace)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{eq(colRunRef, runRef)},
			Limit:   1,
		})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return store.ErrNotFound
		}
		out, err = runLaunchTargetFromRecord(rows[0], runRef)
		return err
	})
	if errors.Is(err, store.ErrWorkspaceConfinement) {
		// A request already confined to ANOTHER workspace asked about this one.
		// That is the foreign case, and it answers exactly like it.
		return RunLaunchTargetSnapshot{}, store.ErrNotFound
	}
	if err != nil {
		return RunLaunchTargetSnapshot{}, err
	}
	return out, nil
}

// runLaunchTargetFromRecord decodes the presented facts and refuses an incoherent
// row.
func runLaunchTargetFromRecord(rec model.Record, runRef string) (RunLaunchTargetSnapshot, error) {
	if rec.String(colRunRef) != runRef {
		return RunLaunchTargetSnapshot{}, ErrRunAuthorityUnavailable
	}
	// The same belt-and-braces half its sibling reads: the row arrived through the
	// lineage filter, so it carries one, and a value the declared encoding cannot
	// read is a fault rather than a row to present.
	if _, err := model.ParseID(rec.String(colRunAuthzWorkspaceID)); err != nil {
		return RunLaunchTargetSnapshot{}, ErrRunAuthorityUnavailable
	}
	out := RunLaunchTargetSnapshot{
		RunRef:                 runRef,
		ProviderProfileID:      rec.String(colRunProfileID),
		ProviderDriver:         rec.String(colRunProfileDriver),
		ProviderEnvironmentRef: rec.String(colRunProfileEnvRef),
	}
	// A run launched under NO profile is a REAL state, not a fault: the snapshot
	// columns are written and cleared as one stamp, so all-empty is that run,
	// reported honestly. A profile NAMED with no driver is the third state — the
	// writer cannot produce it and a launch cannot be named by it — so it refuses
	// rather than presenting a target assembled out of half a stamp.
	if out.ProviderProfileID != "" && out.ProviderDriver == "" {
		return RunLaunchTargetSnapshot{}, ErrRunAuthorityUnavailable
	}
	return out, nil
}

// RunLaunchDefaults carries the non-secret launch parameters recorded on an originating
// session run so a scheduled fresh-session launch preserves its profile, isolation,
// permission mode, transport, model, effort, and folder reference.
type RunLaunchDefaults struct {
	ProviderProfileRef string
	WorkspaceRef       string
	Transport          string
	Isolation          string
	PermissionMode     string
	Model              string
	Effort             string
}

// ReadRunLaunchDefaults reads the launch parameters recorded on runRef through the same
// workspace-confined lookup as ReadRunWorkspacePath. Absent, foreign, and lineage-unset
// runs return store.ErrNotFound.
func (m *Module) ReadRunLaunchDefaults(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string) (RunLaunchDefaults, error) {
	rec, err := m.readConfinedRun(ctx, tenant, workspace, runRef)
	if err != nil {
		return RunLaunchDefaults{}, err
	}
	return runLaunchDefaults(rec), nil
}

// AgentScheduledStart reads, through the same confined lookup, the session runRef that made a
// schedule of fresh sessions, as it is when the schedule fires: the defaults of the session it
// starts, and the grant that bounds it as an agent's start is bounded (StartTerms,
// WithAgentStart). A session that cannot be read starts nothing.
func (m *Module) AgentScheduledStart(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string) (RunLaunchDefaults, AgentStartGrant, error) {
	rec, err := m.readConfinedRun(ctx, tenant, workspace, runRef)
	if err != nil {
		return RunLaunchDefaults{}, AgentStartGrant{}, err
	}
	grant := AgentStartGrant{
		ParentRunRef: rec.String(colRunRef), WorkspaceRef: rec.String(colWorkspaceRef), ProfileRef: rec.String(colRunProfileID),
		PermissionMode: rec.String(colPermissionMode), Isolation: rec.String(colIsolation), Transport: rec.String(colTransport),
		Ask: agentStartAskOf(rec),
	}
	if grant.secretEnv, err = decodeSecretEnv(rec.String(colRunSecretEnv)); err != nil {
		return RunLaunchDefaults{}, AgentStartGrant{}, err
	}
	grant.TemplateID, grant.TemplateVersion, grant.TemplateHeld = m.agentStartTemplate(ctx, tenant, rec)
	return runLaunchDefaults(rec), grant, nil
}

// runLaunchDefaults are the launch parameters recorded on rec.
func runLaunchDefaults(rec model.Record) RunLaunchDefaults {
	return RunLaunchDefaults{
		ProviderProfileRef: rec.String(colRunProfileID),
		WorkspaceRef:       rec.String(colWorkspaceRef),
		Transport:          rec.String(colTransport),
		Isolation:          rec.String(colIsolation),
		PermissionMode:     rec.String(colPermissionMode),
		Model:              rec.String(colModelRef),
		Effort:             rec.String(colEffort),
	}
}

// ReadRunWorkspacePath returns the working directory recorded for one run
// (colRunWorkspacePath), through the same confined lookup as ReadRunLaunch:
// absent, foreign and lineage-unset runs, and a run with no recorded directory,
// are all store.ErrNotFound. Git publication reads it to fetch a session's
// commit; the caller has already authorized that workspace.
//
// A run in a registered folder is read through the resolver every use of that
// folder goes through (resolveWorkspace): a folder that is refused now, because it
// holds this server's data or was removed, or a run that no longer ran in the folder
// registered under its reference, answers store.ErrNotFound as a run with no folder
// does. A folder whose root is unavailable on this node is an error of its own. The
// path answered for a run in the folder itself is the folder's checked root.
func (m *Module) ReadRunWorkspacePath(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string) (string, error) {
	rec, err := m.readConfinedRun(ctx, tenant, workspace, runRef)
	if err != nil {
		return "", err
	}
	dir := rec.String(colRunWorkspacePath)
	if dir == "" {
		return "", store.ErrNotFound
	}
	ref := rec.String(colWorkspaceRef)
	if ref == "" {
		return dir, nil
	}
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	var refused *runErr
	switch {
	case errors.As(err, &refused) && (refused.status == http.StatusNotFound || refused.status == http.StatusConflict):
		return "", fmt.Errorf("%w: %s", store.ErrNotFound, refused.msg)
	case err != nil:
		return "", err
	}
	ws.close()
	if rec.String(colRunWorktreeBranch) != "" {
		return dir, nil // the session's own worktree of the folder
	}
	if resolvedPath(dir) != ws.rootReal {
		return "", store.ErrNotFound
	}
	return ws.rootReal, nil // the folder as it was checked
}

// OpenRunRepository holds the Git directory of the repository one run worked in, through
// the same confined lookup and the same resolver as ReadRunWorkspacePath, and answers
// store.ErrNotFound where that does. Git publication fetches a session's commit from it:
// the directory is opened beneath the folder's held root, so a folder whose name leads to
// another repository after this returns gives the fetch nothing of that repository. A
// worktree session's commits are in the registered folder's repository, which is what is
// held for it. The caller closes the result. It is nil, with no error, when the folder has
// no Git directory of its own inside it (a folder that is itself a linked worktree, or no
// repository): the caller then reads the layout by the path ReadRunWorkspacePath answers.
func (m *Module) OpenRunRepository(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string) (*os.Root, error) {
	rec, err := m.readConfinedRun(ctx, tenant, workspace, runRef)
	if err != nil {
		return nil, err
	}
	dir := rec.String(colRunWorkspacePath)
	if dir == "" {
		return nil, store.ErrNotFound
	}
	ws := &resolvedWorkspace{}
	if ref := rec.String(colWorkspaceRef); ref != "" {
		ws, err = m.resolveWorkspace(ctx, tenant, ref)
		var refused *runErr
		switch {
		case errors.As(err, &refused) && (refused.status == http.StatusNotFound || refused.status == http.StatusConflict):
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, refused.msg)
		case err != nil:
			return nil, err
		}
		defer ws.close()
		if rec.String(colRunWorktreeBranch) == "" && resolvedPath(dir) != ws.rootReal {
			return nil, store.ErrNotFound
		}
	} else {
		// A run in a directory of its own: that directory, held.
		held, err := holdRunDir(ws, dir)
		if err != nil {
			return nil, fmt.Errorf("%w: the session's folder is not available", store.ErrNotFound)
		}
		defer held.close()
		ws = held
	}
	if info, err := ws.root.Lstat(".git"); err != nil || !info.IsDir() {
		return nil, nil
	}
	return ws.root.OpenRoot(".git")
}

// ReachesRun is the session owner rule (reachesRun) for git publication, which acts on
// one run of workspace outside the run routes: it answers the account that launched the
// run (zero for a run no person launched) when person reaches it, through the same
// confined lookup as ReadRunWorkspacePath. Absent, foreign and lineage-unset runs, a
// caller with no account, and another person's run the caller does not oversee are all
// store.ErrNotFound. admitsRunAdmin is the caller's own answer to sessions:run:admin on
// that workspace, asked only when person is not the launcher; its error is returned as it
// is.
func (m *Module) ReachesRun(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string, person model.ID, admitsRunAdmin func(context.Context) (bool, error)) (model.ID, error) {
	rec, err := m.readConfinedRun(ctx, tenant, workspace, runRef)
	if err != nil {
		return "", err
	}
	if person.IsZero() {
		return "", store.ErrNotFound
	}
	var askErr error
	reached := m.reachesRun(rec, auth.Principal{Kind: auth.KindUser, UserID: person}, func() bool {
		ok, err := admitsRunAdmin(ctx)
		askErr = err
		return ok && err == nil
	})
	if askErr != nil {
		return "", askErr
	}
	if !reached {
		return "", store.ErrNotFound
	}
	return model.ID(rec.String(colRunLauncherUserID)), nil
}

// readConfinedRun reads one run's row in workspace only.
func (m *Module) readConfinedRun(ctx context.Context, tenant model.TenantID, workspace model.ID, runRef string) (model.Record, error) {
	if m == nil || m.Data == nil {
		return nil, errors.New("sessions: run workspace reader has no data handle")
	}
	if tenant.IsZero() || workspace.IsZero() || runRef == "" {
		return nil, store.ErrNotFound
	}
	var rec model.Record
	err := m.Data.View(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspace(ctx, raw, workspace)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) == 0 || rows[0].String(colRunRef) != runRef {
			return store.ErrNotFound
		}
		rec = rows[0]
		return nil
	})
	if errors.Is(err, store.ErrWorkspaceConfinement) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// StoredRunID reads the stored row ID of the run runRef names. The native run
// routes name a run by its public run_ref but authorize this ID (runtimeRoutes),
// so a question about a run asked anywhere else names the same resource.
func StoredRunID(ctx context.Context, st store.Store, tenant model.TenantID, runRef string) (model.ID, error) {
	if st == nil {
		return "", errors.New("sessions: run reader has no store")
	}
	var id model.ID
	err := st.View(ctx, tenant, func(sc store.Scope) error {
		var err error
		id, err = StoredRunIDInScope(ctx, sc, runRef)
		return err
	})
	return id, err
}

// StoredRunIDInScope is StoredRunID in a Scope the caller already holds. A run
// that does not exist, or no longer does, is store.ErrNotFound.
func StoredRunIDInScope(ctx context.Context, sc store.Scope, runRef string) (model.ID, error) {
	runs, err := sc.Ext(runKind)
	if err != nil {
		return "", err
	}
	rows, _, err := runs.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 1})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", store.ErrNotFound
	}
	return model.ID(rows[0].String(model.ColID)), nil
}
