// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// Audit integrity action names. These are string twins of the core/audit
// constants because store cannot import core/audit without creating a cycle.
const (
	ActionAuditCheckpoint     = "audit.checkpoint"
	ActionAuditArchiveSegment = "audit.archive.segment"
	ActionAuditGap            = "audit.gap"
	ActionAuditRecover        = "audit.recover"
	// ActionAuditKeyRotation marks a signing-key epoch boundary (F-07): an
	// off-box-signed marker that records the retiring key's fingerprint and the
	// last per-tenant sequence it legitimately signed, so the per-event verifier
	// can FENCE a retired key to its epoch (audit.VerifyEventsFenced) instead of
	// trusting any current-or-prior key for any sequence forever. Like
	// ActionAuditRecover it is structural and off-box signed; an unsigned draft
	// naming it is a forged marker the engine refuses (Append).
	ActionAuditKeyRotation = "audit.key.rotation"
)

// Declared-gap metadata is a pinned vocabulary shared by the live-chain and
// archive verifiers. Changing these keys would make existing signed markers
// uninterpretable, so additions require a versioned verifier contract.
const (
	GapMetaFromSeq = "gap.from_seq"
	GapMetaToSeq   = "gap.to_seq"
	GapMetaCount   = "gap.count"
	GapMetaReason  = "gap.reason"
	GapMetaAt      = "gap.at"

	GapReasonSpoolFull = "spool_full"
)

// AuditSpoolStatus is the operator-visible state of a configured audit spool
// budget.
type AuditSpoolStatus struct {
	// MaxBytes is the declared logical audit spool budget.
	MaxBytes int64
	// OnFull is the effective exhaustion policy (an unset mode reports block).
	OnFull AuditSpoolMode
	// UsedBytes is the exact incremental logical-byte counter — the same value
	// the writer's guard compares, not a periodic measurement.
	UsedBytes int64
	// Engaged reports whether the budget is currently met or exceeded, i.e. a
	// non-exempt governed write would be refused (block) or dropped (degrade).
	Engaged bool
	// PendingDropTenants is the number of tenants with unsealed evidence loss.
	PendingDropTenants int
	// PendingDrops is the number of evidence losses recorded in degrade mode
	// that have not yet been sealed as in-chain audit.gap markers.
	PendingDrops int64
}

// RequireAuditReceipt accepts only an event sealed on the ledger. A caller
// using a separate audit transaction can commit its spool loss accounting
// before checking the receipt. For an atomic disposition, check before commit.
func RequireAuditReceipt(event model.AuditEvent, err error) error {
	if err == nil && event.Seq == 0 {
		return ErrAuditSpoolFull
	}
	return err
}

// AuditSpoolStatuser is an optional Store capability asserted at the
// observability edge. The bool is false when no budget is configured, so the
// caller stays silent; store decorators must forward this capability.
type AuditSpoolStatuser interface {
	AuditSpoolStatus(ctx context.Context) (AuditSpoolStatus, bool, error)
}

// DeclaresGap reports whether metaCanonical declares exactly the sanctioned
// sequence hole [expectedSeq, markerSeq-1]. JSON numbers remain exact and any
// trailing data invalidates the declaration.
func DeclaresGap(metaCanonical string, expectedSeq, markerSeq int64) bool {
	if markerSeq <= expectedSeq {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(metaCanonical))
	dec.UseNumber()
	var meta map[string]any
	if err := dec.Decode(&meta); err != nil {
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return false
	}
	from, ok := gapMetaInt64(meta, GapMetaFromSeq)
	if !ok {
		return false
	}
	to, ok := gapMetaInt64(meta, GapMetaToSeq)
	if !ok {
		return false
	}
	count, ok := gapMetaInt64(meta, GapMetaCount)
	if !ok || count < 1 {
		return false
	}
	return from == expectedSeq && to == markerSeq-1 && count == markerSeq-expectedSeq
}

