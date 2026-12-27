// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// A person's sessions are their own, the administrator's included. What a session asks about one
// of its tool calls (sessionToolRequest) holds the exact command, so governance:approval:read
// does not reach it, as it reaches the organization's other requests. Waiting or resolved, it is
// read by:
//
//   - the person who launched the session, and whoever opened the request (ownsRequest);
//   - in a folder of the organization, a person with approval rights and a person who decided it.
//     In a person's own folder nobody else decides it, so nobody else reads it, not even an
//     administrator who had decided it (othersDecide); and
//   - the people of the group it was escalated to, who decide it (askedCaller).
//
// Anyone else meets a request that does not exist, on every route. This file answers the
// question; approval_read.go asks it for the reads, approvals.go for the acts, and the eventing
// module for the events of these requests (UnreachedApprovals).

// SessionFolder says whose folder a session works in. It decides who, besides the person who
// launched the session, may decide what the session asks, and so may read it.
type SessionFolder int

const (
	// SessionFolderUnknown: the server cannot say. Nobody but the launcher reads or decides.
	SessionFolderUnknown SessionFolder = iota
	// SessionFolderPersonal: a person's own folder. Nobody but the launcher reads or decides,
	// an administrator included.
	SessionFolderPersonal
	// SessionFolderUnregistered: a directory of the session's own, in no registered folder. The
	// launcher alone, unless an approval policy covers the request or no person launched it.
	SessionFolderUnregistered
	// SessionFolderShared: a folder of the organization. Its approvers decide.
	SessionFolderShared
)

// SessionFolders answers whose folder the session behind an approval's session_ref works in,
// inside the caller's store scope. The composition root wires the sessions module's answer.
type SessionFolders func(ctx context.Context, sc store.Scope, sessionRef string) (SessionFolder, error)

// UseSessionFolders wires the folder question every read and act on a session's tool request
// asks. Without it every session's folder is unknown, so only the launcher reaches its requests.
func (m *Module) UseSessionFolders(folders SessionFolders) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionFolders = folders
}

// sessionReach answers, for one read or one act, who besides the launcher decides what a session
// asks. It keeps each session's folder, so a page of one session's requests asks once.
type sessionReach struct {
	ask   SessionFolders
	known map[string]SessionFolder
}

func (m *Module) newSessionReach() sessionReach {
	m.mu.Lock()
	defer m.mu.Unlock()
	return sessionReach{ask: m.sessionFolders, known: map[string]SessionFolder{}}
}

// othersDecide reports whether somebody with approval rights who did not launch the session may
// decide rec. pols are the policies that govern it. A request that is not a session's tool
// request, or that names no session, is decided by the people with approval rights.
func (s sessionReach) othersDecide(ctx context.Context, sc store.Scope, rec model.Record, pols []model.Policy) (bool, error) {
	ref := rec.String(colApprovalSessionRef)
	if ref == "" || !isSessionToolRequest(rec) {
		return true, nil
	}
	folder, known := s.known[ref]
	if !known {
		if s.ask != nil {
			var err error
			if folder, err = s.ask(ctx, sc, ref); err != nil {
				return false, err
			}
		}
		s.known[ref] = folder
	}
	switch folder {
	case SessionFolderShared:
		return true, nil
	case SessionFolderUnregistered:
		if auth.PersonRefFromActor(rec.String(colLaunchedBy)).User == "" {
			return true, nil // automation asks, a person with approval rights answers
		}
		_, _, matched := matchApprovalSpec(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass))
		return matched, nil
	}
	return false, nil
}

// IsSessionToolRequest reports whether action and subjectKind name what a session asks about one
// of its tool calls, the requests a caller of the approval routes reads only as their own or to
// decide them. An engine client that acts for the session asks EngineApprovals instead.
func IsSessionToolRequest(action, subjectKind string) bool {
	return sessionToolRequest(action, subjectKind)
}

// isSessionToolRequest is sessionToolRequest of a stored request.
func isSessionToolRequest(rec model.Record) bool {
	return sessionToolRequest(rec.String(colAction), rec.String(colSubjectKind))
}

// ownsRequest reports whether rec is who's own: they launched the session that asks, or they
// opened the request, themselves or with this credential (a hook that waits for its answer).
// session is the identity of a session's own credential, "" for anybody else.
func ownsRequest(rec model.Record, who auth.PersonRef, session string) bool {
	switch {
	case who.User != "" && (rec.String(colRequestedByUser) == who.User || auth.PersonRefFromActor(rec.String(colLaunchedBy)).User == who.User):
		return true
	case who.Actor != "" && (rec.String(colRequestedBy) == who.Actor || rec.String(colLaunchedBy) == who.Actor):
		return true
	}
	return session != "" && rec.String(colRequestedBy) == "session:"+session
}

