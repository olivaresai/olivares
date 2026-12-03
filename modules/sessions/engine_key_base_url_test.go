// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A key the engine was started with for a gateway (ANTHROPIC_BASE_URL, OPENAI_BASE_URL)
// was issued by that gateway: the adopted record keeps the gateway's address, so the key
// never goes to the vendor's own. An address a provider record cannot hold is refused,
// and nothing is offered, made or sealed.

func TestTheAdoptedEngineKeyKeepsItsGateway(t *testing.T) {
	m, h, _, root, tenant := adoptionHarness(t)
	t.Setenv("ANTHROPIC_BASE_URL", "https://gateway.example.test/anthropic")
	hdr := tenantHdr(tenant)
	offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("offer with a gateway = %d %s, want the key", offer.code, offer.raw)
	}
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr)
	if took.code != http.StatusCreated {
		t.Fatalf("adopt with a gateway = %d %s", took.code, took.raw)
	}
	rec, err := m.GetProviderRecord(context.Background(), tenant, took.body["provider_record_ref"].(string))
	if err != nil || strings.TrimRight(rec.BaseURL, "/") != "https://gateway.example.test/anthropic" {
		t.Fatalf("the adopted record = %+v %v, want the gateway's address", rec, err)
	}
}

func TestAnEngineGatewayARecordCannotHoldIsRefused(t *testing.T) {
	m, h, vault, root, tenant := adoptionHarness(t)
	// Plain http to a public host carries the key in the clear: no record takes it.
	t.Setenv("ANTHROPIC_BASE_URL", "http://gateway.example.test")
	hdr := tenantHdr(tenant)
	offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 0 {
		t.Fatalf("offer with an unusable gateway = %d %s, want none", offer.code, offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); took.code != http.StatusConflict {
		t.Fatalf("adopt with an unusable gateway = %d %s, want 409", took.code, took.raw)
	}
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("records = %v %v, want none", recs, err)
	}
	if n := vault.count(); n != 0 {
		t.Fatalf("sealed values = %d, want none", n)
	}
	accounts, _, err := m.ListProviderAccounts(context.Background(), tenant, ProviderAccountFilter{Driver: "claude"}, model.Query{Limit: 10})
	if err != nil || len(accounts) != 0 {
		t.Fatalf("own accounts = %v %v, want none made", accounts, err)
	}
}
