// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// keptOfTheCaller is what the run's row keeps of a person whose request waits for an approval.
func keptOfTheCaller(t *testing.T, m *Module, tenant model.TenantID, ref string) []string {
	t.Helper()
	row, err := m.loadRun(t.Context(), tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	cleared := model.Record{}
	clearQueuedLaunchAuthority(cleared)
	var kept []string
	for column := range cleared {
		if row[column] != nil && row.String(column) != "" {
			kept = append(kept, column)
		}
	}
	slices.Sort(kept)
	return kept
}

// A message that wakes a session and waits for an approval goes on waiting after a restart of the
// server, on the server that starts next: granted, the session starts and gets the message, as the
// person who wrote it; not granted, or no longer that person's to ask, nothing starts and nothing waits.
func TestAMessageThatWaitsForAnApprovalGoesOnAfterARestart(t *testing.T) {
	const kept = "kept while the approval waits"
	for _, tc := range []struct {
		name   string
		status string
		leaves bool // the person loses their account in between
		starts bool
	}{
		{"approved", "approved", false, true},
		{"rejected", "rejected", false, false},
		{"expired", "expired", false, false},
		{"approved for a person who has left", "approved", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &wakeApprovalGate{approvalRef: "apr-kept"}
			h, admin, tenant, prof, opts := startClassifiedOpenCodeHarness(t, gate)
			recPath := setOpenCodeFixture(t, prof, openCodeFixture{SessionID: "ses-kept"})
			hdr := tenantHdr(tenant)
			created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
				"provider_profile_ref": prof.Ref, "permission_mode": "default",
			}, hdr)
			if created.code != http.StatusCreated {
				t.Fatalf("create = %d %s", created.code, created.raw)
			}
			ref := created.body["run_ref"].(string)
			path := "/v1/m/sessions/runs/" + ref
			waitFor(t, "conversation id", func() bool {
				return h.do(http.MethodGet, path, admin, hdr).body["provider_conversation_id"] == "ses-kept"
			})
			if s := h.doJSON(http.MethodPost, path+"/stop", admin, nil, hdr); s.code != http.StatusOK {
				t.Fatalf("stop = %d %s", s.code, s.raw)
			}
			setRunColumns(t, h.m, tenant, ref, model.Record{colReason: idlePolicyReason})
			gate.setState(true, "")
			if w := h.doJSON(http.MethodPost, path+"/input", admin, map[string]any{"text": kept}, hdr); w.code != http.StatusAccepted ||
				w.body["stashed"] != true || w.body["resume_approval_ref"] != "apr-kept" {
				t.Fatalf("message to the sleeping session = %d %s, want it kept for the approval", w.code, w.raw)
			}
			if err := h.m.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			if tc.leaves {
				p, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
				if err != nil {
					t.Fatal(err)
				}
				if err := h.st.AuthMutate(t.Context(), func(sc store.AuthScope) error {
					user, err := sc.Users().Get(t.Context(), p.UserID)
					if err != nil {
						return err
					}
					user.Status = model.StatusInactive
					_, err = sc.Users().Update(t.Context(), user)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}

			h2 := restartHTTPModule(t, h, tenant, opts...)
			if err := h2.m.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			if d, err := h2.m.getRun(t.Context(), tenant, ref); err != nil || d.State != stateStopped || d.ResumeApprovalRef != "apr-kept" {
				t.Fatalf("before the answer: state=%q approval=%q err=%v, want it stopped and waiting", d.State, d.ResumeApprovalRef, err)
			}
			gate.setState(!tc.starts, tc.status)

			sent := func() bool {
				raw, err := os.ReadFile(recPath)
				var rec openCodeFixtureRecord
				return err == nil && json.Unmarshal(raw, &rec) == nil &&
					slices.ContainsFunc(rec.PromptTexts, func(p string) bool { return strings.Contains(p, kept) })
			}
			waitFor(t, "the wait ends", func() bool {
				d, err := h2.m.getRun(t.Context(), tenant, ref)
				return err == nil && d.ResumeApprovalRef == "" && (!tc.starts || sent() && len(h2.m.queueSnapshot(t.Context(), tenant, ref)) == 0)
			})
			if got := keptOfTheCaller(t, h2.m, tenant, ref); len(got) != 0 {
				t.Errorf("the wait has ended and the session still keeps %v of the person", got)
			}
			if tc.starts {
				return
			}
			if d, _ := h2.m.getRun(t.Context(), tenant, ref); d.State != stateStopped || sent() {
				t.Errorf("state=%q sent=%v without an approval, want the session stopped and nothing sent", d.State, sent())
			}
			if q := h2.m.queueSnapshot(t.Context(), tenant, ref); len(q) != 1 || q[0].Text != kept {
				t.Errorf("queue = %+v, want the message still there for its person", q)
			}
		})
	}
}

