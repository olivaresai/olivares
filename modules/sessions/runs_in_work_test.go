// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// cockpitRead is one answer of GET /v1/m/sessions/cockpit: the refs and attention of the
// runs listed, and the counts.
type cockpitRead struct {
	code      int
	attention map[string]string
	counts    map[string]any
	raw       string
}

func readCockpit(t *testing.T, h *harness, token string, tenant model.TenantID) cockpitRead {
	t.Helper()
	r := h.do("GET", "/v1/m/sessions/cockpit", token, tenantHdr(tenant))
	out := cockpitRead{code: r.code, attention: map[string]string{}, raw: string(r.raw)}
	if r.code != http.StatusOK {
		return out
	}
	items, ok := r.body["items"].([]any)
	if !ok {
		t.Fatalf("GET /cockpit carries no items: %s", r.raw)
	}
	for _, it := range items {
		row := it.(map[string]any)
		ref, _ := row["run_ref"].(string)
		attention, _ := row["attention"].(string)
		out.attention[ref] = attention
	}
	out.counts, _ = r.body["counts"].(map[string]any)
	return out
}

func refsOf(attention map[string]string) []string {
	refs := make([]string, 0, len(attention))
	for ref := range attention {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return refs
}

// The cockpit shows a person's own sessions in work and nobody else's, whatever their role
// (every journey carries its refusal). Ana, an editor, sees
// her working, idle and waiting runs with their attention and counts, never her ended run,
// her colleague's runs or a run nobody launched. Leo, a member, reads his own the same way.
// Marta, the administrator, sees only her own: in Community, and under Business oversight
// too, because the view of everyone's sessions is the Business cockpit's, not this read.
func TestTheCockpitListsOnlyThePersonsOwnSessionsInWork(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	root := h.adminLogin()
	tenant := h.createOrg(root, "acme")
	person := func(email, role string) (id, token string) {
		t.Helper()
		r := h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "own-cockpit-pass1", "tenant": tenant.String(), "role": role}, nil)
		id, _ = r.body["id"].(string)
		if r.code != http.StatusCreated || id == "" {
			t.Fatalf("user %s = %d %s", email, r.code, r.raw)
		}
		r = h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "own-cockpit-pass1"}, nil)
		token, _ = r.body["token"].(string)
		if r.code != http.StatusOK || token == "" {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		return id, token
	}
	anaID, ana := person("ana-cockpit@test.io", auth.RoleEditor)
	martaID, marta := person("marta-cockpit@test.io", auth.RoleAdmin)
	leoID, leo := person("leo-cockpit@test.io", auth.RoleMember)

	now := model.NewTimestamp(time.Now().UTC()).String()
	quiet := model.NewTimestamp(time.Now().UTC().Add(-6 * time.Hour)).String()
	// run-usage-0000.. in this order (seedUsageRuns names them by index).
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunLauncherUserID: anaID, colState: stateRunning, colLastActivityAt: now},                   // 0000 Ana, working
		{colRunLauncherUserID: anaID, colState: stateRunning, colLastActivityAt: quiet},                 // 0001 Ana, idle
		{colRunLauncherUserID: anaID, colState: stateWaitingApproval, colApprovalRef: "apr-ana-launch"}, // 0002 Ana, needs her
		{colRunLauncherUserID: anaID, colState: stateStopped},                                           // 0003 Ana, ended
		{colRunLauncherUserID: martaID, colState: stateRunning, colLastActivityAt: now},                 // 0004 Marta, working
		{colRunLauncherUserID: martaID, colState: stateWaitingApproval, colApprovalRef: "apr-marta"},    // 0005 Marta, needs her
		{colState: stateRunning, colLastActivityAt: now},                                                // 0006 nobody's
		{colRunLauncherUserID: leoID, colState: stateRunning, colLastActivityAt: now},                   // 0007 Leo, working
	})

	got := readCockpit(t, h, ana, tenant)
	if got.code != http.StatusOK {
		t.Fatalf("Ana GET /cockpit = %d %s, want 200", got.code, got.raw)
	}
	want := map[string]string{"run-usage-0000": "working", "run-usage-0001": "idle", "run-usage-0002": "needs_you"}
	if len(got.attention) != len(want) {
		t.Errorf("Ana's cockpit = %v, want only her runs in work %v", got.attention, want)
	}
	for ref, attention := range want {
		if got.attention[ref] != attention {
			t.Errorf("Ana's %s attention = %q, want %q (listed: %v)", ref, got.attention[ref], attention, refsOf(got.attention))
		}
	}
	for _, ref := range []string{"run-usage-0003", "run-usage-0004", "run-usage-0005", "run-usage-0006", "run-usage-0007"} {
		if _, shown := got.attention[ref]; shown {
			t.Errorf("Ana's cockpit lists %s, which is not her own run in work", ref)
		}
	}
	for key, n := range map[string]float64{"sessions": 3, "working": 1, "idle": 1, "needs_you": 1} {
		if got.counts[key] != n {
			t.Errorf("Ana's counts[%s] = %v, want %v (counts %v)", key, got.counts[key], n, got.counts)
		}
	}

	got = readCockpit(t, h, leo, tenant)
	if got.code != http.StatusOK {
		t.Fatalf("Leo, a member, GET /cockpit = %d %s, want 200", got.code, got.raw)
	}
	if refs := refsOf(got.attention); len(refs) != 1 || refs[0] != "run-usage-0007" {
		t.Errorf("Leo's cockpit = %v, want only his own run run-usage-0007", refs)
	}
	if got.counts["sessions"] != float64(1) || got.counts["working"] != float64(1) || got.counts["needs_you"] != float64(0) {
		t.Errorf("Leo's counts = %v, want 1 session, working", got.counts)
	}

	for _, oversight := range []bool{false, true} {
		if oversight {
			m.rt.SteerOthers = steerOthersLicensed
		}
		got = readCockpit(t, h, marta, tenant)
		if got.code != http.StatusOK {
			t.Fatalf("Marta GET /cockpit (Business oversight %v) = %d %s, want 200", oversight, got.code, got.raw)
		}
		if refs := refsOf(got.attention); len(refs) != 2 || refs[0] != "run-usage-0004" || refs[1] != "run-usage-0005" {
			t.Errorf("Marta's cockpit (Business oversight %v) = %v, want only her own runs run-usage-0004 and run-usage-0005", oversight, refs)
		}
		if got.counts["sessions"] != float64(2) || got.counts["needs_you"] != float64(1) || got.counts["working"] != float64(1) {
			t.Errorf("Marta's counts (Business oversight %v) = %v, want 2 sessions, 1 working, 1 needing her", oversight, got.counts)
		}
	}
}
