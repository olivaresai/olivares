// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"sort"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// permUserRead is the permission that lets a caller read the tenant's people; the
// deciders of a request are people, so naming them needs it.
const permUserRead auth.Permission = "user:read"

// approvalReadDTO is one request as a reader sees it: the request, whether THIS reader
// may decide it, and, for a reader who may read users, who may. A console draws "needs
// you" and "who else can approve" from these two fields and never re-derives
// authorization from roles.
type approvalReadDTO struct {
	approvalDTO
	// MayDecide is true when the caller may record a decision on the request now: it is
	// open, the caller holds governance:approval:admin with a stable person behind it,
	// is not the requester's person and has not decided it. It is false on a resolved
	// request. It does not promise that approving succeeds: a step-up the caller can
	// still complete, a critical request a token can never step up for, a request the
	// caller launched under a launcher-must-differ policy (they may still reject it)
	// and the change-record gate can each refuse the approval the handler is asked for.
	MayDecide bool `json:"may_decide"`
	// Deciders are the people who may still record a decision on an open request,
	// never its requester and never anyone who already decided it. That includes a
	// platform superadmin with no membership in the tenant, who can decide in any
	// tenant. Absent for a caller who may not read users, for a workspace-confined
	// caller, where the server cannot enumerate people and on a resolved request;
	// absent means unknown, not nobody. Present and empty means nobody else can.
	Deciders []approvalPerson `json:"deciders,omitzero"`
	// DecidedBy are the people whose decisions the request holds, in the order they
	// decided, on a decided_since read. Present and empty means no person decided it
	// (canceled, or expired by the sweep). Absent for a caller who reads only the
	// requests of its own sessions: the decision trail takes governance:approval:read.
	DecidedBy []approvalDecider `json:"decided_by,omitzero"`
}

type approvalPerson struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name,omitempty"`
}

// approvalDecider is one person's decision on a request. DisplayName is set when the
// caller may read people and the decider still holds governance:approval:admin.
type approvalDecider struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name,omitempty"`
	Decision    string `json:"decision"`
	DecidedAt   string `json:"decided_at,omitempty"`
}

// approvalReader answers the two questions of approvalReadDTO for one read request.
// It is built before the request's store transaction opens: enumerating people opens
// the auth store, which a tenant transaction on SQLite would hold up.
type approvalReader struct {
	module    *Module
	caller    auth.PersonRef
	canDecide bool
	// signedIn reports whether the caller is a person in a signed-in session.
	signedIn bool
	// asThemselves: decidesAsThemselves, for the launcher's own decision.
	asThemselves bool
	// ownOnly: the caller holds no governance:approval:read, or is placed in a department,
	// so it reads only the tool requests of the sessions it launched (launcherRequest).
	ownOnly bool
	// confined: the caller is placed in a department. The queue is the organization's
	// and carries no department, so its read runs with the engine's authority (readContext)
	// and ownOnly keeps it to the caller's own requests: never the organization's queue.
	confined bool
	// holders are the people holding governance:approval:admin; nil unless the caller
	// may read users.
	holders []auth.Principal
}

func (m *Module) newApprovalReader(ctx context.Context, mc api.ModuleContext) approvalReader {
	// Reading who may decide is not an act of the caller: the checks below must not be
	// retained in the tenant's audit chain, and this read is polled by the console.
	ctx = auth.WithAuthorizationRecording(ctx, nil)
	rd := approvalReader{module: m, caller: auth.PersonRef{User: mc.Principal.UserID.String(), Actor: mc.Principal.Actor()}, signedIn: signedInPerson(mc.Principal), asThemselves: decidesAsThemselves(mc.Principal)}
	rd.canDecide = !mc.Principal.UserID.IsZero() && mc.Admits(ctx, permApprovalAdmin, auth.ResourceFor(permApprovalAdmin))
	_, rd.confined = mc.Principal.ConfinedWorkspaceIn(mc.Tenant)
	rd.ownOnly = rd.confined || !mc.Admits(ctx, permApprovalRead, auth.ResourceFor(permApprovalRead))
	if m.approvalAuthenticator == nil || m.approvalAuthorizer == nil || !mc.Admits(ctx, permUserRead, auth.ResourceFor(permUserRead)) {
		return rd
	}
	// A workspace-confined caller must not enumerate the tenant's people (the members
	// roster applies the same rule).
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return rd
	}
	// AAL3: who could decide once any step-up is done, as the access review asks.
	// shortcut: one pass over the tenant's people per read; a tenant with thousands of
	// members wants the holder set cached for a few seconds.
	population, err := m.approvalAuthenticator.TenantPrincipals(ctx, mc.Tenant, auth.AAL3)
	if err != nil {
		// The roster is extra: a failure to list people must not take the queue down.
		// Deciders stay absent, which already means unknown.
		if m.log != nil {
			m.log.Warn("approval read: cannot list who may decide", "tenant", mc.Tenant.String(), "err", err)
		}
		return rd
	}
	rd.holders = []auth.Principal{}
	for _, p := range population {
		if p.Kind != auth.KindUser || p.UserID.IsZero() {
			continue
		}
		req := auth.Request{Principal: p, Tenant: mc.Tenant, Permission: permApprovalAdmin, Resource: auth.ResourceFor(permApprovalAdmin), Purpose: sdk.PurposeCurrentWhatIf}
		if m.approvalAuthorizer.Authorize(ctx, req).Allow {
			rd.holders = append(rd.holders, p)
		}
	}
	return rd
}

