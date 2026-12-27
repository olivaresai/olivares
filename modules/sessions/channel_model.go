// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// CommunicationEntity is the common immutable identity and lineage carried by
// every K3 communication row. Tenant and workspace are server-resolved facts;
// they are never accepted as sender assertions from a command body.
type CommunicationEntity struct {
	ID          model.ID       `json:"id"`
	TenantID    model.TenantID `json:"tenant_id"`
	WorkspaceID model.ID       `json:"workspace_id"`
	Version     int64          `json:"version"`
	CreatedAt   time.Time      `json:"created_at"`
}

// MutableCommunicationEntity adds the store timestamp exposed by one of K3's
// fifteen mutable, no-delete entities. Append-only entities deliberately do not
// embed it in their public domain shape.
type MutableCommunicationEntity struct {
	CommunicationEntity
	UpdatedAt time.Time `json:"updated_at"`
}

type ChannelKind string

const (
	ChannelCoordination ChannelKind = "coordination"
	ChannelWork         ChannelKind = "work"
	ChannelIncident     ChannelKind = "incident"
	ChannelAnnouncement ChannelKind = "announcement"
	ChannelPrivate      ChannelKind = "private"
)

type ChannelState string

const (
	ChannelActive   ChannelState = "active"
	ChannelArchived ChannelState = "archived"
)

type ChannelSensitivity string

const (
	ChannelInternal   ChannelSensitivity = "internal"
	ChannelRestricted ChannelSensitivity = "restricted"
)

type ContentProtection string

const (
	ContentProtectionStorage           ContentProtection = "storage"
	ContentProtectionApplicationSealed ContentProtection = "application_sealed"
)

type CommunicationSubjectKind string

const (
	SubjectUser       CommunicationSubjectKind = "user"
	SubjectUserGroup  CommunicationSubjectKind = "user_group"
	SubjectAgent      CommunicationSubjectKind = "agent"
	SubjectAgentGroup CommunicationSubjectKind = "agent_group"
	SubjectSession    CommunicationSubjectKind = "session"
)

type CommunicationSubjectRef struct {
	Kind CommunicationSubjectKind `json:"kind"`
	Ref  string                   `json:"ref"`
}

type ChannelGrantState string

const (
	ChannelGrantActive  ChannelGrantState = "active"
	ChannelGrantRevoked ChannelGrantState = "revoked"
	ChannelGrantExpired ChannelGrantState = "expired"
)

type WakePolicy string

const (
	WakeNone    WakePolicy = "none"
	WakePrimary WakePolicy = "primary"
	WakeAll     WakePolicy = "all"
	WakeInherit WakePolicy = "inherit"
)

type ChannelSubscriptionState string

const (
	SubscriptionActive  ChannelSubscriptionState = "active"
	SubscriptionPaused  ChannelSubscriptionState = "paused"
	SubscriptionRevoked ChannelSubscriptionState = "revoked"
)

type ChannelRouteSourceKind string

const (
	RouteSourceUserMessage ChannelRouteSourceKind = "user_message"
	RouteSourceWorkEvent   ChannelRouteSourceKind = "work_event"
	RouteSourceSystemEvent ChannelRouteSourceKind = "system_event"
	RouteSourceProtocol    ChannelRouteSourceKind = "protocol"
)

type CommunicationEndpointState string

const (
	EndpointActive   CommunicationEndpointState = "active"
	EndpointStale    CommunicationEndpointState = "stale"
	EndpointDisabled CommunicationEndpointState = "disabled"
)

// SealedPayload is the authenticated envelope returned by the sealer. The
// version inside the envelope must exactly match ProtectedPayload.SealKeyVersion
// before Open is called.
type SealedPayload struct {
	Ciphertext []byte `json:"ciphertext"`
	KeyVersion string `json:"key_version"`
}

// ContentAAD binds content to the exact server-created carrier. Key version is
// deliberately absent because Seal has not selected one when AAD is built.
type ContentAAD struct {
	TenantID             model.TenantID `json:"tenant_id"`
	WorkspaceID          model.ID       `json:"workspace_id"`
	ChannelID            model.ID       `json:"channel_id"`
	EntityKind           model.Kind     `json:"entity_kind"`
	EntityID             model.ID       `json:"entity_id"`
	Schema               string         `json:"schema"`
	ProtectionGeneration int64          `json:"protection_generation"`
}

type MessageContentBlockKind string

const (
	ContentBlockText      MessageContentBlockKind = "text"
	ContentBlockReference MessageContentBlockKind = "reference"
	ContentBlockStatus    MessageContentBlockKind = "status"
	ContentBlockActionRef MessageContentBlockKind = "action_ref"
)

type TextFormat string

const (
	TextPlain    TextFormat = "plain"
	TextMarkdown TextFormat = "markdown"
)

type ContentReference struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Hash string `json:"hash,omitempty"`
}

type MessageContentBlock struct {
	Type      MessageContentBlockKind `json:"type"`
	Format    TextFormat              `json:"format,omitempty"`
	Text      string                  `json:"text,omitempty"`
	Reference *ContentReference       `json:"reference,omitempty"`
	Code      string                  `json:"code,omitempty"`
}

type MessageContent struct {
	Subject string                `json:"subject"`
	Blocks  []MessageContentBlock `json:"blocks"`
}

type MessageKind string

const (
	MessageNotice          MessageKind = "notice"
	MessageAnnouncement    MessageKind = "announcement"
	MessageRequest         MessageKind = "request"
	MessageDecisionRequest MessageKind = "decision_request"
	MessageHandoffOffer    MessageKind = "handoff_offer"
	MessageSystem          MessageKind = "system"
)

type MessageUrgency string

const (
	UrgencyNormal   MessageUrgency = "normal"
	UrgencyHigh     MessageUrgency = "high"
	UrgencyCritical MessageUrgency = "critical"
)

type AckPolicy string

const (
	AckPolicyNone         AckPolicy = "none"
	AckPolicyEachRequired AckPolicy = "each_required"
	AckPolicyQuorum       AckPolicy = "quorum"
)

type AudienceSelectorKind string

const (
	AudienceUser             AudienceSelectorKind = "user"
	AudienceUserGroup        AudienceSelectorKind = "user_group"
	AudienceAgent            AudienceSelectorKind = "agent"
	AudienceAgentGroup       AudienceSelectorKind = "agent_group"
	AudienceSession          AudienceSelectorKind = "session"
	AudienceSubscribers      AudienceSelectorKind = "subscribers"
	AudienceWorkspaceMembers AudienceSelectorKind = "workspace_members"
)

type AudienceSelector struct {
	Kind       AudienceSelectorKind `json:"kind"`
	Ref        string               `json:"ref,omitempty"`
	Required   bool                 `json:"required"`
	WakePolicy WakePolicy           `json:"wake_policy"`
}

type RecipientKind string

const (
	RecipientUser    RecipientKind = "user"
	RecipientAgent   RecipientKind = "agent"
	RecipientSession RecipientKind = "session"
)

type RecipientRef struct {
	Kind RecipientKind `json:"kind"`
	Ref  string        `json:"ref"`
}

type CommunicationActorKind string

const (
	ActorUser    CommunicationActorKind = "user"
	ActorAgent   CommunicationActorKind = "agent"
	ActorSession CommunicationActorKind = "session"
	ActorSystem  CommunicationActorKind = "system"
)

type CommunicationActorRef struct {
	Kind CommunicationActorKind `json:"kind"`
	Ref  string                 `json:"ref"`
}

type AudienceCausalKind string

const (
	CausalDirect          AudienceCausalKind = "direct"
	CausalUserGroup       AudienceCausalKind = "user_group"
	CausalAgentGroup      AudienceCausalKind = "agent_group"
	CausalWorkspaceMember AudienceCausalKind = "workspace_member"
	CausalSubscriber      AudienceCausalKind = "subscriber"
)

type RouteReason string

type MailboxKind string

const (
	MailboxPersonal MailboxKind = "personal"
	MailboxChannel  MailboxKind = "channel"
)

type CursorBarrierCause string

const (
	BarrierNotYetAvailable      CursorBarrierCause = "not_yet_available"
	BarrierTemporarilyInvisible CursorBarrierCause = "temporarily_invisible"
)

type DecisionRequestState string

const (
	DecisionPending  DecisionRequestState = "pending"
	DecisionAccepted DecisionRequestState = "accepted"
	DecisionBlocked  DecisionRequestState = "blocked"
	DecisionResolved DecisionRequestState = "resolved"
	DecisionRejected DecisionRequestState = "rejected"
	DecisionCanceled DecisionRequestState = "canceled"
	DecisionExpired  DecisionRequestState = "expired"
)

type HandoffState string

const (
	HandoffOffered   HandoffState = "offered"
	HandoffAccepted  HandoffState = "accepted"
	HandoffRejected  HandoffState = "rejected"
	HandoffWithdrawn HandoffState = "withdrawn"
	HandoffExpired   HandoffState = "expired"
)

// Channel is the root of the K3 communication authority plane.
type Channel struct {
	MutableCommunicationEntity
	Slug                 string             `json:"slug"`
	Name                 string             `json:"name"`
	Description          string             `json:"description,omitempty"`
	Kind                 ChannelKind        `json:"kind"`
	State                ChannelState       `json:"state"`
	Sensitivity          ChannelSensitivity `json:"sensitivity"`
	ContentProtection    ContentProtection  `json:"content_protection"`
	ProtectionGeneration int64              `json:"protection_generation"`
	DefaultAckPolicy     AckPolicy          `json:"default_ack_policy"`
	DefaultAckTimeoutMS  int64              `json:"default_ack_timeout_ms"`
	DefaultWake          WakePolicy         `json:"default_wake"`
	RetentionPolicyRef   string             `json:"retention_policy_ref,omitempty"`
	MaxFanout            int64              `json:"max_fanout"`
	MaxAutomationDepth   int64              `json:"max_automation_depth"`
	ACLRevision          int64              `json:"acl_revision"`
	RouteRevision        int64              `json:"route_revision"`
	SubscriptionRevision int64              `json:"subscription_revision"`
}

