// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The protocol binding, interrupt, subscription and replay tables of the channels, declared
// in every build beside the channel tables (communication_schema.go): a binary swap finds
// every table, and only the licensed build carries the services that write them.

const (
	protocolBindingSpecKind model.Kind = "sessions.communication_binding_spec"
	protocolBindingKind     model.Kind = "sessions.communication_binding"

	protocolBindingSpecTable = "sessions_communication_binding_spec"
	protocolBindingTable     = "sessions_communication_binding"
)

const (
	colBindingKey                  = "binding_key"
	colBindingProtocol             = "protocol"
	colBindingProtocolVersion      = "protocol_version"
	colBindingDirection            = "direction"
	colBindingLocalKind            = "local_kind"
	colBindingLocalSelectorJSON    = "local_selector_json"
	colBindingPeerAuthority        = "peer_authority"
	colBindingRemoteResourceKind   = "remote_resource_kind"
	colBindingRemoteResourceRef    = "remote_resource_ref"
	colBindingMappingSchema        = "mapping_schema"
	colBindingMappingJSON          = "mapping_json"
	colBindingMappingHash          = "mapping_hash"
	colBindingKnownLossesJSON      = "known_losses_json"
	colBindingLossesHash           = "losses_hash"
	colBindingRuleRefsJSON         = "rule_refs_json"
	colBindingPermissionProfileRef = "permission_profile_ref"
	colBindingCurrencyPolicy       = "currency_policy"
	colBindingValidationVerdict    = "validation_verdict"
	colBindingValidationCode       = "validation_code"
	colBindingValidatedAt          = "validated_at"
	colBindingState                = "state"
	colBindingActiveSlot           = "active_slot"
	colBindingSpecHash             = "spec_hash"
	colBindingPlanHash             = "plan_hash"
	colBindingCommandKeyHash       = "command_key_hash"
	colBindingRequestHash          = "request_hash"
)

const (
	colBindingSpecID             = "binding_spec_id"
	colBindingSpecGeneration     = "binding_spec_generation"
	colBindingPinnedSpecHash     = "pinned_spec_hash"
	colBindingPinnedMappingHash  = "pinned_mapping_hash"
	colBindingPinnedLossesHash   = "pinned_losses_hash"
	colBindingAttemptID          = "attempt_id"
	colBindingDispatchKeyHash    = "dispatch_key_hash"
	colBindingReservationHash    = "reservation_hash"
	colBindingSyntheticSID       = "synthetic_sid"
	colBindingOwnerEpoch         = "owner_epoch"
	colBindingLeaseFence         = "lease_fence"
	colBindingOwnerDigest        = "owner_digest"
	colBindingExternalKind       = "external_kind"
	colBindingExternalID         = "external_id"
	colBindingExternalMessageID  = "external_message_id"
	colBindingContextID          = "context_id"
	colBindingLocalState         = "local_state"
	colBindingRemoteState        = "remote_state"
	colBindingRemoteRevision     = "remote_revision"
	colBindingObservationVerdict = "observation_verdict"
	colBindingObservationCode    = "observation_code"
	colBindingLastObservedAt     = "last_observed_at"
	colBindingDetailHash         = "detail_hash"
	colBindingCurrentTTLMs       = "current_ttl_ms"
	colBindingCurrentPollMs      = "current_poll_interval_ms"
	colBindingTerminal           = "terminal"
	colBindingExternalActiveSlot = "external_active_slot"
	colBindingLastUpdateHash     = "last_update_hash"
	colBindingCancelRequested    = "cancel_requested"
	colBindingCancelRequestedAt  = "cancel_requested_at"
	colBindingCancelReasonCode   = "cancel_reason_code"
	colBindingCancelKeyHash      = "cancel_key_hash"
	colBindingMCPTaskJSON        = "mcp_task_json"
	colBindingMCPTaskHash        = "mcp_task_hash"
	colBindingLastCommandID      = "last_command_id"
	colBindingLastEventID        = "last_event_id"
	colBindingLastEventSeq       = "last_event_seq"
)

