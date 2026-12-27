// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var (
	ErrCurrentPasswordIncorrect = errors.New("The current password is incorrect.")                                  //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	ErrNoLocalPassword          = errors.New("This account uses an identity provider. Change your password there.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	// ErrPasswordChangeRequired refuses every request but the change itself,
	// sign-out and the caller's own identity while the account still holds a
	// password someone else typed (model.User.PasswordChangeRequired).
	ErrPasswordChangeRequired = errors.New("Choose your own password first.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	// ErrPasswordUnchanged refuses keeping the password someone else typed.
	ErrPasswordUnchanged = errors.New("Choose a password different from the one you were given.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
)

// RequireOwnPassword is the one check of ErrPasswordChangeRequired. Every
// listener that admits a person's browser or token session calls it on the
// principal it authenticated; only the REST routes that let the person choose
// a password skip it (core/api passwordChangeAllows).
func RequireOwnPassword(p Principal) error {
	if p.PasswordChangeRequired {
		return ErrPasswordChangeRequired
	}
	return nil
}

// verifyPasswordLoginTx keeps a password proof and session issuance in the
// same User authority order as a password change. A proof of a retired hash
// cannot mint a session or spend its pending second factor.
func verifyPasswordLoginTx(ctx context.Context, as store.AuthScope, userID model.ID, verifiedHash string) error {
	if verifiedHash == "" {
		return ErrInvalidCredentials
	}
	if err := prepareUserAuthorityWrite(ctx, as, userID); err != nil {
		return err
	}
	user, err := as.Users().Get(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if user.Status != model.StatusActive || user.DeletedAt != nil || user.PasswordHash != verifiedHash {
		return ErrInvalidCredentials
	}
	return nil
}

// ChangeOwnPassword requires a live human session and its account's current
// password. Password work runs outside transactions. The final write rechecks
// both proofs under the existing User authority lock and commits the hash,
// sibling-session revocations and audit together. The calling session is untouched.
func (a *Authenticator) ChangeOwnPassword(ctx context.Context, actor Principal, current, next, ip string, forwarded []string) error {
	ref, ok := actor.Ref()
	if !ok || actor.Kind != KindUser {
		return ErrUnauthenticated
	}
	var user model.User
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		user, err = passwordChangeUser(ctx, as, actor, ref)
		return err
	}); err != nil {
		return err
	}
	if user.PasswordHash == "" {
		return ErrNoLocalPassword
	}
	accountKey := "email:" + normalizeEmail(user.Email)
	addressKey := "ip:" + a.trustedLoginProxies.clientAddress(ip, forwarded)
	verdict, wait := a.throttle.decide(accountKey, addressKey)
	if verdict == loginRefuse {
		return ErrLockedOut
	}
	outcome := loginAbandoned
	defer func() { a.throttle.record(accountKey, addressKey, verdict, outcome) }()
	if verdict == loginDelay {
		if err := a.throttle.waitOut(ctx, wait); err != nil {
			return err
		}
	}
	match, err := checkPassword(ctx, current, user.PasswordHash)
	if err != nil {
		return err
	}
	if !match {
		outcome = loginFailed
		return ErrCurrentPasswordIncorrect
	}
	if len(next) < MinPasswordLen {
		return ErrWeakPassword
	}
	if user.PasswordChangeRequired && next == current {
		return ErrPasswordUnchanged
	}
	hash, err := hashPassword(ctx, next)
	if err != nil {
		return err
	}
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := prepareUserAuthorityWrite(ctx, as, user.ID); err != nil {
			return err
		}
		live, err := passwordChangeUser(ctx, as, actor, ref)
		if err != nil {
			return err
		}
		if live.PasswordHash != user.PasswordHash {
			return ErrCurrentPasswordIncorrect
		}
		sessions, err := drainList(ctx, as.Sessions().List, byEq("user_id", user.ID.String(), 0))
		if err != nil {
			return err
		}
		live.PasswordHash = hash
		live.PasswordChangeRequired = false
		if _, err := as.Users().Update(ctx, live); err != nil {
			return err
		}
		revoked := 0
		for _, session := range sessions {
			if session.ID == actor.CredID || session.Revoked {
				continue
			}
			session.Revoked = true
			if _, err := as.Sessions().Update(ctx, session); err != nil {
				return err
			}
			revoked++
		}
		event, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: "user:" + live.ID.String(), ActorKind: model.ActorUser,
			Action: "account.password.changed", TargetKind: "core.user", TargetID: live.ID,
			Meta: map[string]any{"revoked_sessions": revoked},
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrDirectoryUnavailable
		}
		return nil
	})
	if err == nil {
		outcome = loginSucceeded
	}
	return err
}

