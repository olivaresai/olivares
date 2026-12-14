// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person removed from an organization stops receiving its live session rows on the home
// stream they opened before the removal, whether they belonged to that organization alone or
// still belong to another (the second case kept delivering before 1.0.2). A person who was
// not removed keeps their stream. Real authentication, membership rows and removal route.
func TestARemovedPersonsOpenHomeStreamEnds(t *testing.T) {
	previous := terminalStreamRecheck
	terminalStreamRecheck = 50 * time.Millisecond
	t.Cleanup(func() { terminalStreamRecheck = previous })
	for _, tc := range []struct {
		name    string
		another bool
	}{{"sole", false}, {"also-in-another", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
			f.m.useCommunicationRequestAuthoritySources(f.authr, &communicationAuthoritySourceRecorder{})
			admin := f.adminLogin()
			tenant := f.createOrg(admin, "removed-home")
			other := f.createOrg(admin, "removed-home-other")
			leaver := f.memberAs(t, admin, tenant, "leaver@removed-home.test", "", auth.RoleAdmin)
			keeper := f.memberAs(t, admin, tenant, "keeper@removed-home.test", "", auth.RoleAdmin)
			ctx := t.Context()
			person, err := f.authr.Authenticate(ctx, leaver)
			if err != nil {
				t.Fatal(err)
			}
			if tc.another {
				if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
					_, err := as.Memberships().Create(ctx, model.Membership{UserID: person.UserID, TargetTenantID: other, Role: auth.RoleEditor})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			const nobodys = "run-nobody-launched"
			seedProfileRunRows(t, f.st, tenant, "", nobodys)
			removed := openHomeStream(t, f.harness, leaver, tenant)
			kept := openHomeStream(t, f.harness, keeper, tenant)
			publish := func(row string) {
				f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: row, RunRef: nobodys, CurrentAction: "Read"}})
			}
			hears := func(frames <-chan streamArrival, who, row string) {
				t.Helper()
				select {
				case a := <-frames:
					if a.err != nil || a.dto.LiveRef != row {
						t.Fatalf("%s's stream gave %+v, want the frame %q", who, a, row)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s did not hear %q", who, row)
				}
			}
			publish("before")
			hears(removed, "the leaver", "before")
			hears(kept, "the keeper", "before")

			if r := f.do(http.MethodDelete, "/v1/members/"+person.UserID.String(), admin, tenantHdr(tenant)); r.code != http.StatusNoContent && r.code != http.StatusOK {
				t.Fatalf("remove the leaver = %d %s", r.code, r.raw)
			}
			// Twenty rechecks pass, then a row of the organization is published.
			time.Sleep(20 * terminalStreamRecheck)
			publish("after")
			select {
			case a := <-removed:
				if a.err == nil {
					t.Fatalf("the open stream still delivered after the removal: %+v", a.dto)
				}
			case <-time.After(time.Second):
				t.Fatal("the removed person's stream stayed open after the removal")
			}
			hears(kept, "the keeper", "after")
		})
	}
}
