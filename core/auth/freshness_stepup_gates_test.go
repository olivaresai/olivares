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

// Changing the console's exposure and lowering the administrative step-up policy evaluate
// the saved policy inside their own store write. When the freshness port did not answer,
// both refuse with ErrRightsDataUnavailable (and file the decision as not made so an
// abandoned request answers 408), while data that is past its instant or a missing step-up
// keeps ErrStepUpRequired.
func TestConsoleExposureAndStepUpLoweringKeepUnreadRightsSeparateFromStepUp(t *testing.T) {
	f := newTOTPFixture(t)
	setStepUpPolicy(t, f.ctx, f.st, auth.StepUpPasskey)
	f.a.ReloadStepUp()

	res, err := f.loginAs(f.admin.Email)
	if err != nil {
		t.Fatalf("admin login: %v", err)
	}
	defer f.a.WithFreshnessSource(nil)

	for _, tc := range []struct {
		name      string
		port      func(ctx context.Context, leave func()) (time.Time, error)
		aal       int
		wantErr   error
		wantStale bool
		leaves    bool
	}{
		{
			name: "unread rights while caller waits",
			port: func(context.Context, func()) (time.Time, error) {
				return time.Time{}, errors.New("freshness cache unavailable")
			},
			aal:     auth.AAL3,
			wantErr: auth.ErrRightsDataUnavailable,
		},
		{
			name: "unread rights after caller left",
			port: func(_ context.Context, leave func()) (time.Time, error) {
				leave()
				return time.Time{}, context.Canceled
			},
			aal:     auth.AAL3,
			wantErr: auth.ErrRightsDataUnavailable,
			leaves:  true,
		},
		{
			name: "rights past their instant keep the step-up refusal",
			port: func(context.Context, func()) (time.Time, error) {
				return time.Now().Add(-time.Second), nil
			},
			aal:       auth.AAL3,
			wantErr:   auth.ErrStepUpRequired,
			wantStale: true,
		},
		{
			name: "missing step-up keeps the step-up refusal",
			port: func(context.Context, func()) (time.Time, error) {
				return time.Time{}, nil
			},
			aal:     auth.AAL1,
			wantErr: auth.ErrStepUpRequired,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authedCtx := f.ctx
			reqBase, leave := context.WithCancel(f.ctx)
			defer leave()
			f.a.WithFreshnessSource(func(ctx context.Context, _ model.ID) (time.Time, error) {
				return tc.port(ctx, leave)
			})
			actor, err := f.a.Authenticate(authedCtx, res.Token)
			if err != nil {
				t.Fatalf("authenticate: %v", err)
			}
			actor.AAL = tc.aal

			// SetConsolePublicURL /SetAdminStepUp run their own store transaction on a live
			// context; when the caller left during Authenticate's freshness read, reqBase is
			// already canceled, so test both the decision marker on reqBase and the error on
			// a context whose store transaction can reach the gate.
			checkGate := func(label string, fn func(context.Context) error) {
				t.Helper()
				runParent := reqBase
				if tc.leaves {
					// Authenticate already ran leave(); use a fresh store-capable context
					// whose caller leaves right after the store reads AuthPolicy.
					runParent = f.ctx
				}
				reqCtx := auth.WithRequest(runParent)
				err := fn(reqCtx)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s error = %v, want %v", label, err, tc.wantErr)
				}
				if tc.wantErr == auth.ErrRightsDataUnavailable && errors.Is(err, auth.ErrStepUpRequired) {
					t.Fatalf("%s matched ErrStepUpRequired on unread rights: %v", label, err)
				}
				if tc.wantStale && errors.Is(err, auth.ErrStepUpPolicyUnavailable) {
					t.Fatalf("%s matched ErrStepUpPolicyUnavailable on stale rights: %v", label, err)
				}
				if tc.leaves {
					abandonedReq := auth.WithRequest(reqBase)
					_ = auth.StepUpSatisfied(abandonedReq, actor)
					if !auth.DecisionAbandoned(abandonedReq) {
						t.Fatalf("%s did not file left caller as abandoned", label)
					}
				}
			}

			checkGate("SetConsolePublicURL", func(ctx context.Context) error {
				return f.a.SetConsolePublicURL(ctx, actor, "https://olivares.example.test", auth.RelyingPartyChange{})
			})
			checkGate("SetAdminStepUp", func(ctx context.Context) error {
				return f.a.SetAdminStepUp(ctx, actor, auth.StepUpNone)
			})
		})
	}
}

// Ending a person's credentials in one organization reads the actor's session again inside its
// write, and that copy carries no freshness mark. The actor's own mark refuses first: rights the
// port did not answer for are ErrRightsDataUnavailable, rights past their instant keep
// ErrStepUpRequired, and neither ends anything.
func TestRevokeTenantCredentialsAsksTheActorsOwnFreshness(t *testing.T) {
	f := newTOTPFixture(t)
	tenant := f.tenantFor(t, "revoke-freshness")
	admin, err := f.loginAs(f.admin.Email)
	if err != nil {
		t.Fatalf("admin login: %v", err)
	}
	person, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("person login: %v", err)
	}
	defer f.a.WithFreshnessSource(nil)

	for _, tc := range []struct {
		name     string
		notAfter time.Time
		portErr  error
		wantErr  error
		ends     bool
	}{
		{name: "unread rights", portErr: errors.New("freshness cache unavailable"), wantErr: auth.ErrRightsDataUnavailable},
		{name: "rights past their instant", notAfter: time.Now().Add(-time.Second), wantErr: auth.ErrStepUpRequired},
		{name: "current rights", ends: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.a.WithFreshnessSource(func(context.Context, model.ID) (time.Time, error) { return tc.notAfter, tc.portErr })
			actor, err := f.a.Authenticate(f.ctx, admin.Token)
			if err != nil {
				t.Fatalf("authenticate: %v", err)
			}
			err = f.a.RevokeTenantCredentials(auth.WithRequest(f.ctx), actor, tenant, f.user.ID)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("RevokeTenantCredentials error = %v, want %v", err, tc.wantErr)
			}
			f.a.WithFreshnessSource(nil)
			after, err := f.a.Authenticate(f.ctx, person.Token)
			if err != nil {
				t.Fatalf("authenticate the person: %v", err)
			}
			if got := after.ExcludedFrom(tenant); got != tc.ends {
				t.Fatalf("person's session is excluded from the organization = %v, want %v", got, tc.ends)
			}
		})
	}
}