// registerProtocolBindingSchema is an additive K5 expansion. The descriptors
// create two new tables; no prior migration or K3 table is rewritten.
func (m *Module) registerProtocolBindingSchema(reg store.ExtensionRegistry) error {
	descriptors := []model.EntityDescriptor{
		{
			Kind: protocolBindingSpecKind, Table: protocolBindingSpecTable,
			RetainOnTenantDrop: true, WorkspaceLineage: hiddenWorkspaceLineage,
			Fields: communicationFields(
				model.FieldSpec{Name: colBindingKey, Kind: model.KindText, Principal: model.None("a binding key, a bounded vocabulary token: communication_binding_codec.go:169")},
				model.FieldSpec{Name: colCommGeneration, Kind: model.KindInt},
				model.FieldSpec{Name: colBindingProtocol, Kind: model.KindText, Principal: pdeclNoneBindingProtocol},
				model.FieldSpec{Name: colBindingProtocolVersion, Kind: model.KindText, Principal: model.None("a pinned protocol version, an opaque ref that may not float: communication_binding_codec.go:171-173")},
				model.FieldSpec{Name: colBindingDirection, Kind: model.KindText, Principal: pdeclNoneBindingDirection},
				model.FieldSpec{Name: colBindingLocalKind, Kind: model.KindText, Principal: model.None("a local resource kind, a closed set with no account kind: communication_binding_codec.go:49-52, communication_binding_codec.go:170")},
				model.FieldSpec{Name: colBindingLocalSelectorJSON, Kind: model.KindJSON, Principal: model.None("a canonical JSON object selecting the local work item, agent, model or channel by id, never an account: communication_binding_codec.go:129-138, communication_binding_local_resource.go:52-73")},
				model.FieldSpec{Name: colBindingPeerAuthority, Kind: model.KindText, Principal: pdeclNonePeerAuthority},
				model.FieldSpec{Name: colBindingRemoteResourceKind, Kind: model.KindText, Principal: model.None("a remote resource kind, a bounded vocabulary token: communication_binding_codec.go:174")},
				model.FieldSpec{Name: colBindingRemoteResourceRef, Kind: model.KindText, Principal: pdeclNoneRemoteResourceRef},
				model.FieldSpec{Name: colBindingMappingSchema, Kind: model.KindText, Principal: model.None("an opaque mapping schema name, checked only for shape: communication_binding_codec.go:175-176")},
				model.FieldSpec{Name: colBindingMappingJSON, Kind: model.KindJSON, Principal: pdeclBindingMapping},
				model.FieldSpec{Name: colBindingMappingHash, Kind: model.KindBytes, Principal: model.None("the SHA-256 of the canonical mapping: communication_binding_codec.go:268-282")},
				model.FieldSpec{Name: colBindingKnownLossesJSON, Kind: model.KindJSON, Principal: pdeclBindingLosses},
				model.FieldSpec{Name: colBindingLossesHash, Kind: model.KindBytes, Principal: model.None("the SHA-256 of the canonical known losses: communication_binding_codec.go:268-286")},
				model.FieldSpec{Name: colBindingRuleRefsJSON, Kind: model.KindJSON, Principal: pdeclBindingRuleRefs},
				model.FieldSpec{Name: colBindingPermissionProfileRef, Kind: model.KindText, Principal: model.None("an opaque permission profile reference, checked only for shape: communication_binding_codec.go:177")},
				model.FieldSpec{Name: colBindingCurrencyPolicy, Kind: model.KindText, Principal: model.None("a currency policy, a closed set of one: communication_binding_codec.go:177")},
				model.FieldSpec{Name: colBindingValidationVerdict, Kind: model.KindText, Principal: pdeclNoneObservationVerdict},
				model.FieldSpec{Name: colBindingValidationCode, Kind: model.KindText, Principal: model.None("a bounded validation code: communication_binding_codec.go:178")},
				model.FieldSpec{Name: colBindingValidatedAt, Kind: model.KindTimestamp, Nullable: true},
				model.FieldSpec{Name: colBindingState, Kind: model.KindText, Principal: model.None("a binding spec state, a closed set: communication_binding_codec.go:54-57")},
				model.FieldSpec{Name: colCommSupersedesID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the spec generation this one supersedes: communication_binding_codec.go:256")},
				model.FieldSpec{Name: colBindingActiveSlot, Kind: model.KindText, Nullable: true, Principal: model.None("the active-generation slot, the binding key while the generation is active: communication_binding_codec.go:351-355")},
				model.FieldSpec{Name: colBindingSpecHash, Kind: model.KindBytes, Principal: model.None("the SHA-256 of the canonical spec: communication_binding_codec.go:277-312, communication_binding_codec.go:356")},
				model.FieldSpec{Name: colBindingPlanHash, Kind: model.KindBytes, Principal: model.None("the hash of the spec command plan: communication_binding_codec.go:357")},
				model.FieldSpec{Name: colBindingCommandKeyHash, Kind: model.KindBytes, Principal: model.None("a digest of the spec command's idempotency key: communication_binding_codec.go:358")},
				model.FieldSpec{Name: colBindingRequestHash, Kind: model.KindBytes, Principal: model.None("a digest of the spec command request: communication_binding_codec.go:359")},
			),
			Indexes: communicationIndexes("sessions_communication_binding_spec_workspace",
				model.IndexSpec{Name: "sessions_communication_binding_spec_generation_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingKey, colCommGeneration}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_spec_active_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingActiveSlot}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_spec_command_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingCommandKeyHash}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_spec_supersedes_uniq", Columns: []string{model.ColTenantID, colCommSupersedesID}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_spec_protocol", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingProtocol, colBindingState, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_spec_peer", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingPeerAuthority, colBindingRemoteResourceKind, colBindingRemoteResourceRef, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_spec_local", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingLocalKind, colBindingState, model.ColID}},
			),
		},
		{
			Kind: protocolBindingKind, Table: protocolBindingTable,
			RetainOnTenantDrop: true, WorkspaceLineage: hiddenWorkspaceLineage,
			Fields: communicationFields(
				model.FieldSpec{Name: colBindingSpecID, Kind: model.KindUUID, Principal: model.None("the id of the binding spec generation the binding pins: communication_binding_codec.go:428, communication_binding_service.go:581")},
				model.FieldSpec{Name: colBindingSpecGeneration, Kind: model.KindInt},
				model.FieldSpec{Name: colBindingPinnedSpecHash, Kind: model.KindBytes, Principal: pdeclNonePinnedSpecHash},
				model.FieldSpec{Name: colBindingPinnedMappingHash, Kind: model.KindBytes, Principal: pdeclNonePinnedSpecHash},
				model.FieldSpec{Name: colBindingPinnedLossesHash, Kind: model.KindBytes, Principal: pdeclNonePinnedSpecHash},
				model.FieldSpec{Name: colCommMessageID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneMessageID},
				model.FieldSpec{Name: colCommDeliveryID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneDeliveryID},
				model.FieldSpec{Name: colWorkItemID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneWorkItemID},
				model.FieldSpec{Name: colBindingProtocol, Kind: model.KindText, Principal: pdeclNoneBindingProtocol},
				model.FieldSpec{Name: colBindingProtocolVersion, Kind: model.KindText, Principal: model.None("the pinned protocol version copied from the spec: communication_binding_codec.go:171-173, communication_binding_codec.go:437")},
				model.FieldSpec{Name: colBindingDirection, Kind: model.KindText, Principal: pdeclNoneBindingDirection},
				model.FieldSpec{Name: colBindingPeerAuthority, Kind: model.KindText, Principal: pdeclNonePeerAuthority},
				model.FieldSpec{Name: colBindingRemoteResourceRef, Kind: model.KindText, Principal: pdeclNoneRemoteResourceRef},
				model.FieldSpec{Name: colBindingAttemptID, Kind: model.KindUUID, Principal: model.None("the id of the attempt the binding records: communication_binding_service.go:586, communication_binding_codec.go:441")},
				model.FieldSpec{Name: colBindingDispatchKeyHash, Kind: model.KindBytes, Principal: model.None("a SHA-256 of the binding's dispatch key: communication_binding_service.go:57, communication_binding_codec.go:442")},
				model.FieldSpec{Name: colBindingReservationHash, Kind: model.KindBytes, Principal: model.None("a digest of the reservation request: communication_binding_service.go:602-606, communication_binding_codec.go:443")},
				model.FieldSpec{Name: colCommGeneration, Kind: model.KindInt},
				model.FieldSpec{Name: colBindingSyntheticSID, Kind: model.KindText, Principal: pdeclNoneSID},
				model.FieldSpec{Name: colCommOwnerKind, Kind: model.KindText, Nullable: true, Principal: model.None("a copy of the work item owner kind, a closed set: work_state.go:29, communication_binding_service.go:993-995")},
				model.FieldSpec{Name: colCommOwnerRef, Kind: model.KindText, Nullable: true, Principal: pdeclBindingOwnerRef},
				model.FieldSpec{Name: colBindingOwnerDigest, Kind: model.KindBytes, Nullable: true, Principal: model.None("a SHA-256 commitment to the MCP task owner tuple, compared byte for byte: communication_binding_service.go:594, cmd/olivares/mcpdurabletasks.go:1420-1432, cmd/olivares/mcpdurabletasks.go:1441")},
				model.FieldSpec{Name: colBindingOwnerEpoch, Kind: model.KindInt},
				model.FieldSpec{Name: colBindingLeaseFence, Kind: model.KindInt},
				model.FieldSpec{Name: colBindingExternalKind, Kind: model.KindText, Principal: model.None("a protocol result kind, a closed set: communication_binding_codec.go:69-75")},
				model.FieldSpec{Name: colBindingExternalID, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProtocolExternalRef},
				model.FieldSpec{Name: colBindingContextID, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProtocolExternalRef},
				model.FieldSpec{Name: colBindingExternalMessageID, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProtocolExternalRef},
				model.FieldSpec{Name: colBindingLocalState, Kind: model.KindText, Principal: model.None("a local work state token, checked only for shape and mapped to a work state: communication_binding_service.go:709-710, communication_binding_service.go:1352-1361")},
				model.FieldSpec{Name: colBindingRemoteState, Kind: model.KindText, Principal: model.None("an opaque remote state token from the peer, checked only for shape: communication_binding_service.go:710")},
				model.FieldSpec{Name: colBindingRemoteRevision, Kind: model.KindText, Nullable: true, Principal: model.None("an opaque remote revision from the peer, checked only for shape: communication_binding_service.go:711")},
				model.FieldSpec{Name: colBindingObservationVerdict, Kind: model.KindText, Principal: pdeclNoneObservationVerdict},
				model.FieldSpec{Name: colBindingObservationCode, Kind: model.KindText, Principal: model.None("a bounded observation code: communication_binding_service.go:757-767")},
				model.FieldSpec{Name: colBindingLastObservedAt, Kind: model.KindTimestamp, Nullable: true},
				model.FieldSpec{Name: colBindingDetailHash, Kind: model.KindBytes, Nullable: true, Principal: model.None("a SHA-256 of the observation detail: communication_binding_service.go:712")},
				model.FieldSpec{Name: colBindingCurrentTTLMs, Kind: model.KindInt, Nullable: true},
				model.FieldSpec{Name: colBindingCurrentPollMs, Kind: model.KindInt, Nullable: true},
				model.FieldSpec{Name: colBindingTerminal, Kind: model.KindBool},
				model.FieldSpec{Name: colBindingExternalActiveSlot, Kind: model.KindText, Nullable: true, Principal: model.None("the non-terminal external id slot, the external id while the binding is open: communication_binding_codec.go:419-424")},
				model.FieldSpec{Name: colBindingLastUpdateHash, Kind: model.KindBytes, Nullable: true, Principal: model.None("a digest of the last settlement or observation: communication_binding_service.go:724, communication_binding_service.go:753")},
				model.FieldSpec{Name: colBindingCancelRequested, Kind: model.KindBool},
				model.FieldSpec{Name: colBindingCancelRequestedAt, Kind: model.KindTimestamp, Nullable: true},
				model.FieldSpec{Name: colBindingCancelReasonCode, Kind: model.KindText, Nullable: true, Principal: model.None("a bounded cancel reason code: communication_binding_service.go:779-782")},
				model.FieldSpec{Name: colBindingCancelKeyHash, Kind: model.KindBytes, Nullable: true, Principal: model.None("a digest of the cancel intent: communication_binding_service.go:785, communication_binding_service.go:413")},
				model.FieldSpec{Name: colBindingMCPTaskJSON, Kind: model.KindJSON, Nullable: true, Principal: pdeclBindingMCPTask},
				model.FieldSpec{Name: colBindingMCPTaskHash, Kind: model.KindBytes, Nullable: true, Principal: model.None("a SHA-256 of the canonical MCP task projection, compared on read: communication_binding_codec.go:527")},
				model.FieldSpec{Name: colBindingLastCommandID, Kind: model.KindUUID, Principal: model.None("the id of the last command that changed the binding, or of the command of a workflow Message on its WorkItem that advanced it: communication_binding_codec.go:478")},
				model.FieldSpec{Name: colBindingLastEventID, Kind: model.KindUUID, Principal: model.None("the id of the last work event the binding appended, or of a workflow Message's event on its WorkItem that advanced it: communication_binding_codec.go:479")},
				model.FieldSpec{Name: colBindingLastEventSeq, Kind: model.KindInt},
			),
			Indexes: communicationIndexes("sessions_communication_binding_workspace",
				model.IndexSpec{Name: "sessions_communication_binding_attempt_uniq", Columns: []string{model.ColTenantID, colBindingAttemptID}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_dispatch_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingDispatchKeyHash}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_external_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingProtocol, colBindingPeerAuthority, colBindingExternalKind, colBindingExternalID, colCommGeneration}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_external_active_uniq", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingProtocol, colBindingPeerAuthority, colBindingExternalKind, colBindingExternalActiveSlot}, Unique: true},
				model.IndexSpec{Name: "sessions_communication_binding_spec_ref", Columns: []string{model.ColTenantID, colBindingSpecID, colBindingSpecGeneration, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_work", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colWorkItemID, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_message", Columns: []string{model.ColTenantID, colCommMessageID, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_delivery", Columns: []string{model.ColTenantID, colCommDeliveryID, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_owner", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colCommOwnerKind, colCommOwnerRef, colBindingTerminal, model.ColID}},
				model.IndexSpec{Name: "sessions_communication_binding_verdict", Columns: []string{model.ColTenantID, colWorkWorkspaceID, colBindingObservationVerdict, colBindingLastObservedAt, model.ColID}},
			),
		},
	}
	for _, descriptor := range descriptors {
		if err := reg.Register(descriptor); err != nil {
			return err
		}
	}
	return nil
}

// Principal declarations of the protocol-binding descriptors. A binding spec
// is declarative configuration and a binding row records one protocol
// exchange; the principal-bearing values are the work owner copied at
// reservation and the MCP task owner of the task projection.
var (
	pdeclNoneBindingProtocol     = model.None("a binding protocol, a closed set: communication_binding_codec.go:41-43")
	pdeclNoneBindingDirection    = model.None("a binding direction, a closed set: communication_binding_codec.go:45-47")
	pdeclNonePeerAuthority       = model.None("a protocol peer authority, a URL without userinfo or an opaque ref, never an account: communication_binding_codec.go:107-127")
	pdeclNoneRemoteResourceRef   = model.None("an opaque remote resource reference on the peer, checked only for shape: communication_binding_codec.go:175")
	pdeclNoneObservationVerdict  = model.None("a protocol observation verdict, a closed set: communication_binding_codec.go:64-67")
	pdeclNonePinnedSpecHash      = model.None("a spec hash the binding pinned from the active spec generation: communication_binding_codec.go:430-432, communication_binding_codec.go:277-312")
	pdeclNoneProtocolExternalRef = model.None("an opaque protocol-side id (a task, context or message id) the peer issued, checked only for shape: communication_binding_service.go:769-773")

	// pdeclBindingMapping is the declarative mapping the spec writer marshals
	// (communication_binding_codec.go:329) and the reader decodes
	// (communication_binding_codec.go:382).
	pdeclBindingMapping = model.Nested([]ProtocolMappingRule{}, model.ClassEvidence,
		model.Leaf("[].source", model.None("a declarative source field path, checked only for shape: communication_binding_codec.go:187, communication_binding_codec.go:191")),
		model.Leaf("[].target", model.None("a declarative target field path, checked only for shape: communication_binding_codec.go:188, communication_binding_codec.go:191")),
		model.Leaf("[].cardinality", model.None("a mapping cardinality, a closed set: communication_binding_codec.go:77-80, communication_binding_codec.go:192")),
		model.Leaf("[].transform", model.None("a mapping transform, a closed set with no executable form: communication_binding_codec.go:82-86, communication_binding_codec.go:192")),
	)
	// pdeclBindingLosses is the known-loss list the spec writer marshals
	// (communication_binding_codec.go:333) and the reader decodes
	// (communication_binding_codec.go:383).
	pdeclBindingLosses = model.Nested([]ProtocolBindingLoss{}, model.ClassEvidence,
		model.Leaf("[].field", model.None("the field path of a known loss, checked only for shape: communication_binding_codec.go:219, communication_binding_codec.go:222")),
		model.Leaf("[].reason_code", model.None("a bounded loss reason code: communication_binding_codec.go:222")),
		model.Leaf("[].acceptance_ref", model.None("an opaque reference to the acceptance of a loss, checked only for shape and never resolved to an account: communication_binding_codec.go:222-224")),
	)
	// pdeclBindingRuleRefs is the rule reference list the spec writer marshals
	// (communication_binding_codec.go:337) and the reader decodes
	// (communication_binding_codec.go:384).
	pdeclBindingRuleRefs = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("an opaque rule reference, checked only for shape: communication_binding_codec.go:240-255")),
	)

	// pdeclBindingOwnerRef is the work item owner (kind "user" with a bare
	// account id, work_state.go:317) copied onto the binding at reservation and
	// compared with the item on every settlement
	// (communication_binding_service.go:993-995). The work item row keeps the
	// duty; this copy is evidence of the owner the exchange ran under.
	pdeclBindingOwnerRef = model.KindRef(colCommOwnerKind, model.ClassEvidence)

	// pdeclBindingMCPTask is the MCP task projection the binding writer
	// marshals (communication_binding_codec.go:475) and the reader decodes
	// (communication_binding_codec.go:514-517). Its owner tuple is what the MCP
	// adapter compares, byte for byte, with the caller's validated token before
	// any task method may operate the task (cmd/olivares/mcpdurabletasks.go:1436-1446,
	// connectors/mcp/taskledger.go:474-479), so the row lets that owner operate
	// the task: AUTHORITY. The subject is the token's subject claim, which the
	// plane's own authorization grant mints as the bare account id
	// (core/auth/ema.go:257), and act_as is the on-behalf-of account id of a
	// delegated token (connectors/mcp/tokenvalidate.go:436-464); both are
	// declared as bare account ids. A subject minted by another issuer does not
	// parse as an account id and resolves to nothing.
	pdeclBindingMCPTask = model.Nested(ProtocolMCPTaskProjection{}, model.ClassAuthority,
		model.Leaf("owner.subject", model.Ref(model.EncodeUserID, model.ClassAuthority)),
		model.Leaf("owner.act_as", model.Ref(model.EncodeUserID, model.ClassAuthority)),
		model.Leaf("owner.issuer", model.None("the token issuer, compared byte for byte as part of the owner tuple and never resolved to an account: communication_binding_service.go:657, cmd/olivares/mcpdurabletasks.go:1445")),
		model.Leaf("owner.client_id", model.None("the OAuth client identity of the token, compared byte for byte as part of the owner tuple: communication_binding_service.go:658, cmd/olivares/mcpdurabletasks.go:1446")),
		model.Leaf("tool", model.None("the MCP tool name, checked only for shape and compared with the task intent: communication_binding_service.go:661, cmd/olivares/mcpdurabletasks.go:1461")),
		model.Leaf("required_scope", model.None("an OAuth scope the task requires: communication_binding_service.go:662, cmd/olivares/mcpdurabletasks.go:1462")),
		model.Leaf("initial_status", model.None("the task's initial status, a bounded token: communication_binding_service.go:663")),
		model.Leaf("initial_status_reason", model.None("an opaque initial status reason, checked only for shape: communication_binding_service.go:664")),
		model.Leaf("upstream_descriptor", model.None("an opaque upstream descriptor, checked only for shape: communication_binding_service.go:665")),
		model.Leaf("protocol_revision", model.None("an opaque protocol revision, checked only for shape: communication_binding_service.go:665")),
		model.Leaf("origin_operation_id", model.None("the id of the operation that created the task: communication_binding_service.go:666, cmd/olivares/mcpdurabletasks.go:1450-1451")),
		model.Leaf("origin_effect_digest", model.None("a digest of the operation's effect: communication_binding_service.go:666, cmd/olivares/mcpdurabletasks.go:1450-1451")),
		model.Leaf("initial_input_requests[].key_digest", model.None("a connector-computed SHA-256 of an input request key: communication_protocol_interrupt.go:45-52, communication_protocol_interrupt.go:175")),
		model.Leaf("initial_input_requests[].content_digest", model.None("a connector-computed SHA-256 of an input request value: communication_protocol_interrupt.go:45-52, communication_protocol_interrupt.go:178")),
	)
)

