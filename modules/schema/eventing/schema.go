// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package eventing declares the eventing module's entities, rollout controls,
// file migrations and user retirement step for both editions. The Community
// export withholds modules/eventing; its registry placeholder delegates schema
// and retirement here, as does the eventing module itself.
package eventing

import (
	"embed"
	"io/fs"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Namespace is the module's store and API namespace.
const Namespace = "eventing"

// MigrationsFS carries the module's file migrations (per-engine subdirs).
//
//go:embed migrations/postgres/*.sql migrations/sqlite/*.sql
var MigrationsFS embed.FS

// Control keys identify the egress rollout controls in the durable rollout record.
const (
	EgressRolloutControlKey     = "eventing.egress.destination.v1"
	EgressWriterFenceControlKey = "eventing.egress.writer_fence.v1"
)

// Owned entity kinds and their physical tables.
const (
	SubscriptionKind      model.Kind = "eventing.subscription"
	SubscriptionTable                = "eventing_subscription"
	EventKind             model.Kind = "eventing.event"
	EventTable                       = "eventing_event"
	DeliveryKind          model.Kind = "eventing.delivery"
	DeliveryTable                    = "eventing_delivery"
	CursorKind            model.Kind = "eventing.cursor"
	CursorTable                      = "eventing_cursor"
	SubscriptionSinkKind             = model.Kind("eventing.subscription_sink")
	SubscriptionSinkTable            = "eventing_subscription_sink"
	EgressExceptionKind   model.Kind = "eventing.egress_exception"
	EgressExceptionTable             = "eventing_egress_exception"
	EgressSeedKind        model.Kind = "eventing.egress_seed"
	EgressSeedTable                  = "eventing_egress_seed"
	WriterAttestKind                 = model.Kind("eventing.writer_attest")
	WriterAttestTable                = "eventing_writer_attest"
	RevisionKind                     = model.Kind("eventing.subscription_revision")
	RevisionTable                    = "eventing_subscription_revision"
)

// Writer-fence and attestation columns.
const (
	ColWriterNonce      = "writer_nonce"
	ColAttestNonce      = "nonce"
	ColAttestCapability = "capability"
	ColAttestGeneration = "fence_generation"
)

// Compatibility-record columns.
const (
	ColExcSubRef    = "subscription_ref"
	ColExcKind      = "authority_kind"
	ColExcDigest    = "authority_digest"
	ColExcScheme    = "scheme"
	ColExcHost      = "canonical_host"
	ColExcPort      = "effective_port"
	ColExcBatch     = "seed_batch"
	ColSeedBatch    = "seed_batch"
	ColSeedSubs     = "subscription_count"
	ColSeedExcs     = "exception_count"
	ColSeedUnparsed = "unparsed_count"
	ColSeedDigest   = "seed_digest"
)

// Subscription, sink-profile, event, cursor, delivery, and revision columns.
const (
	ColSubName           = "name"
	ColSubEnabled        = "enabled"
	ColSubTypes          = "event_types"
	ColSubSources        = "match_sources"
	ColSubEndpoint       = "endpoint"
	ColSubSecret         = "secret_sealed"
	ColSubSecretHint     = "secret_hint"
	ColSubRole           = "role"
	ColSubDescription    = "description"
	ColSubOwnerActor     = "owner_actor"
	ColSubOwnerActorK    = "owner_actor_kind"
	ColSubAuthType       = "auth_type"
	ColSubAuthValSealed  = "auth_value_sealed"
	ColSubAuthValHint    = "auth_value_hint"
	ColSubAuthHeaderName = "auth_header_name"
	ColSubMaxAttempts    = "max_attempts"
	ColSubInitInterval   = "initial_interval_seconds"

	ColSinkSubRef = "subscription_ref"
	ColSinkKind   = "sink_kind"
	ColSinkFormat = "sink_format"
	ColSinkCred   = "sink_cred_sealed"
	ColSinkOpts   = "sink_opts"
	ColSinkHint   = "sink_cred_hint"

	ColEvSeq        = "seq"
	ColEvEventID    = "event_id"
	ColEvType       = "event_type"
	ColEvSource     = "source"
	ColEvOccurredAt = "occurred_at"
	ColEvPayload    = "payload"

	ColCurLastSeq = "last_seq"

	ColDelSubRef     = "subscription_ref"
	ColDelEventRef   = "event_ref"
	ColDelEventID    = "event_id"
	ColDelEventSeq   = "event_seq"
	ColDelEventType  = "event_type"
	ColDelStatus     = "status"
	ColDelOrigin     = "origin"
	ColDelAttempts   = "attempts"
	ColDelNextAt     = "next_attempt_at"
	ColDelLastAt     = "last_attempt_at"
	ColDelLastStatus = "last_status"

	ColRevSubject  = "subject_id"
	ColRevOp       = "op"
	ColRevSnapshot = "snapshot"
	ColRevActor    = "actor"
	ColRevActorK   = "actor_kind"
)

// SubscriptionSnapshot mirrors the redacted subscription projection shape for
// nested revision declaration checks.
type SubscriptionSnapshot struct {
	ID                     string            `json:"id"`
	Name                   string            `json:"name"`
	Enabled                bool              `json:"enabled"`
	EventTypes             []string          `json:"event_types"`
	MatchSources           []string          `json:"match_sources,omitempty"`
	Endpoint               string            `json:"endpoint"`
	SecretHint             string            `json:"secret_hint"`
	Role                   string            `json:"role"`
	Description            string            `json:"description,omitempty"`
	CreatedAt              string            `json:"created_at,omitempty"`
	UpdatedAt              string            `json:"updated_at,omitempty"`
	AuthType               string            `json:"auth_type"`
	AuthValueHint          string            `json:"auth_value_hint,omitempty"`
	AuthHeaderName         string            `json:"auth_header_name,omitempty"`
	MaxAttempts            int64             `json:"max_attempts,omitempty"`
	InitialIntervalSeconds int64             `json:"initial_interval_seconds,omitempty"`
	SinkKind               string            `json:"sink_kind,omitempty"`
	SinkFormat             string            `json:"sink_format,omitempty"`
	SinkOpts               map[string]string `json:"sink_opts,omitempty"`
	SinkCredHint           string            `json:"sink_cred_hint,omitempty"`
}

// Principal declarations shared by the eventing descriptors.
var (
	PdeclNoneActorKind = model.None("an actor-kind label from a closed set: core/auth/principal.go:243-251, subscription.go:401, revisions.go:81")

	PdeclSubscriptionOwner = model.Ref(model.EncodeUserRef, model.ClassAuthority)

	PdeclSinkOpts = model.Nested(map[string]string{}, model.ClassEvidence,
		model.Leaf("{key}", model.None("a routing option name, bounded at write and passed to the sink renderer: subscription.go:125-128, sink.go:220")),
		model.Leaf("{}", model.None("a non-secret routing value, bounded at write and passed to the sink renderer: subscription.go:125-128, sink.go:220")),
	)

	PdeclSnapshotColumn = model.None("a copy of a subscription column in its redacted projection, re-validated before a restore writes it back: subscription.go:141-157, revisions.go:236-244")

	PdeclSnapshotSinkColumn = model.None("a copy of a sink-profile column, rendered only; a restore does not write it back: sink.go:536-539, revisions.go:236-243")

	PdeclSubscriptionSnapshot = model.Nested(SubscriptionSnapshot{}, model.ClassEvidence,
		model.Leaf("id", model.None("the subscription's row id: subscription.go:142")),
		model.Leaf("name", PdeclSnapshotColumn),
		model.Leaf("event_types[]", PdeclSnapshotColumn),
		model.Leaf("match_sources[]", PdeclSnapshotColumn),
		model.Leaf("endpoint", PdeclSnapshotColumn),
		model.Leaf("secret_hint", PdeclSnapshotColumn),
		model.Leaf("role", PdeclSnapshotColumn),
		model.Leaf("description", PdeclSnapshotColumn),
		model.Leaf("created_at", PdeclSnapshotColumn),
		model.Leaf("updated_at", PdeclSnapshotColumn),
		model.Leaf("auth_type", PdeclSnapshotColumn),
		model.Leaf("auth_value_hint", PdeclSnapshotColumn),
		model.Leaf("auth_header_name", PdeclSnapshotColumn),
		model.Leaf("sink_kind", PdeclSnapshotSinkColumn),
		model.Leaf("sink_format", PdeclSnapshotSinkColumn),
		model.Leaf("sink_opts{key}", PdeclSnapshotSinkColumn),
		model.Leaf("sink_opts{}", PdeclSnapshotSinkColumn),
		model.Leaf("sink_cred_hint", PdeclSnapshotSinkColumn),
	)
)

func revisionDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:       RevisionKind,
		Table:      RevisionTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColRevSubject, Kind: model.KindText, Indexed: true, Principal: model.None("the id of the subscription the revision belongs to, compared on restore: revisions.go:178")},
			{Name: ColRevOp, Kind: model.KindText, Principal: model.None("a closed revision operation set: revisions.go:42-45")},
			{Name: ColRevSnapshot, Kind: model.KindText, Principal: PdeclSubscriptionSnapshot},
			{Name: ColRevActor, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColRevActorK, Kind: model.KindText, Principal: PdeclNoneActorKind},
		},
	}
}

func writerAttestDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:  WriterAttestKind,
		Table: WriterAttestTable,
		Fields: []model.FieldSpec{
			{Name: ColAttestNonce, Kind: model.KindText, Principal: model.None("a random per-mutation nonce: egresswriterfence.go:244")},
			{Name: ColAttestCapability, Kind: model.KindInt},
			{Name: ColAttestGeneration, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			Name:    "eventing_writer_attest_uniq",
			Columns: []string{model.ColTenantID, ColAttestNonce},
			Unique:  true,
		}},
	}
}

func egressExceptionDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:       EgressExceptionKind,
		Table:      EgressExceptionTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColExcSubRef, Kind: model.KindText, Indexed: true, Principal: model.None("the id of the subscription whose destination was recorded, a match key: egressrollout.go:668")},
			{Name: ColExcKind, Kind: model.KindText, Principal: model.None("a closed authority-grammar set, read back as that grammar: egressrollout.go:807")},
			{Name: ColExcDigest, Kind: model.KindText, Principal: model.None("a digest of the destination authority, the match key: egressrollout.go:669")},
			{Name: ColExcScheme, Kind: model.KindText, Principal: model.None("the destination URL scheme, rendered in the operator report: egressrollout.go:808")},
			{Name: ColExcHost, Kind: model.KindText, Principal: model.None("the destination host without user information, rendered in the operator report: egressrollout.go:809")},
			{Name: ColExcPort, Kind: model.KindInt},
			{Name: ColExcBatch, Kind: model.KindText, Principal: model.None("the seeding pass's timestamp label: egressrollout.go:449")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "eventing_egress_exception_uniq",
			Columns: []string{model.ColTenantID, ColExcSubRef, ColExcDigest},
			Unique:  true,
		}},
	}
}

func egressSeedDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:       EgressSeedKind,
		Table:      EgressSeedTable,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColSeedBatch, Kind: model.KindText, Principal: model.None("the seeding pass's timestamp label: egressrollout.go:449, egressrollout.go:598")},
			{Name: ColSeedSubs, Kind: model.KindInt},
			{Name: ColSeedExcs, Kind: model.KindInt},
			{Name: ColSeedUnparsed, Kind: model.KindInt},
			{Name: ColSeedDigest, Kind: model.KindText, Principal: model.None("a fingerprint of the recorded set: egressrollout.go:533")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "eventing_egress_seed_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}
}

// subscriptionDescriptor is a subscription: its signing secret and delivery credential are sealed.
func subscriptionDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:  SubscriptionKind,
		Table: SubscriptionTable,
		Fields: []model.FieldSpec{
			{Name: ColSubName, Kind: model.KindText, Indexed: true, Principal: model.None("the subscription's display name, rendered and searched: subscription.go:143, search.go:40")},
			{Name: ColSubEnabled, Kind: model.KindBool, Indexed: true},
			{Name: ColSubTypes, Kind: model.KindText, Principal: model.None("a list of cataloged event types, validated at write and matched per event: subscription.go:217, capture.go:223")},
			{Name: ColSubSources, Kind: model.KindText, Nullable: true, Principal: model.None("a list of emitter source names, matched per event: capture.go:226")},
			{Name: ColSubEndpoint, Kind: model.KindText, Principal: model.None("the consumer URL, validated at write and dialed at delivery: subscription.go:197, dispatch.go:457")},
			{Name: ColSubSecret, Kind: model.KindText, Principal: model.None("a sealed signing secret: subscription.go:352, dispatch.go:458")},
			{Name: ColSubSecretHint, Kind: model.KindText, Principal: model.None("a digest prefix of the signing secret: subscription.go:701")},
			{Name: ColSubRole, Kind: model.KindText, Principal: model.None("a closed tenant role for the per-event authorization filter: subscription.go:200, dispatch.go:456")},
			{Name: ColSubDescription, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: subscription.go:150")},
			{Name: ColSubOwnerActor, Kind: model.KindText, Principal: PdeclSubscriptionOwner},
			{Name: ColSubOwnerActorK, Kind: model.KindText, Principal: PdeclNoneActorKind},
			{Name: ColWriterNonce, Kind: model.KindText, Nullable: true, Principal: model.None("a random per-mutation nonce stamped by the writer fence: egresswriterfence.go:244, egresswriterfence.go:273")},
			{Name: ColSubAuthType, Kind: model.KindText, Nullable: true, Principal: model.None("a closed delivery auth-type set: subscription.go:91-96, subscription.go:230")},
			{Name: ColSubAuthValSealed, Kind: model.KindText, Nullable: true, Principal: model.None("a sealed delivery credential: subscription.go:367, dispatch.go:469")},
			{Name: ColSubAuthValHint, Kind: model.KindText, Nullable: true, Principal: model.None("a digest prefix of the delivery credential: subscription.go:407, subscription.go:701")},
			{Name: ColSubAuthHeaderName, Kind: model.KindText, Nullable: true, Principal: model.None("an HTTP header name, sent at delivery: subscription.go:237, dispatch.go:468")},
			{Name: ColSubMaxAttempts, Kind: model.KindInt, Nullable: true},
			{Name: ColSubInitInterval, Kind: model.KindInt, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "eventing_subscription_uniq",
			Columns: []string{model.ColTenantID, ColSubName},
			Unique:  true,
		}},
	}
}

