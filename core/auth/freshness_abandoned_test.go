// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A freshness answer the caller did not wait for is no stale data: the step-up gate stays
// closed and files the decision as abandoned, so the transport answers 408. A port that
// fails under a live caller is told as such, and an instant that passed stays stale data.
func TestAFreshnessReadItsCallerLeftIsNoStaleRefusal(t *testing.T) {
	f := newTOTPFixture(t)
	login, err := f.loginAs(f.admin.Email)
	if err != nil {
		t.Fatalf("admin login: %v", err)
	}
	for _, tc := range []struct {
		name      string
		source    func(ctx context.Context, leave func()) (time.Time, error)
		abandoned bool
		want      error
	}{
		{"the caller left during the read", func(ctx context.Context, leave func()) (time.Time, error) {
			leave()
			return time.Time{}, ctx.Err()
		}, true, auth.ErrRightsDataUnavailable},
		{"the port failed and the caller is there", func(context.Context, func()) (time.Time, error) {
			return time.Time{}, errors.New("directory cache unreadable")
		}, false, auth.ErrRightsDataUnavailable},
		{"the instant had passed before the caller left", func(_ context.Context, leave func()) (time.Time, error) {
			leave()
			return time.Now().Add(-time.Second), nil
		}, false, auth.ErrRightsDataStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own, leave := context.WithCancel(f.ctx)
			defer leave()
			ctx := auth.WithStepUpSource(auth.WithRequest(own), fixedPolicy(auth.StepUpNone))
			f.a.WithFreshnessSource(func(ctx context.Context, _ model.ID) (time.Time, error) { return tc.source(ctx, leave) })
			p, err := f.a.Authenticate(ctx, login.Token)
			if err != nil {
				t.Fatalf("authenticate: %v", err)
			}
			route := auth.RouteMetadata{MinimumAAL: auth.AAL3}
			if !route.RequiresStepUp(ctx, p) {
				t.Fatal("the step-up gate opened without a freshness answer")
			}
			kept := 0
			auth.NewAuthorizer(nil).RecordStepUpRefusal(auth.WithAuthorizationRecording(ctx, func(auth.AuthorizationRecord) { kept++ }),
				auth.Request{Principal: p, Permission: "core:member:read", Tenant: model.NewTenantID(), Route: route})
			if (kept == 0) != tc.abandoned {
				t.Errorf("%d refusals kept in the authorization history, abandoned = %v", kept, tc.abandoned)
			}
			if got := auth.DecisionAbandoned(ctx); got != tc.abandoned {
				t.Errorf("DecisionAbandoned = %v, want %v", got, tc.abandoned)
			}
			if err := auth.StepUpRefusal(ctx, p); !errors.Is(err, tc.want) {
				t.Errorf("refusal = %v, want %v", err, tc.want)
			}
		})
	}
}

// Every sign-in and step-up that asks the freshness port tells its three refusals apart: data
// past its instant is stale, a port that did not answer a caller who waits is unavailable, and
// a caller who left was refused nothing (no ledger row, and the transport answers 408).
func TestASignInOrStepUpWhoseFreshnessWasNotReadSaysSo(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testUnreadFreshness(t, newTOTPFixture(t)) })
	t.Run("postgres", func(t *testing.T) {
		st, _ := openLoginCapabilityPostgres(t)
		testUnreadFreshness(t, newTOTPFixtureOn(t, st))
	})
}