// protocolBindingSchemaInvariants pins the K5 database guards that protect
// immutable spec generations, monotonic binding settlement, and hard-delete
// refusal even when a writer bypasses the Go service.
func protocolBindingSchemaInvariants() map[store.Engine][]store.SchemaTrigger {
	return map[store.Engine][]store.SchemaTrigger{
		store.EnginePostgres: {
			{
				Name: "sessions_communication_binding_spec_guard", Table: protocolBindingSpecTable,
				DefinitionSHA256: "ced05e725b95f2068d31e884c703c2f7860ece0a279419087a4a5c27a7e89ace",
			},
			{
				Name: "sessions_communication_binding_guard", Table: protocolBindingTable,
				DefinitionSHA256: "451edeadd34a7254a94c219aa847d122b507db3ad3b40cffa01bcb9601732f61",
			},
			{
				Name: "sessions_communication_binding_spec_no_delete", Table: protocolBindingSpecTable,
				DefinitionSHA256: "2d864f9fcbb4266e7749dd41a4654cf73e4e9cc4a2b89b28d83ad837b4e92546",
			},
			{
				Name: "sessions_communication_binding_no_delete", Table: protocolBindingTable,
				DefinitionSHA256: "40b4d13f9c9f5c6bc7b12fc01ca0fc61f9a40042ea90ad2252faf218e3ead529",
			},
		},
		store.EngineSQLite: {
			{
				Name: "sessions_communication_binding_spec_guard_ins", Table: protocolBindingSpecTable,
				DefinitionSHA256: "073f5f92b9c063fac226343de82b7c32bf290b4c6feb62106ef2cb9340e2a843",
			},
			{
				Name: "sessions_communication_binding_spec_guard_upd", Table: protocolBindingSpecTable,
				DefinitionSHA256: "c3141a9eac0352b6cab7a3a25c6677a1d6e3195c000723e1ee738676a439e573",
			},
			{
				Name: "sessions_communication_binding_guard_ins", Table: protocolBindingTable,
				DefinitionSHA256: "a8342f44ab73d858cd46c6ce08959ff6b54bcac6d60cb815fcb4b7115b74c00b",
			},
			{
				Name: "sessions_communication_binding_guard_upd", Table: protocolBindingTable,
				DefinitionSHA256: "7237ccb1354a7bdf95f2c85de19ad19f907396497c15e75ae079159352a84ecb",
			},
			{
				Name: "sessions_communication_binding_spec_no_delete", Table: protocolBindingSpecTable,
				DefinitionSHA256: "b142f9a6c538f9d44b9ff80329ab2fb66c09f63439a3fa2af242543cd0f827ba",
			},
			{
				Name: "sessions_communication_binding_no_delete", Table: protocolBindingTable,
				DefinitionSHA256: "0b6f09a1b454f6732c8c8d995c0d3000ad6e6851a4c3da0b112146bf230627c9",
			},
		},
	}
}

