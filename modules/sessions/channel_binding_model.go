// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type BindingProtocol string

const (
	BindingProtocolA2A BindingProtocol = "a2a"
	BindingProtocolMCP BindingProtocol = "mcp"
)

type BindingDirection string

const (
	BindingInbound       BindingDirection = "inbound"
	BindingOutbound      BindingDirection = "outbound"
	BindingBidirectional BindingDirection = "bidirectional"
)

type BindingLocalKind string

const (
	BindingLocalWorkItem BindingLocalKind = "work_item"
	BindingLocalAgent    BindingLocalKind = "agent"
	BindingLocalModel    BindingLocalKind = "model"
	BindingLocalChannel  BindingLocalKind = "channel"
)

type BindingCurrencyPolicy string

// ProtocolObservationVerdict deliberately uses the connector-facing English
// vocabulary. Adapters map it to the product AssessmentVerdict at their public
// boundary; UNKNOWN can never be collapsed into CLEAN.
type ProtocolObservationVerdict string

const (
	ProtocolObservationClean   ProtocolObservationVerdict = "CLEAN"
	ProtocolObservationBroken  ProtocolObservationVerdict = "BROKEN"
	ProtocolObservationUnknown ProtocolObservationVerdict = "UNKNOWN"
)

type ProtocolMappingCardinality string

const (
	ProtocolMappingOneToOne  ProtocolMappingCardinality = "one_to_one"
	ProtocolMappingOneToMany ProtocolMappingCardinality = "one_to_many"
	ProtocolMappingManyToOne ProtocolMappingCardinality = "many_to_one"
)

type ProtocolMappingTransform string

const (
	ProtocolTransformIdentity  ProtocolMappingTransform = "identity"
	ProtocolTransformText      ProtocolMappingTransform = "text"
	ProtocolTransformReference ProtocolMappingTransform = "reference"
	ProtocolTransformMetadata  ProtocolMappingTransform = "metadata"
	ProtocolTransformStatus    ProtocolMappingTransform = "status"
)

// ProtocolMappingRule is deliberately declarative. No JavaScript, template,
// command, URL fetch, or other executable transform can enter the durable spec.
type ProtocolMappingRule struct {
	Source      string                     `json:"source"`
	Target      string                     `json:"target"`
	Cardinality ProtocolMappingCardinality `json:"cardinality"`
	Transform   ProtocolMappingTransform   `json:"transform"`
}

// ProtocolBindingLoss records a known semantic loss and its explicit witness.
// An active generation may contain no unaccepted loss.
type ProtocolBindingLoss struct {
	Field         string `json:"field"`
	ReasonCode    string `json:"reason_code"`
	Accepted      bool   `json:"accepted"`
	AcceptanceRef string `json:"acceptance_ref,omitempty"`
}

type ProtocolBindingValidation struct {
	Verdict    ProtocolObservationVerdict `json:"verdict"`
	Code       string                     `json:"code"`
	ObservedAt time.Time                  `json:"observed_at,omitempty"`
}

// ProtocolBindingSpecInput is desired configuration for exactly one immutable
// generation. LocalSelector is canonicalized JSON; mapping and loss lists are
// sorted and canonicalized before hashing and persistence.
type ProtocolBindingSpecInput struct {
	WorkspaceID          model.ID                  `json:"workspace_id"`
	BindingKey           string                    `json:"binding_key"`
	Generation           int64                     `json:"generation"`
	Protocol             BindingProtocol           `json:"protocol"`
	ProtocolVersion      string                    `json:"protocol_version"`
	Direction            BindingDirection          `json:"direction"`
	LocalKind            BindingLocalKind          `json:"local_kind"`
	LocalSelector        json.RawMessage           `json:"local_selector"`
	PeerAuthority        string                    `json:"peer_authority"`
	RemoteResourceKind   string                    `json:"remote_resource_kind"`
	RemoteResourceRef    string                    `json:"remote_resource_ref"`
	MappingSchema        string                    `json:"mapping_schema"`
	Mapping              []ProtocolMappingRule     `json:"mapping"`
	KnownLosses          []ProtocolBindingLoss     `json:"known_losses"`
	RuleRefs             []string                  `json:"rule_refs"`
	PermissionProfileRef string                    `json:"permission_profile_ref"`
	CurrencyPolicy       BindingCurrencyPolicy     `json:"currency_policy"`
	Validation           ProtocolBindingValidation `json:"validation"`
	SupersedesID         model.ID                  `json:"supersedes_id,omitempty"`
}

