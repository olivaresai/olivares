// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package notify declares the tables of modules/notify. It is a Community package:
// a build that withholds modules/notify registers the same tables through its
// registry placeholder, so a binary swap between editions finds every table.
package notify

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables. Tables are "notify_<entity>";
// kinds are "notify.<entity>". The longest, notify_delivery (15 chars), is within
// the 40-char module-table cap.
const (
	RouteKind     model.Kind = "notify.route"
	RouteTable               = "notify_route"
	DeliveryKind  model.Kind = "notify.delivery"
	DeliveryTable            = "notify_delivery"
	OutboxKind    model.Kind = "notify.outbox"
	OutboxTable              = "notify_outbox"
)

// route columns — a tenant routing rule: a predicate over the finding stream → a
// named destination, with dedup/throttle windows. MUTABLE lifecycle. The match_*
// columns are comma-separated value sets ("" = match-all for that dimension). NO
// destination credential is stored here — only the non-secret destination NAME.
const (
	ColName          = "name"
	ColEnabled       = "enabled"
	ColMatchTypes    = "match_types"         // csv of event.Type (e.g. "finding.reported"); "" = any
	ColMatchKinds    = "match_kinds"         // csv of finding-kind globs (e.g. "health_*,security_*"); "" = any
	ColMinSeverity   = "min_severity"        // info|low|medium|high|critical; "" = any
	ColMatchSources  = "match_sources"       // csv of emitter module names; "" = any
	ColMatchSubjects = "match_subject_kinds" // csv of subject kinds; "" = any
	ColDestination   = "destination"         // the provisioned destination NAME
	ColDedupWindow   = "dedup_window_seconds"
	ColThrottleWin   = "throttle_window_seconds"
	ColPriority      = "priority" // lower fires first
	ColOwnerActor    = "owner_actor"
	ColOwnerActorK   = "owner_actor_kind"
)

// delivery columns — the APPEND-ONLY evidence ledger of every delivery ATTEMPT
// (the "what was sent, to whom, why, outcome" trail). NO payload/secret — only the
// already-safe finding metadata and a one-way correlation dedup_key.
const (
	ColDelRouteRef    = "route_ref"
	ColDelDestination = "destination"
	ColDelEventType   = "event_type"
	ColDelKind        = "finding_kind"
	ColDelSeverity    = "severity"
	ColDelSubjectKind = "subject_kind"
	ColDelSubjectRef  = "subject_ref"
	ColDelTitle       = "title" // short, non-sensitive
	ColDelDedupKey    = "dedup_key"
	// ColDelStatus: claimed (in-flight reservation) then
	// delivered|failed|rejected|no_dispatcher|unknown_destination. "rejected" is the
	// destination having READ the payload and refused it (or accepted only part of
	// it), which is distinct from "failed" — we could not reach it — because the two
	// call for opposite handling and an operator triaging the ledger needs to tell
	// them apart. The column is free text with no CHECK, so the set grows without a
	// migration; this comment is the contract.
	ColDelStatus     = "status"
	ColDelDetail     = "detail" // short, non-sensitive outcome class
	ColDelOccurredAt = "occurred_at"
)

// outbox columns — the MUTABLE durable work queue (one row per claimed delivery,
// distinct from the append-only evidence ledger). It carries the state machine
// (status/attempts/next_attempt_at/last_attempt_at) plus the destination, the
// rendered notification JSON to (re)deliver, and the denormalized ledger-display
// fields so the terminal outcome can be appended to notify_delivery without a second
// read. NO secret/payload — the notification is already minimal-data displayable
// content and the connectors hold their own credentials (docs/SECURITY-HARDENING.md).
const (
	ColObStatus      = "ob_status" // queued → delivering → delivered | dead (DLQ)
	ColObAttempts    = "ob_attempts"
	ColObNextAt      = "ob_next_attempt_at"
	ColObLastAt      = "ob_last_attempt_at" // stamped at each claim; drives stale-claim rescue
	ColObLastDetail  = "ob_last_detail"     // short, non-sensitive last outcome class
	ColObDestination = "ob_destination"
	ColObNotifyJSON  = "ob_notification" // marshaled sdk.Notification (minimal-data)
	// Denormalized ledger-outcome fields (mirror the notify_delivery columns).
	ColObRouteRef    = "ob_route_ref"
	ColObEventType   = "ob_event_type"
	ColObKind        = "ob_finding_kind"
	ColObSeverity    = "ob_severity"
	ColObSubjectKind = "ob_subject_kind"
	ColObSubjectRef  = "ob_subject_ref"
	ColObTitle       = "ob_title"
	ColObDedupKey    = "ob_dedup_key"
	ColObOccurredAt  = "ob_occurred_at"
)

