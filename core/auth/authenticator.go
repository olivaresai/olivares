// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Authentication errors. They are deliberately coarse so a caller cannot
// distinguish "no such user" from "wrong password" (user-enumeration guard); the
// HTTP layer maps the first two to 401 with a generic body.
var (
	// ErrUnauthenticated means the presented credential is missing, malformed,
	// unknown, revoked or expired.
	ErrUnauthenticated = errors.New("auth: unauthenticated")
	// ErrInvalidCredentials means a login email/password did not match.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrLockedOut means too many recent failed attempts for this account or IP.
	ErrLockedOut = errors.New("auth: too many attempts, locked out")
	// ErrAuthBusy means the server was already checking as many passwords as it does at
	// once (package kdf) and none finished in time. The password was not read, so this is
	// no verdict on it, and it is the same answer whether or not the account exists.
	ErrAuthBusy = errors.New("auth: too many password checks at once")
)

// DefaultSessionTTL is how long a freshly minted human session is valid.
const DefaultSessionTTL = 12 * time.Hour

// Authenticator resolves credentials to principals and performs login. It reads
// (and on login, writes) only the engine's auth partition. It is safe for
// concurrent use.
type Authenticator struct {
	// memberRole answers whether this server may give the member role; nil
	// refuses it (SetMemberRoleGate).
	memberRole func() error

	// memberRemoval is asked before a member leaves a tenant (SetMemberRemovalGuard);
	// nil asks nothing.
	memberRemoval func(ctx context.Context, tenant model.TenantID) error

	// stepUp caches the administrative step-up policy (stepup_policy.go) so
	// every request can carry it without reading inside a store transaction.
	stepUp stepUpCache
	// passkeys caches, per account and relying party, whether the account holds
	// a passkey proven there (stepup_default.go): the unsaved step-up default
	// asks it without a store read on every administrative request.
	passkeys passkeyCache

	// ownerRenewal guards native credential rotation and live owner publication.
	// Runtime callbacks never run under this lock.
	ownerRenewal sync.RWMutex
	ownerIssuers []*SessionCredentials

	// tenantRecords counts the organization copies of failed and blocked sign-ins
	// still being written (signin_record.go).
	tenantRecords sync.WaitGroup

	st         store.Store
	clock      model.Clock
	throttle   *throttle
	sessionTTL time.Duration
	log        *slog.Logger
	// trustedLoginProxies is installed once before serving and affects only the
	// throttle's address key. Policy, sessions and audit retain the transport peer.
	trustedLoginProxies TrustedLoginProxies
	// exchangeTTLDur and allowedAudiences configure RFC 8693 token exchange
	// (tokenexchange.go); the zero values mean DefaultExchangeTTL and "accept any
	// well-formed target".
	exchangeTTLDur   time.Duration
	allowedAudiences map[string]bool

	// delegation* configure the delegation-handle verifier (delegation.go): the
	// mint TTL, the request-freshness max age, and the future-skew tolerance. Zero
	// values mean the safe defaults (DefaultDelegationTTL / DefaultDelegationMaxAge
	// / DefaultDelegationFutureSkew), set once at boot via SetDelegationPolicy.
	delegationTTLDur         time.Duration
	delegationMaxAgeDur      time.Duration
	delegationFutureSkew     time.Duration
	decisionClaimLifetimeDur time.Duration

	// ceremonyPending holds the in-flight WebAuthn challenges (webauthn.go),
	// built lazily so embedders that never run a ceremony pay nothing.
	ceremonyOnce    sync.Once
	ceremonyPending *ceremonyStore
	// signInPending holds the in-flight passkey sign-in challenges
	// (webauthn_signin.go): reached without a session, so it is bounded.
	signInOnce    sync.Once
	signInPending *ceremonyStore

	// totpSealer seals the RFC 6238 second-factor seeds at rest (totp.go),
	// set once at boot via WithTOTPSeedSealer. nil means enrolment and
	// verification fail closed with ErrNoTOTPSealer — never a silent skip.
	totpSealer     TOTPSeedSealer
	totpFallbackFP fallbackFingerprint
	// freshness is the optional rights-data freshness port (freshness.go), set
	// once at boot via WithFreshnessSource. nil keeps behavior unchanged.
	freshness FreshnessSource
	// totpThrottle is the factor's own verification budget, separate from the
	// password throttle so neither can exhaust the other's window.
	totpThrottle *throttle
	// totpPending holds the in-flight TOTP login challenges and enrolment
	// ceremonies (totp.go), built lazily like the WebAuthn ceremonies.
	totpOnce    sync.Once
	totpPending *totpPendingStore
	// passwordProofs holds, per session, when it last proved the password
	// (password_confirm.go), built lazily like the pending stores.
	proofsOnce     sync.Once
	passwordProofs *passwordProofStore

	// seatPolicy is the retained seat seam (seatcap.go), set once at boot via
	// WithSeatPolicy. Since B10 it is DISPLAY-ONLY: account creation is unlimited
	// in every self-hosted tier whatever is wired here (nil included), and the
	// policy figure only feeds the SeatLimit accessor.
	seatPolicy SeatPolicy

	// loginPolicy is the reserved enterprise login-enforcement capability
	// (login_policy.go): require-SSO + network/IP allow-list over the login
	// surface, set once at boot via WithLoginPolicy. nil means NO enforcement —
	// login behaves exactly as today (the open binary wires nil; the enterprise
	// build injects the closed engine). The cap is a binary packaging decision, so
	// embedders and the test suite are unenforced.
	loginPolicy LoginPolicy

	// loginComponent is the declared login enforcement component state (R5,
	// login_capability.go). The zero value is LoginComponentUnset, which adds no guard.
	loginComponent loginComponentCell

	// agentChecker answers for an agent identity's lifecycle: at token exchange
	// (agent on-behalf-of) and at every use of a credential that acts as an agent
	// (agentstanding.go). Set via SetAgentLifecycleChecker from the composition
	// root (governance module). nil means agent-OBO is unavailable —
	// requested_actor is rejected, and so is a token issued to an agent.
	agentChecker AgentLifecycleChecker

	// groupMapper is the reserved ENTERPRISE capability (U2, groupmap.go):
	// mapping the directory groups an IdP asserts at SSO login to the tenant's own
	// groups, so login-driven membership reconciliation lights up the group→role
	// (MappedRole) and group-subject (S256) machinery. Set once at boot via
	// WithGroupMapper. nil means NO login-time group mapping — the open binary
	// extracts asserted groups (open-core, U1) but never turns them into grants
	// (the honest cap, symmetric with the multi-IdP and login-policy caps). The
	// cap is a binary packaging decision, so embedders and the test suite are
	// unmapped unless they inject one.
	groupMapper GroupMapper

	// adminGrant answers whether a group is the subject of an admin-capable scoped grant
	// (SetAdminGrantProbe). nil asks nothing.
	adminGrant func(ctx context.Context, tenant model.TenantID, groups []string) (bool, error)
	// raisedPerson answers whether the policy, or a grant, lets a person do more than role
	// (SetRaisedPersonProbe). nil asks nothing.
	raisedPerson func(ctx context.Context, tenant model.TenantID, role string, person []Principal) (bool, error)

	// retirementWake wakes the retirement pump after an offboard (retirement.go).
	// nil means no pump is running in this process; the record still waits for one.
	retirementWake func()
	// toReplace is asked right before a removal ends a person's reach, and its answer is
	// kept on the tenant's leaver entry (to_replace.go). nil asks nothing.
	toReplace func(ctx context.Context, tenant model.TenantID, user model.ID) (ToReplace, error)
	// census is the composition census of the store as it opened, for a store
	// wrapped in guards that hide it (retirement.go); nil reads it from st.
	census store.CompositionCensus
	// outsidePresence answers whether a declared outside store exists in this
	// installation (UseOutsidePresence); nil leaves that presence unread.
	outsidePresence store.OutsidePresenceProbe

	// uses is when this process last tried to record each credential's use
	// (recordTokenUse and recordSessionUse), and when it last dropped the
	// expired attempts. Session entries include the observed transport so a
	// browser migration does not leave the previous bearer kind behind.
	uses struct {
		mu     sync.Mutex
		last   map[string]time.Time
		pruned time.Time
	}
}

// NewAuthenticator builds an Authenticator over st. clock may be nil (system
// clock). Login is throttled at 5 failures per 15 minutes on two keys, the
// ACCOUNT and the CLIENT ADDRESS; what each of them then refuses, and what it
// only makes expensive, is the throttle's decision (throttle.go).
func NewAuthenticator(st store.Store, clock model.Clock) *Authenticator {
	if clock == nil {
		clock = model.SystemClock{}
	}
	return &Authenticator{
		st:           st,
		clock:        clock,
		throttle:     newThrottle(5, 15*time.Minute, func() time.Time { return clock.Now().Time() }),
		totpThrottle: newThrottle(totpThrottleFails, totpThrottleWindow, func() time.Time { return clock.Now().Time() }),
		sessionTTL:   DefaultSessionTTL,
		log:          slog.Default(),
	}
}

