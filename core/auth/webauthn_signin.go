// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Signing in with a passkey. The person names no account: the options carry no
// allow-list, the browser offers the discoverable passkeys it holds for this
// relying party, and the assertion's user handle names the account (the user id
// registration put there, waUser.WebAuthnID). Nothing in the options depends on
// who asks, so they say nothing about which accounts or passkeys exist.
//
// The sign-in is a login like the password's: the network allow-list first, the
// same throttle (keyed by the credential and the address), a failed attempt on
// the ledger as auth.login.failed, the require-SSO rule, and a session minted by
// mintSession as auth.login. The assertion is a phishing-resistant proof with user
// verification, so it asks no authenticator code after it, and the session it
// opens carries the passkey step-up (AAL3, method "webauthn") from its first
// moment, for StepUpTTL, as a step-up ceremony would give it.

// The sign-in challenges are begun without a session. signInPendingMax bounds
// those held at once, so no caller grows the store; signInPendingPerClient
// bounds those one client address holds, so no one address takes the store
// from everyone else (a client needs one per sign-in, spent at its finish). A
// begin past either is refused as a throttled login is. Reaching the global
// bound takes signInPendingMax/signInPendingPerClient distinct clients.
const (
	signInPendingMax       = 4096
	signInPendingPerClient = 32
)

func (a *Authenticator) signInCeremonies() *ceremonyStore {
	a.signInOnce.Do(func() {
		a.signInPending = newCeremonyStore(func() time.Time { return a.clock.Now().Time() })
		a.signInPending.max = signInPendingMax
		a.signInPending.perOwner = signInPendingPerClient
	})
	return a.signInPending
}

// signInClient is the client a sign-in challenge is counted against: the
// address the trusted proxies attest (the login throttle's address), and for
// IPv6 its /64, the smallest prefix a client is given, so rotating through one
// prefix gains nothing.
func signInClient(address string) string {
	addr, ok := loginProxyAddress(address)
	if !ok {
		return "peer:" + address
	}
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

// BeginWebAuthnSignIn issues assertion options for a passkey sign-in at the
// relying party rp: a fresh single-use challenge, user verification required,
// and no allow-list. ip is the transport peer; the login network allow-list
// applies to it before any challenge is kept. forwarded is the request's
// X-Forwarded-For values, as FinishWebAuthnSignIn and LoginFrom take them.
func (a *Authenticator) BeginWebAuthnSignIn(ctx context.Context, rp WebAuthnRP, ip string, forwarded []string) (*protocol.CredentialAssertion, error) {
	wa, err := newWebAuthn(rp)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWebAuthnRelyingParty, err)
	}
	if _, err := a.beginLogin(ctx, ip); err != nil {
		return nil, err
	}
	assertion, session, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("auth: webauthn begin sign-in: %w", err)
	}
	client := signInClient(a.trustedLoginProxies.clientAddress(ip, forwarded))
	if !a.signInCeremonies().putOwned(session.Challenge, client, *session) {
		return nil, ErrLockedOut
	}
	return assertion, nil
}