// readContext is the context of the read's store transaction. For a caller placed in a
// department it carries the engine's authority: the requests, their decision trail and the
// approval policies have no department, and the confined store would refuse them whole.
// What the caller is shown stays its own (ownOnly, launcherRequest), so a person in a
// department sees the requests of the sessions they launched and nobody else's.
func (rd approvalReader) readContext(ctx context.Context) context.Context {
	if rd.confined {
		return api.EngineAuthority(ctx)
	}
	return ctx
}

// view builds one request's read for the caller, inside the read's store scope.
func (rd approvalReader) view(ctx context.Context, sc store.Scope, rec model.Record, now model.Timestamp, dto approvalDTO) (approvalReadDTO, error) {
	out := approvalReadDTO{approvalDTO: dto}
	if effectiveStatus(rec, now) != statusPending {
		return out, nil
	}
	decRepo, err := sc.Ext(decisionKind)
	if err != nil {
		return out, err
	}
	decs, err := listAll(ctx, decRepo, eq(colApprovalID, rec.String(model.ColID)))
	if err != nil {
		return out, err
	}
	decided := make(map[string]bool, len(decs))
	for _, d := range decs {
		decided[d.String(colDeciderUser)] = true
	}
	// Only a request Ask opened, or one the caller's own session opened, reads the policies:
	// they decide the own-decision rules.
	ownSession := !rd.canDecide && rd.asThemselves && rec.String(colApprovalSessionRef) != "" &&
		auth.PersonRefFromActor(rec.String(colLaunchedBy)).User == rd.caller.User
	var pols []model.Policy
	if rec.String(colApprovalOrigin) == approvalOriginAsk || ownSession {
		if pols, err = rd.module.approvalPolicies(ctx, sc, approvalPolicySubject(rec)); err != nil {
			return out, err
		}
	}
	out.MayDecide = (rd.canDecide || launcherOwnDecision(rec, rd.caller, rd.asThemselves, pols)) &&
		!decided[rd.caller.User] && askDeciderRefusal(rec, rd.signedIn) == "" &&
		separationOfDutyRefusal(rec, rd.caller, pols) == ""
	if rd.holders == nil {
		return out, nil
	}
	out.Deciders = []approvalPerson{}
	for _, p := range rd.holders {
		who := auth.PersonRef{User: p.UserID.String(), Actor: p.Actor()}
		if decided[who.User] || separationOfDutyRefusal(rec, who, pols) != "" {
			continue
		}
		out.Deciders = append(out.Deciders, approvalPerson{UserID: who.User, DisplayName: p.DisplayName})
	}
	sort.Slice(out.Deciders, func(i, j int) bool {
		a, b := out.Deciders[i], out.Deciders[j]
		return a.DisplayName < b.DisplayName || a.DisplayName == b.DisplayName && a.UserID < b.UserID
	})
	return out, nil
}

// decidedBy reads who decided rec from its decision trail, inside the read's store scope
// (so inside the caller's tenant). Nil for a caller who reads only its own requests.
func (rd approvalReader) decidedBy(ctx context.Context, sc store.Scope, rec model.Record) ([]approvalDecider, error) {
	if rd.ownOnly {
		return nil, nil
	}
	decRepo, err := sc.Ext(decisionKind)
	if err != nil {
		return nil, err
	}
	decs, err := listAll(ctx, decRepo, eq(colApprovalID, rec.String(model.ColID)))
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(rd.holders))
	for _, p := range rd.holders {
		names[p.UserID.String()] = p.DisplayName
	}
	out := make([]approvalDecider, 0, len(decs))
	for _, d := range decs {
		user := d.String(colDeciderUser)
		out = append(out, approvalDecider{UserID: user, DisplayName: names[user], Decision: d.String(colDecision), DecidedAt: d.String(colDecidedAt)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DecidedAt < out[j].DecidedAt })
	return out, nil
}

