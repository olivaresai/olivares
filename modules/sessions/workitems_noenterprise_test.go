//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Work items, their decisions and leases are part of Olivares AI Engineer (EDITIONS K2).
// Below it the sessions module mounts every route the licensed build mounts for them,
// with the same method, path and permission, and every one of them, the reads included,
// answers 403 edition_required naming Engineer and the work-items capability without reading
// or changing anything: the Community build does not carry the code of a capability placed
// above Community (EDITIONS rule 5).
func TestCommunityMountsEveryWorkItemRouteAsTheEditionRefusal(t *testing.T) {
	m := New()
	rec := &channelRouteRecorder{}
	m.workRoutes(rec)
	want := []struct {
		method, pattern string
		perm            auth.Permission
	}{
		{"POST", "/work-items", permWorkWrite},
		{"GET", "/work-items", permWorkRead},
		{"GET", "/work-items/{id}", permWorkRead},
		{"PATCH", "/work-items/{id}", permWorkWrite},
		{"POST", "/work-items/{id}/transitions", permWorkWrite},
		{"POST", "/work-items/{id}/assignments", permWorkAdmin},
		{"GET", "/work-items/{id}/session-attachments", permWorkRead},
		{"PUT", "/work-items/{id}/session-attachments/{ref}", permWorkAdmin},
		{"DELETE", "/work-items/{id}/session-attachments/{ref}", permWorkAdmin},
		{"GET", "/work-items/{id}/dependencies", permWorkRead},
		{"POST", "/work-items/{id}/dependencies", permWorkWrite},
		{"DELETE", "/work-items/{id}/dependencies/{dep_id}", permWorkWrite},
		{"GET", "/work-items/{id}/acceptance", permWorkRead},
		{"POST", "/work-items/{id}/acceptance", permWorkWrite},
		{"PATCH", "/work-items/{id}/acceptance/{criterion_id}", permWorkWrite},
		{"GET", "/work-items/{id}/events", permWorkRead},
		{"GET", "/work-items/{id}/lease", permLeaseRead},
		{"GET", "/leases", permLeaseRead},
		{"POST", "/work-items/{id}/lease/acquire", permLeaseWrite},
		{"POST", "/work-items/{id}/lease/renew", permLeaseWrite},
		{"POST", "/work-items/{id}/lease/release", permLeaseWrite},
		{"POST", "/work-items/{id}/lease/takeover", permLeaseAdmin},
		{"POST", "/work-items/{id}/lease/revoke", permLeaseAdmin},
		{"POST", "/work-items/{id}/lease/clock-rebase", permLeaseAdmin},
		{"POST", "/work-events/{event_id}/replay", permWorkAdmin},
		{"POST", "/decisions", permDecisionWrite},
		{"GET", "/decisions", permDecisionRead},
		{"GET", "/decisions/{id}", permDecisionRead},
		{"POST", "/decisions/{id}/revoke", permDecisionAdmin},
		{"GET", "/work-stream", permWorkRead},
	}
	if len(rec.routes) != len(want) {
		t.Fatalf("mounted %d work-item routes, want %d", len(rec.routes), len(want))
	}
	for i, w := range want {
		got := rec.routes[i]
		if got.method != w.method || got.pattern != w.pattern || got.perm != w.perm {
			t.Fatalf("route %d = %s %s (%s), want %s %s (%s)", i, got.method, got.pattern, got.perm, w.method, w.pattern, w.perm)
		}
		res := httptest.NewRecorder()
		got.handler(res, httptest.NewRequest(got.method, "/v1/m/sessions"+got.pattern, nil), api.ModuleContext{})
		assertWorkItemsEditionRefusal(t, got.method+" "+got.pattern, res)
	}
}

func TestCommunityRefusesTheWorkItemRunSelector(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "selector")
	const path = "/v1/m/sessions/runs"
	for _, query := range []string{
		"?work_item_id=" + model.NewID().String(), "?work_item_id", "?work_item_id=unknown&work_item_id=another",
		"?work_item_id=%zz", "?work%5Fitem_id=%zz", "?work_item_id=invalid;value",
	} {
		r := h.do(http.MethodGet, path+query, admin, tenantHdr(tenant))
		body, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != "engineer" || body["capability"] != "work-items" {
			t.Fatalf("GET %s%s = %d %s, want the Engineer work-items refusal", path, query, r.code, r.raw)
		}
	}
	if r := h.do(http.MethodGet, path, admin, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("ordinary sessions list = %d %s, want 200", r.code, r.raw)
	}
}

