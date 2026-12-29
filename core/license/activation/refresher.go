// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// BackoffSchedule is the retry schedule for transient /connect/v2/refresh errors
// (1m → 5m → 15m → 1h, keeping the local CredentialV3 running).
var BackoffSchedule = []time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	1 * time.Hour,
}

// RefreshOutcome reports what a single refresh pass did.
type RefreshOutcome string

const (
	RefreshOutcomeSkipped     RefreshOutcome = "skipped"
	RefreshOutcomeRenewed     RefreshOutcome = "renewed"
	RefreshOutcomeRefused     RefreshOutcome = "refused"
	RefreshOutcomeUnreachable RefreshOutcome = "unreachable"
	// RefreshOutcomePending: the service renewed the license, but it starts after this server's
	// clock (a clock behind the service's). The renewal is held in the state and the license in
	// place keeps running; the pass HoldStarts later installs the renewal, when it is valid here.
	RefreshOutcomePending RefreshOutcome = "pending"
	// RefreshOutcomeNotAccepted: the service refused the token presented with invalid_credential,
	// and nothing was changed, because the activation that preceded the renewal may have superseded
	// that token (Confirm with mayBeSuperseded). The ordinary renewal decides at its time.
	RefreshOutcomeNotAccepted RefreshOutcome = "not_accepted"
)

// MinAskInterval bounds how often a start asks the license service: an engine that restarts
// again and again does not send one renewal per start while the last answer is this recent.
const MinAskInterval = 15 * time.Minute

// OtherServer is the Reason of a pass that leaves the renewal to the server the license was
// activated on, and the error the state keeps once that server has missed it.
const OtherServer = "other_server"

// ErrOtherServer is what Refresher.Fingerprint returns, beside this server's fingerprint, when the
// activation in the data directory was made on another server.
var ErrOtherServer = errors.New("the license was activated on another server")

// otherServerLate is how long a renewal of another server may be due before this one says so: that
// server looks every hour.
const otherServerLate = 2 * time.Hour

// RefreshResult summarizes one RefreshOnce call. Reason is the refusal code (refused) or why the
// renewal did not complete (unreachable): unreachable, unexpected_answer, bad_request,
// license_signature_untrusted, refusal_signature_untrusted, clock_ahead, persist_failed;
// clock_behind for a held renewal; and for a skipped pass not_activated, inactive_state,
// state_unreadable, not_due, asked_recently, superseded, other_server or activation_in_progress
// (another writer held the request lock: Serialize).
type RefreshResult struct {
	Outcome  RefreshOutcome
	Reason   string
	NextWait time.Duration
	// HoldStarts is the wait until a held renewal starts (zero: none held): the pass then installs it.
	HoldStarts time.Duration
}

// RefreshClient abstracts POST /connect/v2/refresh for unit testing.
type RefreshClient interface {
	Refresh(ctx context.Context, req RefreshRequest) (Refreshed, error)
}

// Refresher performs unified background refreshes inside the running engine
// (it replaces the legacy root systemd timer).
type Refresher struct {
	DataDir      string
	Client       func() (RefreshClient, error)
	Fingerprint  func() (string, error)
	TrustedKeys  func() []ed25519.PublicKey
	Now          func() time.Time
	OnReload     func(ctx context.Context)
	OnTouchEvent func(dataDir string) error
	// Key, when set and it returns a key, renews with the activation key instead of the refresh
	// token. The replicas of one deployment share one identity and one key; each activation at a
	// replica's start issues a new refresh token and ends the previous one, so a replica that renewed
	// with its token would be refused once another replica started.
	Key func() string
	// Shared: other servers may keep this data directory too (the servers of one high availability
	// deployment). The license service renews an activation for the server it was made on and refuses
	// any other as final; here that ends nothing, because that server renews the license for them all.
	// A server that keeps its data directory alone asks, and leaves the paid edition when refused.
	Shared bool
}

func (r *Refresher) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Refresher) trustedKeys() []ed25519.PublicKey {
	if r.TrustedKeys != nil {
		return r.TrustedKeys()
	}
	if k := license.DefaultPublicKey(); len(k) == ed25519.PublicKeySize {
		return []ed25519.PublicKey{k}
	}
	return nil
}

