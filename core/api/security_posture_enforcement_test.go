// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The enforcement points as a Community node wires them: the three agent hooks and the MCP
// gate enforce here and write their blocks to the ledger; the inference proxy and the A2A
// gate belong to editions this node does not run. The block actions are the ones the
// composition root names (cmd/olivares/enforcementpoints.go).
func communityPoints() []api.EnforcementPoint {
	return []api.EnforcementPoint{
		{ID: "claude_code_hook", State: "on", BlockActions: []api.BlockAction{{Action: "hook.tool.deny", ToolMeta: "tool"}}},
		{ID: "codex_hook", State: "on", BlockActions: []api.BlockAction{{Action: "codex.hook.deny.claim"}}},
		{ID: "grok_hook", State: "off", BlockActions: []api.BlockAction{{Action: "grok.hook.deny.claim"}}},
		{ID: "inference_proxy", State: "not_in_edition", Edition: "engineer"},
		{ID: "mcp_gate", State: "off", BlockActions: []api.BlockAction{{Action: "mcp.tool.deny", ToolInTarget: true}}},
		{ID: "a2a_gate", State: "not_in_edition", Edition: "business"},
	}
}

// appendLedger seals one event in the tenant's ledger, as a gate does when it decides.
func appendLedger(t *testing.T, h *harness, tenant model.TenantID, draft model.AuditDraft) {
	t.Helper()
	ctx := context.Background()
	if draft.Actor == "" {
		draft.Actor, draft.ActorKind = "agent@acme.io", model.ActorAgent
	}
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, draft)
		return err
	}); err != nil {
		t.Fatalf("append %s: %v", draft.Action, err)
	}
}

// hookDecision is the record the Claude Code hook writes (modules/sessions/hookpep
// claudehookpep.go anchor): the target is the tool-use id, and the tool is in the meta.
func hookDecision(decision, toolUseID, tool string) model.AuditDraft {
	return model.AuditDraft{
		Action: "hook.tool." + decision, TargetKind: "claude.tool.use", TargetID: model.ID(toolUseID),
		Meta: map[string]any{"event": "PreToolUse", "tool": tool, "decision": decision},
	}
}

// mcpDecision is the record the MCP gate writes (cmd/olivares/internal/mcpgateway
// auditor.go): the target is the tool.
func mcpDecision(decision, tool string) model.AuditDraft {
	return model.AuditDraft{Action: "mcp.tool." + decision, TargetKind: "mcp.tool", TargetID: model.ID(tool)}
}

// engineHookClaim is the record the Codex and Grok hooks write through the evidence claim
// (sqlstore evidenceops.go Claim): «<root>.<verdict>.claim», the target the operation id,
// and no tool in it. Its settle («….settle») follows and is not a second block.
func engineHookClaim(root, verdict, operation string) model.AuditDraft {
	return model.AuditDraft{
		Action: root + "." + verdict + ".claim", TargetKind: "core.evidence_operation", TargetID: model.ID(operation),
		Meta: map[string]any{"operation_id": operation, "action": root + "." + verdict},
	}
}

// fixedClockAt pins the server clock, so the start of today the posture counts from does not
// move under a test that runs across midnight UTC.
func fixedClockAt(now time.Time) func(*api.Options) {
	return func(o *api.Options) { o.Clock = infraFixedClock{now: now} }
}

func enforcementOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	enf, ok := body["enforcement"].(map[string]any)
	if !ok {
		t.Fatalf("no enforcement object: %v", body["enforcement"])
	}
	return enf
}

