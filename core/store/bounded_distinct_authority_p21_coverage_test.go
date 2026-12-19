// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

type p21FakeBoundedFactory struct {
	gotOpts BoundedReadOptions
}

func (f *p21FakeBoundedFactory) NewBoundedReader(opts BoundedReadOptions) (BoundedReader, error) {
	f.gotOpts = opts
	return nil, nil
}

func p21ValidBoundedLimits() BoundedReadLimits {
	return BoundedReadLimits{
		MaxCellBytes:      1024,
		MaxRowUnits:       4096,
		MaxPageUnits:      65536,
		MaxRowsPerPage:    100,
		MaxRows:           1000,
		MaxUnits:          100000,
		MaxFilters:        8,
		MaxParameterBytes: 4096,
		MaxQueryBytes:     16384,
	}
}

func TestBoundedReadLimitsAndOptionsP21(t *testing.T) {
	t.Parallel()

	if err := p21ValidBoundedLimits().Validate(); err != nil {
		t.Fatalf("valid limits failed validation: %v", err)
	}

	zeroCases := []struct {
		name   string
		mutate func(*BoundedReadLimits)
	}{
		{"MaxCellBytes", func(l *BoundedReadLimits) { l.MaxCellBytes = 0 }},
		{"MaxRowUnits", func(l *BoundedReadLimits) { l.MaxRowUnits = 0 }},
		{"MaxPageUnits", func(l *BoundedReadLimits) { l.MaxPageUnits = 0 }},
		{"MaxRowsPerPage", func(l *BoundedReadLimits) { l.MaxRowsPerPage = 0 }},
		{"MaxRows", func(l *BoundedReadLimits) { l.MaxRows = 0 }},
		{"MaxUnits", func(l *BoundedReadLimits) { l.MaxUnits = 0 }},
		{"MaxFilters", func(l *BoundedReadLimits) { l.MaxFilters = 0 }},
		{"MaxParameterBytes", func(l *BoundedReadLimits) { l.MaxParameterBytes = 0 }},
		{"MaxQueryBytes", func(l *BoundedReadLimits) { l.MaxQueryBytes = 0 }},
	}
	for _, tc := range zeroCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := p21ValidBoundedLimits()
			tc.mutate(&l)
			err := l.Validate()
			if !errors.Is(err, ErrInvalidBoundedRead) || !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("Validate() = %v, want ErrInvalidBoundedRead naming %s", err, tc.name)
			}
		})
	}

	// Unconfined vs confined BoundedReadOptions.
	unconfined := BoundedReadOptions{Limits: p21ValidBoundedLimits()}
	if !unconfined.PolicyReadAllowed() || !unconfined.AccessEvidenceReadAllowed() {
		t.Fatal("unconfined options must allow policy and access-evidence reads")
	}
	if _, confined, err := unconfined.ExtensionConstraint(model.EntityDescriptor{Kind: "test.plain"}); err != nil || confined {
		t.Fatalf("unconfined ExtensionConstraint = (confined=%v, err=%v), want (false, nil)", confined, err)
	}

	wsID := model.NewID()
	defaultID := model.NewID()
	boundary := workspaceBoundary{id: wsID, slug: "team-a", defaultID: defaultID}
	confined := BoundedReadOptions{Limits: p21ValidBoundedLimits(), boundary: &boundary}
	if confined.PolicyReadAllowed() || confined.AccessEvidenceReadAllowed() {
		t.Fatal("confined options must deny policy and access-evidence reads")
	}
	if _, isConf, err := confined.ExtensionConstraint(model.EntityDescriptor{Kind: "test.nolineage"}); !isConf || !errors.Is(err, ErrWorkspaceLineageRequired) {
		t.Fatalf("confined ExtensionConstraint(no lineage) = (confined=%v, err=%v), want (true, ErrWorkspaceLineageRequired)", isConf, err)
	}
	descWithLineage := model.EntityDescriptor{
		Kind: "test.scoped",
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column:   "workspace_id",
			Encoding: model.WorkspaceLineageID,
			Unset:    model.WorkspaceUnsetMeansDefault,
		},
	}
	flt, isConf, err := confined.ExtensionConstraint(descWithLineage)
	if err != nil || !isConf || flt.Column != "workspace_id" || flt.Op != model.OpEq || flt.Value != wsID.String() {
		t.Fatalf("confined ExtensionConstraint(non-default) = (%+v, %v, %v)", flt, isConf, err)
	}

	// When confined to the default workspace with WorkspaceUnsetMeansDefault, OpEqOrUnset is used.
	defaultBoundary := workspaceBoundary{id: defaultID, slug: "default", defaultID: defaultID}
	defaultConfined := BoundedReadOptions{Limits: p21ValidBoundedLimits(), boundary: &defaultBoundary}
	flt, isConf, err = defaultConfined.ExtensionConstraint(descWithLineage)
	if err != nil || !isConf || flt.Op != model.OpEqOrUnset || flt.Value != defaultID.String() {
		t.Fatalf("confined ExtensionConstraint(default) = (%+v, %v, %v)", flt, isConf, err)
	}

	// workspaceBoundedReaderFactory always overwrites opts.boundary with its own boundary.
	fake := &p21FakeBoundedFactory{}
	wrapped := &workspaceBoundedReaderFactory{factory: fake, boundary: boundary}
	if _, err := wrapped.NewBoundedReader(BoundedReadOptions{Limits: p21ValidBoundedLimits()}); err != nil {
		t.Fatalf("NewBoundedReader error: %v", err)
	}
	if fake.gotOpts.boundary == nil || fake.gotOpts.boundary.id != wsID {
		t.Fatalf("wrapped factory did not install boundary: %+v", fake.gotOpts.boundary)
	}
}

