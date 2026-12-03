// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package inventory declares the tables of modules/inventory. It is a Community package:
// a build that withholds modules/inventory registers the same tables through its
// registry placeholder, so a binary swap between editions finds every table.
package inventory

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// Entity-kind labels for catalog entries. They name the core entity a catalog
// entry overlays, so a UI can group and filter the estate by kind.
const (
	KindSession   = "session"
	KindAgent     = "agent"
	KindIdentity  = "identity"
	KindMCPServer = "mcp_server"
	KindTool      = "tool"
	KindResource  = "resource"
	KindSkill     = "skill"
	KindModel     = "model"
	KindProvider  = "provider"
)

// Catalog-entry status values: active while the entity keeps being observed,
// stale once it has gone unseen past the threshold (a discovery gap, docs/SECURITY-HARDENING.md).
const (
	StatusActive = "active"
	StatusStale  = "stale"
)

// CatalogEntryKind is the registered kind of the module's owned entity.
const CatalogEntryKind model.Kind = "inventory.catalog_entry"

// CatalogEntryTable is its physical table.
const CatalogEntryTable = "inventory_catalog_entry"

// FreshnessSweepKind is the durable progress of the staleness sweep, one row per
// tenant. It is the whole of C2a's new state: where a cycle got to, so a restart
// resumes instead of starting the catalog again, and which cutoff was last
// carried to the end.
const FreshnessSweepKind model.Kind = "inventory.freshness_sweep"

// FreshnessSweepTable is its physical table.
const FreshnessSweepTable = "inventory_freshness_sweep"

// freshness-sweep columns. All three are NULLABLE and all three mean "not yet"
// when unset — the row is created lazily on a tenant's first turn, never
// backfilled.
const (
	// ColCycleCutoffAt is the FIXED cutoff of the cycle in progress; unset means
	// no cycle is open. Fixing it is what stops a long cycle from chasing the
	// clock: every page of one cycle is judged against the same instant.
	ColCycleCutoffAt = "cycle_cutoff_at"
	// ColCatalogCursor is the opaque keyset cursor of the last catalog Page of
	// the open cycle. It is the store's own cursor, never a sort of our own.
	ColCatalogCursor = "catalog_cursor"
	// ColLastCompletedCutoffAt is the greatest cutoff whose cycle reached the end
	// of the catalog. It records a finished SWEEP, and nothing more: it is not a
	// claim that any source was completely enumerated.
	ColLastCompletedCutoffAt = "last_completed_cutoff_at"
)

// The observation provenance entities and their tables.
const (
	ObservationReceiptKind  model.Kind = "inventory.observation_receipt"
	ObservationMemberKind   model.Kind = "inventory.observation_member"
	ObservationConflictKind model.Kind = "inventory.observation_conflict"
	ColReceiptKey                      = "receipt_key"
	ColReceiptID                       = "receipt_id"
	ColEventID                         = "event_id"
	ColFactsHash                       = "facts_hash"
	ColFacts                           = "facts"
	ColDeliveries                      = "deliveries"
	ColMemberCount                     = "member_count"
	ColMemberOrdinal                   = "member_ordinal"
	ColObservationKey                  = "observation_key"
	ColSourceID                        = "source_id"
)

// catalog-entry columns.
const (
	ColEntityKind    = "entity_kind"
	ColEntityID      = "entity_id"
	ColName          = "name"
	ColRef           = "ref"
	ColStatus        = "status"
	ColSignalSources = "signal_sources"
	ColHosts         = "hosts"
	ColFirstSeen     = "first_seen"
	ColLastSeen      = "last_seen"
	ColOccurredAt    = "occurred_at"
	ColOccurrence    = "occurrence_count"
)