func pointByID(t *testing.T, enf map[string]any, id string) map[string]any {
	t.Helper()
	points, _ := enf["points"].([]any)
	for _, p := range points {
		if m, _ := p.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no point %q in %v", id, enf["points"])
	return nil
}

// TestSecurityPostureEnforcementPoints holds the posture's figures and points: the posture names the
// enforcement points with their state, counts today's blocks from the ledger each point
// writes, and lists the latest blocks, newest first, with what each one refused. The
// fixtures are the records the engine writes. A read that changes nothing.
func TestSecurityPostureEnforcementPoints(t *testing.T) {
	// The clock is pinned before anything is appended, so every block falls on or after
	// the start of the day it counts from, even across midnight UTC.
	pinned := time.Now().UTC()
	h := newHarnessOpts(t, fixedClockAt(pinned))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)

	// Points the composition root did not wire are unknown, never a reassuring zero.
	if body := posture(t, h, admin, hdr); body["enforcement"] != nil {
		t.Errorf("enforcement without wired points = %v, want null", body["enforcement"])
	}

	h.srv.SetEnforcementPoints(communityPoints)
	appendLedger(t, h, tenant, hookDecision("deny", "toolu_01Bash", "Bash"))
	appendLedger(t, h, tenant, hookDecision("allow", "toolu_02Read", "Read"))
	appendLedger(t, h, tenant, mcpDecision("deny", "github.delete_repo"))
	appendLedger(t, h, tenant, engineHookClaim("codex.hook", "deny", "op-codex-1"))
	appendLedger(t, h, tenant, model.AuditDraft{Action: "codex.hook.deny.settle", TargetKind: "core.evidence_operation", TargetID: "op-codex-1"})
	appendLedger(t, h, tenant, engineHookClaim("codex.hook", "allow", "op-codex-2"))
	appendLedger(t, h, tenant, hookDecision("deny", "toolu_03Write", "Write"))
	appendLedger(t, h, tenant, mcpDecision("allow", "github.list_issues"))

	before := headSeq(t, h, admin, hdr)
	enf := enforcementOf(t, posture(t, h, admin, hdr))
	if after := headSeq(t, h, admin, hdr); after != before {
		t.Errorf("reading the posture moved the ledger head from %v to %v", before, after)
	}

	points, _ := enf["points"].([]any)
	order := []string{"claude_code_hook", "codex_hook", "grok_hook", "inference_proxy", "mcp_gate", "a2a_gate"}
	if len(points) != len(order) {
		t.Fatalf("points = %v, want the %d enforcement points", enf["points"], len(order))
	}
	for i, id := range order {
		if m, _ := points[i].(map[string]any); m["id"] != id {
			t.Errorf("point %d = %v, want %s in the wired order", i, m["id"], id)
		}
	}
	hook := pointByID(t, enf, "claude_code_hook")
	if hook["state"] != "on" || hook["blocks_today"] != float64(2) {
		t.Errorf("hook = %v, want on with 2 blocks today (allows are not blocks)", hook)
	}
	// A Codex refusal is one claim; its settle is the same refusal, not a second block.
	if codex := pointByID(t, enf, "codex_hook"); codex["state"] != "on" || codex["blocks_today"] != float64(1) {
		t.Errorf("codex hook = %v, want on with 1 block today (the settle is not a block)", codex)
	}
	if grok := pointByID(t, enf, "grok_hook"); grok["state"] != "off" || grok["blocks_today"] != float64(0) {
		t.Errorf("grok hook = %v, want off with 0 blocks today: it is counted, and nothing was refused", grok)
	}
	// A gate that is off now still blocked earlier today: the count is the ledger's.
	mcp := pointByID(t, enf, "mcp_gate")
	if mcp["state"] != "off" || mcp["blocks_today"] != float64(1) {
		t.Errorf("mcp gate = %v, want off with 1 block today", mcp)
	}
	// A point this edition does not hold names the edition and has no count at all.
	proxy := pointByID(t, enf, "inference_proxy")
	if _, counted := proxy["blocks_today"]; proxy["state"] != "not_in_edition" || proxy["edition"] != "engineer" || counted {
		t.Errorf("inference proxy = %v, want not_in_edition, engineer, and no blocks_today", proxy)
	}
	a2a := pointByID(t, enf, "a2a_gate")
	if _, counted := a2a["blocks_today"]; a2a["edition"] != "business" || counted {
		t.Errorf("a2a gate = %v, want business and no blocks_today", a2a)
	}
	if enf["points_on"] != float64(2) {
		t.Errorf("points_on = %v, want 2", enf["points_on"])
	}
	if enf["blocks_today"] != float64(4) {
		t.Errorf("blocks_today = %v, want 4", enf["blocks_today"])
	}
	// Every point that is on here is counted: the total is complete.
	if un, ok := enf["uncounted_points"].([]any); !ok || len(un) != 0 {
		t.Errorf("uncounted_points = %v, want [] on a node whose every point on is counted", enf["uncounted_points"])
	}
	since, err := time.Parse(time.RFC3339, fmt.Sprint(enf["since"]))
	if err != nil {
		t.Fatalf("since = %v: %v", enf["since"], err)
	}
	if want := time.Date(pinned.Year(), pinned.Month(), pinned.Day(), 0, 0, 0, 0, time.UTC); !since.Equal(want) {
		t.Errorf("since = %v, want the start of the server's day in UTC (%v)", since, want)
	}

	recent, _ := enf["recent_blocks"].([]any)
	if len(recent) != 4 {
		t.Fatalf("recent_blocks = %v, want the 4 blocks", enf["recent_blocks"])
	}
	// The hook names the tool-use id as its target and the tool in its meta: the row
	// carries the tool, so the console shows what was refused, not «toolu_…».
	first, _ := recent[0].(map[string]any)
	if first["point"] != "claude_code_hook" || first["action"] != "hook.tool.deny" || first["tool"] != "Write" ||
		first["target_id"] != "toolu_03Write" || first["actor"] != "agent@acme.io" {
		t.Errorf("newest block = %v, want the hook's refusal of Write (tool-use toolu_03Write)", first)
	}
	// A Codex claim names an operation, not a tool: the tool is empty, never the operation id.
	second, _ := recent[1].(map[string]any)
	if second["point"] != "codex_hook" || second["tool"] != "" || second["target_id"] != "op-codex-1" {
		t.Errorf("second block = %v, want the Codex hook's refusal with no tool", second)
	}
	third, _ := recent[2].(map[string]any)
	if third["point"] != "mcp_gate" || third["tool"] != "github.delete_repo" {
		t.Errorf("third block = %v, want the MCP gate's refusal of github.delete_repo", third)
	}
	if last, _ := recent[3].(map[string]any); last["tool"] != "Bash" {
		t.Errorf("oldest block = %v, want the hook's refusal of Bash", last)
	}
	if first["seq"].(float64) <= second["seq"].(float64) || second["seq"].(float64) <= third["seq"].(float64) {
		t.Errorf("recent blocks are not newest first: %v, %v, %v", first["seq"], second["seq"], third["seq"])
	}
}