// A change of a session's account that waits for an approval goes on after a restart as well.
func TestAChangeOfAccountThatWaitsForAnApprovalGoesOnAfterARestart(t *testing.T) {
	for _, status := range []string{"approved", "rejected"} {
		t.Run(status, func(t *testing.T) {
			root := t.TempDir()
			gate := &switchApprovalGate{approvalRef: "apr-switch"}
			f := newMoveFixture(t, WithSessionWorkspaceRoot(root), WithLaunchGate(gate))
			issuer := auth.NewAuthenticator(f.h.st, nil)
			f.m.QueuedCredentialCapture = issuer.BindQueuedCredential
			f.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
				return issuer.RevalidateQueuedCredential(ctx, c)
			}
			f.stop(t)
			gate.setState(true, "pending")
			if sw := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b}); sw.code != http.StatusAccepted || sw.body["resume_approval_ref"] != "apr-switch" {
				t.Fatalf("switch = %d %s, want it to wait for the approval", sw.code, sw.raw)
			}
			if err := f.m.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			h2 := restartHTTPModule(t, f.h, f.tenant, WithSessionWorkspaceRoot(root), confinedAsBoot(t), WithRunner(f.fr),
				WithCredentialSource(staticCred()), WithLaunchGate(gate))
			if err := h2.m.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			launches := launchCount(f.fr)
			gate.setState(false, status)
			waitFor(t, "the wait ends", func() bool {
				d, err := h2.m.getRun(t.Context(), f.tenant, f.runRef)
				return err == nil && d.ResumeApprovalRef == "" && (status != "approved" || d.State == stateRunning)
			})
			d, err := h2.m.getRun(t.Context(), f.tenant, f.runRef)
			if err != nil {
				t.Fatal(err)
			}
			wantProfile, wantState, wantLaunches := f.b, stateRunning, launches+1
			if status != "approved" {
				wantProfile, wantState, wantLaunches = f.a, stateStopped, launches
			}
			if d.ProviderProfileRef != wantProfile || d.State != wantState || launchCount(f.fr) != wantLaunches {
				t.Errorf("account=%q state=%q starts=%d, want %q, %q and %d", d.ProviderProfileRef, d.State, launchCount(f.fr), wantProfile, wantState, wantLaunches)
			}
			if got := keptOfTheCaller(t, h2.m, f.tenant, f.runRef); len(got) != 0 {
				t.Errorf("the wait has ended and the session still keeps %v of the person", got)
			}
		})
	}
}

// What a stopped session keeps of a person who waits for an approval does not hold their account when
// they are removed: the removal ends the wait.
func TestARemovedPersonsWaitForAnApprovalEnds(t *testing.T) {
	gate := &switchApprovalGate{approvalRef: "apr-leaver"}
	f := newMoveFixture(t, WithLaunchGate(gate))
	issuer := auth.NewAuthenticator(f.h.st, nil)
	f.m.QueuedCredentialCapture = issuer.BindQueuedCredential
	f.m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return issuer.RevalidateQueuedCredential(ctx, c)
	}
	f.stop(t)
	gate.setState(true, "pending")
	if sw := f.post(t, "switch", map[string]any{"provider_profile_ref": f.b}); sw.code != http.StatusAccepted {
		t.Fatalf("switch = %d %s, want it to wait for the approval", sw.code, sw.raw)
	}
	if len(keptOfTheCaller(t, f.m, f.tenant, f.runRef)) == 0 {
		t.Fatal("the session keeps nothing of the person who waits")
	}
	p, err := issuer.Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		if _, _, err := f.m.removedPersonWithin(t.Context(), sc, f.tenant, p.UserID); err != nil {
			return err
		}
		blocking, _, err := retirementBlockers(t.Context(), sc, auth.RetirementRequest{Tenant: f.tenant, User: p.UserID, Generation: 1})
		if err == nil && slices.ContainsFunc(blocking, func(ref string) bool { return strings.HasPrefix(ref, string(runKind)+":") }) {
			t.Errorf("the wait holds the removal: %v", blocking)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if d, err := f.m.getRun(t.Context(), f.tenant, f.runRef); err != nil || d.ResumeApprovalRef != "" || d.State != stateStopped {
		t.Errorf("approval=%q state=%q err=%v, want nothing waiting", d.ResumeApprovalRef, d.State, err)
	}
	if got := keptOfTheCaller(t, f.m, f.tenant, f.runRef); len(got) != 0 {
		t.Errorf("the session still keeps %v of the removed person", got)
	}
}
