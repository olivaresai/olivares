// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func edgeValidBoundedLimits() BoundedReadLimits {
	return BoundedReadLimits{
		MaxCellBytes:      4096,
		MaxRowUnits:       8192,
		MaxPageUnits:      65536,
		MaxRowsPerPage:    100,
		MaxRows:           1000,
		MaxUnits:          1 << 20,
		MaxFilters:        16,
		MaxParameterBytes: 16384,
		MaxQueryBytes:     32768,
	}
}

type edgeBoundedFactory struct {
	gotOpts BoundedReadOptions
}

func (f *edgeBoundedFactory) NewBoundedReader(opts BoundedReadOptions) (BoundedReader, error) {
	f.gotOpts = opts
	return nil, nil
}

type edgeLineageScope struct {
	Scope
	lineageFact AuthorizationFactRef
	gotRelation model.Kind
	gotFacts    []AuthorizationFactRef
	gotBundle   AuthoritySnapshotBundle
}

func (s *edgeLineageScope) ReadLineageEpoch(_ context.Context, rel model.Kind) (AuthorizationFactRef, error) {
	s.gotRelation = rel
	return s.lineageFact, nil
}

func (s *edgeLineageScope) ValidateAuthoritySnapshot(_ context.Context, facts []AuthorizationFactRef) error {
	s.gotFacts = facts
	return nil
}

func (s *edgeLineageScope) ValidateAuthoritySnapshotBundle(_ context.Context, bundle AuthoritySnapshotBundle) error {
	s.gotBundle = bundle
	return nil
}

type edgePlainScope struct {
	Scope
	tenant model.TenantID
	repos  map[model.Kind]GenericRepo
}

func (s *edgePlainScope) Tenant() model.TenantID { return s.tenant }

func (s *edgePlainScope) Ext(kind model.Kind) (GenericRepo, error) {
	r, ok := s.repos[kind]
	if !ok {
		return nil, ErrUnknownEntity
	}
	return r, nil
}

type edgeWrappedAuthorityScope struct {
	Scope
	raw Scope
}

func (s edgeWrappedAuthorityScope) authorityReadScope() Scope { return s.raw }

func (s edgeWrappedAuthorityScope) inheritedReadScope() Scope { return s.raw }

type edgeGenericRepo struct {
	desc        model.EntityDescriptor
	rows        map[model.ID]model.Record
	lastListQ   model.Query
	lastCreated model.Record
	listResult  []model.Record
}

func (r *edgeGenericRepo) Descriptor() model.EntityDescriptor { return r.desc }

func (r *edgeGenericRepo) Get(_ context.Context, id model.ID) (model.Record, error) {
	rec, ok := r.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	return rec, nil
}

func (r *edgeGenericRepo) List(_ context.Context, q model.Query) ([]model.Record, model.Page, error) {
	r.lastListQ = q
	return r.listResult, model.Page{}, nil
}

func (r *edgeGenericRepo) Create(_ context.Context, rec model.Record) (model.Record, error) {
	r.lastCreated = rec
	return rec, nil
}

func (r *edgeGenericRepo) CreateWithID(_ context.Context, _ model.ID, rec model.Record) (model.Record, error) {
	r.lastCreated = rec
	return rec, nil
}

func (r *edgeGenericRepo) Update(_ context.Context, rec model.Record) (model.Record, error) {
	return rec, nil
}

func (r *edgeGenericRepo) Delete(_ context.Context, _ model.ID) error { return nil }

type edgeUserGroupRepo struct {
	Repository[model.UserGroup]
	lastQ model.Query
	rows  []model.UserGroup
	page  model.Page
}

func (r *edgeUserGroupRepo) List(_ context.Context, q model.Query) ([]model.UserGroup, model.Page, error) {
	r.lastQ = q
	return r.rows, r.page, nil
}

type edgeAuthScope struct {
	AuthScope
	groups *edgeUserGroupRepo
}

func (s *edgeAuthScope) Groups() Repository[model.UserGroup] { return s.groups }