func testUnreadFreshness(t *testing.T, f *totpFixture) {
	principal := func(email string) auth.Principal {
		t.Helper()
		res, err := f.loginAs(email)
		if err != nil {
			t.Fatalf("login %s: %v", email, err)
		}
		if email == f.user.Email {
			f.enrolFactor(res.Token)
		}
		p, err := f.a.Authenticate(f.ctx, res.Token)
		if err != nil {
			t.Fatalf("authenticate %s: %v", email, err)
		}
		return p
	}
	admin, user := principal(f.admin.Email), principal(f.user.Email)
	link, _, err := f.a.CreateSessionPairing(auth.WithStepUpSource(f.ctx, fixedPolicy(auth.StepUpNone)), admin, "Phone")
	if err != nil {
		t.Fatalf("create pairing: %v", err)
	}
	const password = "correct horse battery staple"
	acts := []struct {
		name   string
		stepUp bool
		do     func(context.Context) error
	}{
		{"password", false, func(ctx context.Context) error {
			_, err := f.a.LoginFrom(ctx, f.admin.Email, password, "127.0.0.1", nil)
			return err
		}},
		{"password of an account with a code factor", false, func(ctx context.Context) error {
			_, err := f.a.LoginFrom(ctx, f.user.Email, password, "127.0.0.1", nil)
			return err
		}},
		{"paired device", false, func(ctx context.Context) error {
			_, _, err := f.a.AcceptSessionPairing(ctx, link, "127.0.0.1")
			return err
		}},
		{"passkey step-up", true, func(ctx context.Context) error {
			_, err := f.a.ElevateSession(ctx, admin, "webauthn", auth.AAL3)
			return err
		}},
		{"code step-up", true, func(ctx context.Context) error {
			return f.a.StepUpWithTOTP(ctx, user, "000000", "127.0.0.1", nil)
		}},
	}
	sessions := func() int { return f.countSessions(t, f.admin.ID) + f.countSessions(t, f.user.ID) }
	for _, act := range acts {
		for _, port := range []struct {
			name   string
			answer func(ctx context.Context, leave func()) (time.Time, error)
			want   error
			reason string // the ledger's, empty when it holds no row
		}{
			{"past", func(context.Context, func()) (time.Time, error) {
				return time.Now().Add(-time.Second), nil
			}, auth.ErrRightsDataStale, "rights_data_stale"},
			{"unread", func(context.Context, func()) (time.Time, error) {
				return time.Time{}, errors.New("directory cache unreadable")
			}, auth.ErrRightsDataUnavailable, "rights_data_unavailable"},
			{"left", func(ctx context.Context, leave func()) (time.Time, error) {
				leave()
				return time.Time{}, ctx.Err()
			}, auth.ErrRightsDataUnavailable, ""},
		} {
			t.Run(act.name+"/"+port.name, func(t *testing.T) {
				count := func() map[string]int {
					n := map[string]int{}
					for _, reason := range []string{"rights_data_stale", "rights_data_unavailable"} {
						blocked, stepUp := refusalsAudited(t, f, reason)
						if act.stepUp {
							blocked = stepUp
						}
						n[reason] = blocked
					}
					return n
				}
				before, held := count(), sessions()
				own, leave := context.WithCancel(f.ctx)
				defer leave()
				ctx := auth.WithRequest(own)
				f.a.WithFreshnessSource(func(ctx context.Context, _ model.ID) (time.Time, error) { return port.answer(ctx, leave) })
				err := act.do(ctx)
				f.a.WithFreshnessSource(nil)
				if !errors.Is(err, port.want) {
					t.Errorf("refusal = %v, want %v", err, port.want)
				}
				if errors.Is(port.want, auth.ErrRightsDataUnavailable) && errors.Is(err, auth.ErrRightsDataStale) {
					t.Errorf("data nobody read is called out of date: %v", err)
				}
				if got := auth.DecisionAbandoned(ctx); got != (port.reason == "") {
					t.Errorf("DecisionAbandoned = %v, want %v", got, port.reason == "")
				}
				after := count()
				for reason, n := range before {
					want := n
					if reason == port.reason {
						want++
					}
					if after[reason] != want {
						t.Errorf("ledger rows for %s = %d, want %d", reason, after[reason], want)
					}
				}
				if got := sessions(); got != held {
					t.Errorf("sessions = %d, want %d: a refused sign-in left one", got, held)
				}
			})
		}
	}
	// Nothing was consumed by the refusals: the same pairing link still signs in.
	if _, _, err := f.a.AcceptSessionPairing(f.ctx, link, "127.0.0.1"); err != nil {
		t.Errorf("the pairing link after the port answers again: %v", err)
	}
}

