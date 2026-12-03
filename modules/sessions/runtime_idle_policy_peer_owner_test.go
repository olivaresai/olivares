// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A working peer holds an idle session open so a person's linked sessions are not stopped
// under each other. The idle policy has no caller to ask, so it asks the stored rows the one
// relation a peer send asks (sameLauncher): a listed link or a same-template rule holds the
// other end open only when both runs record the same launcher, whichever row carries the
// link. Another person's working session never keeps this one from its idle stop: a link
// whose sends are refused holds nothing open, and oversight does not widen it.
func TestAnotherPersonsIdleSessionIsNotKeptOpenByAPeerRuleItDoesNotReach(t *testing.T) {
	for _, link := range []string{"a list on the idle session", "a list on the working session",
		"same-template on the idle session", "same-template on the working session"} {
		for _, own := range []bool{true, false} {
			name := link + ", another person's working session"
			if own {
				name = link + ", the same person's working session"
			}
			t.Run(name, func(t *testing.T) {
				f, _, _ := idlePolicyFixture(t)
				peer := f.h.doJSON("POST", "/v1/m/sessions/runs", f.admin, map[string]any{"provider_profile_ref": f.b}, f.hdr)
				if peer.code != 201 {
					t.Fatal(peer.raw)
				}
				peerRef := peer.body["run_ref"].(string)
				working, _ := f.m.loadRun(t.Context(), f.tenant, peerRef)
				idle, _ := f.m.loadRun(t.Context(), f.tenant, f.runRef)
				// Who started each, as a person's launch records it.
				launcher, another := model.NewID().String(), model.NewID().String()
				setRunColumn(t, f, colRunLauncherUserID, launcher)
				if own {
					another = launcher
				}
				setPeerColumn(t, f, peerRef, colRunLauncherUserID, another)
				switch link {
				case "a list on the idle session":
					setRunColumn(t, f, colRunPeers, `["`+working.String(colRunClaimSID)+`"]`)
				case "a list on the working session":
					setPeerColumn(t, f, peerRef, colRunPeers, `["`+idle.String(colRunClaimSID)+`"]`)
				case "same-template on the idle session":
					setRunColumn(t, f, colTemplateID, "idle-template")
					setRunColumn(t, f, colRunPeersRule, sameTemplatePeerRule)
					setPeerColumn(t, f, peerRef, colTemplateID, "idle-template")
				default:
					setRunColumn(t, f, colTemplateID, "idle-template")
					setPeerColumn(t, f, peerRef, colTemplateID, "idle-template")
					setPeerColumn(t, f, peerRef, colRunPeersRule, sameTemplatePeerRule)
				}
				// With Business oversight on the answer is the same.
				f.m.rt.SteerOthers = steerOthersLicensed
				f.m.sweepIdleAutoStop(t.Context())
				now, _ := f.m.getRun(t.Context(), f.tenant, f.runRef)
				switch {
				case own && now.State == stateStopped:
					t.Errorf("a person's own working session did not hold their idle session open: state=%q reason=%q", now.State, now.Reason)
				case !own && (now.State != stateStopped || now.Reason != idlePolicyReason):
					t.Errorf("another person's working session held this idle session open: state=%q reason=%q", now.State, now.Reason)
				}
				// The working session is never stopped by this sweep: it is not idle.
				if other, _ := f.m.getRun(t.Context(), f.tenant, peerRef); other.State == stateStopped {
					t.Errorf("the working session was stopped: reason=%q", other.Reason)
				}
			})
		}
	}
}