// Authenticate resolves a bearer credential string to a Principal, or returns
// ErrUnauthenticated. A store that could not be read is not a bad credential: that
// error comes back as the store's own, wrapping store.ErrStoreUnavailable when
// the backend was unreachable, and a caller must not report it as
// ErrUnauthenticated. It resolves in a read-only view, so it is cheap
// on the hot path. Observed token and session use is recorded synchronously
// at most once per credentialUseInterval (per transport for sessions). Session
// bookkeeping takes the directory-writer lock, bounded by a 100 ms context;
// a failed bookkeeping write never refuses an authenticated credential.
func (a *Authenticator) Authenticate(ctx context.Context, token string) (_ Principal, err error) {
	defer func() {
		if err != nil && !errors.Is(err, ErrUnauthenticated) {
			// Not read to its end, so not accepted, whoever asks. When that is because
			// the request's caller went away, it is no refusal to report (abandoned.go).
			DecisionNotMade(ctx)
			return
		}
		decided(ctx) // accepted or refused: the credential was read to its end
	}()
	prefix, selector, secret, ok := ParseToken(token)
	if !ok {
		return Principal{}, ErrUnauthenticated
	}
	switch prefix {
	case PrefixSession:
		return a.authSession(ctx, selector, secret, false)
	case PrefixScopedSession:
		return a.authSession(ctx, selector, secret, true)
	case PrefixToken:
		return a.authToken(ctx, selector, secret)
	default:
		return Principal{}, ErrUnauthenticated
	}
}

// authSession resolves a session credential. scoped is whether the token
// carries the scoped-session prefix; the stored row's scope must agree with it,
// so a token minted for one tenant can never present as account-wide.
func (a *Authenticator) authSession(ctx context.Context, selector, secret string, scoped bool) (Principal, error) {
	var (
		p           Principal
		refusedUser model.ID
		method      sessionLoginMethod
		unconfirmed bool
	)
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		sessions, _, err := as.Sessions().List(ctx, byEq("selector", selector, 1))
		if err != nil {
			return err
		}
		if len(sessions) == 0 {
			return ErrUnauthenticated
		}
		s := sessions[0]
		if !SecretMatches(secret, s.SecretHash) || s.ExpiresAt.Before(a.clock.Now()) {
			return ErrUnauthenticated
		}
		if scoped == s.TenantScope.IsZero() {
			return ErrUnauthenticated
		}
		if s.Revoked || s.DeletedAt != nil {
			if offboardedSessionAttempt(ctx, as, s) {
				refusedUser = s.UserID
			}
			return ErrUnauthenticated
		}
		p, err = a.principalFromSession(ctx, as, s)
		if errors.Is(err, ErrUnauthenticated) && offboardedSessionAttempt(ctx, as, s) {
			refusedUser = s.UserID
		}
		if method = sessionBeganWith(s); err != nil || a.raisedPerson == nil || method == passwordLogin {
			return err
		}
		u, err := as.Users().Get(ctx, s.UserID)
		unconfirmed = err == nil && signInUnconfirmed(u, method)
		return err
	})
	if err != nil {
		if !refusedUser.IsZero() {
			a.recordLoginFailure(ctx, "user:"+refusedUser.String(), "")
		}
		return Principal{}, err
	}
	if unconfirmed {
		if awaits, err := a.raisedAwaitsOwner(ctx, p.UserID, method); err != nil {
			return Principal{}, err
		} else if awaits {
			return Principal{}, ErrUnauthenticated
		}
	}
	p = a.withFreshness(ctx, p)
	a.recordSessionUse(ctx, p.CredID, sessionClientKind(ctx))
	return p, nil
}

// offboardedSessionAttempt reports whether s belongs to a non-superadmin account whose
// active offboard exclusion blocks s (either s is scoped to an offboarded tenant, or s is
// an account-scope session with no remaining active organization). Used only after secret
// verification so normal sign-outs and strangers' guesses write no failed-login audit.
func offboardedSessionAttempt(ctx context.Context, as store.AuthScope, s model.AuthSession) bool {
	if s.UserID.IsZero() {
		return false
	}
	u, err := as.Users().Get(ctx, s.UserID)
	if err != nil || u.IsSuperadmin {
		return false
	}
	standing, err := loadStanding(ctx, as, s.UserID, s.ID)
	if err != nil || len(standing.offboarded) == 0 {
		return false
	}
	if !s.TenantScope.IsZero() {
		_, off := standing.offboarded[s.TenantScope]
		return off
	}
	grants, _, _, err := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
	if err != nil {
		return false
	}
	return standing.blocksSession(s, grants, u.IsSuperadmin)
}

// principalFromSession is the shared, current authority reconstruction for both
// login bearers and a running session's retained launcher credential.
func (a *Authenticator) principalFromSession(ctx context.Context, as store.AuthScope, s model.AuthSession) (Principal, error) {
	if !s.PairingSourceID.IsZero() || s.Revoked || s.DeletedAt != nil || !a.clock.Now().Time().Before(s.ExpiresAt.Time()) {
		return Principal{}, ErrUnauthenticated
	}
	var p Principal
	u, err := as.Users().Get(ctx, s.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Principal{}, ErrUnauthenticated
		}
		return Principal{}, err
	}
	if u.Status != model.StatusActive || u.DeletedAt != nil {
		return Principal{}, ErrUnauthenticated
	}
	if !validPrincipalRef(PrincipalRef{kind: KindUser, credentialID: s.ID, version: s.Version}) {
		return Principal{}, ErrUnauthenticated
	}
	grants, groups, confined, err := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
	if err != nil {
		return Principal{}, err
	}
	standing, err := loadStanding(ctx, as, u.ID, s.ID)
	if err != nil {
		return Principal{}, err
	}
	if standing.blocksSession(s, grants, u.IsSuperadmin) || signInAwaitsOwner(u, grants, sessionBeganWith(s)) {
		return Principal{}, ErrUnauthenticated
	}
	p = newPrincipal(KindUser, u.ID, s.ID, u.IsSuperadmin, u.DisplayName, grants, groups).
		withConfinements(confined).withStanding(standing)
	p.Email = u.Email
	p.PasswordChangeRequired = u.PasswordChangeRequired
	if !s.TenantScope.IsZero() {
		p = p.withSessionScope(s.TenantScope)
	}
	p.AAL = effectiveAAL(s, a.clock.Now())
	p.AMR = s.AMR
	p = p.withCredentialRef(s.Version)
	return p, nil
}

func (a *Authenticator) authToken(ctx context.Context, selector, secret string) (Principal, error) {
	var (
		p           Principal
		used        model.ID
		refusedUser model.ID
	)
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		t, found, err := lookupAPITokenBySelector(ctx, as, selector)
		if err != nil {
			return err
		}
		if !found {
			return ErrUnauthenticated
		}
		used = t.ID
		if !SecretMatches(secret, t.SecretHash) {
			return ErrUnauthenticated
		}
		if t.ExpiresAt != nil {
			now := a.clock.Now()
			switch t.Purpose {
			case WorkSessionCredentialPurpose:
				if workSessionCredentialExpired(*t.ExpiresAt, now) {
					return ErrUnauthenticated
				}
			case CommunicationSessionCredentialPurpose, OrchestrationSessionCredentialPurpose:
				if communicationSessionCredentialExpired(*t.ExpiresAt, now) {
					return ErrUnauthenticated
				}
			default:
				if t.ExpiresAt.Before(now) {
					return ErrUnauthenticated
				}
			}
		}
		if t.Revoked {
			if t.Purpose == "" && !t.IsSuperadmin {
				refusedUser = offboardedTokenAttempt(ctx, as, t)
			}
			return ErrUnauthenticated
		}
		// The two runtime session purposes are ordinary HTTP bearers with
		// separate private ceilings. Every other purpose stays confined to its
		// dedicated protocol path (for example AuthenticatePEP).
		switch t.Purpose {
		case WorkSessionCredentialPurpose:
			var ok bool
			p, ok = workSessionPrincipal(t)
			if !ok {
				return ErrUnauthenticated
			}
		case OrchestrationSessionCredentialPurpose:
			var ok bool
			p, ok = orchestrationSessionPrincipal(t)
			if !ok {
				return ErrUnauthenticated
			}
		case CommunicationSessionCredentialPurpose:
			var ok bool
			p, ok = communicationSessionPrincipal(t)
			if !ok {
				return ErrUnauthenticated
			}
		case "":
			// Continue through ordinary token validation below.
			// Session binding columns are meaningful only under a dedicated runtime
			// purpose. A legacy/ordinary row carrying any of them is malformed, not
			// a broad role token that also happens to prove a session.
			if t.SessionRef != "" || !t.WorkspaceID.IsZero() || t.SessionRunRef != "" ||
				t.SessionFence != 0 {
				return ErrUnauthenticated
			}
			p = newPrincipal(KindToken, t.UserID, t.ID, t.IsSuperadmin, t.Name, nil, nil)
			if p, err = withTokenStanding(ctx, as, p, t); err != nil {
				if errors.Is(err, ErrUnauthenticated) && !t.IsSuperadmin {
					refusedUser = offboardedTokenAttempt(ctx, as, t)
				}
				return err
			}
			// A token-exchanged (delegated) token carries its audience binding and the
			// principal it acts for, so a resource server can enforce confused-deputy
			// protection (RFC 8707) and the audit trail can attribute the delegation.
			if t.Audience != "" {
				p.audiences = strings.Split(t.Audience, "\n")
			}
			p.actAs = t.ActAsUserID
			p.stepUpOwed = t.StepUpOwed
			// Agent-OBO: the token acts as its agent; mirror the MCP AgentIdentity precedent.
			if t.AgentRef != "" {
				p = p.WithAgentIdentity(t.AgentRef)
			}
		default:
			return ErrUnauthenticated
		}
		if p.agents, err = agentsBehindToken(ctx, as, t); err != nil {
			return err
		}
		if !validPrincipalRef(PrincipalRef{kind: KindToken, credentialID: t.ID, version: t.Version}) {
			return ErrUnauthenticated
		}
		// Generic delegated/act-as/audience tokens stay on the historical bearer
		// path and do not expose the reusable evidence handle. A canonical
		// agent-OBO token is the one exception: its agent identity is the subject
		// K3 authorizes, its verb scope exactly matches its stored role, and it has
		// no act-as or audience ambiguity. The communication kernel separately
		// revalidates the current Agent/lifecycle/channel facts before any effect.
		if t.Purpose == "" && tokenCarriesDelegationBinding(t) &&
			!principalEvidenceAgentOBOToken(t) {
			return nil
		}
		p = p.withCredentialRef(t.Version)
		return nil
	})
	if err != nil {
		if !refusedUser.IsZero() {
			a.recordLoginFailure(ctx, "user:"+refusedUser.String(), "")
		}
		return Principal{}, err
	}
	if err := a.agentsMayAct(ctx, p.agents); err != nil {
		return Principal{}, err
	}
	a.recordTokenUse(ctx, used)
	return p, nil
}

