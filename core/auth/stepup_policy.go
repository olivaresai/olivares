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

// Administrative step-up policy. Every action that used to demand a fresh
// hardware ceremony (AAL3) asks StepUpSatisfied instead, and the deployment
// administrator decides what that means:
//
//   - StepUpNone: the administrator acts at the strength they signed in with
//     (password, plus TOTP when enrolled). Authentication, RBAC, tenant
//     isolation and the audit ledger are unchanged; only the extra ceremony is
//     gone. A server whose operator never saved a policy reads as StepUpNone at
//     every gate except the administrative actions of release gate J2, which
//     ask an administrator holding a passkey usable here for it
//     (stepup_default.go, AdminChangeStepUp).
//   - StepUpTOTP: the session must have been signed in with a TOTP code, or
//     carry a fresh passkey/PIV step-up.
//   - StepUpPasskey: the session must carry a fresh passkey/PIV step-up (AAL3),
//     the behavior before this policy existed.
//
// API tokens never satisfy it: a token carries no human assurance, so every
// route that refused a token still refuses it under every policy. The routes that
// accept a token ask the step-up of people only, and there a token acts without
// one: the step-up was asked of the person who obtained it
// (AdministrativeToken), or the token remembers that they owed it and a gate open to
// a token that does not administer refuses it (TokenStepUpRefusal).
const (
	StepUpNone    = "none"
	StepUpTOTP    = "totp"
	StepUpPasskey = "passkey"
)

// ErrStepUpPolicyInvalid names a value outside StepUpNone/TOTP/Passkey.
var ErrStepUpPolicyInvalid = errors.New("auth: admin_step_up must be none, totp or passkey")

// ErrStepUpPasskeyUnproven refuses turning on the passkey policy from a session
// that has not just used a passkey: the console must prove a passkey works at
// this address before the policy can demand one (no lockout).
var ErrStepUpPasskeyUnproven = errors.New("auth: sign in with a passkey on this address before requiring passkeys")

// ErrStepUpPasskeyMissing refuses the passkey policy when the caller has no
// passkey enrolled.
var ErrStepUpPasskeyMissing = errors.New("auth: add a passkey to your account before requiring passkeys")

// ErrStepUpTOTPUnproven refuses the TOTP policy from a session that was not
// signed in with a TOTP code (no lockout: the caller proves the factor works).
var ErrStepUpTOTPUnproven = errors.New("auth: sign in with your authenticator code before requiring it")

// StepUpTOTPRequiredMessage is the refusal's text under the totp policy: what a
// CLI or API client prints. The console draws the in-place step-up instead.
const StepUpTOTPRequiredMessage = "auth: step-up required: this deployment asks for an authenticator code before administrative changes; " +
	"give your code to this session's step-up check (POST /v1/auth/totp/step-up), then repeat the action; no new sign-in is needed"

// stepUpError is ErrStepUpRequired with the remedy the deployment's policy asks
// for; errors.Is(err, ErrStepUpRequired) holds, so it maps to step_up_required.
type stepUpError struct{ msg string }

func (e *stepUpError) Error() string        { return e.msg }
func (e *stepUpError) Is(target error) bool { return target == ErrStepUpRequired }

// StepUpRequiredFor is the step-up refusal for policy: an authenticator code for
// totp, a passkey or PIV step-up otherwise. The check is met in place, by the
// session that was refused, so the message never sends the caller to sign in
// again: it names the step-up call and says to repeat the action.
func StepUpRequiredFor(policy string) error {
	if policy == StepUpTOTP {
		return &stepUpError{StepUpTOTPRequiredMessage}
	}
	return ErrStepUpRequired
}

// ValidStepUpPolicy reports whether policy is one of the three known values.
func ValidStepUpPolicy(policy string) bool {
	return policy == StepUpNone || policy == StepUpTOTP || policy == StepUpPasskey
}

// StepUpSource answers the deployment's administrative step-up policy.
type StepUpSource func(context.Context) (string, error)

type stepUpSourceKey struct{}

