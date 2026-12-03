// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A person whose own account of the tool was retired cannot have another made yet, so the
// adoption would answer 409: the key is not offered to them.
func TestNoEngineKeyOfferBesideARetiredOwnAccount(t *testing.T) {
	m, h, _, root, tenant := adoptionHarness(t)
	hdr := tenantHdr(tenant)
	ana := h.userToken(root, tenant, "ana@retired.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", ana)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	own := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", ana, map[string]any{"driver": "claude"}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("own account = %d %s", own.code, own.raw)
	}
	retired := ProfileRetired
	if _, err := m.PatchProfile(context.Background(), tenant, own.body["account_ref"].(string), ProfilePatch{State: &retired}); err != nil {
		t.Fatal(err)
	}
	offer := h.do("GET", "/v1/m/sessions/engine-keys", ana, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 0 {
		t.Fatalf("offer beside a retired own account = %d %s, want none", offer.code, offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", ana, hdr); took.code != http.StatusConflict {
		t.Fatalf("adopt beside a retired own account = %d %s, want 409", took.code, took.raw)
	}
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("records = %v %v, want none", recs, err)
	}
}
