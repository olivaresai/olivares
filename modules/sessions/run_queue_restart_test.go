// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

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

// A message that wakes a session and waits for its approval is what a person wrote: a restart of
// the server in between does not delete it, even when the session keeps nothing of who waits, as one
// of version 1.0.6. It goes when that person resumes the session or writes to it again.
func TestAMessageKeptForAnApprovalOutlivesARestart(t *testing.T) {
	const kept = "kept while the approval waits"
	for _, act := range []string{"resume", "input"} {
		t.Run(act, func(t *testing.T) {
			gate := &classifiedRestartGate{ref: "apr-kept"}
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
			gate.requireApproval.Store(true)
			if w := h.doJSON(http.MethodPost, path+"/input", admin, map[string]any{"text": kept}, hdr); w.code != http.StatusAccepted ||
				w.body["stashed"] != true || w.body["resume_approval_ref"] != "apr-kept" {
				t.Fatalf("message to the sleeping session = %d %s, want it kept for the approval", w.code, w.raw)
			}

			nobody := model.Record{}
			clearQueuedLaunchAuthority(nobody) // as version 1.0.6 left it
			setRunColumns(t, h.m, tenant, ref, nobody)
			if err := h.m.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			h2 := restartHTTPModule(t, h, tenant, opts...)
			if err := h2.m.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			gate.approved.Store(true)
			if q := h2.m.queueSnapshot(t.Context(), tenant, ref); len(q) != 1 || q[0].Text != kept {
				t.Fatalf("queue after the restart = %+v, want the kept message", q)
			}

			var body map[string]any
			if act == "input" {
				body = map[string]any{"text": "a new message"}
			}
			if r := h2.doJSON(http.MethodPost, path+"/"+act, admin, body, hdr); r.code != http.StatusOK && r.code != http.StatusAccepted {
				t.Fatalf("%s = %d %s", act, r.code, r.raw)
			}
			waitFor(t, "the kept message reaches the tool", func() bool {
				raw, err := os.ReadFile(recPath)
				var rec openCodeFixtureRecord
				return err == nil && json.Unmarshal(raw, &rec) == nil &&
					slices.ContainsFunc(rec.PromptTexts, func(p string) bool { return strings.Contains(p, kept) }) &&
					len(h2.m.queueSnapshot(t.Context(), tenant, ref)) == 0
			})
		})
	}
}

// After a restart the server no longer knows whose rights to check for a queued message. It sends
// nothing for that person, keeps the message and says why; what another person queued behind it
// goes. The message goes when the person who queued it writes again.
func TestAMessageQueuedBeforeARestartWaitsForItsPerson(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.SteerOthers = func() error { return nil }
	const old = "queued before the restart"
	q.add(t, old)
	q.h.m.rt.queuedAuthMu.Lock()
	q.h.m.rt.queuedRefs = nil // what a restart leaves of it
	q.h.m.rt.queuedAuthMu.Unlock()
	hdr := tenantHdr(q.tenant)
	colleague := q.h.userToken(q.admin, q.tenant, "colleague@example.test", auth.RoleAdmin)

	if r := q.h.doJSON("POST", q.path("/queue"), colleague, map[string]any{"text": "from a colleague"}, hdr); r.code != http.StatusCreated {
		t.Fatalf("a colleague's message = %d %s", r.code, r.raw)
	}
	q.endTurn(turnResultFrame)
	waitFor(t, "the colleague's message goes past the one that waits", func() bool {
		return equalTexts(q.sentTexts(t), []string{"first", "from a colleague"})
	})
	q.endTurn(turnResultFrame)
	waitFor(t, "the queue keeps the message and says why", func() bool {
		texts, hold, body := q.list(t, q.admin)
		why, _ := body["error"].(string)
		return hold == "" && equalTexts(texts, []string{old}) && strings.Contains(why, "the server restarted")
	})
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "from a colleague"}) {
		t.Fatalf("sent %v: a message went for a person whom nobody checked", got)
	}

	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "I am back"}, hdr); r.code != http.StatusAccepted {
		t.Fatalf("the person's own message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the person's own message reaches the tool", func() bool { return q.proc.sentCount() == 3 })
	q.endTurn(turnResultFrame)
	waitFor(t, "the message that waited goes", func() bool {
		return equalTexts(q.sentTexts(t), []string{"first", "from a colleague", "I am back", old})
	})
}