// A right code refused only because the rights data did not answer is asked again, as the
// answer says: the same request signs in once the port answers, and the code is spent once.
func TestACodeRefusedOnUnreadRightsSignsInWhenTheyAnswer(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testCodeSignInAfterUnread(t, newTOTPFixture(t)) })
	t.Run("postgres", func(t *testing.T) {
		st, _ := openLoginCapabilityPostgres(t)
		testCodeSignInAfterUnread(t, newTOTPFixtureOn(t, st))
	})
}

func testCodeSignInAfterUnread(t *testing.T, f *totpFixture) {
	unread := func(context.Context, model.ID) (time.Time, error) {
		return time.Time{}, errors.New("directory cache unreadable")
	}
	gated := func(email string) string {
		t.Helper()
		res, err := f.loginAs(email)
		if err != nil || !res.RequiresMFA() {
			t.Fatalf("login %s = %+v, %v: want a pending second factor", email, res, err)
		}
		return res.MFAToken
	}
	first, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	codes := f.enrolFactor(first.Token)
	if err := f.a.SetRequireTOTPForAdmins(f.ctx, auth.Principal{Kind: auth.KindUser, UserID: f.admin.ID, CredID: model.NewID()}, true); err != nil {
		t.Fatalf("set policy: %v", err)
	}
	complete := func(token, code string) error {
		_, _, err := f.a.CompleteTOTPLogin(f.ctx, token, code, "127.0.0.1", nil)
		return err
	}
	toEnrol := gated(f.admin.Email)
	enroll, err := f.a.BeginTOTPEnrolmentForLogin(f.ctx, toEnrol, "Olivares AI")
	if err != nil {
		t.Fatalf("begin enrolment for login: %v", err)
	}
	for _, tc := range []struct {
		name, token, code string
		account           model.ID
		send              func(token, code string) error
	}{
		{"authenticator code", gated(f.user.Email), totpCodeFor(t, currentTOTPSecret(t, f, f.user.ID), time.Now()), f.user.ID, complete},
		{"recovery code", gated(f.user.Email), codes[0], f.user.ID, complete},
		{"forced enrolment", toEnrol, totpCodeFor(t, enroll.Secret, time.Now()), f.admin.ID, func(token, code string) error {
			_, _, codes, err := f.a.FinishTOTPEnrolmentForLogin(f.ctx, token, code, "127.0.0.1", nil)
			if err == nil && len(codes) != 10 {
				t.Errorf("recovery codes = %d, want 10", len(codes))
			}
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held := f.countSessions(t, tc.account)
			f.a.WithFreshnessSource(unread)
			err := tc.send(tc.token, tc.code)
			f.a.WithFreshnessSource(nil)
			if !errors.Is(err, auth.ErrRightsDataUnavailable) {
				t.Fatalf("refusal = %v, want %v", err, auth.ErrRightsDataUnavailable)
			}
			if got := f.countSessions(t, tc.account); got != held {
				t.Fatalf("sessions = %d, want %d: a refused sign-in left one", got, held)
			}
			if err := tc.send(tc.token, tc.code); err != nil {
				t.Fatalf("the same request once the port answers: %v", err)
			}
			if err := tc.send(tc.token, tc.code); !errors.Is(err, auth.ErrTOTPVerification) {
				t.Errorf("the pending sign-in after it signed in = %v, want %v", err, auth.ErrTOTPVerification)
			}
			if tc.account == f.user.ID {
				if err := complete(gated(f.user.Email), tc.code); !errors.Is(err, auth.ErrTOTPVerification) {
					t.Errorf("the spent code on a new sign-in = %v, want %v", err, auth.ErrTOTPVerification)
				}
			}
			if got := f.countSessions(t, tc.account); got != held+1 {
				t.Errorf("sessions = %d, want %d", got, held+1)
			}
		})
	}
}
