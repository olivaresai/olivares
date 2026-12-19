// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type covReplayStubScope struct {
	store.Scope
}

type covReplayWorkIdentity struct {
	calls int
	fn    func(ctx context.Context, tenant model.TenantID, workspace model.ID, kind, ref string) (Participant, error)
}

func (r *covReplayWorkIdentity) ResolveParticipant(
	ctx context.Context, tenant model.TenantID, workspace model.ID, kind, ref string,
) (Participant, error) {
	r.calls++
	if r.fn == nil {
		return Participant{}, nil
	}
	return r.fn(ctx, tenant, workspace, kind, ref)
}

func (r *covReplayWorkIdentity) SessionActsForAgent(
	context.Context, model.TenantID, string, string,
) (bool, error) {
	return false, nil
}

func TestChannelReplayCoverageProtocolReplayKindValid(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		kind ProtocolReplayKind
		want bool
	}{
		{name: "jti", kind: ProtocolReplayJTI, want: true},
		{name: "message_id", kind: ProtocolReplayMessageID, want: true},
		{name: "request_id", kind: ProtocolReplayRequestID, want: true},
		{name: "empty", kind: "", want: false},
		{name: "uppercase", kind: ProtocolReplayKind("JTI"), want: false},
		{name: "padded", kind: ProtocolReplayKind(" jti "), want: false},
		{name: "unknown", kind: ProtocolReplayKind("nonce"), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.kind.valid(); got != tc.want {
				t.Fatalf("ProtocolReplayKind(%q).valid() = %v, want %v", tc.kind, got, tc.want)
			}
		})
	}
}

func TestChannelReplayCoverageClaimJSONOmitsReplayID(t *testing.T) {
	t.Parallel()

	const secretReplayID = "secret-provider-jti-never-persisted"
	wsID := model.NewID()
	bindingID := model.NewID()
	expiresAt := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	raw, err := json.Marshal(ProtocolReplayClaim{
		WorkspaceID:       wsID,
		Protocol:          BindingProtocolA2A,
		PeerAuthority:     "https://peer.example",
		Kind:              ProtocolReplayJTI,
		ReplayID:          secretReplayID,
		ExpiresAt:         expiresAt,
		ExpectedBindingID: bindingID,
	})
	if err != nil {
		t.Fatalf("marshal ProtocolReplayClaim: %v", err)
	}
	if strings.Contains(string(raw), secretReplayID) {
		t.Fatalf("marshaled ProtocolReplayClaim leaked ReplayID: %s", string(raw))
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal marshaled claim: %v", err)
	}
	if _, exists := decoded["replay_id"]; exists {
		t.Fatalf("unexpected replay_id key in marshaled claim: %v", decoded)
	}
	if decoded["workspace_id"] != wsID.String() {
		t.Fatalf("workspace_id = %v, want %s", decoded["workspace_id"], wsID)
	}
	if decoded["expected_binding_id"] != bindingID.String() {
		t.Fatalf("expected_binding_id = %v, want %s", decoded["expected_binding_id"], bindingID)
	}

	rawNoBinding, err := json.Marshal(ProtocolReplayClaim{
		WorkspaceID:   wsID,
		Protocol:      BindingProtocolMCP,
		PeerAuthority: "https://mcp.example",
		Kind:          ProtocolReplayRequestID,
		ReplayID:      secretReplayID,
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		t.Fatalf("marshal ProtocolReplayClaim without binding: %v", err)
	}
	var decodedNoBinding map[string]any
	if err := json.Unmarshal(rawNoBinding, &decodedNoBinding); err != nil {
		t.Fatalf("unmarshal claim without binding: %v", err)
	}
	if _, exists := decodedNoBinding["expected_binding_id"]; exists {
		t.Fatalf("expected_binding_id should be omitted when empty: %v", decodedNoBinding)
	}
}

func TestChannelReplayCoveragePreparedReplayCovers(t *testing.T) {
	t.Parallel()

	u1 := model.NewID()
	u2 := model.NewID()
	u3 := model.NewID()

	prepared := &preparedReplay{
		accounts: map[model.ID]bool{
			u1: true,
			u2: true,
		},
	}

	cases := []struct {
		name  string
		users []model.ID
		want  bool
	}{
		{name: "empty slice", users: nil, want: true},
		{name: "only zero ids", users: []model.ID{"", "00000000-0000-0000-0000-000000000000"}, want: true},
		{name: "single covered", users: []model.ID{u1}, want: true},
		{name: "all covered with zero id", users: []model.ID{"", u1, u2}, want: true},
		{name: "single uncovered", users: []model.ID{u3}, want: false},
		{name: "covered plus uncovered", users: []model.ID{u1, u3}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := prepared.covers(tc.users); got != tc.want {
				t.Fatalf("prepared.covers(%v) = %v, want %v", tc.users, got, tc.want)
			}
		})
	}
}

