// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package deploy declares the tables of modules/deploy. It is a Community package:
// a build that withholds modules/deploy registers the same tables through its
// registry placeholder, so a binary swap between editions finds them.
package deploy

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	DefinitionKind  model.Kind = "deploy.definition"
	DefinitionTable            = "deploy_definition"
	RevisionKind    model.Kind = "deploy.revision"
	RevisionTable              = "deploy_revision"
	WiringKind      model.Kind = "deploy.wiring"
	WiringTable                = "deploy_wiring"
	OperationKind   model.Kind = "deploy.operation"
	OperationTable             = "deploy_operation"
)

// definition columns — the desired-state record (mutable lifecycle).
const (
	ColSubjectKind   = "subject_kind"    // "agent" | "mcp_server"
	ColSubjectRef    = "subject_ref"     // logical name / external id of the subject
	ColDefName       = "name"            // logical deployment name (unique per environment)
	ColEnvironment   = "environment"     // "prod" | "staging" | ...
	ColTarget        = "target"          // Inventory target ref, e.g. "docker.host/<host>", "k8s.namespace/<ns>"
	ColRuntime       = "runtime"         // executor kind: "docker" | "k8s" | ...
	ColDesiredStatus = "desired_status"  // "active" | "retired"
	ColCurrentVer    = "current_version" // version of the latest declared revision (desired)
	ColAppliedVer    = "applied_version" // version actually reconciled to infra (real); 0 = never applied
	ColSpecHash      = "spec_hash"       // hex SHA-256 of the current desired spec (no secrets)
	ColSourceRef     = "source_ref"      // GitOps source (redacted), e.g. "git:<repo>#<commit>"
	ColDeploymentID  = "deployment_id"   // link to the canonical core Deployment snapshot (real/applied state)
)

// revision columns — the append-only immutable spec history.
const (
	ColDefinitionRef = "definition_ref" // owning definition id
	ColRevNum        = "rev_num"        // monotone revision number ("version" is a reserved base column)
	ColSpec          = "spec"           // the typed, re-serialized desired spec (JSON); no secrets, refs only
	ColNote          = "note"           // bounded operator prose
	ColCreatedByCol  = "created_by"     // audit-actor string (provenance only)
)

// wiring columns — the declared PERMITTED connectivity (the contract).
const (
	ColAgentRef     = "agent_ref"     // origin: the agent external id / identity ref it runs as
	ColIdentityRef  = "identity_ref"  // the NHI identity ref bound (empty when attribution degraded)
	ColResourceKind = "resource_kind" // class of resource, e.g. "postgres.table", "r2.bucket", "http.api"
	ColResourceRef  = "resource_ref"  // redacted natural ref of the resource
	ColMode         = "mode"          // "read" | "readwrite"
	ColSecretRef    = "secret_ref"    // reference to a secret-store entry — NEVER a cleartext secret
	ColWiringStatus = "wiring_status" // "declared" | "applied" | "revoked"
	ColAttribution  = "attribution"   // "firm" (identity bound by the binder) | "degraded" (binder unavailable)
)

// operation columns — the append-only governance/result ledger.
const (
	ColOp          = "op"           // "plan" | "apply" | "verify" | "retire" | "rollback"
	ColFromVersion = "from_version" // applied version before the op
	ColToVersion   = "to_version"   // target version of the op
	ColPlanHash    = "plan_hash"    // hash of the transition the op is bound to (anti-TOCTOU)
	ColApprovalRef = "approval_ref" // the governance approval id (when gated)
	ColGateStatus  = "gate_status"  // effective decision consumed: approved/pending/expired/no_gate/not_required
	ColOpStatus    = "op_status"    // "planned" | "blocked" | "applied" | "verified" | "failed" | "rolled_back"
	ColActor       = "actor"        // audit-actor string (provenance)
	ColResult      = "result"       // short, non-sensitive outcome summary
	ColOccurredAt  = "occurred_at"  // when the op ran
)

// specDTO is the wire shape of a revision's desired spec, the type its principal
// declaration samples. It has the fields and JSON names of deploySpec in
// modules/deploy/spec.go, which decodes and re-serializes the stored value.
type specDTO struct {
	Image     string            `json:"image,omitempty"`
	Command   string            `json:"command,omitempty"`
	Replicas  int               `json:"replicas,omitempty"`
	Resources map[string]string `json:"resources,omitempty"`
	EnvRefs   []envRefDTO       `json:"env_refs,omitempty"`
	Wirings   []wiringDTO       `json:"wirings,omitempty"`
	Identity  *identityDTO      `json:"identity,omitempty"`
}

// envRefDTO is an environment value given by secret-store reference.
type envRefDTO struct {
	Name      string `json:"name"`
	SecretRef string `json:"secret_ref"`
}

// wiringDTO is one declared connection to an enterprise resource.
type wiringDTO struct {
	ResourceKind string `json:"resource_kind"`
	ResourceRef  string `json:"resource_ref"`
	Mode         string `json:"mode"`
	SecretRef    string `json:"secret_ref,omitempty"`
}