// FinishWebAuthnSignIn verifies a passkey assertion against a challenge
// BeginWebAuthnSignIn issued and, when it holds, signs its account in. The
// challenge is consumed before verification (single-use); the signature, the
// origin and relying party, user verification and the sign count are checked; a
// sign count that went back (a cloned authenticator) refuses. Every refusal of
// the assertion is ErrInvalidCredentials, as a wrong password is, and names no
// account. ip is the transport peer and forwarded the X-Forwarded-For values,
// as LoginFrom takes them.
func (a *Authenticator) FinishWebAuthnSignIn(ctx context.Context, rp WebAuthnRP, response []byte, ip string, forwarded []string) (LoginResult, error) {
	wa, err := newWebAuthn(rp)
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: %w", ErrWebAuthnRelyingParty, err)
	}
	parsed, perr := protocol.ParseCredentialRequestResponseBytes(response)
	credKey := ""
	if perr == nil {
		credKey = base64.RawURLEncoding.EncodeToString(parsed.RawID)
	}
	// The throttle LoginFrom uses, keyed by the passkey the assertion names and by
	// the address, with one outcome recorded however the attempt ends.
	accountKey, addressKey := "webauthn:"+credKey, "ip:"+a.trustedLoginProxies.clientAddress(ip, forwarded)
	verdict, wait := a.throttle.decide(accountKey, addressKey)
	if verdict == loginRefuse {
		return LoginResult{}, ErrLockedOut
	}
	outcome := loginAbandoned
	defer func() { a.throttle.record(accountKey, addressKey, verdict, outcome) }()

	attempt, err := a.beginLogin(ctx, ip)
	if err != nil {
		return LoginResult{}, err
	}
	if verdict == loginDelay {
		if err := a.throttle.waitOut(ctx, wait); err != nil {
			return LoginResult{}, err
		}
	}
	refuse := func(user model.ID) (LoginResult, error) {
		actor := "anonymous"
		if !user.IsZero() {
			actor = "user:" + user.String()
		}
		a.recordLoginFailure(ctx, actor, ip)
		outcome = loginFailed
		return LoginResult{}, ErrInvalidCredentials
	}
	if perr != nil {
		return refuse("")
	}
	session, ok := a.signInCeremonies().takeKey(parsed.Response.CollectedClientData.Challenge)
	if !ok {
		return refuse("")
	}

	// The user handle names the account; the library then checks that the
	// credential is one of that account's and verifies the assertion with it.
	var (
		wu       waUser
		storeErr error
	)
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		id, err := model.ParseID(string(userHandle))
		if err != nil {
			return nil, ErrInvalidCredentials
		}
		if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
			var lerr error
			wu, _, lerr = loadWebAuthnUser(ctx, as, id)
			return lerr
		}); err != nil {
			if !errors.Is(err, ErrUnauthenticated) {
				storeErr = err
			}
			return nil, err
		}
		return wu, nil
	}
	cred, err := wa.ValidateDiscoverableLogin(handler, session, parsed)
	if storeErr != nil {
		return LoginResult{}, storeErr
	}
	if err != nil {
		return refuse(wu.user.ID)
	}
	user := wu.user
	authenticatedAt := model.NewTimestamp(a.clock.Now().Time().UTC().Truncate(time.Microsecond))
	// The new sign count and flags are kept first, so a clone signal survives the
	// refusal right after it.
	if err := a.persistWebAuthnCredential(ctx, cred, rp.ID); err != nil {
		return LoginResult{}, err
	}
	a.forgetPasskeys(user.ID)
	if cred.Authenticator.CloneWarning || !cred.Flags.UserVerified {
		return refuse(user.ID)
	}
	var admitErr error
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		admitErr = loginAdmitted(ctx, as, user, user.CustodyScope())
		return nil
	}); err != nil {
		return LoginResult{}, err
	}
	if admitErr != nil {
		return refuse(user.ID)
	}
	if err := a.enforceRequireSSO(ctx, user); err != nil {
		a.auditLoginBlocked(ctx, "user:"+user.ID.String(), attempt.ip, "sso_required")
		return LoginResult{}, err
	}
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	token, sess, err := a.mintSession(ctx, attempt, user, user.CustodyScope(), "auth.login", passkeyLogin, nil, nil,
		func(as store.AuthScope) error { return verifyPasskeySignInTx(ctx, as, user.ID, credID) })
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return refuse(user.ID)
		}
		return LoginResult{}, err
	}
	signedIn := Principal{Kind: KindUser, CredID: sess.ID, UserID: user.ID}
	elevated, err := a.elevateSessionAt(ctx, signedIn, string(passkeyLogin), AAL3, authenticatedAt)
	if err != nil {
		// No session without the assurance its passkey proved: end the one minted.
		if rerr := a.revokeSession(context.WithoutCancel(ctx), signedIn, sess.ID, false); rerr != nil {
			a.log.Error("auth: ending a passkey sign-in whose step-up was refused", "err", rerr)
		}
		return LoginResult{}, err
	}
	outcome = loginSucceeded
	return LoginResult{Token: token, Session: elevated}, nil
}

// verifyPasskeySignInTx is the passkey sign-in's check inside the session's own
// transaction: the passkey is still the account's, neither is deleted, and the
// account is still active. It takes the registration writer's per-user lock
// first, which host recovery (RecoverPasskeys) takes too, so a sign-in racing
// the recovery of the same passkey either commits before it (and its session is
// ended there) or sees the passkey gone.
func verifyPasskeySignInTx(ctx context.Context, as store.AuthScope, user model.ID, credentialID string) error {
	if err := lockAuthTransaction(ctx, as, webAuthnUserLockKey(user)); err != nil {
		return err
	}
	rows, _, err := as.WebAuthnCredentials().List(ctx, byEq("credential_id", credentialID, 1))
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].UserID != user || rows[0].DeletedAt != nil {
		return ErrInvalidCredentials
	}
	u, err := as.Users().Get(ctx, user)
	if errors.Is(err, store.ErrNotFound) {
		return ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if u.Status != model.StatusActive || u.DeletedAt != nil {
		return ErrInvalidCredentials
	}
	return nil
}
