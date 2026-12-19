// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// refreshIntervalJitter spreads a server's next renewal uniformly across ±10% of d
// (10h48m..13h12m for the default 12h cadence) to prevent fleet thundering-herd spikes.
var refreshIntervalJitter = defaultRefreshIntervalJitter

func defaultRefreshIntervalJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	span := d / 5 // ±10% = total width 20%
	if span <= 0 {
		return d
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(span)+1))
	if err != nil {
		return d
	}
	return d - span/2 + time.Duration(n.Int64())
}

// maxHeld bounds the renewals kept for a clock behind the service's. A newer answer drops every
// held one that starts at or after its own start, so only those that bridge to it stay: with a
// renewal every 12 hours that is about one per 12 hours of the clock's error. Past the bound the
// earliest starts are kept, which bridge from the license in place: the latest is asked again and
// answered at each renewal.
const maxHeld = 16

// Answer is a 200 answer of the license service for this server: an activation's or a renewal's.
type Answer struct {
	// InstanceID is the activation the answer is for.
	InstanceID string
	// RefreshToken is the token the service rotated to when it answered ("" when it rotated none,
	// as a renewal does not). From the moment the service answered, the one stored before is dead.
	RefreshToken      string
	License           string
	ChannelCredential string
	RefreshAfter      time.Time
	PaidThrough       time.Time
	// Edition is the answer's own edition name, used when the license names none.
	Edition string
	// NoLaterThan, when set, bounds the next renewal: a renewal that confirms this server's token
	// right after an activation (Refresher.Confirm) never puts the next ordinary one later than the
	// activation had put it.
	NoLaterThan time.Time
}

// AcceptOutcome says what Accept did with the answer's license.
type AcceptOutcome string

const (
	// AcceptInstalled: the license is valid at this server's clock and is now license.key.
	AcceptInstalled AcceptOutcome = "installed"
	// AcceptKept: license.key already held a license of this activation at least as recent.
	AcceptKept AcceptOutcome = "kept"
	// AcceptHeld: the license starts after this server's clock (a clock behind the service's); it
	// is held in the state and installed when this clock reaches its start (InstallDue).
	AcceptHeld AcceptOutcome = "held"
	// AcceptClockAhead: the license has already ended at this server's clock.
	AcceptClockAhead AcceptOutcome = "clock_ahead"
	// AcceptUntrusted: the license does not verify against this build's keys, or names another
	// activation. Nothing of it is written; the refresh token is, if the activation is this server's.
	AcceptUntrusted AcceptOutcome = "untrusted"
	// AcceptSuperseded: while the renewal was asked, another writer changed this server's activation
	// (`olivares activate` moved it to another instance, a final refusal ended it): nothing written.
	AcceptSuperseded AcceptOutcome = "superseded"
)

// Accepted is what Accept and InstallDue did.
type Accepted struct {
	Outcome AcceptOutcome
	// License is the answer's license, when it verified.
	License license.Verified
	// ValidFrom is the held license's start by this server's clock (AcceptHeld).
	ValidFrom time.Time
	// Installed: license.key was replaced. CredentialWritten: channel-credential.tok was.
	Installed, CredentialWritten bool
	// CredentialStale: the channel credential on disk has ended at the service's clock and none
	// came to replace it: ask the service for a fresh one now.
	CredentialStale bool
	// Before is the license in place before, at this clock: valid or not, and its edition.
	BeforeValid   bool
	BeforeEdition string
	// Code and Detail say why a license was not installed (clock_ahead, license_signature_untrusted).
	Code, Detail string
}

// Changed reports whether what the root edition switcher acts on changed: the license in place
// (its edition, or its validity here) or the channel credential.
func (a Accepted) Changed(now time.Time) bool {
	if a.CredentialWritten {
		return true
	}
	if !a.Installed {
		return false
	}
	st := a.License.Status(now)
	return !a.BeforeValid || a.License.Edition(st) != a.BeforeEdition
}

// StartOf is when lic starts: its not_before, or its issued_at.
func StartOf(lic license.Verified) time.Time {
	if lic.IsCredentialV3() && !lic.Credential.NotBefore.IsZero() {
		return lic.Credential.NotBefore
	}
	return lic.IssuedAt()
}

func valid(s license.Status) bool { return s == license.StatusValid || s == license.StatusGrace }

