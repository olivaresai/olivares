// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ProtocolReplayPlan declares what an owning replay's mutation reads, so that
// every read that opens its own store transaction runs before the owning
// transaction does.
type ProtocolReplayPlan struct {
	// Accounts are the accounts the mutation's fenced writes name. Their
	// standing is read before the transaction, which pins them first.
	Accounts []model.ID
	// Nested are the claims of the plain replays the mutation joins. When one
	// is already settled, the mutation only reloads, so nothing is fenced or
	// prepared.
	Nested []ProtocolReplayClaim
	// Participants are the work owners the mutation's commands resolve.
	Participants []ProtocolReplayParticipant
	// Publishes are the Messages the mutation publishes.
	Publishes []ProtocolReplayPublish
}

// ProtocolReplayParticipant names a work owner as a command resolves it.
type ProtocolReplayParticipant struct {
	WorkspaceID model.ID
	Kind        string
	Ref         string
}

// ProtocolReplayPublish names a Message publish by everything its directory
// evidence depends on. Its WorkItem, content and digest are read and built
// inside the owning transaction.
type ProtocolReplayPublish struct {
	Route       ProtocolInterruptRoute
	Kind        MessageKind
	SourceKind  ChannelRouteSourceKind
	SourceEvent string
	Urgency     MessageUrgency
	AckRequired bool
}

// preparedReplay is what an owning prepared replay carries into its
// transaction: the accounts it fenced and pinned, and the evidence it read.
// An empty one, for a replay found settled, prepares nothing.
type preparedReplay struct {
	accounts map[model.ID]bool
	evidence *preparedEvidence
}

func (p *preparedReplay) covers(users []model.ID) bool { //nolint:unused // used by modules/sessions/communication_channel_administration_test.go (//go:build enterprise)
	for _, user := range users {
		if !user.IsZero() && !p.accounts[user] {
			return false
		}
	}
	return true
}

// joinedFence answers, for a fenced write inside a replay transaction,
// whether its owning prepared replay already read the standing of users and
// pinned them. A replay that did not name them refuses the write with
// ErrJoinedEvidenceUnprepared: reading their standing now would open a store
// transaction beside the owning one, which on SQLite waits for the connection
// that transaction holds. A plain replay prepared nothing, so it refuses any
// write that names an account. Outside a replay the write fences itself.
func joinedFence(ctx context.Context, tenant model.TenantID, users []model.ID) (bool, error) { //nolint:unused // used by modules/sessions/communication_protocol_interrupt.go (//go:build enterprise)
	prepared, joined := joinedPreparedReplay(ctx, tenant)
	if !joined {
		return false, nil
	}
	if prepared == nil {
		for _, user := range users {
			if !user.IsZero() {
				return false, ErrJoinedEvidenceUnprepared
			}
		}
		return false, nil
	}
	if !prepared.covers(users) {
		return false, ErrJoinedEvidenceUnprepared
	}
	return true, nil
}

// joinedPreparedReplay returns the prepared replay carried by the replay
// transaction open for tenant on ctx, and whether one is open at all.
func joinedPreparedReplay(ctx context.Context, tenant model.TenantID) (*preparedReplay, bool) {
	if ctx == nil {
		return nil, false
	}
	joined, ok := ctx.Value(protocolReplayTransactionContextKey{}).(*protocolReplayTransactionContext)
	if !ok || joined == nil || joined.scope == nil || joined.tenant != tenant || !joined.active.Load() {
		return nil, false
	}
	return joined.prepared, true
}

// prepareProtocolReplayEvidence reads, before the owning transaction, every
// participant and publish evidence plan declares, by running the reads the
// mutation will make through ports that record their answers.
func (m *Module) prepareProtocolReplayEvidence(
	ctx context.Context,
	tenant model.TenantID,
	workspace model.ID,
	plan ProtocolReplayPlan,
	record *preparedEvidence,
) error {
	recordCtx := context.WithValue(ctx, preparingEvidenceKey{}, record)
	if m.WorkIdentity != nil {
		for _, participant := range plan.Participants {
			// The answer, a refusal included, is what checkParticipant reads
			// inside the transaction and maps as it does today.
			_, _ = m.participantResolverFor(recordCtx, tenant).ResolveParticipant(
				recordCtx, tenant, participant.WorkspaceID, participant.Kind, participant.Ref,
			)
		}
	}
	for _, publish := range plan.Publishes {
		if err := m.prepareWorkflowCommunicationEvidence(recordCtx, tenant, workspace, publish); err != nil {
			return workflowCommunicationError("prepare protocol publish", err)
		}
	}
	return nil
}

// preparingEvidenceKey marks a context whose evidence reads are recorded for
// a prepared replay.
type preparingEvidenceKey struct{}

func preparingEvidence(ctx context.Context) *preparedEvidence {
	if ctx == nil {
		return nil
	}
	record, _ := ctx.Value(preparingEvidenceKey{}).(*preparedEvidence)
	return record
}

