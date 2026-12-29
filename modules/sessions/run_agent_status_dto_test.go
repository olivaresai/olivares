// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

func TestRunAgentStatusIncludedOnlyForOutputReadersAndClearedOnTurnEnd(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	hdr := tenantHdr(tenant)
	luisP, anaP := x.people(t)

	if _, err := m.SetRunAgentStatus(t.Context(), tenant, x.session, "verifying migration safety", "verifying"); err != nil {
		t.Fatalf("SetRunAgentStatus: %v", err)
	}

	// 0. Base toRunDTO never populates status_line, phase, or status_updated_at (R9);
	// and a caller lacking sessions:output:read (or reading another person's session)
	// never receives agent-written status text through showContent.
	rec, err := m.loadRun(t.Context(), tenant, x.f.run)
	if err != nil {
		t.Fatal(err)
	}
	baseDTO := m.toRunDTO(rec)
	if baseDTO.StatusLine != "" || baseDTO.Phase != "" || baseDTO.StatusUpdatedAt != "" {
		t.Fatalf("toRunDTO leaked agent status before showContent authorization: %+v", baseDTO)
	}

	noOutputReadDTO := m.toRunDTO(rec)
	m.showContent(t.Context(), api.ModuleContext{
		Tenant:    tenant,
		Principal: luisP,
		Admission: func(_ context.Context, q auth.Request) bool { return q.Permission != permRunOutput },
	}, rec, &noOutputReadDTO)
	if noOutputReadDTO.StatusLine != "" || noOutputReadDTO.Phase != "" || noOutputReadDTO.StatusUpdatedAt != "" {
		t.Fatalf("showContent leaked status to caller without sessions:output:read: %+v", noOutputReadDTO)
	}

	otherPersonDTO := m.toRunDTO(rec)
	m.showContent(t.Context(), api.ModuleContext{
		Tenant:    tenant,
		Principal: anaP,
		Admission: func(_ context.Context, _ auth.Request) bool { return true },
	}, rec, &otherPersonDTO)
	if otherPersonDTO.StatusLine != "" || otherPersonDTO.Phase != "" || otherPersonDTO.StatusUpdatedAt != "" {
		t.Fatalf("showContent leaked status to another person: %+v", otherPersonDTO)
	}

	// 1. Detail read by the launcher (holding sessions:output:read) carries status_line,
	// phase, status_updated_at without changing the engine's derived state.
	detail := x.f.h.do(http.MethodGet, "/v1/m/sessions/runs/"+x.f.run, x.luis, hdr)
	if detail.code != http.StatusOK {
		t.Fatalf("GET /runs/%s = %d %s", x.f.run, detail.code, detail.raw)
	}
	if detail.body["status_line"] != "verifying migration safety" || detail.body["phase"] != "verifying" || detail.body["status_updated_at"] == "" {
		t.Fatalf("detail DTO missing agent status fields: %+v", detail.body)
	}
	if detail.body["state"] != stateRunning && detail.body["state"] != stateIdle {
		t.Fatalf("unexpected engine state in detail DTO: %v", detail.body["state"])
	}

	// 2. List read (GET /v1/m/sessions/runs) includes status_line, phase, status_updated_at on the matching row.
	list := x.f.h.do(http.MethodGet, "/v1/m/sessions/runs", x.luis, hdr)
	if list.code != http.StatusOK || !strings.Contains(list.raw, `"status_line":"verifying migration safety"`) || !strings.Contains(list.raw, `"phase":"verifying"`) {
		t.Fatalf("GET /runs missing agent status fields: %d %s", list.code, list.raw)
	}

	// 3. Viewer role (holding sessions:run:read without sessions:output:read) never sees status_line.
	viewerTok := x.f.h.userToken(x.f.admin, tenant, "viewer-status@peers.test", auth.RoleViewer)
	viewerList := x.f.h.do(http.MethodGet, "/v1/m/sessions/runs", viewerTok, hdr)
	if strings.Contains(viewerList.raw, "verifying migration safety") {
		t.Fatalf("viewer without sessions:output:read received agent status text: %s", viewerList.raw)
	}

	// 4. Ending the turn clears status_line, phase, and status_updated_at from both list and detail DTOs.
	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("missing live run")
	}
	m.finishSessionCalls(live, "", 1)

	afterDetail := x.f.h.do(http.MethodGet, "/v1/m/sessions/runs/"+x.f.run, x.luis, hdr)
	if afterDetail.code != http.StatusOK {
		t.Fatalf("GET /runs/%s after turn end = %d %s", x.f.run, afterDetail.code, afterDetail.raw)
	}
	for _, field := range []string{"status_line", "phase", "status_updated_at"} {
		if _, present := afterDetail.body[field]; present {
			t.Fatalf("expected %s omitted after turn end, got %+v", field, afterDetail.body)
		}
	}
	afterList := x.f.h.do(http.MethodGet, "/v1/m/sessions/runs", x.luis, hdr)
	if afterList.code != http.StatusOK || strings.Contains(afterList.raw, "verifying migration safety") {
		t.Fatalf("GET /runs retained stale agent status after turn end: %s", afterList.raw)
	}
}
