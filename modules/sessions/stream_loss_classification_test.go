// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// lossResolver answers every reconstruction with err.
type lossResolver struct{ err error }

func (r lossResolver) ResolvePrincipalScope(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error) {
	return auth.Principal{}, r.err
}

// The stream's own recheck tells a loss from an outage: the store answering that the reader's
// membership is gone or that the organization excluded them ends the stream; evidence that
// cannot be read keeps it open until the next question.
func TestTheStreamTellsALostReaderFromAnOutage(t *testing.T) {
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "loss-or-outage")
	reader := f.memberAs(t, admin, tenant, "reader@loss-or-outage.test", "", auth.RoleAdmin)
	person, err := f.authr.Authenticate(t.Context(), reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		err  error
		open bool
	}{
		{"membership gone", fmt.Errorf("%w: %w: session user lacks a direct tenant membership", auth.ErrPrincipalEvidenceUnavailable, auth.ErrPrincipalTenantAccessLost), false},
		{"excluded", fmt.Errorf("%w: %w: session user is excluded from the tenant", auth.ErrPrincipalEvidenceUnavailable, auth.ErrPrincipalTenantAccessLost), false},
		{"credential gone", auth.ErrUnauthenticated, false},
		{"store outage", fmt.Errorf("%w: read session credential: %w", auth.ErrPrincipalEvidenceUnavailable, store.ErrStoreUnavailable), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.m.useCommunicationRequestAuthoritySources(lossResolver{tc.err}, &communicationAuthoritySourceRecorder{})
			mc := api.ModuleContext{Principal: person, Tenant: tenant}
			open, ended := f.m.streamStillOpen(t.Context(), &mc, "", "")
			if open != tc.open || ended {
				t.Fatalf("streamStillOpen = open %v ended %v, want open %v", open, ended, tc.open)
			}
		})
	}
}