func TestChannelReplayCoverageJoinedFence(t *testing.T) {
	t.Parallel()

	tenant := model.NewTenantID()
	otherTenant := model.NewTenantID()
	u1 := model.NewID()
	u2 := model.NewID()
	scope := &covReplayStubScope{}

	plainJoined, plainCtx := newProtocolReplayTransactionContext(context.Background(), tenant, scope)
	_ = plainJoined

	preparedCtxBase := context.WithValue(context.Background(), protocolReplayTransactionContextKey{}, &protocolReplayTransactionContext{
		tenant: tenant,
		scope:  scope,
		prepared: &preparedReplay{
			accounts: map[model.ID]bool{u1: true},
		},
	})
	preparedCtxBase.Value(protocolReplayTransactionContextKey{}).(*protocolReplayTransactionContext).active.Store(true)

	inactiveJoined, inactiveCtx := newProtocolReplayTransactionContext(context.Background(), tenant, scope)
	inactiveJoined.prepared = &preparedReplay{accounts: map[model.ID]bool{u1: true}}
	inactiveJoined.active.Store(false)

	cases := []struct {
		name      string
		ctx       context.Context
		tenant    model.TenantID
		users     []model.ID
		wantFence bool
		wantErr   error
	}{
		{
			name:      "nil context is unjoined",
			ctx:       nil,
			tenant:    tenant,
			users:     []model.ID{u1},
			wantFence: false,
		},
		{
			name:      "plain background context is unjoined",
			ctx:       context.Background(),
			tenant:    tenant,
			users:     []model.ID{u1},
			wantFence: false,
		},
		{
			name:      "plain replay allows zero users",
			ctx:       plainCtx,
			tenant:    tenant,
			users:     []model.ID{"", "00000000-0000-0000-0000-000000000000"},
			wantFence: false,
		},
		{
			name:      "plain replay refuses named account",
			ctx:       plainCtx,
			tenant:    tenant,
			users:     []model.ID{u1},
			wantFence: false,
			wantErr:   ErrJoinedEvidenceUnprepared,
		},
		{
			name:      "prepared replay covers named account",
			ctx:       preparedCtxBase,
			tenant:    tenant,
			users:     []model.ID{"", u1},
			wantFence: true,
		},
		{
			name:      "prepared replay refuses uncovered account",
			ctx:       preparedCtxBase,
			tenant:    tenant,
			users:     []model.ID{u1, u2},
			wantFence: false,
			wantErr:   ErrJoinedEvidenceUnprepared,
		},
		{
			name:      "different tenant does not join replay",
			ctx:       preparedCtxBase,
			tenant:    otherTenant,
			users:     []model.ID{u2},
			wantFence: false,
		},
		{
			name:      "inactive replay context is ignored",
			ctx:       inactiveCtx,
			tenant:    tenant,
			users:     []model.ID{u1},
			wantFence: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := joinedFence(tc.ctx, tc.tenant, tc.users)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("joinedFence() err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("joinedFence() unexpected err = %v", err)
			}
			if got != tc.wantFence {
				t.Fatalf("joinedFence() = %v, want %v", got, tc.wantFence)
			}
		})
	}
}