// Creating a work item, which a person does in the licensed build, answers the edition
// refusal through the real server below Engineer.
func TestCommunityRefusesWorkItemCreationOverHTTP(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	r := h.doJSON("POST", "/v1/m/sessions/work-items?mode=apply", admin, map[string]any{"command": "item.create"}, tenantHdr(tenant))
	if r.code != http.StatusForbidden {
		t.Fatalf("POST work-items = %d %s, want 403", r.code, r.raw)
	}
	errBody, _ := r.body["error"].(map[string]any)
	if errBody["code"] != "edition_required" || errBody["edition"] != "engineer" || errBody["capability"] != "work-items" {
		t.Fatalf("POST work-items error = %s, want edition_required naming engineer and work-items", r.raw)
	}
}

// The entry points Community code names refuse, or find nothing to do: no work command runs,
// the lease port reads no lease, no participant takes an item, and the lease reaper, the
// outbox drain and a dying session's lease release have no row to act on.
func TestCommunityWorkEntryPointsRefuseOrFindNothing(t *testing.T) {
	ctx, m, tenant := context.Background(), New(), model.TenantID(model.NewID().String())
	if _, err := m.Apply(ctx, tenant, WorkPrincipal{}, WorkCommand{Command: "item.create"}); !errors.Is(err, ErrWorkItemsEditionRequired) {
		t.Fatalf("Apply = %v, want the edition refusal", err)
	}
	if _, err := m.GetLease(ctx, tenant, WorkPrincipal{}, model.NewID()); !errors.Is(err, ErrWorkItemsEditionRequired) {
		t.Fatalf("GetLease = %v, want the edition refusal", err)
	}
	if err := m.checkParticipant(ctx, tenant, model.NewID(), "agent", "a"); !errors.Is(err, ErrWorkItemsEditionRequired) {
		t.Fatalf("checkParticipant = %v, want the edition refusal", err)
	}
	if err := m.OwnerDied(ctx, tenant, "osn_"+model.NewID().String(), "run", "exit"); err != nil {
		t.Fatalf("OwnerDied = %v, want nil", err)
	}
	if n, err := m.ReapWorkLeases(ctx, tenant, 200); n != 0 || err != nil {
		t.Fatalf("ReapWorkLeases = %d, %v, want 0, nil", n, err)
	}
	if err := m.DrainWorkOutboxWithPolicy(ctx, tenant, 200, nil); err != nil {
		t.Fatalf("DrainWorkOutboxWithPolicy = %v, want nil", err)
	}
	res := httptest.NewRecorder()
	m.dispatchWorkMutation(res, httptest.NewRequest("POST", "/v1/m/sessions/work-items", nil), api.ModuleContext{}, "item.create", WorkCommand{Command: "item.create"})
	assertWorkItemsEditionRefusal(t, "mutation", res)
}

