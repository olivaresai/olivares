// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// AN ERASED PERSON'S ACCOUNT.
//
// A tenant's erasure removes the person from that tenant (scopedOffboard). When no other
// organization holds the account, what is left of it is the person's own data, and the
// erasure takes the person out of it in place: the row, its id and its custody stay, so the
// ledger's "user:<id>" still resolves, and nothing in the row names anyone. The address
// column is unique, so the account keeps one made from its own id, under a name no mail
// reaches. That address is also how an erased account is recognized: no second record says
// it, so none can disagree.

// erasedName stands where a person's own words were: the account's name, its tokens' names.
const erasedName = "[erased]"

// erasedEmail is the address of the account once it is erased.
func erasedEmail(id model.ID) string {
	return "erased-" + strings.ToLower(id.String()) + "@erased.invalid"
}

// AccountErased reports whether an erasure anonymized the account. An erased account is
// never admitted again: a person who comes back gets a new one.
func AccountErased(u model.User) bool {
	return !u.ID.IsZero() && u.Email == erasedEmail(u.ID)
}

// erasureVia is the path a tenant's erasure is recorded under.
const erasureVia = "erasure"

// erasureActor is who a tenant's erasure removes a person as: the engine, on the tenant's
// behalf. The removal writes it on the retirement record (CreatedBy), which is how another
// organization's erasure knows that this one has let the person go for good (heldElsewhere).
func erasureActor() (Principal, error) {
	return NewSystemOperator(erasureVia, "a tenant's erasure request")
}

// erasureRemoval reports whether actor, an actor string, is a tenant's erasure.
func erasureRemoval(actor string) bool {
	return strings.HasPrefix(actor, "local:"+erasureVia+":")
}

// AccountErasure is what a tenant's erasure did to one account.
type AccountErasure struct {
	// Anonymized is true when this erasure took the person out of the account. False with
	// AlreadyErased false means another organization holds the account too, or held it when
	// this one never did, so only this tenant's part was removed.
	Anonymized bool
	// AlreadyErased is true when an earlier erasure had anonymized the account.
	AlreadyErased bool
	// Directory is true when an identity provider or a directory knows the person: while it
	// still lists them, their next sign-in makes a new account.
	Directory bool
	// SystemTokens counts the live tokens with the system role the account still owns. They
	// are the deployment's, so a tenant's erasure leaves them to its administrator.
	SystemTokens int
	// Retired counts what was removed with the account's data, for the audit.
	Retired map[string]any
}

// EraseFromTenant removes the account seen from t on behalf of t's erasure request, exactly
// as OffboardFromTenant does, and anonymizes it when no other organization holds it
// (heldElsewhere). It runs in the caller's auth transaction, under the account's authority
// lock.
//
// seen is the account as the caller read it when it asked the tenant's legal holds about
// it: a hold may name a person by an address the account no longer has once this returns, so
// an account whose names moved since is refused with store.ErrConflict and nothing is
// written.
func (a *Authenticator) EraseFromTenant(ctx context.Context, as store.AuthScope, seen model.User, t model.TenantID) (AccountErasure, error) {
	actor, err := erasureActor()
	if err != nil {
		return AccountErasure{}, err
	}
	if err := prepareUserAuthorityWrite(ctx, as, seen.ID); err != nil {
		return AccountErasure{}, err
	}
	u, err := as.Users().Get(ctx, seen.ID)
	if err != nil {
		return AccountErasure{}, err
	}
	if u.Email != seen.Email || u.ExternalID != seen.ExternalID || u.IsSuperadmin != seen.IsSuperadmin {
		return AccountErasure{}, store.ErrConflict
	}
	if AccountErased(u) {
		return AccountErasure{AlreadyErased: true}, nil
	}
	// Asked before the removal, which writes t's own record of having held the account.
	elsewhere, err := heldElsewhere(ctx, as, u, t)
	if err != nil {
		return AccountErasure{}, err
	}
	if _, err := a.scopedOffboard(ctx, as, actor, u.ID, t, "erasure"); err != nil {
		return AccountErasure{}, err
	}
	if err := a.EraseInvitations(ctx, as, u.Email, t); err != nil {
		return AccountErasure{}, err
	}
	if elsewhere {
		return AccountErasure{}, nil
	}
	return a.anonymizeAccount(ctx, as, actor, u)
}

// EraseInvitations deletes every invitation of t to email, in the caller's auth transaction,
// the accepted ones too: a redeemed invitation opens nothing, and it keeps the address. A
// tenant's erasure asks for it by itself when no account has the address any more, because
// another organization's erasure anonymized it.
func (a *Authenticator) EraseInvitations(ctx context.Context, as store.AuthScope, email string, t model.TenantID) error {
	return deleteTenantInvites(ctx, as, email, t, true)
}