func TestChannelReplayCoverageTransactionContextLifecycle(t *testing.T) {
	t.Parallel()

	tenant := model.NewTenantID()
	otherTenant := model.NewTenantID()
	parentScope := &covReplayStubScope{}
	childScope := &covReplayStubScope{}
	collector := &deferredWorkOutboxCollector{}
	prepared := &preparedReplay{accounts: map[model.ID]bool{model.NewID(): true}}

	var nilCtx context.Context
	if sc, ok := protocolReplayScopeFromContext(nilCtx, tenant); ok || sc != nil {
		t.Fatalf("nil context scope = (%v, %v), want (nil, false)", sc, ok)
	}
	if c := protocolReplayDeferredDrainCollector(nilCtx, tenant); c != nil {
		t.Fatalf("nil context collector = %v, want nil", c)
	}
	if p, ok := joinedPreparedReplay(nilCtx, tenant); ok || p != nil {
		t.Fatalf("nil context prepared = (%v, %v), want (nil, false)", p, ok)
	}

	parentFrame, parentCtx := newProtocolReplayTransactionContext(context.Background(), tenant, parentScope)
	parentFrame.collector = collector
	parentFrame.prepared = prepared

	if sc, ok := protocolReplayScopeFromContext(parentCtx, tenant); !ok || sc != parentScope {
		t.Fatalf("parent scope = (%v, %v), want (%v, true)", sc, ok, parentScope)
	}
	if sc, ok := protocolReplayScopeFromContext(parentCtx, otherTenant); ok || sc != nil {
		t.Fatalf("other tenant scope = (%v, %v), want (nil, false)", sc, ok)
	}
	if got := protocolReplayDeferredDrainCollector(parentCtx, tenant); got != collector {
		t.Fatalf("parent collector = %p, want %p", got, collector)
	}
	if got := protocolReplayDeferredDrainCollector(parentCtx, otherTenant); got != nil {
		t.Fatalf("other tenant collector = %p, want nil", got)
	}

	// Same-tenant child inherits collector and prepared state while replacing scope.
	childFrame, childCtx := newProtocolReplayTransactionContext(parentCtx, tenant, childScope)
	if childFrame.collector != collector || childFrame.prepared != prepared {
		t.Fatalf("same-tenant child did not inherit collector/prepared")
	}
	if sc, ok := protocolReplayScopeFromContext(childCtx, tenant); !ok || sc != childScope {
		t.Fatalf("child scope = (%v, %v), want (%v, true)", sc, ok, childScope)
	}

	// Cross-tenant child must NOT inherit collector or prepared state.
	crossFrame, crossCtx := newProtocolReplayTransactionContext(parentCtx, otherTenant, childScope)
	if crossFrame.collector != nil || crossFrame.prepared != nil {
		t.Fatalf("cross-tenant child unexpectedly inherited collector=%v prepared=%v", crossFrame.collector, crossFrame.prepared)
	}
	if p, ok := joinedPreparedReplay(crossCtx, otherTenant); !ok || p != nil {
		t.Fatalf("cross-tenant joinedPreparedReplay = (%v, %v), want (nil, true)", p, ok)
	}

	// Nil scope is not treated as an active joined transaction, though collector check ignores scope.
	nilScopeFrame, nilScopeCtx := newProtocolReplayTransactionContext(parentCtx, tenant, nil)
	if sc, ok := protocolReplayScopeFromContext(nilScopeCtx, tenant); ok || sc != nil {
		t.Fatalf("nil-scope frame scope = (%v, %v), want (nil, false)", sc, ok)
	}
	if p, ok := joinedPreparedReplay(nilScopeCtx, tenant); ok || p != nil {
		t.Fatalf("nil-scope frame joinedPreparedReplay = (%v, %v), want (nil, false)", p, ok)
	}
	if got := protocolReplayDeferredDrainCollector(nilScopeCtx, tenant); got != collector {
		t.Fatalf("nil-scope frame collector = %p, want %p", got, collector)
	}
	nilScopeFrame.active.Store(false)
	if got := protocolReplayDeferredDrainCollector(nilScopeCtx, tenant); got != nil {
		t.Fatalf("inactive nil-scope frame collector = %p, want nil", got)
	}

	// Deactivating parent hides scope, prepared, and collector.
	parentFrame.active.Store(false)
	if sc, ok := protocolReplayScopeFromContext(parentCtx, tenant); ok || sc != nil {
		t.Fatalf("deactivated parent scope = (%v, %v), want (nil, false)", sc, ok)
	}
	if got := protocolReplayDeferredDrainCollector(parentCtx, tenant); got != nil {
		t.Fatalf("deactivated parent collector = %p, want nil", got)
	}
}