type ChannelGrant struct {
	MutableCommunicationEntity
	ChannelID    model.ID                `json:"channel_id"`
	Subject      CommunicationSubjectRef `json:"subject"`
	Generation   int64                   `json:"generation"`
	CanRead      bool                    `json:"can_read"`
	CanWrite     bool                    `json:"can_write"`
	CanAdmin     bool                    `json:"can_admin"`
	State        ChannelGrantState       `json:"state"`
	GrantedBy    CommunicationActorRef   `json:"granted_by"`
	RevokedBy    *CommunicationActorRef  `json:"revoked_by,omitempty"`
	ExpiresAt    *time.Time              `json:"expires_at,omitempty"`
	SupersedesID model.ID                `json:"supersedes_id,omitempty"`
}

type InboxCursor struct {
	MutableCommunicationEntity
	Reader      RecipientRef `json:"reader"`
	MailboxKind MailboxKind  `json:"mailbox_kind"`
	MailboxRef  string       `json:"mailbox_ref"`
	LastSeenSeq int64        `json:"last_seen_seq"`
	LastSeenAt  time.Time    `json:"last_seen_at"`
	FilterHash  []byte       `json:"filter_hash"`
}

// InboxCursorReceiptProjection is the closed response body retained for one
// durable cursor advance. It carries no token, authority detail or content.
type InboxCursorReceiptProjection struct {
	LastSeenSeq       int64              `json:"last_seen_seq"`
	BarrierDeliveryID model.ID           `json:"barrier_delivery_id,omitempty"`
	BarrierReason     CursorBarrierCause `json:"barrier_reason,omitempty"`
}

// CommunicationCommandResponseProjection is the closed, non-sensitive shape
// retained by an idempotency receipt. Human content and ProtectedPayload have
// no field in this type.
type CommunicationCommandResponseProjection struct {
	IDs         map[string]model.ID           `json:"ids,omitempty"`
	Version     int64                         `json:"version,omitempty"`
	State       string                        `json:"state,omitempty"`
	Counts      map[string]int64              `json:"counts,omitempty"`
	Digests     map[string][]byte             `json:"digests,omitempty"`
	InboxCursor *InboxCursorReceiptProjection `json:"inbox_cursor,omitempty"`
}

// CommunicationPrincipal is constructed from core auth state, never from a
// request body. AgentExternalID is intentionally not called AgentRef: core auth
// carries an external identity string, which must be resolved to a canonical K3
// recipient through an authoritative tri-state lookup before persistence.
type CommunicationPrincipal struct {
	UserID             model.ID `json:"-"`
	AgentExternalID    string   `json:"-"`
	SessionID          string   `json:"-"`
	SessionRunRef      string   `json:"-"`
	SessionFence       int64    `json:"-"`
	SessionWorkspaceID model.ID `json:"-"`
	PurposeRestricted  bool     `json:"-"`
	System             bool     `json:"-"`
	SystemActorRef     string   `json:"-"`
	SystemGrantAgentID model.ID `json:"-"`
}

// DirectoryScopeRef is derived by the service from the tenant-bound Channel or
// resource. In particular, workspace_members cannot be resolved from a tenant
// alone, and neither value is accepted from a command body.
type DirectoryScopeRef struct {
	TenantID    model.TenantID `json:"tenant_id"`
	WorkspaceID model.ID       `json:"workspace_id"`
}

type DirectorySnapshot struct {
	Scope         DirectoryScopeRef              `json:"scope"`
	Epoch         int64                          `json:"epoch"`
	Selectors     []AudienceSelector             `json:"selectors"`
	Recipients    []RecipientSnapshot            `json:"recipients"`
	Contributions []ResolvedAudienceContribution `json:"contributions"`
	RosterHash    []byte                         `json:"roster_hash"`
	ObservedAt    time.Time                      `json:"observed_at"`
	FreshUntil    time.Time                      `json:"fresh_until"`
}

type RecipientSnapshot struct {
	Scope          DirectoryScopeRef                `json:"scope"`
	Recipient      RecipientRef                     `json:"recipient"`
	RecipientEpoch int64                            `json:"recipient_epoch"`
	DirectoryEpoch int64                            `json:"directory_epoch"`
	Eligible       bool                             `json:"eligible"`
	Tombstone      *store.DirectoryTombstoneWitness `json:"tombstone,omitempty"`
}

type PrincipalResolutionOutcome string

const (
	PrincipalResolved PrincipalResolutionOutcome = "resolved"
	PrincipalNotFound PrincipalResolutionOutcome = "not_found"
	PrincipalUnknown  PrincipalResolutionOutcome = "unknown"
)

// PrincipalResolution is the authoritative tri-state bridge from core auth's
// external AgentIdentity to a canonical K3 recipient. It never relabels the
// external string itself as an Identity or Agent UUID.
type PrincipalResolution struct {
	Outcome    PrincipalResolutionOutcome `json:"outcome"`
	Code       string                     `json:"code"`
	Scope      DirectoryScopeRef          `json:"scope"`
	Principal  CommunicationPrincipal     `json:"-"`
	Recipient  *RecipientSnapshot         `json:"recipient,omitempty"`
	ObservedAt time.Time                  `json:"observed_at"`
	FreshUntil time.Time                  `json:"fresh_until"`
}

// ResolvedAudienceContribution preserves the selector-to-recipient arc and its
// authoritative directory fact before routing adds route/subscription
// provenance. A deduplicated recipient list alone cannot construct the
// append-only MessageAudienceRecipient rows.
type ResolvedAudienceContribution struct {
	SelectorOrdinal        int64                       `json:"selector_ordinal"`
	Selector               AudienceSelector            `json:"selector"`
	Recipient              RecipientSnapshot           `json:"recipient"`
	Required               bool                        `json:"required"`
	WakePolicy             WakePolicy                  `json:"wake_policy"`
	RouteReasons           []RouteReason               `json:"route_reasons"`
	RouteRuleID            model.ID                    `json:"route_rule_id,omitempty"`
	RouteRuleGeneration    int64                       `json:"route_rule_generation,omitempty"`
	CausalKind             AudienceCausalKind          `json:"causal_kind"`
	CausalRef              string                      `json:"causal_ref"`
	CausalFact             *store.AuthorizationFactRef `json:"causal_fact,omitempty"`
	ObservedSessionSID     string                      `json:"observed_session_sid,omitempty"`
	ObservedClaimFence     int64                       `json:"observed_claim_fence,omitempty"`
	OriginalSubscriber     *CommunicationSubjectRef    `json:"original_subscriber,omitempty"`
	SubscriptionID         model.ID                    `json:"subscription_id,omitempty"`
	SubscriptionGeneration int64                       `json:"subscription_generation,omitempty"`
}

// PublicationAudienceRequest binds the richer publication resolver to the
// exact Channel revisions observed by the service. The normative directory
// resolver remains available below for callers which do not own sessions
// subscription state.
type PublicationAudienceRequest struct {
	Scope                DirectoryScopeRef      `json:"scope"`
	ChannelID            model.ID               `json:"channel_id"`
	ChannelACLRevision   int64                  `json:"channel_acl_revision"`
	RouteRevision        int64                  `json:"route_revision"`
	SubscriptionRevision int64                  `json:"subscription_revision"`
	MessageKind          MessageKind            `json:"message_kind"`
	Urgency              MessageUrgency         `json:"urgency"`
	Sender               CommunicationActorRef  `json:"sender"`
	SourceKind           ChannelRouteSourceKind `json:"source_kind"`
	EventType            string                 `json:"event_type,omitempty"`
	LabelsJSON           json.RawMessage        `json:"labels_json,omitempty"`
	LabelsHash           []byte                 `json:"labels_hash,omitempty"`
	MentionedRecipients  []RecipientRef         `json:"mentioned_recipients,omitempty"`
	ChannelDefaultWake   WakePolicy             `json:"channel_default_wake"`
	ContentProtection    ContentProtection      `json:"content_protection"`
	ProtectionGeneration int64                  `json:"protection_generation"`
	RequestedAt          time.Time              `json:"requested_at"`
	Selectors            []AudienceSelector     `json:"selectors"`
}

// PublicationAudienceAttestation is the server-authored proof that the rich
// subscriber/route expansion was produced from one exact request and snapshot.
// Callers cannot freely choose effective required, wake or route provenance.
type PublicationAudienceAttestation struct {
	Scope          DirectoryScopeRef `json:"scope"`
	DirectoryEpoch int64             `json:"directory_epoch"`
	RequestHash    []byte            `json:"request_hash"`
	SnapshotHash   []byte            `json:"snapshot_hash"`
	ObservedAt     time.Time         `json:"observed_at"`
	FreshUntil     time.Time         `json:"fresh_until"`
	Evidence       AuthorityEvidence `json:"evidence"`
}

type EntityRef struct {
	TenantID    model.TenantID `json:"tenant_id"`
	Kind        model.Kind     `json:"kind"`
	ID          model.ID       `json:"id"`
	WorkspaceID model.ID       `json:"workspace_id"`
}

type ReadOutcome string

const (
	ReadAllow   ReadOutcome = "ALLOW"
	ReadDeny    ReadOutcome = "DENY"
	ReadUnknown ReadOutcome = "UNKNOWN"
)

// CommunicationOperation is the server-selected action presented to core.
// The entity kind plus this closed verb identifies the specific core
// permission; clients cannot downgrade a write to a read check.
type CommunicationOperation string

const (
	CommunicationRead                 CommunicationOperation = "read"
	CommunicationDeliveryWrite        CommunicationOperation = "sessions:delivery:write"
	CommunicationDeliveryAdmin        CommunicationOperation = "sessions:delivery:admin"
	CommunicationDecisionRequestWrite CommunicationOperation = "sessions:decision-request:write"
	CommunicationMessageSend          CommunicationOperation = "sessions:message-send:write"
	CommunicationHandoffResponse      CommunicationOperation = "sessions:handoff-response:write"
	CommunicationChannelWrite         CommunicationOperation = "sessions:channel:write"
	CommunicationChannelAdmin         CommunicationOperation = "sessions:channel:admin"
)

