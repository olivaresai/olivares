// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// totp_stepup.go is the authenticator-code step-up of a session that is already signed
// in. Under the "totp" administrative step-up a session satisfies the gates once its
// methods (AMR) hold "totp" (StepUpSatisfied). A sign-in with the code gives it that, and
// so does this: the person enters a code from their app, or a recovery code, where the
// act asked for it, and the act goes on in the same session instead of after a new
// sign-in. The code is checked as the sign-in's code is: the same verification budget per
// account and address, the replay window advanced and a recovery code spent in the same
// transaction that records the method on the session.

// StepUpWithTOTP records "totp" on the calling session after a code from the account's
// activated factor, or one of its unused recovery codes, verifies. A token, a dead or
// foreign session, an account without a factor or a wrong code is refused; the ledger
// holds the step-up, or the refused attempt.
func (a *Authenticator) StepUpWithTOTP(ctx context.Context, actor Principal, code, ip string, forwarded []string) error {
	if actor.Kind != KindUser || actor.CredID.IsZero() || actor.UserID.IsZero() {
		return ErrUnauthenticated
	}
	code = ReformatCode(code)
	accountKey := "totp:account:" + actor.UserID.String()
	addressKey := "ip:" + a.trustedLoginProxies.clientAddress(ip, forwarded)
	verdict, wait := a.totpThrottle.decide(accountKey, addressKey)
	if verdict == loginRefuse {
		return ErrLockedOut
	}
	outcome := loginAbandoned
	defer func() { a.totpThrottle.record(accountKey, addressKey, verdict, outcome) }()
	if verdict == loginDelay {
		if err := a.totpThrottle.waitOut(ctx, wait); err != nil {
			return err
		}
	}
	// The freshness port may refuse the step-up; asked before any transaction.
	if err := a.requireFresh(ctx, actor.UserID); err != nil {
		if reason, refused := freshnessReason(ctx, err); refused {
			a.auditStepUpFailure(ctx, actor, "totp", reason)
		}
		return err
	}
	var user model.User
	var cred model.TOTPCredential
	var session model.AuthSession
	var sessionRefused bool
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, actor.CredID)
		if err != nil {
			return err
		}
		session = s
		if _, err := a.principalFromSession(ctx, as, s); err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				sessionRefused = true
				return nil
			}
			return err
		}
		u, err := as.Users().Get(ctx, actor.UserID)
		if err != nil {
			return err
		}
		user = u
		// One factor per account (the totp_credentials_account_uniq index): a page of one holds it.
		rows, _, err := as.TOTPCredentials().List(ctx, model.Query{
			Filters: []model.Filter{{Column: "account_id", Op: model.OpEq, Value: actor.UserID.String()}}, Limit: 1,
		})
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			cred = rows[0]
		}
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrUnauthenticated
		}
		return err
	}
	if sessionRefused {
		outcome = loginFailed
		a.recordTOTPFailure(ctx, actor.UserID, ip)
		a.auditStepUpFailure(ctx, actor, "totp", "session_refused")
		return ErrUnauthenticated
	}
	if user.Status != model.StatusActive || user.DeletedAt != nil || cred.ID.IsZero() {
		outcome = loginFailed
		a.recordTOTPFailure(ctx, actor.UserID, ip)
		a.auditStepUpFailure(ctx, actor, "totp", "verification")
		return ErrTOTPVerification
	}
	// A factor set up after this session signed in counts for it only once it proves
	// the password (password_confirm.go); asked before the code, which stays unspent.
	if a.factorNeedsPassword(session, cred.CreatedAt.Time()) {
		a.auditStepUpFailure(ctx, actor, "totp", "password_confirmation")
		return ErrPasswordConfirmationRequired
	}
	activate, ok, err := a.totpCompletionActivate(ctx, user, cred, code)
	if err != nil {
		return err
	}
	if !ok {
		outcome = loginFailed
		a.recordTOTPFailure(ctx, actor.UserID, ip)
		a.auditStepUpFailure(ctx, actor, "totp", "verification")
		return ErrTOTPVerification
	}
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := a.recordSessionMethod(ctx, as, actor, "totp", cred.CreatedAt.Time()); err != nil {
			return err
		}
		return activate(as)
	}); err != nil {
		return err
	}
	outcome = loginSucceeded
	return nil
}

// recordSessionMethod adds method to the methods of the calling session inside the
// caller's transaction and ledgers the step-up. A session that is gone, revoked,
// expired or another person's is refused, and so is a factor set up at factorAt after
// the session signed in, until the session proves the password (factorNeedsPassword).
func (a *Authenticator) recordSessionMethod(ctx context.Context, as store.AuthScope, actor Principal, method string, factorAt time.Time) error {
	s, err := as.Sessions().Get(ctx, actor.CredID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if s.UserID != actor.UserID || s.Revoked || s.DeletedAt != nil || !a.clock.Now().Before(s.ExpiresAt) {
		return ErrUnauthenticated
	}
	if _, err := a.principalFromSession(ctx, as, s); err != nil {
		return err
	}
	if a.factorNeedsPassword(s, factorAt) {
		return ErrPasswordConfirmationRequired
	}
	if !slices.Contains(s.AMR, method) {
		s.AMR = append(s.AMR, method)
		if _, err := as.Sessions().Update(ctx, s); err != nil {
			return err
		}
	}
	_, err = as.Audit().Append(ctx, model.AuditDraft{
		Actor: actor.Actor(), ActorKind: actor.ActorKind(),
		Action: "auth.stepup", TargetKind: "core.auth_session", TargetID: s.ID,
		Meta: map[string]any{"method": method},
	})
	return err
}
