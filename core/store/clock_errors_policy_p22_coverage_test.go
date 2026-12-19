// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestStoreErrorSentinelsUniqueAndNonEmptyP22(t *testing.T) {
	t.Parallel()

	sentinels := []struct {
		name string
		err  error
	}{
		{"ErrNotFound", ErrNotFound},
		{"ErrConflict", ErrConflict},
		{"ErrInvalidID", ErrInvalidID},
		{"ErrNoTenant", ErrNoTenant},
		{"ErrUnknownEntity", ErrUnknownEntity},
		{"ErrInvalidDescriptor", ErrInvalidDescriptor},
		{"ErrAppendOnly", ErrAppendOnly},
		{"ErrTenantViolation", ErrTenantViolation},
		{"ErrReadOnly", ErrReadOnly},
		{"ErrUserAuthorityNotHeld", ErrUserAuthorityNotHeld},
		{"ErrTransactionTimeNotObserved", ErrTransactionTimeNotObserved},
		{"ErrRowLockUnavailable", ErrRowLockUnavailable},
		{"ErrResidencyViolation", ErrResidencyViolation},
		{"ErrTenantSuspended", ErrTenantSuspended},
		{"ErrTenantNotInService", ErrTenantNotInService},
		{"ErrCursorWithSort", ErrCursorWithSort},
		{"ErrInvalidProjection", ErrInvalidProjection},
		{"ErrNotLeader", ErrNotLeader},
		{"ErrAuditSpoolFull", ErrAuditSpoolFull},
		{"ErrReservedAuditAction", ErrReservedAuditAction},
		{"ErrAuditFilterUnavailable", ErrAuditFilterUnavailable},
		{"ErrStoreUnavailable", ErrStoreUnavailable},
		{"ErrCommitOutcomeUnknown", ErrCommitOutcomeUnknown},
		{"ErrResourceCycle", ErrResourceCycle},
		{"ErrWorkspaceCycle", ErrWorkspaceCycle},
		{"ErrInvalidVerdict", ErrInvalidVerdict},
		{"ErrEvidenceMissing", ErrEvidenceMissing},
		{"ErrEnumerationNotAuthoritative", ErrEnumerationNotAuthoritative},
		{"ErrSchemaTriggerMissing", ErrSchemaTriggerMissing},
		{"ErrSchemaTriggerInert", ErrSchemaTriggerInert},
		{"ErrSchemaTriggerTampered", ErrSchemaTriggerTampered},
		{"ErrSchemaTriggerUnexecutable", ErrSchemaTriggerUnexecutable},
		{"ErrSchemaBoundaryTableMissing", ErrSchemaBoundaryTableMissing},
		{"ErrSchemaBoundaryGrantMissing", ErrSchemaBoundaryGrantMissing},
		{"ErrSchemaBoundaryUnjudgeable", ErrSchemaBoundaryUnjudgeable},
		{"ErrAppendOnlyACLOpen", ErrAppendOnlyACLOpen},
		{"ErrAppendOnlyGrantMissing", ErrAppendOnlyGrantMissing},
		{"ErrEngineSchemaUnusable", ErrEngineSchemaUnusable},
		{"ErrAppendOnlyACLUnverifiable", ErrAppendOnlyACLUnverifiable},
		{"ErrWorkspaceConfinement", ErrWorkspaceConfinement},
		{"ErrWorkspaceLineageRequired", ErrWorkspaceLineageRequired},
		{"ErrTenantTablesUnresolved", ErrTenantTablesUnresolved},
		{"ErrPostgresUpgradePrivilegePreflight", ErrPostgresUpgradePrivilegePreflight},
		{"ErrDispositionHeld", ErrDispositionHeld},
		{"ErrAuditTreeIncomplete", ErrAuditTreeIncomplete},
	}

	seenMsg := make(map[string]string, len(sentinels))
	for i, s := range sentinels {
		if s.err == nil {
			t.Fatalf("%s is nil", s.name)
		}
		msg := s.err.Error()
		if strings.TrimSpace(msg) == "" {
			t.Fatalf("%s has empty message", s.name)
		}
		if prev, dup := seenMsg[msg]; dup {
			t.Errorf("duplicate error message %q shared by %s and %s", msg, prev, s.name)
		}
		seenMsg[msg] = s.name

		wrapped := fmt.Errorf("wrap: %w", s.err)
		if !errors.Is(wrapped, s.err) {
			t.Errorf("errors.Is(wrapped, %s) = false, want true", s.name)
		}
		if i > 0 && errors.Is(s.err, sentinels[i-1].err) {
			t.Errorf("%s unexpectedly matches %s", s.name, sentinels[i-1].name)
		}
	}
}

