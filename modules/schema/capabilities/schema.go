// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package capabilities declares the tables of modules/capabilities. It is a Community package:
// a build that withholds modules/capabilities registers the same tables through its
// registry placeholder, so a binary swap between editions finds every table.
package capabilities

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables.
const (
	ConfigKind    model.Kind = "capabilities.mcp_config"
	ConfigTable              = "capabilities_mcp_config"
	RevisionKind  model.Kind = "capabilities.config_revision"
	RevisionTable            = "capabilities_config_revision"
	WiringKind    model.Kind = "capabilities.wiring"
	WiringTable              = "capabilities_wiring"
	HealthKind    model.Kind = "capabilities.health"
	HealthTable              = "capabilities_health"
)

// Capability-connection origin kinds (the "who/what is connected").
const (
	OriginSession   = "session"
	OriginAgent     = "agent"
	OriginMCPServer = "mcp_server"
	// OriginWorkspace is the config SCOPE that DECLARES a capability (CLA-14): the
	// workspace/project whose static config tree wires a subagent/Skill/plugin/output-
	// style. It is the origin of a declared (signal_source=config) edge, distinct from
	// a session/agent that EXECUTED a capability at runtime.
	OriginWorkspace = "workspace"
)

// Capability kinds (the "to what" of a wiring edge). The first four are populated by
// runtime observation (a session/agent using an MCP server/tool/skill/resource); the
// declared kinds below are populated by the CLA-14 static-config feeder (a workspace
// that DECLARES a subagent/plugin/output-style — skills reuse CapSkill). The console
// distinguishes the two by signal_source (config vs otel/mcp_annotation/...), not by
// kind, so a capability seen both declared AND executing is one node with two sources.
const (
	CapMCPServer = "mcp_server"
	CapTool      = "tool"
	CapSkill     = "skill"
	CapResource  = "resource"
	// Declared-capability kinds (CLA-14). New VALUES in the existing capability_kind
	// column — no schema change; additive and coordinated with the data model.
	CapSubagent    = "subagent"
	CapPlugin      = "plugin"
	CapOutputStyle = "output_style"
	// (2.1.17x parity): a hook EVENT declared in settings.json (arbitrary
	// command/prompt execution wired into the agent loop — supply-chain-relevant
	// declared capability). Declared MCP servers (.mcp.json) reuse CapMCPServer so
	// a server seen both DECLARED and CONNECTED collapses onto one node with two
	// signal sources — the declared-vs-observed diff asks for.
	CapHook = "hook"
)

// Health subject kinds.
const (
	SubjMCPServer = "mcp_server"
	SubjSkill     = "skill"
	SubjSession   = "session"
)

// Derived connection states (never stored on a positive edge alone; the health
// row stores the last reported PROBLEM, and the catalog derives "connected" when
// a fresher connection signal exists — honest, read-time, never fabricated).
const (
	ConnConnected = "connected"
	ConnDegraded  = "degraded"
	ConnDown      = "down"
	ConnUnknown   = "unknown"
)

// mcp_config columns.
const (
	ColServerRef   = "server_ref"
	ColTransport   = "transport"
	ColEndpointRef = "endpoint_ref"
	ColScope       = "scope"
	ColSecretRefs  = "secret_refs"
	ColEnabled     = "enabled"
	ColNote        = "note"
	ColRevision    = "revision"
)

// config_revision columns (a snapshot plus who changed it; reuses the config
// column names above for the snapshot fields).
const (
	ColChangeActor  = "change_actor"
	ColChangeAction = "change_action"
	ColChangedAt    = "changed_at"
)

// wiring columns.
const (
	ColOriginKind     = "origin_kind"
	ColOriginRef      = "origin_ref"
	ColCapabilityKind = "capability_kind"
	ColCapabilityRef  = "capability_ref"
	ColToolRef        = "tool_ref"
	ColSignalSources  = "signal_sources"
	ColFirstSeen      = "first_seen"
	ColLastSeen       = "last_seen"
	ColOccurrence     = "occurrence_count"
)

// health columns.
const (
	ColSubjectKind = "subject_kind"
	ColSubjectRef  = "subject_ref"
	ColStatus      = "status"
	ColSeverity    = "severity"
	ColLastTitle   = "last_title"
	ColDetailHash  = "detail_hash"
	ColStatusAt    = "status_at"
)

