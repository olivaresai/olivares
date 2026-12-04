// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// TestSessionRmKeepsARunUnderALegalHold: deleting a session's record (`olivares
// agent session rm`, DELETE /runs/{ref}) asks the legal-hold gate, which is wired in every
// edition. A hold on the session (the canonical session it ran as, or the run itself)
// refuses the deletion with a coded 423 and the record stays; a hold that cannot be ruled out
// refuses too (503); with no hold the record is deleted as before.
func TestSessionRmKeepsARunUnderALegalHold(t *testing.T) {
	ctx := context.Background()
	gate := &recordsHoldGate{}
	m := New(WithHoldGate(gate))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "delete-held")
	workspace := workAPICreateWorkspace(t, h, tenant, "delete-held")
	const runRef, claim = "run-held", "osn_01a14509-fee7-7000-8000-000000000003"
	seedCleanedRun(t, h.st, tenant, runRef, workspace, claim)
	remove := func() resp {
		t.Helper()
		return h.do("DELETE", "/v1/m/sessions/runs/"+runRef, admin, tenantHdr(tenant))
	}
	for _, c := range []struct {
		name    string
		heldRef string
		err     error
		code    int
		says    string
	}{
		{"a hold on the session it ran as", claim, nil, http.StatusLocked, "legal hold"},
		{"a hold on the run", runRef, nil, http.StatusLocked, "legal hold"},
		{"a hold that cannot be ruled out", "", errors.New("compliance store unavailable"), http.StatusServiceUnavailable, "legal-hold check unavailable"},
	} {
		gate.held, gate.heldRef, gate.err = c.err == nil, c.heldRef, c.err
		if r := remove(); r.code != c.code || !strings.Contains(r.raw, c.says) {
			t.Errorf("%s: delete = %d %s, want %d saying %q", c.name, r.code, r.raw, c.code, c.says)
		}
		if _, err := m.loadRun(ctx, tenant, runRef); err != nil {
			t.Fatalf("%s: the held session's record is gone: %v", c.name, err)
		}
	}
	gate.held, gate.heldRef, gate.err = false, "", nil
	if r := remove(); r.code != http.StatusOK {
		t.Fatalf("delete with no hold = %d %s, want 200", r.code, r.raw)
	}
	if _, err := m.loadRun(ctx, tenant, runRef); err == nil {
		t.Error("the session's record is still there after a delete with no hold")
	}
}