// offboardedTokenAttempt returns the offboarded user ID (owner or act-as subject) when
// an ordinary non-superadmin API token is rejected due to an active offboard exclusion.
func offboardedTokenAttempt(ctx context.Context, as store.AuthScope, t model.APIToken) model.ID {
	for _, uid := range []model.ID{t.ActAsUserID, t.UserID} {
		if uid.IsZero() {
			continue
		}
		standing, err := loadStanding(ctx, as, uid, "")
		if err != nil || len(standing.offboarded) == 0 {
			continue
		}
		if _, off := standing.offboarded[t.BoundTenantID]; off {
			return uid
		}
		orgs, err := signInOrganizations(ctx, as, uid, "", "")
		if err == nil && len(orgs) == 0 {
			return uid
		}
	}
	return ""
}

// credentialUseInterval is how often this process tries to record one credential's
// use: the first authentication writes, later ones at most once a minute, whether
// the write succeeded or not, so neither a busy credential nor a store that
// refuses the write costs a write and a log line per request.
const credentialUseInterval = time.Minute

// recordTokenUse stamps token id's last use after it authenticated. A failure is
// logged, not returned: the bearer has proved itself, and a bookkeeping write
// must not turn that into a refusal or a store error for the request.
// ponytail: synchronous on the request path once a minute per token; move it off
// the request if writer contention ever shows in token authentication latency.
func (a *Authenticator) recordTokenUse(ctx context.Context, id model.ID) {
	now := a.clock.Now()
	if !a.claimCredentialUse(id.String(), now.Time()) {
		return
	}
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		return as.RecordAPITokenUse(ctx, id, now)
	}); err != nil {
		a.log.Warn("auth: recording API token use", "token", id.String(), "err", err)
	}
}

// recordSessionUse applies the same non-authoritative bookkeeping rule to a
// human session, including the transport observed for this authentication.
func (a *Authenticator) recordSessionUse(ctx context.Context, id model.ID, clientKind string) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	now := a.clock.Now()
	if !a.claimCredentialUse(id.String()+"\x00"+clientKind, now.Time()) {
		return
	}
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		return as.RecordAuthSessionUse(ctx, id, now, clientKind)
	}); err != nil {
		a.log.Warn("auth: recording session use", "session", id.String(), "err", err)
	}
}

// claimCredentialUse reports whether this call records key's use now: its last
// attempt is at least credentialUseInterval old, or unknown. Once an interval it
// drops old attempts, so the map stays bounded to recently used credentials.
func (a *Authenticator) claimCredentialUse(key string, now time.Time) bool {
	a.uses.mu.Lock()
	defer a.uses.mu.Unlock()
	if at, ok := a.uses.last[key]; ok {
		if age := now.Sub(at); age >= 0 && age < credentialUseInterval {
			return false
		}
	}
	if a.uses.last == nil || now.Sub(a.uses.pruned) >= credentialUseInterval {
		for other, at := range a.uses.last {
			if now.Sub(at) >= credentialUseInterval {
				delete(a.uses.last, other)
			}
		}
		if a.uses.last == nil {
			a.uses.last = make(map[string]time.Time)
		}
		a.uses.pruned = now
	}
	a.uses.last[key] = now
	return true
}

func tokenCarriesDelegationBinding(t model.APIToken) bool {
	return t.Scope != "" || !t.ParentTokenID.IsZero() || t.Audience != "" ||
		!t.ActAsUserID.IsZero() || t.AgentRef != ""
}

// principalEvidenceAgentOBOToken recognizes the product token-exchange shape
// that represents one agent as itself. Scope is stored canonically by
// ExchangeToken; requiring exact role/scope parity prevents a hand-written or
// corrupted row from presenting an editor role under a read-only delegation.
// Act-as and audience-bound credentials remain excluded because either adds a
// second possible authority subject/target interpretation.
func principalEvidenceAgentOBOToken(t model.APIToken) bool {
	if t.Purpose != "" || t.AgentRef == "" || !validRuntimeAgentIdentity(t.AgentRef) ||
		!validPrincipalEvidenceTenant(t.BoundTenantID) || !validPrincipalEvidenceID(t.UserID) ||
		!IsRole(t.Role) || t.Role == RoleOwner ||
		!t.ActAsUserID.IsZero() || t.Audience != "" {
		return false
	}
	return t.Scope == canonicalAgentScope(t.Role)
}

// canonicalAgentScope is the scope stored on a token of role that represents one agent as
// itself: the verbs the role holds. It is never empty.
func canonicalAgentScope(role string) string {
	return strings.Join(scopeForTier(verbTierForRole(role)), " ")
}

// lookupAPITokenBySelector is the shared selector lookup for ordinary and PEP
// token authentication. Secret verification stays in the caller so both paths
// use SecretMatches for the same constant-time comparison.
func lookupAPITokenBySelector(
	ctx context.Context,
	as store.AuthScope,
	selector string,
) (model.APIToken, bool, error) {
	tokens, _, err := as.Tokens().List(ctx, byEq("selector", selector, 1))
	if err != nil {
		return model.APIToken{}, false, err
	}
	if len(tokens) == 0 {
		return model.APIToken{}, false, nil
	}
	return tokens[0], true, nil
}

// loadGrants reads a user's full membership set (every tenant it may act in),
// then folds in the directory groups: their SCIM group→role mappings AND (S256)
// the group identities themselves, so the principal can be a subject of a
// group-scoped grant.
//
// It returns two maps, both keyed by tenant: the resolved role per tenant, and
// the group ids the user is a GATED member of per tenant (the user's direct
// groups plus every group they are nested under — loadGroupClosure). The second
// is the subject-side hierarchy S256 materializes: each id becomes a Cedar
// `Group::"<id>"` principal parent (buildPrincipalEntity). PeopleOfGroup answers the same
// question from the group's side, and the two must agree.
//
// THE PER-TENANT GATE: a group ELEVATES an existing direct membership, it never
// grants base membership. An ordinary user without a direct membership gains
// neither an elevated role nor a group identity. A verified superadmin is already
// admitted as an owner and keeps its stored group subjects, so an authored forbid
// also restricts that user on legacy routes. This is the group-mapping gate: an IdP
// roster push can widen a role (or make a member a grant subject) only where a
// tenant operator already admitted the user, and it can never widen the role
// DOWN (a higher direct role wins). MappedRole elevation still requires a direct
// membership, including for a superadmin. A token principal is given
// nothing from here: its single bound grant is the one it was issued with, least
// privilege, ceiling-checked at issue time. The roles and the groups of its person
// only limit it (currentTokenRole, membershipsOf).
func loadGrants(ctx context.Context, as store.AuthScope, userID model.ID, superadmin bool) (map[model.TenantID]string, map[model.TenantID][]string, map[model.TenantID]model.ID, error) {
	ms, err := drainList(ctx, as.Memberships().List, byEq("user_id", userID.String(), 0))
	if err != nil {
		return nil, nil, nil, err
	}
	g := make(map[model.TenantID]string, len(ms))
	// a workspace-scoped membership (WorkspaceID != zero) CONFINES the principal to
	// that workspace in the tenant. There is exactly one membership row per (user, tenant)
	// (the auth store's unique key excludes workspace_id), so a tenant maps to at most one
	// confinement. A group's MappedRole may elevate the ROLE below, but never the
	// confinement (which is a property of the direct membership, not the group).
	var confined map[model.TenantID]model.ID
	for _, m := range ms {
		if IsRole(m.Role) {
			g[m.TargetTenantID] = m.Role
		}
		if !m.WorkspaceID.IsZero() {
			if confined == nil {
				confined = make(map[model.TenantID]model.ID, 1)
			}
			confined[m.TargetTenantID] = m.WorkspaceID
		}
	}
	rows, err := drainList(ctx, as.GroupMembers().List, byEq("user_id", userID.String(), 0))
	if err != nil {
		return nil, nil, nil, err
	}
	cache := make(map[model.ID]*model.UserGroup, len(rows)) // each group resolved once per call
	// The prefill only warms this cache: resolved identically either way; an absent id stays deny-closed nil.
	if err := prefillGroupCache(ctx, as, cache, rows); err != nil {
		return nil, nil, nil, err
	}
	var subjectGroups map[model.TenantID][]string // S256: gated group memberships → principal Group:: parents
	seen := map[model.ID]bool{}                   // a group is carried once even via several nesting paths
	for _, r := range rows {
		grp, err := groupByID(ctx, as, cache, r.GroupID)
		if err != nil {
			return nil, nil, nil, err
		}
		if grp == nil {
			continue // dangling member row (its group is gone): grants nothing
		}
		// Group membership alone never admits an ordinary user. Superadmins keep
		// their stored subjects without a direct membership; mapped roles below
		// still require one. The flag comes from the caller's stored user row.
		cur, member := g[grp.TargetTenantID]
		if !member && !superadmin {
			continue
		}
		// S256: the user is a GATED member of this group, so carry the group — and
		// every group it is nested under — as principal subjects, so a scoped grant
		// whose subject is the group (or any ancestor) matches. The closure stays
		// within grp.TargetTenantID (a parent edge crossing tenants is refused at
		// set time and skipped here), so the single gate check above covers it.
		mapped, e := loadGroupClosure(ctx, as, cache, grp, seen, &subjectGroups)
		if e != nil {
			return nil, nil, nil, e
		}
		// MappedRole elevation — semantics UNCHANGED: a mapped group raises an
		// existing direct membership to the max, it never grants base membership.
		// Nesting does NOT inherit a parent's MappedRole (a nested group is a
		// subject relationship, not a role grant); only the directly-named group's
		// own mapping elevates, exactly as before S256.
		if member && IsRole(mapped) && RoleRank(mapped) > RoleRank(cur) {
			g[grp.TargetTenantID] = mapped
		}
	}
	if err := loadDepartmentSubjects(ctx, as, g, confined, cache, &subjectGroups, func(grp *model.UserGroup) error {
		_, err := loadGroupClosure(ctx, as, cache, grp, seen, &subjectGroups)
		return err
	}); err != nil {
		return nil, nil, nil, err
	}
	if err := loadFiledDepartmentSubjects(ctx, as, cache, &subjectGroups); err != nil {
		return nil, nil, nil, err
	}
	return g, subjectGroups, confined, nil
}