// Principal declarations of the module's text, JSON and UUID columns
// (core/model/principal_decl.go). Every None cites the writer or reader lines
// that show the value names no account.
var (
	// PdeclObservedRef is a connector's natural reference for an observed entity.
	// For an identity origin it is the source system's own reference for a person
	// or credential (materialize.go:77-79), so it is matched against every account
	// alias as evidence of what was observed; no reader grants anything from it.
	PdeclObservedRef = model.Scan(model.ClassEvidence)
	// PdeclEntityID is the id of the core entity a catalog entry overlays; for the
	// identity kind it is a row of the identity roster (entities.go:77-88).
	PdeclEntityID = model.Ref(model.EncodeIdentity, model.ClassEvidence)

	// Values that name no account.
	PdeclNoneEntityKind     = model.None("an entity-kind label the materializer sets from the module's kind constants: materialize.go:54-66, materialize.go:114, materialize.go:291")
	PdeclNoneStatus         = model.None("the catalog liveness state, active or stale: catalog.go:58, catalog.go:323")
	PdeclNoneSignal         = model.None("a signal-source label naming the collector class: sdk/model/enums.go:44-47, materialize.go:34-37, materialize.go:283")
	PdeclNoneHost           = model.None("the host an edge was observed on; no producer supplies one yet: refs.go:79-83")
	PdeclNoneCursor         = model.None("the store's opaque keyset cursor, stored and handed back unchanged: catalog.go:306-313, catalog.go:330")
	PdeclNoneReceiptKey     = model.None("a digest of the delivering event id, used as the replay key: provenance.go:121-126, provenance.go:134")
	PdeclNoneEventID        = model.None("the bus event id, compared only for replay identity: provenance.go:140, provenance.go:154")
	PdeclNoneFactsHash      = model.None("a SHA-256 digest of the stored facts text: provenance.go:119, provenance.go:142, provenance_read.go:374")
	PdeclNoneReceiptID      = model.None("the id of this module's own observation receipt row: provenance.go:187, provenance.go:217")
	PdeclNoneObservationKey = model.None("a digest of the source-qualified native reference: provenance.go:176-185, provenance_read.go:478")
	PdeclNoneSourceID       = model.None("the persistent id of a configured ingestion source's roster row: cmd/olivares/reconcile.go:112, provenance.go:175")
	PdeclNoneInstant        = model.None("a canonical instant text: provenance.go:72-77, provenance_read.go:466")

	// JSON string sets of signal sources and hosts (catalog.go:59-60, catalog.go:398-408).
	PdeclSignalSources = model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", PdeclNoneSignal))
	PdeclHosts         = model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", PdeclNoneHost))

	// PdeclFacts is the projected observation a receipt or a conflicting
	// redelivery stores (provenance.go:115, provenance.go:155, provenance.go:217).
	PdeclFacts = model.Nested(FactsV1{}, model.ClassEvidence,
		model.Leaf("type", model.None("the first-party observation type, one of two: provenance_read.go:383-394")),
		model.Leaf("source_label", model.None("the ingestion instance label, which identifies no user: sdk/event/event.go:76-78")),
		model.Leaf("registration_state", model.None("a closed registration state: provenance.go:86-92, provenance_read.go:395-404")),
		model.Leaf("registration.BindingRef", model.None("an approved provider-binding reference stamped by the host: modules/sessions/provider_source_admission.go:50")),
		model.Leaf("registration.SourceID", PdeclNoneSourceID),
		model.Leaf("registration.EnvironmentRef", model.None("the persistent execution-environment id of the node that applied the registration: cmd/olivares/reconcile.go:112")),
		model.Leaf("envelope_occurred_at", PdeclNoneInstant),
		model.Leaf("edge.OriginKind", model.None("the origin kind label the materializer switches on: materialize.go:54-68")),
		model.Leaf("edge.OriginRef", PdeclObservedRef),
		model.Leaf("edge.ResourceKind", model.None("the resource kind label the materializer switches on: materialize.go:86-89")),
		model.Leaf("edge.ResourceRef", PdeclObservedRef),
		model.Leaf("edge.ToolRef", model.None("a tool or operation name, materialized as a Tool: materialize.go:259-264")),
		model.Leaf("edge.Mode", model.None("a closed access mode: sdk/model/enums.go:35-42")),
		model.Leaf("edge.Signal", PdeclNoneSignal),
		model.Leaf("edge.Confidence", model.None("a closed confidence level: sdk/model/enums.go:140-146")),
		model.Leaf("edge.OccurredAt", PdeclNoneInstant),
		model.Leaf("cost.ProviderRef", model.None("a provider name, materialized as a Provider: materialize.go:288")),
		model.Leaf("cost.ModelRef", model.None("a model name, materialized as a Model: materialize.go:296")),
		model.Leaf("cost.Gateway", model.None("the deployment surface label a model call was served through: sdk/model/enums.go:200-206")),
		model.Leaf("cost.OccurredAt", PdeclNoneInstant),
	)

	// PdeclMemberFacts is one committed member of a receipt (provenance.go:169, provenance.go:189).
	PdeclMemberFacts = model.Nested(ObservationMember{}, model.ClassEvidence,
		model.Leaf("kind", PdeclNoneEntityKind),
		model.Leaf("catalog_entity_id", PdeclEntityID),
		model.Leaf("native.namespace", model.None("a kind or gateway namespace label: provenance.go:277, materialize.go:73-76, materialize.go:291")),
		model.Leaf("native.parent", model.None("the MCP server, origin agent or provider the entity sits under: provenance.go:261, provenance.go:267, provenance.go:275, provenance.go:279, materialize.go:300")),
		model.Leaf("native.ref", PdeclObservedRef),
		model.Leaf("Name", PdeclObservedRef),
		model.Leaf("Ref", PdeclObservedRef),
		model.Leaf("Signal", PdeclNoneSignal),
		model.Leaf("Host", PdeclNoneHost),
		model.Leaf("occurred_at", PdeclNoneInstant),
	)
)