// subscriptionSinkDescriptor is a subscription's sink: its credential is sealed.
func subscriptionSinkDescriptor() model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind:  SubscriptionSinkKind,
		Table: SubscriptionSinkTable,
		Fields: []model.FieldSpec{
			{Name: ColSinkSubRef, Kind: model.KindUUID, Principal: model.None("the id of the owning subscription, the 1:1 lookup key: sink.go:168")},
			{Name: ColSinkKind, Kind: model.KindText, Principal: model.None("a closed sink-kind set: sink.go:90-105")},
			{Name: ColSinkFormat, Kind: model.KindText, Nullable: true, Principal: model.None("a closed sink-format set: sink.go:116-133")},
			{Name: ColSinkCred, Kind: model.KindText, Nullable: true, Principal: model.None("a sealed sink credential: sink.go:302, sink.go:182")},
			{Name: ColSinkOpts, Kind: model.KindText, Nullable: true, Principal: PdeclSinkOpts},
			{Name: ColSinkHint, Kind: model.KindText, Nullable: true, Principal: model.None("a digest prefix of the sink credential: sink.go:342-347")},
			{Name: ColWriterNonce, Kind: model.KindText, Nullable: true, Principal: model.None("a random per-mutation nonce stamped by the writer fence: egresswriterfence.go:244, egresswriterfence.go:273")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "eventing_subscription_sink_uniq",
			Columns: []string{model.ColTenantID, ColSinkSubRef},
			Unique:  true,
		}},
	}
}

// SealedProjections are the entities that hold values sealed under the eventing key, for a
// reader of an existing installation that counts them (an offline extension reader).
func SealedProjections() []model.EntityDescriptor {
	return []model.EntityDescriptor{subscriptionDescriptor(), subscriptionSinkDescriptor()}
}

// EgressCompatProjections are the entities the egress compatibility report reads, for a reader
// of an existing installation that registers them in memory only (an offline extension reader).
func EgressCompatProjections() []model.EntityDescriptor {
	return []model.EntityDescriptor{egressSeedDescriptor(), egressExceptionDescriptor()}
}

func egressRolloutControl() store.RolloutControl {
	return store.RolloutControl{
		Key:          EgressRolloutControlKey,
		WitnessTable: SubscriptionTable,
		LegacyMode:   store.RolloutLegacyCompat,
		FreshMode:    store.RolloutEnforced,
	}
}