// membershipsOf reads, once, what the memberships of people say of them now, by tenant: the
// role each of them has, the groups they are in, for a credential that speaks for them
// without being in their groups (Principal.RestrictingGroupsIn), and the workspace they are
// confined to. The groups and the workspace are those of tenant alone, or of every one when
// tenant is zero.
//
// The groups come from loadGrants as a session's do, nesting and departments included, but
// whether a person is still a member is not asked: that gate keeps a group from granting to
// an outsider, and what a group forbids must not lapse with a membership row while the
// credential lives on. Two people confined to different workspaces of a tenant have no place
// there to act together: ErrUnauthenticated.
func membershipsOf(ctx context.Context, as store.AuthScope, tenant model.TenantID, people ...model.ID) (map[model.ID]map[model.TenantID]string, map[model.TenantID][]string, map[model.TenantID]model.ID, error) {
	roles := map[model.ID]map[model.TenantID]string{}
	var groups map[model.TenantID][]string
	confined := map[model.TenantID]model.ID{}
	for i, person := range people {
		if person.IsZero() || slices.Contains(people[:i], person) {
			continue
		}
		held, theirs, places, err := loadGrants(ctx, as, person, true)
		if err != nil {
			return nil, nil, nil, err
		}
		roles[person] = held
		for at, ids := range theirs {
			if !tenant.IsZero() && at != tenant {
				continue
			}
			for _, id := range ids {
				addSubject(&groups, at, id)
			}
		}
		for at, workspace := range places {
			if !tenant.IsZero() && at != tenant {
				continue
			}
			if other, placed := confined[at]; placed && other != workspace {
				return nil, nil, nil, ErrUnauthenticated
			}
			confined[at] = workspace
		}
	}
	return roles, groups, confined, nil
}

// A DEPARTMENT IS ALSO A SUBJECT BY ITS OWN ID. A grant may name a department directly
// (subject_kind "department", its workspace id), whether or not a group is filed in it: a
// department made in the console has people placed in it by their membership and no group
// at all. So the ids of the departments a person is in are carried among their group
// subjects, beside the groups: each one becomes a Cedar principal parent as a group does
// (the projection renders a department subject on that parent), and nothing else changes.
// Department and group ids are both server-minted ids of one space, so neither names the
// other. A person is in a department, and in every department above it, when their
// membership is confined to it (loadDepartmentSubjects) or a group they are a subject of is
// filed in it (loadFiledDepartmentSubjects); the organization (the tenant's default
// workspace) is no department and is never carried.

// addSubject carries id among the subjects of tenant once.
func addSubject(out *map[model.TenantID][]string, tenant model.TenantID, id string) {
	if *out == nil {
		*out = map[model.TenantID][]string{}
	}
	if !slices.Contains((*out)[tenant], id) {
		(*out)[tenant] = append((*out)[tenant], id)
	}
}

// loadFiledDepartmentSubjects carries, for every group a person is a subject of that is filed
// in a department, that department and every department above it, the deepest first: whoever
// asks which department is nearest finds one before those above it. Without the auth view's
// department-lineage capability it fails, as loadDepartmentSubjects does: what is forbidden
// to the department would be lost with it.
func loadFiledDepartmentSubjects(ctx context.Context, as store.AuthScope, cache map[model.ID]*model.UserGroup, out *map[model.TenantID][]string) error {
	type place struct {
		tenant    model.TenantID
		workspace model.ID
	}
	var places []place
	for tenant, ids := range *out {
		for _, id := range ids {
			grp, cached := cache[model.ID(id)]
			if !cached || grp == nil || grp.WorkspaceID.IsZero() || grp.TargetTenantID != tenant {
				continue
			}
			places = append(places, place{tenant, grp.WorkspaceID})
		}
	}
	if len(places) == 0 {
		return nil
	}
	tree, ok := as.(store.AuthDepartmentLineageScope)
	if !ok {
		return errDepartmentTreeUnavailable
	}
	type department struct {
		id    model.ID
		depth int
	}
	found := map[model.TenantID][]department{}
	for _, at := range places {
		lineage, err := tree.ReadDepartmentLineage(ctx, at.tenant, at.workspace)
		if err != nil {
			return err
		}
		for i, id := range lineage {
			found[at.tenant] = append(found[at.tenant], department{id, len(lineage) - i})
		}
	}
	for tenant, departments := range found {
		slices.SortStableFunc(departments, func(a, b department) int { return b.depth - a.depth })
		for _, d := range departments {
			addSubject(out, tenant, d.id.String())
		}
	}
	return nil
}

