// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// BackoffSchedule is the retry schedule for transient /connect/v2/refresh errors
// (STAGE2-SPEC §5.4 #4: 1m → 5m → 15m → 1h, keeping the local CredentialV3 running).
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
)

// RefreshResult summarizes one RefreshOnce call.
type RefreshResult struct {
	Outcome  RefreshOutcome
	Reason   string
	NextWait time.Duration
}

// RefreshClient abstracts POST /connect/v2/refresh for unit testing.
type RefreshClient interface {
	Refresh(ctx context.Context, req RefreshRequest) (Refreshed, error)
}

// Refresher performs Stage 2 unified background refreshes inside the running engine
// (STAGE2-SPEC §5.4 #4, B4 — replaces the legacy root systemd timer).
type Refresher struct {
	DataDir      string
	Client       func() (RefreshClient, error)
	Fingerprint  func() (string, error)
	TrustedKeys  func() []ed25519.PublicKey
	Now          func() time.Time
	OnReload     func(ctx context.Context)
	OnTouchEvent func(dataDir string) error
	WriteFiles   func(dataDir string, fn func() error) error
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

func (r *Refresher) writeFiles(fn func() error) error {
	if r.WriteFiles != nil {
		return r.WriteFiles(r.DataDir, fn)
	}
	return fn()
}

func (r *Refresher) touchChanged(now time.Time) {
	if r.OnTouchEvent != nil {
		_ = r.OnTouchEvent(r.DataDir)
		return
	}
	_ = TouchLicenseChanged(r.DataDir, now)
}

// NeedsRefresh reports whether an active Stage 2 installation is due for refresh:
// either `now >= state.RefreshAfter`, or the local license.key is missing/has < 24h left.
func (r *Refresher) NeedsRefresh(st *RefreshState, now time.Time) bool {
	if st == nil || st.State == StateRefused || st.InstanceID == "" || st.RefreshToken == "" {
		return false
	}
	if !st.RefreshAfter.IsZero() && !now.Before(st.RefreshAfter) {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(r.DataDir, "license.key"))
	if err != nil {
		return true
	}
	blob := strings.TrimSpace(string(raw))
	for _, pub := range r.trustedKeys() {
		v, err := license.VerifyEnvelope(blob, pub)
		if err == nil {
			term := v.Term()
			if term.IsZero() || term.Sub(now) < 24*time.Hour {
				return true
			}
			return false
		}
	}
	return true
}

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
	now := r.now().UTC()
	if !force && !r.NeedsRefresh(st, now) {
		return RefreshResult{Outcome: RefreshOutcomeSkipped, Reason: "not_due"}, nil
	}

	fp, err := r.Fingerprint()
	if err != nil {
		return RefreshResult{Outcome: RefreshOutcomeUnreachable, NextWait: backoffFor(consecutiveFailures)}, err
	}
	client, err := r.Client()
	if err != nil {
		return RefreshResult{Outcome: RefreshOutcomeUnreachable, NextWait: backoffFor(consecutiveFailures)}, err
	}

	ref, err := client.Refresh(ctx, RefreshRequest{
		RefreshToken: st.RefreshToken,
		InstanceID:   st.InstanceID,
		Fingerprint:  fp,
	})
	if err != nil {
		var refused *Refused
		if errors.As(err, &refused) {
			// Explicit 403 refusal: remove license.key + channel-credential.tok, mark state=refused,
			// reload runtime state (stops paid capabilities immediately while keeping data readable),
			// and touch license.changed so the root switcher cleans up private repo credentials.
			st.State = StateRefused
			st.Reason = refused.Reason
			st.LastRefresh = now
			st.LastError = ""
			_ = r.writeFiles(func() error {
				if rmErr := os.Remove(filepath.Join(r.DataDir, "license.key")); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
					return rmErr
				}
				if rmErr := os.Remove(filepath.Join(r.DataDir, ChannelCredentialFile)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
					return rmErr
				}
				return WriteRefreshState(r.DataDir, st)
			})
			if r.OnReload != nil {
				r.OnReload(ctx)
			}
			r.touchChanged(now)
			return RefreshResult{Outcome: RefreshOutcomeRefused, Reason: refused.Reason}, err
		}
		// 5xx / network unreachable: record LastError for Console RefreshFailing banner while
		// keeping the local CredentialV3 untouched and backing off.
		r.recordTransientError(st, "unreachable")
		return RefreshResult{
			Outcome:  RefreshOutcomeUnreachable,
			Reason:   "unreachable",
			NextWait: backoffFor(consecutiveFailures),
		}, err
	}

	// Verify returned license + optional channel credential strictly before writing anything.
	keys := r.trustedKeys()
	var verified license.Verified
	verifiedOK := false
	for _, pub := range keys {
		v, vErr := license.VerifyEnvelope(strings.TrimSpace(ref.License), pub)
		if vErr == nil {
			verified = v
			verifiedOK = true
			break
		}
	}
	if !verifiedOK {
		r.recordTransientError(st, "license_signature_untrusted")
		return RefreshResult{
			Outcome:  RefreshOutcomeUnreachable,
			Reason:   "license_signature_untrusted",
			NextWait: backoffFor(consecutiveFailures),
		}, errors.New("refreshed license failed signature verification")
	}

	var chToken string
	if ref.PackageCredential != nil && strings.TrimSpace(ref.PackageCredential.Password) != "" {
		tok := strings.TrimSpace(ref.PackageCredential.Password)
		if _, err := VerifyChannelToken(tok, keys, now); err != nil {
			r.recordTransientError(st, "channel_token_untrusted")
			return RefreshResult{
				Outcome:  RefreshOutcomeUnreachable,
				Reason:   "channel_token_untrusted",
				NextWait: backoffFor(consecutiveFailures),
			}, fmt.Errorf("refreshed channel credential failed verification: %w", err)
		}
		chToken = tok
	}

	nextRefresh := ref.RefreshAfter
	if nextRefresh.IsZero() {
		nextRefresh = now.Add(12 * time.Hour)
	}
	st.RefreshAfter = nextRefresh.UTC()
	st.LastRefresh = now
	st.State = StateActive
	st.Reason = ""
	st.LastError = ""
	if ed := strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now)))); ed != "" && ed != license.EditionCommunity {
		st.Edition = ed
	}

	if err := r.writeFiles(func() error {
		if err := atomicWriteFile(filepath.Join(r.DataDir, "license.key"), []byte(strings.TrimSpace(ref.License)+"\n"), 0o600); err != nil {
			return err
		}
		if chToken != "" {
			if err := WriteChannelCredential(r.DataDir, chToken); err != nil {
				return err
			}
		}
		return WriteRefreshState(r.DataDir, st)
	}); err != nil {
		return RefreshResult{
			Outcome:  RefreshOutcomeUnreachable,
			Reason:   "persist_failed",
			NextWait: backoffFor(consecutiveFailures),
		}, err
	}

	if r.OnReload != nil {
		r.OnReload(ctx)
	}
	r.touchChanged(now)
	return RefreshResult{Outcome: RefreshOutcomeRenewed, NextWait: time.Hour}, nil
}

func (r *Refresher) recordTransientError(st *RefreshState, code string) {
	if st == nil || st.LastError == code {
		return
	}
	cp := *st
	cp.LastError = code
	_ = r.writeFiles(func() error {
		return WriteRefreshState(r.DataDir, &cp)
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