func egressWriterFenceControl() store.RolloutControl {
	return store.RolloutControl{
		Key:          EgressWriterFenceControlKey,
		WitnessTable: SubscriptionTable,
		LegacyMode:   store.RolloutLegacyCompat,
		FreshMode:    store.RolloutEnforced,
	}
}

// Register declares the eventing module's entities, rollout controls and file migrations.
func Register(reg store.ExtensionRegistry) error {
	for _, d := range []model.EntityDescriptor{
		revisionDescriptor(),
		subscriptionDescriptor(),
		{
			Kind:  EventKind,
			Table: EventTable,
			Fields: []model.FieldSpec{
				{Name: ColEvSeq, Kind: model.KindInt},
				{Name: ColEvEventID, Kind: model.KindText, Principal: model.None("the bus event id, the capture idempotency key: capture.go:159")},
				{Name: ColEvType, Kind: model.KindText, Indexed: true, Principal: model.None("the event type discriminator, matched against subscriptions: replay.go:96")},
				{Name: ColEvSource, Kind: model.KindText, Principal: model.None("the emitting component's name, matched against subscriptions: replay.go:99")},
				{Name: ColEvOccurredAt, Kind: model.KindTimestamp},
				{Name: ColEvPayload, Kind: model.KindText, Principal: model.Scan(model.ClassEvidence)},
			},
			Indexes: []model.IndexSpec{
				{
					Name:    "eventing_event_seq_uniq",
					Columns: []string{model.ColTenantID, ColEvSeq},
					Unique:  true,
				},
				{
					Name:    "eventing_event_id_uniq",
					Columns: []string{model.ColTenantID, ColEvEventID},
					Unique:  true,
				},
				{
					Name:    "eventing_event_prune",
					Columns: []string{model.ColTenantID, model.ColCreatedAt},
				},
			},
		},
		{
			Kind:  DeliveryKind,
			Table: DeliveryTable,
			Fields: []model.FieldSpec{
				{Name: ColDelSubRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("the id of the subscription a delivery targets, filtered and rendered: replay.go:142, replay.go:169")},
				{Name: ColDelEventRef, Kind: model.KindUUID, Principal: model.None("the id of the captured event row a delivery carries: replay.go:103")},
				{Name: ColDelEventID, Kind: model.KindText, Principal: model.None("the bus event id, rendered only: replay.go:170")},
				{Name: ColDelEventSeq, Kind: model.KindInt},
				{Name: ColDelEventType, Kind: model.KindText, Indexed: true, Principal: model.None("the event type discriminator, filtered by the reader's permissions: replay.go:164")},
				{Name: ColDelStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed delivery status set: replay.go:208-213")},
				{Name: ColDelOrigin, Kind: model.KindText, Principal: model.None("a closed delivery origin set (live or replay): capture.go:189, replay.go:106")},
				{Name: ColDelAttempts, Kind: model.KindInt},
				{Name: ColDelNextAt, Kind: model.KindTimestamp, Indexed: true},
				{Name: ColDelLastAt, Kind: model.KindTimestamp, Nullable: true},
				{Name: ColDelLastStatus, Kind: model.KindText, Nullable: true, Principal: model.None("a short outcome class, rendered only: dispatch.go:317, replay.go:177")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "eventing_delivery_prune",
				Columns: []string{model.ColTenantID, model.ColCreatedAt},
			}},
		},
		{
			Kind:  CursorKind,
			Table: CursorTable,
			Fields: []model.FieldSpec{
				{Name: ColCurLastSeq, Kind: model.KindInt},
			},
			Indexes: []model.IndexSpec{{
				Name:    "eventing_cursor_uniq",
				Columns: []string{model.ColTenantID},
				Unique:  true,
			}},
		},
		subscriptionSinkDescriptor(),
		egressExceptionDescriptor(),
		egressSeedDescriptor(),
		writerAttestDescriptor(),
	} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	if err := reg.RolloutControl(egressRolloutControl()); err != nil {
		return err
	}
	if err := reg.RolloutControl(egressWriterFenceControl()); err != nil {
		return err
	}
	sub, err := fs.Sub(MigrationsFS, "migrations")
	if err != nil {
		return err
	}
	return reg.Migrations(Namespace, sub)
}