// loadDepartmentSubjects makes a person whose membership is confined to a department a
// subject of the grants made to that department and to the departments above it.
// A department is its workspace and the user groups filed in it (cmd/olivares reach.go), so
// the groups filed in the department or in one of its ancestors, and the groups they nest
// under, become the person's group subjects, exactly as a gated member's own groups do
// (S256): each one is a Cedar Group:: principal parent, so a grant or a forbid on it applies.
//
// Grants reach down the department tree, never up or across: a group filed in a department
// below the person's, or in a sibling, is not theirs. The organization (the tenant's default
// workspace, which the department tree hangs from) is no department: a group placed there is
// a subject of nobody through this walk. Only the subject relation is given; a
// filed group's mapped role never raises the person's role, which stays their membership's.
// The confinement itself is untouched: the person still acts only within their department,
// and the tree is read on every authentication, so a move out of the department or a group
// taken out of it ends the subjects on the next request.
//
// The department tree lives in the business tenant, so this needs the auth view's
// department-lineage capability; without it a confined principal is not built at all
// (failing closed), because building it without its department's forbids would widen it.
//
// The two loaders of a person's groups, loadGrants for a request and
// loadPrincipalEvidenceGrants for its evidence, both read the departments here, so neither
// sees a person outside a department the other sees them in. carry adds a filed group and
// the groups it nests under, each loader by its own rule for a broken row.
func loadDepartmentSubjects(ctx context.Context, as store.AuthScope, roles map[model.TenantID]string, confined map[model.TenantID]model.ID, cache map[model.ID]*model.UserGroup, out *map[model.TenantID][]string, carry func(*model.UserGroup) error) error {
	if len(confined) == 0 {
		return nil
	}
	tree, ok := as.(store.AuthDepartmentLineageScope)
	if !ok {
		return errDepartmentTreeUnavailable
	}
	for tenant, department := range confined {
		if _, member := roles[tenant]; !member {
			continue // the confinement of a membership that admits no role admits nothing
		}
		lineage, err := tree.ReadDepartmentLineage(ctx, tenant, department)
		if err != nil {
			return err
		}
		for _, place := range lineage {
			// The department itself, by its id: a grant made to it reaches its people.
			addSubject(out, tenant, place.String())
			filed, err := drainList(ctx, as.Groups().List, byEq("workspace_id", place.String(), 0))
			if err != nil {
				return err
			}
			for i := range filed {
				grp := &filed[i]
				if grp.TargetTenantID != tenant {
					continue // a place is a workspace of one tenant; a group of another is not filed in it
				}
				if _, cached := cache[grp.ID]; !cached {
					cache[grp.ID] = grp
				}
				if err := carry(grp); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// errDepartmentTreeUnavailable: the auth view cannot read the department tree a membership
// or a group is placed in.
var errDepartmentTreeUnavailable = errors.New("auth: the department tree is unavailable")

// accountStanding is what an account's tenant exclusions say about its
// principal: the tenants it, or the session being resolved, is excluded from,
// the tenants that suspended it, the tenants that offboarded it, and the
// authorization epoch at which each tenant last retired it.
type accountStanding struct {
	excluded   map[model.TenantID]struct{}
	suspended  map[model.TenantID]struct{}
	offboarded map[model.TenantID]struct{}
	floors     map[model.TenantID]int64
}

// blocksSession reports whether the account's suspensions or offboardings leave
// the sign-in session nothing to authenticate to:
//   - a session scoped to a tenant that suspended or offboarded the account;
//   - an account-scope session of a non-superadmin with at least one active
//     suspension or offboard exclusion and no remaining active, non-excluded
//     organization membership.
//
// A person still admitted to another organization keeps their account-scope
// session there; an account with no suspensions or offboardings (including a
// fresh deployment account or a session-only ExclusionSession) is not blocked.
// A superadmin's account session keeps its system role and is refused per tenant.
func (s accountStanding) blocksSession(session model.AuthSession, grants map[model.TenantID]string, superadmin bool) bool {
	if len(s.suspended) == 0 && len(s.offboarded) == 0 {
		return false
	}
	if !session.TenantScope.IsZero() {
		if _, suspended := s.suspended[session.TenantScope]; suspended {
			return true
		}
		_, offboarded := s.offboarded[session.TenantScope]
		return offboarded
	}
	if superadmin {
		return false
	}
	for tenant := range grants {
		if _, suspended := s.suspended[tenant]; suspended {
			continue
		}
		if _, offboarded := s.offboarded[tenant]; offboarded {
			continue
		}
		return false
	}
	return true
}

// loadStanding reads the account's tenant exclusions. session is the session
// being resolved, or zero: a session exclusion removes only that session from
// its tenant. An exclusion of a kind this build does not know excludes.
func loadStanding(ctx context.Context, as store.AuthScope, userID, session model.ID) (accountStanding, error) {
	rows, err := drainList(ctx, as.TenantExclusions().List, byEq("user_id", userID.String(), 0))
	if err != nil {
		return accountStanding{}, err
	}
	var st accountStanding
	exclude := func(tenant model.TenantID) {
		if st.excluded == nil {
			st.excluded = map[model.TenantID]struct{}{}
		}
		st.excluded[tenant] = struct{}{}
	}
	offboard := func(tenant model.TenantID) {
		exclude(tenant)
		if st.offboarded == nil {
			st.offboarded = map[model.TenantID]struct{}{}
		}
		st.offboarded[tenant] = struct{}{}
	}
	for _, x := range rows {
		switch x.Kind {
		case model.ExclusionOffboard:
			if x.RetiredEpoch != nil {
				if st.floors == nil {
					st.floors = map[model.TenantID]int64{}
				}
				if floor, ok := st.floors[x.TargetTenantID]; !ok || *x.RetiredEpoch > floor {
					st.floors[x.TargetTenantID] = *x.RetiredEpoch
				}
			}
			if x.InForce() {
				offboard(x.TargetTenantID)
			}
		case model.ExclusionSession:
			if !session.IsZero() && x.SessionID == session {
				exclude(x.TargetTenantID)
			}
		case model.ExclusionSuspend:
			exclude(x.TargetTenantID)
			if st.suspended == nil {
				st.suspended = map[model.TenantID]struct{}{}
			}
			st.suspended[x.TargetTenantID] = struct{}{}
		default:
			offboard(x.TargetTenantID)
		}
	}
	return st, nil
}

// currentTokenRole is the role an ordinary bound token acts with now: the one it was issued
// with, and never above what each of its people, its owner and the person it acts for, has in
// its tenant at this moment (roles, from membershipsOf). A token is a person's authority lent
// to a program, so it ends where theirs does: whoever lowers them, and however (another
// administrator, a group, the organization's directory), lowers the tokens they made before
// with the next request. Raising them again gives a token back the role it was issued with and
// no more.
//
// Nothing is left to a token whose person has no role in the tenant or no active account, nor
// where neither of two roles covers the other (a member and a viewer): ErrUnauthenticated. A
// superadmin account holds the owner's role in every tenant, with or without a membership. A
// token that belongs to nobody (a system token) keeps the role it was issued with.
func currentTokenRole(ctx context.Context, as store.AuthScope, t model.APIToken, roles map[model.ID]map[model.TenantID]string) (string, error) {
	role := t.Role
	if t.BoundTenantID.IsZero() || !IsRole(role) {
		return "", ErrUnauthenticated
	}
	for person, held := range roles {
		u, err := as.Users().Get(ctx, person)
		if errors.Is(err, store.ErrNotFound) {
			return "", ErrUnauthenticated
		}
		if err != nil {
			return "", err
		}
		if u.Status != model.StatusActive || u.DeletedAt != nil {
			return "", ErrUnauthenticated
		}
		if u.IsSuperadmin {
			continue
		}
		if role = lowerRole(held[t.BoundTenantID], role); role == "" {
			return "", ErrUnauthenticated
		}
	}
	return role, nil
}

// directMembershipRole is the role a user holds directly in tenant, without any
// directory-group elevation. It decides APIToken.GroupDerivedRole at issue.
func directMembershipRole(ctx context.Context, as store.AuthScope, userID model.ID, tenant model.TenantID) (string, bool, error) {
	rows, err := drainList(ctx, as.Memberships().List, byEq("user_id", userID.String(), 0))
	if err != nil {
		return "", false, err
	}
	for _, membership := range rows {
		if membership.TargetTenantID == tenant && IsRole(membership.Role) {
			return membership.Role, true, nil
		}
	}
	return "", false, nil
}

// withTokenMembership gives an ordinary token what the memberships of its people, its owner
// and the person it acts for, say now: the role it acts with (currentTokenRole), the workspace
// it is confined to (ConfinedWorkspaceIn) and the groups that bind it (RestrictingGroupsIn),
// which it is not in. It is the only place that gives an ordinary bound token a role, so one
// that did not pass here has none. A bound token takes them in its tenant; a superadmin's
// keeps the system role and takes the other two in every tenant. They are read at each use, so
// lowering or confining a person, or a group the organization restricts, reaches the tokens
// issued before, and undoing it gives them back as they were. Two people confined to different
// workspaces leave the token no place to act, and it authenticates nothing. A token whose
// people cannot be read is refused, not served without what limits them.
func withTokenMembership(ctx context.Context, as store.AuthScope, p Principal, t model.APIToken) (Principal, error) {
	tenant := t.BoundTenantID
	if t.IsSuperadmin {
		tenant = ""
	}
	roles, groups, confined, err := membershipsOf(ctx, as, tenant, t.UserID, t.ActAsUserID)
	if err != nil {
		return Principal{}, err
	}
	if !t.IsSuperadmin {
		role, err := currentTokenRole(ctx, as, t, roles)
		if err != nil {
			return Principal{}, err
		}
		p.grants = map[model.TenantID]string{tenant: role}
	}
	return p.withConfinements(confined).withRestrictingGroups(groups), nil
}

// withTokenStanding applies the owner's standing to an ordinary token
// principal: a token bound to a tenant that excludes its owner carries nothing
// there, and the owner's floor in that tenant travels with it, beside what its people's
// memberships say (withTokenMembership).
//
// A token bound to a tenant that has suspended its owner, or the person it acts
// for, authenticates nothing (ErrUnauthenticated): the self-only routes ask for
// no grant, so a token that only lost its grant would still answer them. The
// token is kept, not revoked, so lifting the suspension gives it back as it was.
func withTokenStanding(ctx context.Context, as store.AuthScope, p Principal, t model.APIToken) (Principal, error) {
	p, err := withTokenMembership(ctx, as, p, t)
	if err != nil {
		return Principal{}, err
	}
	if t.IsSuperadmin {
		// A superadmin token keeps the system role, as its holder's account session
		// does, but carries the tenants that suspended the holder, so the API edge
		// refuses it there (Principal.SuspendedFrom). Exclusions are not applied.
		if t.UserID.IsZero() {
			return p, nil
		}
		standing, err := loadStanding(ctx, as, t.UserID, "")
		if err != nil {
			return Principal{}, err
		}
		return p.withSuspensions(standing), nil
	}
	if !t.ActAsUserID.IsZero() && t.ActAsUserID != t.UserID {
		subject, err := loadStanding(ctx, as, t.ActAsUserID, "")
		if err != nil {
			return Principal{}, err
		}
		if _, suspended := subject.suspended[t.BoundTenantID]; suspended {
			return Principal{}, ErrUnauthenticated
		}
		if _, offboarded := subject.offboarded[t.BoundTenantID]; offboarded {
			return Principal{}, ErrUnauthenticated
		}
	}
	if t.UserID.IsZero() {
		return p, nil
	}
	standing, err := loadStanding(ctx, as, t.UserID, "")
	if err != nil {
		return Principal{}, err
	}
	if _, suspended := standing.suspended[t.BoundTenantID]; suspended {
		return Principal{}, ErrUnauthenticated
	}
	if _, offboarded := standing.offboarded[t.BoundTenantID]; offboarded {
		return Principal{}, ErrUnauthenticated
	}
	return p.withStanding(standing), nil
}

// groupByID resolves a group id through a per-call cache (each group is fetched
// at most once). A missing group caches and returns nil (a dangling edge grants
// nothing — deny-closed), distinguishing "resolved to absent" from "not yet
// looked up".
func groupByID(ctx context.Context, as store.AuthScope, cache map[model.ID]*model.UserGroup, id model.ID) (*model.UserGroup, error) {
	if grp, cached := cache[id]; cached {
		return grp, nil
	}
	got, err := as.Groups().Get(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		cache[id] = nil
		return nil, nil
	case err != nil:
		return nil, err
	default:
		cache[id] = &got
		return &got, nil
	}
}

// prefillGroupCache warms groupByID's per-call cache with batched reads: the
// direct groups of the member rows in one pass, then their parents level by
// level (one IN query per level, chunked at 500 ids so the placeholder count
// stays under every backend's variable limit). The read SET is identical to
// what the uncached walk performed — including the cross-tenant parent the
// closure reads before it refuses the chain.
func prefillGroupCache(ctx context.Context, as store.AuthScope, cache map[model.ID]*model.UserGroup, rows []model.UserGroupMember) error {
	var frontier []model.ID
	queued := map[model.ID]bool{}
	for _, r := range rows {
		if !queued[r.GroupID] {
			queued[r.GroupID] = true
			frontier = append(frontier, r.GroupID)
		}
	}
	for len(frontier) > 0 {
		if err := groupsByIDs(ctx, as, cache, frontier); err != nil {
			return err
		}
		var next []model.ID
		for _, id := range frontier {
			if grp := cache[id]; grp != nil && !grp.ParentGroupID.IsZero() && !queued[grp.ParentGroupID] {
				queued[grp.ParentGroupID] = true
				next = append(next, grp.ParentGroupID)
			}
		}
		frontier = next
	}
	return nil
}

// groupsByIDs resolves one id set in chunks of 500, writing every outcome into
// cache: the group under its id, or nil for one that does not exist.
func groupsByIDs(ctx context.Context, as store.AuthScope, cache map[model.ID]*model.UserGroup, ids []model.ID) error {
	const chunk = 500
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		grps, _, err := as.Groups().List(ctx, model.Query{
			Filters: []model.Filter{{Column: model.ColID, Op: model.OpIn, Value: part}},
			Limit:   len(part),
		})
		if err != nil {
			return err
		}
		got := make(map[model.ID]bool, len(grps))
		for _, grp := range grps {
			grp := grp
			cache[grp.ID] = &grp
			got[grp.ID] = true
		}
		for _, id := range part {
			if !got[id] {
				cache[id] = nil
			}
		}
	}
	return nil
}

// loadGroupClosure records grp and every group it is nested under (following
// ParentGroupID, S256) as principal subjects in *out, keyed by tenant, and
// returns grp's OWN MappedRole (only the directly-named group elevates; nesting
// is a subject relationship, not a role grant). The walk is bounded and
// cycle-safe (the shared `seen` set also dedupes a group reached through several
// children), and never leaves grp's tenant: a parent edge that crosses tenants
// (or dangles) ends the chain (deny-closed). The caller has already applied the
// per-tenant gate to grp.TargetTenantID, which — because the closure stays in
// that tenant — covers every group it adds.
func loadGroupClosure(ctx context.Context, as store.AuthScope, cache map[model.ID]*model.UserGroup, grp *model.UserGroup, seen map[model.ID]bool, out *map[model.TenantID][]string) (string, error) {
	tenant := grp.TargetTenantID
	mappedRole := grp.MappedRole
	for cur := grp; cur != nil; {
		if seen[cur.ID] {
			break // already carried (a shared ancestor or a cycle) — stop
		}
		seen[cur.ID] = true
		if *out == nil {
			*out = map[model.TenantID][]string{}
		}
		(*out)[tenant] = append((*out)[tenant], cur.ID.String())
		if cur.ParentGroupID.IsZero() {
			break
		}
		parent, err := groupByID(ctx, as, cache, cur.ParentGroupID)
		if err != nil {
			return "", err
		}
		// A parent that is gone, or that lives in another tenant, ends the chain:
		// nesting never crosses the tenant the gate was checked against.
		if parent == nil || parent.TargetTenantID != tenant {
			break
		}
		cur = parent
	}
	return mappedRole, nil
}

// Login validates an email/password and, on success, mints a server-side session
// and returns its token (shown once). It is throttled per account and per client
// address, and runs an argon2id verification even for an unknown email so timing
// cannot reveal which accounts exist. Failed attempts and lockouts are recorded to
// the audit ledger. ip is the transport peer, which is the only address this
// engine observed for itself.
//
// A caller that abandons the request while the throttle is holding the attempt
// gets the context's error back, so the attempt can be reported rather than lost.
// An attempt whose password the server had no room to check gets ErrAuthBusy.
func (a *Authenticator) Login(ctx context.Context, emailRaw, password, ip string) (string, model.AuthSession, error) {
	res, err := a.LoginFrom(ctx, emailRaw, password, ip, nil)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	if res.RequiresMFA() {
		if res.MFAEnrolmentRequired {
			return "", model.AuthSession{}, ErrTOTPEnrolmentRequired
		}
		return "", model.AuthSession{}, ErrTOTPRequired
	}
	return res.Token, res.Session, nil
}

// LoginFrom performs Login with all X-Forwarded-For values in received order.
// A configured trusted peer may supply the throttle address; ip remains the
// transport peer for network policy, session provenance and audit.
func (a *Authenticator) LoginFrom(ctx context.Context, emailRaw, password, ip string, forwarded []string) (LoginResult, error) {
	email := normalizeEmail(emailRaw)
	accountKey, addressKey := "email:"+email, "ip:"+a.trustedLoginProxies.clientAddress(ip, forwarded)

	// One question, asked once: the throttle reads both keys together, says what
	// this attempt is worth, and records the admission in the same locked step
	// (throttle.go). Nothing about the account of record is known yet, and nothing
	// here needs it.
	verdict, wait := a.throttle.decide(accountKey, addressKey)
	if verdict == loginRefuse {
		return LoginResult{}, ErrLockedOut
	}
	// And one outcome, reported exactly once however this attempt ends. Abandoned is
	// the honest default for every return that reaches no VERDICT on the password:
	// the early ones below, where the credential was never read, and equally a
	// require-SSO refusal or a session that could not be minted AFTER a password
	// that matched. None of them accuses the account or absolves it. The defer
	// releases the admission even if the path below panics.
	outcome := loginAbandoned
	defer func() { a.throttle.record(accountKey, addressKey, verdict, outcome) }()

	// network allow-list. Refuse a peer outside the configured CIDR list
	// BEFORE any credential work (cheap, deny-closed, no account oracle: an IP block
	// reveals nothing about which accounts exist). A nil login policy (the open build /
	// a test embedder) is a no-op, so this is byte-identical to today there. It runs
	// before the delay so a peer that may not log in at all never waits for one.
	attempt, err := a.beginLogin(ctx, ip)
	if err != nil {
		return LoginResult{}, err
	}

	// A tripped address makes an unproven attempt expensive instead of impossible.
	// Charged before the store read and the hash, so the attacker pays it and the
	// engine does not, and charged whatever account the attempt names, so it tells
	// a caller nothing about which accounts exist.
	if verdict == loginDelay {
		if err := a.throttle.waitOut(ctx, wait); err != nil {
			return LoginResult{}, err
		}
	}

	// Phase 1 — read the user in a READ-only transaction. The argon2id verify must
	// NOT run inside a write transaction: on the single-connection SQLite engine
	// that would hold the one writer for the whole hash, serializing the engine
	// under login load (a DoS amplifier).
	var user model.User
	var found bool
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		users, _, err := as.Users().List(ctx, byEq("email", email, 1))
		if err != nil {
			return err
		}
		if len(users) > 0 {
			user, found = users[0], true
		}
		return nil
	}); err != nil {
		return LoginResult{}, err
	}

	// Phase 2 — verify with NO transaction held. Always spend argon2 time (a dummy
	// hash on the unknown / SSO-only / inactive path) so timing cannot reveal
	// which accounts exist. Both paths are the one call, so a busy server answers
	// both alike too.
	known := found && user.PasswordHash != "" && user.Status == model.StatusActive
	encoded := user.PasswordHash
	if !known {
		encoded = dummyHash()
	}
	match, err := checkPassword(ctx, password, encoded)
	if err != nil {
		return LoginResult{}, err // the password was not read: the outcome stays abandoned
	}
	authed := known && match

	// Phase 3 — short write transaction only (no argon2 inside).
	if authed {
		var admitErr error
		if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
			admitErr = loginAdmitted(ctx, as, user, user.CustodyScope())
			return nil
		}); err != nil {
			return LoginResult{}, err
		}
		if admitErr != nil {
			authed = false
		}
	}
	if !authed {
		actor := "anonymous"
		if found {
			actor = "user:" + user.ID.String()
		}
		a.recordLoginFailure(ctx, actor, ip)
		outcome = loginFailed
		return LoginResult{}, ErrInvalidCredentials
	}

	// the second-factor gate. A password that matched owes either a code
	// challenge (a confirmed factor) or a forced enrolment (the policy requires
	// administrators to hold one and this account has none). Neither mints a
	// session: both return a single-use pending credential the caller must
	// satisfy. The require-SSO refusal is checked FIRST (mirroring mintSession's
	// own order) so an SSO-mandated account never reveals it also carries a
	// factor. The throttle outcome stays loginSucceeded — the PASSWORD was
	// correct, and the factor keeps its own verification budget.
	if err := a.enforceRequireSSO(ctx, user); err != nil {
		a.auditLoginBlocked(ctx, "user:"+user.ID.String(), attempt.ip, "sso_required")
		return LoginResult{}, err
	}
	challenge, enroll, err := a.totpGate(ctx, user)
	if err != nil {
		return LoginResult{}, err
	}
	if challenge {
		// No code challenge for a sign-in the freshness port already refuses.
		if err := a.requireFreshSignIn(ctx, user.ID, attempt.ip); err != nil {
			return LoginResult{}, err
		}
		pending, err := a.mintTOTPPending(user, attempt.ip, user.CustodyScope(), nil)
		if err != nil {
			return LoginResult{}, err
		}
		outcome = loginSucceeded
		return LoginResult{MFAToken: pending, MFAEnrolmentRequired: enroll}, nil
	}

	token, sess, err := a.mintSession(ctx, attempt, user, user.CustodyScope(), "auth.login", passwordLogin, nil, nil, func(as store.AuthScope) error {
		return verifyPasswordLoginTx(ctx, as, user.ID, user.PasswordHash)
	})
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			a.recordLoginFailure(ctx, "user:"+user.ID.String(), ip)
			outcome = loginFailed
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, err
	}
	outcome = loginSucceeded
	return LoginResult{Token: token, Session: sess}, nil
}