// ReadWitness contains only evidence a core-side adapter can produce without
// importing or reading the sessions namespace. Sessions composes it with the
// current ChannelGrant, recipient guard and audience causality.
type ReadWitness struct {
	Outcome        ReadOutcome                  `json:"outcome"`
	Code           string                       `json:"code"`
	Entity         EntityRef                    `json:"entity"`
	Operation      CommunicationOperation       `json:"operation"`
	Principal      CommunicationPrincipal       `json:"-"`
	ObservedAt     time.Time                    `json:"observed_at"`
	FreshUntil     time.Time                    `json:"fresh_until"`
	CorePermission AuthorityEvidence            `json:"core_permission"`
	ResourceGuard  AuthorityEvidence            `json:"resource_guard"`
	ForbidAbsence  AuthorityEvidence            `json:"forbid_absence"`
	Facts          []store.AuthorizationFactRef `json:"facts"`
	EvidenceRef    string                       `json:"evidence_ref,omitempty"`
}

type DirectorySnapshotResolver interface {
	ResolveAudience(context.Context, DirectoryScopeRef, []AudienceSelector) (DirectorySnapshot, error)
	ResolveRecipient(context.Context, DirectoryScopeRef, RecipientRef) (RecipientSnapshot, error)
	ResolvePrincipal(context.Context, DirectoryScopeRef, CommunicationPrincipal) (PrincipalResolution, error)
}

// PublicationAudienceAttestor composes core directory resolution with the
// Channel-local subscription snapshot. DirectorySnapshotResolver deliberately
// cannot expand subscribers because core neither owns ChannelID nor its
// subscription revision.
type PublicationAudienceAttestor interface {
	AttestPublicationAudience(context.Context, PublicationAudienceRequest) (
		DirectorySnapshot, PublicationAudienceAttestation, error)
}

// ChannelGrantSubjectClosureResolver is the server-only bridge from an auth
// principal to its current direct/group/session ChannelGrant subjects. WP-2
// must provide it; callers never assemble the subject closure from body data.
type ChannelGrantSubjectClosureResolver interface {
	ResolveChannelGrantSubjects(context.Context, DirectoryScopeRef, CommunicationPrincipal) (
		ChannelGrantSubjectClosure, error)
}

type CoreEntityReadAuthorizer interface {
	AuthorizeEntityRead(context.Context, CommunicationPrincipal, EntityRef) (ReadWitness, error)
}

// CoreEntityOperationAuthorizer is the optional action-aware companion for
// writes such as Ack/seen/handoff response. It does not replace the normative
// core-only read port above.
type CoreEntityOperationAuthorizer interface {
	AuthorizeEntityOperation(context.Context, CommunicationPrincipal, EntityRef, CommunicationOperation) (ReadWitness, error)
}

type CommunicationContentSealer interface {
	Seal(context.Context, ContentAAD, []byte) ([]byte, string, error)
	Open(context.Context, ContentAAD, []byte, string) ([]byte, error)
	Digest(context.Context, ContentAAD, []byte) ([]byte, string, error)
	VerifyDigest(context.Context, ContentAAD, []byte, []byte, string) (bool, error)
}

var (
	ErrInvalidCommunicationModel      = errors.New("invalid communication model")
	ErrInvalidCommunicationTransition = errors.New("invalid communication transition")
	ErrCommunicationTerminal          = errors.New("communication entity is terminal")
	ErrCommunicationEvidenceUnknown   = errors.New("communication evidence unavailable")
	ErrCommunicationSnapshotStale     = errors.New("communication authority snapshot stale")
	ErrCommunicationForbidden         = errors.New("communication authority denied")
	ErrCommunicationAdmissionRequired = fmt.Errorf("%w: tenant admission required", ErrCommunicationForbidden)
	ErrCommunicationNotFound          = errors.New("communication principal not found")
	// ErrCommunicationPlanChanged is the optimistic apply precondition. It is
	// deliberately distinct from store.ErrConflict: a stale semantic plan maps to
	// HTTP 412, while an idempotency key rebound to different intent remains 409.
	ErrCommunicationPlanChanged = errors.New("communication publish plan changed")
)

// communicationFault is a communication refusal with what was wrong in it. detail names a
// field or a rule of the request and never quotes stored content.
type communicationFault struct {
	base   error
	detail string
}

func (e *communicationFault) Error() string { return e.base.Error() + ": " + e.detail }
func (e *communicationFault) Unwrap() error { return e.base }

func communicationError(base error, format string, args ...any) error {
	return &communicationFault{base: base, detail: fmt.Sprintf(format, args...)}
}

func oneOf[T ~string](value T, allowed ...T) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func (v ChannelKind) Valid() bool {
	return oneOf(v, ChannelCoordination, ChannelWork, ChannelIncident, ChannelAnnouncement, ChannelPrivate)
}

func (v ChannelState) Valid() bool { return oneOf(v, ChannelActive, ChannelArchived) }

func (v ChannelSensitivity) Valid() bool {
	return oneOf(v, ChannelInternal, ChannelRestricted)
}

func (v ContentProtection) Valid() bool {
	return oneOf(v, ContentProtectionStorage, ContentProtectionApplicationSealed)
}

func (v CommunicationSubjectKind) Valid() bool {
	return oneOf(v, SubjectUser, SubjectUserGroup, SubjectAgent, SubjectAgentGroup, SubjectSession)
}

func (v ChannelGrantState) Valid() bool {
	return oneOf(v, ChannelGrantActive, ChannelGrantRevoked, ChannelGrantExpired)
}

func (v WakePolicy) Valid() bool { return oneOf(v, WakeNone, WakePrimary, WakeAll, WakeInherit) }

func (v ChannelSubscriptionState) Valid() bool {
	return oneOf(v, SubscriptionActive, SubscriptionPaused, SubscriptionRevoked)
}

func (v ChannelRouteSourceKind) Valid() bool {
	return oneOf(v, RouteSourceUserMessage, RouteSourceWorkEvent, RouteSourceSystemEvent, RouteSourceProtocol)
}

func (v CommunicationEndpointState) Valid() bool {
	return oneOf(v, EndpointActive, EndpointStale, EndpointDisabled)
}

func (v MessageContentBlockKind) Valid() bool {
	return oneOf(v, ContentBlockText, ContentBlockReference, ContentBlockStatus, ContentBlockActionRef)
}

func (v TextFormat) Valid() bool { return oneOf(v, TextPlain, TextMarkdown) }

func (v MessageKind) Valid() bool {
	return oneOf(v, MessageNotice, MessageAnnouncement, MessageRequest, MessageDecisionRequest,
		MessageHandoffOffer, MessageSystem)
}

func (v MessageUrgency) Valid() bool { return oneOf(v, UrgencyNormal, UrgencyHigh, UrgencyCritical) }

func (v AckPolicy) Valid() bool {
	return oneOf(v, AckPolicyNone, AckPolicyEachRequired, AckPolicyQuorum)
}

func (v AudienceSelectorKind) Valid() bool {
	return oneOf(v, AudienceUser, AudienceUserGroup, AudienceAgent, AudienceAgentGroup, AudienceSession,
		AudienceSubscribers, AudienceWorkspaceMembers)
}

func (v RecipientKind) Valid() bool { return oneOf(v, RecipientUser, RecipientAgent, RecipientSession) }

func (v CommunicationActorKind) Valid() bool {
	return oneOf(v, ActorUser, ActorAgent, ActorSession, ActorSystem)
}

func (v AudienceCausalKind) Valid() bool {
	return oneOf(v, CausalDirect, CausalUserGroup, CausalAgentGroup, CausalWorkspaceMember,
		CausalSubscriber)
}

func (v MailboxKind) Valid() bool { return oneOf(v, MailboxPersonal, MailboxChannel) }

func (v CursorBarrierCause) Valid() bool {
	return oneOf(v, BarrierNotYetAvailable, BarrierTemporarilyInvisible)
}

func (v DecisionRequestState) Valid() bool {
	return oneOf(v, DecisionPending, DecisionAccepted, DecisionBlocked, DecisionResolved, DecisionRejected,
		DecisionCanceled, DecisionExpired)
}

func (v HandoffState) Valid() bool {
	return oneOf(v, HandoffOffered, HandoffAccepted, HandoffRejected, HandoffWithdrawn, HandoffExpired)
}

func (v ReadOutcome) Valid() bool { return oneOf(v, ReadAllow, ReadDeny, ReadUnknown) }

func (v CommunicationOperation) Valid() bool {
	return oneOf(v, CommunicationRead, CommunicationDeliveryWrite, CommunicationDeliveryAdmin,
		CommunicationDecisionRequestWrite, CommunicationMessageSend, CommunicationHandoffResponse,
		CommunicationChannelWrite, CommunicationChannelAdmin)
}

func (v PrincipalResolutionOutcome) Valid() bool {
	return oneOf(v, PrincipalResolved, PrincipalNotFound, PrincipalUnknown)
}

func validCanonicalCommunicationID(id model.ID) bool {
	raw := id.String()
	parsed, err := uuid.Parse(raw)
	return err == nil && parsed.String() == raw && parsed.Version() == uuid.Version(7) &&
		parsed.Variant() == uuid.RFC4122
}

// validCanonicalCommunicationSID is deliberately stricter than the legacy K2
// SID parser: K3 references may only carry the canonical osn_<UUIDv7> form.
// This keeps opaque provider/session strings and older UUID variants out of
// authority-bearing communication rows.
func validCanonicalCommunicationSID(sid string) bool {
	const prefix = "osn_"
	if !strings.HasPrefix(sid, prefix) || len(sid) != len(prefix)+36 {
		return false
	}
	return validCanonicalCommunicationID(model.ID(strings.TrimPrefix(sid, prefix)))
}

func validCanonicalCommunicationTenant(tenant model.TenantID) bool {
	return validCanonicalCommunicationID(model.ID(tenant)) && tenant != model.SystemTenantID
}

func validateCommunicationEntity(entity CommunicationEntity) error {
	if !validCanonicalCommunicationID(entity.ID) || !validCanonicalCommunicationTenant(entity.TenantID) ||
		!validCanonicalCommunicationID(entity.WorkspaceID) || entity.Version < 1 || entity.CreatedAt.IsZero() {
		return communicationError(ErrInvalidCommunicationModel, "invalid entity identity or lineage")
	}
	return nil
}

func validateMutableCommunicationEntity(entity MutableCommunicationEntity) error {
	if err := validateCommunicationEntity(entity.CommunicationEntity); err != nil {
		return err
	}
	if entity.UpdatedAt.IsZero() || entity.UpdatedAt.Before(entity.CreatedAt) {
		return communicationError(ErrInvalidCommunicationModel, "invalid mutable timestamps")
	}
	return nil
}