// Register declares the module's owned catalog-entry entity. It satisfies
// the engine-side runtime.SchemaProvider seam (structural, so the module need
// not import the runtime package) and is called once, at store-construction
// time, before any Scope exists (S02 §7 /). The engine creates the table,
// injects the base columns and attaches the tenant guards — a module cannot opt
// out of isolation.
//
// The catalog entry is a discovery overlay over a core entity: it records how an
// entity was discovered (the signal sources that saw it, optional hosts), when
// it was first and last seen, how many times, and whether it is still live. It
// is deliberately NOT audited: discovery is high-frequency automated ingestion
// (like the AccessEdge upsert), not a security-sensitive mutation, and reads of
// the catalog are gated by RBAC at the API.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  CatalogEntryKind,
		Table: CatalogEntryTable,
		Fields: []model.FieldSpec{
			{Name: ColEntityKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneEntityKind},
			{Name: ColEntityID, Kind: model.KindUUID, Principal: PdeclEntityID},
			{Name: ColName, Kind: model.KindText, Principal: PdeclObservedRef},
			{Name: ColRef, Kind: model.KindText, Nullable: true, Principal: PdeclObservedRef},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: PdeclNoneStatus},
			{Name: ColSignalSources, Kind: model.KindJSON, Nullable: true, Principal: PdeclSignalSources},
			{Name: ColHosts, Kind: model.KindJSON, Nullable: true, Principal: PdeclHosts},
			{Name: ColFirstSeen, Kind: model.KindTimestamp},
			{Name: ColLastSeen, Kind: model.KindTimestamp, Indexed: true},
			// occurred_at is the instant the SOURCE says the fact happened, as the source
			// declared it — NULL when it declared none, never filled from our clock. It is
			// the other half of the planner decision A: last_seen answers "when did this
			// platform last SEE it", this answers "when does the source say it happened",
			// and conflating them is what made last_seen unusable as either.
			//
			// NULLABLE IS LOAD-BEARING, not a style choice: sqlstore reconciles an existing
			// table by ALTER TABLE ADD COLUMN only for nullable fields and REFUSES a
			// non-nullable one (core/internal/store/sqlstore/schema.go:688-693), so this
			// FieldSpec IS the additive migration for deployments that already have the table.
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColOccurrence, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// One catalog entry per (kind, entity): a unique index keyed on
			// tenant_id first (requires it; a unique index that did not
			// start with tenant_id would couple tenants and leak existence).
			Name:    "inventory_catalog_entry_uniq",
			Columns: []string{model.ColTenantID, ColEntityKind, ColEntityID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}
	if err := RegisterFreshnessSweepSchema(reg); err != nil {
		return err
	}
	if err := RegisterProvenanceSchema(reg); err != nil {
		return err
	}
	return RegisterCoverageSchema(reg)
}