// identityDTO declares the per-agent identity intent.
type identityDTO struct {
	IdentityRef string `json:"identity_ref,omitempty"`
	Mint        bool   `json:"mint,omitempty"`
}

// Principal declarations shared by the descriptors below: what a stored column
// says about principals, with the reader lines that show it.
var (
	// The owning definition row id of a revision, wiring or operation row.
	pdeclNoneDefinitionRef = model.None("the owning deploy.definition row id, written from that row's own id: definitions.go:576, wiring.go:103, lifecycle.go:680")
	// The deployed agent or MCP server, never an account.
	pdeclNoneSubjectRef = model.None("the deployed agent or MCP server reference (subject_kind is refused unless agent or mcp_server: definitions.go:101), resolved against the agent roster by external id or name (cmd/olivares/deployidentity.go:189) and used as the kill-switch agent dimension (lifecycle.go:603); wiring.go:128 copies it into agent_ref")
	// A content fingerprint of the canonical desired spec.
	pdeclNoneSpecHash = model.None("hex SHA-256 of the canonical desired spec: spec.go:161, helpers.go:203")
	// A source-control reference, refused when it carries a credential.
	pdeclNoneSourceRef = model.None("a source provenance label, never a principal; credential-like values are refused and catalog applies compare it to the approved entry label: definitions.go:114, lifecycle.go")
	// A pointer into a secret store, never a secret and never a principal.
	pdeclNoneSecretRef = model.None("a secret-store reference <scheme>:<locator> from a closed scheme allow-list: helpers.go:260, helpers.go:284")
	// The enterprise resource a wiring connects to.
	pdeclNoneResource = model.None("the kind or natural reference of the enterprise resource a wiring reaches, published only as the edge resource: spec.go:50, wiring.go:144")
	// The permitted access mode of a wiring.
	pdeclNoneMode = model.None("an access mode from the closed set read|write|readwrite: spec.go:138")
	// A compute request key or value of the desired spec.
	pdeclNoneSpecResources = model.None("a compute request key or value such as cpu or mem, refused when it looks like a credential: spec.go:87")
	// The typed desired spec: decoded into the module's deploySpec and re-serialized from it.
	pdeclRevisionSpec = model.Nested(specDTO{}, model.ClassEvidence,
		model.Leaf("image", model.None("a container image or artifact reference, refused when it looks like a credential and handed to the executor: spec.go:77, lifecycle.go:116")),
		model.Leaf("command", model.None("an entrypoint override, refused when it looks like a credential and handed to the executor: spec.go:77, lifecycle.go:116")),
		model.Leaf("resources{key}", pdeclNoneSpecResources),
		model.Leaf("resources{}", pdeclNoneSpecResources),
		model.Leaf("env_refs[].name", model.None("an environment variable name, refused when it looks like a credential: spec.go:98")),
		model.Leaf("env_refs[].secret_ref", pdeclNoneSecretRef),
		model.Leaf("wirings[].resource_kind", pdeclNoneResource),
		model.Leaf("wirings[].resource_ref", pdeclNoneResource),
		model.Leaf("wirings[].mode", pdeclNoneMode),
		model.Leaf("wirings[].secret_ref", pdeclNoneSecretRef),
		model.Leaf("identity.identity_ref", model.None("the directory reference of the non-human identity the agent runs as, handed to the binder (wiring.go:76), whose governance endpoint refuses to bind a human identity: modules/governance/identity.go:188")),
	)
)