func TestDistinctProjectionValidateAndBoundValuesP21(t *testing.T) {
	t.Parallel()

	// Compile-time ceiling invariants.
	if DistinctProjectionMaxAlternatives >= DistinctProjectionMaxCompoundArms {
		t.Fatalf("max alternatives %d must stay below compound arms %d", DistinctProjectionMaxAlternatives, DistinctProjectionMaxCompoundArms)
	}
	if DistinctProjectionWorstCaseBoundValues > DistinctProjectionMaxBoundValues {
		t.Fatalf("worst-case bound values %d exceed limit %d", DistinctProjectionWorstCaseBoundValues, DistinctProjectionMaxBoundValues)
	}

	// BoundValues counting with IS NULL / IS NOT NULL (0 binds), After (+1), and AnyOf arms.
	p := DistinctProjection{
		Column: "channel_id",
		Filters: []model.Filter{
			{Column: "status", Op: model.OpEq, Value: "active"},
			{Column: "revoked_at", Op: model.OpIsNull},
			{Column: "granted_at", Op: model.OpNotNull},
		},
		AnyOf: [][]model.Filter{
			{{Column: "subject_id", Op: model.OpEq, Value: "u1"}},
			{{Column: "subject_id", Op: model.OpEq, Value: "u2"}, {Column: "kind", Op: model.OpEq, Value: "user"}},
		},
		After: "ch-001",
		Limit: 25,
	}
	// common = 1 (tenant) + 1 (OpEq) + 0 (OpIsNull) + 0 (OpNotNull) + 1 (After) = 3
	// arm 0 = 3 + 1 = 4; arm 1 = 3 + 2 = 5; total = 9
	if got := p.BoundValues(); got != 9 {
		t.Fatalf("BoundValues() = %d, want 9", got)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("valid DistinctProjection failed Validate: %v", err)
	}

	// Without AnyOf: single common arm.
	pNoAny := DistinctProjection{Column: "channel_id", Limit: 10}
	if got := pNoAny.BoundValues(); got != 1 {
		t.Fatalf("BoundValues(no filters/after/anyof) = %d, want 1", got)
	}

	invalidCases := []struct {
		name string
		proj DistinctProjection
	}{
		{"empty column", DistinctProjection{Limit: 10}},
		{"limit zero", DistinctProjection{Column: "c", Limit: 0}},
		{"limit above max", DistinctProjection{Column: "c", Limit: DistinctProjectionMaxLimit + 1}},
		{"too many filters", DistinctProjection{Column: "c", Limit: 1, Filters: make([]model.Filter, DistinctProjectionMaxFilters+1)}},
		{"invalid filter op", DistinctProjection{Column: "c", Limit: 1, Filters: []model.Filter{{Column: "x", Op: model.Op("bad")}}}},
		{"empty filter column", DistinctProjection{Column: "c", Limit: 1, Filters: []model.Filter{{Column: "", Op: model.OpEq, Value: "v"}}}},
		{"too many alternatives", DistinctProjection{Column: "c", Limit: 1, AnyOf: make([][]model.Filter, DistinctProjectionMaxAlternatives+1)}},
		{"empty alternative", DistinctProjection{Column: "c", Limit: 1, AnyOf: [][]model.Filter{{}}}},
		{"too many alternative filters", DistinctProjection{Column: "c", Limit: 1, AnyOf: [][]model.Filter{make([]model.Filter, DistinctProjectionMaxAlternativeFilters+1)}}},
		{"invalid alternative filter", DistinctProjection{Column: "c", Limit: 1, AnyOf: [][]model.Filter{{{Column: "a", Op: model.Op("nope")}}}}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.proj.Validate(); !errors.Is(err, ErrInvalidProjection) {
				t.Fatalf("Validate() = %v, want ErrInvalidProjection", err)
			}
		})
	}
}

