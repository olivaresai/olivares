// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// A removed person's adopted engine key does not outlive them: the retirement step that
// retires their own accounts revokes the record each one runs on, in the same transaction,
// and the sealed value is destroyed once it commits.
func TestRemovingTheAdopterRevokesTheirAdoptedKey(t *testing.T) {
	a := adoptAsTheOnlyEditor(t)
	ctx := context.Background()
	req := auth.RetirementRequest{Tenant: a.tenant, User: a.anaID, Generation: 1}
	if err := a.h.st.AuthView(ctx, func(as store.AuthScope) error {
		reader, ok := as.(store.AuthUserAuthorityEvidenceScope)
		if !ok {
			return errors.New("the store exposes no user authority evidence")
		}
		fact, err := reader.ReadUserAuthorityFact(ctx, req.User)
		req.UserAuthority = fact.Version
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.RetirementStep().RetireUser(ctx, req); err != nil {
		t.Fatalf("retire the adopter: %v", err)
	}
	rec, err := a.m.GetProviderRecord(ctx, a.tenant, a.record)
	if err != nil || rec.State != ProviderRecordRevoked {
		t.Fatalf("the removed person's adopted record = %+v %v, want revoked", rec, err)
	}
	if n := a.vault.count(); n != 0 {
		t.Fatalf("sealed values after the removal = %d, want none", n)
	}
	if got := acctAuditsOf(t, a.m, a.tenant, "sessions.provider_record.revoke"); len(got) != 1 || got[0].meta["provider_ref"] != a.record {
		t.Fatalf("revoke audits = %+v, want one for the adopted record", got)
	}
	// A second pass finds it revoked and changes nothing.
	if _, err := a.m.RetirementStep().RetireUser(ctx, req); err != nil {
		t.Fatalf("a second pass: %v", err)
	}
	if got := acctAuditsOf(t, a.m, a.tenant, "sessions.provider_record.revoke"); len(got) != 1 {
		t.Fatalf("revoke audits after a second pass = %d, want one", len(got))
	}
}