// ProtocolMCPTaskOwner is the connector-neutral copy of the MCP canonical
// owner tuple. It lets cmd reconstruct connector state without creating a
// second MCP Task authority inside sessions.
type ProtocolMCPTaskOwner struct {
	Subject     string `json:"subject"`
	IsDelegated bool   `json:"is_delegated"`
	ActAs       string `json:"act_as,omitempty"`
	Issuer      string `json:"issuer"`
	ClientID    string `json:"client_id"`
}

// ProtocolMCPTaskProjection is immutable registration intent. External ID and
// current status remain first-class ProtocolBinding fields.
type ProtocolMCPTaskProjection struct {
	Owner                ProtocolMCPTaskOwner          `json:"owner"`
	Tool                 string                        `json:"tool"`
	RequiredScope        string                        `json:"required_scope"`
	Destructive          bool                          `json:"destructive"`
	CreatedAt            time.Time                     `json:"created_at"`
	TTLMs                *int64                        `json:"ttl_ms,omitempty"`
	PollIntervalMs       *int64                        `json:"poll_interval_ms,omitempty"`
	InitialStatus        string                        `json:"initial_status"`
	InitialStatusReason  string                        `json:"initial_status_reason,omitempty"`
	UpstreamDescriptor   string                        `json:"upstream_descriptor"`
	ProtocolRevision     string                        `json:"protocol_revision"`
	OriginOperationID    string                        `json:"origin_operation_id"`
	OriginEffectDigest   string                        `json:"origin_effect_digest"`
	InitialInputRequests []ProtocolInterruptRequestRef `json:"initial_input_requests,omitempty"`
}

type ProtocolBinding struct {
	MutableCommunicationEntity
	BindingSpecID         model.ID                   `json:"binding_spec_id"`
	BindingSpecGeneration int64                      `json:"binding_spec_generation"`
	PinnedSpecHash        []byte                     `json:"pinned_spec_hash"`
	PinnedMappingHash     []byte                     `json:"pinned_mapping_hash"`
	PinnedLossesHash      []byte                     `json:"pinned_losses_hash"`
	WorkItemID            model.ID                   `json:"work_item_id,omitempty"`
	MessageID             model.ID                   `json:"message_id,omitempty"`
	DeliveryID            model.ID                   `json:"delivery_id,omitempty"`
	Protocol              BindingProtocol            `json:"protocol"`
	ProtocolVersion       string                     `json:"protocol_version"`
	Direction             BindingDirection           `json:"direction"`
	PeerAuthority         string                     `json:"peer_authority"`
	RemoteResourceRef     string                     `json:"remote_resource_ref"`
	AttemptID             model.ID                   `json:"attempt_id"`
	Generation            int64                      `json:"generation"`
	SyntheticSID          string                     `json:"synthetic_sid"`
	OwnerKind             string                     `json:"owner_kind,omitempty"`
	OwnerRef              string                     `json:"owner_ref,omitempty"`
	OwnerDigest           []byte                     `json:"owner_digest,omitempty"`
	OwnerEpoch            int64                      `json:"owner_epoch,omitempty"`
	LeaseFence            int64                      `json:"lease_fence,omitempty"`
	ExternalKind          string                     `json:"external_kind"`
	ExternalID            string                     `json:"external_id,omitempty"`
	ContextID             string                     `json:"context_id,omitempty"`
	ExternalMessageID     string                     `json:"external_message_id,omitempty"`
	LocalState            string                     `json:"local_state"`
	RemoteState           string                     `json:"remote_state"`
	RemoteRevision        string                     `json:"remote_revision,omitempty"`
	ObservationVerdict    ProtocolObservationVerdict `json:"observation_verdict"`
	ObservationCode       string                     `json:"observation_code"`
	LastObservedAt        *time.Time                 `json:"last_observed_at,omitempty"`
	DetailHash            []byte                     `json:"detail_hash,omitempty"`
	CurrentTTLMs          *int64                     `json:"current_ttl_ms,omitempty"`
	CurrentPollIntervalMs *int64                     `json:"current_poll_interval_ms,omitempty"`
	Terminal              bool                       `json:"terminal"`
	CancelRequested       bool                       `json:"cancel_requested"`
	CancelRequestedAt     *time.Time                 `json:"cancel_requested_at,omitempty"`
	CancelReasonCode      string                     `json:"cancel_reason_code,omitempty"`
	MCPTask               *ProtocolMCPTaskProjection `json:"mcp_task,omitempty"`
	MCPTaskHash           []byte                     `json:"mcp_task_hash,omitempty"`
	ProtocolMetadataJSON  json.RawMessage            `json:"protocol_metadata_json,omitempty"`
	LastCommandID         model.ID                   `json:"last_command_id"`
	LastEventID           model.ID                   `json:"last_event_id"`
	LastEventSeq          int64                      `json:"last_event_seq"`
	// Replayed is transport metadata: it is true only when Reserve returned an
	// already committed reservation. Callers must transmit only when false.
	Replayed bool `json:"-"`
}