// RegisterFreshnessSweepSchema declares the sweep's durable progress.
//
// It is NOT audited, for the same reason the catalog entry is not: this is
// high-frequency automated bookkeeping about where a background pass got to, not
// a security-sensitive mutation. It carries no source, family, selector,
// revision or projection status — those belong to the later per-source result
// work, and putting them here would turn a freshness cursor into a second
// ledger.
//
// The unique index leads with tenant_id and contains nothing else, so
// "at most one progress row per tenant" is enforced by the database rather than
// by every caller remembering it; a concurrent first turn loses the race as a
// VISIBLE conflict and the next turn reopens the winning row.
//
// Every field is nullable on purpose. It is what lets the store's strictly
// additive reconciler bring an existing deployment forward (a non-nullable
// column would be refused, core/internal/store/sqlstore/schema.go:688-693), and
// it is what lets the row be created lazily and empty on a tenant's first turn
// instead of demanding a backfill over the whole directory.
func RegisterFreshnessSweepSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  FreshnessSweepKind,
		Table: FreshnessSweepTable,
		Fields: []model.FieldSpec{
			{Name: ColCycleCutoffAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColCatalogCursor, Kind: model.KindText, Nullable: true, Principal: PdeclNoneCursor},
			{Name: ColLastCompletedCutoffAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "inventory_freshness_sweep_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}

// These are additive, module-owned evidence projections. No columns are added
// to core or the legacy catalog, and no workspace lineage/authority is declared.
// Old writers simply leave this evidence absent. C1 has no receipt retention;
// any later retention policy must explicitly bound its replay guarantee.
func RegisterProvenanceSchema(reg store.ExtensionRegistry) error {
	for _, d := range []model.EntityDescriptor{
		{Kind: ObservationReceiptKind, Table: "inventory_observation_receipt", Fields: []model.FieldSpec{
			{Name: ColReceiptKey, Kind: model.KindText, Principal: PdeclNoneReceiptKey},
			{Name: ColEventID, Kind: model.KindText, Nullable: true, Principal: PdeclNoneEventID},
			{Name: ColFactsHash, Kind: model.KindText, Principal: PdeclNoneFactsHash},
			{Name: ColFacts, Kind: model.KindJSON, Principal: PdeclFacts},
			{Name: ColFirstSeen, Kind: model.KindTimestamp},
			{Name: ColLastSeen, Kind: model.KindTimestamp},
			{Name: ColDeliveries, Kind: model.KindInt},
			{Name: ColMemberCount, Kind: model.KindInt},
			{Name: ColCollectionLink, Kind: model.KindJSON, Nullable: true, Principal: PdeclCollectionLink},
		}, Indexes: []model.IndexSpec{{Name: "inventory_receipt_uniq", Columns: []string{model.ColTenantID, ColReceiptKey}, Unique: true}}},
		{Kind: ObservationMemberKind, Table: "inventory_observation_member", Fields: []model.FieldSpec{
			{Name: ColReceiptID, Kind: model.KindUUID, Indexed: true, Principal: PdeclNoneReceiptID},
			{Name: ColMemberOrdinal, Kind: model.KindInt},
			{Name: ColObservationKey, Kind: model.KindText, Nullable: true, Indexed: true, Principal: PdeclNoneObservationKey},
			{Name: ColSourceID, Kind: model.KindText, Nullable: true, Indexed: true, Principal: PdeclNoneSourceID},
			{Name: ColEntityKind, Kind: model.KindText, Principal: PdeclNoneEntityKind},
			{Name: ColEntityID, Kind: model.KindUUID, Principal: PdeclEntityID},
			{Name: ColFacts, Kind: model.KindJSON, Principal: PdeclMemberFacts},
		}, Indexes: []model.IndexSpec{
			{Name: "inventory_member_uniq", Columns: []string{model.ColTenantID, ColReceiptID, ColMemberOrdinal}, Unique: true},
			// C3 read index: the observation history of ONE entity is a DISTINCT
			// projection of receipt_id under (tenant, entity_kind, entity_id), ordered and
			// keyset-anchored on receipt_id (provenance_read.go). Leading with the two
			// equality columns and ending with the projected column lets both engines
			// answer that page from the index without visiting the members of every other
			// entity the tenant ever observed. Additive: no row, column or C1 semantics
			// change; the reconciler adds it with CREATE INDEX IF NOT EXISTS on reopen.
			{Name: "inventory_member_entity_receipt", Columns: []string{model.ColTenantID, ColEntityKind, ColEntityID, ColReceiptID}},
		}},
		{Kind: ObservationConflictKind, Table: "inventory_observation_conflict", Fields: []model.FieldSpec{
			{Name: ColReceiptID, Kind: model.KindUUID, Principal: PdeclNoneReceiptID},
			{Name: ColFactsHash, Kind: model.KindText, Principal: PdeclNoneFactsHash},
			{Name: ColFacts, Kind: model.KindJSON, Principal: PdeclFacts},
			{Name: ColFirstSeen, Kind: model.KindTimestamp},
			{Name: ColLastSeen, Kind: model.KindTimestamp},
			{Name: ColDeliveries, Kind: model.KindInt},
		}, Indexes: []model.IndexSpec{
			{Name: "inventory_conflict_uniq", Columns: []string{model.ColTenantID, ColReceiptID, ColFactsHash}, Unique: true},
			// C3 read index: "does at least one retained conflicting variant exist for
			// this receipt" is a Limit-1 List by receipt_id in the default id order. The
			// unique index above ends in facts_hash, so it can find the rows but not
			// hand them back in id order; this one does. Additive, like the member index.
			{Name: "inventory_conflict_receipt_page", Columns: []string{model.ColTenantID, ColReceiptID, model.ColID}},
		}},
	} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}

// The collection coverage tables (coverage.go): their entities and columns.
const (
	CollectionRunKind       model.Kind = "inventory.collection_run"
	CollectionSourceKind    model.Kind = "inventory.collection_source"
	CollectionScopeKind     model.Kind = "inventory.collection_scope"
	CollectionAdmissionKind model.Kind = "inventory.collection_admission"
	CollectionRejectionKind model.Kind = "inventory.collection_rejection"
	ColCollectionLink                  = "collection_link"
	CRun                               = "run_id"
	CSourceKey                         = "source_key"
	CRevision                          = "source_revision"
	CEnvironment                       = "environment_ref"
	COrder                             = "run_order"
	CScopeKey                          = "scope_key"
	CContract                          = "scope_contract"
	CFamily                            = "family"
	CRequested                         = "requested_scope"
	CFulfilled                         = "fulfilled_scope"
	CSelectors                         = "selectors"
	CHostStart                         = "host_started_at"
	CProducerStart                     = "producer_started_at"
	CHostFinish                        = "host_finished_at"
	CProducerFinish                    = "producer_finished_at"
	CState                             = "result_state"
	CReason                            = "result_reason"
	CTerminal                          = "terminal_hash"
	CAdmitted                          = "admitted_count"
	CCommitted                         = "committed_count"
	CExpected                          = "expected_count"
	CProjection                        = "projection_state"
	CQualified                         = "qualified_at"
	CRejected                          = "rejection_reason"
	CLastQualified                     = "last_qualified_run"
)

// Principal declarations of the collection coverage columns.
var (
	PdeclCollectionRunID        = model.None("opaque host run ID; coverage.go:147 compares it to the retained run and qualification pointers, never resolves an account")
	PdeclCollectionFingerprint  = model.None("SHA-256 of versioned source/scope/terminal facts; coverage.go:69 and sdk/model/inventory_coverage.go:56 construct them for equality and indexing")
	PdeclCollectionDigest       = model.None("digest of exact admitted event identity and payload; sdk/event/event.go:296 binds the retained member, never resolves an account")
	PdeclCollectionRejectionKey = model.None("SHA-256 of run/event/reason, compared only to make refusal evidence idempotent: coverage.go:341")
	PdeclCollectionEnvironment  = model.None("opened source environment identity, compared with the host snapshot; coverage.go:387 and sdk/event/event.go:266")
	PdeclCollectionVocabulary   = model.None("closed coverage state, reason or versioned query/family label; sdk/model/inventory_coverage.go:33 and sdk/model/inventory_coverage.go:108 constrain the vocabulary")
	PdeclCollectionSelectors    = model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("explicit Azure subscription IDs restricted to ASCII letters, digits and hyphens by sdk/model/inventory_coverage.go:33; sdk/model/inventory_coverage.go:63 matches resource scope, never an account")))
	PdeclCollectionLink         = model.Nested(event.InventoryMember{}, model.ClassEvidence, model.Leaf("run_id", PdeclCollectionRunID), model.Leaf("digest", PdeclCollectionDigest))
)

