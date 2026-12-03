// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// GET /v1/audit/blocks ( V5): how many tool calls the policy refused since a time,
// for the Overview's Today column. A refused tool call is recorded by whichever
// enforcement point refused it: `<driver>.approval.deny` (the native approval policy),
// `hook.tool.deny` (the Claude hook), `mcp.tool.deny` (the MCP gateway) and
// `codex.hook.deny` / `grok.hook.deny` (those engines' hooks). The call stops at the
// first point that refuses it, so one call leaves one such record. The read counts the
// ledger and, like the bell's read, records nothing: a count the Overview asks for on
// every open must not grow the signed chain.

func denyDraft(driver, run string) model.AuditDraft {
	return model.AuditDraft{
		Actor: "session:s-" + run, ActorKind: model.ActorAgent,
		Action:     driver + ".approval.deny",
		TargetKind: model.Kind(driver + ".tool.use"), TargetID: model.ID(run),
	}
}

// refusal is one recorded refusal or non-refusal of a tool call, by its ledger action.
func refusal(action, call string) model.AuditDraft {
	return model.AuditDraft{
		Actor: "session:s-" + call, ActorKind: model.ActorAgent,
		Action: action, TargetKind: "core.tool", TargetID: model.ID(call),
	}
}

func blocksSince(t time.Time) string {
	return "/v1/audit/blocks?since=" + url.QueryEscape(t.UTC().Format(time.RFC3339))
}

func TestAuditBlocksCountsRefusedToolCalls(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "blocks-count")
	appendAuditDrafts(t, h, tenant,
		denyDraft("claude", "run-1"),
		denyDraft("claude", "run-2"),
		denyDraft("codex", "run-3"),
		// The other enforcement points record their refusals under their own actions.
		refusal("hook.tool.deny", "call-hook-1"),
		refusal("hook.tool.deny", "call-hook-2"),
		refusal("mcp.tool.deny", "call-mcp-1"),
		refusal("codex.hook.deny", "call-codex-1"),
		refusal("grok.hook.deny", "call-grok-1"),
		// Not a block: a call that was allowed or held for a person, an event whose
		// action only resembles a refusal, a person's decision and an unrelated event.
		model.AuditDraft{Actor: "session:s-run-4", ActorKind: model.ActorAgent, Action: "claude.approval.allow", TargetKind: "claude.tool.use", TargetID: "run-4"},
		model.AuditDraft{Actor: "session:s-run-5", ActorKind: model.ActorAgent, Action: "claude.approval.denied", TargetKind: "claude.tool.use", TargetID: "run-5"},
		refusal("claude.approval.ask", "run-7"),
		refusal("hook.tool.allow", "call-hook-3"),
		refusal("hook.tool.denied", "call-hook-4"),
		refusal("mcp.tool.allow", "call-mcp-2"),
		refusal("codex.hook.allow", "call-codex-2"),
		refusal("governance.approval.decision", "ap-1"),
		model.AuditDraft{Actor: "user:marc", ActorKind: model.ActorUser, Action: "policy.updated", TargetKind: "core.policy"},
	)
	r := h.do("GET", blocksSince(time.Now().Add(-time.Hour)), admin, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("blocks = %d %s", r.code, r.raw)
	}
	if got := r.body["count"]; got != float64(8) {
		t.Fatalf("count = %v, want 8 (three native approvals, two hook, one MCP, one Codex hook, one Grok hook): %s", got, r.raw)
	}
	if _, ok := r.body["since"].(string); !ok {
		t.Fatalf("since is not echoed: %s", r.raw)
	}
	// Nothing is counted from the future.
	later := h.do("GET", blocksSince(time.Now().Add(time.Hour)), admin, nil, tenantHdr(tenant))
	if later.code != http.StatusOK || later.body["count"] != float64(0) {
		t.Fatalf("future since = %d %s, want count 0", later.code, later.raw)
	}
	// Without ?since the count is the last 24 hours.
	def := h.do("GET", "/v1/audit/blocks", admin, nil, tenantHdr(tenant))
	if def.code != http.StatusOK || def.body["count"] != float64(8) {
		t.Fatalf("default since = %d %s, want count 8", def.code, def.raw)
	}
}