const (
	protocolInterruptKind  = model.Kind("sessions.protocol_interrupt")
	protocolInterruptTable = "sessions_protocol_interrupt"

	colInterruptBindingID          = "binding_id"
	colInterruptBindingGeneration  = "binding_generation"
	colInterruptProtocol           = "protocol"
	colInterruptRemoteState        = "remote_state"
	colInterruptKeyHash            = "request_key_hash"
	colInterruptContentHash        = "request_content_hash"
	colInterruptRouteHash          = "route_hash"
	colInterruptSenderUserID       = "sender_user_id"
	colInterruptRecipientUserID    = "recipient_user_id"
	colInterruptMessageID          = "interrupt_message_id"
	colInterruptDeliveryID         = "interrupt_delivery_id"
	colInterruptState              = "interrupt_state"
	colInterruptResponseHash       = "response_hash"
	colInterruptOperationHash      = "response_operation_hash"
	colInterruptEffectHash         = "response_effect_hash"
	colInterruptAckID              = "response_ack_id"
	colInterruptResponseMessageID  = "response_message_id"
	colInterruptResponseDeliveryID = "response_delivery_id"
)

func (m *Module) registerProtocolInterruptSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: protocolInterruptKind, Table: protocolInterruptTable,
		WorkspaceLineage: hiddenWorkspaceLineage,
		Fields: communicationFields(
			model.FieldSpec{Name: colInterruptBindingID, Kind: model.KindUUID, Principal: model.None("the id of the protocol binding the interrupt belongs to: communication_protocol_interrupt.go:777, communication_protocol_interrupt.go:822")},
			model.FieldSpec{Name: colInterruptBindingGeneration, Kind: model.KindInt},
			model.FieldSpec{Name: colWorkItemID, Kind: model.KindUUID, Principal: pdeclNoneWorkItemID},
			model.FieldSpec{Name: colInterruptProtocol, Kind: model.KindText, Principal: pdeclNoneBindingProtocol},
			model.FieldSpec{Name: colInterruptRemoteState, Kind: model.KindText, Principal: model.None("an interrupt remote state, a closed set of two: communication_protocol_interrupt.go:252-253")},
			model.FieldSpec{Name: colInterruptKeyHash, Kind: model.KindBytes, Principal: model.None("a connector-computed SHA-256 of the external request key: communication_protocol_interrupt.go:148-157, communication_protocol_interrupt.go:344")},
			model.FieldSpec{Name: colInterruptContentHash, Kind: model.KindBytes, Principal: model.None("a connector-computed SHA-256 of the external request value: communication_protocol_interrupt.go:148-157, communication_protocol_interrupt.go:345")},
			model.FieldSpec{Name: colInterruptRouteHash, Kind: model.KindBytes, Principal: model.None("the SHA-256 of the canonical interrupt route: communication_protocol_interrupt.go:140-145")},
			model.FieldSpec{Name: colCommChannelID, Kind: model.KindUUID, Principal: pdeclNoneChannelID},
			model.FieldSpec{Name: colInterruptSenderUserID, Kind: model.KindUUID, Principal: pdeclInterruptSender},
			model.FieldSpec{Name: colInterruptRecipientUserID, Kind: model.KindUUID, Principal: pdeclInterruptRecipient},
			model.FieldSpec{Name: colInterruptMessageID, Kind: model.KindUUID, Principal: model.None("the id of the actionable message the interrupt published: communication_protocol_interrupt.go:788")},
			model.FieldSpec{Name: colInterruptDeliveryID, Kind: model.KindUUID, Principal: model.None("the id of the recipient's delivery of that message: communication_protocol_interrupt.go:789")},
			model.FieldSpec{Name: colInterruptState, Kind: model.KindText, Principal: model.None("an interrupt state, a closed set: communication_protocol_interrupt.go:23-25, communication_protocol_interrupt.go:581, communication_protocol_interrupt.go:738")},
			model.FieldSpec{Name: colInterruptResponseHash, Kind: model.KindBytes, Nullable: true, Principal: pdeclNoneInterruptHash},
			model.FieldSpec{Name: colInterruptOperationHash, Kind: model.KindBytes, Nullable: true, Principal: pdeclNoneInterruptHash},
			model.FieldSpec{Name: colInterruptEffectHash, Kind: model.KindBytes, Nullable: true, Principal: pdeclNoneInterruptHash},
			model.FieldSpec{Name: colInterruptAckID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the acknowledgement that answered the interrupt: communication_protocol_interrupt.go:740, communication_protocol_interrupt.go:850")},
			model.FieldSpec{Name: colInterruptResponseMessageID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the response message the answer published: communication_protocol_interrupt.go:741, communication_protocol_interrupt.go:854")},
			model.FieldSpec{Name: colInterruptResponseDeliveryID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the delivery of the response message: communication_protocol_interrupt.go:742, communication_protocol_interrupt.go:858")},
		),
		Indexes: communicationIndexes(
			"sessions_protocol_interrupt_workspace",
			model.IndexSpec{
				Name: "sessions_protocol_interrupt_key_uniq",
				Columns: []string{
					model.ColTenantID, colInterruptBindingID,
					colInterruptBindingGeneration, colInterruptKeyHash,
				},
				Unique: true,
			},
			model.IndexSpec{
				Name: "sessions_protocol_interrupt_pending",
				Columns: []string{
					model.ColTenantID, colWorkWorkspaceID, colInterruptBindingID,
					colInterruptBindingGeneration, colInterruptState, model.ColID,
				},
			},
		),
	})
}

