// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// usagePageHeld is whether this build carries the usage page (EDITIONS U2, Engineer). A shared
// test that reads usage totals across sessions expects the page's refusal where it is not held.
const usagePageHeld = false

// TestCommunityReadsAPersonTheUsageOfTheirOwnProviderAccount: in Olivares AI Community a
// person's own provider account carries the usage windows and the plan its tool reported, on
// the read (GET /v1/m/sessions/provider-accounts/{ref}) and on the list, in every edition
// (EDITIONS U7, 2026-11-16 17:49Z). The single read waits for the tool and
// the list does not. The Usage page, usage across sessions, stays Engineer's (EDITIONS U2).
// On the Community export this package compiles only when the per-account usage read is
// placed in Community: the export withholds what is placed above it.
func TestCommunityReadsAPersonTheUsageOfTheirOwnProviderAccount(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ana := h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ana)
	hdr := tenantHdr(tenant)
	const base = "/v1/m/sessions/provider-accounts"

	made := h.doJSON("POST", base+"/mine", ana, map[string]any{"driver": acctHomeDriver}, hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("Ana's own account = %d %s, want 201", made.code, made.raw)
	}
	ref, _ := made.body["account_ref"].(string)
	if ref == "" {
		t.Fatalf("Ana's own account names no reference: %s", made.raw)
	}

	// The account's tool, as the agenttools probe answers it for that account's own home.
	observed := time.Date(2026, 11, 16, 8, 15, 0, 0, time.UTC)
	resets := observed.Add(3 * time.Hour)
	var waits []bool
	m.rt.AccountUsage = func(_ context.Context, _ model.TenantID, driver, account string, wait bool) []AccountUsage {
		if driver != acctHomeDriver || account != ref {
			return nil
		}
		waits = append(waits, wait)
		return []AccountUsage{
			{Window: "five_hour", Label: "5-hour", Utilization: 40, ResetsAt: &resets, ObservedAt: observed},
			{Window: "seven_day", Label: "Weekly", Utilization: 78, ObservedAt: observed},
		}
	}
	m.rt.AccountPlan = func(_ context.Context, _ model.TenantID, driver, account string, _ bool) string {
		if driver == acctHomeDriver && account == ref {
			return "max"
		}
		return ""
	}
	want := []any{
		map[string]any{"window": "five_hour", "label": "5-hour", "utilization": 40.0, "resets_at": "2026-11-16T11:15:00Z", "observed_at": "2026-11-16T08:15:00Z"},
		map[string]any{"window": "seven_day", "label": "Weekly", "utilization": 78.0, "observed_at": "2026-11-16T08:15:00Z"},
	}

	got := h.do("GET", base+"/"+ref, ana, hdr)
	if got.code != http.StatusOK || !reflect.DeepEqual(got.body["usage"], want) || got.body["plan"] != "max" {
		t.Fatalf("Ana reads her own account = %d %s; want 200 with usage %v and plan max", got.code, got.raw, want)
	}

	list := h.do("GET", base, ana, hdr)
	if list.code != http.StatusOK {
		t.Fatalf("Ana lists accounts = %d %s", list.code, list.raw)
	}
	found := 0
	items, _ := list.body["items"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		if row["account_ref"] != ref {
			continue
		}
		found++
		if !reflect.DeepEqual(row["usage"], want) || row["plan"] != "max" {
			t.Errorf("the list shows Ana's own account as %v; want usage %v and plan max", row, want)
		}
	}
	if found != 1 {
		t.Fatalf("Ana's list holds her own account %d times, want once: %s", found, list.raw)
	}
	if !reflect.DeepEqual(waits, []bool{true, false}) {
		t.Fatalf("usage asks waited %v; want the read to wait and the list not to", waits)
	}
}