// verifyLicense is blob verified against keys.
func verifyLicense(blob string, keys []ed25519.PublicKey) (license.Verified, bool) {
	blob = strings.TrimSpace(blob)
	if blob == "" {
		return license.Verified{}, false
	}
	for _, pub := range keys {
		if v, err := license.VerifyEnvelope(blob, pub); err == nil {
			return v, true
		}
	}
	return license.Verified{}, false
}

// forInstance reports whether lic is a license of activation inst.
func forInstance(lic license.Verified, inst string) bool {
	return !lic.IsCredentialV3() || lic.Credential.Deployment == "" || lic.Credential.Deployment == inst
}

// serviceClock is the license service's clock at this server's now, from a license it signed at
// its own clock (issued_at) and read at this server's receivedAt.
func serviceClock(lic license.Verified, receivedAt, now time.Time) time.Time {
	if receivedAt.IsZero() {
		return now
	}
	return lic.IssuedAt().Add(now.Sub(receivedAt))
}

// credentialFor reports whether token is a channel credential of activation inst, good at the
// service's clock at (it is the service that checks it at the package channel).
func credentialFor(token, inst string, keys []ed25519.PublicKey, at time.Time) (ChannelTokenClaims, bool) {
	if token == "" {
		return ChannelTokenClaims{}, false
	}
	claims, err := VerifyChannelToken(token, keys, at)
	if err != nil || claims.Subject != inst {
		return claims, false
	}
	return claims, true
}

// inPlace is license.key verified, with its status at now.
func inPlace(tx *Tx, keys []ed25519.PublicKey, now time.Time) (license.Verified, bool, bool, string) {
	lic, ok := verifyLicense(tx.License(), keys)
	if !ok {
		return license.Verified{}, false, false, ""
	}
	st := lic.Status(now)
	return lic, true, valid(st), lic.Edition(st)
}

// Accept stores a 200 answer of the license service for this server, under the activation's lock,
// in this order:
//
//  1. The refresh token the service rotated to, and the activation it names: the service rotated it
//     when it answered, the token stored before is dead from that instant, and nothing below (a
//     clock check, a wait, a refusal, a canceled context) may come before it. The state is the one
//     read under the lock, so a newer token another writer stored is never put back with an older
//     one: a renewal (expect set) stores its token only if the stored one is still the one it sent.
//  2. The license: installed when it is valid at this server's clock and newer than the one in
//     place; held in the state when it starts later; never installed when it has already ended here.
//  3. The channel credential: written when it is good at the service's clock and the license it
//     will stand beside is of its activation; otherwise kept with the held license.
//
// expect is the state a renewal was asked with (nil for an activation, which may start a new one,
// installed by install). Nothing here takes a context: once the answer is read, its storing
// is not interrupted.
func Accept(dataDir string, keys []ed25519.PublicKey, ans Answer, expect *RefreshState, install string, now time.Time) (Accepted, error) {
	var out acceptResult
	err := Update(dataDir, func(tx *Tx) error {
		out = accept(tx, keys, ans, expect, install, now)
		return out.err
	})
	return out.Accepted, err
}

type acceptResult struct {
	Accepted
	err error
}