func validateOpaqueRef(ref string) bool {
	return boundedText(ref, 1, 512) && strings.TrimSpace(ref) == ref &&
		!strings.ContainsAny(ref, "\x00\r\n")
}

func (r CommunicationSubjectRef) Validate() error {
	if !r.Kind.Valid() {
		return communicationError(ErrInvalidCommunicationModel, "unknown subject kind %q", r.Kind)
	}
	if r.Kind == SubjectSession {
		if !validCanonicalCommunicationSID(r.Ref) {
			return communicationError(ErrInvalidCommunicationModel, "a session ref must be its full id, osn_ and a UUID")
		}
		return nil
	}
	if !validCanonicalCommunicationID(model.ID(r.Ref)) {
		return communicationError(ErrInvalidCommunicationModel, "a ref must be the id of a person, an agent or a group, a UUID without a prefix")
	}
	return nil
}

func (r RecipientRef) Validate() error {
	if !r.Kind.Valid() {
		return communicationError(ErrInvalidCommunicationModel, "unknown recipient kind %q", r.Kind)
	}
	if r.Kind == RecipientSession {
		if !validCanonicalCommunicationSID(r.Ref) {
			return communicationError(ErrInvalidCommunicationModel, "a session ref must be its full id, osn_ and a UUID")
		}
		return nil
	}
	if !validCanonicalCommunicationID(model.ID(r.Ref)) {
		return communicationError(ErrInvalidCommunicationModel, "a recipient ref must be the id of a person or an agent, a UUID without a prefix")
	}
	return nil
}

func (r CommunicationActorRef) Validate() error {
	if !r.Kind.Valid() {
		return communicationError(ErrInvalidCommunicationModel, "unknown actor kind %q", r.Kind)
	}
	switch r.Kind {
	case ActorSession:
		if !validCanonicalCommunicationSID(r.Ref) {
			return communicationError(ErrInvalidCommunicationModel, "non-canonical session actor")
		}
	case ActorSystem:
		if !validateOpaqueRef(r.Ref) {
			return communicationError(ErrInvalidCommunicationModel, "invalid system actor")
		}
	default:
		if !validCanonicalCommunicationID(model.ID(r.Ref)) {
			return communicationError(ErrInvalidCommunicationModel, "non-canonical actor ref")
		}
	}
	return nil
}

func (s AudienceSelector) Validate() error {
	if !s.Kind.Valid() || !s.WakePolicy.Valid() || s.WakePolicy == WakeInherit {
		return communicationError(ErrInvalidCommunicationModel, "invalid audience selector vocabulary")
	}
	switch s.Kind {
	case AudienceSubscribers, AudienceWorkspaceMembers:
		if s.Ref != "" {
			return communicationError(ErrInvalidCommunicationModel, "selector %q cannot carry ref", s.Kind)
		}
	case AudienceSession:
		if !validCanonicalCommunicationSID(s.Ref) {
			return communicationError(ErrInvalidCommunicationModel, "non-canonical session selector")
		}
	default:
		if !validCanonicalCommunicationID(model.ID(s.Ref)) {
			return communicationError(ErrInvalidCommunicationModel, "non-canonical selector ref")
		}
	}
	return nil
}

func (s DirectoryScopeRef) Validate() error {
	if !validCanonicalCommunicationTenant(s.TenantID) || !validCanonicalCommunicationID(s.WorkspaceID) {
		return communicationError(ErrInvalidCommunicationModel, "invalid server-derived directory scope")
	}
	return nil
}

type CommunicationReasonContent struct {
	Code       string             `json:"code"`
	Text       string             `json:"text,omitempty"`
	References []ContentReference `json:"references,omitempty"`
}

type DecisionChoice struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type DecisionRequestContent struct {
	Question string           `json:"question"`
	Choices  []DecisionChoice `json:"choices"`
}

type DecisionResponseContent struct {
	ChoiceKey string                     `json:"choice_key,omitempty"`
	Reason    CommunicationReasonContent `json:"reason"`
}

// HandoffContent is the protected body of a Handoff. Branch and SHA are optional and
// name where the handed-over work is in git: the receiver may open a worktree at them
// (runtime_worktree.go). They are labels the sender wrote, never a command: git decides
// what they mean when a person uses them. omitempty keeps the canonical bytes, and so
// the stored digest, of every handoff that names neither exactly as they were.
type HandoffContent struct {
	Summary      string             `json:"summary"`
	NextAction   string             `json:"next_action"`
	Risk         string             `json:"risk,omitempty"`
	Branch       string             `json:"branch,omitempty"`
	SHA          string             `json:"sha,omitempty"`
	ArtifactRefs []ContentReference `json:"artifact_refs,omitempty"`
}

func ValidateChannel(channel Channel) error {
	if err := validateMutableCommunicationEntity(channel.MutableCommunicationEntity); err != nil {
		return err
	}
	switch {
	case !boundedToken(channel.Slug, 128):
		return communicationError(ErrInvalidCommunicationModel, "slug must be 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or a digit")
	case !boundedText(channel.Name, 1, 256):
		return communicationError(ErrInvalidCommunicationModel, "name must be 1 to 256 bytes")
	case channel.Description != "" && !boundedText(channel.Description, 1, 4096):
		return communicationError(ErrInvalidCommunicationModel, "description must be at most 4096 bytes")
	case !channel.Kind.Valid():
		return communicationError(ErrInvalidCommunicationModel, "kind must be coordination, work, incident, announcement or private")
	case channel.MaxFanout < 1:
		return communicationError(ErrInvalidCommunicationModel, "max_fanout must be 1 or more")
	case channel.MaxAutomationDepth < 0:
		return communicationError(ErrInvalidCommunicationModel, "max_automation_depth must be 0 or more")
	}
	if !channel.Kind.Valid() || !channel.State.Valid() || !channel.Sensitivity.Valid() ||
		!channel.ContentProtection.Valid() || channel.ProtectionGeneration < 1 ||
		!channel.DefaultAckPolicy.Valid() || !channel.DefaultWake.Valid() || channel.DefaultWake == WakeInherit ||
		channel.MaxFanout < 1 || channel.MaxAutomationDepth < 0 || channel.ACLRevision < 1 ||
		channel.RouteRevision < 1 || channel.SubscriptionRevision < 1 ||
		(channel.RetentionPolicyRef != "" && !validateOpaqueRef(channel.RetentionPolicyRef)) {
		return communicationError(ErrInvalidCommunicationModel, "invalid Channel shape")
	}
	if channel.Sensitivity == ChannelRestricted &&
		channel.ContentProtection != ContentProtectionApplicationSealed {
		return communicationError(ErrInvalidCommunicationModel, "a restricted channel needs content_protection application_sealed")
	}
	if (channel.DefaultAckPolicy == AckPolicyNone) != (channel.DefaultAckTimeoutMS == 0) ||
		channel.DefaultAckTimeoutMS < 0 {
		return communicationError(ErrInvalidCommunicationModel, "default_ack_timeout_ms must be above 0 when default_ack_policy asks for an acknowledgement, and 0 when it is none")
	}
	return nil
}

// ValidateChannelUpdate closes the one-way privacy transitions. Historical
// messages retain their creation generation; this validator is for the Channel
// update CAS itself, not for reopening old carriers.
func ValidateChannelUpdate(before, after Channel) error {
	if err := ValidateChannel(before); err != nil {
		return err
	}
	if err := ValidateChannel(after); err != nil {
		return err
	}
	if after.ID != before.ID || after.TenantID != before.TenantID ||
		after.WorkspaceID != before.WorkspaceID || after.CreatedAt != before.CreatedAt ||
		after.Version != before.Version+1 || after.UpdatedAt.Before(before.UpdatedAt) ||
		after.Slug != before.Slug || after.Kind != before.Kind ||
		after.ACLRevision < before.ACLRevision || after.RouteRevision < before.RouteRevision ||
		after.SubscriptionRevision < before.SubscriptionRevision {
		return communicationError(ErrInvalidCommunicationModel, "Channel update crosses immutable lineage")
	}
	if before.State == ChannelArchived && after.State != before.State {
		return communicationError(ErrCommunicationTerminal, "archived Channel changed")
	}
	if before.State != after.State {
		if _, err := NextChannelState(before.State, after.State); err != nil {
			return err
		}
	}
	protectionChanged := before.Sensitivity != after.Sensitivity ||
		before.ContentProtection != after.ContentProtection
	if before.Sensitivity == ChannelRestricted && after.Sensitivity != ChannelRestricted {
		return communicationError(ErrInvalidCommunicationTransition, "a restricted channel cannot become internal again")
	}
	if before.ContentProtection == ContentProtectionApplicationSealed &&
		after.ContentProtection != ContentProtectionApplicationSealed {
		return communicationError(ErrInvalidCommunicationTransition, "sealed content protection cannot be turned off")
	}
	wantGeneration := before.ProtectionGeneration
	if protectionChanged {
		wantGeneration++
	}
	if after.ProtectionGeneration != wantGeneration {
		return communicationError(ErrInvalidCommunicationModel, "Channel protection generation mismatch")
	}
	return nil
}

func ValidateChannelGrant(grant ChannelGrant) error {
	if err := validateMutableCommunicationEntity(grant.MutableCommunicationEntity); err != nil {
		return err
	}
	if err := grant.Subject.Validate(); err != nil {
		return err
	}
	switch {
	case !grant.CanRead && !grant.CanWrite && !grant.CanAdmin:
		return communicationError(ErrInvalidCommunicationModel, "a grant needs at least one of can_read, can_write or can_admin")
	case grant.ExpiresAt != nil && !grant.ExpiresAt.After(grant.CreatedAt):
		return communicationError(ErrInvalidCommunicationModel, "a grant's expires_at must be in the future")
	}
	if !validCanonicalCommunicationID(grant.ChannelID) || grant.Generation < 1 ||
		!grant.State.Valid() || grant.GrantedBy.Validate() != nil ||
		(grant.SupersedesID != "" && (!validCanonicalCommunicationID(grant.SupersedesID) ||
			grant.SupersedesID == grant.ID)) ||
		((grant.Generation == 1) != (grant.SupersedesID == "")) {
		return communicationError(ErrInvalidCommunicationModel, "invalid ChannelGrant shape")
	}
	if (grant.State == ChannelGrantRevoked) != (grant.RevokedBy != nil) ||
		(grant.RevokedBy != nil && grant.RevokedBy.Validate() != nil) {
		return communicationError(ErrInvalidCommunicationModel, "invalid ChannelGrant terminal evidence")
	}
	if grant.State == ChannelGrantExpired &&
		(grant.ExpiresAt == nil || grant.UpdatedAt.Before(*grant.ExpiresAt)) {
		return communicationError(ErrInvalidCommunicationModel, "expired ChannelGrant lacks elapsed expiry")
	}
	return nil
}