func (v BindingProtocol) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == BindingProtocolA2A || v == BindingProtocolMCP
}

func (v BindingDirection) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == BindingInbound || v == BindingOutbound || v == BindingBidirectional
}

func (v BindingLocalKind) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == BindingLocalWorkItem || v == BindingLocalAgent ||
		v == BindingLocalModel || v == BindingLocalChannel
}

func (v ProtocolObservationVerdict) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == ProtocolObservationClean || v == ProtocolObservationBroken ||
		v == ProtocolObservationUnknown
}

func (v ProtocolMappingCardinality) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == ProtocolMappingOneToOne || v == ProtocolMappingOneToMany ||
		v == ProtocolMappingManyToOne
}

func (v ProtocolMappingTransform) valid() bool { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	return v == ProtocolTransformIdentity || v == ProtocolTransformText ||
		v == ProtocolTransformReference || v == ProtocolTransformMetadata ||
		v == ProtocolTransformStatus
}

// ProtocolBindingRemoteCheck is a bounded, payload-free witness returned by a
// composed peer adapter. EvidenceRef is an opaque digest or durable reference,
// never a credential or a remote response body.
type ProtocolBindingRemoteCheck struct {
	Name        string                     `json:"name"`
	Verdict     ProtocolObservationVerdict `json:"verdict"`
	EvidenceRef string                     `json:"evidence_ref,omitempty"`
}

// ProtocolBindingReconcileRequest binds a peer read to the exact durable
// generation and version authorized by the REST request. Binding is a trusted
// local snapshot; no corresponding fields are decoded from the HTTP body.
type ProtocolBindingReconcileRequest struct {
	Binding          ProtocolBinding `json:"-"`
	ExpectedVersion  int64           `json:"-"`
	SemanticKey      string          `json:"-"`
	ExpectedPlanHash string          `json:"-"`
}

// ProtocolBindingReconcileResult is the connector-neutral peer observation.
// TestProtocolBinding must return the unchanged durable Binding snapshot;
// ReconcileProtocolBinding returns the binding after its observation commit.
type ProtocolBindingReconcileResult struct {
	Verdict    ProtocolObservationVerdict   `json:"verdict"`
	Code       string                       `json:"code"`
	ObservedAt time.Time                    `json:"observed_at"`
	Checks     []ProtocolBindingRemoteCheck `json:"checks"`
	Binding    ProtocolBinding              `json:"resource"`
	Replayed   bool                         `json:"-"`
}

// ErrProtocolBindingNoGateway is a check of a connection no gateway of this server serves.
var ErrProtocolBindingNoGateway = errors.New("sessions: no gateway of this server serves this protocol")

// ProtocolBindingRemoteReconciler is implemented at the composition root.
// TestProtocolBinding may perform an authenticated remote read but MUST NOT
// write local state. ReconcileProtocolBinding is the sole REST apply path and
// must enforce ExpectedVersion before committing the exact-generation result.
type ProtocolBindingRemoteReconciler interface {
	TestProtocolBinding(
		context.Context,
		model.TenantID,
		ProtocolBindingReconcileRequest,
	) (ProtocolBindingReconcileResult, error)
	ReconcileProtocolBinding(
		context.Context,
		model.TenantID,
		ProtocolBindingReconcileRequest,
	) (ProtocolBindingReconcileResult, error)
}

// ProtocolLocalResourceRequest is the exact local entity selected by a
// non-WorkItem ProtocolBindingSpec. ID is parsed from the closed {"id":...}
// selector before this request crosses the composition seam.
type ProtocolLocalResourceRequest struct {
	WorkspaceID model.ID
	Kind        BindingLocalKind
	ID          model.ID
}

