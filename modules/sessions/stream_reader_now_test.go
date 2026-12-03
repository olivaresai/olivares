// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// B1 6.2 (row 21): the stream's recheck reads its reader again, and every question the
// stream asks from then on is asked about the reader as they are now, not as they were when
// it opened. An administrator hears a run no person launched; demoted to editor while the
// stream is open, they keep the live read but, from the next recheck on, hear none of that
// run. Real authentication, admission and membership rows; the resolver is the engine's.
func TestTheStreamAsksAboutItsReaderAsTheyAreNow(t *testing.T) {
	previous := terminalStreamRecheck
	terminalStreamRecheck = 50 * time.Millisecond
	t.Cleanup(func() { terminalStreamRecheck = previous })
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	f.m.useCommunicationRequestAuthoritySources(f.authr, &communicationAuthoritySourceRecorder{})
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "reader-now")
	luis := f.memberAs(t, admin, tenant, "luis@reader-now.test", "", auth.RoleAdmin)
	const nobodys = "run-nobody-launched"
	seedProfileRunRows(t, f.st, tenant, "", nobodys)

	frames := openHomeStream(t, f.harness, luis, tenant)
	publish := func(row string) {
		f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: row, RunRef: nobodys, CurrentAction: "Read"}})
	}
	publish("before")
	select {
	case a := <-frames:
		if a.err != nil || a.dto.LiveRef != "before" {
			t.Fatalf("the administrator's stream gave %+v, want the frame of a run no person launched", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the administrator did not hear a run no person launched")
	}

	ctx := t.Context()
	person, err := f.authr.Authenticate(ctx, luis)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		members, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{eq("user_id", person.UserID.String())}, Limit: 10})
		if err != nil {
			return err
		}
		for _, member := range members {
			if member.TargetTenantID == tenant {
				member.Role = auth.RoleEditor
				_, err = as.Memberships().Update(ctx, member)
				return err
			}
		}
		return errors.New("membership missing")
	}); err != nil {
		t.Fatal(err)
	}
	// Several rechecks pass; the editor still holds the live read, so the stream stays open.
	time.Sleep(10 * terminalStreamRecheck)
	publish("after")
	select {
	case a := <-frames:
		if a.err == nil {
			t.Fatalf("demoted to editor, Luis still hears a run no person launched: %+v", a.dto)
		}
	case <-time.After(time.Second):
	}
}