func gapMetaInt64(meta map[string]any, key string) (int64, bool) {
	n, ok := meta[key].(json.Number)
	if !ok {
		return 0, false
	}
	v, err := n.Int64()
	return v, err == nil
}

// AuditLog is the append-only, hash-chained evidence ledger for the bound
// tenant (docs/SECURITY-HARDENING.md). It exposes no update or delete: the ledger is immutable
// by contract, and the engine enforces that in the database too (immutability
// triggers and, on Postgres, revoked UPDATE/DELETE grants).
type AuditLog interface {
	// Append seals one event: it assigns the next per-tenant sequence number,
	// links it to the previous event's hash, computes this event's hash, and
	// inserts it — all in the caller's transaction. The tenant is pinned by the
	// Scope. Under the explicit degrade policy, a zero-valued event with a nil
	// error means the evidence was dropped; callers that require the persisted
	// event must check ev.Seq != 0.
	Append(ctx context.Context, d model.AuditDraft) (model.AuditEvent, error)
	// Verify walks the tenant's live chain from fromSeq and reports the first
	// structural break. Sanctioned sequence holes are accepted only through an
	// in-chain audit.gap marker; their authenticity is proved separately by the
	// marker's Ed25519 signature in audit.VerifyEvents/the archive verifier with
	// pinned keys. The olivares audit verify command runs all three checks.
	// A walk from exactly an audit.recover marker whose predecessor row is gone
	// anchors on the marker's own backward link: the rows below it are the
	// quarantine its signed evidence declares.
	Verify(ctx context.Context, fromSeq int64) (VerifyReport, error)
	// Walk streams the tenant's events in sequence order, starting at fromSeq.
	Walk(ctx context.Context, fromSeq int64, fn func(model.AuditEvent) error) error
	// Head returns the current chain tip (highest sequence number and its hash)
	// for the bound tenant, or ok=false for an empty chain. It is what the audit
	// checkpoint signer notarizes (core/audit).
	Head(ctx context.Context) (HeadRef, bool, error)
}

// RecordedHeadReader is an OPTIONAL AuditLog capability: the chain tip the store
// RECORDS for the bound tenant (the audit_heads row), as opposed to Head, which
// reports the tip it can still SEE (the last surviving event row).
//
// The two agree on every healthy ledger and disagree in exactly one situation
// worth naming: the events are gone while the recorded head survives — a
// TRUNCATE, a wholesale DELETE, a botched restore. Head alone cannot express
// that, because "no events" is also what a brand-new tenant looks like, so a
// caller holding only Head must treat an emptied ledger as an empty one. That is
// precisely how a truncated chain used to pass through the scheduled
// checkpointer without a sound.
//
// A store that cannot distinguish the two simply does not implement this, and
// callers keep their previous behavior.
type RecordedHeadReader interface {
	// RecordedHead returns the tenant's recorded chain tip, or ok=false when the
	// store has never recorded one (a tenant with no events ever written).
	RecordedHead(ctx context.Context) (HeadRef, bool, error)
}

// AuditAppendLocker is an optional AuditLog capability for ceremonies that
// must take a final database-time observation and append without another writer
// interleaving or waiting on a later internal append lock. The lock is scoped to
// the surrounding Store.Mutate transaction: Postgres implementations serialize
// on the same per-tenant advisory lock and, when configured, the global spool
// budget row used by Append; SQLite is already single-writer and may implement
// this as a no-op.
// Correctness must not depend on this liveness aid: callers still validate the
// sequence assigned by Append before allowing the transaction to commit.
type AuditAppendLocker interface {
	LockAppends(ctx context.Context) error
}

// AuditFacts are the two facts a ledger list names beside an event: what was
// decided ("decision" in its metadata) and by which rule ("rule_name", else
// "rule"). Empty where the metadata records none.
type AuditFacts struct {
	Decision string
	Rule     string
}

