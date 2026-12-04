// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The run below is flagged for recording by the launch gate's CRITICAL floor (dontAsk with no
// built-in allowlist). Session templates, the other way a run asks for recording, are Olivares
// AI Engineer (EDITIONS.md) and this build does not carry them; the licensed build's own
// tree runs the template case under an Engineer license.

// TestComposedEngineRecordsAFlaggedRun pins what the launch gate's recording flag relies
// on: the composed engine wires the ledger recorder, so a run flagged for recording (here a
// CRITICAL launch; in the licensed build a template can flag one too) leaves its sealed I/O
// anchor in the signed ledger. Real boot, API, recorder and CRITICAL classification, and a
// protocol stub for the CLI; the human approval a CRITICAL launch waits for is a labeled
// stand-in.
func TestComposedEngineRecordsAFlaggedRun(t *testing.T) {
	s := bootStubSessionEngine(t, false)
	sessions.WithLaunchGate(&sessionLaunchGate{bridge: &fakeOpener{status: nbApproved}, pep: s.eng.hookCredentials().provisioner()})(s.eng.sessionsMod)
	ws := s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": s.folder, "name": "folder"}, http.StatusCreated)
	profile := s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{"driver": "claude", "config_home": s.home, "user_home": s.home, "auth_source": "provider_account_home", "display_name": "stub"}, http.StatusCreated)
	run := s.do("POST", "/v1/m/sessions/runs", map[string]any{"name": "recorded", "transport": "stream-json", "permission_mode": "dontAsk", "isolation": "native", "workspace_ref": ws["workspace_ref"], "provider_profile_ref": profile["profile_ref"]}, http.StatusCreated)
	ref, _ := run["run_ref"].(string)
	if run["state"] != "running" || run["record_io"] != true || ref == "" {
		t.Fatalf("launch state=%v record_io=%v run_ref=%q, want running, true and a reference", run["state"], run["record_io"], ref)
	}
	// The run carries the stub's session id once its init frame went through the bridge,
	// which is where a frame is recorded.
	eventually(t, "the stub's init frame", func() bool {
		return s.do("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)["claude_session_id"] == "dormant-stub"
	})
	s.do("POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}, http.StatusOK)
	eventually(t, "the run's sealed I/O anchor in the ledger", func() bool {
		sealed := false
		if err := s.eng.store.View(context.Background(), model.TenantID(s.tenant), func(sc store.Scope) error {
			cw, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				return errors.New("audit log does not expose WalkCanonical")
			}
			return cw.WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
				if ev.Action == sessionIOAction && ev.TargetID == model.ID(ref) && bytes.Contains([]byte(meta), []byte(`"sealed"`)) {
					sealed = true
				}
				return nil
			})
		}); err != nil {
			t.Fatalf("walk the ledger: %v", err)
		}
		return sealed
	})
}
