// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// The CURRENT provider profile at the effect boundary, through authenticated
// HTTP, the real store, the native Runner and an owned Codex JSON-RPC child.
//
// ⛔ WHY THESE EXIST. assertRunAuthority proved four things and all four are
// about identity or generation, none about the profile's CURRENT LIFECYCLE. An
// independent review retired a live profile over its own admin route and measured
// every holder effect still crossing: a pending approval answered `approved`, a
// fenced interrupt sent turn/interrupt, a fenced text sent turn/start, and a
// fenced stop ended the process. Retirement was enforced at launch and at resume
// and nowhere in between.
//
// The shape is the reviewer's and is kept on purpose: count the METHODS the child
// actually saw, not the errors a helper returned. A refusal that still writes to
// the process is the defect, and only the child can report it.

// retireProfileOverHTTP retires a profile through the operator's own admin route,
// so the state under test is a COMMITTED transition and not a fixture poke at a
// row. That distinction is the whole point of the check: a hand-mutated record
// could pass a test the real lifecycle would fail.
func retireProfileOverHTTP(t *testing.T, h *harness, admin string, tenant model.TenantID, ref string) {
	t.Helper()
	retired := h.do(http.MethodPost, "/v1/m/sessions/provider-profiles/"+ref+"/retire",
		admin, tenantHdr(tenant))
	if retired.code != http.StatusOK || retired.body["state"] != ProfileRetired {
		t.Fatalf("retire live profile = %d %s", retired.code, retired.raw)
	}
}

// TestCodexRuntimeRetiredProfileRevokesTheUNFENCEDDriverControls is the other
// half of the control surface. The fenced plane is exercised above; a run with no
// durable work stamp reaches the same child through the LEGACY routes, and those
// answer to the same profile.
//
// It is a separate test because the two planes select different code paths above
// assertRunAuthority, and a correction that only reached one of them would look
// complete from either test alone.
func TestCodexRuntimeRetiredProfileRevokesTheUNFENCEDDriverControls(t *testing.T) {
	m, h, admin, tenant, prof := codexHTTPHarness(t, "retired-profile-unfenced")
	record := setCodexFixture(t, prof, codexFixture{
		ThreadID: "thread-retired-unfenced", Account: "apikey",
	})
	runRef, live := codexHTTPRun(t, m, h, admin, tenant, prof)
	inputPath := "/v1/m/sessions/runs/" + runRef + "/input"
	ctx := context.Background()

	// Positive first: with the profile current, the unfenced routes work.
	opened := h.doJSON(http.MethodPost, inputPath, admin, map[string]any{
		"text": "unfenced turn",
	}, tenantHdr(tenant))
	if opened.code != http.StatusAccepted {
		t.Fatalf("unfenced text on a CURRENT profile = %d %s", opened.code, opened.raw)
	}
	waitFor(t, "the turn is active on the child", func() bool { return live.session.ActiveTurn() != "" })
	starts := countMethod(readFixtureRecord(t, record).Methods, codexMethodTurnStart)

	retireProfileOverHTTP(t, h, admin, tenant, prof.Ref)

	if err := m.sendTextInput(ctx, tenant, runRef, "must be revoked"); err == nil {
		t.Error("the unfenced text route must refuse once the profile is retired")
	}
	if _, err := m.interruptRun(ctx, tenant, runRef, "user:operator", model.ActorUser); err == nil {
		t.Error("the unfenced interrupt must refuse once the profile is retired")
	}
	pid := live.proc.PID()
	if _, err := m.stopRun(ctx, tenant, runRef, "user:operator", model.ActorUser); err == nil {
		t.Error("the unfenced stop must refuse once the profile is retired")
	}

	after := readFixtureRecord(t, record)
	if got := countMethod(after.Methods, codexMethodTurnStart); got != starts {
		t.Errorf("a revoked unfenced text crossed the child: turn/start %d -> %d", starts, got)
	}
	if got := countMethod(after.Methods, codexMethodTurnInterrupt); got != 0 {
		t.Errorf("a revoked unfenced interrupt crossed the child: turn/interrupt = %d", got)
	}
	if !processRunning(pid) {
		t.Error("a refused unfenced stop ended the owned process")
	}
	// The turn the child is still executing was never canceled, which is the
	// honest consequence: revoking the holder does not reach into the provider.
	if live.session.ActiveTurn() == "" {
		t.Error("a refused interrupt canceled the turn anyway")
	}
}