// separationOfDutyRefusal is the decision handler's separation-of-duty rule: why the
// requester's person may not decide the request, or "" when decider may. The handler
// and the read share it, so what the read promises is what the handler does.
func separationOfDutyRefusal(rec model.Record, decider auth.PersonRef, pols []model.Policy) string {
	requester := auth.PersonRef{User: rec.String(colRequestedByUser), Actor: rec.String(colRequestedBy)}
	ok, verdict := auth.TwoDistinctPeople(requester, decider, auth.AcceptWhenUndetermined)
	if ok || askOwnDecision(rec, decider, pols) {
		return ""
	}
	if verdict == auth.PersonSameCredential {
		return "separation of duty: this request was opened with the same credential you are deciding with, and no person stands behind it"
	}
	return "separation of duty: the requester cannot decide their own request"
}

// askDeciderRefusal is why the caller may not decide a request Ask Olivares opened, or "":
// only a person in a signed-in session decides it. An API token or a delegated handle, whoever
// it is bound to, could otherwise propose, approve and run an action with no person deciding.
func askDeciderRefusal(rec model.Record, signedIn bool) string {
	if rec.String(colApprovalOrigin) == approvalOriginAsk && !signedIn {
		return "an action Ask Olivares proposed is decided by a person in a signed-in session, not by a token"
	}
	return ""
}

// signedInPerson reports whether p is a person in a signed-in session: an API token or a
// delegated handle carries no session assurance (AAL 0).
func signedInPerson(p auth.Principal) bool { return p.Kind == auth.KindUser && p.AAL >= auth.AAL1 }

// askOwnDecision is the one exception to the rule above (docs/design/ask-olivares-agent-v1.md,
// D2): Ask Olivares proposed this action for the deciding person, and no approval policy
// matches it, so the person's own decision counts. A person alone would otherwise never
// reach their own proposal. A matching policy keeps its quorum and separation of duty.
// The decision itself never comes from Ask: decideApproval refuses that principal.
func askOwnDecision(rec model.Record, decider auth.PersonRef, pols []model.Policy) bool {
	if rec.String(colApprovalOrigin) != approvalOriginAsk || decider.User == "" || rec.String(colRequestedByUser) != decider.User {
		return false
	}
	_, _, matched := matchApprovalSpec(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass))
	return !matched
}

// launcherOwnDecision is the other way to decide without governance:approval:admin: the
// person who launched a session decides what that session asks (its tool calls, COURSE
// journey 7), deciding as themselves, when no approval policy matches the request. A matching
// policy keeps its approvers, quorum and separation of duty. launched_by is the engine's own
// stamp from the session credential; only a session can name session_ref.
func launcherOwnDecision(rec model.Record, decider auth.PersonRef, asThemselves bool, pols []model.Policy) bool {
	if !asThemselves || !launcherRequest(rec, decider.User) {
		return false
	}
	_, _, matched := matchApprovalSpec(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass))
	return !matched
}

// launcherRequest reports whether rec is a tool request of a session that user launched. It
// is all a caller without governance:approval:read reads or decides: anything else, another
// person's request included, answers as a missing one.
func launcherRequest(rec model.Record, user string) bool {
	return user != "" && rec.String(colApprovalSessionRef) != "" &&
		sessionToolRequest(rec.String(colAction), rec.String(colSubjectKind)) &&
		auth.PersonRefFromActor(rec.String(colLaunchedBy)).User == user
}

// launcherActions are the actions sessionToolRequest admits, for a store filter.
var launcherActions = []string{"claude.tool.use", "sessions.provider.approval", "mcp.tool.call", "gitpublish.push", "gitpublish.pull_request", ActionSessionRequestSecret}

// sessionToolRequest reports whether action and subjectKind name a request a running session
// opens about one of its tool calls: a Claude Code hook's tool use, or a provider permission
// (Codex, OpenCode), or an MCP server's «Ask first» on one of its tools (mcp.tool.call), or
// a publication of its Changes to its folder's own remote (gitpublish.folder), or an
// interactive secret prompt (session.request_secret). A gateway call that names no session
// has no launcher and stays with administrators. A privileged launch (sessions.run.launch)
// is not one: someone with approval rights signs it off.
func sessionToolRequest(action, subjectKind string) bool {
	return action == "claude.tool.use" && subjectKind == "claude.tool" ||
		action == "sessions.provider.approval" && subjectKind == "session_run" ||
		action == "mcp.tool.call" && subjectKind == "tool" ||
		// A publication from a session's Changes to its folder's own remote (gitpublish
		// FolderGateSubject): the session asks, as for a tool call.
		(action == "gitpublish.push" || action == "gitpublish.pull_request") && subjectKind == "gitpublish.folder" ||
		action == ActionSessionRequestSecret && subjectKind == SubjectKindSessionSecretRequest
}

// decidesAsThemselves reports whether p is a person in a signed-in session of their own: not
// a session's or an agent's credential, which carries its launcher's user, and not a token.
func decidesAsThemselves(p auth.Principal) bool {
	return signedInPerson(p) && p.SessionIdentity == "" && p.AgentIdentity == ""
}