// TestSecurityPostureTotalSaysWhatItLeavesOut: where a point
// is on and writes no refusal the posture can count (the inference proxy on Engineer),
// the total names it as uncounted, so «blocks today» is never read as complete.
func TestSecurityPostureTotalSaysWhatItLeavesOut(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.srv.SetEnforcementPoints(func() []api.EnforcementPoint {
		points := communityPoints()
		points[3] = api.EnforcementPoint{ID: "inference_proxy", State: "on"}
		return points
	})
	appendLedger(t, h, tenant, hookDecision("deny", "toolu_01Bash", "Bash"))
	enf := enforcementOf(t, posture(t, h, admin, tenantHdr(tenant)))
	if enf["blocks_today"] != float64(1) {
		t.Errorf("blocks_today = %v, want 1 from the counted points", enf["blocks_today"])
	}
	un, _ := enf["uncounted_points"].([]any)
	if len(un) != 1 || un[0] != "inference_proxy" {
		t.Errorf("uncounted_points = %v, want [inference_proxy]: it is on and keeps no count", enf["uncounted_points"])
	}
	// An unmeasured point cannot contribute an observed count of zero.
	if _, counted := pointByID(t, enf, "inference_proxy")["blocks_today"]; counted {
		t.Error("unmeasured inference proxy returned a count")
	}
}