// A message that its person let go after the restart is checked before it goes, as any other: when
// the person lost the right to write in between, nothing is sent and the queue says so.
func TestAMessageQueuedBeforeARestartIsCheckedBeforeItGoes(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.SteerOthers = func() error { return nil }
	colleague := q.h.userToken(q.admin, q.tenant, "leaver@example.test", auth.RoleAdmin)
	add := func(text string) {
		t.Helper()
		if r := q.h.doJSON("POST", q.path("/queue"), colleague, map[string]any{"text": text}, tenantHdr(q.tenant)); r.code != http.StatusCreated {
			t.Fatalf("queue = %d %s", r.code, r.raw)
		}
	}
	add("before the restart")
	q.h.m.rt.queuedAuthMu.Lock()
	q.h.m.rt.queuedRefs = nil // what a restart leaves of it
	q.h.m.rt.queuedAuthMu.Unlock()
	add("after it") // lets the first one go
	p, err := auth.NewAuthenticator(q.h.st, nil).Authenticate(t.Context(), colleague)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.h.st.AuthMutate(t.Context(), func(sc store.AuthScope) error {
		rows, _, err := sc.Memberships().List(t.Context(), model.Query{
			Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: p.UserID.String()}},
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("memberships = %d, %v", len(rows), err)
		}
		rows[0].Role = auth.RoleViewer
		_, err = sc.Memberships().Update(t.Context(), rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}

	q.endTurn(turnResultFrame)
	waitFor(t, "both messages are refused", func() bool {
		texts, _, body := q.list(t, q.admin)
		why, _ := body["error"].(string)
		return len(texts) == 0 && strings.Contains(why, "write permission")
	})
	if got := q.sentTexts(t); !equalTexts(got, []string{"first"}) {
		t.Fatalf("sent %v for a person who may no longer write", got)
	}
}

// A person who left the organization does not come back to let a message go that they queued
// before the restart. It is canceled, with its audit, and the message of a person who still
// works there stays.
func TestAMessageOfAPersonWhoLeftIsCanceledAfterARestart(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.SteerOthers = func() error { return nil }
	const kept = "of a person who stays"
	q.add(t, kept)
	leaver := q.h.userToken(q.admin, q.tenant, "left@example.test", auth.RoleAdmin)
	if r := q.h.doJSON("POST", q.path("/queue"), leaver, map[string]any{"text": "of a person who left"}, tenantHdr(q.tenant)); r.code != http.StatusCreated {
		t.Fatalf("queue = %d %s", r.code, r.raw)
	}
	p, err := auth.NewAuthenticator(q.h.st, nil).Authenticate(t.Context(), leaver)
	if err != nil {
		t.Fatal(err)
	}
	q.h.m.rt.queuedAuthMu.Lock()
	q.h.m.rt.queuedRefs = nil // what a restart leaves of it
	q.h.m.rt.queuedAuthMu.Unlock()
	if err := q.h.st.AuthMutate(t.Context(), func(sc store.AuthScope) error {
		rows, _, err := sc.Memberships().List(t.Context(), model.Query{
			Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: p.UserID.String()}},
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("memberships = %d, %v", len(rows), err)
		}
		return sc.Memberships().Delete(t.Context(), rows[0].ID)
	}); err != nil {
		t.Fatal(err)
	}

	q.endTurn(turnResultFrame)
	waitFor(t, "the message of the person who left goes from the queue, and the other stays", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return equalTexts(texts, []string{kept})
	})
	if got := q.sentTexts(t); !equalTexts(got, []string{"first"}) {
		t.Errorf("sent %v: a message went for a person whom nobody checked", got)
	}
	denials := 0
	if err := q.h.m.Data.View(t.Context(), q.tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 0, func(ev model.AuditEvent, _ string, _ []byte) error {
			if ev.Action == "sessions.run.queue_dispatch_denied" {
				denials++
			}
			return nil
		})
	}); err != nil || denials != 1 {
		t.Errorf("the audit holds %d canceled messages (%v), want 1", denials, err)
	}
}