func assertWorkItemsEditionRefusal(t *testing.T, what string, res *httptest.ResponseRecorder) {
	t.Helper()
	if res.Code != http.StatusForbidden {
		t.Fatalf("%s = %d %s, want 403", what, res.Code, res.Body.String())
	}
	var body struct {
		Error map[string]string `json:"error"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s body %q: %v", what, res.Body.String(), err)
	}
	if body.Error["code"] != "edition_required" || body.Error["edition"] != "engineer" || body.Error["capability"] != "work-items" ||
		body.Error["message"] != "Sharing work across sessions is part of Olivares AI Engineer." {
		t.Fatalf("%s error = %v, want edition_required naming engineer and work-items", what, body.Error)
	}
}

// What a person stored stays in the store and in `olivares dr backup`, and the same server reads
// it again with a license (EDITIONS rule 5); the Community build does not carry the code that
// reads it. Every read of a stored work item and of what is recorded about it (the list, the
// item, its dependencies, acceptance criteria, events and lease, the lease list, the decisions
// and the work stream) answers 403 edition_required naming Engineer and work-items, as every
// act on them does, and the stored rows are kept.
func TestCommunityRefusesStoredWorkItemReadsAndKeepsTheRows(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	workspace := workAPIWorkspace(t, h, tenant)
	s := storeWorkItemRecords(t, h, tenant, workspace, "user", model.NewID().String())
	hdr := tenantHdr(tenant)
	item := "/v1/m/sessions/work-items/" + s.item.String()

	for _, path := range []string{
		"/v1/m/sessions/work-items", item, item + "/dependencies", item + "/acceptance",
		item + "/events", item + "/lease", "/v1/m/sessions/leases?work_item_id=" + s.item.String(),
		"/v1/m/sessions/decisions", "/v1/m/sessions/decisions/" + s.decision.String(),
		"/v1/m/sessions/work-stream",
	} {
		r := h.do(http.MethodGet, path, admin, hdr)
		errBody, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusForbidden || errBody["code"] != "edition_required" ||
			errBody["edition"] != "engineer" || errBody["capability"] != "work-items" {
			t.Fatalf("GET %s = %d %s, want 403 edition_required naming engineer and work-items", path, r.code, r.raw)
		}
	}

	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for _, row := range []struct {
			kind model.Kind
			id   model.ID
		}{
			{workItemKind, s.item}, {workItemKind, s.blocker}, {workDependencyKind, s.dependency},
			{workAcceptanceKind, s.criterion}, {workDecisionKind, s.decision}, {workEventKind, s.event},
		} {
			repo, err := sc.Ext(row.kind)
			if err != nil {
				return err
			}
			if _, err := repo.Get(context.Background(), row.id); err != nil {
				return fmt.Errorf("stored %s %s: %w", row.kind, row.id, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("the stored rows were not kept: %v", err)
	}
}

// storeWorkItem stores a work item in workspace the way item.create does (the item row and its
// vacant lease), as an earlier Community release left it, and returns its ID.
func storeWorkItem(t *testing.T, h *harness, tenant model.TenantID, workspace model.ID, ownerKind, ownerRef, title, brief string) model.ID {
	t.Helper()
	var itemID model.ID
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		items, err := sc.Ext(workItemKind)
		if err != nil {
			return err
		}
		item, err := items.Create(context.Background(), model.Record{
			colWorkWorkspaceID: workspace.String(), colWorkKind: "task",
			colWorkTitle: title, colWorkBrief: brief, colWorkBriefHash: hashBytes([]byte(brief)),
			colWorkContextRefs: "[]", colWorkStatus: "draft", colWorkPriority: "p1",
			colWorkOwnerKind: ownerKind, colWorkOwnerRef: ownerRef, colWorkOwnerEpoch: int64(1),
			colWorkProvKind: "human", colWorkProvRef: "fixture:upgrade",
			colWorkProvHash: nil, colWorkParentID: nil, colWorkSupersedesID: nil,
			colWorkAcceptanceRevision: int64(1), colWorkBlockedCode: nil, colWorkBlockedReason: nil,
			colWorkTerminalCode: nil, colWorkTerminalReason: nil, colWorkDueAt: nil,
			colWorkReadyAt: nil, colWorkStartedAt: nil, colWorkReviewAt: nil,
			colWorkTerminalAt: nil, colWorkArchivedAt: nil, colWorkLastEventSeq: int64(1),
		})
		if err != nil {
			return err
		}
		itemID = model.ID(item.String(model.ColID))
		leases, err := sc.Ext(workLeaseKind)
		if err != nil {
			return err
		}
		_, err = leases.Create(context.Background(), model.Record{
			colWorkWorkspaceID: workspace.String(), colWorkItemID: itemID.String(),
			colLeaseHolderSID: nil, colLeaseHolderRunRef: nil, colLeaseHolderAgentRef: nil,
			colLeaseFence: int64(0), colLeaseState: workLeaseVacant, colLeaseAcquiredAt: nil,
			colLeaseRenewedAt: nil, colLeaseExpiresAt: nil, colLeaseEndedAt: nil,
			colLeaseEndReason: nil, colLeaseRenewalCount: int64(0),
		})
		return err
	}); err != nil {
		t.Fatalf("store a work item as an earlier Community release did: %v", err)
	}
	return itemID
}

const (
	storedCriterionKey      = "notes-moved"
	storedDecisionKey       = "release-page"
	storedDecisionStatement = "The release notes live on the new page."
)

// storedWorkItemRecords names the rows storeWorkItemRecords stored.
type storedWorkItemRecords struct {
	item, blocker, dependency, criterion, decision, event, eventID model.ID
}

// storeWorkItemRecords stores a work item with what the licensed build records about it: a
// blocking dependency on a second item, a pending acceptance criterion, a decision and its
// effective head, and one recorded event, as an earlier release left them.
func storeWorkItemRecords(t *testing.T, h *harness, tenant model.TenantID, workspace model.ID, ownerKind, ownerRef string) storedWorkItemRecords {
	t.Helper()
	s := storedWorkItemRecords{
		item:    storeWorkItem(t, h, tenant, workspace, ownerKind, ownerRef, "Carry the notes over", "Move the release notes to the new page."),
		blocker: storeWorkItem(t, h, tenant, workspace, ownerKind, ownerRef, "Open the new page", "Publish the empty release page."),
		eventID: model.NewID(),
	}
	now := model.NewTimestamp(time.Now()).String()
	create := func(sc store.Scope, kind model.Kind, rec model.Record) (model.ID, error) {
		repo, err := sc.Ext(kind)
		if err != nil {
			return "", err
		}
		rec[colWorkWorkspaceID] = workspace.String()
		row, err := repo.Create(context.Background(), rec)
		if err != nil {
			return "", fmt.Errorf("%s: %w", kind, err)
		}
		return model.ID(row.String(model.ColID)), nil
	}
	decisionHash := hashBytes([]byte(storedDecisionStatement))
	payload := `{"title":"Carry the notes over"}`
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		var err error
		if s.dependency, err = create(sc, workDependencyKind, model.Record{
			colWorkItemID: s.item.String(), colDepDependsOnID: s.blocker.String(), colDepRelation: "blocks",
			colDepActive: true, colDepAddedByKind: "user", colDepAddedByRef: "user:fixture",
			colDepRemovedByKind: nil, colDepRemovedByRef: nil, colDepRemovedAt: nil,
		}); err != nil {
			return err
		}
		if s.criterion, err = create(sc, workAcceptanceKind, model.Record{
			colWorkItemID: s.item.String(), colAccKey: storedCriterionKey, colAccOrdinal: int64(0),
			colAccStatement: "The notes are on the new page.", colAccRequired: true, colAccState: "pending",
			colAccEvidenceRef: nil, colAccEvidenceHash: nil, colAccVerifiedByKind: nil,
			colAccVerifiedByRef: nil, colAccVerifiedAt: nil, colAccWaiverDecisionID: nil,
		}); err != nil {
			return err
		}
		if s.decision, err = create(sc, workDecisionKind, model.Record{
			colWorkItemID: s.item.String(), colDecisionKey: storedDecisionKey, colDecisionSeq: int64(1),
			colDecisionSubjectKind: "work_item", colDecisionSubjectRef: s.item.String(), colDecisionOperation: "set",
			colDecisionStatement: storedDecisionStatement, colDecisionRationale: "One place for the notes.",
			colDecisionByKind: "user", colDecisionByRef: "user:fixture", colDecisionAuthority: "fixture:upgrade",
			colDecisionSupersedesID: nil, colDecisionRevokesID: nil, colDecisionEffectiveAt: now,
			colDecisionHash: decisionHash,
		}); err != nil {
			return err
		}
		if _, err = create(sc, workDecisionHeadKind, model.Record{
			colWorkItemID: s.item.String(), colDecisionKey: storedDecisionKey, colDecisionCurrentID: s.decision.String(),
			colDecisionCurrentSeq: int64(1), colDecisionHeadState: "effective", colDecisionHeadHash: decisionHash,
		}); err != nil {
			return err
		}
		s.event, err = create(sc, workEventKind, model.Record{
			colEventID: s.eventID.String(), colEventAggregateKind: string(workItemKind), colEventAggregateID: s.item.String(),
			colEventSeq: int64(1), colEventType: "work.item.created", colEventActorKind: "user", colEventActorRef: "user:fixture",
			colEventOccurredAt: now, colEventPayload: payload, colEventPayloadHash: hashBytes([]byte(payload)),
			colEventCommandID: model.NewID().String(), colEventAuditSeq: int64(1), colEventAuditHash: hashBytes([]byte("audit")),
		})
		return err
	}); err != nil {
		t.Fatalf("store a work item's records as an earlier release did: %v", err)
	}
	return s
}