// heldElsewhere reports whether the account u is not t's alone to erase. Another
// organization holds it when the account is a member there, while its own removal of the
// account has not completed, because until then that organization's steps, its legal holds
// among them, still look for the person by name, and when that organization created it and no
// removal of its own says it let the person go. A removal that was that organization's own
// erasure holds nothing: it asked its holds and counted what names the person before it ran.
// An account t never held belongs to whoever has any trace of it: another organization that
// removed it, or the deployment that created it. A superadmin is the deployment's.
func heldElsewhere(ctx context.Context, as store.AuthScope, u model.User, t model.TenantID) (bool, error) {
	if governed, err := tenantGoverned(ctx, as, u, t); err != nil || !governed {
		return true, err
	}
	_, mine, err := membershipOf(ctx, as, u.ID, t)
	if err != nil {
		return true, err
	}
	mine = mine || heldBy(u, t)
	rows, err := drainList(ctx, as.TenantExclusions().List, byEq("user_id", u.ID.String(), 0))
	if err != nil {
		return true, err
	}
	theirs := u.CredentialCustody == model.CustodyDeployment
	created := u.CredentialCustody == model.CustodyTenant && u.CustodyTenantID != t
	for _, x := range rows {
		switch {
		case x.Kind != model.ExclusionOffboard:
		case x.TargetTenantID == t:
			mine = true
		case retirementActive(x) && !erasureRemoval(x.CreatedBy):
			return true, nil
		default:
			theirs = true
			if x.TargetTenantID == u.CustodyTenantID && x.InForce() {
				created = false
			}
		}
	}
	return created || theirs && !mine, nil
}

// anonymizeAccount takes the person out of the account u, which no organization holds any
// more, in the caller's transaction. Session and token rows stay, revoked and with nothing
// of the person in them: the retirement still looks for what names their ids.
func (a *Authenticator) anonymizeAccount(ctx context.Context, as store.AuthScope, actor Principal, u model.User) (AccountErasure, error) {
	out := AccountErasure{Anonymized: true, Directory: u.SsoSubject != "" || u.ExternalID != ""}
	var err error
	if out.Retired, err = retireWaysIn(ctx, as, u.ID); err != nil {
		return AccountErasure{}, err
	}
	sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", u.ID.String(), 0))
	if err != nil {
		return AccountErasure{}, err
	}
	ids := make([]model.ID, 0, len(sessions))
	for _, s := range sessions {
		ids = append(ids, s.ID)
		if s.CreatedIP == "" && s.DeviceName == "" && s.IdPSession == "" {
			continue
		}
		s.CreatedIP, s.DeviceName, s.IdPSession = "", "", ""
		if _, err := as.Sessions().Update(ctx, s); err != nil {
			return AccountErasure{}, err
		}
	}
	if out.SystemTokens, err = eraseTokens(ctx, as, actor, u.ID); err != nil {
		return AccountErasure{}, err
	}
	// Read again: the removal wrote the row, so its version moved.
	erased, err := as.Users().Get(ctx, u.ID)
	if err != nil {
		return AccountErasure{}, err
	}
	out.Retired["retired_password"] = erased.PasswordHash != ""
	erased.Email, erased.DisplayName, erased.Status = erasedEmail(u.ID), erasedName, model.StatusInactive
	erased.ExternalID, erased.SsoSubject = "", ""
	erased.EmployeeNumber, erased.Department, erased.Manager = "", "", ""
	erased.PasswordHash, erased.PasswordChangeRequired = "", false
	if _, err := as.Users().Update(ctx, erased); err != nil {
		return AccountErasure{}, err
	}
	a.totpStores().revokeAccount(u.ID)
	a.totpStores().dropSessions(ids)
	a.proofs().dropSessions(ids)
	a.ceremonies().dropSessions(ids)
	return out, nil
}

// eraseTokens revokes every token the account owns, with its exchanged children, and takes
// the name its owner gave it out of each. A token with the system role is left as it is, and
// the live ones are counted. The names of the tokens the server issues to sessions are its own.
func eraseTokens(ctx context.Context, as store.AuthScope, actor Principal, user model.ID) (systemTokens int, err error) {
	tokens, err := drainList(ctx, as.Tokens().List, byEq("user_id", user.String(), 0))
	if err != nil {
		return 0, err
	}
	for _, tok := range tokens {
		if tok.IsSuperadmin {
			if !tok.Revoked {
				systemTokens++
			}
			continue
		}
		if err := revokeTokenTree(ctx, as, actor, tok.ID); err != nil {
			return 0, err
		}
		if tok.Purpose != "" || tok.Name == erasedName {
			continue
		}
		revoked, err := as.Tokens().Get(ctx, tok.ID)
		if err != nil {
			return 0, err
		}
		revoked.Name = erasedName
		if _, err := as.Tokens().Update(ctx, revoked); err != nil {
			return 0, err
		}
	}
	return systemTokens, nil
}