func accept(tx *Tx, keys []ed25519.PublicKey, ans Answer, expect *RefreshState, install string, now time.Time) (r acceptResult) {
	cur := tx.State
	if cur != nil && cur.State != StateActive && expect != nil {
		cur = nil
	}
	lic, licOK := verifyLicense(ans.License, keys)
	licOK = licOK && forInstance(lic, ans.InstanceID)
	r.License = lic

	var next RefreshState
	switch {
	case expect != nil:
		// A renewal: it belongs to the activation it was asked for, if that is still this server's.
		if cur == nil || cur.InstanceID != expect.InstanceID || ans.InstanceID != expect.InstanceID {
			r.Outcome = AcceptSuperseded
			return r
		}
		next = *cur
		if ans.RefreshToken != "" && cur.RefreshToken == expect.RefreshToken {
			next.RefreshToken = ans.RefreshToken
		}
	case cur != nil && cur.InstanceID == ans.InstanceID:
		// An activation of the activation this server holds (the service rotated its token).
		next = *cur
		next.RefreshToken = ans.RefreshToken
	default:
		// A new activation for this server. The one stored before (if any) is still alive at the
		// service: it is replaced only by one whose license is authentic.
		if !licOK {
			r.Outcome = AcceptUntrusted
			r.Code = "license_signature_untrusted"
			r.Detail = "the license the license service returned does not verify against this build's license keys"
			return r
		}
		next = RefreshState{InstanceID: ans.InstanceID, RefreshToken: ans.RefreshToken}
	}
	if expect == nil {
		next.State, next.Reason = StateActive, ""
		next.ActivatedAt = now
		if install != "" {
			next.Install = install
		}
		if ed := strings.ToLower(strings.TrimSpace(ans.Edition)); next.Edition == "" && ed != "" && ed != license.EditionCommunity {
			next.Edition = ed
		}
	}

	// 1. The token first, alone, before any decision that can refuse. (A renewal that rotated
	// nothing has nothing to store yet.)
	if expect == nil || next.RefreshToken != cur.RefreshToken {
		if err := tx.WriteState(&next); err != nil {
			r.err = fmt.Errorf("store the activation's refresh token: %w", err)
			return r
		}
	}

	before, beforeOK, beforeValid, beforeEdition := inPlace(tx, keys, now)
	r.BeforeValid, r.BeforeEdition = beforeValid, beforeEdition
	if !licOK {
		r.Outcome, r.Code = AcceptUntrusted, "license_signature_untrusted"
		r.Detail = "the license the license service returned does not verify against this build's license keys"
		if cur == nil || cur.LastError != r.Code {
			next.LastError, next.LastErrorDetail = r.Code, r.Detail
			r.err = tx.WriteState(&next)
		}
		return r
	}

	// The next renewal by this server's clock: the service asks for it refresh_after - issued_at after
	// it signed, both at its own clock. A clock ahead of the service's would otherwise find every
	// refresh_after in its past and ask at every pass; one behind would ask late. Uniform ±10%
	// jitter spreads fleet renewals across [0.9d, 1.1d] to avoid synchronized rate-limit bursts.
	interval := 12 * time.Hour
	if !ans.RefreshAfter.IsZero() && ans.RefreshAfter.After(lic.IssuedAt()) {
		interval = ans.RefreshAfter.Sub(lic.IssuedAt())
	}
	refreshAfter := now.Add(refreshIntervalJitter(interval)).UTC()
	if !ans.NoLaterThan.IsZero() && refreshAfter.After(ans.NoLaterThan) {
		refreshAfter = ans.NoLaterThan.UTC()
	}
	status := lic.Status(now)
	start := StartOf(lic)
	svcNow := serviceClock(lic, now, now)
	claims, tokOK := credentialFor(ans.ChannelCredential, ans.InstanceID, keys, svcNow)

	switch {
	case valid(status):
		next.LastRefresh = now
		next.RefreshAfter = refreshAfter
		next.PaidThrough = ans.PaidThrough.UTC()
		next.LastError, next.LastErrorDetail = "", ""
		edition := strings.ToLower(strings.TrimSpace(lic.Edition(status)))
		if edition != "" && edition != license.EditionCommunity {
			next.Edition = edition
		}
		// Held renewals signed before this one are superseded by it.
		next.Held = dropHeld(next.Held, func(h HeldRenewal) bool {
			hl, ok := verifyLicense(h.License, keys)
			return !ok || !hl.IssuedAt().After(lic.IssuedAt())
		})
		newer := !beforeOK || !forInstance(before, ans.InstanceID) || before.IsCredentialV3() != lic.IsCredentialV3() ||
			lic.IssuedAt().After(before.IssuedAt()) || !beforeValid
		if ans.ChannelCredential != "" && !tokOK {
			// Good at the service's clock or not at all: a credential that already ended is not
			// written as if it were good. The one in place stays; a later renewal brings another.
			next.LastError, next.LastErrorDetail = "channel_token_untrusted", "the renewed package credential does not verify at the license service's clock"
		} else if tokOK {
			if _, err := VerifyChannelToken(ans.ChannelCredential, keys, now); err != nil {
				next.LastError = "clock_ahead"
				next.LastErrorDetail = fmt.Sprintf("This server's clock is about %s ahead of the license service's: the license was renewed, but its package channel credential has already ended at this server's clock, so the package channel cannot be checked here. Turn on time synchronization (timedatectl set-ntp true) or set the clock.",
					AboutDuration(now.Sub(svcNow)))
			}
		}
		if err := tx.WriteState(&next); err != nil {
			r.err = err
			return r
		}
		if newer {
			if err := tx.WriteLicense(ans.License); err != nil {
				r.err = err
				return r
			}
			r.Installed = true
			r.Outcome = AcceptInstalled
		} else {
			r.Outcome = AcceptKept
		}
		if newer && tokOK && !keepCredential(tx, keys, claims, next.RefreshAfter, now) {
			if err := tx.WriteChannelCredential(ans.ChannelCredential); err != nil {
				r.err = err
				return r
			}
			r.CredentialWritten = true
		}
		return r

	case now.Before(start) && valid(lic.Status(start)):
		// The license starts after this server's clock: the service signed it at its own clock,
		// which runs ahead of this one. It is held, and installed when this clock reaches its start;
		// the license in place keeps running until then. A newer answer that starts no later takes
		// the place of those held before it; the ones that start earlier stay, to bridge to it.
		next.LastRefresh = now
		next.RefreshAfter = refreshAfter
		next.PaidThrough = ans.PaidThrough.UTC()
		next.LastError, next.LastErrorDetail = "", ""
		h := HeldRenewal{License: strings.TrimSpace(ans.License), ValidFrom: start.UTC(), ReceivedAt: now}
		// Its credential is written at once if it may stand beside the license in place (same
		// activation, same edition) and the root switcher can check it at this clock (it starts
		// within ClockSkew); otherwise it waits with the license and is written when it installs.
		writeTok := false
		if tokOK {
			_, hereErr := VerifyChannelToken(ans.ChannelCredential, keys, now)
			if hereErr == nil && beforeOK && beforeValid && forInstance(before, ans.InstanceID) && SetMatchesEdition(claims.Set, beforeEdition) {
				writeTok = !keepCredential(tx, keys, claims, next.RefreshAfter, now)
			} else {
				h.ChannelCredential = strings.TrimSpace(ans.ChannelCredential)
			}
		}
		next.Held = dropHeld(next.Held, func(o HeldRenewal) bool { return !o.ValidFrom.Before(h.ValidFrom) })
		next.Held = append(next.Held, h)
		sort.SliceStable(next.Held, func(i, j int) bool { return next.Held[i].ValidFrom.Before(next.Held[j].ValidFrom) })
		if len(next.Held) > maxHeld {
			next.Held = next.Held[:maxHeld]
		}
		if err := tx.WriteState(&next); err != nil {
			r.err = err
			return r
		}
		if writeTok {
			if err := tx.WriteChannelCredential(ans.ChannelCredential); err != nil {
				r.err = err
				return r
			}
			r.CredentialWritten = true
		}
		r.Outcome, r.ValidFrom = AcceptHeld, h.ValidFrom
		return r
	}

	// The license has already ended at this server's clock: its clock is ahead of the service's
	// by more than the license's lease. The license in place keeps running until its own end.
	r.Outcome, r.Code = AcceptClockAhead, "clock_ahead"
	r.Detail = fmt.Sprintf("This server's clock is about %s ahead of the license service's: the license it issued is %s at this server's clock, which reads %s (the license service signed it at %s). %s; turn on time synchronization (timedatectl set-ntp true) or set the clock, and the next renewal completes.",
		AboutDuration(now.Sub(lic.IssuedAt())), status, now.UTC().Format(time.RFC3339), lic.IssuedAt().UTC().Format(time.RFC3339), keepSentence(before, beforeOK))
	next.LastError, next.LastErrorDetail = r.Code, printable(r.Detail, 600)
	if expect == nil {
		next.RefreshAfter, next.PaidThrough, next.LastRefresh = refreshAfter, ans.PaidThrough.UTC(), now
	}
	r.err = tx.WriteState(&next)
	return r
}

