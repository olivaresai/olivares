// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Bidirectional thread bridge entity kinds and tables (Olivares AI Engineer, K3 + R18/R19).
// Registered in every build so binary swaps and account retirement observe the exact same
// schema and principal declarations.
const (
	threadBridgeKind      model.Kind = "sessions.thread_bridge"
	threadBridgeEventKind model.Kind = "sessions.thread_bridge_event"

	threadBridgeTable      = "sessions_thread_bridge"
	threadBridgeEventTable = "sessions_thread_bridge_event"
)

// sessions.thread_bridge columns.
const (
	colBridgeOwnerUserID         = "owner_user_id"
	colBridgeRunRef              = "run_ref"
	colBridgeProvider            = "provider"
	colBridgeProviderConfigName  = "provider_config_name"
	colBridgeExternalWorkspaceID = "external_workspace_id"
	colBridgeExternalChannelID   = "external_channel_id"
	colBridgeExternalThreadID    = "external_thread_id"
	colBridgeAllowCrossUser      = "allow_cross_user"
	colBridgeState               = "state"
	colBridgeMaxInboundPerHour   = "max_inbound_per_hour"
	colBridgeExpiresAt           = "expires_at"
	colBridgeLastInboundEventID  = "last_inbound_event_id"
)

// sessions.thread_bridge_event columns.
const (
	colBridgeEventBridgeID        = "bridge_id"
	colBridgeEventDirection       = "direction"
	colBridgeEventExternalEventID = "external_event_id"
	colBridgeEventActorUserID     = "actor_user_id"
	colBridgeEventContentSHA256   = "content_sha256"
	colBridgeEventOutcome         = "outcome"
)

// Supported thread bridge providers.
const (
	BridgeProviderSlack   = "slack"
	BridgeProviderTeams   = "teams"
	BridgeProviderWebhook = "webhook"
)

// Thread bridge lifecycle states.
const (
	BridgeStateActive       = "active"
	BridgeStatePaused       = "paused"
	BridgeStateClosed       = "closed"
	BridgeStateOwnerRetired = "owner_retired"
)

// Thread bridge event directions.
const (
	BridgeDirectionInbound  = "inbound"
	BridgeDirectionOutbound = "outbound"
)

// Thread bridge event outcomes.
const (
	BridgeOutcomeDelivered          = "delivered"
	BridgeOutcomeDroppedReplay      = "dropped_replay"
	BridgeOutcomeDroppedUnmapped    = "dropped_unmapped"
	BridgeOutcomeDroppedInjection   = "dropped_injection"
	BridgeOutcomeDroppedRateLimit   = "dropped_rate_limit"
	BridgeOutcomeDroppedKillswitch  = "dropped_killswitch"
	BridgeOutcomeDroppedCrossUser   = "dropped_cross_user"
	BridgeOutcomeDroppedConsoleOnly = "dropped_console_only"
	BridgeOutcomeOutboundError      = "outbound_error"
)

// Thread bridge audit action verbs.
const (
	auditBridgeCreate             = "sessions.bridge.create"
	auditBridgeUpdate             = "sessions.bridge.update"
	auditBridgeDelete             = "sessions.bridge.delete"
	auditBridgePause              = "sessions.bridge.pause"
	auditBridgeResume             = "sessions.bridge.resume"
	auditBridgeOwnerRetired       = "sessions.bridge.owner_retired"
	auditBridgeAuthFailed         = "sessions.bridge.auth_failed"
	auditBridgeInboundDelivered   = "sessions.bridge.inbound_delivered"
	auditBridgeInboundDenied      = "sessions.bridge.inbound_denied"
	auditBridgeInboundCrossUser   = "sessions.bridge.inbound_denied_cross_user"
	auditBridgeInboundConsoleOnly = "sessions.bridge.inbound_denied_console_only"
	auditBridgeOutboundDelivered  = "sessions.bridge.outbound_delivered"
	auditBridgeOutboundError      = "sessions.bridge.outbound_error"
)

// Thread bridge permissions (K3 channels family).
const (
	permBridgeRead  auth.Permission = "sessions:bridge:read"
	permBridgeWrite auth.Permission = "sessions:bridge:write"
	permBridgeAdmin auth.Permission = "sessions:bridge:admin"
)

func bridgePermissions() []auth.Permission {
	return []auth.Permission{permBridgeRead, permBridgeWrite, permBridgeAdmin}
}

// Thread bridge bounds.
const (
	bridgeDefaultMaxInboundPerHour = 30
	bridgeHardMaxInboundPerHour    = 120
	bridgeDefaultTTL               = 7 * 24 * time.Hour
	bridgeMaxTTL                   = 30 * 24 * time.Hour
	bridgeMaxInboundBodyBytes      = 64 * 1024
	bridgeMaxInboundTextBytes      = 16 * 1024
	bridgeMaxOutboundTextBytes     = 4 * 1024
	bridgeMaxIdentifierBytes       = 256
)

// BridgeContentInspection is the verdict returned by a BridgeContentInspector hook.
// High-severity findings block delivery fail-closed (outcome dropped_injection).
type BridgeContentInspection struct {
	Blocked bool
	RuleID  string
	Reason  string
}