func TestHeldErrorAndHeldDispositionP22(t *testing.T) {
	t.Parallel()

	holdID := model.NewID()
	targetID := model.NewID()
	tenantID := model.TenantID(model.NewID())
	held := &HeldError{
		ReadPermission: "compliance:holds:read",
		HoldID:         holdID,
		Tenant:         tenantID,
		Kind:           model.Kind("core.agent"),
		Target:         targetID,
	}

	if got := held.Error(); got != ErrDispositionHeld.Error() {
		t.Fatalf("HeldError.Error() = %q, want %q", got, ErrDispositionHeld.Error())
	}
	if !errors.Is(held, ErrDispositionHeld) {
		t.Fatalf("errors.Is(held, ErrDispositionHeld) = false, want true")
	}

	cases := []struct {
		name   string
		err    error
		wantOK bool
	}{
		{name: "nil error", err: nil, wantOK: false},
		{name: "plain sentinel", err: ErrDispositionHeld, wantOK: false},
		{name: "unrelated error", err: ErrNotFound, wantOK: false},
		{name: "direct held error", err: held, wantOK: true},
		{name: "wrapped held error", err: fmt.Errorf("delete blocked: %w", held), wantOK: true},
		{name: "joined held error", err: errors.Join(ErrConflict, held), wantOK: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := HeldDisposition(tc.err)
			if ok != tc.wantOK {
				t.Fatalf("HeldDisposition() ok = %v, want %v", ok, tc.wantOK)
			}
			if tc.wantOK {
				if got.HoldID != holdID || got.Target != targetID || got.Tenant != tenantID {
					t.Errorf("HeldDisposition() fields mismatch: %+v", got)
				}
				if got.ReadPermission != "compliance:holds:read" {
					t.Errorf("ReadPermission = %q, want compliance:holds:read", got.ReadPermission)
				}
			}
		})
	}
}

func TestDispositionLockKeyAndWaitHookP22(t *testing.T) {
	t.Parallel()

	tid := model.TenantID("01900000-0000-7000-8000-000000000001")
	if got := DispositionLockKey(tid); got != "disposition:01900000-0000-7000-8000-000000000001" {
		t.Errorf("DispositionLockKey(tid) = %q", got)
	}
	if got := DispositionLockKey(model.SystemTenantID); got != "disposition:"+model.SystemTenantID.String() {
		t.Errorf("DispositionLockKey(SystemTenantID) = %q", got)
	}
	if got := DispositionLockKey(""); got != "disposition:" {
		t.Errorf("DispositionLockKey(empty) = %q, want disposition:", got)
	}
	if hook := DispositionWaitTestHook(); hook != nil {
		t.Errorf("DispositionWaitTestHook() = non-nil, want nil by default")
	}
}