// keepSentence says until when the license in place keeps working.
func keepSentence(before license.Verified, ok bool) string {
	if !ok {
		return "This server has no other license"
	}
	if end := before.Term(); !end.IsZero() {
		return "The license in place keeps working until its lease ends (" + end.UTC().Format(time.RFC3339) + " by this server's clock)"
	}
	return "The license in place keeps working"
}

// keepCredential reports whether the channel credential on disk may stay instead of the new one
// (claims): same activation and set, valid here, and running past the next renewal by an hour. A
// renewal that changes nothing the root switcher acts on then wakes nothing.
func keepCredential(tx *Tx, keys []ed25519.PublicKey, claims ChannelTokenClaims, nextRefresh, now time.Time) bool {
	old, ok, err := ReadChannelCredential(tx.dir)
	if err != nil || !ok {
		return false
	}
	oc, err := VerifyChannelToken(old, keys, now)
	return err == nil && oc.Subject == claims.Subject && oc.Set == claims.Set &&
		time.Unix(oc.ExpiresAt, 0).After(nextRefresh.Add(time.Hour))
}

func dropHeld(held []HeldRenewal, drop func(HeldRenewal) bool) []HeldRenewal {
	out := held[:0:0]
	for _, h := range held {
		if !drop(h) {
			out = append(out, h)
		}
	}
	return out
}