func TestBoundedReadLimitsValidateAndOptions(t *testing.T) {
	t.Run("Validate rejects every zero dimension individually", func(t *testing.T) {
		valid := edgeValidBoundedLimits()
		if err := valid.Validate(); err != nil {
			t.Fatalf("valid limits rejected: %v", err)
		}

		cases := []struct {
			name   string
			mutate func(*BoundedReadLimits)
		}{
			{name: "MaxCellBytes", mutate: func(l *BoundedReadLimits) { l.MaxCellBytes = 0 }},
			{name: "MaxRowUnits", mutate: func(l *BoundedReadLimits) { l.MaxRowUnits = 0 }},
			{name: "MaxPageUnits", mutate: func(l *BoundedReadLimits) { l.MaxPageUnits = 0 }},
			{name: "MaxRowsPerPage", mutate: func(l *BoundedReadLimits) { l.MaxRowsPerPage = 0 }},
			{name: "MaxRows", mutate: func(l *BoundedReadLimits) { l.MaxRows = 0 }},
			{name: "MaxUnits", mutate: func(l *BoundedReadLimits) { l.MaxUnits = 0 }},
			{name: "MaxFilters", mutate: func(l *BoundedReadLimits) { l.MaxFilters = 0 }},
			{name: "MaxParameterBytes", mutate: func(l *BoundedReadLimits) { l.MaxParameterBytes = 0 }},
			{name: "MaxQueryBytes", mutate: func(l *BoundedReadLimits) { l.MaxQueryBytes = 0 }},
		}

		for _, tc := range cases {
			t.Run("zero "+tc.name, func(t *testing.T) {
				l := valid
				tc.mutate(&l)
				err := l.Validate()
				if !errors.Is(err, ErrInvalidBoundedRead) || !strings.Contains(err.Error(), tc.name) {
					t.Fatalf("Validate() = %v, want ErrInvalidBoundedRead naming %q", err, tc.name)
				}
			})
		}
	})

	t.Run("BoundedReadOptions confinement and factory override", func(t *testing.T) {
		defWS := model.NewID()
		otherWS := model.NewID()

		unconfined := BoundedReadOptions{Limits: edgeValidBoundedLimits()}
		if !unconfined.PolicyReadAllowed() || !unconfined.AccessEvidenceReadAllowed() {
			t.Fatal("unconfined BoundedReadOptions should allow policy and access-evidence reads")
		}
		if _, conf, err := unconfined.ExtensionConstraint(model.EntityDescriptor{Kind: "mod.item"}); err != nil || conf {
			t.Fatalf("unconfined ExtensionConstraint = (conf=%v, err=%v), want (false, nil)", conf, err)
		}

		bDef := workspaceBoundary{id: defWS, slug: "default", defaultID: defWS}
		confined := BoundedReadOptions{Limits: edgeValidBoundedLimits(), boundary: &bDef}
		if confined.PolicyReadAllowed() || confined.AccessEvidenceReadAllowed() {
			t.Fatal("confined BoundedReadOptions must deny policy and access-evidence reads")
		}
		if _, conf, err := confined.ExtensionConstraint(model.EntityDescriptor{Kind: "mod.unscoped"}); !conf || !errors.Is(err, ErrWorkspaceLineageRequired) {
			t.Fatalf("unscoped descriptor ExtensionConstraint = (conf=%v, err=%v), want (true, ErrWorkspaceLineageRequired)", conf, err)
		}

		desc := model.EntityDescriptor{
			Kind: "mod.scoped",
			WorkspaceLineage: model.WorkspaceLineageSpec{
				Column:   "workspace_id",
				Encoding: model.WorkspaceLineageID,
				Unset:    model.WorkspaceUnsetMeansDefault,
			},
		}
		filter, conf, err := confined.ExtensionConstraint(desc)
		if err != nil || !conf || filter.Column != "workspace_id" || filter.Op != model.OpEqOrUnset || filter.Value != defWS.String() {
			t.Fatalf("default confined ExtensionConstraint = (%+v, %v, %v)", filter, conf, err)
		}

		// workspaceBoundedReaderFactory must overwrite any caller-supplied boundary.
		rawFactory := &edgeBoundedFactory{}
		bOther := workspaceBoundary{id: otherWS, slug: "eng", defaultID: defWS}
		wrapped := &workspaceBoundedReaderFactory{factory: rawFactory, boundary: bOther}
		if _, err := wrapped.NewBoundedReader(confined); err != nil {
			t.Fatalf("NewBoundedReader: %v", err)
		}
		if rawFactory.gotOpts.boundary == nil || rawFactory.gotOpts.boundary.id != otherWS {
			t.Fatalf("factory did not enforce its own boundary: got %+v, want id=%s", rawFactory.gotOpts.boundary, otherWS)
		}
	})
}