func (r *Refresher) touchChanged(now time.Time) {
	if r.OnTouchEvent != nil {
		_ = r.OnTouchEvent(r.DataDir)
		return
	}
	_ = TouchLicenseChanged(r.DataDir, now)
}

// NeedsRefresh reports whether an active key activation is due for refresh: `now >=
// state.RefreshAfter`, or the newest license this server holds (license.key, or a held renewal) is
// missing or has < 24h left.
func (r *Refresher) NeedsRefresh(st *RefreshState, now time.Time) bool {
	if st == nil || st.State == StateRefused || st.InstanceID == "" || st.RefreshToken == "" {
		return false
	}
	if !st.RefreshAfter.IsZero() && !now.Before(st.RefreshAfter) {
		return true
	}
	keys := r.trustedKeys()
	var end time.Time
	if raw, err := os.ReadFile(filepath.Join(r.DataDir, LicenseFile)); err == nil {
		if v, ok := verifyLicense(string(raw), keys); ok {
			end = v.Term()
		}
	}
	for _, h := range st.Held {
		if v, ok := verifyLicense(h.License, keys); ok && v.Term().After(end) {
			end = v.Term()
		}
	}
	return end.IsZero() || end.Sub(now) < 24*time.Hour
}

// lockDiagnosticError carries a single rendered LockFailureDiagnostic while preserving the
// underlying cause for errors.Is/errors.As without nesting diagnostic text across callers.
type lockDiagnosticError struct {
	diag  string
	cause error
}

func (e *lockDiagnosticError) Error() string { return e.diag }
func (e *lockDiagnosticError) Unwrap() error { return e.cause }

// RefreshOnce runs one refresh check. If force is false, it skips when not due.
// Consecutive failures drive the exponential backoff returned in NextWait.
func (r *Refresher) RefreshOnce(ctx context.Context, force bool, consecutiveFailures int) (RefreshResult, error) {
	st, ok, err := ReadRefreshState(r.DataDir)
	if err != nil {
		return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "state_unreadable"}, err
	}
	if !ok || st == nil {
		return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "not_activated"}, nil
	}
	if st.State == StateRefused || st.InstanceID == "" || st.RefreshToken == "" {
		return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "inactive_state"}, nil
	}
	// The whole pass holds the request lock: an activation of this server (`olivares activate`,
	// Settings › Edition) rotates the refresh token at the service, and a renewal that crossed it
	// there would be refused as final with the token this pass read.
	release, err := Serialize(ctx, r.DataDir, nil)
	if err != nil {
		if errors.Is(err, ErrActivationInProgress) || ctx.Err() != nil {
			return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "activation_in_progress", NextWait: time.Minute}, nil
		}
		var lde *lockDiagnosticError
		if errors.As(err, &lde) {
			r.recordTransientError(st, "persist_failed", lde.diag)
			return RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "persist_failed", NextWait: backoffFor(consecutiveFailures)}, err
		}
		diag := LockFailureDiagnostic(r.DataDir, filepath.Join(r.DataDir, RequestLockFile), err)
		r.recordTransientError(st, "persist_failed", diag)
		return RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "persist_failed", NextWait: backoffFor(consecutiveFailures)}, &lockDiagnosticError{diag: diag, cause: err}
	}
	defer release()
	return r.pass(ctx, force, false, false, consecutiveFailures, release)
}

// Confirm renews once, at once, with the refresh token this server holds on disk now, so that the
// license service learns which token this server kept after an activation attempt that reached it
// (the service keeps an activation's predecessor token renewing only until its successor is first
// used). The caller holds the request lock (Serialize) and calls it after storing the answer, or
// after an answer that could not be read or stored. A server with no token stored sends nothing.
//
// It skips the schedule's limits for this one request (not_due, asked_recently) and never puts the
// next ordinary renewal later than it was. A renewal that does not complete records nothing: it is
// left to the ordinary schedule. A final refusal is handled as any renewal's (RefreshOnce), except
// that when mayBeSuperseded (the activation's answer was read but not stored, or not received
// whole, so the service may have rotated away the token presented) invalid_credential changes
// nothing (RefreshOutcomeNotAccepted): a service that retires the predecessor at the rotation
// refuses it, and the ordinary renewal decides at its time, as without this one.
func (r *Refresher) Confirm(ctx context.Context, mayBeSuperseded bool) (RefreshResult, error) {
	if st, ok, err := ReadRefreshState(r.DataDir); err != nil || !ok || st.State != StateActive || st.RefreshToken == "" {
		// Nothing to confirm (no activation stored, or one the service ended): nothing is sent or written.
		return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "inactive_state"}, err
	}
	return r.pass(ctx, true, true, mayBeSuperseded, 0, nil)
}