type preparedPrincipalKey struct {
	scope     DirectoryScopeRef      //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
	principal CommunicationPrincipal //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
}

type preparedOperationKey struct {
	principal CommunicationPrincipal //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
	entity    EntityRef              //nolint:unused // used by modules/sessions/communication_ack_service.go (//go:build enterprise)
	operation CommunicationOperation //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
}

type preparedParticipantKey struct {
	tenant    model.TenantID
	workspace model.ID
	kind      string
	ref       string
}

type preparedAttestation struct {
	requestedAt time.Time                      //nolint:unused // used by modules/sessions/communication_binding_service.go (//go:build enterprise)
	snapshot    DirectorySnapshot              //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
	attestation PublicationAudienceAttestation //nolint:unused // used by modules/sessions/communication_audience_attestor_test.go (//go:build enterprise)
}

type preparedParticipant struct {
	participant Participant
	err         error
}

// preparedEvidence records the answers of the evidence reads a prepared
// replay made before its transaction, keyed by each read's arguments.
type preparedEvidence struct {
	mu           sync.Mutex
	closures     map[preparedPrincipalKey]ChannelGrantSubjectClosure
	principals   map[preparedPrincipalKey]PrincipalResolution
	operations   map[preparedOperationKey]ReadWitness
	attestations map[string]preparedAttestation
	participants map[preparedParticipantKey]preparedParticipant
	missed       bool //nolint:unused // used by modules/sessions/communication_replay_prepared.go (//go:build enterprise)
}

func newPreparedEvidence() *preparedEvidence {
	return &preparedEvidence{
		closures:     map[preparedPrincipalKey]ChannelGrantSubjectClosure{},
		principals:   map[preparedPrincipalKey]PrincipalResolution{},
		operations:   map[preparedOperationKey]ReadWitness{},
		attestations: map[string]preparedAttestation{},
		participants: map[preparedParticipantKey]preparedParticipant{},
	}
}

// moved reports whether a joined read found no prepared answer for its
// arguments. A nil record prepared nothing and never moves.
func (e *preparedEvidence) moved() bool { //nolint:unused // used by modules/sessions/communication_dispatch_successor.go (//go:build enterprise)
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.missed
}

type participantResolver interface {
	ResolveParticipant(context.Context, model.TenantID, model.ID, string, string) (Participant, error)
}

// participantResolverFor selects the participant port for ctx as
// communicationEvidencePorts does. A replay found settled prepared nothing,
// so its joined resolution refuses instead of waiting.
func (m *Module) participantResolverFor(ctx context.Context, tenant model.TenantID) participantResolver {
	if record := preparingEvidence(ctx); record != nil {
		return recordingParticipants{next: m.WorkIdentity, record: record}
	}
	if prepared, joined := joinedPreparedReplay(ctx, tenant); joined && prepared != nil {
		if prepared.evidence == nil {
			return unpreparedEvidence{}
		}
		return replayingEvidence{record: prepared.evidence}
	}
	return m.WorkIdentity
}

type recordingParticipants struct {
	next   WorkIdentityResolver
	record *preparedEvidence
}

func (r recordingParticipants) ResolveParticipant(
	ctx context.Context, tenant model.TenantID, workspace model.ID, kind, ref string,
) (Participant, error) {
	participant, err := r.next.ResolveParticipant(ctx, tenant, workspace, kind, ref)
	r.record.mu.Lock()
	r.record.participants[preparedParticipantKey{tenant: tenant, workspace: workspace, kind: kind, ref: ref}] =
		preparedParticipant{participant: participant, err: err}
	r.record.mu.Unlock()
	return participant, err
}

// replayingEvidence answers a joined read from its owning replay's record. A
// read with other arguments than prepared is a move; a read of a kind the
// record never holds refuses as unprepared.
type replayingEvidence struct {
	record *preparedEvidence
}

func (r replayingEvidence) ResolveParticipant(
	_ context.Context, tenant model.TenantID, workspace model.ID, kind, ref string,
) (Participant, error) {
	r.record.mu.Lock()
	prepared, ok := r.record.participants[preparedParticipantKey{tenant: tenant, workspace: workspace, kind: kind, ref: ref}]
	r.record.mu.Unlock()
	if !ok {
		return Participant{}, ErrJoinedEvidenceUnprepared
	}
	return prepared.participant, prepared.err
}

// unpreparedEvidence refuses every read of a joined call its owning replay
// did not prepare.
type unpreparedEvidence struct{}

func (unpreparedEvidence) ResolveParticipant(
	context.Context, model.TenantID, model.ID, string, string,
) (Participant, error) {
	return Participant{}, ErrJoinedEvidenceUnprepared
}

// ProtocolReplayKind is the closed provider identifier vocabulary from the K5
// communication contract. The identifier itself is never persisted.
type ProtocolReplayKind string