// mintSession creates an opaque server-side session for an already-authenticated
// user and records action (e.g. "auth.login" for password login, "sso.login" for
// federation) on the ledger in the same transaction. It performs NO credential
// check — the caller has already established the identity (password, or a
// validated SSO assertion). method names how it was established; every
// fresh session starts at AAL1 — assurance is only ever raised by a verified
// step-up ceremony (ElevateSession), never at mint time (fail-closed).
//
// scope confines the session to one tenant: an account a tenant holds signs in
// scoped to it, and so does every sign-in through a tenant's identity provider.
// The zero scope is an account-scope session.
func (a *Authenticator) mintSession(ctx context.Context, attempt *loginAttempt, user model.User, scope model.TenantID, action string, method sessionLoginMethod, amrExtra []string, activate func(store.AuthScope) error, txVerify func(store.AuthScope) error) (string, model.AuthSession, error) {
	if attempt == nil || (method != passwordLogin && method != federatedLogin && method != externalLogin && method != passkeyLogin) {
		return "", model.AuthSession{}, ErrInvalidCredentials
	}
	// Credential verification has finished. The password-policy decision
	// (require-SSO) now lives in the PASSWORD callers themselves — LoginFrom and
	// AcceptInvite — so each consults the wired policy exactly once and the TOTP
	// gate in LoginFrom can order itself after it without a second consult (a
	// factor-gated SSO-mandated account must refuse on the SSO reason alone,
	// never reveal that a factor also exists). The SSO completion path never
	// consulted it and still does not.
	ip, amr := attempt.ip, []string{string(method)}
	amr = append(amr, amrExtra...)
	// The freshness port may refuse a new sign-in by any factor: asked once here,
	// where every producer converges and before the transaction opens.
	if err := a.requireFreshSignIn(ctx, user.ID, attempt.ip); err != nil {
		return "", model.AuthSession{}, err
	}
	raised, err := a.raisedAwaitsOwner(ctx, user.ID, method)
	if err != nil {
		return "", model.AuthSession{}, err
	}
	var (
		tok  string
		sess model.AuthSession
		orgs []model.TenantID
	)
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		// R5: for an absent component, the capability lock and the posture read come
		// first, before the session create takes directory/user authority.
		if err := a.guardNewLoginSession(ctx, as, user.ID); err != nil {
			return err
		}
		// The optional transactional revalidation (a continuation's
		// SessionTxRevalidator): checked BEFORE any factor activation or
		// credential creation writes, and again AFTER the session and audit
		// writes — both inside THIS transaction, so a withdrawal or expiry
		// that lands between them rolls the whole issuance back. Callers
		// that pass nil (including OIDC and SAML) are unchanged.
		if txVerify != nil {
			if err := txVerify(as); err != nil {
				return err
			}
		}
		if activate != nil {
			if err := activate(as); err != nil {
				return err
			}
		}
		if err := loginAdmitted(ctx, as, user, scope); err != nil {
			return err
		}
		if awaits, err := userAwaitsOwner(ctx, as, user.ID, method); err != nil {
			return err
		} else if awaits || raised {
			return signInAwaitsOwnerError{}
		}
		t, s, err := a.mintSessionTx(ctx, as, user, scope, ip, action, amr, attempt.idpSession)
		if err != nil {
			return err
		}
		if txVerify != nil {
			if err := txVerify(as); err != nil {
				return err
			}
		}
		if orgs, err = signInOrganizations(ctx, as, user.ID, scope, s.ID); err != nil {
			return err
		}
		tok, sess = t, s
		return nil
	}); err != nil {
		return "", model.AuthSession{}, err
	}
	// The sign-in is in the record of each organization the session acts in
	// (signin_record.go), with the person, the method and the session.
	a.recordOnOrganizations(ctx, orgs, model.AuditDraft{
		Actor: "user:" + user.ID.String(), ActorKind: model.ActorUser,
		Action: action, TargetKind: "core.user", TargetID: user.ID,
		Meta: map[string]any{"session": sess.ID.String(), "method": strings.Join(amr, " ")},
	})
	return tok, sess, nil
}