// reads reports whether the caller may read rec, whose governing policies are pols. A caller it
// refuses is answered as if rec did not exist.
func (rd approvalReader) reads(ctx context.Context, sc store.Scope, rec model.Record, pols []model.Policy) (bool, error) {
	if rd.ownOnly {
		return launcherRequest(rec, rd.caller.User) || rd.asked.in(rec), nil
	}
	if !isSessionToolRequest(rec) || ownsRequest(rec, rd.caller, rd.session) || rd.asked.in(rec) {
		return true, nil
	}
	if !rd.canDecide && (rd.caller.User == "" || rec.Int(colApproveCount)+rec.Int(colRejectCount) == 0) {
		return false, nil
	}
	others, err := rd.reach.othersDecide(ctx, sc, rec, pols)
	if err != nil || !others || rd.canDecide {
		return others, err
	}
	// Without approval rights now, a person still reads what they decided when they had them.
	decided, err := deciderUsers(ctx, sc, rec)
	return decided[rd.caller.User], err
}

// acts reports whether the caller may act on rec at all: decide it, withdraw it or spend its
// grant. approver is whether they hold approval rights. rec is a missing one to a caller it
// refuses; the act's own rules come after it.
func (rd approvalReader) acts(ctx context.Context, sc store.Scope, rec model.Record, pols []model.Policy, approver bool) (bool, error) {
	if !isSessionToolRequest(rec) || ownsRequest(rec, rd.caller, rd.session) || rd.asked.in(rec) {
		return true, nil
	}
	if !approver {
		return false, nil
	}
	return rd.reach.othersDecide(ctx, sc, rec, pols)
}

// UnreachedApprovals answers which of approvalIDs are a session's tool request p does not read, for
// a door outside the approval routes: the event log and the webhooks of the eventing module, which
// serve approval.requested and approval.resolved by their type's permission. An organization's
// request is not in the answer; an ID that names no request is, deny-closed. subscription says p
// stands for a webhook of the person in p.UserID: it delivers what that person reads, so their own
// approval rights count besides the role the webhook records.
func (m *Module) UnreachedApprovals(ctx context.Context, tenant model.TenantID, p auth.Principal, subscription bool, approvalIDs []string) (map[string]bool, error) {
	unreached := map[string]bool{}
	if len(approvalIDs) == 0 {
		return unreached, nil
	}
	if m.data == nil {
		return nil, errors.New("governance: no store to read who reaches an approval from")
	}
	// Asking who reads a request is not an act of theirs.
	ctx = auth.WithAuthorizationRecording(ctx, nil)
	// A person placed in a department reads their own requests alone, as on the approval routes
	// (approvalReader.confined); the requests carry no department, so the read is the engine's.
	decides := func(who auth.Principal) bool {
		_, confined := who.ConfinedWorkspaceIn(tenant)
		return !confined && m.holdsApprovalAdmin(ctx, tenant, who)
	}
	approver := decides(p)
	if !approver && subscription && !p.UserID.IsZero() && m.approvalAuthenticator != nil {
		owner, found, err := m.approvalAuthenticator.PrincipalForUser(ctx, p.UserID.String(), auth.AAL3)
		if err != nil {
			return nil, err
		}
		approver = found && decides(owner)
	}
	rd := m.approvalCaller(p, approver)
	err := m.data.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		policies, err := loadApprovalPolicies(ctx, sc)
		if err != nil {
			return err
		}
		lookup := m.approvalPolicyLookup(ctx, sc, policies)
		for _, ref := range approvalIDs {
			id, err := model.ParseID(ref)
			if err != nil {
				unreached[ref] = true
				continue
			}
			rec, err := repo.Get(ctx, id)
			if isNotFound(err) {
				unreached[ref] = true
				continue
			}
			if err != nil {
				return err
			}
			pols, err := lookup(rec)
			if err != nil {
				return err
			}
			ok, err := rd.reads(ctx, sc, rec, pols)
			if err != nil {
				return err
			}
			if !ok {
				unreached[ref] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return unreached, nil
}

// holdsApprovalAdmin reports whether p holds governance:approval:admin in tenant, by the engine's
// authorizer; with none wired it is no.
func (m *Module) holdsApprovalAdmin(ctx context.Context, tenant model.TenantID, p auth.Principal) bool {
	return m.approvalAuthorizer != nil && m.approvalAuthorizer.Authorize(ctx, auth.Request{
		Principal: p, Tenant: tenant, Permission: permApprovalAdmin,
		Resource: auth.ResourceFor(permApprovalAdmin), Purpose: sdk.PurposeCurrentWhatIf,
	}).Allow
}

// deciderUsers are the people who already recorded a decision on rec.
func deciderUsers(ctx context.Context, sc store.Scope, rec model.Record) (map[string]bool, error) {
	repo, err := sc.Ext(decisionKind)
	if err != nil {
		return nil, err
	}
	decs, err := listAll(ctx, repo, eq(colApprovalID, rec.String(model.ColID)))
	if err != nil {
		return nil, err
	}
	decided := make(map[string]bool, len(decs))
	for _, d := range decs {
		decided[d.String(colDeciderUser)] = true
	}
	return decided, nil
}
