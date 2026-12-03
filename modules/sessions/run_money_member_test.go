// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// TestMoney_AMemberReadsNoCostOfTheirOwnSessions: a member works in a portal that shows no
// money (COURSE.md J6, EDITIONS.md I10) and holds no provider account, so what their own
// sessions cost is not theirs to read: none of their session answers carries a cost field,
// the run they started included, and GET /usage, which is not a member's place, answers
// 403. The member role is Business's (I10): only that build gives it. A viewer and an editor,
// who hold the provider accounts' read, still read what their own sessions cost without
// finops:spend:read, in Community, Engineer and Business (EDITIONS.md U1). The usage page is
// Engineer's (U2): a build without it refuses GET /usage to every caller, naming Engineer.
func TestMoney_AMemberReadsNoCostOfTheirOwnSessions(t *testing.T) {
	for _, edition := range []struct {
		name               string
		usage, cost, steer func() error
		givesMember        bool
	}{
		{name: "Community"},
		{name: "Engineer", usage: usageOfOthersLicensed},
		{name: "Business", usage: usageOfOthersLicensed, cost: costOfOthersLicensed, steer: steerOthersLicensed, givesMember: true},
	} {
		t.Run(edition.name, func(t *testing.T) {
			for _, caller := range []struct {
				role      string
				wantCosts bool
			}{
				{auth.RoleMember, false},
				{auth.RoleViewer, true},
				{auth.RoleEditor, true},
			} {
				if caller.role == auth.RoleMember && !edition.givesMember {
					continue
				}
				t.Run(caller.role, func(t *testing.T) {
					m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
					email := caller.role + "@acme.test"
					h := newHarnessWithPolicy(t, m, denySpendTo{email: true}, func(o *api.Options) {
						if edition.givesMember {
							o.Authenticator.SetMemberRoleGate(func() error { return nil })
						}
					})
					admin := h.adminLogin()
					tenant := h.createOrg(admin, "acme")
					person := h.userToken(admin, tenant, email, caller.role)
					m.rt.UsageOfOthers, m.rt.CostOfOthers, m.rt.SteerOthers = edition.usage, edition.cost, edition.steer

					ctx := context.Background()
					if err := m.onEdge(ctx, tenant.String(), sessEdge("sess-1", "file", "/a", sdkmodel.ModeRead, "Read", baseTime)); err != nil {
						t.Fatal(err)
					}
					if err := m.onCost(ctx, tenant.String(), sdkmodel.CostSample{SessionRef: "sess-1", InputTokens: 10, OutputTokens: 3, CostMicroUSD: 5, OccurredAt: baseTime}); err != nil {
						t.Fatal(err)
					}
					// The person started the run and its session: every answer below is about
					// their own session only.
					seedUsageRuns(t, h, tenant, []model.Record{{colRunUsageModelRef: "m", colRunInputTokens: int64(10), colRunCostMicroUSD: int64(7)}})
					launchedBy(t, h, tenant, person, "run-usage-0000")
					linkLiveRow(t, h, tenant, "sess-1", "run-usage-0000")

					for _, path := range []string{"/runs", "/runs/run-usage-0000", "/live", "/live/sess-1"} {
						r := h.do("GET", "/v1/m/sessions"+path, person, tenantHdr(tenant))
						if r.code != http.StatusOK {
							t.Fatalf("%s %s = %d %s, want 200", caller.role, path, r.code, r.raw)
						}
						if keys := costKeys(t, r.raw); (len(keys) > 0) != caller.wantCosts {
							t.Errorf("%s %s about their own session: cost fields %v, want cost=%t: %s", caller.role, path, keys, caller.wantCosts, r.raw)
						}
					}
					r := h.do("GET", "/v1/m/sessions/usage?group_by=model", person, tenantHdr(tenant))
					if !caller.wantCosts {
						if r.code != http.StatusForbidden {
							t.Fatalf("member /usage = %d %s, want 403", r.code, r.raw)
						}
						return
					}
					if !usagePageHeld {
						if r.code != http.StatusForbidden || !strings.Contains(r.raw, `"edition":"engineer"`) {
							t.Fatalf("%s /usage in a build without the usage page = %d %s, want 403 naming Engineer", caller.role, r.code, r.raw)
						}
						return
					}
					if r.code != http.StatusOK || len(costKeys(t, r.raw)) == 0 {
						t.Errorf("%s /usage of their own runs = %d, cost fields %v, want 200 with their cost: %s", caller.role, r.code, costKeys(t, r.raw), r.raw)
					}
				})
			}
		})
	}
}