// Outbox lifecycle statuses.
const (
	ObStatusQueued     = "queued"
	ObStatusDelivering = "delivering"
	ObStatusDelivered  = "delivered"
	ObStatusDead       = "dead" // dead-letter: exhausted retries or a deterministic reject
)

// Principal declarations of this package's columns (schema.go, revisions.go). A
// declaration shared by several columns cites lines that hold for every column
// using it.
var (
	// PdeclActorRef is the caller principal's audit actor string ("user:<id>" or
	// "token:<id>", core/auth/principal.go:219-227); it records who authored or
	// changed a route and is only rendered (dto.go:44, revisions.go:123).
	PdeclActorRef      = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	PdeclNoneActorKind = model.None("the caller principal's actor kind, a closed set: core/auth/principal.go:243-251, route.go:111, revisions.go:79")
	// PdeclScanFindingText is text copied verbatim from an inbound finding: its
	// subject reference, its title, or the notification rendered from both
	// (deliver.go:198, deliver.go:212, deliver.go:529, deliver.go:556). Emitters
	// put a person's alias there, e.g. an email as subject and in the title
	// (connectors/claude-api/shadowauth.go:53-54), so it is matched against every
	// alias as evidence of what was sent.
	PdeclScanFindingText = model.Scan(model.ClassEvidence)
	PdeclNoneRouteID     = model.None("the id of a notify route, written from the route id and read back only to load or match that route: deliver.go:742, outbox.go:258, revisions.go:177")
	PdeclNoneRouteName   = model.None("an operator-chosen route label and natural key, only displayed, sorted, searched and hashed into dedup keys: dto.go:33, deliver.go:336, deliver.go:784, search.go:40")
	PdeclNoneDestination = model.None("a provisioned destination name for an output connector, checked against the tenant's destinations and resolved only by the dispatcher: route.go:63, ports.go:65")
	PdeclNoneEventType   = model.None("a routed bus event type (or a set of them), a closed set: evaluate.go:24-31, evaluate.go:62, deliver.go:240")
	PdeclNoneKind        = model.None("a finding kind or approval action label (or a set of kind globs), matched only against route kind globs: deliver.go:246, helpers.go:264")
	PdeclNoneSeverity    = model.None("a severity label, read only as a severity: helpers.go:286-298, helpers.go:302-305")
	PdeclNoneSources     = model.None("a set of emitter module names, compared only with an event's source: deliver.go:249, deliver.go:210")
	PdeclNoneSubjectKind = model.None("a subject-kind label (or a set of them), compared only with a route's subject-kind set: deliver.go:252")
	PdeclNoneDedupKey    = model.None("a SHA-256 digest of the route and finding coordinates: deliver.go:336, helpers.go:180-182")
	PdeclNoneDetail      = model.None("a fixed outcome token chosen by this module, never destination text: deliver.go:711-714, deliver.go:723, outbox.go:261, outbox_api.go:122")
	// PdeclRouteSnapshot is a route revision's snapshot, the RouteDTO the revision
	// writer marshals (revisions.go:70); restore never re-applies its owner
	// (revisions.go:203-212).
	PdeclRouteSnapshot = model.Nested(RouteDTO{}, model.ClassEvidence,
		model.Leaf("id", PdeclNoneRouteID),
		model.Leaf("name", PdeclNoneRouteName),
		model.Leaf("match_types[]", PdeclNoneEventType),
		model.Leaf("match_kinds[]", PdeclNoneKind),
		model.Leaf("min_severity", PdeclNoneSeverity),
		model.Leaf("match_sources[]", PdeclNoneSources),
		model.Leaf("match_subject_kinds[]", PdeclNoneSubjectKind),
		model.Leaf("destination", PdeclNoneDestination),
		model.Leaf("owner_actor", PdeclActorRef),
		model.Leaf("created_at", model.None("the route's creation timestamp text: dto.go:45")),
	)
)