type DecisionTransition string

const (
	DecisionAccept  DecisionTransition = "accept"
	DecisionBlock   DecisionTransition = "block"
	DecisionResolve DecisionTransition = "resolve"
	DecisionReject  DecisionTransition = "reject"
	DecisionCancel  DecisionTransition = "cancel"
	DecisionExpire  DecisionTransition = "expire"
)

type HandoffTransition string

const (
	HandoffAccept   HandoffTransition = "accept"
	HandoffReject   HandoffTransition = "reject"
	HandoffWithdraw HandoffTransition = "withdraw"
	HandoffExpire   HandoffTransition = "expire"
)

func NextChannelState(current, target ChannelState) (ChannelState, error) {
	if !current.Valid() || !target.Valid() {
		return "", communicationError(ErrInvalidCommunicationModel, "invalid Channel state")
	}
	if current == ChannelArchived {
		return "", communicationError(ErrCommunicationTerminal, "Channel archived")
	}
	if target != ChannelArchived {
		return "", communicationError(ErrInvalidCommunicationTransition, "Channel active to %s", target)
	}
	return target, nil
}

type AuthorityEvidence struct {
	Verdict     AssessmentVerdict `json:"verdict"`
	Code        string            `json:"code"`
	EvidenceRef string            `json:"evidence_ref,omitempty"`
}

type ChannelGrantSubjectClosure struct {
	Scope          DirectoryScopeRef         `json:"scope"`
	Principal      CommunicationPrincipal    `json:"-"`
	DirectoryEpoch int64                     `json:"directory_epoch"`
	Outcome        ReadOutcome               `json:"outcome"`
	Code           string                    `json:"code"`
	Subjects       []CommunicationSubjectRef `json:"subjects"`
	ObservedAt     time.Time                 `json:"observed_at"`
	FreshUntil     time.Time                 `json:"fresh_until"`
	EvidenceRef    string                    `json:"evidence_ref"`
}

// CommunicationSessionRecipientWitness is the typed, payload-free projection
// the composition root's K3 directory adapter consumes to decide whether a
// communication-session recipient is a live principal of one workspace. It
// carries the exact identity tuple (SID, Claim fence, workspace, operated run
// and its agent attribution) and nothing else: no holder, no token, no run
// payload. The session plane owns every fact in it; cmd never reads the claim,
// alias or run tables directly.
type CommunicationSessionRecipientWitness struct {
	// SID is the canonical session id the witness describes.
	SID string
	// Found is true when the sid names a canonical identity that was NOT merged
	// away. A merged sid is deliberately reported absent: a K3 recipient is an
	// exact identity, and answering as the surviving session would deliver to a
	// recipient the sender never named.
	Found bool
	// WorkspaceEligible is true when the identity's effective workspace equals
	// the requested one (an unscoped identity resolves to the tenant default).
	WorkspaceEligible bool
	// Active is true when a live Claim exists at observation time.
	Active bool
	// Fence is the live Claim's fence; zero when Active is false.
	Fence int64
	// ClaimExpiresAt is the live lease deadline; zero when Active is false.
	ClaimExpiresAt time.Time
	// RunRef is the operated run this session was resolved from, or empty when
	// the plane did not launch it or the operated alias is ambiguous.
	RunRef string
	// AgentRef is the run's authenticated agent attribution (the identity's
	// stable external id), or empty when RunRef is empty or the run carries none.
	AgentRef string
	// ObservedAt is the module clock instant of the observation.
	ObservedAt time.Time
}

// These two private ports retain the exact core resolver/authorizer pair without
// widening either interface. The existing core Authenticator and Authorizer
// satisfy both ports directly, and the bundle is indivisible: binding it with
// either half missing stores nil. Startup, readiness and operation admission
// validate both ports so an empty exported value cannot count as bound.
//
// This comment used to end "does not make them a readiness term or route traffic
// through them". BOTH HALVES OF THAT ARE NOW FALSE, and they stopped being true
// at different moments:
//   - traffic: Ack already routes through the binder
//     (bindCurrentCommunicationRequestAuthority in communication_ack_service.go)
//     and so does the batch path (communication_authority_batch.go).
//   - readiness: as of 2026-08-26 this bundle IS the PermissionsReady term (see
//     communication_readiness.go), because the two CoreEntity* ports cannot
//     authorize faithfully from a CommunicationPrincipal alone -- it carries no
//     role, no membership and no AAL, and rbacAllows needs the roles.
//
// The stale half survived two readings of this file. A contradiction dies in the
// commit that creates it, not in a later one.
type communicationPrincipalAuthorityResolver interface {
	ResolvePrincipalScope(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error)
}

type communicationAuthorizationEvidenceSource interface {
	AuthorizeEvidence(context.Context, auth.Request) auth.AuthorizationEvidence
}

// communicationRequestAuthoritySources is an indivisible late-bound pair. A
// single bundle pointer prevents a rebind from retaining one half of an older
// resolver/source combination.
type communicationRequestAuthoritySources struct {
	resolver communicationPrincipalAuthorityResolver
	source   communicationAuthorizationEvidenceSource
}

func (s *communicationRequestAuthoritySources) bound() bool {
	return s != nil && communicationPortBound(s.resolver) && communicationPortBound(s.source)
}

// NewCommunicationRequestAuthority retains the resolver/authorizer as an
// indivisible value. Either half absent (including typed nil) returns nil.
func NewCommunicationRequestAuthority(resolver communicationPrincipalAuthorityResolver,
	source communicationAuthorizationEvidenceSource) *CommunicationRequestAuthority {
	if !communicationPortBound(resolver) || !communicationPortBound(source) {
		return nil
	}
	return &communicationRequestAuthoritySources{resolver: resolver, source: source}
}

// CommunicationRequestAuthority is the indivisible resolver/authorizer value.
// Build it with NewCommunicationRequestAuthority; its ports stay private.
type CommunicationRequestAuthority = communicationRequestAuthoritySources

// CommunicationStoreReadinessWitness is the narrow boundary for K3's store
// phase. True means the composition root has proved the complete schema,
// directory epoch, writer-control, tombstone and invariant posture. The module
// cannot derive that proof from an individual repository.
type CommunicationStoreReadinessWitness interface {
	CommunicationStoreReady(context.Context) (bool, error)
}

// CommunicationContentSealerReadinessWitness proves that the bound sealer's
// immutable key snapshot passed its constructor self-test. The witness must be
// implemented by the same object as CommunicationContentSealer; a port without
// this companion proof keeps K3 OFF.
type CommunicationContentSealerReadinessWitness interface {
	CommunicationContentSealerReady(context.Context) (bool, error)
}

// CommunicationPumpReadinessWitness is WP-3's narrow proof that the pump is
// composed and may participate in K3. A nil or false witness keeps handlers and
// credential activation OFF, and the pump itself must not claim work.
type CommunicationPumpReadinessWitness interface {
	CommunicationPumpReady(context.Context) (bool, error)
}

// CommunicationReadinessDependency is a closed diagnostic vocabulary. It is
// safe to expose because it contains no provider, key or directory details.
type CommunicationReadinessDependency string

const (
	CommunicationReadinessStore       CommunicationReadinessDependency = "store"
	CommunicationReadinessIssuer      CommunicationReadinessDependency = "issuer"
	CommunicationReadinessSealer      CommunicationReadinessDependency = "sealer"
	CommunicationReadinessResolver    CommunicationReadinessDependency = "resolver"
	CommunicationReadinessPermissions CommunicationReadinessDependency = "permissions"
	CommunicationReadinessPump        CommunicationReadinessDependency = "pump"
)

var communicationReadinessDependencyOrder = [...]CommunicationReadinessDependency{
	CommunicationReadinessStore,
	CommunicationReadinessIssuer,
	CommunicationReadinessSealer,
	CommunicationReadinessResolver,
	CommunicationReadinessPermissions,
	CommunicationReadinessPump,
}

// CommunicationReadinessComponents records each term of the effective K3
// conjunction. Keeping every term explicit prevents a new port from being
// silently treated as implied by schema or by the credential issuer.
type CommunicationReadinessComponents struct {
	StoreReady       bool `json:"store_ready"`
	IssuerReady      bool `json:"issuer_ready"`
	SealerReady      bool `json:"sealer_ready"`
	ResolverReady    bool `json:"resolver_ready"`
	PermissionsReady bool `json:"permissions_ready"`
	PumpReady        bool `json:"pump_ready"`
}

func (c CommunicationReadinessComponents) ready(dependency CommunicationReadinessDependency) bool {
	switch dependency {
	case CommunicationReadinessStore:
		return c.StoreReady
	case CommunicationReadinessIssuer:
		return c.IssuerReady
	case CommunicationReadinessSealer:
		return c.SealerReady
	case CommunicationReadinessResolver:
		return c.ResolverReady
	case CommunicationReadinessPermissions:
		return c.PermissionsReady
	case CommunicationReadinessPump:
		return c.PumpReady
	default:
		return false
	}
}

// CommunicationReadiness is the typed two-phase result consumed by future WP-2
// handlers and WP-3's pump. Any non-ready result is UNKNOWN/503, never a policy
// denial and never permission to issue a communication-session credential.
type CommunicationReadiness struct {
	Verdict          AssessmentVerdict                  `json:"verdict"`
	Code             string                             `json:"code"`
	Effective        bool                               `json:"effective"`
	StoreReady       bool                               `json:"store_ready"`
	CompositionReady bool                               `json:"composition_ready"`
	Components       CommunicationReadinessComponents   `json:"components"`
	Missing          []CommunicationReadinessDependency `json:"missing,omitempty"`
	Unavailable      []CommunicationReadinessDependency `json:"unavailable,omitempty"`
}

