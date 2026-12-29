// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// password_confirm.go keeps holding a session from being enough to pass the extra check,
// or to bind a first passkey that signs in on its own (firstFactorRefused).
// The first factor of an account bootstraps from a password session (BeginTOTPEnrolment,
// BeginWebAuthnRegistration), so whoever holds a stolen session cookie of a person with no
// factor can set up a factor of their own. Such a factor, set up after the session signed
// in, counts for that session's step-up only once the session proves the password again
// (ConfirmPassword): the step-up then rests on the password and the factor, as a new
// sign-in would. A factor that existed before the session signed in, or a session that has
// used a factor itself, needs no proof.

// PasswordProofTTL bounds how long a session's password proof counts, as an elevated
// assurance does (StepUpTTL).
const PasswordProofTTL = StepUpTTL

// ErrPasswordConfirmationRequired means the factor the session would step up with was set
// up after the session signed in, and the session has not proved the password since.
// Mapped to 403 "password_confirmation_required".
var ErrPasswordConfirmationRequired = errors.New("auth: confirm your password first: a factor set up after this session signed in counts for it only once the session proves the password")

// passwordProofStore is when each session last proved the password, by session id.
type passwordProofStore struct {
	mu  sync.Mutex
	at  map[model.ID]time.Time
	now func() time.Time
}

func (a *Authenticator) proofs() *passwordProofStore {
	a.proofsOnce.Do(func() {
		a.passwordProofs = &passwordProofStore{at: map[model.ID]time.Time{}, now: a.nowFunc()}
	})
	return a.passwordProofs
}

func (p *passwordProofStore) put(session model.ID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for id, at := range p.at {
		if now.Sub(at) >= PasswordProofTTL {
			delete(p.at, id)
		}
	}
	p.at[session] = now
}

func (p *passwordProofStore) fresh(session model.ID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.at[session]
	return ok && p.now().Sub(at) < PasswordProofTTL
}

func (p *passwordProofStore) dropSessions(ids []model.ID) {
	if len(ids) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		delete(p.at, id)
	}
}

// ConfirmPassword checks the account's current password for the calling session, under the
// sign-in's attempt limit per account and address, and records the proof for that session
// for PasswordProofTTL. A wrong password is recorded as a failed sign-in is; the proof is
// ledgered as auth.password.confirmed.
func (a *Authenticator) ConfirmPassword(ctx context.Context, actor Principal, password, ip string, forwarded []string) error {
	ref, ok := actor.Ref()
	if !ok || actor.Kind != KindUser || actor.CredID.IsZero() {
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
	match, err := checkPassword(ctx, password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !match {
		outcome = loginFailed
		a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
		return ErrCurrentPasswordIncorrect
	}
	outcome = loginSucceeded
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if _, err := passwordChangeUser(ctx, as, actor, ref); err != nil {
			return err
		}
		_, err := as.Audit().Append(ctx, model.AuditDraft{
			Actor: actor.Actor(), ActorKind: actor.ActorKind(),
			Action: "auth.password.confirmed", TargetKind: "core.auth_session", TargetID: actor.CredID,
		})
		return err
	}); err != nil {
		return err
	}
	a.proofs().put(actor.CredID)
	return nil
}

// PasswordProven reports whether the calling session proved the account's password
// (ConfirmPassword) within PasswordProofTTL. A session keeps "totp" among its methods until
// it ends; a gate that needs the person there now, whatever the deployment's step-up policy,
// asks this beside StepUpSatisfied. It is false for an API token.
func (a *Authenticator) PasswordProven(actor Principal) bool {
	return actor.Kind == KindUser && !actor.CredID.IsZero() && a.proofs().fresh(actor.CredID)
}

// usedAFactor reports whether a session's methods hold a second factor it used itself.
func usedAFactor(amr []string) bool {
	return slices.Contains(amr, "totp") || slices.Contains(amr, "webauthn") || slices.Contains(amr, "piv") ||
		(slices.Contains(amr, "sso") && slices.Contains(amr, "mfa"))
}

// factorNeedsPassword reports whether a factor set up at factorAt counts for session s only
// after s proves the password: s has used no factor itself, signed in before the factor
// existed, and holds no fresh password proof.
func (a *Authenticator) factorNeedsPassword(s model.AuthSession, factorAt time.Time) bool {
	if usedAFactor(s.AMR) || !factorAt.After(s.CreatedAt.Time()) {
		return false
	}
	return !a.proofs().fresh(s.ID)
}

// firstFactorRefused is the rule for registering a first passkey, which signs in on its
// own: the calling session must have used a factor itself or hold a fresh password proof.
func (a *Authenticator) firstFactorRefused(ctx context.Context, actor Principal) error {
	var s model.AuthSession
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		s, err = as.Sessions().Get(ctx, actor.CredID)
		return err
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrUnauthenticated
		}
		return err
	}
	if usedAFactor(s.AMR) || a.proofs().fresh(s.ID) {
		return nil
	}
	return ErrPasswordConfirmationRequired
}