// Principal declarations of the protocol-interrupt link. Its route names two
// distinct accounts as bare ids (communication_protocol_interrupt.go:126-138):
// the recipient who must answer the interrupt and the sender it was relayed as.
var (
	pdeclInterruptRecipient = model.Ref(model.EncodeUserID, model.ClassObligation)
	pdeclInterruptSender    = model.Ref(model.EncodeUserID, model.ClassEvidence)
	pdeclNoneInterruptHash  = model.None("a digest of the interrupt response, of its operation or of its effect: communication_protocol_interrupt.go:582-584, communication_protocol_interrupt.go:739")
)

const (
	protocolSubscriptionCursorKind model.Kind = "sessions.protocol_subscription_cursor"
	protocolSubscriptionEventKind  model.Kind = "sessions.protocol_subscription_event"

	protocolSubscriptionCursorTable = "sessions_protocol_subscription_cursor"
	protocolSubscriptionEventTable  = "sessions_protocol_subscription_event"
)

const (
	colProtocolSubscriptionProtocol      = "protocol"
	colProtocolSubscriptionPeerAuthority = "peer_authority"
	colProtocolSubscriptionRouteHash     = "route_hash"
	colProtocolSubscriptionSubjectHash   = "subject_hash"
	colProtocolSubscriptionFilterHash    = "filter_hash"
	colProtocolSubscriptionLastEventID   = "last_event_id"
	colProtocolSubscriptionLastSeq       = "last_seq"
	colProtocolSubscriptionCursorID      = "cursor_id"
	colProtocolSubscriptionCursorSeq     = "cursor_seq"
	colProtocolSubscriptionHeadID        = "subscription_cursor_id"
	colProtocolSubscriptionMethod        = "method"
	colProtocolSubscriptionParamsJSON    = "params_json"
	colProtocolSubscriptionParamsHash    = "params_hash"
	colProtocolSubscriptionPreviousID    = "previous_event_id"
)

