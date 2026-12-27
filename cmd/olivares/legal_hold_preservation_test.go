// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// TestBootWithActiveTenantHoldAndStuckLiveSessionBecomesReady exercises the real
// serve boot + promotion recovery path with a stored tenant legal hold, an orphaned
// running session carrying live credentials, and an open sessions.live row (the exact
// 1.0.0-1.0.5 loop scenario). The server must start cleanly, settle the run, set
// ended_at on sessions.live, and revoke its bearer credentials.
func TestBootWithActiveTenantHoldAndStuckLiveSessionBecomesReady(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: true})
	if err != nil {
		t.Fatalf("initial serve boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(ctx, model.Org{Name: "HeldBoot", Slug: "heldboot", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var workspace model.ID
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		workspace = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}

	actor, err := auth.NewSystemOperator("sessions-runtime-test", "seed stuck held session")
	if err != nil {
		t.Fatal(err)
	}
	runRef := model.NewID().String()
	sid := "osn_" + model.NewID().String()
	launchID := model.NewID()
	const agentRef = "agent:stuck-held"
	authr := auth.NewAuthenticator(eng.store, nil)
	work, err := authr.IssueWorkSessionCredential(ctx, actor, auth.WorkSessionCredentialSpec{
		Tenant: tenant, SessionRef: sid, RunRef: runRef, AgentRef: agentRef, ClaimFence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	commEnabled := eng.sessionsMod.CommunicationSessionCredentialsEnabled()
	var commToken string
	row := model.Record{
		"run_ref": runRef, "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "state": "running", "last_event_seq": int64(0),
		"agent_ref": agentRef, "claim_sid": sid,
		"claim_holder": agentRef, "claim_fence": int64(1),
		"runtime_launch_id":          launchID.String(),
		"authz_workspace_id":         workspace.String(),
		"work_credential_id":         work.ID.String(),
		"work_credential_expires_at": model.NewTimestamp(work.ExpiresAt).String(),
	}
	if commEnabled {
		cred, err := authr.IssueCommunicationSessionCredential(ctx, actor, auth.CommunicationSessionCredentialSpec{
			Tenant: tenant, WorkspaceID: workspace, SessionRef: sid, RunRef: runRef, AgentRef: agentRef, ClaimFence: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		commToken = cred.Token
		row["communication_workspace_id"] = workspace.String()
		row["communication_credential_id"] = cred.ID.String()
		row["communication_credential_expires_at"] = model.NewTimestamp(cred.ExpiresAt).String()
	}

	nowTS := model.NewTimestamp(time.Now().UTC()).String()
	var liveID model.ID
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		if _, err := runs.Create(ctx, row); err != nil {
			return err
		}
		lives, err := sc.Ext("sessions.live")
		if err != nil {
			return err
		}
		live, err := lives.Create(ctx, model.Record{
			"session_ref": "ext-" + runRef, "observation_scope": "managed:" + sid,
			"canonical_sid": sid, "run_ref": runRef,
			"input_tokens": int64(0), "output_tokens": int64(0), "cost_micro_usd": int64(0),
			"event_count": int64(0), "tool_call_count": int64(0),
			"first_event_at": nowTS, "last_event_at": nowTS,
			"authz_workspace_id": workspace.String(),
		})
		if err != nil {
			return err
		}
		liveID = model.ID(live.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := holdtest.Place(ctx, eng.store, tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// Reboot with the active tenant hold in place: server must start cleanly without
	// any manual keyring removal, settle the stuck run, and revoke its credentials.
	prepareCompositionTestBoot(t)
	restarted, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: true})
	if err != nil {
		t.Fatalf("serve restart under active tenant hold failed: %v", err)
	}
	defer func() { _ = restarted.Close() }()

	if err := restarted.store.View(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		recs, _, err := runs.List(ctx, model.Query{Limit: 10})
		if err != nil {
			return err
		}
		var state string
		for _, r := range recs {
			if r.String("run_ref") == runRef {
				state = r.String("state")
			}
		}
		if state != "stopped" {
			t.Fatalf("stuck run state after restart = %q, want stopped", state)
		}
		lives, err := sc.Ext("sessions.live")
		if err != nil {
			return err
		}
		live, err := lives.Get(ctx, liveID)
		if err != nil {
			return err
		}
		if live.String("ended_at") == "" {
			t.Fatalf("sessions.live ended_at was not set on restart")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	checker := auth.NewAuthenticator(restarted.store, nil)
	if _, err := checker.Authenticate(ctx, work.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("work bearer survived restart under hold: %v", err)
	}
	if commEnabled {
		if _, err := checker.Authenticate(ctx, commToken); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("communication bearer survived restart under hold: %v", err)
		}
	}
}