// A point that keeps a tally per day (the inference proxy, the A2A gate) is counted from its
// tally of today, not left out: yesterday's refusals are not today's, and its count joins the
// total. An organization's administrator reads that organization's refusals only; the
// refusals of calls that named no organization are told, apart, only to a deployment
// administrator; another organization's are told to no one here.
func TestSecurityPostureCountsTalliedPointsFromToday(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	other := h.createOrg(admin, "globex")
	h.srv.SetEnforcementPoints(func() []api.EnforcementPoint {
		points := communityPoints()
		points[3] = api.EnforcementPoint{ID: "inference_proxy", State: "on", CountsRefusals: true}
		return points
	})
	ctx := context.Background()
	now := time.Now().UTC()
	for _, r := range []struct {
		org model.TenantID
		at  time.Time
	}{{tenant, now}, {tenant, now}, {tenant, now}, {tenant, now.Add(-24 * time.Hour)}, {other, now}, {other, now}, {"", now}, {"", now}, {"", now}, {"", now}, {"", now}} {
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			return as.CountRefusal(ctx, "inference_proxy", r.org, model.NewTimestamp(r.at))
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendLedger(t, h, tenant, hookDecision("deny", "toolu_01Bash", "Bash"))

	// The organization's administrator: its 3 of today, nothing of globex, nothing unattributed.
	orgAdmin := roleToken(t, h, admin, "admin@acme.example", auth.RoleAdmin, tenant)
	enf := enforcementOf(t, posture(t, h, orgAdmin, tenantHdr(tenant)))
	proxy := pointByID(t, enf, "inference_proxy")
	if proxy["blocks_today"] != float64(3) {
		t.Errorf("proxy blocks_today = %v, want acme's 3 of today", proxy["blocks_today"])
	}
	if enf["blocks_today"] != float64(4) {
		t.Errorf("blocks_today = %v, want 4: the hook's 1 and the proxy's 3", enf["blocks_today"])
	}
	if _, told := proxy["blocks_today_without_organization"]; told {
		t.Errorf("an organization's administrator was told the refusals without an organization: %v", proxy)
	}
	if _, told := enf["blocks_today_without_organization"]; told {
		t.Errorf("an organization's administrator was told the total without an organization: %v", enf)
	}
	if un, _ := enf["uncounted_points"].([]any); len(un) != 0 {
		t.Errorf("uncounted_points = %v, want none: the proxy keeps a tally", un)
	}

	// The deployment administrator in the same organization: the same 3, and the 5 that named
	// no organization apart, outside the total; globex's 2 are not told.
	enf = enforcementOf(t, posture(t, h, admin, tenantHdr(tenant)))
	proxy = pointByID(t, enf, "inference_proxy")
	if proxy["blocks_today"] != float64(3) || proxy["blocks_today_without_organization"] != float64(5) {
		t.Errorf("deployment administrator's proxy = %v, want 3 and 5 without an organization", proxy)
	}
	if enf["blocks_today"] != float64(4) || enf["blocks_today_without_organization"] != float64(5) {
		t.Errorf("deployment administrator's totals = %v / %v, want 4 and 5", enf["blocks_today"], enf["blocks_today_without_organization"])
	}
}

// TestSecurityPostureRecentBlocksAreBounded: the list keeps the ten newest blocks.
func TestSecurityPostureRecentBlocksAreBounded(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.srv.SetEnforcementPoints(communityPoints)
	for i := 0; i < 12; i++ {
		appendLedger(t, h, tenant, hookDecision("deny", fmt.Sprintf("toolu_%02d", i), fmt.Sprintf("tool-%02d", i)))
	}
	enf := enforcementOf(t, posture(t, h, admin, tenantHdr(tenant)))
	recent, _ := enf["recent_blocks"].([]any)
	if len(recent) != 10 {
		t.Fatalf("recent_blocks holds %d, want 10", len(recent))
	}
	if first, _ := recent[0].(map[string]any); first["tool"] != "tool-11" {
		t.Errorf("newest block = %v, want tool-11", first["tool"])
	}
	if last, _ := recent[9].(map[string]any); last["tool"] != "tool-02" {
		t.Errorf("tenth block = %v, want tool-02", last["tool"])
	}
	if enf["blocks_today"] != float64(12) {
		t.Errorf("blocks_today = %v, want 12: the count is not the list", enf["blocks_today"])
	}
}

// TestSecurityPostureBlocksStayInTheirOrganization: each organization counts and lists its
// own ledger's blocks, with the tool read from its own records, and the read keeps the
// ledger's permission, on SQLite and on PostgreSQL, where the tenant scope is row-level
// security.
func TestSecurityPostureBlocksStayInTheirOrganization(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.adminLogin()
		acme := h.createOrg(admin, "acme")
		globex := h.createOrg(admin, "globex")
		h.srv.SetEnforcementPoints(communityPoints)
		appendLedger(t, h, acme, hookDecision("deny", "toolu_01Bash", "Bash"))
		appendLedger(t, h, acme, mcpDecision("deny", "github.delete_repo"))

		globexAdmin := roleToken(t, h, admin, "admin@globex.io", auth.RoleAdmin, globex)
		enf := enforcementOf(t, posture(t, h, globexAdmin, tenantHdr(globex)))
		if enf["blocks_today"] != float64(0) {
			t.Errorf("globex blocks_today = %v, want 0: acme's blocks are not globex's", enf["blocks_today"])
		}
		if recent, _ := enf["recent_blocks"].([]any); len(recent) != 0 {
			t.Errorf("globex recent_blocks = %v, want none", recent)
		}
		acmeEnf := enforcementOf(t, posture(t, h, admin, tenantHdr(acme)))
		if acmeEnf["blocks_today"] != float64(2) {
			t.Errorf("acme blocks_today = %v, want 2", acmeEnf["blocks_today"])
		}
		recent, _ := acmeEnf["recent_blocks"].([]any)
		if len(recent) != 2 {
			t.Fatalf("acme recent_blocks = %v, want 2", acmeEnf["recent_blocks"])
		}
		if hook, _ := recent[1].(map[string]any); hook["tool"] != "Bash" {
			t.Errorf("acme hook block = %v, want the tool Bash read from acme's own record", hook)
		}
		editor := roleToken(t, h, admin, "editor@acme.io", auth.RoleEditor, acme)
		if r := h.do("GET", "/v1/security/posture", editor, nil, tenantHdr(acme)); r.code != http.StatusForbidden {
			t.Errorf("editor posture with blocks = %d, want 403", r.code)
		}
	})
}