// registerProtocolSubscriptionSchema adds the durable MCP relay cursor and its
// append-only event log. The mutable head is only a CAS pointer; replay content
// lives in immutable event rows, so a restart cannot turn a partial head update
// into a fabricated gap.
func (m *Module) registerProtocolSubscriptionSchema(reg store.ExtensionRegistry) error {
	descriptors := []model.EntityDescriptor{
		{
			Kind: protocolSubscriptionCursorKind, Table: protocolSubscriptionCursorTable,
			WorkspaceLineage: hiddenWorkspaceLineage,
			Fields: communicationFields(
				model.FieldSpec{Name: colProtocolSubscriptionProtocol, Kind: model.KindText, Principal: pdeclNoneBindingProtocol},
				model.FieldSpec{Name: colProtocolSubscriptionPeerAuthority, Kind: model.KindText, Principal: pdeclNonePeerAuthority},
				model.FieldSpec{Name: colProtocolSubscriptionRouteHash, Kind: model.KindBytes, Principal: model.None("the SHA-256 of the subscription route over workspace, protocol, peer, subject digest and filter digest: communication_protocol_subscription.go:136-140, communication_protocol_subscription.go:444")},
				model.FieldSpec{Name: colProtocolSubscriptionSubjectHash, Kind: model.KindBytes, Principal: model.None("a domain-separated SHA-256 of the subscribing MCP subject, compared only for route equality: communication_protocol_subscription.go:135, communication_protocol_subscription.go:444")},
				model.FieldSpec{Name: colProtocolSubscriptionFilterHash, Kind: model.KindBytes, Principal: model.None("a caller-supplied SHA-256 of the subscription filter: communication_protocol_subscription.go:131-134")},
				model.FieldSpec{Name: colProtocolSubscriptionLastEventID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the latest event row of the cursor: communication_protocol_subscription.go:473")},
				model.FieldSpec{Name: colProtocolSubscriptionLastSeq, Kind: model.KindInt},
			),
			Indexes: communicationIndexes(
				"sessions_protocol_subscription_cursor_workspace",
				model.IndexSpec{
					Name: "sessions_protocol_subscription_cursor_route_uniq",
					Columns: []string{
						model.ColTenantID, colWorkWorkspaceID, colProtocolSubscriptionRouteHash,
					},
					Unique: true,
				},
				model.IndexSpec{
					Name: "sessions_protocol_subscription_cursor_peer",
					Columns: []string{
						model.ColTenantID, colWorkWorkspaceID, colProtocolSubscriptionProtocol,
						colProtocolSubscriptionPeerAuthority, model.ColID,
					},
				},
			),
		},
		{
			Kind: protocolSubscriptionEventKind, Table: protocolSubscriptionEventTable,
			AppendOnly: true, WorkspaceLineage: hiddenWorkspaceLineage,
			Fields: communicationFields(
				model.FieldSpec{Name: colProtocolSubscriptionHeadID, Kind: model.KindUUID, Principal: model.None("the id of the cursor head the event belongs to: communication_protocol_subscription.go:504")},
				model.FieldSpec{Name: colProtocolSubscriptionCursorID, Kind: model.KindUUID, Principal: model.None("the event's replay cursor id: communication_protocol_subscription.go:505")},
				model.FieldSpec{Name: colProtocolSubscriptionCursorSeq, Kind: model.KindInt},
				model.FieldSpec{Name: colProtocolSubscriptionMethod, Kind: model.KindText, Principal: model.None("an MCP notification method, a closed set: communication_protocol_subscription.go:151-157")},
				model.FieldSpec{Name: colProtocolSubscriptionParamsJSON, Kind: model.KindJSON, Principal: pdeclNoneSubscriptionParams},
				model.FieldSpec{Name: colProtocolSubscriptionParamsHash, Kind: model.KindBytes, Principal: model.None("a SHA-256 of the canonical params: communication_protocol_subscription.go:175, communication_protocol_subscription.go:509")},
				model.FieldSpec{Name: colProtocolSubscriptionPreviousID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the previous event of the cursor: communication_protocol_subscription.go:389, communication_protocol_subscription.go:510")},
			),
			Indexes: communicationIndexes(
				"sessions_protocol_subscription_event_workspace",
				model.IndexSpec{
					Name: "sessions_protocol_subscription_event_seq_uniq",
					Columns: []string{
						model.ColTenantID, colProtocolSubscriptionHeadID,
						colProtocolSubscriptionCursorSeq,
					},
					Unique: true,
				},
				model.IndexSpec{
					Name:    "sessions_protocol_subscription_event_cursor_uniq",
					Columns: []string{model.ColTenantID, colProtocolSubscriptionCursorID},
					Unique:  true,
				},
			),
		},
	}
	for _, descriptor := range descriptors {
		if err := reg.Register(descriptor); err != nil {
			return err
		}
	}
	return nil
}

// Principal declarations of the MCP relay cursor and its event log. The
// subscribing subject is stored only as a domain-separated digest and a
// notification's params are relayed verbatim; neither is resolved to an
// account.
var (
	pdeclNoneSubscriptionParams = model.None("the canonical params object of an MCP list-changed or resource-updated notification, relayed verbatim to the subscribed client and never resolved to an account: communication_protocol_subscription.go:149-175, communication_protocol_subscription.go:508")
)

const (
	protocolReplayGuardKind  = model.Kind("sessions.communication_replay_guard")
	protocolReplayGuardTable = "sessions_communication_replay_guard"

	colReplayProtocol      = "protocol"
	colReplayPeerAuthority = "peer_authority"
	colReplayKind          = "replay_kind"
	colReplayHash          = "replay_hash"
	colReplayFirstSeenAt   = "first_seen_at"
	colReplayExpiresAt     = "expires_at"
	colReplayBindingID     = "binding_id"
)

// registerProtocolReplayGuardSchema is the additive K5 replay authority. The
// raw provider identifier never crosses this descriptor: only its domain-bound
// SHA-256 commitment is durable. Rows are immutable evidence until an explicit
// expiry-GC contract is introduced.
func (m *Module) registerProtocolReplayGuardSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: protocolReplayGuardKind, Table: protocolReplayGuardTable,
		AppendOnly: true, WorkspaceLineage: hiddenWorkspaceLineage, Internal: true,
		Fields: communicationFields(
			model.FieldSpec{Name: colReplayProtocol, Kind: model.KindText, Principal: pdeclNoneBindingProtocol},
			model.FieldSpec{Name: colReplayPeerAuthority, Kind: model.KindText, Principal: pdeclNonePeerAuthority},
			model.FieldSpec{Name: colReplayKind, Kind: model.KindText, Principal: model.None("a replay identifier kind, a closed set: communication_replay_service.go:26-28, communication_replay_service.go:91-94")},
			model.FieldSpec{Name: colReplayHash, Kind: model.KindBytes, Principal: pdeclNoneReplayHash},
			model.FieldSpec{Name: colReplayFirstSeenAt, Kind: model.KindTimestamp},
			model.FieldSpec{Name: colReplayExpiresAt, Kind: model.KindTimestamp},
			model.FieldSpec{Name: colReplayBindingID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the protocol binding the guarded mutation settled: communication_replay_service.go:285")},
		),
		Indexes: communicationIndexes(
			"sessions_communication_replay_guard_workspace",
			model.IndexSpec{
				Name: "sessions_communication_replay_guard_claim_uniq",
				Columns: []string{
					model.ColTenantID, colReplayProtocol, colReplayPeerAuthority,
					colReplayKind, colReplayHash,
				},
				Unique: true,
			},
			model.IndexSpec{
				Name:    "sessions_communication_replay_guard_expiry",
				Columns: []string{model.ColTenantID, colReplayExpiresAt, model.ColID},
			},
			model.IndexSpec{
				Name:    "sessions_communication_replay_guard_binding",
				Columns: []string{model.ColTenantID, colWorkWorkspaceID, colReplayBindingID, model.ColID},
			},
		),
	})
}

// Principal declarations of the replay guard. The provider's replay identifier
// is kept only as a domain-bound digest.
var (
	pdeclNoneReplayHash = model.None("a domain-bound SHA-256 of the provider's replay identifier; the raw identifier is never stored: communication_replay_service.go:116-120, communication_replay_service.go:282")
)