// EvaluateCommunicationReadiness samples every dynamic witness, then evaluates
// the complete conjunction. It never enables runtime credentials as a side
// effect; activation remains an explicit later rollout action.
func (m *Module) EvaluateCommunicationReadiness(ctx context.Context) (CommunicationReadiness, error) {
	components := CommunicationReadinessComponents{
		IssuerReady: communicationPortBound(m.rt.CommunicationSessionCreds),
		ResolverReady: communicationPortBound(m.CommunicationDirectoryResolver) &&
			communicationPortBound(m.CommunicationAudienceAttestor) &&
			communicationPortBound(m.CommunicationGrantClosure),
		// The term watches the DIRECT BINDER, not the two CoreEntity* ports.
		// Adjudicated 2026-08-26 on a measurement taken here, and the reason is
		// that those ports CANNOT authorize faithfully: AuthorizeEntityRead and
		// AuthorizeEntityOperation receive a CommunicationPrincipal, which carries
		// identity and nothing else -- no role, no membership, no AAL, no CredID --
		// while Authorizer.Authorize decides through rbacAllows, which needs the
		// roles. An adapter would have to rebuild a principal with no roles (denies
		// everything) or invent the missing attributes (grants too much), and it
		// would also have to INVENT the AAL: evaluated at AAL1 it under-permits a
		// session that did step up, at AAL3 it over-permits one that did not.
		//
		// The bundle is faithful: it resolves the REAL principal from its
		// PrincipalRef (ResolvePrincipalScope) and asks the same authorizer that
		// gates the rest of the product. Its bound check verifies both
		// ports, including empty values supplied directly in Dependencies.
		//
		// The two ports are NOT deleted: they remain an optional seam for an
		// external PDP that authorizes by identity attributes, which is the only
		// thing their signature supports. They are simply out of this term.
		PermissionsReady: communicationPermissionsReady(m.Permissions()) &&
			m.CommunicationAuthority.bound(),
	}

	var unavailable []CommunicationReadinessDependency
	var witnessErrors []error
	if communicationPortBound(m.CommunicationStoreReadiness) {
		ready, err := m.CommunicationStoreReadiness.CommunicationStoreReady(ctx)
		components.StoreReady = ready && err == nil
		if err != nil {
			unavailable = append(unavailable, CommunicationReadinessStore)
			witnessErrors = append(witnessErrors, fmt.Errorf("communication store readiness: %w", err))
		}
	}
	if communicationPortBound(m.CommunicationSealer) {
		sealerReadiness, ok := m.CommunicationSealer.(CommunicationContentSealerReadinessWitness)
		if ok && communicationPortBound(sealerReadiness) {
			ready, err := sealerReadiness.CommunicationContentSealerReady(ctx)
			components.SealerReady = ready && err == nil
			if err != nil {
				unavailable = append(unavailable, CommunicationReadinessSealer)
				witnessErrors = append(witnessErrors,
					fmt.Errorf("communication content sealer readiness: %w", err))
			}
		}
	}
	if communicationPortBound(m.CommunicationPumpReadiness) {
		ready, err := m.CommunicationPumpReadiness.CommunicationPumpReady(ctx)
		components.PumpReady = ready && err == nil
		if err != nil {
			unavailable = append(unavailable, CommunicationReadinessPump)
			witnessErrors = append(witnessErrors, fmt.Errorf("communication pump readiness: %w", err))
		}
	}

	result := evaluateCommunicationReadiness(components)
	result.Unavailable = unavailable
	if len(unavailable) != 0 {
		result.Code = "communication_readiness_unavailable"
	}
	return result, errors.Join(witnessErrors...)
}

func evaluateCommunicationReadiness(components CommunicationReadinessComponents) CommunicationReadiness {
	result := CommunicationReadiness{
		Verdict:    VerdictUnknown,
		Code:       "communication_not_ready",
		StoreReady: components.StoreReady,
		Components: components,
		Missing:    make([]CommunicationReadinessDependency, 0),
	}
	for _, dependency := range communicationReadinessDependencyOrder {
		if !components.ready(dependency) {
			result.Missing = append(result.Missing, dependency)
		}
	}
	result.CompositionReady = components.IssuerReady &&
		components.SealerReady &&
		components.ResolverReady &&
		components.PermissionsReady &&
		components.PumpReady
	result.Effective = result.StoreReady && result.CompositionReady
	if result.Effective {
		result.Verdict = VerdictClean
		result.Code = "communication_ready"
	}
	return result
}

// communicationPortBound also rejects an interface containing a typed nil.
// Late binding a typed nil must never turn an absent dependency into readiness.
func communicationPortBound(port any) bool {
	if port == nil {
		return false
	}
	value := reflect.ValueOf(port)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return !value.IsNil()
	default:
		return true
	}
}

// communicationRecordReader accepts only the engine-neutral Record types
// documented by model.Record. It deliberately does not use the permissive
// Record getters: a NULL, missing column, or driver-shaped value must not be
// silently converted to a domain zero value.
type communicationRecordReader struct {
	kind model.Kind
	rec  model.Record
	err  error
}

func newCommunicationRecordReader(kind model.Kind, rec model.Record) *communicationRecordReader {
	return &communicationRecordReader{kind: kind, rec: rec}
}

func (r *communicationRecordReader) fail(col, format string, args ...any) {
	if r.err != nil {
		return
	}
	detail := fmt.Sprintf(format, args...)
	r.err = communicationError(ErrInvalidCommunicationModel,
		"%s persistence column %q %s", r.kind, col, detail)
}

func (r *communicationRecordReader) required(col string) any {
	if r.err != nil {
		return nil
	}
	value, ok := r.rec[col]
	if !ok || value == nil {
		r.fail(col, "is required")
		return nil
	}
	return value
}

func (r *communicationRecordReader) isNull(col string) bool {
	value, ok := r.rec[col]
	if !ok {
		r.fail(col, "is missing")
		return true
	}
	return value == nil
}

func (r *communicationRecordReader) text(col string) string {
	value := r.required(col)
	if r.err != nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		r.fail(col, "has type %T, want string", value)
		return ""
	}
	return text
}

func (r *communicationRecordReader) optionalText(col string) string {
	if r.err != nil || r.isNull(col) {
		return ""
	}
	value := r.rec[col]
	text, ok := value.(string)
	if !ok {
		r.fail(col, "has type %T, want string or NULL", value)
		return ""
	}
	if text == "" {
		r.fail(col, "stores an empty string instead of NULL")
		return ""
	}
	return text
}

func (r *communicationRecordReader) integer(col string) int64 {
	value := r.required(col)
	if r.err != nil {
		return 0
	}
	integer, ok := value.(int64)
	if !ok {
		r.fail(col, "has type %T, want int64", value)
		return 0
	}
	return integer
}

func (r *communicationRecordReader) boolean(col string) bool {
	value := r.required(col)
	if r.err != nil {
		return false
	}
	boolean, ok := value.(bool)
	if !ok {
		r.fail(col, "has type %T, want bool", value)
		return false
	}
	return boolean
}

func cloneCommunicationBytes(value []byte) []byte { //nolint:unused // used by modules/sessions/communication_binding_codec.go (//go:build enterprise)
	if value == nil {
		return nil
	}
	return bytes.Clone(value)
}

func (r *communicationRecordReader) bytes(col string) []byte { //nolint:unused // used by modules/sessions/communication_ack_apply.go (//go:build enterprise)
	value := r.required(col)
	if r.err != nil {
		return nil
	}
	raw, ok := value.([]byte)
	if !ok {
		r.fail(col, "has type %T, want []byte", value)
		return nil
	}
	return cloneCommunicationBytes(raw)
}

func (r *communicationRecordReader) timestamp(col string) time.Time {
	text := r.text(col)
	if r.err != nil {
		return time.Time{}
	}
	stamp, err := model.ParseTimestamp(text)
	if err != nil || model.NewTimestamp(stamp.Time()).String() != text {
		r.fail(col, "is not a canonical timestamp")
		return time.Time{}
	}
	return stamp.Time()
}

func (r *communicationRecordReader) optionalTimestamp(col string) *time.Time {
	if r.err != nil || r.isNull(col) {
		return nil
	}
	value := r.rec[col]
	text, ok := value.(string)
	if !ok {
		r.fail(col, "has type %T, want timestamp string or NULL", value)
		return nil
	}
	stamp, err := model.ParseTimestamp(text)
	if err != nil || model.NewTimestamp(stamp.Time()).String() != text {
		r.fail(col, "is not a canonical timestamp")
		return nil
	}
	parsed := stamp.Time()
	return &parsed
}

func (r *communicationRecordReader) id(col string) model.ID {
	value := model.ID(r.text(col))
	if r.err == nil && !validCanonicalCommunicationID(value) {
		r.fail(col, "is not a canonical UUIDv7")
		return ""
	}
	return value
}

func (r *communicationRecordReader) optionalID(col string) model.ID {
	text := r.optionalText(col)
	if r.err != nil || text == "" {
		return ""
	}
	value := model.ID(text)
	if !validCanonicalCommunicationID(value) {
		r.fail(col, "is not a canonical UUIDv7")
		return ""
	}
	return value
}

func (r *communicationRecordReader) tenantID(col string) model.TenantID {
	value := model.TenantID(r.text(col))
	if r.err == nil && !validCanonicalCommunicationTenant(value) {
		r.fail(col, "is not a canonical tenant UUIDv7")
		return ""
	}
	return value
}

func (r *communicationRecordReader) mutableEntity() MutableCommunicationEntity {
	return MutableCommunicationEntity{
		CommunicationEntity: CommunicationEntity{
			ID: r.id(model.ColID), TenantID: r.tenantID(model.ColTenantID),
			WorkspaceID: r.id(colWorkWorkspaceID), Version: r.integer(model.ColVersion),
			CreatedAt: r.timestamp(model.ColCreatedAt),
		},
		UpdatedAt: r.timestamp(model.ColUpdatedAt),
	}
}