// AuditFactReader is the optional capability of an AuditLog that reads the
// AuditFacts of events of its own tenant from their STORED canonical metadata.
// It reads only those keys: every other metadata key stays in the ledger, and an
// event that is no longer stored (an erased ledger) has no facts. The blind is
// not read and no commitment is derived, so nothing a projection hides is named.
type AuditFactReader interface {
	// AuditFacts returns the facts of the given sequences that record any; a
	// sequence with none, or not stored, is absent from the map.
	AuditFacts(ctx context.Context, seqs []int64) (map[int64]AuditFacts, error)
}

// CanonicalWalker is an OPTIONAL capability of an AuditLog: Walk plus each
// event's STORED canonical meta string AND the stored blind of its metadata
// commitment. The chain hash commits to the meta through that commitment over the
// stored canonical string — never the in-memory map — so the stored string is the
// one authoritative input (core/internal/store/canon). The blind travels with it
// because a copy that carries the metadata but not its blind could recompute
// nothing: the commitment in the chain would be unverifiable against the metadata
// beside it. Together they are what makes an external copy a COMPLETE artifact.
// Walk deliberately drops it (callers get a nil Meta and re-parse if needed),
// which is why an external copy made through Walk could NOT re-derive
// canon.EventHash offline. Archival export (core/audit) type-asserts
// this capability to write a copy that re-verifies byte-for-byte; the ledger
// itself does not change — no schema, hash or signature is touched, the read
// just stops losing fidelity.
type CanonicalWalker interface {
	// WalkCanonical is Walk + the stored canonical meta string and metadata blind
	// per event, in sequence order from fromSeq. metaCanonical is the exact bytes
	// the commitment covers (at minimum the literal "{}"); metaBlind is the
	// record's 32-byte blind, or nil for a record sealed before blinding existed —
	// in which case the commitment follows the legacy unblinded rule, and nil is
	// the discriminator that says so (core/internal/store/canon.MetaCommitmentFor).
	WalkCanonical(ctx context.Context, fromSeq int64, fn func(ev model.AuditEvent, metaCanonical string, metaBlind []byte) error) error
}

// AuditFilter is the filtered audit LIST view's predicate set (CUTS A3,
// 2026-10-02): the same rules the handler applied in Go after decoding every
// row, pushed to the store so a filtered list reads only matching rows.
// OccurredAt compares as canonical timestamp text (fixed-width UTC, so the
// lexicographic order IS the chronological one). ActionPrefix and the
// exclusions are LITERAL prefixes (character-counted substr at the store),
// matching strings.HasPrefix exactly. Q is a case-insensitive substring over
// action, actor, target kind and target id with Go's Unicode rules
// (strings.ToLower + strings.Contains) — the store applies it in Go on the
// structurally-narrowed rows, because SQL's case folding is not Go's (SQLite's
// lower() folds ASCII only) and there is no portable position function.
//
// Tool and Folder are not columns of the ledger row: they are facts of the
// sessions.run row an entry targets (its provider driver and its working
// directory), and of the approval that run names. An entry matches when it is on
// such a run, or on the approval that run names now: they are read from the
// run's current record, so an entry of a deleted run, or of an approval the run
// no longer names, does not match. A store that cannot resolve them answers
// ErrAuditFilterUnavailable.
//
// ExcludeActionSuffixes and ExcludeActions leave out, by the same literal rules, what a
// view does not want to page through: the audit list's exclude_internal names the
// engine's supporting records with them, so the store skips those rows in its own scan
// instead of handing pages of them to a reader that throws them away.
type AuditFilter struct {
	Actor                 string     // exact
	ActionPrefix          string     // literal prefix
	ActionSuffixes        []string   // literal suffixes: an action ending in any one matches
	ExcludeActionPrefixes []string   // literal prefixes
	ExcludeActionSuffixes []string   // literal suffixes: an action ending in any one is left out
	ExcludeActions        []string   // exact actions left out
	TargetKind            string     // exact
	TargetID              string     // exact
	Since                 *time.Time // occurred_at >=
	Until                 *time.Time // occurred_at <=
	Q                     string     // case-insensitive substring over the four text fields
	Tool                  string     // exact: the provider driver of the run (codex, claude, ...)
	Folder                string     // exact: the run's working directory
	// Limit, when above 0, is the most matching events the walk yields: the store stops
	// reading there (SQL LIMIT) instead of the caller stopping a scan that has no bound.
	// A caller that stops early on its own may still set it to what it will read.
	Limit int
}