// loginExcludedError is returned by loginAdmitted when a non-superadmin account
// is refused due to an active tenant suspension or offboard exclusion. It unwraps
// to ErrInvalidCredentials so password, passkey, and API paths remain
// indistinguishable from wrong credentials, while SSO completion can preserve
// its SSORefusedAccount redirect and sso_member_excluded audit record.
type loginExcludedError struct {
	scopes []model.TenantID
}

func (loginExcludedError) Error() string { return ErrInvalidCredentials.Error() }
func (loginExcludedError) Unwrap() error { return ErrInvalidCredentials }

// loginAdmitted refuses new sign-ins for a non-superadmin user who has been removed
// or suspended from their organization(s):
//   - a tenant-scoped sign-in refuses any account excluded from that scope, and a
//     tenant-custody account additionally requires an active membership in its custody scope;
//   - an account-scope sign-in with at least one active tenant exclusion requires at
//     least one remaining active, non-excluded organization membership, so multi-org
//     accounts keep signing in to their remaining organization(s) and freshly created
//     unassigned accounts with no exclusions stay unaffected.
func loginAdmitted(ctx context.Context, as store.AuthScope, user model.User, scope model.TenantID) error {
	if user.IsSuperadmin {
		return nil
	}
	standing, err := loadStanding(ctx, as, user.ID, "")
	if err != nil {
		return err
	}
	if !scope.IsZero() {
		if _, excluded := standing.excluded[scope]; excluded {
			return loginExcludedError{scopes: []model.TenantID{scope}}
		}
		if user.CustodyScope() == scope {
			memberships, err := drainList(ctx, as.Memberships().List, byEq("user_id", user.ID.String(), 0))
			if err != nil {
				return err
			}
			for _, m := range memberships {
				if m.TargetTenantID == scope {
					return nil
				}
			}
			return ErrInvalidCredentials
		}
		return nil
	}
	if len(standing.excluded) == 0 {
		return nil
	}
	orgs, err := signInOrganizations(ctx, as, user.ID, "", "")
	if err != nil {
		return err
	}
	if len(orgs) == 0 {
		scopes := make([]model.TenantID, 0, len(standing.excluded))
		for tenant := range standing.excluded {
			scopes = append(scopes, tenant)
		}
		return loginExcludedError{scopes: scopes}
	}
	return nil
}

// mintSessionTx mints a fresh opaque session for user and audits it INSIDE the
// caller's auth transaction. Native login producers call it only after policy
// admission and any atomic account activation. A fresh session is always AAL1; assurance
// is only ever raised by a verified step-up ceremony (ElevateSession).
func (a *Authenticator) mintSessionTx(ctx context.Context, as store.AuthScope, user model.User, scope model.TenantID, ip, action string, amr []string, idpSession string) (string, model.AuthSession, error) {
	// R5 defense at the create seam: the guard is idempotent, so a caller that already
	// took it first pays one more read. A caller that reached here after a directory or
	// audit lock gets the store's lock-order error, which also poisons the transaction.
	if err := a.guardNewLoginSession(ctx, as, user.ID); err != nil {
		return "", model.AuthSession{}, err
	}
	// A scoped session has its own prefix, so a binary that does not know session
	// scope refuses the token instead of reading it as account-wide. Each prefix is
	// named at its call, so the session issuance census sees both producers.
	var cred Credential
	var err error
	if scope.IsZero() {
		cred, err = NewCredential(PrefixSession)
	} else {
		cred, err = NewCredential(PrefixScopedSession)
	}
	if err != nil {
		return "", model.AuthSession{}, err
	}
	now := a.clock.Now()
	created, err := as.Sessions().Create(ctx, model.AuthSession{
		UserID:      user.ID,
		Selector:    cred.Selector,
		SecretHash:  cred.SecretHash,
		ExpiresAt:   model.NewTimestamp(now.Time().Add(a.sessionTTL)),
		CreatedIP:   ip,
		AAL:         1,
		AMR:         amr,
		TenantScope: scope,
		LastUsedAt:  &now,
		ClientKind:  sessionClientKind(ctx),
		IdPSession:  idpSession,
	})
	if err != nil {
		return "", model.AuthSession{}, err
	}
	if _, err := as.Audit().Append(ctx, model.AuditDraft{
		Actor: "user:" + user.ID.String(), ActorKind: model.ActorUser,
		Action: action, TargetKind: "core.user", TargetID: user.ID,
		Meta: map[string]any{"session": created.ID.String()},
	}); err != nil {
		return "", model.AuthSession{}, err
	}
	return cred.Token, created, nil
}