func TestChannelReplayCoverageDeferredWorkOutboxCollectorRecord(t *testing.T) {
	t.Parallel()

	// Nil receiver is a safe no-op.
	var nilCollector *deferredWorkOutboxCollector
	nilCollector.record(deferredWorkOutboxDrain{limit: 5})

	c := &deferredWorkOutboxCollector{}
	c.record(deferredWorkOutboxDrain{limit: 10, allowDeadLetter: false})
	c.record(deferredWorkOutboxDrain{limit: 20, allowDeadLetter: true})
	if len(c.requests) != 2 {
		t.Fatalf("recorded count = %d, want 2", len(c.requests))
	}
	if c.requests[0].limit != 10 || c.requests[1].limit != 20 || !c.requests[1].allowDeadLetter {
		t.Fatalf("unexpected recorded requests: %+v", c.requests)
	}

	// Once closed, further records are dropped.
	c.closed = true
	c.record(deferredWorkOutboxDrain{limit: 30})
	if len(c.requests) != 2 {
		t.Fatalf("closed collector accepted extra request: len = %d, want 2", len(c.requests))
	}
}

func TestChannelReplayCoverageParticipantResolverAndEvidence(t *testing.T) {
	t.Parallel()

	tenant := model.NewTenantID()
	wsID := model.NewID()
	userRef := model.NewID().String()
	missingRef := model.NewID().String()
	errDenied := errors.New("participant denied")

	// Nil and fresh preparedEvidence.moved() behavior.
	var nilEvidence *preparedEvidence
	if nilEvidence.moved() {
		t.Fatalf("nil preparedEvidence.moved() = true, want false")
	}
	record := newPreparedEvidence()
	if record.moved() {
		t.Fatalf("fresh preparedEvidence.moved() = true, want false")
	}
	var nilCtx context.Context
	if got := preparingEvidence(nilCtx); got != nil {
		t.Fatalf("preparingEvidence(nil) = %v, want nil", got)
	}
	if got := preparingEvidence(context.Background()); got != nil {
		t.Fatalf("preparingEvidence(background) = %v, want nil", got)
	}

	wantParticipant := Participant{
		Kind:              "user",
		CanonicalRef:      userRef,
		Active:            true,
		WorkspaceEligible: true,
	}
	backend := &covReplayWorkIdentity{
		fn: func(_ context.Context, _ model.TenantID, _ model.ID, kind, ref string) (Participant, error) {
			if ref == userRef {
				return wantParticipant, nil
			}
			return Participant{}, errDenied
		},
	}
	m := &Module{Dependencies: &Dependencies{WorkIdentity: backend}}

	// 1. Unjoined context delegates directly to m.WorkIdentity.
	direct := m.participantResolverFor(context.Background(), tenant)
	if direct != backend {
		t.Fatalf("unjoined participantResolverFor returned %T, want backend", direct)
	}

	// 2. Preparing context records both successful and error outcomes.
	prepCtx := context.WithValue(context.Background(), preparingEvidenceKey{}, record)
	if got := preparingEvidence(prepCtx); got != record {
		t.Fatalf("preparingEvidence(prepCtx) = %p, want %p", got, record)
	}
	recResolver := m.participantResolverFor(prepCtx, tenant)
	gotParticipant, err := recResolver.ResolveParticipant(prepCtx, tenant, wsID, "user", userRef)
	if err != nil || gotParticipant != wantParticipant {
		t.Fatalf("recording ResolveParticipant(valid) = (%+v, %v), want (%+v, nil)", gotParticipant, err, wantParticipant)
	}
	if _, err := recResolver.ResolveParticipant(prepCtx, tenant, wsID, "user", missingRef); !errors.Is(err, errDenied) {
		t.Fatalf("recording ResolveParticipant(error) err = %v, want %v", err, errDenied)
	}
	if backend.calls != 2 {
		t.Fatalf("backend calls during prepare = %d, want 2", backend.calls)
	}

	// 3. Joined prepared context with evidence replays recorded outcomes without hitting backend.
	replayFrame, replayCtx := newProtocolReplayTransactionContext(context.Background(), tenant, &covReplayStubScope{})
	replayFrame.prepared = &preparedReplay{evidence: record}
	replayResolver := m.participantResolverFor(replayCtx, tenant)

	replayed, err := replayResolver.ResolveParticipant(replayCtx, tenant, wsID, "user", userRef)
	if err != nil || replayed != wantParticipant {
		t.Fatalf("replaying ResolveParticipant(valid) = (%+v, %v), want (%+v, nil)", replayed, err, wantParticipant)
	}
	if _, err := replayResolver.ResolveParticipant(replayCtx, tenant, wsID, "user", missingRef); !errors.Is(err, errDenied) {
		t.Fatalf("replaying ResolveParticipant(recorded error) err = %v, want %v", err, errDenied)
	}
	if _, err := replayResolver.ResolveParticipant(replayCtx, tenant, wsID, "user", model.NewID().String()); !errors.Is(err, ErrJoinedEvidenceUnprepared) {
		t.Fatalf("replaying ResolveParticipant(unrecorded) err = %v, want %v", err, ErrJoinedEvidenceUnprepared)
	}
	if backend.calls != 2 {
		t.Fatalf("replay unexpectedly called backend: calls = %d, want 2", backend.calls)
	}

	// 4. Joined prepared context with nil evidence refuses every lookup as unprepared.
	unprepFrame, unprepCtx := newProtocolReplayTransactionContext(context.Background(), tenant, &covReplayStubScope{})
	unprepFrame.prepared = &preparedReplay{}
	unprepResolver := m.participantResolverFor(unprepCtx, tenant)
	if _, err := unprepResolver.ResolveParticipant(unprepCtx, tenant, wsID, "user", userRef); !errors.Is(err, ErrJoinedEvidenceUnprepared) {
		t.Fatalf("unprepared ResolveParticipant err = %v, want %v", err, ErrJoinedEvidenceUnprepared)
	}

	// Marking missed flips moved() to true.
	record.missed = true
	if !record.moved() {
		t.Fatalf("preparedEvidence.moved() after missed = false, want true")
	}
}

func TestChannelReplayCoverageWorkflowErrorAndSentinel(t *testing.T) {
	t.Parallel()

	if err := workflowCommunicationError("publish", nil); err != nil {
		t.Fatalf("workflowCommunicationError(nil) = %v, want nil", err)
	}

	cause := errors.New("boom")
	wrapped := workflowCommunicationError("prepare protocol publish", cause)
	if !errors.Is(wrapped, cause) {
		t.Fatalf("workflowCommunicationError did not wrap cause: %v", wrapped)
	}
	if want := "workflow communication prepare protocol publish: boom"; wrapped.Error() != want {
		t.Fatalf("workflowCommunicationError.Error() = %q, want %q", wrapped.Error(), want)
	}
	if !errors.Is(ErrJoinedEvidenceUnprepared, ErrCommunicationEvidenceUnknown) {
		t.Fatalf("ErrJoinedEvidenceUnprepared must wrap ErrCommunicationEvidenceUnknown")
	}
}
