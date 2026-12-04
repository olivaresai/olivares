// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// When an administrator under oversight stops another person's session, the person sees
// why: the reason the administrator gave is the run's reason, which the person's own read
// of the run returns and the console's run detail shows. The Business cockpit's Stop
// requires a reason and sends it here (StopManagedRun).
func TestAnOverseersStopReasonIsTheReasonThePersonReadsOnTheirRun(t *testing.T) {
	for _, be := range managedStopBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			f := newManagedStopFixture(t, be.config(t))
			f.m.WorkAuthorizer = f.authz // the engine's authorizer, as boot.go wires it
			ana := f.operator("ana@w2.test", auth.RoleEditor, true, 2*time.Minute)
			marta := f.operator("marta@w2.test", auth.RoleAdmin, true, 2*time.Minute)

			dto, lr := f.launch("thread-stop-reason")
			stampLauncher(t, f.m, f.tenant, dto.RunRef, ana.UserID)
			f.m.rt.SteerOthers = steerOthersLicensed
			t.Cleanup(func() { f.m.rt.SteerOthers = nil })

			const why = "Stopped by the security team: it pushed to the release branch"
			req := f.request(marta, dto, lr.launchID, "stop-reason-overseer")
			req.Reason = why
			if res, err := f.call(req); err != nil || res.Outcome != ManagedStopStopped {
				t.Fatalf("administrator under oversight: outcome = %q (%s), %v; want stopped", res.Outcome, res.Detail, err)
			}

			got, err := f.m.getRun(context.Background(), f.tenant, dto.RunRef)
			if err != nil {
				t.Fatalf("read the stopped run: %v", err)
			}
			if got.State != stateStopped || got.Reason != why {
				t.Fatalf("the person's run reads state %q, reason %q; want %q with the administrator's reason %q",
					got.State, got.Reason, stateStopped, why)
			}
		})
	}
}