func mutableCommunicationRecord(entity MutableCommunicationEntity) model.Record {
	return model.Record{
		model.ColID: entity.ID.String(), model.ColTenantID: entity.TenantID.String(),
		colWorkWorkspaceID: entity.WorkspaceID.String(), model.ColVersion: entity.Version,
		model.ColCreatedAt: model.NewTimestamp(entity.CreatedAt).String(),
		model.ColUpdatedAt: model.NewTimestamp(entity.UpdatedAt).String(),
	}
}

func optionalCommunicationText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func optionalCommunicationID(value model.ID) any {
	if value.IsZero() {
		return nil
	}
	return value.String()
}

func optionalCommunicationTimestamp(value *time.Time) any {
	if value == nil {
		return nil
	}
	return model.NewTimestamp(*value).String()
}

func encodeCommunicationSubject(rec model.Record, kindCol, refCol string, value CommunicationSubjectRef) {
	rec[kindCol] = string(value.Kind)
	rec[refCol] = value.Ref
}

func decodeCommunicationSubject(
	reader *communicationRecordReader,
	kindCol, refCol string,
) CommunicationSubjectRef {
	return CommunicationSubjectRef{
		Kind: CommunicationSubjectKind(reader.text(kindCol)), Ref: reader.text(refCol),
	}
}

func encodeCommunicationActor(rec model.Record, kindCol, refCol string, value CommunicationActorRef) {
	rec[kindCol] = string(value.Kind)
	rec[refCol] = value.Ref
}

func decodeCommunicationActor(
	reader *communicationRecordReader,
	kindCol, refCol string,
) CommunicationActorRef {
	return CommunicationActorRef{
		Kind: CommunicationActorKind(reader.text(kindCol)), Ref: reader.text(refCol),
	}
}

func encodeOptionalCommunicationActor(
	rec model.Record,
	kindCol, refCol string,
	value *CommunicationActorRef,
) {
	if value == nil {
		rec[kindCol], rec[refCol] = nil, nil
		return
	}
	encodeCommunicationActor(rec, kindCol, refCol, *value)
}

func decodeOptionalCommunicationActor(
	reader *communicationRecordReader,
	kindCol, refCol string,
) *CommunicationActorRef {
	kindNull, refNull := reader.isNull(kindCol), reader.isNull(refCol)
	if kindNull != refNull {
		reader.fail(kindCol, "does not share NULL state with %q", refCol)
		return nil
	}
	if kindNull {
		return nil
	}
	value := decodeCommunicationActor(reader, kindCol, refCol)
	return &value
}

func wrapCommunicationCodecError(direction string, kind model.Kind, err error) error {
	return fmt.Errorf("%s %s persistence record: %w", direction, kind, err)
}

func channelToRecord(channel Channel) (model.Record, error) {
	if err := ValidateChannel(channel); err != nil {
		return nil, wrapCommunicationCodecError("encode", channelKind, err)
	}
	rec := mutableCommunicationRecord(channel.MutableCommunicationEntity)
	rec[colCommSlug] = channel.Slug
	rec[colCommName] = channel.Name
	rec[colCommDescription] = optionalCommunicationText(channel.Description)
	rec[colCommKind] = string(channel.Kind)
	rec[colCommState] = string(channel.State)
	rec[colCommSensitivity] = string(channel.Sensitivity)
	rec[colCommContentProtection] = string(channel.ContentProtection)
	rec[colCommProtectionGeneration] = channel.ProtectionGeneration
	rec[colCommDefaultAckPolicy] = string(channel.DefaultAckPolicy)
	rec[colCommDefaultAckTimeoutMS] = channel.DefaultAckTimeoutMS
	rec[colCommDefaultWake] = string(channel.DefaultWake)
	rec[colCommRetentionPolicyRef] = optionalCommunicationText(channel.RetentionPolicyRef)
	rec[colCommMaxFanout] = channel.MaxFanout
	rec[colCommMaxAutomationDepth] = channel.MaxAutomationDepth
	rec[colCommACLRevision] = channel.ACLRevision
	rec[colCommRouteRevision] = channel.RouteRevision
	rec[colCommSubscriptionRevision] = channel.SubscriptionRevision
	return rec, nil
}

func channelFromRecord(rec model.Record) (Channel, error) {
	reader := newCommunicationRecordReader(channelKind, rec)
	channel := Channel{
		MutableCommunicationEntity: reader.mutableEntity(),
		Slug:                       reader.text(colCommSlug), Name: reader.text(colCommName),
		Description: reader.optionalText(colCommDescription),
		Kind:        ChannelKind(reader.text(colCommKind)), State: ChannelState(reader.text(colCommState)),
		Sensitivity:          ChannelSensitivity(reader.text(colCommSensitivity)),
		ContentProtection:    ContentProtection(reader.text(colCommContentProtection)),
		ProtectionGeneration: reader.integer(colCommProtectionGeneration),
		DefaultAckPolicy:     AckPolicy(reader.text(colCommDefaultAckPolicy)),
		DefaultAckTimeoutMS:  reader.integer(colCommDefaultAckTimeoutMS),
		DefaultWake:          WakePolicy(reader.text(colCommDefaultWake)),
		RetentionPolicyRef:   reader.optionalText(colCommRetentionPolicyRef),
		MaxFanout:            reader.integer(colCommMaxFanout),
		MaxAutomationDepth:   reader.integer(colCommMaxAutomationDepth),
		ACLRevision:          reader.integer(colCommACLRevision), RouteRevision: reader.integer(colCommRouteRevision),
		SubscriptionRevision: reader.integer(colCommSubscriptionRevision),
	}
	if reader.err != nil {
		return Channel{}, wrapCommunicationCodecError("decode", channelKind, reader.err)
	}
	if err := ValidateChannel(channel); err != nil {
		return Channel{}, wrapCommunicationCodecError("decode", channelKind, err)
	}
	return channel, nil
}

func channelGrantToRecord(grant ChannelGrant) (model.Record, error) {
	if err := ValidateChannelGrant(grant); err != nil {
		return nil, wrapCommunicationCodecError("encode", channelGrantKind, err)
	}
	rec := mutableCommunicationRecord(grant.MutableCommunicationEntity)
	rec[colCommChannelID] = grant.ChannelID.String()
	encodeCommunicationSubject(rec, colCommSubjectKind, colCommSubjectRef, grant.Subject)
	rec[colCommGeneration] = grant.Generation
	rec[colCommCanRead], rec[colCommCanWrite], rec[colCommCanAdmin] = grant.CanRead, grant.CanWrite, grant.CanAdmin
	rec[colCommState] = string(grant.State)
	encodeCommunicationActor(rec, colCommGrantedByKind, colCommGrantedByRef, grant.GrantedBy)
	encodeOptionalCommunicationActor(rec, colCommRevokedByKind, colCommRevokedByRef, grant.RevokedBy)
	rec[colCommExpiresAt] = optionalCommunicationTimestamp(grant.ExpiresAt)
	rec[colCommSupersedesID] = optionalCommunicationID(grant.SupersedesID)
	return rec, nil
}

func channelGrantFromRecord(rec model.Record) (ChannelGrant, error) {
	reader := newCommunicationRecordReader(channelGrantKind, rec)
	grant := ChannelGrant{
		MutableCommunicationEntity: reader.mutableEntity(), ChannelID: reader.id(colCommChannelID),
		Subject:    decodeCommunicationSubject(reader, colCommSubjectKind, colCommSubjectRef),
		Generation: reader.integer(colCommGeneration), CanRead: reader.boolean(colCommCanRead),
		CanWrite: reader.boolean(colCommCanWrite), CanAdmin: reader.boolean(colCommCanAdmin),
		State:     ChannelGrantState(reader.text(colCommState)),
		GrantedBy: decodeCommunicationActor(reader, colCommGrantedByKind, colCommGrantedByRef),
		RevokedBy: decodeOptionalCommunicationActor(reader, colCommRevokedByKind, colCommRevokedByRef),
		ExpiresAt: reader.optionalTimestamp(colCommExpiresAt), SupersedesID: reader.optionalID(colCommSupersedesID),
	}
	if reader.err != nil {
		return ChannelGrant{}, wrapCommunicationCodecError("decode", channelGrantKind, reader.err)
	}
	if err := ValidateChannelGrant(grant); err != nil {
		return ChannelGrant{}, wrapCommunicationCodecError("decode", channelGrantKind, err)
	}
	return grant, nil
}

const (
	communicationCursorTokenPrefix  = "c2v1"                                     //nolint:unused // used by modules/sessions/communication_channel_administration_navigation_test.go (//go:build enterprise)
	communicationCursorTokenVersion = 1                                          //nolint:unused // used by modules/sessions/communication_cursor_token.go (//go:build enterprise)
	communicationCursorTokenDomain  = "olivares.sessions.inbox.cursor.c2.v1\x00" //nolint:unused // used by modules/sessions/communication_cursor_token.go (//go:build enterprise)

	communicationCursorTokenTTL       = 5 * time.Minute                                                 //nolint:unused // used by modules/sessions/communication_channel_administration_navigation.go (//go:build enterprise)
	communicationCursorTokenClockSkew = 30 * time.Second                                                //nolint:unused // used by modules/sessions/communication_channel_administration_navigation.go (//go:build enterprise)
	communicationCursorTokenReserve   = communicationCursorTokenTTL + communicationCursorTokenClockSkew //nolint:unused // used by modules/sessions/communication_channel_administration_navigation.go (//go:build enterprise)

	communicationCursorTokenMinKeyBytes = sha256.Size
	communicationCursorTokenMaxKeyBytes = 4096
	communicationCursorTokenMaxKeys     = 32
	communicationCursorTokenMaxKIDBytes = 64
	communicationCursorTokenMaxJSON     = 1024
	communicationCursorTokenMaxBytes    = 2048

	communicationCursorTokenReaderKind  = RecipientUser   //nolint:unused // used by modules/sessions/communication_cursor_keyring.go (//go:build enterprise)
	communicationCursorTokenMailboxKind = MailboxPersonal //nolint:unused // used by modules/sessions/communication_cursor_keyring.go (//go:build enterprise)
)

