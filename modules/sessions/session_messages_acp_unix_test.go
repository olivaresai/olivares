// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestAgentSummaryAndMessagesWorkForStoppedOpenCodeExportAndRefuseSecrets(t *testing.T) {
	f, runner := openCodeExportFixture(t, 0)
	ctx := t.Context()

	authr := auth.NewAuthenticator(f.h.st, nil)
	adminP, err := authr.Authenticate(ctx, f.admin)
	if err != nil {
		t.Fatal(err)
	}

	// Stop the OpenCode run and drop its live handle so agentRunMessages must use openCodeHistory.
	f.stop(t)
	f.m.rt.dropLive(f.tenant, f.runRef)

	rec, err := f.m.loadRun(ctx, f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	sid := rec.String(colRunClaimSID)
	fence := rec.Int(colClaimFence)
	if sid == "" {
		sid = "osn_" + model.NewID().String()
		fence = 1
		setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunClaimSID: sid, colClaimFence: fence})
		rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
		if err != nil {
			t.Fatal(err)
		}
	}
	if rec.String(colRunLauncherUserID) == "" {
		setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunLauncherUserID: adminP.UserID.String()})
		rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
		if err != nil {
			t.Fatal(err)
		}
	}

	issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(ctx, adminP, auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: model.NewID(), FolderRef: "test-folder",
		SessionRef: sid, RunRef: f.runRef, Fence: fence,
	})
	if err != nil {
		t.Fatal(err)
	}
	callerSession, err := issuer.Authenticate(ctx, bearer)
	if err != nil {
		t.Fatal(err)
	}

	// 1. agentSummary reads the stopped OpenCode export and returns the final assistant reply.
	if sum := f.m.agentSummary(ctx, f.tenant, rec); sum != "ok, done" {
		t.Fatalf("agentSummary(stopped opencode) = %q, want %q", sum, "ok, done")
	}

	// 2. AgentMessages reads the stopped OpenCode export and returns user + assistant messages.
	raw, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0)
	if err != nil {
		t.Fatalf("AgentMessages(stopped opencode) = %v", err)
	}
	dto, ok := raw.(messagesDTO)
	if !ok {
		t.Fatalf("AgentMessages returned %T, want messagesDTO", raw)
	}
	if dto.Driver != providerDriverOpenCode || dto.Transcript != activityTranscriptRead || len(dto.Items) != 2 {
		t.Fatalf("stopped opencode dto = %+v, want driver=opencode transcript=read 2 items", dto)
	}
	if dto.Items[0].Role != messageRoleUser || dto.Items[0].Text != "please list the directory" ||
		dto.Items[1].Role != messageRoleAssistant || dto.Items[1].Text != "ok, done" {
		t.Fatalf("stopped opencode items = %+v", dto.Items)
	}
	if len(runner.specs) != 2 {
		t.Fatalf("export launches = %d, want 2 (agentSummary + AgentMessages)", len(runner.specs))
	}

	// 3. A secret-bearing stopped OpenCode run is refused with 409 BEFORE spawning opencode export.
	setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunGitRead: "binding:owner/repo"})
	if _, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0); !errors.Is(err, errActivitySecretBearing) || agentStatus(err) != http.StatusConflict {
		t.Fatalf("AgentMessages(secret-bearing stopped opencode) = %v (status %d), want 409 errActivitySecretBearing", err, agentStatus(err))
	}
	if len(runner.specs) != 2 {
		t.Fatalf("secret-bearing refusal must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}
	rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	if sum := f.m.agentSummary(ctx, f.tenant, rec); sum != "" {
		t.Fatalf("agentSummary(secret-bearing stopped opencode) = %q, want empty", sum)
	}
	if len(runner.specs) != 2 {
		t.Fatalf("secret-bearing agentSummary must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}

	// 4. A stopped OpenCode run that used a package registry token is also refused with 409 BEFORE export.
	setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{
		colRunGitRead:         "",
		colRunRegistrySecrets: `[{"env":"NPM_TOKEN","secret":"npm-tok"}]`,
	})
	if _, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0); !errors.Is(err, errActivityRegistryToken) || agentStatus(err) != http.StatusConflict {
		t.Fatalf("AgentMessages(registry-token stopped opencode) = %v (status %d), want 409 errActivityRegistryToken", err, agentStatus(err))
	}
	if len(runner.specs) != 2 {
		t.Fatalf("registry-token refusal must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}
}