// ProtocolLocalResourceProjection is the authoritative, non-sensitive flat
// field set consumed by the declarative mapping preview.
type ProtocolLocalResourceProjection struct {
	WorkspaceID model.ID
	Kind        BindingLocalKind
	ID          model.ID
	Version     int64
	Fields      map[string]any
}

// ProtocolLocalResourceResolver keeps core Agent/Identity and Model lookups in
// composition while letting sessions validate non-WorkItem composer specs.
type ProtocolLocalResourceResolver interface {
	ResolveProtocolLocalResource(
		context.Context,
		model.TenantID,
		ProtocolLocalResourceRequest,
	) (ProtocolLocalResourceProjection, error)
}

// ProtocolBindingSpecValidator is the composition-owned K5 capability reader.
// It may perform authenticated, non-actuating peer reads. It must not create a
// remote task or write local state.
type ProtocolBindingSpecValidator interface {
	ValidateProtocolBindingSpec(
		context.Context,
		model.TenantID,
		ProtocolBindingSpecInput,
	) (ProtocolBindingValidation, error)
}

const (
	protocolInterruptPending   = "pending"
	protocolInterruptPreparing = "preparing"
	protocolInterruptResponded = "responded"
	maxProtocolInterruptRefs   = 64
)

type ProtocolInterruptRoute struct {
	ChannelID       model.ID `json:"channel_id"`
	SenderUserID    model.ID `json:"sender_user_id"`
	RecipientUserID model.ID `json:"recipient_user_id"`
}

// ProtocolInterruptRequestRef carries only connector-computed SHA-256
// commitments. KeyDigest commits to the canonical external request identifier;
// ContentDigest commits to its canonical request value. Neither raw value is
// accepted by this boundary or persisted by sessions.
type ProtocolInterruptRequestRef struct {
	KeyDigest     string `json:"key_digest"`
	ContentDigest string `json:"content_digest"`
}

func (r ProtocolInterruptRoute) normalize() (ProtocolInterruptRoute, []byte, error) { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	for _, id := range []model.ID{r.ChannelID, r.SenderUserID, r.RecipientUserID} {
		parsed, err := model.ParseID(id.String())
		if err != nil || parsed.IsZero() || parsed != id {
			return ProtocolInterruptRoute{}, nil, communicationError(
				ErrInvalidCommunicationModel, "protocol interrupt route is incomplete",
			)
		}
	}
	if r.SenderUserID == r.RecipientUserID {
		return ProtocolInterruptRoute{}, nil, communicationError(
			ErrInvalidCommunicationModel, "protocol interrupt route requires distinct sender and recipient Users",
		)
	}
	raw, err := canonicalJSON(r)
	if err != nil {
		return ProtocolInterruptRoute{}, nil, err
	}
	digest := sha256.Sum256(raw)
	return r, digest[:], nil
}

func protocolBindingHex(value []byte) string { return hex.EncodeToString(value) }

func createProtocolSyntheticIdentity(
	ctx context.Context,
	sc store.Scope,
	workspace model.ID,
	protocol BindingProtocol,
	sid string,
	attemptID model.ID,
	generation int64,
	now model.Timestamp,
) error {
	repo, err := sc.Ext(identityKind)
	if err != nil {
		return err
	}
	origin := OriginA2A
	if protocol == BindingProtocolMCP {
		origin = OriginMCP
	}
	if _, err := repo.Create(ctx, model.Record{
		colSID: sid, colOrigin: origin, colIDFirstSeen: now.String(),
		colIDLastSeen: now.String(), colDeclaredAt: nil, colMergedInto: nil,
		colIDWorkspaceID: workspace.String(),
	}); err != nil {
		return err
	}
	return bindAlias(ctx, sc, sid, SessionBinding{
		Provider: string(protocol), ExternalID: protocolAttemptAlias(attemptID, generation),
		Origin: origin, At: now.Time(), WorkspaceID: workspace,
	})
}

func protocolAttemptAlias(attemptID model.ID, generation int64) string {
	digest := hashBytes([]byte(fmt.Sprintf("attempt\x00%s\x00%d", attemptID, generation)))
	return "attempt_" + protocolBindingHex(digest)
}