// pass is one renewal under the request lock: RefreshOnce's, or Confirm's (confirm, superseded).
// When release is non-nil, pass releases the request lock before calling OnReload so a reload
// callback never acquires higher-level locks while holding activation.request.lock.
func (r *Refresher) pass(ctx context.Context, force, confirm, superseded bool, consecutiveFailures int, release func()) (RefreshResult, error) {
	now := r.now().UTC()
	keys := r.trustedKeys()

	// A held renewal whose start this clock reached is installed first, onto the state as it is now.
	due, err := InstallDue(r.DataDir, keys, now)
	if err != nil {
		if !confirm {
			if st, ok, _ := ReadRefreshState(r.DataDir); ok {
				r.recordTransientError(st, "persist_failed", err.Error())
			}
		}
		return RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "persist_failed", NextWait: backoffFor(consecutiveFailures)}, err
	}
	changed := due.Changed(now)
	finish := func(res RefreshResult) RefreshResult {
		if cur, ok, _ := ReadRefreshState(r.DataDir); ok {
			if s := NextHeldStart(cur, now); !s.IsZero() {
				res.HoldStarts = s.Sub(now) + time.Second
			}
		}
		if res.Outcome == RefreshOutcomeSkipped && due.Installed {
			res.Outcome, res.Reason = RefreshOutcomeRenewed, ""
		}
		if release != nil {
			release()
		}
		if due.Installed && r.OnReload != nil {
			r.OnReload(ctx)
		}
		if changed {
			r.touchChanged(now)
		}
		return res
	}
	st, ok, err := ReadRefreshState(r.DataDir)
	if err != nil || !ok || st.State != StateActive || st.InstanceID == "" || st.RefreshToken == "" {
		return finish(RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "inactive_state"}), err
	}
	// A held renewal installed beside a channel credential that has already ended (a server that
	// slept past its day): ask the service for a fresh one now, whatever the schedule.
	force = force || due.CredentialStale
	if !force && !r.NeedsRefresh(st, now) {
		return finish(RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "not_due", NextWait: time.Hour}), nil
	}
	// A start asks the service even when no renewal is due, but not again while its last answer is
	// this recent: an engine that restarts in a loop sends no renewal per start.
	if !confirm && force && !due.CredentialStale && !st.LastRefresh.IsZero() && now.Sub(st.LastRefresh) < MinAskInterval && !r.NeedsRefresh(st, now) {
		wait := MinAskInterval - now.Sub(st.LastRefresh)
		if wait > MinAskInterval {
			wait = MinAskInterval
		}
		return finish(RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "asked_recently", NextWait: wait}), nil
	}

	// An activation attempt that did not succeed (Confirm) never ends another server's activation.
	leavesToOther := r.Shared || confirm
	fp, err := r.Fingerprint()
	if errors.Is(err, ErrOtherServer) {
		if leavesToOther {
			return finish(r.leaveToOther(st, confirm, now)), nil
		}
		err = nil
	}
	if err != nil {
		return finish(RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "unreachable", NextWait: backoffFor(consecutiveFailures)}), err
	}
	client, err := r.Client()
	if err != nil {
		return finish(RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "unreachable", NextWait: backoffFor(consecutiveFailures)}), err
	}

	req := RefreshRequest{
		RefreshToken: st.RefreshToken,
		InstanceID:   st.InstanceID,
		Fingerprint:  fp,
	}
	if r.Key != nil {
		if k := strings.TrimSpace(r.Key()); k != "" {
			req.Key, req.RefreshToken = k, ""
		}
	}
	presentedCredential := strings.TrimSpace(req.RefreshToken)
	if presentedCredential == "" {
		presentedCredential = strings.TrimSpace(req.Key)
	}
	ref, err := client.Refresh(ctx, req)
	// Re-read the clock after the network round-trip so a license or refusal proof signed
	// across an integer-second boundary during Refresh is not judged against a stale timestamp.
	now = r.now().UTC()
	if err != nil {
		var refused *Refused
		if errors.As(err, &refused) && IsFinalRefusal(refused.Reason) {
			if verifyErr := VerifyRefusalToken(refused.Proof, keys, st.InstanceID, refused.Reason, req.Fingerprint, presentedCredential, now); verifyErr != nil {
				detail := fmt.Sprintf("the license service's refusal (%s) did not carry a valid signed proof: %v", refused.Reason, verifyErr)
				if !confirm {
					r.recordTransientError(st, "refusal_signature_untrusted", detail)
				}
				return finish(RefreshResult{
					Outcome:  RefreshOutcomeUnreachable,
					Reason:   "refusal_signature_untrusted",
					NextWait: backoffFor(consecutiveFailures),
				}), fmt.Errorf("%s: %w", detail, err)
			}
			if confirm && superseded && refused.Reason == "invalid_credential" {
				return finish(RefreshResult{Outcome: RefreshOutcomeNotAccepted, Reason: refused.Reason}), err
			}
			if leavesToOther && refused.Reason == "fingerprint_mismatch" {
				// An activation whose server the state did not name yet, and it is not this one.
				return finish(r.leaveToOther(st, confirm, now)), nil
			}
			// The service's final refusal: remove license.key + channel-credential.tok and the held
			// renewals, mark state=refused with the code, reload runtime state (stops paid
			// capabilities at once while keeping data readable), and touch license.changed so the
			// root switcher cleans up private repo credentials. Only if the activation is still the
			// one that was asked: an activation stored meanwhile holds a newer refresh token.
			applied := false
			_ = Update(r.DataDir, func(tx *Tx) error {
				cur := tx.State
				if cur == nil || cur.InstanceID != st.InstanceID || cur.RefreshToken != st.RefreshToken {
					return nil
				}
				applied = true
				next := *cur
				next.State, next.Reason, next.LastRefresh = StateRefused, refused.Reason, now
				next.LastError, next.LastErrorDetail, next.Held = "", "", nil
				if err := tx.WriteState(&next); err != nil {
					return err
				}
				if err := tx.RemoveLicense(); err != nil {
					return err
				}
				return tx.RemoveChannelCredential()
			})
			if !applied {
				return finish(RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "superseded"}), nil
			}
			if release != nil {
				release()
			}
			if r.OnReload != nil {
				r.OnReload(ctx)
			}
			r.touchChanged(now)
			return RefreshResult{Outcome: RefreshOutcomeRefused, Reason: refused.Reason}, err
		}
		// Anything else (no answer, a 5xx, a page or JSON that is not a final refusal) keeps the
		// license and the credential, records why for license status and the console, and backs off.
		code := "unreachable"
		switch {
		case errors.Is(err, ErrUnexpectedAnswer):
			code = "unexpected_answer"
		case errors.Is(err, ErrBadRequest):
			code = "bad_request"
		}
		if !confirm {
			r.recordTransientError(st, code, err.Error())
		}
		return finish(RefreshResult{
			Outcome:  RefreshOutcomeUnreachable,
			Reason:   code,
			NextWait: backoffFor(consecutiveFailures),
		}), err
	}

	// The answer is read: what it carries is stored before anything else is decided (Accept).
	var noLaterThan time.Time
	if confirm {
		noLaterThan = st.RefreshAfter
	}
	tok := ""
	if ref.PackageCredential != nil {
		tok = strings.TrimSpace(ref.PackageCredential.Password)
	}
	acc, err := Accept(r.DataDir, keys, Answer{
		InstanceID:        st.InstanceID,
		RefreshToken:      strings.TrimSpace(ref.RefreshToken),
		License:           ref.License,
		ChannelCredential: tok,
		Server:            ServerID(fp),
		RefreshAfter:      ref.RefreshAfter,
		PaidThrough:       ref.PaidThrough,
		NoLaterThan:       noLaterThan,
	}, st, "", now)
	if err != nil {
		if !confirm {
			r.recordTransientError(st, "persist_failed", err.Error())
		}
		return finish(RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: "persist_failed", NextWait: backoffFor(consecutiveFailures)}), err
	}
	if acc.Installed {
		due.Installed = true
	}
	changed = changed || acc.Changed(now)
	switch acc.Outcome {
	case AcceptInstalled, AcceptKept:
		return finish(RefreshResult{Outcome: RefreshOutcomeRenewed, NextWait: time.Hour}), nil
	case AcceptHeld:
		res := finish(RefreshResult{Outcome: RefreshOutcomePending, Reason: "clock_behind", NextWait: acc.ValidFrom.Sub(now) + time.Second})
		if res.Outcome == RefreshOutcomeRenewed {
			// A held renewal was installed by this pass, and the answer is held for later.
			res.Outcome, res.Reason = RefreshOutcomePending, "clock_behind"
		}
		return res, nil
	case AcceptSuperseded:
		return finish(RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "superseded"}), nil
	case AcceptClockAhead:
		return finish(RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: acc.Code, NextWait: backoffFor(consecutiveFailures)}), errors.New(acc.Detail)
	default:
		return finish(RefreshResult{Outcome: RefreshOutcomeUnreachable, Reason: acc.Code, NextWait: backoffFor(consecutiveFailures)}),
			errors.New("refreshed license failed signature verification")
	}
}

