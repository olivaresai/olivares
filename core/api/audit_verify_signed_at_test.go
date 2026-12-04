// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import (
	"context"
	"testing"
)

// TestAuditVerifyNamesWhenTheLatestEntryWasSigned: the ledger's verdict says when
// the newest attested entry was signed (the time of the checkpoint that attests
// it), so the ledger can say «Chain verified · last entry signed at …». A ledger
// with nothing attested yet names no time.
func TestAuditVerifyNamesWhenTheLatestEntryWasSigned(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	virgin := checkpointsOf(t, h.do("GET", "/v1/audit/verify", admin, nil, tenantHdr(tenant)))
	if at, named := virgin["latest_attested_at"]; named {
		t.Fatalf("nothing is attested yet, but the verdict names a signing time %v", at)
	}

	ev, ok, err := h.signer.Checkpoint(context.Background(), h.st, tenant)
	if err != nil || !ok {
		t.Fatalf("checkpoint = (%v, %v)", ok, err)
	}
	cps := checkpointsOf(t, h.do("GET", "/v1/audit/verify", admin, nil, tenantHdr(tenant)))
	if got, want := cps["latest_attested_at"], ev.OccurredAt.String(); got != want {
		t.Fatalf("latest_attested_at = %v, want %q, the time of the checkpoint (body %v)", got, want, cps)
	}
}