// One refusal is one block. A call is refused at the first enforcement point that says no
// and goes no further, so no call is recorded as refused by two kinds; what one call can
// leave besides its refusal is a record that is not one (a held-for-a-person ask, or the
// allow a failed evidence write was downgraded from), and those are not counted.
func TestAuditBlocksCountsOneRefusalOnce(t *testing.T) {
	for name, trail := range map[string][]model.AuditDraft{
		"a hook allow downgraded to a deny": {
			refusal("hook.tool.allow", "call-1"), refusal("hook.tool.deny", "call-1"),
		},
		"held for a person, then refused by the policy": {
			refusal("codex.approval.ask", "call-1"), refusal("codex.approval.deny", "call-1"),
		},
		"a Codex hook allow downgraded to a deny": {
			refusal("codex.hook.allow", "call-1"), refusal("codex.hook.deny", "call-1"),
		},
		"a refusal of one kind alone": {
			refusal("mcp.tool.deny", "call-1"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "blocks-once")
			appendAuditDrafts(t, h, tenant, trail...)
			r := h.do("GET", blocksSince(time.Now().Add(-time.Hour)), admin, nil, tenantHdr(tenant))
			if r.code != http.StatusOK || r.body["count"] != float64(1) {
				t.Fatalf("blocks = %d %s, want count 1", r.code, r.raw)
			}
		})
	}
}

func TestAuditBlocksIsNotRecorded(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "blocks-unrecorded")
	appendAuditDrafts(t, h, tenant, denyDraft("claude", "run-1"))
	head := func() float64 {
		r := h.do("GET", "/v1/audit/recent?limit=1", admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("recent = %d %s", r.code, r.raw)
		}
		return r.body["head_seq"].(float64)
	}
	before := head()
	for i := 0; i < 4; i++ {
		if r := h.do("GET", blocksSince(time.Now().Add(-time.Hour)), admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("blocks = %d %s", r.code, r.raw)
		}
	}
	if after := head(); after != before {
		t.Fatalf("reading the count grew the ledger: head %v -> %v", before, after)
	}
}

func TestAuditBlocksStaysInItsTenant(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	mine := h.createOrg(admin, "blocks-mine")
	other := h.createOrg(admin, "blocks-other")
	appendAuditDrafts(t, h, mine, denyDraft("claude", "run-1"))
	appendAuditDrafts(t, h, other,
		denyDraft("claude", "run-2"), denyDraft("claude", "run-3"), denyDraft("codex", "run-4"),
	)
	since := time.Now().Add(-time.Hour)
	for tenant, want := range map[model.TenantID]float64{mine: 1, other: 3} {
		r := h.do("GET", blocksSince(since), admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK || r.body["count"] != want {
			t.Fatalf("tenant %s: %d %s, want count %v", tenant, r.code, r.raw, want)
		}
	}
}

func TestAuditBlocksKeepsTheLedgersGuards(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "blocks-rbac")
	issue := func(role string) string {
		t.Helper()
		issued := h.do("POST", "/v1/tokens", admin, map[string]any{
			"name": "blocks-" + role, "tenant": tenant.String(), "role": role,
		}, nil)
		if issued.code != http.StatusCreated {
			t.Fatalf("issue %s token = %d %s", role, issued.code, issued.raw)
		}
		return issued.body["token"].(string)
	}
	path := blocksSince(time.Now().Add(-time.Hour))
	// The ledger is an administrator's read (audit:read): a viewer or editor is refused.
	for _, role := range []string{auth.RoleViewer, auth.RoleEditor} {
		if r := h.do("GET", path, issue(role), nil, nil); r.code != http.StatusForbidden {
			t.Fatalf("%s blocks = %d %s, want 403", role, r.code, r.raw)
		}
	}
	if r := h.do("GET", path, "", nil, tenantHdr(tenant)); r.code != http.StatusUnauthorized {
		t.Fatalf("anonymous blocks = %d %s, want 401", r.code, r.raw)
	}
	if r := h.do("GET", path, issue(auth.RoleAdmin), nil, nil); r.code != http.StatusOK {
		t.Fatalf("tenant admin blocks = %d %s", r.code, r.raw)
	}
}

func TestAuditBlocksRefusesASinceItCannotAnswer(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "blocks-since")
	for name, query := range map[string]string{
		"not a time":      "since=yesterday",
		"older than 31 d": "since=" + url.QueryEscape(time.Now().AddDate(0, 0, -40).UTC().Format(time.RFC3339)),
	} {
		r := h.do("GET", "/v1/audit/blocks?"+query, admin, nil, tenantHdr(tenant))
		if r.code != http.StatusBadRequest {
			t.Fatalf("%s: blocks = %d %s, want 400", name, r.code, r.raw)
		}
	}
}