// WithStepUpSource returns ctx carrying src. The answer is memoized for the
// request and re-read once it is older than the cache TTL, so a request that
// runs longer than the TTL sees a policy change before its effect commits. A
// re-read waits at most stepUpReadTimeout and fails strict: a gate evaluated
// inside a store transaction never hangs on it. The authenticate middleware
// attaches the engine's policy to every request; a context without one fails
// closed (StepUpSatisfied demands AAL3).
func WithStepUpSource(ctx context.Context, src StepUpSource) context.Context {
	var (
		mu     sync.Mutex
		read   bool
		at     time.Time
		policy string
		err    error
	)
	memo := StepUpSource(func(c context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if !read || time.Since(at) >= stepUpCacheTTL {
			rc, cancel := context.WithTimeout(c, stepUpReadTimeout)
			policy, err = src(rc)
			cancel()
			read, at = true, time.Now()
		}
		return policy, err
	})
	return context.WithValue(ctx, stepUpSourceKey{}, memo)
}

// StepUpPolicyFrom reads the policy attached to ctx. Without a source, or when
// it cannot be read, it reports StepUpPasskey: the strict answer.
func StepUpPolicyFrom(ctx context.Context) string {
	policy, _ := stepUpPolicy(ctx)
	return policy
}

// stepUpPolicy is StepUpPolicyFrom, and whether the strict answer it gave stands in
// for a policy that could not be read.
func stepUpPolicy(ctx context.Context) (policy string, unread bool) {
	src, _ := ctx.Value(stepUpSourceKey{}).(StepUpSource)
	if src == nil {
		return StepUpPasskey, false
	}
	policy, err := src(ctx)
	if err != nil || !ValidStepUpPolicy(policy) {
		return StepUpPasskey, err != nil
	}
	return policy, false
}

// StepUpSatisfied is the one predicate behind every administrative step-up
// gate (core handlers, sealed route floors, core/auth credential changes and
// module gates). A token or delegated handle (AAL 0) never satisfies it, and
// neither does a session whose rights data the freshness port reports stale.
//
// Its answer is a decision of the request, and it files it as every decision does
// (abandoned.go): made, from memory or from a policy that was read, whatever an earlier
// decision of the request was left as; or not made, when the strict answer stands in for
// a policy or a freshness answer that could not be read.
func StepUpSatisfied(ctx context.Context, p Principal) bool {
	satisfied, unread := stepUpAnswer(ctx, p)
	if unread {
		// Still not satisfied. When the read failed because the caller went away, the
		// gate's refusal is not one to report or record.
		DecisionNotMade(ctx)
	} else {
		decided(ctx)
	}
	return satisfied
}

// stepUpAnswer is StepUpSatisfied's answer, and whether it is the strict one standing in
// for a policy, or for the freshness of p's rights data, that could not be read.
func stepUpAnswer(ctx context.Context, p Principal) (satisfied, unread bool) {
	if p.Kind != KindUser || p.AAL < AAL1 {
		return false, false
	}
	if p.rightsStale != rightsCurrent {
		return false, p.rightsStale == rightsUnread
	}
	if p.AAL >= AAL3 {
		return true, false
	}
	policy, unread := stepUpPolicy(ctx)
	switch policy {
	case StepUpNone:
		return true, false
	case StepUpTOTP:
		return slices.Contains(p.AMR, "totp") ||
			(p.AAL == AAL2 && slices.Contains(p.AMR, "sso") && slices.Contains(p.AMR, "mfa")), false
	default:
		return false, unread
	}
}

// stepUpRefused is stepUpSatisfied as an error: nil when actor passes the gate, else
// ErrStepUpRequired, or ErrStepUpPolicyUnavailable when the policy could not be read.
func (a *Authenticator) stepUpRefused(ctx context.Context, actor Principal) error {
	ctx = a.withStepUpPolicy(ctx)
	if StepUpSatisfied(ctx, actor) {
		return nil
	}
	return stepUpOrUnavailable(ctx, actor, ErrStepUpRequired)
}

// withStepUpPolicy attaches the stored policy to a ctx that carries none, so a
// second read in the same call (StepUpPolicyFrom) sees the same memoised value.
func (a *Authenticator) withStepUpPolicy(ctx context.Context) context.Context {
	if _, ok := ctx.Value(stepUpSourceKey{}).(StepUpSource); !ok {
		ctx = WithStepUpSource(ctx, a.CurrentStepUp)
	}
	return ctx
}

// stepUpCacheTTL bounds how stale another node's view of a policy change can be:
// a change takes effect within a few seconds on every node, and at once on the
// node that made it (SetAdminStepUp refreshes its cache). A variable only so
// tests can shorten it (SetStepUpCacheTTLForTest).
var stepUpCacheTTL = 5 * time.Second