func TestWorkspaceBoundaryOwnsFilterAndForceQuery(t *testing.T) {
	defWS := model.NewID()
	engWS := model.NewID()
	otherWS := model.NewID()

	bDefault := workspaceBoundary{id: defWS, slug: "default", defaultID: defWS}
	bEng := workspaceBoundary{id: engWS, slug: "eng", defaultID: defWS}

	if !bDefault.isDefault() || bEng.isDefault() {
		t.Fatal("isDefault returned unexpected value")
	}
	if bDefault.effectiveID("") != defWS || bEng.effectiveID("") != defWS || bEng.effectiveID(engWS) != engWS {
		t.Fatal("effectiveID resolution mismatch")
	}

	t.Run("filterFor table", func(t *testing.T) {
		cases := []struct {
			name    string
			b       workspaceBoundary
			spec    model.WorkspaceLineageSpec
			wantOp  model.Op
			wantVal string
		}{
			{
				name:    "default boundary with unset-means-default ID encoding uses OpEqOrUnset",
				b:       bDefault,
				spec:    model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault},
				wantOp:  model.OpEqOrUnset,
				wantVal: defWS.String(),
			},
			{
				name:    "non-default boundary with unset-means-default ID encoding uses OpEq",
				b:       bEng,
				spec:    model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault},
				wantOp:  model.OpEq,
				wantVal: engWS.String(),
			},
			{
				name:    "default boundary with unset-hidden slug encoding uses OpEq",
				b:       bDefault,
				spec:    model.WorkspaceLineageSpec{Column: "workspace_slug", Encoding: model.WorkspaceLineageSlug, Unset: model.WorkspaceUnsetHidden},
				wantOp:  model.OpEq,
				wantVal: "default",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := tc.b.filterFor(tc.spec)
				if got.Column != tc.spec.Column || got.Op != tc.wantOp || got.Value != tc.wantVal {
					t.Fatalf("filterFor() = %+v, want col=%q op=%q val=%q", got, tc.spec.Column, tc.wantOp, tc.wantVal)
				}
			})
		}
	})

	t.Run("owns table", func(t *testing.T) {
		idDefaultSpec := model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault}
		idHiddenSpec := model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden}
		slugSpec := model.WorkspaceLineageSpec{Column: "workspace_slug", Encoding: model.WorkspaceLineageSlug, Unset: model.WorkspaceUnsetHidden}
		badEncSpec := model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageEncoding("bogus"), Unset: model.WorkspaceUnsetHidden}

		cases := []struct {
			name       string
			b          workspaceBoundary
			spec       model.WorkspaceLineageSpec
			raw        string
			wantInside bool
			wantOK     bool
		}{
			{name: "empty value on default with unset-means-default is inside", b: bDefault, spec: idDefaultSpec, raw: "", wantInside: true, wantOK: true},
			{name: "empty value on non-default with unset-means-default is outside", b: bEng, spec: idDefaultSpec, raw: "", wantInside: false, wantOK: true},
			{name: "empty value on default with unset-hidden is outside", b: bDefault, spec: idHiddenSpec, raw: "", wantInside: false, wantOK: true},
			{name: "matching ID is inside", b: bEng, spec: idHiddenSpec, raw: engWS.String(), wantInside: true, wantOK: true},
			{name: "foreign ID is outside", b: bEng, spec: idHiddenSpec, raw: otherWS.String(), wantInside: false, wantOK: true},
			{name: "malformed UUID fails ok=false", b: bEng, spec: idHiddenSpec, raw: "not-a-uuid", wantInside: false, wantOK: false},
			{name: "nil UUID fails ok=false", b: bEng, spec: idHiddenSpec, raw: "00000000-0000-0000-0000-000000000000", wantInside: false, wantOK: false},
			{name: "matching slug is inside", b: bEng, spec: slugSpec, raw: "eng", wantInside: true, wantOK: true},
			{name: "foreign slug is outside", b: bEng, spec: slugSpec, raw: "default", wantInside: false, wantOK: true},
			{name: "unknown encoding fails ok=false", b: bEng, spec: badEncSpec, raw: "eng", wantInside: false, wantOK: false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				inside, ok := tc.b.owns(tc.spec, tc.raw)
				if inside != tc.wantInside || ok != tc.wantOK {
					t.Fatalf("owns(%q) = (inside=%v, ok=%v), want (%v, %v)", tc.raw, inside, ok, tc.wantInside, tc.wantOK)
				}
			})
		}
	})

	t.Run("forceQuery replaces all caller filters on lineage column without mutating input", func(t *testing.T) {
		orig := model.Query{
			Filters: []model.Filter{
				{Column: "workspace_id", Op: model.OpEq, Value: otherWS.String()},
				{Column: "status", Op: model.OpEq, Value: "active"},
				{Column: "workspace_id", Op: model.OpNe, Value: "x"},
			},
			Sort:   []model.Sort{{Column: "created_at", Desc: true}},
			Limit:  50,
			Cursor: "cur-1",
		}
		forced := forceQuery(orig, model.Filter{Column: "workspace_id", Op: model.OpEq, Value: engWS.String()})
		if len(orig.Filters) != 3 {
			t.Fatalf("forceQuery mutated caller filter slice: len=%d", len(orig.Filters))
		}
		if len(forced.Filters) != 2 {
			t.Fatalf("forced Filters = %+v, want 2 filters", forced.Filters)
		}
		if forced.Filters[0].Column != "status" || forced.Filters[1].Column != "workspace_id" || forced.Filters[1].Value != engWS.String() {
			t.Fatalf("forced Filters = %+v", forced.Filters)
		}
		if forced.Limit != 50 || forced.Cursor != "cur-1" || len(forced.Sort) != 1 {
			t.Fatalf("forceQuery altered non-filter query fields: %+v", forced)
		}
	})
}