// InstallDue installs, under the activation's lock and onto the state as it is now, the newest
// held renewal whose start this server's clock has reached, and drops the held renewals it
// supersedes or that can no longer be installed. A held renewal carries only its license (and a
// channel credential that could not be written beside the license in place): the refresh token,
// the instance and everything else are the state's as read now. A channel credential that has
// already ended at the service's clock is not written (CredentialStale: ask for a fresh one).
func InstallDue(dataDir string, keys []ed25519.PublicKey, now time.Time) (Accepted, error) {
	var out Accepted
	err := Update(dataDir, func(tx *Tx) error {
		cur := tx.State
		if cur == nil || cur.State != StateActive || len(cur.Held) == 0 {
			return nil
		}
		next := *cur
		var due *HeldRenewal
		var dueLic license.Verified
		next.Held = dropHeld(cur.Held, func(h HeldRenewal) bool {
			lic, ok := verifyLicense(h.License, keys)
			if !ok || !forInstance(lic, cur.InstanceID) {
				return true
			}
			st := lic.Status(now)
			if now.Before(h.ValidFrom) && !valid(st) {
				return !valid(lic.Status(h.ValidFrom)) // keep it unless it can never be valid here
			}
			if valid(st) && (due == nil || lic.IssuedAt().After(dueLic.IssuedAt())) {
				hc := h
				due, dueLic = &hc, lic
			}
			return true
		})
		if due == nil {
			if len(next.Held) == len(cur.Held) {
				return nil
			}
			return tx.WriteState(&next)
		}
		before, beforeOK, beforeValid, beforeEdition := inPlace(tx, keys, now)
		out.BeforeValid, out.BeforeEdition, out.License = beforeValid, beforeEdition, dueLic
		newer := !beforeOK || !forInstance(before, cur.InstanceID) || !beforeValid || dueLic.IssuedAt().After(before.IssuedAt())
		status := dueLic.Status(now)
		if ed := strings.ToLower(strings.TrimSpace(dueLic.Edition(status))); newer && ed != "" && ed != license.EditionCommunity {
			next.Edition = ed
		}
		if err := tx.WriteState(&next); err != nil {
			return err
		}
		if !newer {
			out.Outcome = AcceptKept
			return nil
		}
		if err := tx.WriteLicense(due.License); err != nil {
			return err
		}
		out.Outcome, out.Installed = AcceptInstalled, true
		svcNow := serviceClock(dueLic, due.ReceivedAt, now)
		if due.ChannelCredential != "" {
			if _, ok := credentialFor(due.ChannelCredential, cur.InstanceID, keys, svcNow); ok {
				if err := tx.WriteChannelCredential(due.ChannelCredential); err != nil {
					return err
				}
				out.CredentialWritten = true
				return nil
			}
		}
		// The credential on disk: still good at the service's clock and of this activation and
		// edition, or ask for a fresh one now (a server that slept past the credential's day).
		old, ok, _ := ReadChannelCredential(tx.dir)
		claims, good := credentialFor(old, cur.InstanceID, keys, svcNow)
		if !ok || !good || !SetMatchesEdition(claims.Set, strings.ToLower(dueLic.Edition(status))) {
			out.CredentialStale = true
		}
		return nil
	})
	return out, err
}

// NextHeldStart is the start of the first renewal held in st after now (zero when none).
func NextHeldStart(st *RefreshState, now time.Time) time.Time {
	if st == nil {
		return time.Time{}
	}
	for _, h := range st.Held {
		if h.ValidFrom.After(now) {
			return h.ValidFrom
		}
	}
	return time.Time{}
}

// HeldSentence says, for license status and Settings › Edition, that a renewal waits for this
// server's clock: by how much the clock is behind and when the renewal takes effect. "" when none.
func HeldSentence(st *RefreshState, now time.Time) string {
	start := NextHeldStart(st, now)
	if start.IsZero() {
		return ""
	}
	behind := time.Duration(0)
	for _, h := range st.Held {
		if h.ValidFrom.Equal(start) && !h.ReceivedAt.IsZero() {
			behind = h.ValidFrom.Sub(h.ReceivedAt)
		}
	}
	return fmt.Sprintf("This server's clock is about %s behind the license service's: the license service renewed this server's license, and the renewed license takes effect at %s by this server's clock (in %s). The license in place keeps working until then. Turn on time synchronization (timedatectl set-ntp true) or set the clock.",
		AboutDuration(behind), start.UTC().Format(time.RFC3339), AboutDuration(start.Sub(now)))
}