// Register declares the four entities of modules/deploy. The module's RegisterSchema,
// or its registry placeholder in a build that withholds it, calls it once, at store
// construction, before any Scope exists (S02 §7 /): the engine creates the
// tables, injects the base columns and attaches the tenant, audit and append-only
// guards. A module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): no column can hold a usable credential. A spec
// carries image/command/resource refs and SECRET REFERENCES only — validated by
// the typed-spec guard (lifecycle.go) before it is ever stored; secret_ref on a
// wiring is a secret-store reference, never the secret. The revision and
// operation tables are APPEND-ONLY so the version history and the change-of-infra
// evidence cannot be silently rewritten (docs/SECURITY-HARDENING.md).
//
// None of the four is descriptor-Audited: the privileged mutations each append a
// SEMANTIC self-audit attributed to the real principal in their own transaction
// (helpers.go auditEvent) — the who/what/version/approval the per-row engine
// audit could not attribute.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  DefinitionKind,
		Table: DefinitionTable,
		Fields: []model.FieldSpec{
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: model.None("closed set agent|mcp_server: definitions.go:101")},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColDefName, Kind: model.KindText, Indexed: true, Principal: model.None("the logical deployment name, rendered and used as the approval subject label: definitions.go:63, lifecycle.go:122")},
			{Name: ColEnvironment, Kind: model.KindText, Indexed: true, Principal: model.None("an environment label handed to the executor and used as a list filter: lifecycle.go:115, definitions.go:265")},
			{Name: ColTarget, Kind: model.KindText, Principal: model.None("an infrastructure target reference handed to the executor, refused when it looks like a credential: lifecycle.go:114, definitions.go:114")},
			{Name: ColRuntime, Kind: model.KindText, Principal: model.None("the executor runtime kind handed to the executor: lifecycle.go:114")},
			{Name: ColDesiredStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set active|retired: definitions.go:28, definitions.go:29")},
			{Name: ColCurrentVer, Kind: model.KindInt},
			{Name: ColAppliedVer, Kind: model.KindInt},
			{Name: ColSpecHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSpecHash},
			{Name: ColSourceRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSourceRef},
			{Name: ColDeploymentID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the linked core Deployment row id, read back only through the deployment repository: lifecycle.go:651, definitions.go:325")},
		},
		Indexes: []model.IndexSpec{{
			// One definition per (name, environment). The unique index leads with
			// tenant_id so it cannot couple tenants or leak existence.
			Name:    "deploy_definition_uniq",
			Columns: []string{model.ColTenantID, ColDefName, ColEnvironment},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       RevisionKind,
		Table:      RevisionTable,
		AppendOnly: true, // immutable spec history — the reversible source of truth (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColDefinitionRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneDefinitionRef},
			{Name: ColRevNum, Kind: model.KindInt, Indexed: true},
			{Name: ColSpec, Kind: model.KindJSON, Principal: pdeclRevisionSpec},
			{Name: ColSpecHash, Kind: model.KindText, Principal: pdeclNoneSpecHash},
			{Name: ColSourceRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSourceRef},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: model.None("a bounded operator note, only rendered: definitions.go:181, definitions.go:468")},
			{Name: ColCreatedByCol, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
		},
		Indexes: []model.IndexSpec{{
			// One revision row per (definition, version): monotone, gap-free history.
			Name:    "deploy_revision_uniq",
			Columns: []string{model.ColTenantID, ColDefinitionRef, ColRevNum},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  WiringKind,
		Table: WiringTable,
		Fields: []model.FieldSpec{
			{Name: ColDefinitionRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneDefinitionRef},
			{Name: ColAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColIdentityRef, Kind: model.KindText, Nullable: true, Principal: model.None("the bound identity's external id (modules/governance/identity.go:132), which the governance endpoint refuses for a human identity (modules/governance/identity.go:188), else the declared identity or agent subject ref (wiring.go:74, wiring.go:79); only rendered: wiring.go:223")},
			{Name: ColResourceKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneResource},
			{Name: ColResourceRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneResource},
			{Name: ColMode, Kind: model.KindText, Principal: pdeclNoneMode},
			{Name: ColSecretRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSecretRef},
			{Name: ColWiringStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set declared|applied|revoked: wiring.go:21, wiring.go:23")},
			{Name: ColAttribution, Kind: model.KindText, Principal: model.None("closed set firm|degraded: wiring.go:30, wiring.go:31")},
			{Name: ColRevNum, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// One declared edge per (definition, agent, resource, mode): re-applying
			// the same spec upserts in place rather than duplicating the wiring.
			Name:    "deploy_wiring_uniq",
			Columns: []string{model.ColTenantID, ColDefinitionRef, ColAgentRef, ColResourceRef, ColMode},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:       OperationKind,
		Table:      OperationTable,
		AppendOnly: true, // immutable change-management evidence (docs/SECURITY-HARDENING.md consumes it)
		Fields: []model.FieldSpec{
			{Name: ColDefinitionRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneDefinitionRef},
			{Name: ColOp, Kind: model.KindText, Indexed: true, Principal: model.None("closed set plan|apply|verify|retire: lifecycle.go:21, lifecycle.go:24")},
			{Name: ColFromVersion, Kind: model.KindInt},
			{Name: ColToVersion, Kind: model.KindInt},
			{Name: ColPlanHash, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("a hex SHA-256 binding an approval to one transition, compared only as a hash: helpers.go:210, lifecycle.go:314")},
			{Name: ColApprovalRef, Kind: model.KindText, Nullable: true, Principal: model.None("a governance approval reference (approval id, no-gate or break-glass handle) resolved only as an approval: cmd/olivares/internal/approvalcore/approvalcore.go:528, cmd/olivares/internal/approvalcore/approvalcore.go:531, cmd/olivares/internal/approvalcore/approvalcore.go:532; the stored copy is only rendered: operations.go:39")},
			{Name: ColGateStatus, Kind: model.KindText, Principal: model.None("a gate decision from the closed GateStatus set (ports.go:31, ports.go:42) the governance adapter maps into: cmd/olivares/internal/approvalcore/approvalcore.go:1151")},
			{Name: ColOpStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set of operation outcomes: lifecycle.go:29, lifecycle.go:36")},
			{Name: ColActor, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColResult, Kind: model.KindText, Nullable: true, Principal: model.None("a bounded outcome summary, only rendered: lifecycle.go:676, operations.go:40")},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	})
}