// RegisterCoverageSchema is part of the table declarations of this package.
func RegisterCoverageSchema(reg store.ExtensionRegistry) error {
	text := func(name string, nullable bool, decl *model.ColumnDecl) model.FieldSpec {
		return model.FieldSpec{Name: name, Kind: model.KindText, Nullable: nullable, Principal: decl}
	}
	integer := func(name string) model.FieldSpec { return model.FieldSpec{Name: name, Kind: model.KindInt} }
	stamp := func(name string, nullable bool) model.FieldSpec {
		return model.FieldSpec{Name: name, Kind: model.KindTimestamp, Nullable: nullable}
	}
	idDeclarations := map[string]*model.ColumnDecl{
		CRun: PdeclCollectionRunID, CLastQualified: PdeclCollectionRunID,
		CSourceKey: PdeclCollectionFingerprint, CScopeKey: PdeclCollectionFingerprint,
		CRequested: PdeclCollectionFingerprint, CFulfilled: PdeclCollectionFingerprint, CTerminal: PdeclCollectionFingerprint,
		ColSourceID: PdeclNoneSourceID, CEnvironment: PdeclCollectionEnvironment,
		ColEventID: PdeclNoneEventID, ColReceiptID: PdeclNoneReceiptID,
		ColReceiptKey: PdeclCollectionRejectionKey, ColFactsHash: PdeclCollectionDigest,
	}
	id := func(name string, nullable bool) model.FieldSpec { return text(name, nullable, idDeclarations[name]) }
	vocabulary := func(name string, nullable bool) model.FieldSpec {
		return text(name, nullable, PdeclCollectionVocabulary)
	}
	unique := func(name string, cols ...string) model.IndexSpec {
		return model.IndexSpec{Name: name, Columns: append([]string{model.ColTenantID}, cols...), Unique: true}
	}
	for _, d := range []model.EntityDescriptor{
		{Kind: CollectionSourceKind, Table: "inventory_collection_source", Fields: []model.FieldSpec{
			id(CSourceKey, false), id(ColSourceID, false), integer(CRevision),
			id(CEnvironment, false), integer(COrder), id(CRun, false),
		}, Indexes: []model.IndexSpec{unique("inventory_collection_source_uniq", CSourceKey)}},
		{Kind: CollectionRunKind, Table: "inventory_collection_run", Fields: []model.FieldSpec{
			id(CRun, false), id(CSourceKey, false), id(ColSourceID, false), integer(CRevision),
			id(CEnvironment, false), integer(COrder), id(CScopeKey, true),
			vocabulary(CContract, true), vocabulary(CFamily, true), id(CRequested, true), id(CFulfilled, true),
			{Name: CSelectors, Kind: model.KindJSON, Nullable: true, Principal: PdeclCollectionSelectors},
			stamp(CHostStart, false), stamp(CProducerStart, true), stamp(CHostFinish, true), stamp(CProducerFinish, true),
			vocabulary(CState, false), vocabulary(CReason, false), id(CTerminal, true),
			integer(CAdmitted), integer(CCommitted), integer(CExpected),
			vocabulary(CProjection, false), stamp(CQualified, true), vocabulary(CRejected, true),
		}, Indexes: []model.IndexSpec{unique("inventory_collection_run_uniq", CRun)}},
		{Kind: CollectionScopeKind, Table: "inventory_collection_scope", Fields: []model.FieldSpec{
			id(CScopeKey, false), id(CLastQualified, false), integer(COrder),
		}, Indexes: []model.IndexSpec{unique("inventory_collection_scope_uniq", CScopeKey)}},
		{Kind: CollectionAdmissionKind, Table: "inventory_collection_admission", Fields: []model.FieldSpec{
			id(CRun, false), id(ColEventID, false), integer(ColMemberOrdinal),
			id(ColFactsHash, false), id(ColReceiptID, true), stamp(ColFirstSeen, true),
		}, Indexes: []model.IndexSpec{
			unique("inventory_collection_event_uniq", ColEventID),
			unique("inventory_collection_ordinal_uniq", CRun, ColMemberOrdinal),
		}},
		{Kind: CollectionRejectionKind, Table: "inventory_collection_rejection", Fields: []model.FieldSpec{
			id(ColReceiptKey, false), id(CRun, false), id(ColEventID, false),
			vocabulary(CReason, false), stamp(ColFirstSeen, false),
		}, Indexes: []model.IndexSpec{unique("inventory_collection_reject_uniq", ColReceiptKey)}},
	} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}

