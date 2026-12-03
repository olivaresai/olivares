// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	voiceschema "github.com/olivaresai/olivares/modules/schema/voice"
)

// The Community build does not carry the voice module (EDITIONS: Engineer). Rule 2.5 of
// EDITIONS names the build that reads below: in the build that carries a module, what was
// stored stays readable under a lapsed or lower license; the Community build carries none of
// a module placed above Community, so there what was stored stays in the store (and in
// `olivares dr backup`) and the same server reads it again with a license. A Community server
// holding voice rows therefore answers every voice route, the reads too, with 403
// edition_required naming Engineer, changes none of the rows, and server-info does not publish
// voice as read below its edition.
func TestCommunityRefusesStoredVoiceReadsAndKeepsTheRows(t *testing.T) {
	h, arm := communityGateHarness(t)
	ctx := context.Background()
	tenant, err := model.ParseTenantID(h.tenantA)
	if err != nil {
		t.Fatal(err)
	}

	const ref = "voice-stored-before"
	at := model.NewTimestamp(time.Now().Add(-48 * time.Hour)).String()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for kind, rec := range map[model.Kind]model.Record{
			voiceschema.SessionKind: {
				voiceschema.ColSessionRef: ref, voiceschema.ColAgentRef: "agent-voice",
				voiceschema.ColUserTurns: int64(3), voiceschema.ColAgentTurns: int64(2), voiceschema.ColDurationMS: int64(4000),
				voiceschema.ColLatencyCount: int64(2), voiceschema.ColLatencySumMS: int64(300), voiceschema.ColLatencyMaxMS: int64(200),
				voiceschema.ColGoverned: true, voiceschema.ColFirstEventAt: at, voiceschema.ColLastEventAt: at,
			},
			voiceschema.DecisionKind: {
				voiceschema.ColDecSessionRef: ref, voiceschema.ColDecAgentRef: "agent-voice",
				voiceschema.ColReqModelRef: "model-voice", voiceschema.ColReqProviRef: "provider-voice",
				voiceschema.ColOp: "open", voiceschema.ColPolicyVerdict: "allowed", voiceschema.ColGateStatus: "approved",
				voiceschema.ColOpStatus: "dispatched", voiceschema.ColActor: "system", voiceschema.ColActorKind: "system",
				voiceschema.ColOccurredAt: at,
			},
			voiceschema.PolicyKind: {
				voiceschema.ColPolAgentRef: "agent-voice", voiceschema.ColAllowedModel: "*", voiceschema.ColAllowedProvi: "*",
				voiceschema.ColPolicySetBy: "system",
			},
		} {
			repo, err := sc.Ext(kind)
			if err != nil {
				return err
			}
			if _, err := repo.Create(ctx, rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed what a voice build stored: %v", err)
	}
	arm()

	rows := func() int {
		t.Helper()
		n := 0
		if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
			for _, kind := range []model.Kind{voiceschema.SessionKind, voiceschema.DecisionKind, voiceschema.PolicyKind} {
				repo, err := sc.Ext(kind)
				if err != nil {
					return err
				}
				recs, _, err := repo.List(ctx, model.Query{Limit: 10})
				if err != nil {
					return err
				}
				n += len(recs)
			}
			return nil
		}); err != nil {
			t.Fatalf("read the stored voice rows: %v", err)
		}
		return n
	}
	if got := rows(); got != 3 {
		t.Fatalf("seeded %d voice rows, want 3", got)
	}

	// Every voice route is refused naming Engineer: the reads of what was stored, a removal and new work.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/v1/m/voice/sessions", nil},
		{"GET", "/v1/m/voice/sessions/" + ref, nil},
		{"GET", "/v1/m/voice/sessions/" + ref + "/decisions", nil},
		{"GET", "/v1/m/voice/decisions", nil},
		{"GET", "/v1/m/voice/policies", nil},
		{"DELETE", "/v1/m/voice/sessions/" + ref, nil},
		{"POST", "/v1/m/voice/sessions/open", map[string]any{"session_ref": "new", "agent_ref": "a", "model_ref": "m", "provider_ref": "p"}},
		{"PUT", "/v1/m/voice/policies", map[string]any{"agent_ref": "a", "allowed_model_ref": "*", "allowed_provider_ref": "*"}},
		{"GET", "/v1/m/voice/sessions/" + ref + "/stream", nil},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, c.body)
		wantEditionRefusal(t, c.method, c.path, code, raw, "voice", "Voice mode is part of Olivares AI Engineer.")
	}
	// Nothing is served to a caller who is not signed in either.
	if code, raw := h.req("GET", "/v1/m/voice/sessions", "", h.tenantA, nil); code == http.StatusOK {
		t.Errorf("GET /v1/m/voice/sessions without a session = %d %s; want no stored row served", code, raw)
	}
	// What was stored stays in the store, for the same server with a license.
	if got := rows(); got != 3 {
		t.Errorf("the refused requests left %d voice rows, want the 3 stored", got)
	}

	// server-info publishes what this binary answers: voice is not read below its edition here.
	code, raw := h.req("GET", "/v1/server-info", "", "", nil)
	var info struct {
		Placement struct {
			Modules []struct {
				Namespace  string `json:"namespace"`
				ReadsBelow bool   `json:"reads_below"`
			} `json:"modules"`
		} `json:"placement"`
	}
	if code != http.StatusOK || json.Unmarshal(raw, &info) != nil {
		t.Fatalf("GET /v1/server-info = %d %s", code, raw)
	}
	listed := false
	for _, m := range info.Placement.Modules {
		if m.Namespace == "voice" {
			listed = true
			if m.ReadsBelow {
				t.Errorf("server-info publishes voice with reads_below true; this build serves none of its routes")
			}
		}
	}
	if !listed {
		t.Errorf("server-info does not place voice: a Community build must name the edition that holds it")
	}
}