var (
	errCommunicationCursorTokenInvalid = errors.New( //nolint:unused // used by modules/sessions/communication_channel_administration_navigation_test.go (//go:build enterprise)
		"sessions: invalid communication cursor token",
	)
	errCommunicationCursorTokenExpired = fmt.Errorf( //nolint:unused // used by modules/sessions/communication_channel_administration_navigation.go (//go:build enterprise)
		"%w: expired",
		errCommunicationCursorTokenInvalid,
	)
	errCommunicationCursorTokenUnavailable = errors.New(
		"sessions: communication cursor token keyring unavailable",
	)
)

// communicationCursorTokenKeyring has one current signing key and a bounded
// verification set. Rotation constructs a new snapshot that signs with the new
// KID while retaining old keys for at least the token TTL plus clock skew.
type communicationCursorTokenKeyring struct {
	signingKID string
	keys       map[string][]byte
}

func (r *communicationCursorTokenKeyring) validate() error {
	if r == nil || !validCommunicationCursorTokenKID(r.signingKID) ||
		len(r.keys) == 0 || len(r.keys) > communicationCursorTokenMaxKeys {
		return communicationCursorTokenUnavailable("keyring is not configured")
	}
	for kid, key := range r.keys {
		if !validCommunicationCursorTokenKID(kid) ||
			len(key) < communicationCursorTokenMinKeyBytes ||
			len(key) > communicationCursorTokenMaxKeyBytes {
			return communicationCursorTokenUnavailable("verification key is unavailable")
		}
	}
	if _, present := r.keys[r.signingKID]; !present {
		return communicationCursorTokenUnavailable("current signing key is unavailable")
	}
	return nil
}

func validCommunicationCursorTokenKID(kid string) bool {
	if len(kid) == 0 || len(kid) > communicationCursorTokenMaxKIDBytes {
		return false
	}
	for i := range len(kid) {
		c := kid[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func communicationCursorTokenUnavailable(reason string) error {
	return fmt.Errorf("%w: %s", errCommunicationCursorTokenUnavailable, reason)
}

// CommunicationCursorTokenKeyring is the immutable verification snapshot the
// composition root binds after loading operator custody. It is the ONLY public
// handle to the private c2v1 keyring: it exposes key identifiers and a
// self-test, never key bytes. The C2 cursor service consumes it through
// Module.communicationCursorTokenKeyring once the route owner mounts it.
type CommunicationCursorTokenKeyring struct {
	inner *communicationCursorTokenKeyring //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
}

// CommunicationCursorTokenKeyringBound reports whether a valid cursor key
// snapshot is bound. It is the readiness fact the composition root logs; it
// exposes no identifier and no material.
func (m *Module) CommunicationCursorTokenKeyringBound() bool {
	return m != nil && m.CursorKeyring != nil && m.CursorKeyring.validate() == nil
}

// CursorTokenKeys is an opaque, validated cursor-key snapshot. Obtain it through
// CommunicationCursorTokenKeyring.Snapshot; key material stays private.
type CursorTokenKeys = communicationCursorTokenKeyring

// communicationNoStoreRegistrar mounts every route handed to it through the
// engine's no-store capability, leaving the registration call shape untouched.
type communicationNoStoreRegistrar struct {
	api.RouteRegistrar
	noStore api.NoStoreRouteRegistrar
}

// communicationNoStoreRoutes returns reg wrapped when it carries the capability,
// and reg itself when it does not.
//
// ⛔ THE FALLBACK IS SAFE HERE, AND THAT IS NOT TRUE OF EVERY OPTIONAL CAPABILITY.
// api.HandlePolicy forbids falling back to Handle because dropping it would drop
// the AAL floor, the Cedar action, the scoped-grant requirement and the row
// lineage: the route would SERVE under weaker authorization. This capability
// carries no authorization term at all — it declares one response header — so a
// registrar without it mounts the identical route with the identical admission and
// the only thing lost is a cache directive. Both in-tree registrars implement it,
// and the HTTP battery asserts the header on real refusals, so a real regression
// to the fallback is a red test rather than a silent downgrade.
func communicationNoStoreRoutes(reg api.RouteRegistrar) api.RouteRegistrar {
	noStore, capable := reg.(api.NoStoreRouteRegistrar)
	if !capable {
		return reg
	}
	return communicationNoStoreRegistrar{RouteRegistrar: reg, noStore: noStore}
}

func (r communicationNoStoreRegistrar) Handle(
	method, pattern string, perm auth.Permission, handler api.ModuleHandler,
) {
	r.noStore.HandleNoStore(method, pattern, perm, handler)
}

func (r communicationNoStoreRegistrar) HandleEntity(
	method, pattern string, perm auth.Permission, ref api.EntityRef, handler api.ModuleHandler,
) {
	r.noStore.HandleEntityNoStore(method, pattern, perm, ref, handler)
}

// SetWorkOutboxNudge registers the wake-up of this module's outbox pump (C2 item
// 5): the composition root (boot) registers it once per engine, and nil withdraws
// it. A mutation that inserted a work-outbox row calls it once that mutation has
// committed (tenantCommunicationData.Mutate), so a fresh event drains promptly
// instead of waiting out the safety cadence. It is never called at the insert:
// the drain it wakes runs in its own transaction, cannot see an uncommitted row
// under read committed isolation and would idle with the row left pending.
// It belongs to the module, never to the process: with one process-wide slot, a
// second engine in the same process (the cmd/olivares tests run many) took the
// wake-up, and the first engine's rows waited for its 5 minute safety tick.
func (m *Module) SetWorkOutboxNudge(fn func()) {
	m.workOutboxNudge.Store(fn)
}

// WorkOutboxNudgeRegistered reports whether this module's pump has a nudge
// registered. The boot-failure regression (cmd/olivares) reads it to prove a
// failed boot withdrew the callback its pump registered.
func (m *Module) WorkOutboxNudgeRegistered() bool {
	fn, _ := m.workOutboxNudge.Load().(func())
	return fn != nil
}

func communicationTransactionUnavailable(capability string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: %s", errCommunicationTransactionUnavailable, capability)
	}
	return fmt.Errorf("%w: %s: %w", errCommunicationTransactionUnavailable, capability, cause)
}

// DirectNoticePublishCommand is the deliberately narrow first WP-2 write
// vertical. Tenant, workspace and sender are server-authored arguments to the
// service and have no representation in this command body.
type DirectNoticePublishCommand struct {
	ChannelID        model.ID              `json:"channel_id"`
	Recipient        RecipientRef          `json:"recipient"`
	Content          MessageContent        `json:"content"`
	Urgency          MessageUrgency        `json:"urgency,omitempty"`
	AvailableAt      string                `json:"available_at,omitempty"`
	IdempotencyKey   string                `json:"-"`
	ExpectedPlanHash string                `json:"-"`
	HTTPMethod       string                `json:"-"`
	CommandScope     string                `json:"-"`
	sender           CommunicationActorRef //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	senderResolution *PrincipalResolution  //nolint:unused // used by modules/sessions/communication_publish.go (//go:build enterprise)
}

// DecisionRequestResponseCommand is the caller-authored portion of one
// DecisionRequest transition. Carrier IDs, actor, accepted delivery, response
// ID and any WorkDecision ID are always server-authored.
type DecisionRequestResponseCommand struct {
	Transition        DecisionTransition      `json:"transition"`
	Response          DecisionResponseContent `json:"response"`
	BlockerWorkItemID model.ID                `json:"blocker_work_item_id,omitempty"`
	IfMatch           string                  `json:"-"`
	IdempotencyKey    string                  `json:"-"`
}

// HandoffResponseCommand is the target-authored accept/reject transition.
// Withdrawal and expiry use separate owner and worker seams, so their local
// actor constraints cannot be confused with target response authority.
type HandoffResponseCommand struct {
	Transition     HandoffTransition           `json:"transition"`
	Reason         *CommunicationReasonContent `json:"reason,omitempty"`
	IfMatch        string                      `json:"-"`
	IdempotencyKey string                      `json:"-"`
}

// WorkItemHandoffOfferCommand creates the governed handoff carrier and offered
// Handoff in one transaction. Sender, tenant and workspace remain exclusively
// server-derived from the authenticated request and stored Channel.
type WorkItemHandoffOfferCommand struct {
	ChannelID          model.ID       `json:"channel_id"`
	WorkItemID         model.ID       `json:"work_item_id"`
	Recipient          RecipientRef   `json:"recipient"`
	Content            HandoffContent `json:"handoff"`
	AckDeadline        time.Time      `json:"ack_deadline"`
	ExpectedOwnerEpoch int64          `json:"expected_owner_epoch,omitempty"`
	IfMatch            string         `json:"-"`
	IdempotencyKey     string         `json:"-"`
}

const (
	communicationGuardWorkspaceInitializerKey = "sessions.communication_guard.v1"
	communicationGuardWorkspacePageSize       = 128
)

type communicationGuardBootstrapScope interface {
	Tenant() model.TenantID
	store.TransactionClock
	store.TransactionLocker
	GuardRepository() (store.GenericRepo, error)
	Source(model.Kind) (communicationGuardSourceReader, error)
}

type communicationGuardSourceReader interface {
	List(context.Context, model.Query) ([]model.Record, model.Page, error)
}

type communicationGuardReconciliationData interface {
	listWorkspacePage(
		context.Context, model.TenantID, model.Query,
	) ([]model.Workspace, model.Page, error)
	mutateWorkspace(
		context.Context,
		model.TenantID,
		model.ID,
		func(communicationGuardBootstrapScope) error,
	) error
}

// errCommunicationTransactionUnavailable is the stable deny-closed sentinel
// for a missing WP2 transaction capability. It also unwraps to the public
// communication evidence sentinel so later service/API classification cannot
// mistake an incomplete store seam for a business denial.
var errCommunicationTransactionUnavailable = fmt.Errorf(
	"%w: communication transaction infrastructure unavailable",
	ErrCommunicationEvidenceUnknown,
)

func (m *Module) useCommunicationRequestAuthoritySources(resolver communicationPrincipalAuthorityResolver,
	source communicationAuthorizationEvidenceSource) {
	m.CommunicationAuthority = NewCommunicationRequestAuthority(resolver, source)
}

type ChannelGrantInput struct {
	Subject   CommunicationSubjectRef `json:"subject"`
	CanRead   bool                    `json:"can_read"`
	CanWrite  bool                    `json:"can_write"`
	CanAdmin  bool                    `json:"can_admin"`
	ExpiresAt *time.Time              `json:"expires_at,omitempty"`
}