const (
	ProtocolReplayJTI       ProtocolReplayKind = "jti"
	ProtocolReplayMessageID ProtocolReplayKind = "message_id"
	ProtocolReplayRequestID ProtocolReplayKind = "request_id"
)

// ProtocolReplayClaim is the server-resolved identity of one authenticated
// provider envelope. ReplayID is accepted only by this in-process port and is
// immediately reduced to a domain-bound SHA-256 commitment.
type ProtocolReplayClaim struct {
	WorkspaceID       model.ID           `json:"workspace_id"`
	Protocol          BindingProtocol    `json:"protocol"`
	PeerAuthority     string             `json:"peer_authority"`
	Kind              ProtocolReplayKind `json:"replay_kind"`
	ReplayID          string             `json:"-"`
	ExpiresAt         time.Time          `json:"expires_at"`
	ExpectedBindingID model.ID           `json:"expected_binding_id,omitempty"`
}

func (kind ProtocolReplayKind) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return kind == ProtocolReplayJTI || kind == ProtocolReplayMessageID ||
		kind == ProtocolReplayRequestID
}

type protocolReplayTransactionContextKey struct{}

type protocolReplayTransactionContext struct {
	tenant    model.TenantID
	scope     store.Scope
	collector *deferredWorkOutboxCollector
	// prepared is the owning prepared replay's pin and evidence record; nil
	// in a plain replay.
	prepared *preparedReplay
	active   atomic.Bool
}

// deferredWorkOutboxDrain is one actual shared-drain call skipped while a
// same-tenant replay frame was active. It retains the drain's originating
// Module, workData, normalized limit, dead-letter flag, caller restriction
// and request context. It must not retain a store.Scope or repository.
type deferredWorkOutboxDrain struct { //nolint:unused // used by modules/sessions/communication_replay_service.go (//go:build enterprise)
	module          *Module         //nolint:unused // used by modules/sessions/communication_replay_service.go (withheld in Community export)
	ctx             context.Context //nolint:unused // used by modules/sessions/communication_replay_service.go (withheld in Community export)
	data            workData        //nolint:unused // used by modules/sessions/communication_replay_service.go (withheld in Community export)
	tenant          model.TenantID  //nolint:unused // used by modules/sessions/communication_replay_service.go (withheld in Community export)
	limit           int
	allowDeadLetter bool
	caller          WorkOutboxClaimPolicy //nolint:unused // used by modules/sessions/communication_replay_service.go (withheld in Community export)
}

type deferredWorkOutboxCollector struct {
	mu       sync.Mutex                //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	closed   bool                      //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	requests []deferredWorkOutboxDrain //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
}

func (c *deferredWorkOutboxCollector) record(rec deferredWorkOutboxDrain) { //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.requests = append(c.requests, rec)
}

func newProtocolReplayTransactionContext(
	ctx context.Context,
	tenant model.TenantID,
	scope store.Scope,
) (*protocolReplayTransactionContext, context.Context) {
	var collector *deferredWorkOutboxCollector
	var prepared *preparedReplay
	if parent, ok := ctx.Value(protocolReplayTransactionContextKey{}).(*protocolReplayTransactionContext); ok &&
		parent != nil && parent.tenant == tenant {
		collector = parent.collector
		prepared = parent.prepared
	}
	joined := &protocolReplayTransactionContext{
		tenant: tenant, scope: scope, collector: collector, prepared: prepared,
	}
	joined.active.Store(true)
	return joined, context.WithValue(ctx, protocolReplayTransactionContextKey{}, joined)
}

func protocolReplayScopeFromContext(
	ctx context.Context,
	tenant model.TenantID,
) (store.Scope, bool) {
	if ctx == nil {
		return nil, false
	}
	joined, ok := ctx.Value(protocolReplayTransactionContextKey{}).(*protocolReplayTransactionContext)
	if !ok || joined == nil || joined.scope == nil || joined.tenant != tenant || !joined.active.Load() {
		return nil, false
	}
	return joined.scope, true
}

func protocolReplayDeferredDrainCollector( //nolint:unused // used by modules/sessions/work_outbox.go (//go:build enterprise)
	ctx context.Context,
	tenant model.TenantID,
) *deferredWorkOutboxCollector {
	if ctx == nil {
		return nil
	}
	joined, ok := ctx.Value(protocolReplayTransactionContextKey{}).(*protocolReplayTransactionContext)
	if !ok || joined == nil || joined.tenant != tenant || !joined.active.Load() {
		return nil
	}
	return joined.collector
}

func workflowCommunicationError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("workflow communication %s: %w", operation, err)
}

// ErrJoinedEvidenceUnprepared refuses a read inside a replay transaction that
// its owning replay did not prepare. The read would open its own store
// transaction beside the owning one, which on SQLite waits for the connection
// the owning transaction holds.
var ErrJoinedEvidenceUnprepared = fmt.Errorf(
	"%w: a joined call has no prepared evidence", ErrCommunicationEvidenceUnknown,
)