// FilteredWalker is an OPTIONAL capability of an AuditLog (the CanonicalWalker
// shape): Walk with the AuditFilter applied BY THE STORE, in sequence order
// from fromSeq, yielding only matching events. The handler's filtered list
// type-asserts it; an AuditLog without it keeps the pre-A3 behavior (the caller
// walks and filters). Confined audit logs refuse tenant-wide reads at all, so
// they do not implement it.
type FilteredWalker interface {
	WalkFiltered(ctx context.Context, fromSeq int64, f AuditFilter, fn func(model.AuditEvent) error) error
}

// FilteredCanonicalWalker is the canonical twin of FilteredWalker, another OPTIONAL
// AuditLog capability: the same AuditFilter applied by the store, in sequence order from
// fromSeq, yielding each matching event with the canonical metadata it stores (what
// CanonicalWalker yields), since a walked event carries no Meta. A read that counts
// entries by a fact of their metadata uses it instead of walking the whole ledger.
type FilteredCanonicalWalker interface {
	WalkFilteredCanonical(ctx context.Context, fromSeq int64, f AuditFilter, fn func(ev model.AuditEvent, metaCanonical string) error) error
}

// ActionWalker is another OPTIONAL AuditLog capability: every event of one exact action,
// with the canonical metadata it stores, read through the store's action index, so its cost
// follows how many of them there are and not the ledger's length. It is for a rare
// structural event a start looks for (audit.FindKeyRetirements). The order is the index's,
// by instant and then by sequence. A verifier keeps the full walk: it must read the same
// rows the chain covers.
type ActionWalker interface {
	WalkAction(ctx context.Context, action string, fn func(ev model.AuditEvent, metaCanonical string) error) error
}

// FilteredReverseWalker is the newest-first twin of FilteredWalker, another OPTIONAL
// AuditLog capability: the same AuditFilter applied by the store, yielding the
// matching events with seq <= toSeq in DESCENDING sequence order, so a filtered
// list can page backwards from the head without reading the ledger forwards.
type FilteredReverseWalker interface {
	WalkFilteredDesc(ctx context.Context, toSeq int64, f AuditFilter, fn func(model.AuditEvent) error) error
}

// FilteredCounter is another OPTIONAL AuditLog capability: how many events the
// AuditFilter matches, counted by the store without decoding a row. It answers every
// predicate the filtered walks do except Q, a substring rule the store applies in Go
// over decoded rows; a filter that sets Q is refused with ErrAuditFilterUnavailable
// rather than counted wrong. With Since set the count starts after the newest event
// recorded before it, so its cost is the events since, not the ledger's length; events
// are appended in time order, so that is every event on or after Since.
type FilteredCounter interface {
	CountFiltered(ctx context.Context, f AuditFilter) (int64, error)
}

// VerifiedAuditAnchorReader is an OPTIONAL, bounded audit capability for a
// durable receipt that already names one exact sequence. It reads that event
// and its immediate predecessor in one store snapshot, recomputes both
// canonical hashes, verifies the link, and returns the target's stored
// canonical metadata. It deliberately does not expose a range walk or make an
// old receipt depend on unrelated events appended after its anchor.
type VerifiedAuditAnchorReader interface {
	ReadVerifiedAuditAnchor(
		ctx context.Context,
		seq int64,
	) (event model.AuditEvent, metaCanonical string, found bool, err error)
}