// leaveToOther is a pass that leaves the renewal to the server the license was activated on. When
// that server has missed it, the state says so and what to do, for license status and the console: at
// once, or after a day in place of what that server recorded last.
func (r *Refresher) leaveToOther(st *RefreshState, confirm bool, now time.Time) RefreshResult {
	late := now.Sub(st.RefreshAfter)
	if !confirm && !st.RefreshAfter.IsZero() && late > otherServerLate &&
		(st.LastError == "" || st.LastError == OtherServer || late > 24*time.Hour) {
		ends := ""
		if raw, err := os.ReadFile(filepath.Join(r.DataDir, LicenseFile)); err == nil {
			if lic, ok := verifyLicense(string(raw), r.trustedKeys()); ok && !lic.Term().IsZero() {
				ends = fmt.Sprintf(" Without a renewal it ends at %s by this server's clock.", lic.Term().UTC().Format(time.RFC3339))
			}
		}
		since := st.LastRefresh
		if since.IsZero() {
			since = st.ActivatedAt
		}
		r.recordTransientError(st, OtherServer, fmt.Sprintf("The license was activated on another server, and that server has not renewed it since %s.%s Start that server, or activate the license on this one with `sudo olivares activate --transfer`.",
			since.UTC().Format(time.RFC3339), ends))
	}
	return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: OtherServer, NextWait: time.Hour}
}