func TestWorkspaceBoundaryAndForceQueryP22(t *testing.T) {
	t.Parallel()

	wsDef := model.NewID()
	wsOther := model.NewID()

	bDefault := workspaceBoundary{id: wsDef, slug: "default", defaultID: wsDef}
	bOther := workspaceBoundary{id: wsOther, slug: "eng", defaultID: wsDef}

	if !bDefault.isDefault() {
		t.Fatalf("bDefault.isDefault() = false, want true")
	}
	if bOther.isDefault() {
		t.Fatalf("bOther.isDefault() = true, want false")
	}
	if got := bOther.effectiveID(""); got != wsDef {
		t.Errorf("effectiveID(zero) = %q, want %q", got, wsDef)
	}
	if got := bOther.effectiveID(wsOther); got != wsOther {
		t.Errorf("effectiveID(wsOther) = %q, want %q", got, wsOther)
	}

	// filterFor matrix
	specIDDefault := model.WorkspaceLineageSpec{
		Column:   "workspace_id",
		Encoding: model.WorkspaceLineageID,
		Unset:    model.WorkspaceUnsetMeansDefault,
	}
	specIDHidden := model.WorkspaceLineageSpec{
		Column:   "workspace_id",
		Encoding: model.WorkspaceLineageID,
		Unset:    model.WorkspaceUnsetHidden,
	}
	specSlugDefault := model.WorkspaceLineageSpec{
		Column:   "workspace_slug",
		Encoding: model.WorkspaceLineageSlug,
		Unset:    model.WorkspaceUnsetMeansDefault,
	}

	if f := bDefault.filterFor(specIDDefault); f.Op != model.OpEqOrUnset || f.Value != wsDef.String() {
		t.Errorf("bDefault.filterFor(specIDDefault) = %+v", f)
	}
	if f := bDefault.filterFor(specIDHidden); f.Op != model.OpEq || f.Value != wsDef.String() {
		t.Errorf("bDefault.filterFor(specIDHidden) = %+v", f)
	}
	if f := bOther.filterFor(specIDDefault); f.Op != model.OpEq || f.Value != wsOther.String() {
		t.Errorf("bOther.filterFor(specIDDefault) = %+v", f)
	}
	if f := bOther.filterFor(specSlugDefault); f.Op != model.OpEq || f.Value != "eng" || f.Column != "workspace_slug" {
		t.Errorf("bOther.filterFor(specSlugDefault) = %+v", f)
	}

	// owns matrix
	ownsCases := []struct {
		name       string
		b          workspaceBoundary
		spec       model.WorkspaceLineageSpec
		raw        string
		wantInside bool
		wantOK     bool
	}{
		{"empty unset-means-default on default", bDefault, specIDDefault, "", true, true},
		{"empty unset-means-default on non-default", bOther, specIDDefault, "", false, true},
		{"empty unset-hidden on default", bDefault, specIDHidden, "", false, true},
		{"slug match", bOther, specSlugDefault, "eng", true, true},
		{"slug mismatch", bOther, specSlugDefault, "sales", false, true},
		{"id match", bOther, specIDDefault, wsOther.String(), true, true},
		{"id mismatch", bOther, specIDDefault, wsDef.String(), false, true},
		{"malformed id", bOther, specIDDefault, "not-a-uuid", false, false},
		{"unknown encoding", bOther, model.WorkspaceLineageSpec{Column: "ws", Encoding: "bogus"}, "val", false, false},
	}
	for _, tc := range ownsCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inside, ok := tc.b.owns(tc.spec, tc.raw)
			if inside != tc.wantInside || ok != tc.wantOK {
				t.Errorf("owns(%q) = (%v, %v), want (%v, %v)", tc.raw, inside, ok, tc.wantInside, tc.wantOK)
			}
		})
	}

	// forceQuery replaces existing lineage column filter and preserves others without mutating input
	origFilters := []model.Filter{
		{Column: "status", Op: model.OpEq, Value: "active"},
		{Column: "workspace_id", Op: model.OpEq, Value: wsDef.String()},
		{Column: "name", Op: model.OpEq, Value: "alpha"},
	}
	q := model.Query{Filters: origFilters, Limit: 25, Cursor: "cur-1"}
	forced := forceQuery(q, model.Filter{Column: "workspace_id", Op: model.OpEq, Value: wsOther.String()})
	if forced.Limit != 25 || forced.Cursor != "cur-1" {
		t.Errorf("forceQuery did not preserve Limit/Cursor: %+v", forced)
	}
	if len(forced.Filters) != 3 {
		t.Fatalf("len(forced.Filters) = %d, want 3", len(forced.Filters))
	}
	if forced.Filters[2].Column != "workspace_id" || forced.Filters[2].Value != wsOther.String() {
		t.Errorf("forced lineage filter = %+v", forced.Filters[2])
	}
	if origFilters[1].Value != wsDef.String() {
		t.Errorf("forceQuery mutated caller filter slice")
	}

	if err := denied("audit"); !errors.Is(err, ErrWorkspaceLineageRequired) {
		t.Errorf("denied() = %v, want ErrWorkspaceLineageRequired", err)
	}
	if err := deniedWrite("cross-ws"); !errors.Is(err, ErrWorkspaceConfinement) {
		t.Errorf("deniedWrite() = %v, want ErrWorkspaceConfinement", err)
	}
}

func TestCountPageAndConfineWorkspaceInputGuardsP22(t *testing.T) {
	t.Parallel()

	c, err := countPage([]string{"a", "b"}, model.Page{HasMore: true}, nil)
	if err != nil || c.Count != 2 || !c.Capped {
		t.Errorf("countPage() = (%+v, %v), want ({Count:2 Capped:true}, nil)", c, err)
	}
	sentinel := errors.New("boom")
	_, err = countPage([]int(nil), model.Page{}, sentinel)
	if !errors.Is(err, sentinel) {
		t.Errorf("countPage error = %v, want %v", err, sentinel)
	}

	if _, err := ConfineWorkspace(context.Background(), nil, model.NewID()); err == nil {
		t.Errorf("ConfineWorkspace(nil scope) succeeded, want error")
	}
	if _, err := ConfineWorkspaceFor(context.Background(), nil, "", ""); err == nil {
		t.Errorf("ConfineWorkspaceFor(nil scope) succeeded, want error")
	}
	if _, err := ReadWorkspaceUserGroups(context.Background(), nil, model.SystemTenantID, ""); !errors.Is(err, ErrWorkspaceConfinement) {
		t.Errorf("ReadWorkspaceUserGroups(zero ws) = %v, want ErrWorkspaceConfinement", err)
	}
}