// stepUpReadTimeout bounds a policy re-read made while a request is running.
const stepUpReadTimeout = 2 * time.Second

// SetStepUpCacheTTLForTest shortens the policy cache for a test and returns the
// function that restores it.
func SetStepUpCacheTTLForTest(d time.Duration) (restore func()) {
	old := stepUpCacheTTL
	stepUpCacheTTL = d
	return func() { stepUpCacheTTL = old }
}

// stepUpRank orders the policies from least to most demanding.
func stepUpRank(policy string) int {
	switch policy {
	case StepUpTOTP:
		return 1
	case StepUpPasskey:
		return 2
	}
	return 0
}

type stepUpCache struct {
	mu sync.Mutex
	// read says saved holds a store answer: the saved policy, "" when the
	// operator never saved one.
	read  bool
	saved string
	at    time.Time
}

// CurrentStepUp answers the policy for a request: from a cache at most
// stepUpCacheTTL old, read from the store otherwise. Callers resolve it before
// opening any store transaction (the authenticate middleware does), because the
// read is its own view and SQLite serializes it behind an open writer. No saved
// policy answers StepUpNone, as AdminStepUp does.
func (a *Authenticator) CurrentStepUp(ctx context.Context) (string, error) {
	saved, err := a.savedStepUp(ctx)
	if err != nil {
		return "", err
	}
	if saved == "" {
		return StepUpNone, nil
	}
	return saved, nil
}

// savedStepUp is the policy the operator saved, "" when none was ever saved,
// from the same cache CurrentStepUp reads.
func (a *Authenticator) savedStepUp(ctx context.Context) (string, error) {
	a.stepUp.mu.Lock()
	defer a.stepUp.mu.Unlock()
	if a.stepUp.read && time.Since(a.stepUp.at) < stepUpCacheTTL {
		return a.stepUp.saved, nil
	}
	saved, err := a.readSavedStepUp(ctx)
	if err != nil {
		return "", err
	}
	a.stepUp.read, a.stepUp.saved, a.stepUp.at = true, saved, time.Now()
	return saved, nil
}

// ReloadStepUp drops the cached policy so the next request reads the store, for
// a change written outside SetAdminStepUp (a restore, a direct store write).
func (a *Authenticator) ReloadStepUp() {
	a.stepUp.mu.Lock()
	a.stepUp.read, a.stepUp.saved = false, ""
	a.stepUp.mu.Unlock()
}

// AdminStepUp reads the deployment's policy. An absent row, or a row that never
// set it, is StepUpNone: what every gate but the administrative actions of
// release gate J2 asks while no policy is saved (AdminChangeStepUp).
func (a *Authenticator) AdminStepUp(ctx context.Context) (string, error) {
	saved, err := a.readSavedStepUp(ctx)
	if saved == "" {
		saved = StepUpNone
	}
	return saved, err
}

// readSavedStepUp reads the saved policy from the store, "" when none was ever
// saved (an absent row, or a row that never set it).
func (a *Authenticator) readSavedStepUp(ctx context.Context) (string, error) {
	policy := ""
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		// The policy singleton is its first row in id order, the one every writer updates.
		rows, _, err := as.AuthPolicy().List(ctx, model.Query{Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) > 0 && ValidStepUpPolicy(rows[0].AdminStepUp) {
			policy = rows[0].AdminStepUp
		}
		return nil
	})
	return policy, err
}

// SetAdminStepUp is SetAdminStepUpAt from an address that cannot be a relying
// party: no passkey is usable there, so while no policy is saved the current
// level is StepUpNone.
func (a *Authenticator) SetAdminStepUp(ctx context.Context, actor Principal, policy string) error {
	return a.SetAdminStepUpAt(ctx, actor, policy, "")
}