// passwordChangeUser derives the account from the exact stored session, never
// a request-selected user or a caller's carried grants.
func passwordChangeUser(ctx context.Context, as store.AuthScope, actor Principal, ref PrincipalRef) (model.User, error) {
	session, err := as.Sessions().Get(ctx, ref.credentialID)
	if errors.Is(err, store.ErrNotFound) {
		return model.User{}, ErrUnauthenticated
	}
	if err != nil {
		return model.User{}, err
	}
	clock, ok := as.(store.AuthPrincipalEvidenceScope)
	if !ok {
		return model.User{}, ErrPrincipalEvidenceUnavailable
	}
	now, err := clock.TransactionNow(ctx)
	if err != nil {
		return model.User{}, err
	}
	if now.IsZero() || !exactSessionCredentialRow(session, ref) || session.DeletedAt != nil || session.Revoked || !now.Before(session.ExpiresAt) || session.UserID != actor.UserID {
		return model.User{}, ErrUnauthenticated
	}
	user, err := as.Users().Get(ctx, session.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return model.User{}, ErrUnauthenticated
	}
	if err != nil {
		return model.User{}, err
	}
	if user.Status != model.StatusActive || user.DeletedAt != nil {
		return model.User{}, ErrUnauthenticated
	}
	grants, _, _, err := loadGrants(ctx, as, user.ID, user.IsSuperadmin)
	if err != nil {
		return model.User{}, err
	}
	standing, err := loadStanding(ctx, as, user.ID, session.ID)
	if err != nil {
		return model.User{}, err
	}
	if standing.blocksSession(session, grants, user.IsSuperadmin) {
		return model.User{}, ErrUnauthenticated
	}
	if !session.TenantScope.IsZero() {
		excluded, err := subjectExcluded(ctx, as, session.TenantScope, user.ID)
		if err != nil {
			return model.User{}, err
		}
		if excluded {
			return model.User{}, ErrUnauthenticated
		}
		if _, found, err := membershipOf(ctx, as, user.ID, session.TenantScope); err != nil {
			return model.User{}, err
		} else if !found {
			return model.User{}, ErrUnauthenticated
		}
	}
	return user, nil
}

type PasswordStatus struct {
	LocalPassword bool       `json:"local_password"`
	ChangedAt     *time.Time `json:"changed_at,omitempty"`
}

// OwnPasswordStatus reads the local credential of the person bound to the live
// session. The time is the committed event which set the password. Historical
// accounts without that evidence have no timestamp.
func (a *Authenticator) OwnPasswordStatus(ctx context.Context, actor Principal) (PasswordStatus, error) {
	ref, ok := actor.Ref()
	if !ok || actor.Kind != KindUser {
		return PasswordStatus{}, ErrUnauthenticated
	}
	var status PasswordStatus
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		user, err := passwordChangeUser(ctx, as, actor, ref)
		if err != nil || user.PasswordHash == "" {
			return err
		}
		status.LocalPassword = true
		reader, ok := as.Audit().(store.FilteredReverseWalker)
		if !ok {
			return nil
		}
		// A redeemed invitation sets the first password and names the invite as
		// its target. A later change or reset always names the person's account.
		target := store.AuditFilter{TargetKind: "core.user", TargetID: user.ID.String()}
		found := errors.New("found password activity")
		for _, selection := range []struct {
			filter  store.AuditFilter
			actions []string
		}{
			{target, []string{"account.password.changed", "user.set_password"}},
			{store.AuditFilter{Actor: "user:" + user.ID.String(), TargetKind: "core.user_invite"}, []string{"user.invite.accept"}},
			{target, []string{"user.create", "user.bootstrap"}},
		} {
			filter := selection.filter
			filter.ActionSuffixes = selection.actions
			err := reader.WalkFilteredDesc(ctx, math.MaxInt64, filter, func(ev model.AuditEvent) error {
				if !slices.Contains(selection.actions, ev.Action) {
					return nil
				}
				when := ev.OccurredAt.Time()
				status.ChangedAt = &when
				return found
			})
			if errors.Is(err, found) {
				return nil
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return status, err
}