// BridgeContentInspector is an optional enterprise hook (wired by PR-2E-6 to
// enterprise/contentfirewall) that inspects untrusted inbound thread text before
// delivery into a confined session. When nil, the built-in deterministic injection
// detector in bridge_inbound.go still runs.
type BridgeContentInspector interface {
	InspectBridgeInbound(ctx context.Context, tenant model.TenantID, bridge ThreadBridge, actor auth.Principal, text string) (BridgeContentInspection, error)
}

// BridgeSteeringGate is an optional enterprise hook (wired by PR-2E-6 to
// enterprise/sessionsteering, Business O1) that decides whether a mapped user
// other than bridge.OwnerUserID is authorized to send a turn into a bridged
// session when bridge.AllowCrossUser is true. When nil, cross-user replies are
// denied fail-closed.
type BridgeSteeringGate interface {
	AllowBridgeCrossUser(ctx context.Context, tenant model.TenantID, bridge ThreadBridge, actor auth.Principal) (bool, error)
}

// BridgeTurnInjector delivers an authenticated, untrusted-framed inbound thread turn
// into a bound session run. Production wires it to the module's standard turn path;
// tests may inject a fake recorder.
type BridgeTurnInjector interface {
	InjectBridgeTurn(ctx context.Context, tenant model.TenantID, bridge ThreadBridge, actor auth.Principal, framedText string) error
}

// registerBridgeSchema declares sessions.thread_bridge and sessions.thread_bridge_event.
func (m *Module) registerBridgeSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  threadBridgeKind,
		Table: threadBridgeTable,
		Fields: []model.FieldSpec{
			{Name: colBridgeOwnerUserID, Kind: model.KindText, Indexed: true, Principal: model.Ref(model.EncodeUserID, model.ClassAuthority)},
			{Name: colBridgeRunRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: colBridgeProvider, Kind: model.KindText, Principal: model.None("thread bridge provider key, a closed set of slack, teams or webhook: bridge_store.go:139")},
			{Name: colBridgeProviderConfigName, Kind: model.KindText, Principal: model.None("operator bridge config profile name referencing out-of-store credentials, never a secret or account: bridge_store.go:140")},
			{Name: colBridgeExternalWorkspaceID, Kind: model.KindText, Principal: model.None("external chat workspace or tenant identifier (e.g. Slack team id), never an Olivares account: bridge_store.go:141")},
			{Name: colBridgeExternalChannelID, Kind: model.KindText, Principal: model.None("external chat channel or conversation identifier, never an Olivares account: bridge_store.go:142")},
			{Name: colBridgeExternalThreadID, Kind: model.KindText, Principal: model.None("external chat thread identifier (e.g. Slack thread_ts or Teams replyToId), never an Olivares account: bridge_store.go:143")},
			{Name: colBridgeAllowCrossUser, Kind: model.KindBool},
			{Name: colBridgeState, Kind: model.KindText, Indexed: true, Principal: model.None("thread bridge lifecycle state, a closed set of active, paused, closed or owner_retired: bridge_store.go:145")},
			{Name: colBridgeMaxInboundPerHour, Kind: model.KindInt},
			{Name: colBridgeExpiresAt, Kind: model.KindText, Principal: model.None("RFC3339Nano UTC mandatory expiry timestamp for the thread bridge: bridge_store.go:147")},
			{Name: colBridgeLastInboundEventID, Kind: model.KindText, Principal: model.None("opaque external event id of the most recent inbound event, never an account: bridge_store.go:148")},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_thread_bridge_ext_uniq",
				Columns: []string{model.ColTenantID, colBridgeProvider, colBridgeExternalWorkspaceID, colBridgeExternalChannelID, colBridgeExternalThreadID},
				Unique:  true,
			},
		},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind:  threadBridgeEventKind,
		Table: threadBridgeEventTable,
		Fields: []model.FieldSpec{
			{Name: colBridgeEventBridgeID, Kind: model.KindText, Indexed: true, Principal: model.None("parent sessions_thread_bridge row id: bridge_store.go:182")},
			{Name: colBridgeEventDirection, Kind: model.KindText, Principal: model.None("bridge event direction, a closed set of inbound or outbound: bridge_store.go:183")},
			{Name: colBridgeEventExternalEventID, Kind: model.KindText, Principal: model.None("external event idempotency key preventing replay and echo loops: bridge_store.go:184")},
			{Name: colBridgeEventActorUserID, Kind: model.KindText, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colBridgeEventContentSHA256, Kind: model.KindText, Principal: model.None("hex SHA-256 digest of the bridge payload; raw text is never stored: bridge_store.go:186")},
			{Name: colBridgeEventOutcome, Kind: model.KindText, Principal: model.None("bridge event outcome token, a closed set: bridge_store.go:187")},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_thread_bridge_event_dedup_uniq",
				Columns: []string{model.ColTenantID, colBridgeEventBridgeID, colBridgeEventDirection, colBridgeEventExternalEventID},
				Unique:  true,
			},
		},
	})
}