// SetAdminStepUpAt changes the deployment's policy and ledgers the change. While
// no policy is saved, the current level is the unsaved default as it applies to
// the caller at the relying party rpID (AdminChangeStepUp). Turning
// it off, or lowering it, needs a session that meets the current level
// (StepUpSatisfied), so a session below the policy cannot remove it and then act
// unprotected; a lost passkey recovers on the host (olivares admin recover).
// Raising it refuses unless the calling session already meets the new level, so
// an administrator cannot lock themselves out: TOTP needs this session to have
// been signed in with a TOTP code, and a passkey needs an enrolled passkey and a
// fresh passkey/PIV step-up on this session (which also proves this console
// address can use passkeys). Raise or lower is decided against the stored level
// inside the write, so a concurrent change cannot turn a raise into a "lower".
func (a *Authenticator) SetAdminStepUpAt(ctx context.Context, actor Principal, policy, rpID string) error {
	if actor.Kind != KindUser || actor.CredID.IsZero() || actor.UserID.IsZero() {
		return ErrUnauthenticated
	}
	if !ValidStepUpPolicy(policy) {
		return ErrStepUpPolicyInvalid
	}
	// What the unsaved default asks of the caller here, read before the write.
	byDefault, err := a.adminChangeAsks(ctx, actor, rpID)
	if err != nil {
		return err
	}
	// The passkey enrolment read is its own view, so it is taken before the write.
	enrolled := false
	if policy == StepUpPasskey && actor.AAL < AAL3 {
		var err error
		if enrolled, err = a.hasPasskey(ctx, actor.UserID); err != nil {
			return err
		}
	}
	err = a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		if policy == StepUpNone {
			exposure, _, _, err := exposureDocument(ctx, as)
			if err != nil {
				return err
			}
			if exposure.ManagedPublic() {
				return ErrExposureNeedsStepUp
			}
		}
		// The policy singleton is its first row in id order, the one every writer updates.
		rows, _, err := as.AuthPolicy().List(ctx, model.Query{Limit: 1})
		if err != nil {
			return err
		}
		previous, previousDefault := byDefault, true
		if len(rows) > 0 && ValidStepUpPolicy(rows[0].AdminStepUp) {
			previous, previousDefault = rows[0].AdminStepUp, false
		}
		if stepUpRank(policy) < stepUpRank(previous) {
			previousCtx := WithStepUpSource(ctx, func(context.Context) (string, error) { return previous, nil })
			if !StepUpSatisfied(previousCtx, actor) {
				return stepUpOrUnavailable(previousCtx, actor, StepUpRequiredFor(previous))
			}
		}
		if stepUpRank(policy) > stepUpRank(previous) {
			if policy == StepUpTOTP {
				// One factor per account (the totp_credentials_account_uniq index): a page of one holds it.
				factors, _, err := as.TOTPCredentials().List(ctx, model.Query{
					Filters: []model.Filter{{Column: "account_id", Op: model.OpEq, Value: actor.UserID.String()}}, Limit: 1,
				})
				if err != nil {
					return err
				}
				// The factor this session was signed in with must still be enrolled:
				// a removed factor proves nothing about the next sign-in.
				if len(factors) == 0 {
					return ErrStepUpTOTPUnproven
				}
			}
			switch {
			case policy == StepUpTOTP && !slices.Contains(actor.AMR, "totp"):
				return ErrStepUpTOTPUnproven
			case policy == StepUpPasskey && actor.AAL < AAL3 && !enrolled:
				return ErrStepUpPasskeyMissing
			case policy == StepUpPasskey && actor.AAL < AAL3:
				return ErrStepUpPasskeyUnproven
			}
		}
		if len(rows) == 0 {
			if _, err := as.AuthPolicy().Create(ctx, model.AuthPolicy{AdminStepUp: policy}); err != nil {
				return err
			}
		} else {
			row := rows[0]
			row.AdminStepUp = policy
			if _, err := as.AuthPolicy().Update(ctx, row); err != nil {
				return err
			}
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: actor.Actor(), ActorKind: actor.ActorKind(),
			Action: "auth.stepup.policy", TargetKind: "core.auth_policy",
			Meta: map[string]any{"admin_step_up": policy, "previous": previous, "previous_default": previousDefault},
		})
		return err
	})
	switch {
	case err == nil:
		a.stepUp.mu.Lock()
		a.stepUp.read, a.stepUp.saved, a.stepUp.at = true, policy, time.Now()
		a.stepUp.mu.Unlock()
	case errors.Is(err, ErrStepUpRequired):
		a.auditStepUpFailure(ctx, actor, "step_up_policy", "lower_step_up")
	}
	return err
}

// hasPasskey reports whether the user holds at least one WebAuthn credential.
func (a *Authenticator) hasPasskey(ctx context.Context, userID model.ID) (bool, error) {
	var found bool
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.WebAuthnCredentials().List(ctx, byEq("user_id", userID.String(), 1))
		if err != nil {
			return err
		}
		found = len(rows) > 0
		return nil
	})
	return found, err
}