// RefreshSession rotates the calling session's credential in place and extends its
// expiry, returning a NEW opaque token while the OLD one stops working (the secret
// AND selector are rotated, so the prior token no longer resolves). It operates ONLY
// on the caller's own session (actor.CredID) and refuses a revoked or already-expired
// session — the same deny-closed semantics as the rest of auth, and it never widens
// scope (the session's user, grants and superadmin status are untouched). A non-user
// principal (an API token) is not renewable here: tokens are reissued via /v1/tokens.
func (a *Authenticator) RefreshSession(ctx context.Context, actor Principal) (string, model.AuthSession, error) {
	return a.rotateSession(ctx, actor, true)
}

// MigrateBrowserSession retires a legacy browser bearer without extending its
// lifetime or changing its identity, scope or assurance.
func (a *Authenticator) MigrateBrowserSession(ctx context.Context, actor Principal) (string, model.AuthSession, error) {
	return a.rotateSession(ctx, actor, false)
}

func (a *Authenticator) rotateSession(ctx context.Context, actor Principal, renew bool) (string, model.AuthSession, error) {
	ref, ok := actor.Ref()
	if !ok || ref.kind != KindUser || actor.Kind != KindUser || actor.CredID != ref.credentialID {
		return "", model.AuthSession{}, ErrUnauthenticated
	}
	var bindings map[*SessionCredentials]map[[32]byte]bool
	if renew {
		var err error
		bindings, err = a.liveOwnerRenewals(ctx, ref)
		if err != nil {
			return "", model.AuthSession{}, err
		}
	}
	a.ownerRenewal.Lock()
	defer a.ownerRenewal.Unlock()
	if renew && a.ownerRenewalsChanged(ref, bindings) {
		return "", model.AuthSession{}, store.ErrConflict
	}
	now := a.clock.Now()
	var (
		sess        model.AuthSession
		token       string
		oldSeal     string
		refusedUser model.ID
	)
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, actor.CredID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return ErrUnauthenticated
			}
			return err
		}
		// A revoked or expired session is not renewable — re-login is required
		// (deny-closed: refresh extends a live session, it never resurrects a dead one).
		if s.Revoked || s.DeletedAt != nil || !now.Before(s.ExpiresAt) || ref.version != s.Version {
			if offboardedSessionAttempt(ctx, as, s) {
				refusedUser = s.UserID
			}
			return ErrUnauthenticated
		}
		if _, err := a.principalFromSession(ctx, as, s); err != nil {
			if errors.Is(err, ErrUnauthenticated) && offboardedSessionAttempt(ctx, as, s) {
				refusedUser = s.UserID
			}
			return err
		}
		oldSeal = queuedCredentialSeal(s.SecretHash)
		// A scoped session stays scoped: the new token carries the prefix the
		// row's scope requires, named at its call for the session issuance census.
		var cred Credential
		if s.TenantScope.IsZero() {
			cred, err = NewCredential(PrefixSession)
		} else {
			cred, err = NewCredential(PrefixScopedSession)
		}
		if err != nil {
			return err
		}
		token = cred.Token
		s.Selector = cred.Selector
		s.SecretHash = cred.SecretHash
		action := "auth.session.cookie"
		if renew {
			s.ExpiresAt = model.NewTimestamp(now.Time().Add(a.sessionTTL))
			action = "auth.refresh"
		}
		updated, err := as.Sessions().Update(ctx, s)
		if err != nil {
			return err
		}
		sess = updated
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: actor.Actor(), ActorKind: actor.ActorKind(),
			Action: action, TargetKind: "core.auth_session", TargetID: s.ID,
		})
		return err
	}); err != nil {
		if !refusedUser.IsZero() {
			a.recordLoginFailure(ctx, "user:"+refusedUser.String(), "")
		}
		return "", model.AuthSession{}, err
	}
	if renew {
		a.publishOwnerRenewal(ref, oldSeal, sess, bindings)
	}
	return token, sess, nil
}

// RevokeSession marks a session revoked (logout), recording it with the acting
// principal as actor.
func (a *Authenticator) RevokeSession(ctx context.Context, actor Principal, sessionID model.ID) error {
	return a.revokeSession(ctx, actor, sessionID, false)
}

func (a *Authenticator) revokeSession(ctx context.Context, actor Principal, sessionID model.ID, ownerOnly bool) error {
	var (
		ended model.AuditDraft
		orgs  []model.TenantID
	)
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		s, err := as.Sessions().Get(ctx, sessionID)
		if err != nil {
			return err
		}
		if ownerOnly && !ownsSession(actor, s) {
			return store.ErrNotFound
		}
		if s.Revoked {
			return nil
		}
		s.Revoked = true
		if _, err := as.Sessions().Update(ctx, s); err != nil {
			return err
		}
		draft := model.AuditDraft{
			Actor: actor.Actor(), ActorKind: actor.ActorKind(),
			Action: "auth.logout", TargetKind: "core.auth_session", TargetID: sessionID,
		}
		if ownerOnly {
			// Ending another sign-in is not signing out: the ledger says which.
			draft.Action = "auth.session.end"
			draft.Meta = map[string]any{"kind": cmp.Or(s.ClientKind, model.SessionClientUnknown)}
		}
		if _, err = as.Audit().Append(ctx, draft); err != nil {
			return err
		}
		// The sign-out is in the same organizations' record as the sign-in was.
		ended = draft
		orgs, err = signInOrganizations(ctx, as, s.UserID, s.TenantScope, s.ID)
		return err
	}); err != nil {
		return err
	}
	a.recordOnOrganizations(ctx, orgs, ended)
	return nil
}

// failedLoginWriteBound is the server's own bound on writing a failed sign-in's line.
const failedLoginWriteBound = 5 * time.Second

// recordLoginFailure writes a failed sign-in's ledger line whether or not its caller is
// still there: a password that did not match is a decision that was made, and
// its record does not depend on who waited for the answer. The write keeps the request's
// values and drops its cancellation, under failedLoginWriteBound, as the authorization
// history's flush does. A write that still fails is the server's, and says so at ERROR.
func (a *Authenticator) recordLoginFailure(ctx context.Context, actor, ip string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failedLoginWriteBound)
	defer cancel()
	if err := a.st.AuthMutate(ctx, func(as store.AuthScope) error { return appendLoginFail(ctx, as, actor, ip) }); err != nil {
		a.log.Error("auth: recording failed login", "err", err)
		return
	}
	// A failure of an account the server knows is in its organizations' record; one of
	// an unknown name ("anonymous") stays on the system chain (signin_record.go).
	a.recordAccountActOnOrganizations(ctx, actor, loginFailDraft(actor, ip))
}

// appendLoginFail records a failed-login event and returns nil so the enclosing
// AuthMutate commits it (a failure audit must persist, unlike a rolled-back read).
func appendLoginFail(ctx context.Context, as store.AuthScope, actor, ip string) error {
	_, err := as.Audit().Append(ctx, loginFailDraft(actor, ip))
	return err
}

func loginFailDraft(actor, ip string) model.AuditDraft {
	return model.AuditDraft{
		Actor: actor, ActorKind: model.ActorUser, Action: "auth.login.failed",
		Meta: map[string]any{"ip": ip},
	}
}

// byEq builds a single-equality List query.
func byEq(col, val string, limit int) model.Query {
	return model.Query{Filters: []model.Filter{{Column: col, Op: model.OpEq, Value: val}}, Limit: limit}
}

var errDrainListIncomplete = errors.New("auth: repository listing did not complete")

// drainList pages a repository listing to completion: the store silently clamps
// any requested Limit to its per-page cap (sqlstore maxLimit = 1000), so a
// single List over a set that can legitimately exceed it (an "all employees"
// directory group's member rows, a tenant's groups, a tenant's member set)
// would silently truncate — and a truncated read here corrupts writes built on
// it (a member diff misses rows; the leaver sweep leaves stale elevations). The
// guards are runaway bounds far above any real tenant, not working limits: at
// most one hundred calls and 100,000 rows. It pages through store.WalkPages, so
// a continuation that cannot make progress, or one that exceeds either bound,
// fails closed with errDrainListIncomplete and discards the partial result. The
// caller's q.Limit/q.Cursor are overridden (completeness is the point).
func drainList[T any](ctx context.Context, list func(context.Context, model.Query) ([]T, model.Page, error), q model.Query) ([]T, error) {
	const pageSize, maxPages = 1000, 100
	q.Limit = pageSize
	q.Cursor = ""
	calls := 0
	guarded := func(c context.Context, pq model.Query) ([]T, model.Page, error) {
		if calls == maxPages {
			return nil, model.Page{}, fmt.Errorf("%w: more than %d pages", store.ErrPageCapacity, maxPages)
		}
		calls++
		return list(c, pq)
	}
	var out []T
	err := store.WalkPages(ctx, guarded, q, pageSize*maxPages, func(rows []T) error {
		out = append(out, rows...)
		return nil
	})
	if errors.Is(err, store.ErrPageContinuation) || errors.Is(err, store.ErrPageCapacity) {
		return nil, fmt.Errorf("%w: %w", errDrainListIncomplete, err)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// normalizeEmail lowercases and trims an email for consistent storage and lookup.
func normalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }
