// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

type p24BaseScope struct {
	Scope
}

type p24CapableScope struct {
	Scope
	lineageRef    AuthorizationFactRef
	lineageErr    error
	lineageKind   model.Kind
	validateErr   error
	validatedRefs []AuthorizationFactRef
	bundleErr     error
	validatedBdl  AuthoritySnapshotBundle
}

func (s *p24CapableScope) ReadLineageEpoch(_ context.Context, kind model.Kind) (AuthorizationFactRef, error) {
	s.lineageKind = kind
	return s.lineageRef, s.lineageErr
}

func (s *p24CapableScope) ValidateAuthoritySnapshot(_ context.Context, refs []AuthorizationFactRef) error {
	s.validatedRefs = append([]AuthorizationFactRef(nil), refs...)
	return s.validateErr
}

func (s *p24CapableScope) ValidateAuthoritySnapshotBundle(_ context.Context, b AuthoritySnapshotBundle) error {
	s.validatedBdl = b
	return s.bundleErr
}

type p24WrappedScope struct {
	Scope
	inner Scope
}

func (w *p24WrappedScope) authorityReadScope() Scope {
	return w.inner
}

func TestSupportedEnginesAndFencePolicyP24(t *testing.T) {
	t.Parallel()

	engines := SupportedEngines()
	if len(engines) != 2 || engines[0] != EngineSQLite || engines[1] != EnginePostgres {
		t.Fatalf("SupportedEngines() = %v, want [%q %q]", engines, EngineSQLite, EnginePostgres)
	}
	// Mutating the returned slice must not affect subsequent calls.
	engines[0] = "mutated"
	if got := SupportedEngines(); got[0] != EngineSQLite {
		t.Fatalf("SupportedEngines() returned shared backing array: got %v", got)
	}

	policies := GuardEventFencePolicies()
	if len(policies) != 3 ||
		policies[0] != GuardEventFenceVerify ||
		policies[1] != GuardEventFenceRequired ||
		policies[2] != GuardEventFenceOff {
		t.Fatalf("GuardEventFencePolicies() = %v, want [verify required off]", policies)
	}

	tests := []struct {
		name        string
		policy      GuardEventFencePolicy
		wantResolve GuardEventFencePolicy
		wantValid   bool
	}{
		{name: "empty resolves to verify", policy: "", wantResolve: GuardEventFenceVerify, wantValid: true},
		{name: "verify", policy: GuardEventFenceVerify, wantResolve: GuardEventFenceVerify, wantValid: true},
		{name: "required", policy: GuardEventFenceRequired, wantResolve: GuardEventFenceRequired, wantValid: true},
		{name: "off", policy: GuardEventFenceOff, wantResolve: GuardEventFenceOff, wantValid: true},
		{name: "unknown policy", policy: GuardEventFencePolicy("strict"), wantResolve: GuardEventFencePolicy("strict"), wantValid: false},
		{name: "uppercase rejected", policy: GuardEventFencePolicy("VERIFY"), wantResolve: GuardEventFencePolicy("VERIFY"), wantValid: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.policy.Resolve(); got != tc.wantResolve {
				t.Fatalf("Resolve() = %q, want %q", got, tc.wantResolve)
			}
			if got := tc.policy.Valid(); got != tc.wantValid {
				t.Fatalf("Valid() = %v, want %v", got, tc.wantValid)
			}
		})
	}
}

func TestReadBudgetContextP24(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		set    bool
		budget time.Duration
		wantD  time.Duration
		wantOK bool
	}{
		{name: "unset", set: false, wantD: 0, wantOK: false},
		{name: "zero budget rejected", set: true, budget: 0, wantD: 0, wantOK: false},
		{name: "negative budget rejected", set: true, budget: -2 * time.Second, wantD: -2 * time.Second, wantOK: false},
		{name: "positive budget", set: true, budget: 5 * time.Second, wantD: 5 * time.Second, wantOK: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.set {
				ctx = WithReadBudget(ctx, tc.budget)
			}
			gotD, gotOK := ReadBudget(ctx)
			if gotD != tc.wantD || gotOK != tc.wantOK {
				t.Fatalf("ReadBudget() = (%v, %v), want (%v, %v)", gotD, gotOK, tc.wantD, tc.wantOK)
			}
		})
	}

	// Overwriting a positive budget with zero disables it.
	ctx := WithReadBudget(context.Background(), 3*time.Second)
	ctx = WithReadBudget(ctx, 0)
	if _, ok := ReadBudget(ctx); ok {
		t.Fatal("ReadBudget() = ok after overwriting with 0, want false")
	}
}

func TestBootProgressContextP24(t *testing.T) {
	t.Parallel()

	// Calling ReportBootProgress without a reporter must be a safe no-op.
	ReportBootProgress(context.Background(), "prepareSchema")

	// WithBootProgress(ctx, nil) returns the same context unchanged.
	base := context.Background()
	if got := WithBootProgress(base, nil); got != base {
		t.Fatal("WithBootProgress(ctx, nil) did not return original context")
	}

	var steps []string
	ctx := WithBootProgress(base, func(step string) {
		steps = append(steps, step)
	})
	ReportBootProgress(ctx, "prepareSchema")
	ReportBootProgress(ctx, "verifyReadiness")
	if len(steps) != 2 || steps[0] != "prepareSchema" || steps[1] != "verifyReadiness" {
		t.Fatalf("recorded steps = %v, want [prepareSchema verifyReadiness]", steps)
	}
}

func TestDispositionLockKeyAndWorkspaceInitializerValidateP24(t *testing.T) {
	t.Parallel()

	tid := model.TenantID("01ARZ3NDEKTSV4RRFFQ69G5FAV")
	if got, want := DispositionLockKey(tid), "disposition:01ARZ3NDEKTSV4RRFFQ69G5FAV"; got != want {
		t.Fatalf("DispositionLockKey() = %q, want %q", got, want)
	}
	if hook := DispositionWaitTestHook(); hook != nil {
		t.Fatal("DispositionWaitTestHook() != nil in default state")
	}

	noop := func(context.Context, WorkspaceInitializationScope) error { return nil }
	tests := []struct {
		name    string
		init    WorkspaceInitializer
		wantErr bool
		wantSub string
	}{
		{
			name:    "valid dotted versioned key",
			init:    WorkspaceInitializer{Key: "sessions." + "communication_guard.v1", Initialize: noop},
			wantErr: false,
		},
		{
			name:    "valid two-segment key",
			init:    WorkspaceInitializer{Key: "core.v2", Initialize: noop},
			wantErr: false,
		},
		{
			name:    "empty key",
			init:    WorkspaceInitializer{Key: "", Initialize: noop},
			wantErr: true,
			wantSub: "dotted lower-case identifier",
		},
		{
			name:    "missing version suffix",
			init:    WorkspaceInitializer{Key: "sessions." + "communication_guard", Initialize: noop},
			wantErr: true,
			wantSub: "dotted lower-case identifier",
		},
		{
			name:    "uppercase rejected",
			init:    WorkspaceInitializer{Key: "Sessions." + "guard.v1", Initialize: noop},
			wantErr: true,
			wantSub: "dotted lower-case identifier",
		},
		{
			name:    "nil callback",
			init:    WorkspaceInitializer{Key: "sessions.guard.v1", Initialize: nil},
			wantErr: true,
			wantSub: "has no callback",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.init.Validate()
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidDescriptor) {
					t.Fatalf("Validate() err = %v, want ErrInvalidDescriptor", err)
				}
				if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("Validate() err = %q, want substring %q", err.Error(), tc.wantSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
		})
	}
}

func TestLineageAuthorityReadHelpersP24(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	kind := model.Kind("core.workspace")
	plain := &p24BaseScope{}

	if _, err := ReadLineageFact(ctx, plain, kind); !errors.Is(err, ErrLineageUnavailable) {
		t.Fatalf("ReadLineageFact(plain) err = %v, want ErrLineageUnavailable", err)
	}
	if err := ValidateReadAuthority(ctx, plain, nil); !errors.Is(err, ErrLineageUnavailable) {
		t.Fatalf("ValidateReadAuthority(plain) err = %v, want ErrLineageUnavailable", err)
	}
	if err := ValidateReadAuthorityBundle(ctx, plain, AuthoritySnapshotBundle{}); !errors.Is(err, ErrLineageUnavailable) {
		t.Fatalf("ValidateReadAuthorityBundle(plain) err = %v, want ErrLineageUnavailable", err)
	}

	wantRef := AuthorizationFactRef{Kind: kind, ID: model.ID("01ARZ3NDEKTSV4RRFFQ69G5FAV"), Version: 7}
	capable := &p24CapableScope{lineageRef: wantRef}
	wrapped := &p24WrappedScope{inner: capable}

	gotRef, err := ReadLineageFact(ctx, wrapped, kind)
	if err != nil || gotRef != wantRef || capable.lineageKind != kind {
		t.Fatalf("ReadLineageFact(wrapped) = (%+v, %v), kind=%q; want (%+v, nil)", gotRef, err, capable.lineageKind, wantRef)
	}

	refs := []AuthorizationFactRef{wantRef}
	if err := ValidateReadAuthority(ctx, wrapped, refs); err != nil {
		t.Fatalf("ValidateReadAuthority(wrapped) unexpected err: %v", err)
	}
	if len(capable.validatedRefs) != 1 || capable.validatedRefs[0] != wantRef {
		t.Fatalf("validatedRefs = %+v, want %+v", capable.validatedRefs, refs)
	}

	sentinel := errors.New("stale authority")
	capable.bundleErr = sentinel
	bundle := AuthoritySnapshotBundle{
		Facts:           refs,
		UserAuthorities: []UserAuthorityFactRef{{UserID: model.ID("01ARZ3NDEKTSV4RRFFQ69G5FAW"), Version: 3}},
	}
	if err := ValidateReadAuthorityBundle(ctx, wrapped, bundle); !errors.Is(err, sentinel) {
		t.Fatalf("ValidateReadAuthorityBundle(wrapped) err = %v, want %v", err, sentinel)
	}
	if len(capable.validatedBdl.UserAuthorities) != 1 {
		t.Fatalf("validatedBdl = %+v, want 1 user authority", capable.validatedBdl)
	}
}

func TestLeaseFenceAuthorizationFactRefAndConflictP24(t *testing.T) {
	t.Parallel()

	validKind := model.Kind("core.workspace")
	validID := model.ID("01ARZ3NDEKTSV4RRFFQ69G5FAV")
	validTS := model.NewTimestamp(time.Date(2026, time.June, 1, 12, 0, 0, 0, time.UTC))
	extremeTS := model.NewTimestamp(time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC))

	invalidCases := []struct {
		name     string
		kind     model.Kind
		id       model.ID
		version  int64
		subject  string
		fence    int64
		deadline model.Timestamp
	}{
		{name: "invalid kind", kind: "", id: validID, version: 1, subject: "sub", fence: 1, deadline: validTS},
		{name: "zero id", kind: validKind, id: "", version: 1, subject: "sub", fence: 1, deadline: validTS},
		{name: "zero version", kind: validKind, id: validID, version: 0, subject: "sub", fence: 1, deadline: validTS},
		{name: "empty subject", kind: validKind, id: validID, version: 1, subject: "", fence: 1, deadline: validTS},
		{name: "oversized subject", kind: validKind, id: validID, version: 1, subject: strings.Repeat("a", 1025), fence: 1, deadline: validTS},
		{name: "zero fence", kind: validKind, id: validID, version: 1, subject: "sub", fence: 0, deadline: validTS},
		{name: "zero deadline", kind: validKind, id: validID, version: 1, subject: "sub", fence: 1, deadline: model.Timestamp{}},
		{name: "extreme year deadline", kind: validKind, id: validID, version: 1, subject: "sub", fence: 1, deadline: extremeTS},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := NewLeaseFenceAuthorizationFactRef(tc.kind, tc.id, tc.version, tc.subject, tc.fence, tc.deadline); err == nil {
				t.Fatal("NewLeaseFenceAuthorizationFactRef() = nil error, want malformed witness error")
			}
		})
	}

	ref, err := NewLeaseFenceAuthorizationFactRef(validKind, validID, 4, "lease-subject", 9, validTS)
	if err != nil {
		t.Fatalf("NewLeaseFenceAuthorizationFactRef() unexpected error: %v", err)
	}
	sub, fence, deadline, ok := ref.LeaseFenceWitness()
	if !ok || sub != "lease-subject" || fence != 9 || deadline != validTS {
		t.Fatalf("LeaseFenceWitness() = (%q, %d, %q, %v), want (lease-subject, 9, %q, true)", sub, fence, deadline, ok, validTS)
	}

	// Plain ref without witness reports ok=false and degrades conflict to ErrConflict.
	plainRef := AuthorizationFactRef{Kind: validKind, ID: validID, Version: 4}
	if _, _, _, ok := plainRef.LeaseFenceWitness(); ok {
		t.Fatal("plainRef.LeaseFenceWitness() ok = true, want false")
	}
	if err := NewLockedLeasedVersionConflict(plainRef); err != ErrConflict {
		t.Fatalf("NewLockedLeasedVersionConflict(plain) = %v, want ErrConflict", err)
	}

	conflictErr := NewLockedLeasedVersionConflict(ref)
	if !errors.Is(conflictErr, ErrConflict) {
		t.Fatalf("errors.Is(conflictErr, ErrConflict) = false")
	}
	var typed *LockedLeasedVersionConflict
	if !errors.As(conflictErr, &typed) {
		t.Fatalf("errors.As(conflictErr, *LockedLeasedVersionConflict) = false")
	}
	if typed.Error() != ErrConflict.Error() {
		t.Fatalf("Error() = %q, want %q", typed.Error(), ErrConflict.Error())
	}
	if !typed.Matches(ref) {
		t.Fatal("Matches(same ref) = false, want true")
	}
	if typed.Matches(plainRef) {
		t.Fatal("Matches(plain ref) = true, want false")
	}
	otherRef, err := NewLeaseFenceAuthorizationFactRef(validKind, validID, 5, "lease-subject", 9, validTS)
	if err != nil {
		t.Fatalf("NewLeaseFenceAuthorizationFactRef(other) unexpected error: %v", err)
	}
	if typed.Matches(otherRef) {
		t.Fatal("Matches(different version) = true, want false")
	}
	var nilConflict *LockedLeasedVersionConflict
	if nilConflict.Matches(ref) {
		t.Fatal("(*LockedLeasedVersionConflict)(nil).Matches() = true, want false")
	}
}
