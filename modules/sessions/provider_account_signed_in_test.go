// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestProviderAccount_ReportsWhenItWasLastSignedIn (, the «Expired» state, the
// Community half): the sign-in status read of an account says when the product last
// confirmed its sign-in, from the module's own community code, not through the account
// DTO the Engineer API file serves. The time is the account's own, in its own tenant;
// an account that was never signed in through the product has none.
func TestProviderAccount_ReportsWhenItWasLastSignedIn(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			tenant := ensureTenant(t, st, "last-signed-in-"+be.name)
			other := ensureTenant(t, st, "last-signed-in-other-"+be.name)
			a := newAcctAPI(m, st, tenant)
			refs := acctProfiles(t, m, tenant, "claude", 2)
			ref, plain := refs[0].Ref, refs[1].Ref
			if r := a.adopt(ref, "claude-b"); r.code != http.StatusOK {
				t.Fatalf("adopt = %d %s", r.code, r.raw)
			}
			ctx := context.Background()

			if at, ok := m.AccountSignedInAt(ctx, tenant, ref); ok {
				t.Fatalf("a never signed-in account has a time: %v", at)
			}
			signed := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
			if err := m.RecordAccountSignIn(ctx, tenant, ref, signed); err != nil {
				t.Fatalf("record: %v", err)
			}
			at, ok := m.AccountSignedInAt(ctx, tenant, ref)
			if !ok || !at.Equal(signed) {
				t.Fatalf("AccountSignedInAt = %v, %t, want %v", at, ok, signed)
			}
			// Another organization, an unnamed profile and a malformed reference have none:
			// nothing says whether the reference exists elsewhere.
			for name, c := range map[string]struct {
				tenant model.TenantID
				ref    string
			}{
				"another tenant": {other, ref},
				"unnamed":        {tenant, plain},
				"malformed":      {tenant, "not-a-ref"},
				"empty":          {tenant, ""},
			} {
				if got, ok := m.AccountSignedInAt(ctx, c.tenant, c.ref); ok {
					t.Errorf("%s: AccountSignedInAt = %v, want none", name, got)
				}
			}
		})
	}
}
