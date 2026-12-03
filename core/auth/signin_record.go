// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON'S SIGN-IN IS IN THEIR ORGANIZATION'S OWN RECORD (COURSE.md journey 8: «the
// administrator sees who used what», and the first act of that use is signing in).
//
// Every sign-in act is written first on the system chain, in the transaction that makes
// it, as before: nothing is removed from it. The system chain is read by the server's
// superadmin only, so the act is then appended to the chain of each organization it
// belongs to, which that organization's administrators read in the Ledger:
//
//   - a sign-in that opens a session, by any method (password, passkey, one-time code,
//     the organization's identity, a verifier the server installs, an accepted
//     invitation): the session's organizations, with the person, the method and the
//     session;
//   - a failed or blocked sign-in of an account the server knows: the account's
//     organizations. A failure by a name the server does not know stays on the system
//     chain only, so no organization learns which names other organizations hold;
//   - a sign-out and the end of another of the person's own sign-ins: the session's
//     organizations, as its sign-in was.
//
// THE RULE FOR AN ACCOUNT-SCOPE SESSION. A session confined to one organization
// (Session.TenantScope) belongs to that organization alone. A session with account scope
// acts in every organization the account is a member of and is not excluded from, so the
// act is in each of their records, and in no other: an organization's record never holds
// a sign-in to an organization the person is not a member of. The record never holds a
// password, a code, a token or anything derived from one: the entry names the session by
// its id and the method by its name.
//
// The organization's copy is written after the system chain's has committed, as a
// leaver's entry and an administrator's revocation are (tenant_authority.go). A copy that
// cannot be written is logged and never undoes the act: the system chain holds it.

// signInOrganizations are the organizations an act of the account's session belongs to:
// the one a scoped session is confined to, or, for account scope, those the account is a
// member of and not excluded from, sorted.
func signInOrganizations(ctx context.Context, as store.AuthScope, user model.ID, scope model.TenantID, session model.ID) ([]model.TenantID, error) {
	if user.IsZero() {
		return nil, nil
	}
	if !scope.IsZero() {
		if scope.IsSystem() {
			return nil, nil
		}
		return []model.TenantID{scope}, nil
	}
	memberships, err := drainList(ctx, as.Memberships().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return nil, err
	}
	standing, err := loadStanding(ctx, as, user, session)
	if err != nil {
		return nil, err
	}
	var out []model.TenantID
	for _, m := range memberships {
		t := m.TargetTenantID
		if t.IsZero() || t.IsSystem() || slices.Contains(out, t) {
			continue
		}
		if _, excluded := standing.excluded[t]; excluded {
			continue
		}
		out = append(out, t)
	}
	slices.Sort(out)
	return out, nil
}

// accountOrganizations are the organizations of an account the server knows, for an act
// that opened no session (a failed or blocked sign-in): the one that holds its
// credentials, or the organizations it is a member of. An actor that is not a known
// account ("anonymous", a name the server does not hold) has none.
func accountOrganizations(ctx context.Context, as store.AuthScope, actor string) ([]model.TenantID, error) {
	id, ok := strings.CutPrefix(actor, "user:")
	if !ok || id == "" {
		return nil, nil
	}
	user, err := as.Users().Get(ctx, model.ID(id))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return signInOrganizations(ctx, as, user.ID, user.CustodyScope(), "")
}

// recordOnOrganizations appends draft to the chain of each organization, after the act
// committed on the system chain. A copy that cannot be written is logged and the next
// organization is still written.
func (a *Authenticator) recordOnOrganizations(ctx context.Context, orgs []model.TenantID, draft model.AuditDraft) {
	if len(orgs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failedLoginWriteBound)
	defer cancel()
	for _, tenant := range orgs {
		d := draft
		d.Meta = cloneMeta(draft.Meta)
		if err := a.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			_, err := sc.Audit().Append(ctx, d)
			return err
		}); err != nil {
			a.log.Error("auth: a sign-in act is not in the organization's record; the system chain holds it",
				"tenant", tenant.String(), "action", draft.Action, "err", err)
		}
	}
}

// recordAccountActOnOrganizations reads the organizations of a known account and
// appends draft to each. It runs apart from the request that made the act, so a failed
// sign-in by a known name costs its caller what one by an unknown name costs: the extra
// reads and writes cannot tell a caller which names exist.
func (a *Authenticator) recordAccountActOnOrganizations(ctx context.Context, actor string, draft model.AuditDraft) {
	if !strings.HasPrefix(actor, "user:") {
		return
	}
	ctx = context.WithoutCancel(ctx)
	a.tenantRecords.Add(1)
	go func() {
		defer a.tenantRecords.Done()
		readCtx, cancel := context.WithTimeout(ctx, failedLoginWriteBound)
		defer cancel()
		var orgs []model.TenantID
		if err := a.st.AuthView(readCtx, func(as store.AuthScope) error {
			var err error
			orgs, err = accountOrganizations(readCtx, as, actor)
			return err
		}); err != nil {
			a.log.Error("auth: the organizations of a sign-in act could not be read; the system chain holds it",
				"action", draft.Action, "err", err)
			return
		}
		a.recordOnOrganizations(ctx, orgs, draft)
	}()
}

// WaitSignInRecords waits until every organization copy of a failed or blocked sign-in
// started so far is written or logged. Each copy is bounded by failedLoginWriteBound for
// its read and for its write, so none outlives the server by more than that; a caller
// that reads an organization's record right after such a sign-in waits here first.
func (a *Authenticator) WaitSignInRecords() {
	a.tenantRecords.Wait()
}

func cloneMeta(meta map[string]any) map[string]any {
	if meta == nil {
		return nil
	}
	out := make(map[string]any, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	return out
}