// Principal declarations of the text and JSON columns above: what each stored
// value says about accounts, with the reader lines that show it.
var (
	// Managed config and its revision snapshot.
	PdeclNoneServerRef = model.None("an MCP server name, matched only against inventory server names: servers.go:153, servers.go:223")
	PdeclNoneTransport = model.None("a transport from a closed set: config.go:29, config.go:70")
	PdeclNoneEndpoint  = model.None("an MCP endpoint locator, refused when it carries inline credentials and only rendered: config.go:74, config.go:179, config.go:476")
	PdeclNoneScope     = model.None("an operator-set scope label, stored and rendered only: config.go:180, config.go:477")
	PdeclNoneNote      = model.None("operator prose, rendered only: config.go:181, config.go:478")
	PdeclSecretRefs    = model.Nested([]SecretRefDTO(nil), model.ClassEvidence,
		model.Leaf("[].name", model.None("the logical name of a referenced credential, decoded only for display: config.go:152, config.go:180")),
		model.Leaf("[].ref_kind", model.None("where a credential lives, from a closed set: config.go:33, config.go:88")),
		model.Leaf("[].ref", model.None("a locator of where a credential lives, refused when it holds the value and never resolved: config.go:97, config.go:180")),
		model.Leaf("[].hint", model.None("a short masked partial of a credential, length-bounded and rendered only: config.go:94, config.go:180")),
	)
	PdeclNoneChangeAction = model.None("the change verb, one of create, update or delete: config.go:284, config.go:334, config.go:369")

	// Wiring edges.
	PdeclNoneOriginKind     = model.None("an origin kind from a closed set: reactor.go:175")
	PdeclNoneOriginRef      = model.None("a session, agent, MCP server or workspace reference (identity origins are dropped), rendered as a graph node: reactor.go:175, wiring.go:150")
	PdeclNoneCapabilityKind = model.None("a capability kind from a closed set: reactor.go:101, reactor.go:195")
	PdeclNoneCapabilityRef  = model.None("an MCP server, tool, resource, skill or declared capability name: reactor.go:101, wiring.go:128")
	PdeclNoneToolRef        = model.None("a tool name, rendered only: reactor.go:116, reactor.go:155, wiring.go:35")
	PdeclSignalSources      = model.Nested([]string(nil), model.ClassEvidence,
		model.Leaf("[]", model.None("the name of the collector that produced an edge, rendered only: reactor.go:74, sdk/model/enums.go:47, wiring.go:36")),
	)

	// Health overlay.
	PdeclNoneSubjectKind = model.None("the kind label of a health finding's subject, used only as a lookup filter: servers.go:339, servers.go:393")
	// A health finding's subject kind is passed through unchanged (reactor.go:310),
	// so its reference may be any reported string and is matched against aliases.
	PdeclScanSubjectRef = model.Scan(model.ClassEvidence)
	PdeclNoneStatus     = model.None("a connection status from a closed set: reactor.go:86, reactor.go:298, servers.go:418")
	PdeclNoneSeverity   = model.None("a finding severity from a closed set: sdk/model/enums.go:153, reactor.go:303")
	PdeclNoneLastTitle  = model.None("a short display summary of a finding, rendered only: sdk/model/observation.go:239, servers.go:104")
	PdeclNoneDetailHash = model.None("a SHA-256 digest of a redacted finding detail, rendered only: connectors/mcp/mcp.go:251, servers.go:104")
)