func TestAuthorizationEpochValidation(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()

	validFact := AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: 5}
	nextFact := AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: 6}

	if err := validateAuthorizationEpochFact(t1, validFact); err != nil {
		t.Fatalf("valid epoch fact rejected: %v", err)
	}

	factCases := []struct {
		name string
		fact AuthorizationFactRef
	}{
		{name: "wrong kind", fact: AuthorizationFactRef{Kind: "core.agent", ID: model.ID(t1), Version: 1}},
		{name: "other tenant id", fact: AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t2), Version: 1}},
		{name: "zero version", fact: AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: 0}},
		{name: "negative version", fact: AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: -3}},
	}
	for _, tc := range factCases {
		t.Run("fact "+tc.name, func(t *testing.T) {
			if err := validateAuthorizationEpochFact(t1, tc.fact); !errors.Is(err, ErrAuthorizationEpochUnavailable) {
				t.Fatalf("validateAuthorizationEpochFact() = %v, want ErrAuthorizationEpochUnavailable", err)
			}
		})
	}

	if err := validateAuthorizationEpochAdvance(t1, validFact, nextFact); err != nil {
		t.Fatalf("valid epoch advance rejected: %v", err)
	}

	advanceCases := []struct {
		name     string
		expected AuthorizationFactRef
		next     AuthorizationFactRef
	}{
		{
			name:     "exhausted MaxInt64 generation",
			expected: AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: math.MaxInt64},
			next:     AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: 1},
		},
		{
			name:     "skipped generation",
			expected: validFact,
			next:     AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t1), Version: 7},
		},
		{
			name:     "unchanged generation",
			expected: validFact,
			next:     validFact,
		},
		{
			name:     "cross-tenant next",
			expected: validFact,
			next:     AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(t2), Version: 6},
		},
	}
	for _, tc := range advanceCases {
		t.Run("advance "+tc.name, func(t *testing.T) {
			if err := validateAuthorizationEpochAdvance(t1, tc.expected, tc.next); !errors.Is(err, ErrAuthorizationEpochUnavailable) {
				t.Fatalf("validateAuthorizationEpochAdvance() = %v, want ErrAuthorizationEpochUnavailable", err)
			}
		})
	}

	alreadyWrapped := authorizationEpochUnavailable("inner", nil)
	if got := authorizationEpochUnavailable("outer", alreadyWrapped); got != alreadyWrapped {
		t.Fatalf("authorizationEpochUnavailable double-wrapped existing sentinel: %v", got)
	}
}