// AboutDuration is d in the unit a person reads it in: seconds under two minutes, minutes under
// two hours, hours under two days, days above.
func AboutDuration(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Round(time.Second)/time.Second))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Round(time.Minute)/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Round(time.Hour)/time.Hour))
	}
	return fmt.Sprintf("%d days", int(d.Round(24*time.Hour)/(24*time.Hour)))
}

// recordTransientError keeps why the last renewal did not complete in the refresh state (license
// status and the console read it), onto the state as it is now and only for the activation that was
// asked; the license and the credential stay as they are.
func (r *Refresher) recordTransientError(st *RefreshState, code, detail string) {
	detail = printable(detail, 600)
	if st == nil {
		return
	}
	_ = Update(r.DataDir, func(tx *Tx) error {
		cur := tx.State
		if cur == nil || cur.State != StateActive || cur.InstanceID != st.InstanceID ||
			(cur.LastError == code && cur.LastErrorDetail == detail) {
			return nil
		}
		next := *cur
		next.LastError, next.LastErrorDetail = code, detail
		return tx.WriteState(&next)
	})
}

func backoffFor(failures int) time.Duration {
	if failures < 0 {
		failures = 0
	}
	if failures >= len(BackoffSchedule) {
		return BackoffSchedule[len(BackoffSchedule)-1]
	}
	return BackoffSchedule[failures]
}