// Register declares the module's two owned entities. The engine creates the
// tables, injects the base columns and attaches the tenant + append-only guards
// (S02 §7); a module cannot opt out of isolation. The route UNIQUE index
// leads with model.ColTenantID so it can neither couple tenants nor leak existence.
//
// Minimal data (docs/SECURITY-HARDENING.md): a route stores a non-secret destination NAME, never a
// webhook URL or token; a delivery row stores only displayable finding metadata
// and a correlation hash. The delivery ledger is APPEND-ONLY so the notification
// evidence trail cannot be silently rewritten (docs/SECURITY-HARDENING.md). Routes are NOT
// descriptor-Audited: their privileged mutations append a SEMANTIC self-audit
// attributed to the real principal in their own transaction (helpers.go
// auditEvent, docs/SECURITY-HARDENING.md).
func Register(reg store.ExtensionRegistry) error {
	// the append-only route revision ledger (change history + restore).
	if err := reg.Register(RouteRevisionDescriptor()); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:  RouteKind,
		Table: RouteTable,
		Fields: []model.FieldSpec{
			{Name: ColName, Kind: model.KindText, Indexed: true, Principal: PdeclNoneRouteName},
			{Name: ColEnabled, Kind: model.KindBool, Indexed: true},
			{Name: ColMatchTypes, Kind: model.KindText, Nullable: true, Principal: PdeclNoneEventType},
			{Name: ColMatchKinds, Kind: model.KindText, Nullable: true, Principal: PdeclNoneKind},
			{Name: ColMinSeverity, Kind: model.KindText, Nullable: true, Principal: PdeclNoneSeverity},
			{Name: ColMatchSources, Kind: model.KindText, Nullable: true, Principal: PdeclNoneSources},
			{Name: ColMatchSubjects, Kind: model.KindText, Nullable: true, Principal: PdeclNoneSubjectKind},
			{Name: ColDestination, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDestination},
			{Name: ColDedupWindow, Kind: model.KindInt},
			{Name: ColThrottleWin, Kind: model.KindInt},
			{Name: ColPriority, Kind: model.KindInt, Indexed: true},
			{Name: ColOwnerActor, Kind: model.KindText, Principal: PdeclActorRef},
			{Name: ColOwnerActorK, Kind: model.KindText, Principal: PdeclNoneActorKind},
		},
		Indexes: []model.IndexSpec{{
			Name:    "notify_route_uniq",
			Columns: []string{model.ColTenantID, ColName},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       DeliveryKind,
		Table:      DeliveryTable,
		AppendOnly: true, // immutable notification evidence trail (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColDelRouteRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: PdeclNoneRouteID},
			{Name: ColDelDestination, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDestination},
			{Name: ColDelEventType, Kind: model.KindText, Principal: PdeclNoneEventType},
			{Name: ColDelKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneKind},
			{Name: ColDelSeverity, Kind: model.KindText, Principal: PdeclNoneSeverity},
			{Name: ColDelSubjectKind, Kind: model.KindText, Principal: PdeclNoneSubjectKind},
			{Name: ColDelSubjectRef, Kind: model.KindText, Principal: PdeclScanFindingText},
			{Name: ColDelTitle, Kind: model.KindText, Nullable: true, Principal: PdeclScanFindingText},
			{Name: ColDelDedupKey, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDedupKey},
			{Name: ColDelStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a delivery status, a closed set: deliver.go:37-50")},
			{Name: ColDelDetail, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetail},
			{Name: ColDelOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	// The MUTABLE durable outbox: a row is claimed (queued→delivering), retried with
	// backoff, and either delivered or dead-lettered. Indexes on status and
	// next_attempt_at back the two due-scan queries (queued&&due, delivering&&stale).
	return reg.Register(model.EntityDescriptor{
		Kind:  OutboxKind,
		Table: OutboxTable,
		Fields: []model.FieldSpec{
			{Name: ColObStatus, Kind: model.KindText, Indexed: true, Principal: model.None("an outbox lifecycle status, a closed set written only from the queue's own constants: outbox.go:233-245, outbox.go:275, outbox_api.go:111")},
			{Name: ColObAttempts, Kind: model.KindInt},
			{Name: ColObNextAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColObLastAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColObLastDetail, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDetail},
			{Name: ColObDestination, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDestination},
			{Name: ColObNotifyJSON, Kind: model.KindText, Principal: PdeclScanFindingText},
			{Name: ColObRouteRef, Kind: model.KindUUID, Nullable: true, Principal: PdeclNoneRouteID},
			{Name: ColObEventType, Kind: model.KindText, Principal: PdeclNoneEventType},
			{Name: ColObKind, Kind: model.KindText, Principal: PdeclNoneKind},
			{Name: ColObSeverity, Kind: model.KindText, Principal: PdeclNoneSeverity},
			{Name: ColObSubjectKind, Kind: model.KindText, Principal: PdeclNoneSubjectKind},
			{Name: ColObSubjectRef, Kind: model.KindText, Principal: PdeclScanFindingText},
			{Name: ColObTitle, Kind: model.KindText, Nullable: true, Principal: PdeclScanFindingText},
			{Name: ColObDedupKey, Kind: model.KindText, Principal: PdeclNoneDedupKey},
			{Name: ColObOccurredAt, Kind: model.KindTimestamp},
		},
	})
}

// The route revision ledger (revisions.go): its entity and columns.
const (
	RouteRevisionKind  = model.Kind("notify.route_revision")
	RouteRevisionTable = "notify_route_revision"

	ColRevSubject  = "subject_id" // the route this revision belongs to
	ColRevOp       = "op"         // create | update | delete | restore
	ColRevSnapshot = "snapshot"   // RouteDTO JSON
	ColRevActor    = "actor"
	ColRevActorK   = "actor_kind"
)

// RouteDTO projects one routing rule. The match_* sets are exposed as arrays; no
// destination credential is present by construction (the route stores only a name).
type RouteDTO struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	Enabled               bool     `json:"enabled"`
	MatchTypes            []string `json:"match_types"`
	MatchKinds            []string `json:"match_kinds"`
	MinSeverity           string   `json:"min_severity,omitempty"`
	MatchSources          []string `json:"match_sources"`
	MatchSubjectKinds     []string `json:"match_subject_kinds"`
	Destination           string   `json:"destination"`
	DedupWindowSeconds    int64    `json:"dedup_window_seconds"`
	ThrottleWindowSeconds int64    `json:"throttle_window_seconds"`
	Priority              int64    `json:"priority"`
	OwnerActor            string   `json:"owner_actor,omitempty"`
	CreatedAt             string   `json:"created_at,omitempty"`
}

// RouteRevisionDescriptor declares the append-only revision ledger entity.
func RouteRevisionDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:       RouteRevisionKind,
		Table:      RouteRevisionTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColRevSubject, Kind: model.KindText, Indexed: true, Principal: PdeclNoneRouteID},
			{Name: ColRevOp, Kind: model.KindText, Principal: model.None("a revision operation, a closed set: revisions.go:40-43, route.go:124")},
			{Name: ColRevSnapshot, Kind: model.KindText, Principal: PdeclRouteSnapshot},
			{Name: ColRevActor, Kind: model.KindText, Principal: PdeclActorRef},
			{Name: ColRevActorK, Kind: model.KindText, Principal: PdeclNoneActorKind},
		},
	}
}