// FactsV1 is deliberately a projection: no labels, money, prompts or
// connector config. A change only in an omitted field is not a C1 fact conflict.
// Changing this shape/meaning requires a new version, not rehashing old receipts.
type FactsV1 struct {
	Version            int                       `json:"version"`
	Type               event.Type                `json:"type"`
	SourceLabel        string                    `json:"source_label"`
	RegistrationState  string                    `json:"registration_state"`
	Registration       *event.SourceRegistration `json:"registration"`
	EnvelopeOccurredAt string                    `json:"envelope_occurred_at"`
	Edge               *ProjectedEdge            `json:"edge,omitempty"`
	Cost               *ProjectedCost            `json:"cost,omitempty"`
}

// ObservationMember is part of the table declarations of this package.
type ObservationMember struct {
	Kind                    string          `json:"kind"`
	EntityID                model.ID        `json:"catalog_entity_id"`
	Native                  NativeReference `json:"native"`
	Name, Ref, Signal, Host string
	OccurredAt              string `json:"occurred_at"`
}

// NativeReference names only context supplied by the observation. Empty namespace
// or parent remains unknown; an editable source label is never a namespace.
type NativeReference struct {
	Namespace string `json:"namespace"`
	Parent    string `json:"parent"`
	Ref       string `json:"ref"`
}

// ProjectedEdge is part of the table declarations of this package.
type ProjectedEdge struct {
	OriginKind, OriginRef, ResourceKind, ResourceRef, ToolRef string
	Mode                                                      sdkmodel.AccessMode
	Signal                                                    sdkmodel.SignalSource
	Confidence                                                sdkmodel.Confidence
	OccurredAt                                                string
}

// ProjectedCost is part of the table declarations of this package.
type ProjectedCost struct {
	ProviderRef, ModelRef, Gateway, OccurredAt string
}