func TestHeldErrorAndLeaseFenceConflictP21(t *testing.T) {
	t.Parallel()

	// HeldError & HeldDisposition.
	holdID := model.NewID()
	targetID := model.NewID()
	tenantID := model.NewTenantID()
	heldErr := &HeldError{
		ReadPermission: "governance:hold:read",
		HoldID:         holdID,
		Tenant:         tenantID,
		Kind:           "core.agent",
		Target:         targetID,
	}
	if heldErr.Error() != ErrDispositionHeld.Error() {
		t.Errorf("HeldError.Error() = %q, want %q", heldErr.Error(), ErrDispositionHeld.Error())
	}
	if !errors.Is(heldErr, ErrDispositionHeld) {
		t.Error("HeldError must unwrap to ErrDispositionHeld")
	}
	wrapped := fmt.Errorf("delete refused: %w", heldErr)
	if got, ok := HeldDisposition(wrapped); !ok || got.HoldID != holdID {
		t.Fatalf("HeldDisposition = (%+v, %v), want holdID=%s", got, ok, holdID)
	}
	if _, ok := HeldDisposition(ErrNotFound); ok {
		t.Fatal("HeldDisposition(ErrNotFound) = true, want false")
	}

	// NewLeaseFenceAuthorizationFactRef & LockedLeasedVersionConflict.
	factID := model.NewID()
	deadline := model.NewTimestamp(time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC))
	ref, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 3, "subj-1", 7, deadline)
	if err != nil {
		t.Fatalf("NewLeaseFenceAuthorizationFactRef valid failed: %v", err)
	}
	subj, fence, dl, ok := ref.LeaseFenceWitness()
	if !ok || subj != "subj-1" || fence != 7 || dl.String() != deadline.String() {
		t.Fatalf("LeaseFenceWitness = (%q, %d, %s, %v)", subj, fence, dl.String(), ok)
	}

	// Malformed inputs are rejected.
	if _, err := NewLeaseFenceAuthorizationFactRef("badkind", factID, 1, "subj", 1, deadline); err == nil {
		t.Error("expected error for invalid kind")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", "", 1, "subj", 1, deadline); err == nil {
		t.Error("expected error for zero id")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 0, "subj", 1, deadline); err == nil {
		t.Error("expected error for version < 1")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 1, "", 1, deadline); err == nil {
		t.Error("expected error for empty subject")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 1, strings.Repeat("a", 1025), 1, deadline); err == nil {
		t.Error("expected error for subject > 1024 bytes")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 1, "subj", 0, deadline); err == nil {
		t.Error("expected error for fence < 1")
	}
	if _, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 1, "subj", 1, model.Timestamp{}); err == nil {
		t.Error("expected error for zero deadline")
	}

	// NewLockedLeasedVersionConflict with invalid ref falls back to plain ErrConflict.
	plain := NewLockedLeasedVersionConflict(AuthorizationFactRef{})
	if plain != ErrConflict {
		t.Fatalf("NewLockedLeasedVersionConflict(zero) = %v, want ErrConflict", plain)
	}

	conflictErr := NewLockedLeasedVersionConflict(ref)
	if !errors.Is(conflictErr, ErrConflict) || conflictErr.Error() != ErrConflict.Error() {
		t.Fatalf("LockedLeasedVersionConflict must wrap ErrConflict: %v", conflictErr)
	}
	var typed *LockedLeasedVersionConflict
	if !errors.As(conflictErr, &typed) {
		t.Fatalf("expected *LockedLeasedVersionConflict, got %T", conflictErr)
	}
	if !typed.Matches(ref) {
		t.Error("expected Matches(same ref) to be true")
	}
	otherRef, err := NewLeaseFenceAuthorizationFactRef("core.grant", factID, 4, "subj-1", 7, deadline)
	if err != nil {
		t.Fatalf("otherRef failed: %v", err)
	}
	if typed.Matches(otherRef) {
		t.Error("expected Matches(different version) to be false")
	}
	var nilConflict *LockedLeasedVersionConflict
	if nilConflict.Matches(ref) {
		t.Error("nil receiver Matches must be false")
	}
}
