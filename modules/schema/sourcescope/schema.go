// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package sourcescope holds the table declarations of the source-scoping module
// (Olivares AI Engineer, EDITIONS.md P6), which the Community export withholds, and its
// account-retirement step over them, with the values the composition root reads in every
// build (the guard profiles of a knowledge base, the error of a setting that is not text).
// Both builds register the same tables: the licensed build through the module, which
// delegates here, and a Community build through the module's registry placeholder.
package sourcescope

import (
	"errors"
	"maps"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables.
const (
	BindingKind        model.Kind = "sourcescope.binding"
	AssignmentKind     model.Kind = "sourcescope.connector_assignment"
	WSConnectorKind    model.Kind = "sourcescope.workspace_connector"
	GuardPostureKind   model.Kind = "sourcescope.guard_posture"
	PostureRequestKind model.Kind = "sourcescope.posture_request"
)

const (
	bindingTable        = "sourcescope_binding"
	assignmentTable     = "sourcescope_connector_assignment"
	wsConnectorTable    = "sourcescope_workspace_connector"
	guardPostureTable   = "sourcescope_guard_posture"
	postureRequestTable = "sourcescope_posture_request"
)

// ErrSettingNotText is what a department's ADR folder read answers for a setting that holds
// something other than text, so a mistyped setting is never read as none.
var ErrSettingNotText = errors.New("sourcescope: the setting is not text")

// Guard-profile values for the retrieval guard axis of a knowledge base. ACL-aware is the
// implicit default; public_only is the deliberate, dual-controlled downgrade.
const (
	GuardProfileACLAware   = "acl_aware"
	GuardProfilePublicOnly = "public_only"
)

// Source types a binding may target.
const (
	SourceMCP            = "mcp"
	SourceModel          = "model"
	SourceProvider       = "provider"
	SourceKnowledge      = "knowledge"
	SourceData           = "data"
	SourceProfile        = "profile"
	SourceTool           = "tool"
	SourceInstructions   = "instructions"
	SourceTemplate       = "template"
	SourceApprovalPolicy = "approval-policy"
	SourceDLPRuleset     = "dlp-ruleset"
)

// Scope-tree kinds a binding may bind to.
const (
	ScopeWorkspace  = "workspace"
	ScopeAgentGroup = "agent_group"
	ScopeFolder     = "folder"
	ScopeSession    = "session"
	ScopeAgent      = "agent"
	ScopeUser       = "user"
	ScopeUserGroup  = "user_group"
	ScopeRole       = "role"
)

// Binding effects.
const (
	EffectAllow   = "allow"
	EffectForbid  = "forbid"
	EffectRequire = "require"
	EffectDecline = "decline"
)

var validSourceTypes = map[string]bool{
	SourceMCP: true, SourceModel: true, SourceProvider: true, SourceKnowledge: true, SourceData: true,
	SourceProfile: true, SourceTool: true, SourceInstructions: true, SourceTemplate: true,
	SourceApprovalPolicy: true, SourceDLPRuleset: true,
}

var validScopeTrees = map[string]bool{
	ScopeWorkspace: true, ScopeAgentGroup: true, ScopeFolder: true,
	ScopeSession: true, ScopeAgent: true, ScopeUser: true, ScopeUserGroup: true, ScopeRole: true,
}

// BindingKinds returns the admitted source and recipient tags. A consumer that
// describes their edition can check that it covers this same vocabulary.
func BindingKinds() (sources, recipients []string) {
	return slices.Sorted(maps.Keys(validSourceTypes)), slices.Sorted(maps.Keys(validScopeTrees))
}

// binding columns.
const (
	ColSourceType  = "source_type"
	ColSourceRef   = "source_ref"
	ColScopeTree   = "scope_tree"
	ColScopeRef    = "scope_ref"
	ColWorkspaceID = "workspace_id"
	ColCredName    = "cred_name"
	ColCredRefKind = "cred_ref_kind"
	ColCredRef     = "cred_ref"
	ColCredHint    = "cred_hint"
	ColEnabled     = "enabled"
	ColCreatedBy   = "created_by"
	ColNote        = "note"
	ColFolderPath  = "folder_path"
	ColEffect      = "effect"
	ColExpiresAt   = "expires_at"
	ColExpiredAt   = "expired_at"
	ColRemind14At  = "remind_14_at"
	ColRemind1At   = "remind_1_at"
)

// connector_assignment columns.
const (
	ColAssignConnector = "connector_name"
	ColAssignWorkspace = "workspace_ref"
	ColAssignWsID      = "workspace_id"
	ColAssignMode      = "mode"
	ColAssignEnabled   = "enabled"
	ColAssignCreatedBy = "created_by"
	ColAssignNote      = "note"
)

// workspace_connector columns.
const (
	ColWCName        = "name"
	ColWCKind        = "kind"
	ColWCWorkspace   = "workspace_ref"
	ColWCWsID        = "workspace_id"
	ColWCConfig      = "config"
	ColWCSecretsRef  = "secrets_ref"
	ColWCPollSeconds = "poll_seconds"
	ColWCEnabled     = "enabled"
	ColWCCreatedBy   = "created_by"
	ColWCNote        = "note"
	ColWCStatus      = "status"
)

// posture_request columns.
const (
	ColPRSourceType    = "source_type"
	ColPRSourceRef     = "source_ref"
	ColPROp            = "op"
	ColPRTargetID      = "target_id"
	ColPRProposed      = "proposed"
	ColPRReason        = "reason"
	ColPRProposer      = "proposer"
	ColPRStatus        = "status"
	ColPRDecidedBy     = "decided_by"
	ColPRProposerUser  = "proposer_user"
	ColPRDecidedByUser = "decided_by_user"
	ColPRNote          = "note"
	ColPRWorkspaceID   = "workspace_id"
	ColPRApprovals     = "approvals"
)

// guard_posture columns.
const (
	ColGuardProfile   = "guard_profile"
	ColGuardReason    = "reason"
	ColGuardUpdatedBy = "updated_by"
)

// PdeclBindingScopeRef declares a binding's scope reference: an account id when
// the scope tree is the user tree. The write seam and the retirement step read
// this one declaration.
var PdeclBindingScopeRef = model.KindRef(ColScopeTree, model.ClassAuthority)

// Principal declarations of the workspace connector's JSON maps. Both hold a flat
// string map the writer marshals and the reader parses back; neither names an account.
var (
	pdeclConnectorConfig = model.Nested(map[string]string{}, model.ClassEvidence,
		model.Leaf("{key}", model.None("a connector setting name, refused when credential-bearing: wsconnector.go:80")),
		model.Leaf("{}", model.None("a non-secret connector setting, parsed back as a string map and rendered: wsconnector.go:134, wsconnector.go:147")),
	)
	pdeclConnectorSecretRefs = model.Nested(map[string]string{}, model.ClassEvidence,
		model.Leaf("{key}", model.None("the connector field a secret belongs to, rendered only: wsconnector.go:161")),
		model.Leaf("{}", model.None("a sealed-secret locator, masked in every response: wsconnector.go:138, wsconnector.go:161-163")),
	)
)

// Register declares the source-scoping module's owned entities: the module registers
// them through it, and so does its registry placeholder where a build withholds the module.
func Register(reg store.ExtensionRegistry) error {
	descs := []model.EntityDescriptor{
		{
			Kind:  BindingKind,
			Table: bindingTable,
			Fields: []model.FieldSpec{
				{Name: ColSourceType, Kind: model.KindText, Indexed: true, Principal: model.None("a closed source-type set, validated at write: binding.go:98-100")},
				{Name: ColSourceRef, Kind: model.KindText, Indexed: true, Principal: model.None("the governed source's own reference (MCP server, model, provider, knowledge base or data source), matched as a lookup key: resolver.go:535")},
				{Name: ColScopeTree, Kind: model.KindText, Principal: model.None("a closed scope-tree set, validated at write: binding.go:107")},
				{Name: ColScopeRef, Kind: model.KindText, Principal: PdeclBindingScopeRef},
				{Name: ColWorkspaceID, Kind: model.KindText, Nullable: true, Principal: model.None("the resolved id of the scope's workspace, read as a workspace: resolver.go:548")},
				{Name: ColCredName, Kind: model.KindText, Nullable: true, Principal: model.None("a scoped credential's logical name, read into a credential reference: resolver.go:551-552")},
				{Name: ColCredRefKind, Kind: model.KindText, Nullable: true, Principal: model.None("a closed credential-locator kind set, validated at write: binding.go:140")},
				{Name: ColCredRef, Kind: model.KindText, Nullable: true, Principal: model.None("a credential locator, never a value, read into a credential reference: resolver.go:551-552")},
				{Name: ColCredHint, Kind: model.KindText, Nullable: true, Principal: model.None("a bounded masked credential hint, rendered only: binding.go:150, binding.go:204")},
				{Name: ColEnabled, Kind: model.KindBool},
				{Name: ColCreatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
				{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: binding.go:206")},
				{Name: ColFolderPath, Kind: model.KindText, Nullable: true, Principal: model.None("an advisory, store-resolved folder path, rendered only: binding.go:200")},
				{Name: ColEffect, Kind: model.KindText, Nullable: true, Principal: model.None("a closed effect set (allow or forbid): binding.go:128-129")},
				{Name: ColExpiresAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true, Principal: model.None("optional binding expiry, read as a timestamp by resolver.go:616 and expiry.go:70, never as a principal")},
				{Name: ColExpiredAt, Kind: model.KindTimestamp, Nullable: true, Principal: model.None("one-shot expiry audit marker, written only by the expiry sweep: expiry.go:111-114")},
				{Name: ColRemind14At, Kind: model.KindTimestamp, Nullable: true, Principal: model.None("one-shot 14-day notification marker, written only by the expiry sweep: expiry.go:89-95")},
				{Name: ColRemind1At, Kind: model.KindTimestamp, Nullable: true, Principal: model.None("one-shot 1-day notification marker, written only by the expiry sweep: expiry.go:89-90")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "sourcescope_binding_uniq",
				Columns: []string{model.ColTenantID, ColSourceType, ColSourceRef, ColScopeTree, ColScopeRef},
				Unique:  true,
			}},
		},
		{
			Kind:  AssignmentKind,
			Table: assignmentTable,
			Fields: []model.FieldSpec{
				{Name: ColAssignConnector, Kind: model.KindText, Indexed: true, Principal: model.None("a deployment connector's name, matched as a lookup key: assignment.go:358")},
				{Name: ColAssignWorkspace, Kind: model.KindText, Indexed: true, Principal: model.None("a workspace slug, compared with the requested workspace: assignment.go:366")},
				{Name: ColAssignWsID, Kind: model.KindText, Nullable: true, Principal: model.None("the resolved workspace id, the entity's workspace lineage column: api.go:59")},
				{Name: ColAssignMode, Kind: model.KindText, Nullable: true, Principal: model.None("a closed access mode (r or rw): assignment.go:76-83")},
				{Name: ColAssignEnabled, Kind: model.KindBool},
				{Name: ColAssignCreatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
				{Name: ColAssignNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: assignment.go:72")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "sourcescope_connector_assignment_uniq",
				Columns: []string{model.ColTenantID, ColAssignConnector, ColAssignWorkspace},
				Unique:  true,
			}},
		},
		{
			Kind:  WSConnectorKind,
			Table: wsConnectorTable,
			Fields: []model.FieldSpec{
				{Name: ColWCName, Kind: model.KindText, Indexed: true, Principal: model.None("the connector's name, rendered only: wsconnector.go:144")},
				{Name: ColWCKind, Kind: model.KindText, Indexed: true, Principal: model.None("the connector's type label, rendered only: wsconnector.go:145")},
				{Name: ColWCWorkspace, Kind: model.KindText, Indexed: true, Principal: model.None("a workspace slug, the lookup key of the workspace's connectors: wsconnector.go:455")},
				{Name: ColWCWsID, Kind: model.KindText, Nullable: true, Principal: model.None("the resolved workspace id, the entity's workspace lineage column: api.go:60")},
				{Name: ColWCConfig, Kind: model.KindJSON, Nullable: true, Principal: pdeclConnectorConfig},
				{Name: ColWCSecretsRef, Kind: model.KindJSON, Nullable: true, Principal: pdeclConnectorSecretRefs},
				{Name: ColWCPollSeconds, Kind: model.KindInt},
				{Name: ColWCEnabled, Kind: model.KindBool},
				{Name: ColWCCreatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
				{Name: ColWCNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: wsconnector.go:151")},
				{Name: ColWCStatus, Kind: model.KindText, Nullable: true, Principal: model.None("a lifecycle label set at create, rendered only: wsconnector.go:229, wsconnector.go:152")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "sourcescope_workspace_connector_uniq",
				Columns: []string{model.ColTenantID, ColWCWorkspace, ColWCName},
				Unique:  true,
			}},
		},
		{
			Kind:  GuardPostureKind,
			Table: guardPostureTable,
			Fields: []model.FieldSpec{
				{Name: ColSourceType, Kind: model.KindText, Indexed: true, Principal: model.None("the guarded source's type, a lookup key: guardposture.go:194")},
				{Name: ColSourceRef, Kind: model.KindText, Indexed: true, Principal: model.None("the guarded knowledge base's reference, a lookup key: guardposture.go:194")},
				{Name: ColGuardProfile, Kind: model.KindText, Indexed: true, Principal: model.None("a closed guard-profile set: guardposture.go:51-58")},
				{Name: ColGuardReason, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: guardposture.go:46")},
				{Name: ColGuardUpdatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			},
			Indexes: []model.IndexSpec{{
				Name:    "sourcescope_guard_posture_uniq",
				Columns: []string{model.ColTenantID, ColSourceType, ColSourceRef},
				Unique:  true,
			}},
		},
		{
			Kind:             PostureRequestKind,
			Table:            postureRequestTable,
			WorkspaceLineage: model.WorkspaceLineageSpec{Column: ColPRWorkspaceID, Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden},
			Fields: []model.FieldSpec{
				{Name: ColPRSourceType, Kind: model.KindText, Indexed: true, Principal: model.None("the proposal's source type, a lookup key: posture.go:1042")},
				{Name: ColPRSourceRef, Kind: model.KindText, Indexed: true, Principal: model.None("the proposal's source reference or connector name, a lookup key: posture.go:1042")},
				{Name: ColPROp, Kind: model.KindText, Principal: model.None("a closed operation set: posture.go:31-46, posture.go:944")},
				{Name: ColPRTargetID, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the binding or assignment the request targets, loaded by id: posture.go:946, posture.go:1116")},
				{Name: ColPRProposed, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
				{Name: ColPRReason, Kind: model.KindText, Nullable: true, Principal: model.None("the relaxation reason, compared as the approval premise and rendered: posture.go:943, posture.go:102")},
				{Name: ColPRProposer, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassRestrict)},
				{Name: ColPRStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed status set: posture.go:48-50")},
				{Name: ColPRDecidedBy, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
				{Name: ColPRNote, Kind: model.KindText, Nullable: true, Principal: model.None("no writer sets it; rendered only: posture.go:108")},
				{Name: ColPRProposerUser, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassRestrict)},
				{Name: ColPRDecidedByUser, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassRestrict)},
				{Name: ColPRWorkspaceID, Kind: model.KindText, Nullable: true, Principal: model.None("the stored workspace whose department admin or owner may decide an access request, read as a workspace id by access_request_business.go:259 and :272")},
				{Name: ColPRApprovals, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassRestrict)},
			},
		},
	}
	for _, d := range descs {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}
