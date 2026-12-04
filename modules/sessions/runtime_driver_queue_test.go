// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestNativeHandshakeDoesNotHoldFirstOrResumedInput(t *testing.T) {
	for _, driver := range []string{providerDriverCodex, providerDriverOpenCode} {
		for _, resume := range []bool{false, true} {
			name := driver + "/fresh"
			if resume {
				name = driver + "/resumed"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				var m *Module
				var tenant model.TenantID
				var run runDTO
				var err error
				if driver == providerDriverCodex {
					mod, _, tid, prof := codexHarness(t, AuthSourceAccountHome)
					m, tenant = mod, tid
					setCodexFixture(t, prof, codexFixture{ThreadID: "thread-queue-resume", Account: "apikey"})
					run, err = codexLaunch(t, m, tenant, prof)
				} else {
					mod, _, tid, prof := openCodeHarness(t, AuthSourceAccountHome)
					m, tenant = mod, tid
					setOpenCodeFixture(t, prof, openCodeFixture{SessionID: "session-queue-resume", PromptMode: "never"})
					run, err = openCodeLaunch(t, m, tenant, prof)
				}
				if err != nil {
					t.Fatal(err)
				}
				ref := run.RunRef
				t.Cleanup(func() { _, _ = m.stopRun(ctx, tenant, ref, "user:u1", model.ActorUser) })
				if resume {
					if _, err := m.stopRun(ctx, tenant, ref, "user:u1", model.ActorUser); err != nil {
						t.Fatal(err)
					}
					if _, err := m.resumeRun(ctx, tenant, ref, "user:u1", model.ActorUser, ""); err != nil {
						t.Fatal(err)
					}
				}
				rec, err := m.loadRun(ctx, tenant, ref)
				if err != nil {
					t.Fatal(err)
				}
				live, ok := m.rt.getLive(tenant, ref)
				if !ok || live.session.ActiveTurn() != "" {
					t.Fatal("fixture must have no active turn after handshake")
				}
				if hold := m.queueHold(rec); hold != "" {
					t.Fatalf("handshake holds the first message: %q, want no hold", hold)
				}
				if err := m.sendTextInput(ctx, tenant, ref, "continue after handshake"); err != nil {
					t.Fatal(err)
				}
				if hold := m.queueHold(rec); hold != queueHoldTurn {
					t.Fatalf("accepted active input hold = %q, want turn", hold)
				}
			})
		}
	}
}

func TestACPQueueInterruptAndSendCancelsActiveTurnAndDispatchesUrgentMessage(t *testing.T) {
	m := New(openCodeRuntimeOptions()...)
	h := newHarness(t, m)
	m.UseExecutionEnvironmentRef(testEnvRef)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	prof := newOpenCodeProfile(t, m, tenant, "opencode-a", AuthSourceAccountHome)

	releasePath := filepath.Join(prof.ConfigHome, "prompt-release")
	recordPath := setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:         "session-acp-urgent",
		PromptMode:        "hold",
		PromptReleasePath: releasePath,
	})
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{
		"transport":            "stream-json",
		"name":                 "acp-urgent",
		"provider_profile_ref": prof.Ref,
		"env_allow":            []string{"FIXTURE_MARKER"},
	})
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, ref, "user:admin", model.ActorUser) })

	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/input", admin, map[string]any{"text": "long running turn"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("first prompt = %d %s", r.code, r.raw)
	}
	waitFor(t, "ACP turn is active", func() bool {
		live, ok := m.rt.getLive(tenant, ref)
		return ok && live.session != nil && live.session.ActiveTurn() != ""
	})

	qAdd := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/queue", admin, map[string]any{"text": "urgent replacement"}, tenantHdr(tenant))
	if qAdd.code != http.StatusCreated {
		t.Fatalf("queue add = %d %s", qAdd.code, qAdd.raw)
	}
	msgID, _ := qAdd.body["id"].(string)

	qGet := h.do(http.MethodGet, "/v1/m/sessions/runs/"+ref+"/queue", admin, tenantHdr(tenant))
	if qGet.code != http.StatusOK || qGet.body["can_steer"] != false || qGet.body["can_interrupt_and_send"] != true || qGet.body["hold"] != queueHoldTurn {
		t.Fatalf("queue state = %d %s, want can_steer=false can_interrupt_and_send=true hold=turn", qGet.code, qGet.raw)
	}

	// Plain steer without ?interrupt=1 still refuses cleanly.
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/queue/"+msgID+"/steer", admin, nil, tenantHdr(tenant)); r.code != http.StatusConflict {
		t.Fatalf("plain steer on ACP = %d %s, want 409", r.code, r.raw)
	}

	// Missing id with ?interrupt=1 returns 404 without interrupting the running turn.
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/queue/"+model.NewID().String()+"/steer?interrupt=1", admin, nil, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("missing id interrupt-and-send = %d %s, want 404", r.code, r.raw)
	}
	if live, ok := m.rt.getLive(tenant, ref); !ok || live.session.ActiveTurn() == "" {
		t.Fatal("missing id interrupted the running ACP turn")
	}

	// Urgent Interrupt & Send now cancels the active ACP turn and dispatches the queued message.
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/queue/"+msgID+"/steer?interrupt=1", admin, nil, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("interrupt-and-send = %d %s, want 202", r.code, r.raw)
	}
	waitFor(t, "urgent message reached ACP peer after cancel", func() bool {
		rec, ok := tryReadOpenCodeFixtureRecord(recordPath)
		return ok && len(rec.PromptTexts) >= 2 && rec.PromptTexts[1] == "urgent replacement" && slices.Contains(rec.Methods, acpMethodSessionCancel)
	})
	qAfter := h.do(http.MethodGet, "/v1/m/sessions/runs/"+ref+"/queue", admin, tenantHdr(tenant))
	if items, _ := qAfter.body["items"].([]any); len(items) != 0 {
		t.Fatalf("queue after interrupt-and-send = %s, want empty", qAfter.raw)
	}
}