func TestLeaseFenceAuthorizationFactRefAndConflict(t *testing.T) {
	id := model.NewID()
	deadline := model.NewTimestamp(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	deadline2 := model.NewTimestamp(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))

	cases := []struct {
		name     string
		kind     model.Kind
		id       model.ID
		version  int64
		subject  string
		fence    int64
		deadline model.Timestamp
		wantOK   bool
	}{
		{name: "valid reference", kind: "sessions.claim", id: id, version: 2, subject: "sid-1", fence: 3, deadline: deadline, wantOK: true},
		{name: "subject at 1024-byte limit", kind: "sessions.claim", id: id, version: 1, subject: strings.Repeat("s", 1024), fence: 1, deadline: deadline, wantOK: true},
		{name: "subject exceeding 1024 bytes", kind: "sessions.claim", id: id, version: 1, subject: strings.Repeat("s", 1025), fence: 1, deadline: deadline, wantOK: false},
		{name: "invalid kind", kind: "BadKind", id: id, version: 1, subject: "sid-1", fence: 1, deadline: deadline, wantOK: false},
		{name: "zero id", kind: "sessions.claim", id: "", version: 1, subject: "sid-1", fence: 1, deadline: deadline, wantOK: false},
		{name: "zero version", kind: "sessions.claim", id: id, version: 0, subject: "sid-1", fence: 1, deadline: deadline, wantOK: false},
		{name: "empty subject", kind: "sessions.claim", id: id, version: 1, subject: "", fence: 1, deadline: deadline, wantOK: false},
		{name: "zero fence", kind: "sessions.claim", id: id, version: 1, subject: "sid-1", fence: 0, deadline: deadline, wantOK: false},
		{name: "zero deadline", kind: "sessions.claim", id: id, version: 1, subject: "sid-1", fence: 1, deadline: model.Timestamp{}, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := NewLeaseFenceAuthorizationFactRef(tc.kind, tc.id, tc.version, tc.subject, tc.fence, tc.deadline)
			if !tc.wantOK {
				if err == nil {
					t.Fatalf("NewLeaseFenceAuthorizationFactRef(%s) succeeded, want error", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewLeaseFenceAuthorizationFactRef(%s) err = %v", tc.name, err)
			}
			subj, fence, dl, ok := ref.LeaseFenceWitness()
			if !ok || subj != tc.subject || fence != tc.fence || dl.String() != tc.deadline.String() {
				t.Fatalf("LeaseFenceWitness() = (%q, %d, %q, %v)", subj, fence, dl.String(), ok)
			}
		})
	}

	t.Run("LockedLeasedVersionConflict matching and invalid fallback", func(t *testing.T) {
		// Unleased / malformed ref falls back to plain ErrConflict.
		plainErr := NewLockedLeasedVersionConflict(AuthorizationFactRef{Kind: "sessions.claim", ID: id, Version: 1})
		if !errors.Is(plainErr, ErrConflict) {
			t.Fatalf("plainErr = %v, want ErrConflict", plainErr)
		}
		var conflict *LockedLeasedVersionConflict
		if errors.As(plainErr, &conflict) {
			t.Fatal("malformed ref must not produce *LockedLeasedVersionConflict")
		}

		ref, err := NewLeaseFenceAuthorizationFactRef("sessions.claim", id, 2, "sid-1", 3, deadline)
		if err != nil {
			t.Fatal(err)
		}
		wrappedErr := NewLockedLeasedVersionConflict(ref)
		if !errors.Is(wrappedErr, ErrConflict) || wrappedErr.Error() != ErrConflict.Error() {
			t.Fatalf("wrappedErr = %v, want ErrConflict semantics", wrappedErr)
		}
		if !errors.As(wrappedErr, &conflict) {
			t.Fatalf("expected *LockedLeasedVersionConflict, got %T", wrappedErr)
		}
		if !conflict.Matches(ref) {
			t.Fatal("conflict should match identical ref")
		}

		var nilConflict *LockedLeasedVersionConflict
		if nilConflict.Matches(ref) {
			t.Fatal("nil conflict must never match")
		}
		otherDeadlineRef, _ := NewLeaseFenceAuthorizationFactRef("sessions.claim", id, 2, "sid-1", 3, deadline2)
		otherFenceRef, _ := NewLeaseFenceAuthorizationFactRef("sessions.claim", id, 2, "sid-1", 4, deadline)
		otherVersionRef, _ := NewLeaseFenceAuthorizationFactRef("sessions.claim", id, 3, "sid-1", 3, deadline)
		for _, diff := range []AuthorizationFactRef{otherDeadlineRef, otherFenceRef, otherVersionRef, {}} {
			if conflict.Matches(diff) {
				t.Fatalf("conflict wrongly matched differing ref %+v", diff)
			}
		}
	})
}

func TestGuardEventFencePolicyHeldErrorAndReadBudget(t *testing.T) {
	t.Run("GuardEventFencePolicy Resolve and Valid", func(t *testing.T) {
		cases := []struct {
			policy      GuardEventFencePolicy
			wantResolve GuardEventFencePolicy
			wantValid   bool
		}{
			{policy: "", wantResolve: GuardEventFenceVerify, wantValid: true},
			{policy: GuardEventFenceVerify, wantResolve: GuardEventFenceVerify, wantValid: true},
			{policy: GuardEventFenceRequired, wantResolve: GuardEventFenceRequired, wantValid: true},
			{policy: GuardEventFenceOff, wantResolve: GuardEventFenceOff, wantValid: true},
			{policy: GuardEventFencePolicy("requried"), wantResolve: GuardEventFencePolicy("requried"), wantValid: false}, //nolint:misspell // intentional typo testing invalid policy
		}
		for _, tc := range cases {
			if got := tc.policy.Resolve(); got != tc.wantResolve {
				t.Fatalf("policy(%q).Resolve() = %q, want %q", tc.policy, got, tc.wantResolve)
			}
			if got := tc.policy.Valid(); got != tc.wantValid {
				t.Fatalf("policy(%q).Valid() = %v, want %v", tc.policy, got, tc.wantValid)
			}
		}
		engines := SupportedEngines()
		if len(engines) != 2 || engines[0] != EngineSQLite || engines[1] != EnginePostgres {
			t.Fatalf("SupportedEngines() = %v, want [sqlite postgres]", engines)
		}
	})

	t.Run("HeldError hides internal identifiers from public Error text", func(t *testing.T) {
		holdID := model.NewID()
		targetID := model.NewID()
		held := &HeldError{
			ReadPermission: "governance:hold:read",
			HoldID:         holdID,
			Tenant:         model.NewTenantID(),
			Kind:           "core.agent",
			Target:         targetID,
		}
		if held.Error() != ErrDispositionHeld.Error() {
			t.Fatalf("HeldError.Error() = %q, want %q", held.Error(), ErrDispositionHeld.Error())
		}
		if strings.Contains(held.Error(), holdID.String()) || strings.Contains(held.Error(), targetID.String()) {
			t.Fatal("HeldError.Error() leaked internal IDs")
		}
		wrapped := fmt.Errorf("delete failed: %w", held)
		if !errors.Is(wrapped, ErrDispositionHeld) {
			t.Fatal("errors.Is(wrapped HeldError, ErrDispositionHeld) = false")
		}
		got, ok := HeldDisposition(wrapped)
		if !ok || got.HoldID != holdID || got.Target != targetID {
			t.Fatalf("HeldDisposition(wrapped) = (%+v, %v)", got, ok)
		}
		if _, ok := HeldDisposition(errors.New("unrelated")); ok {
			t.Fatal("HeldDisposition matched unrelated error")
		}
	})

	t.Run("WithReadBudget and ReadBudget", func(t *testing.T) {
		base := context.Background()
		if d, ok := ReadBudget(base); ok || d != 0 {
			t.Fatalf("unset ReadBudget = (%v, %v), want (0, false)", d, ok)
		}
		if d, ok := ReadBudget(WithReadBudget(base, 0)); ok || d != 0 {
			t.Fatalf("zero ReadBudget = (%v, %v), want (0, false)", d, ok)
		}
		if d, ok := ReadBudget(WithReadBudget(base, -time.Second)); ok {
			t.Fatalf("negative ReadBudget = (%v, %v), want ok=false", d, ok)
		}
		if d, ok := ReadBudget(WithReadBudget(base, 3*time.Second)); !ok || d != 3*time.Second {
			t.Fatalf("positive ReadBudget = (%v, %v), want (3s, true)", d, ok)
		}
	})
}

func TestLineageHelpersInheritedExtensionAndUserGroupsGuards(t *testing.T) {
	ctx := context.Background()
	tenant := model.NewTenantID()

	t.Run("ReadLineageFact and ValidateReadAuthority unwrap confined wrapper or fail closed", func(t *testing.T) {
		plain := &edgePlainScope{tenant: tenant}
		if _, err := ReadLineageFact(ctx, plain, "core.agent"); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("ReadLineageFact(plain) = %v, want ErrLineageUnavailable", err)
		}
		if err := ValidateReadAuthority(ctx, plain, nil); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("ValidateReadAuthority(plain) = %v, want ErrLineageUnavailable", err)
		}
		if err := ValidateReadAuthorityBundle(ctx, plain, AuthoritySnapshotBundle{}); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("ValidateReadAuthorityBundle(plain) = %v, want ErrLineageUnavailable", err)
		}

		wantFact := AuthorizationFactRef{Kind: "core.agent", ID: model.NewID(), Version: 4}
		raw := &edgeLineageScope{lineageFact: wantFact}
		wrapped := edgeWrappedAuthorityScope{Scope: plain, raw: raw}

		gotFact, err := ReadLineageFact(ctx, wrapped, "core.agent")
		if err != nil || gotFact != wantFact || raw.gotRelation != "core.agent" {
			t.Fatalf("ReadLineageFact(wrapped) = (%+v, %v)", gotFact, err)
		}
		facts := []AuthorizationFactRef{wantFact}
		if err := ValidateReadAuthority(ctx, wrapped, facts); err != nil || len(raw.gotFacts) != 1 {
			t.Fatalf("ValidateReadAuthority(wrapped) = %v", err)
		}
		bundle := AuthoritySnapshotBundle{Facts: facts}
		if err := ValidateReadAuthorityBundle(ctx, wrapped, bundle); err != nil || len(raw.gotBundle.Facts) != 1 {
			t.Fatalf("ValidateReadAuthorityBundle(wrapped) = %v", err)
		}
	})

	t.Run("ListInheritedExtension and AppendInheritedExtension enforce relation and parent binding", func(t *testing.T) {
		parentID := model.NewID()
		wsID := model.NewID()

		parentDesc := model.EntityDescriptor{
			Kind: "mod.parent",
			Fields: []model.FieldSpec{
				{Name: "parent_key", Kind: model.KindText},
				{Name: "workspace_id", Kind: model.KindUUID},
			},
			Indexes: []model.IndexSpec{
				{Name: "uniq_parent_key", Columns: []string{model.ColTenantID, "parent_key"}, Unique: true},
			},
			WorkspaceLineage: model.WorkspaceLineageSpec{
				Column:   "workspace_id",
				Encoding: model.WorkspaceLineageID,
				Unset:    model.WorkspaceUnsetHidden,
			},
		}
		childReadOnlyDesc := model.EntityDescriptor{
			Kind:       "mod.child_ro",
			AppendOnly: true,
			Fields:     []model.FieldSpec{{Name: "parent_key", Kind: model.KindText}},
			WorkspaceInheritedRead: model.WorkspaceInheritedReadSpec{
				ParentKind:   "mod.parent",
				ParentColumn: "parent_key",
				Column:       "parent_key",
			},
		}
		childAppendDesc := childReadOnlyDesc
		childAppendDesc.Kind = "mod.child_rw"
		childAppendDesc.WorkspaceInheritedAppend = true

		undeclaredChildDesc := model.EntityDescriptor{
			Kind:       "mod.no_inherit",
			AppendOnly: true,
		}

		parentRepo := &edgeGenericRepo{
			desc: parentDesc,
			rows: map[model.ID]model.Record{
				parentID: {
					model.ColID:       parentID.String(),
					model.ColTenantID: tenant.String(),
					"parent_key":      "pk-1",
					"workspace_id":    wsID.String(),
				},
			},
		}
		childRORepo := &edgeGenericRepo{
			desc:       childReadOnlyDesc,
			listResult: []model.Record{{"parent_key": "pk-1", "msg": "ok"}},
		}
		childRWRepo := &edgeGenericRepo{desc: childAppendDesc}
		undeclaredRepo := &edgeGenericRepo{desc: undeclaredChildDesc}

		rawScope := &edgePlainScope{
			tenant: tenant,
			repos: map[model.Kind]GenericRepo{
				"mod.parent":     parentRepo,
				"mod.child_ro":   childRORepo,
				"mod.child_rw":   childRWRepo,
				"mod.no_inherit": undeclaredRepo,
			},
		}

		// Nil scope and malformed parentID guards.
		if _, _, err := ListInheritedExtension(ctx, nil, "mod.child_ro", parentID, model.Query{}); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("ListInheritedExtension(nil) = %v, want ErrLineageUnavailable", err)
		}
		if _, err := AppendInheritedExtension(ctx, nil, "mod.child_rw", parentID, model.Record{}); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("AppendInheritedExtension(nil) = %v, want ErrLineageUnavailable", err)
		}
		if _, _, err := ListInheritedExtension(ctx, rawScope, "mod.child_ro", "not-a-uuid", model.Query{}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ListInheritedExtension(bad id) = %v, want ErrNotFound", err)
		}
		if _, err := AppendInheritedExtension(ctx, rawScope, "mod.child_rw", "not-a-uuid", model.Record{}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("AppendInheritedExtension(bad id) = %v, want ErrNotFound", err)
		}

		// Undeclared child is denied.
		if _, _, err := ListInheritedExtension(ctx, rawScope, "mod.no_inherit", parentID, model.Query{}); !errors.Is(err, ErrWorkspaceLineageRequired) {
			t.Fatalf("ListInheritedExtension(undeclared) = %v, want ErrWorkspaceLineageRequired", err)
		}
		// Read-only inherited child refuses AppendInheritedExtension.
		if _, err := AppendInheritedExtension(ctx, rawScope, "mod.child_ro", parentID, model.Record{}); !errors.Is(err, ErrWorkspaceConfinement) {
			t.Fatalf("AppendInheritedExtension(read-only child) = %v, want ErrWorkspaceConfinement", err)
		}

		// Happy-path ListInheritedExtension forces stored parent_key over caller's spoofed filter.
		rows, _, err := ListInheritedExtension(ctx, rawScope, "mod.child_ro", parentID, model.Query{
			Filters: []model.Filter{{Column: "parent_key", Op: model.OpEq, Value: "spoofed"}},
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("ListInheritedExtension(valid) = (%d rows, %v)", len(rows), err)
		}
		if len(childRORepo.lastListQ.Filters) != 1 || childRORepo.lastListQ.Filters[0].Value != "pk-1" {
			t.Fatalf("ListInheritedExtension forced filters = %+v, want parent_key=pk-1", childRORepo.lastListQ.Filters)
		}

		// AppendInheritedExtension refuses mismatched parent key and stamps stored key when omitted.
		if _, err := AppendInheritedExtension(ctx, rawScope, "mod.child_rw", parentID, model.Record{"parent_key": "other-parent"}); !errors.Is(err, ErrLineageUnavailable) {
			t.Fatalf("AppendInheritedExtension(foreign parent_key) = %v, want ErrLineageUnavailable", err)
		}
		created, err := AppendInheritedExtension(ctx, rawScope, "mod.child_rw", parentID, model.Record{"body": "hello"})
		if err != nil || created.String("parent_key") != "pk-1" || childRWRepo.lastCreated.String("parent_key") != "pk-1" {
			t.Fatalf("AppendInheritedExtension(valid) = (%+v, %v), want parent_key=pk-1", created, err)
		}
	})

	t.Run("ReadWorkspaceUserGroups refuses zero workspace and builds exact filters", func(t *testing.T) {
		if _, err := ReadWorkspaceUserGroups(ctx, nil, tenant, ""); !errors.Is(err, ErrWorkspaceConfinement) {
			t.Fatalf("ReadWorkspaceUserGroups(zero ws) = %v, want ErrWorkspaceConfinement", err)
		}
		wsID := model.NewID()
		grpRepo := &edgeUserGroupRepo{
			rows: []model.UserGroup{{}, {}},
			page: model.Page{HasMore: true},
		}
		as := &edgeAuthScope{groups: grpRepo}
		got, err := ReadWorkspaceUserGroups(ctx, as, tenant, wsID)
		if err != nil || got.Count != 2 || !got.Capped {
			t.Fatalf("ReadWorkspaceUserGroups = (%+v, %v), want Count=2 Capped=true", got, err)
		}
		if grpRepo.lastQ.Limit != contentsLimit || len(grpRepo.lastQ.Filters) != 2 ||
			grpRepo.lastQ.Filters[0].Column != "target_tenant_id" || grpRepo.lastQ.Filters[0].Value != tenant.String() ||
			grpRepo.lastQ.Filters[1].Column != "workspace_id" || grpRepo.lastQ.Filters[1].Value != wsID.String() {
			t.Fatalf("ReadWorkspaceUserGroups query = %+v", grpRepo.lastQ)
		}
	})
}