// Register declares the module's owned entities. It satisfies the
// engine-side runtime.SchemaProvider seam (structural — no runtime import) and is
// called once, at store construction, before any Scope exists (S02 §7 /).
// The engine creates the tables, injects the base columns and attaches the tenant
// guards; a module cannot opt out of isolation.
//
// mcp_config is MINIMAL-DATA by construction: it has no column that could hold a
// usable credential — secret_refs holds REFERENCES (a logical name + a locator +
// an optional masked hint), never values, and the endpoint is a reference the
// create/update handler refuses to accept with inline credentials (docs/SECURITY-HARDENING.md).
//
// config_revision is APPEND-ONLY: the version history is immutable by the engine's
// guards (docs/SECURITY-HARDENING.md), so a config's lineage cannot be silently rewritten.
//
// Neither wiring nor health is descriptor-audited: both are high-frequency
// automated ingestion (like inventory's catalog overlay), and the catalog reads
// are RBAC-gated. The privileged, self-audited mutations are the config handlers,
// which append a semantic audit attributed to the real principal (config.go).
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ConfigKind,
		Table: ConfigTable,
		Fields: []model.FieldSpec{
			{Name: ColServerRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneServerRef},
			{Name: ColTransport, Kind: model.KindText, Principal: PdeclNoneTransport},
			{Name: ColEndpointRef, Kind: model.KindText, Nullable: true, Principal: PdeclNoneEndpoint},
			{Name: ColScope, Kind: model.KindText, Nullable: true, Principal: PdeclNoneScope},
			{Name: ColSecretRefs, Kind: model.KindJSON, Nullable: true, Principal: PdeclSecretRefs},
			{Name: ColEnabled, Kind: model.KindBool},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: PdeclNoneNote},
			{Name: ColRevision, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// One managed config per MCP server. Unique index leads with tenant_id
			// so it cannot couple tenants or leak existence.
			Name:    "capabilities_mcp_config_uniq",
			Columns: []string{model.ColTenantID, ColServerRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       RevisionKind,
		Table:      RevisionTable,
		AppendOnly: true, // immutable version history (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColServerRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneServerRef},
			{Name: ColRevision, Kind: model.KindInt},
			{Name: ColTransport, Kind: model.KindText, Principal: PdeclNoneTransport},
			{Name: ColEndpointRef, Kind: model.KindText, Nullable: true, Principal: PdeclNoneEndpoint},
			{Name: ColScope, Kind: model.KindText, Nullable: true, Principal: PdeclNoneScope},
			{Name: ColSecretRefs, Kind: model.KindJSON, Nullable: true, Principal: PdeclSecretRefs},
			{Name: ColEnabled, Kind: model.KindBool},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: PdeclNoneNote},
			{Name: ColChangeActor, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColChangeAction, Kind: model.KindText, Principal: PdeclNoneChangeAction},
			{Name: ColChangedAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			Name:    "capabilities_config_revision_uniq",
			Columns: []string{model.ColTenantID, ColServerRef, ColRevision},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  WiringKind,
		Table: WiringTable,
		Fields: []model.FieldSpec{
			{Name: ColOriginKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneOriginKind},
			{Name: ColOriginRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneOriginRef},
			{Name: ColCapabilityKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneCapabilityKind},
			{Name: ColCapabilityRef, Kind: model.KindText, Indexed: true, Principal: PdeclNoneCapabilityRef},
			{Name: ColToolRef, Kind: model.KindText, Nullable: true, Principal: PdeclNoneToolRef},
			{Name: ColSignalSources, Kind: model.KindJSON, Nullable: true, Principal: PdeclSignalSources},
			{Name: ColFirstSeen, Kind: model.KindTimestamp},
			{Name: ColLastSeen, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColOccurrence, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// One wiring edge per (origin, capability). Unique index leads with
			// tenant_id.
			Name:    "capabilities_wiring_uniq",
			Columns: []string{model.ColTenantID, ColOriginKind, ColOriginRef, ColCapabilityKind, ColCapabilityRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  HealthKind,
		Table: HealthTable,
		Fields: []model.FieldSpec{
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectKind},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclScanSubjectRef},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: PdeclNoneStatus},
			{Name: ColSeverity, Kind: model.KindText, Nullable: true, Principal: PdeclNoneSeverity},
			{Name: ColLastTitle, Kind: model.KindText, Nullable: true, Principal: PdeclNoneLastTitle},
			{Name: ColDetailHash, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetailHash},
			{Name: ColStatusAt, Kind: model.KindTimestamp},
			{Name: ColOccurrence, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			Name:    "capabilities_health_uniq",
			Columns: []string{model.ColTenantID, ColSubjectKind, ColSubjectRef},
			Unique:  true,
		}},
	})
}

// SecretRefDTO is a REFERENCE to a credential an MCP server needs — its logical
// name, where it lives (ref_kind + ref locator) and an optional masked hint. It
// is MINIMAL-DATA by construction: there is deliberately no value field, so a
// usable credential cannot be persisted, and the decoder rejects unknown fields
// (so a client cannot smuggle one in).
type SecretRefDTO struct {
	Name    string `json:"name"`
	RefKind string `json:"ref_kind"`
	Ref     string `json:"ref"`
	Hint    string `json:"hint,omitempty"`
}