// AuditEventSigner, when configured on a Store (Config.SignEvent), signs every
// appended event after its chain hash is computed. The returned bytes are stored
// as the event's detached Ed25519 signature — excluded from the chain-hash
// preimage by design (see core/internal/store/canon) — so an external verifier
// holding the OFF-BOX public key can confirm each event individually. This closes
// the residual where the ledger tail could be rewritten between the periodic
// signed checkpoints (or after deleting them): every event is its own anchor, and
// changing one requires the private key, not merely raw DB write. The concrete
// signer lives in core/audit and is injected by the composition root, keeping this
// package free of a crypto dependency. nil disables per-event signing (the chain
// + signed checkpoints still apply). It is never called for an event whose draft
// already carries a signature (a checkpoint), so the two signature domains never
// collide. Honest limit: an attacker who also holds the local signing key (full
// data-dir compromise) can re-sign; per-event signatures defend against DB-only
// compromise (injection, stolen backup/replica, an RLS-bypass role) and against
// checkpoint deletion — for the host-compromise case the off-box/HSM-backed signer
// seam plus off-box public-key verification remains the control (docs/SECURITY-HARDENING.md).
type AuditEventSigner func(tenantID string, seq int64, hash []byte) []byte

// HeadRef is a reference to a chain tip: a sequence number and its hash.
type HeadRef struct {
	// Seq is the tip's per-tenant sequence number.
	Seq int64
	// Hash is the tip event's chain hash.
	Hash []byte
}

// VerifyReport is the outcome of verifying a hash chain.
type VerifyReport struct {
	// OK is true when the whole checked range is intact.
	OK bool
	// Checked is the number of events verified.
	Checked int64
	// DeclaredGaps is the number of sanctioned, marker-declared holes crossed.
	// Declared gaps do not fail structural verification.
	DeclaredGaps int64
	// BreakAt is the sequence number of the first inconsistency, or 0 if none.
	BreakAt int64
	// Reason describes the first inconsistency (e.g. "hash-mismatch",
	// "prev-mismatch", "seq-gap", "gap-mismatch", "sig-invalid"), or "" if
	// intact.
	Reason string
}

// ConnectionUseQuery requests a bounded, keyset-paginated page of
// "sessions.connection.used" audit events ordered by (occurred_at, seq) within
// an optional [Since, Until) time range.
type ConnectionUseQuery struct {
	Since           *time.Time // occurred_at >= Since
	Until           *time.Time // occurred_at < Until
	AfterOccurredAt *time.Time // keyset cursor: (occurred_at, seq) > (AfterOccurredAt, AfterSeq)
	AfterSeq        int64
	Limit           int
}

// ConnectionUseEvent is the minimal non-secret projection of one
// "sessions.connection.used" audit row. Arbitrary metadata keys and credential
// values are never exposed.
type ConnectionUseEvent struct {
	Seq        int64
	OccurredAt model.Timestamp
	Connection string
	RunRef     string
}

// ConnectionUsePage is one bounded page of ConnectionUseEvent rows.
type ConnectionUsePage struct {
	Items          []ConnectionUseEvent
	HasMore        bool
	NextOccurredAt *time.Time
	NextSeq        int64
}

// ConnectionUseReader is an OPTIONAL AuditLog capability for reading
// "sessions.connection.used" events over the indexed (tenant_id, action,
// occurred_at, seq) range without scanning the ledger from sequence 0. When
// obtained from a workspace-confined Scope, results are restricted to runs
// belonging to that workspace.
type ConnectionUseReader interface {
	ReadConnectionUses(ctx context.Context, q ConnectionUseQuery) (ConnectionUsePage, error)
}

// WorkspaceConnectionUseReader is implemented by tenant-level audit logs that
// enforce workspace confinement in SQL for confined scopes.
type WorkspaceConnectionUseReader interface {
	ReadWorkspaceConnectionUses(ctx context.Context, workspace model.ID, q ConnectionUseQuery) (ConnectionUsePage, error)
}
