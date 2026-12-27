// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/internal/store/canon"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/core/store"
)

// auditTable is the evidence ledger table name; auditHeadsTable records each
// tenant's current chain tip so Verify can detect tail truncation.
const (
	auditTable           = "audit_events"
	auditHeadsTable      = "audit_heads"
	auditSpoolUsageTable = "audit_spool_usage"
	auditSpoolGapsTable  = "audit_spool_gaps"

	// gapSealEvery bounds in-chain honesty during an unbounded outage: one
	// small signed marker is admitted for every 10k lost events.
	gapSealEvery int64 = 10000
)

// auditColumns is the read column order for the ledger.
var auditColumns = []string{
	"id", "tenant_id", "seq", "occurred_at", "actor", "actor_kind",
	"action", "target_kind", "target_id", "meta", "meta_blind", "payload_hash", "prev_hash", "hash", "sig",
}

// auditLog implements store.AuditLog over the append-only audit_events table for
// one pinned tenant. The chain is per tenant and hash-continuous; sequence holes
// exist only when a signed audit.gap marker declares an explicit degrade
// episode. Append reads the tenant's tail, links the new event, and inserts it
// inside the caller's transaction.
type auditLog struct {
	tx       *sql.Tx
	tenant   model.TenantID
	dia      dialect.Dialect
	clock    model.Clock
	readOnly bool // set in a View scope: Append is rejected
	// signEvent, when non-nil, signs each appended event over its chain hash
	// (store.AuditEventSigner). It is NOT applied to a draft that already carries a
	// signature (a checkpoint), so the checkpoint and per-event signature domains
	// never collide.
	signEvent store.AuditEventSigner
	// spoolMaxBytes is the enabled logical-byte budget; spoolOnFull chooses the
	// deny-closed block policy or the explicit, marker-declared degrade policy.
	spoolMaxBytes int64
	spoolOnFull   store.AuditSpoolMode
	// blindMeta selects the metadata-commitment rule NEW appends seal under. It
	// governs WRITING only — every read resolves the rule from the row's own
	// stored blind — which is what lets a fleet upgrade before it flips, and lets
	// nodes disagree during the flip without breaking the chain.
	blindMeta bool
	// directoryWriter is non-nil only for a mutable tenant scope. It records
	// audit-first ordering before lockTenant so a later directory source write
	// rejects before acquiring the inverse global lock.
	directoryWriter *directoryWriteTracker
	// origin and writeGuard are the custodial write gate (P2 / W1). The scope
	// hands out ONE auditLog per transaction, so origin is a property of the
	// CALL: withCustodyOrigin sets and restores it around a custodial append.
	origin     writeOrigin
	writeGuard func(scopeWriteOp, writeOrigin, model.Kind, model.ID) error
	// runFacts is set when the store registers the sessions.run columns the
	// tool and folder filters read (registry.hasAuditRunFacts). Without it those
	// filters are refused, never answered from nothing.
	runFacts bool
	// runWorkspace is set when the store registers sessions.run with run_ref and
	// authz_workspace_id (registry.hasAuditRunWorkspace) so confined connection
	// usage reads can join the caller's workspace lineage in SQL.
	runWorkspace bool
}

// relation pins every audit read/write to the engine schema. SQLite resolves
// unqualified names through TEMP first, and PostgreSQL follows search_path;
// neither may redirect the ledger, its head, nor spool accounting.
func (a *auditLog) relation(table string) string {
	return directoryWriterRelation(a.dia, table)
}

// Append seals one event and inserts it. Under the explicit degrade policy, a
// zero-valued event with a nil error means the evidence was dropped; callers
// that require the persisted event must check ev.Seq != 0. Per-tenant appends
// are serialized (a Postgres advisory transaction lock; SQLite is
// single-writer), and a unique(tenant_id, seq) constraint is the ground-truth
// backstop against any race that slips through.
func (a *auditLog) Append(ctx context.Context, d model.AuditDraft) (model.AuditEvent, error) {
	if a.readOnly {
		return model.AuditEvent{}, store.ErrReadOnly
	}
	if err := a.noteWrite(); err != nil {
		return model.AuditEvent{}, err
	}
	if a.directoryWriter != nil {
		a.directoryWriter.noteAudit()
	}
	if d.Action == store.ActionAuditGap {
		return model.AuditEvent{}, store.ErrReservedAuditAction
	}
	// Recovery markers are structural, off-box-signed epoch boundaries. A normal
	// caller may name the action only when it carries the detached recovery
	// signature produced by core/audit.RecordRecovery; an unsigned draft is a
	// forged marker and must never enter the immutable ledger.
	if d.Action == store.ActionAuditRecover && len(d.Sig) == 0 {
		return model.AuditEvent{}, store.ErrReservedAuditAction
	}
	// Key-rotation markers are the same shape (F-07): the off-box-signed
	// signing-key epoch boundary produced by core/audit.RecordKeyRotation. Its
	// signature FENCES a retired key, so an unsigned draft naming the action is a
	// forged boundary and must never enter the ledger.
	if d.Action == store.ActionAuditKeyRotation && len(d.Sig) == 0 {
		return model.AuditEvent{}, store.ErrReservedAuditAction
	}
	// OBS-03 ledger correlation: stamp the W3C trace_id/span_id of the request's span
	// (or the extracted inbound trace, when the engine exports none of its own) into
	// the already-redacted, minimal-data Meta — a trace id is correlation, not payload
	// (docs/SECURITY-HARDENING.md). With no trace context this is a no-op. It is the single point that
	// ties every ledger event to the caller's trace (consumed by + any SIEM via
	// the existing audit export).
	d.Meta = obstrace.EnrichAuditMeta(ctx, d.Meta)
	if err := a.lockTenant(ctx); err != nil {
		return model.AuditEvent{}, err
	}
	pending, hasPending, err := a.pendingGap(ctx)
	if err != nil {
		return model.AuditEvent{}, err
	}
	lastSeq, prevHash, err := a.chainEnd(ctx)
	if err != nil {
		return model.AuditEvent{}, err
	}

	mode := a.spoolOnFull
	if mode == "" {
		mode = store.AuditSpoolBlock
	}
	exempt := len(d.Sig) > 0 || d.Action == store.ActionAuditArchiveSegment
	// A draft-carried signature (a checkpoint) was computed over the CURRENT head
	// before this call (core/audit signs the (tenant, headSeq, headHash) preimage
	// inside the same Mutate). Sealing a marker in front of it would re-link its
	// PrevHash to the marker and break the archive verifier's O(1) attested-head
	// binding (checkpointPreimage over line.Seq-1 + prev_hash) on a legitimate
	// chain. So signed drafts never seal: they append contiguously at tail+1 and
	// the episode keeps accumulating until the next unsigned write — the hole
	// positions are chosen at seal time, so a mid-episode checkpoint only shifts
	// them, never the declared count.
	sealsPending := hasPending && len(d.Sig) == 0

	var (
		marker      model.AuditEvent
		markerMeta  string
		markerBlind []byte
		markerSize  int64
	)
	if sealsPending {
		marker, markerMeta, markerBlind, err = a.buildGapMarker(pending, lastSeq, prevHash)
		if err != nil {
			return model.AuditEvent{}, err
		}
		if a.spoolMaxBytes > 0 {
			markerSize = auditEventSpoolBytes(marker, markerMeta, markerBlind)
		}
	}

	incomingSeq, incomingPrev := lastSeq+1, prevHash
	if sealsPending {
		incomingSeq, incomingPrev = marker.Seq+1, marker.Hash
	}
	ev, metaJSON, blind, err := a.buildEvent(d, incomingSeq, incomingPrev)
	if err != nil {
		return model.AuditEvent{}, err
	}

	var usage, spoolBytes int64
	if a.spoolMaxBytes > 0 {
		spoolBytes = auditEventSpoolBytes(ev, metaJSON, blind)
		usage, err = a.lockSpoolUsage(ctx)
		if err != nil {
			return model.AuditEvent{}, err
		}
		// Integrity machinery is small and rate-bounded; checkpoints, archive
		// anchors and gap markers must keep the ledger provable while governance is
		// halted. They are therefore always admitted but remain fully accounted.
		overBudget := budgetWouldExceed(usage, markerSize, a.spoolMaxBytes)
		if !overBudget {
			overBudget = budgetWouldExceed(usage+markerSize, spoolBytes, a.spoolMaxBytes)
		}
		if !exempt && overBudget {
			if mode == store.AuditSpoolBlock {
				// Inherited degrade state remains untouched. Sealing a marker in a
				// transaction that returns this error would only roll it back.
				return model.AuditEvent{}, store.ErrAuditSpoolFull
			}

			current := auditGap{dropped: 1, firstDroppedAt: a.clock.Now().String()}
			if hasPending {
				current.dropped += pending.dropped
				current.firstDroppedAt = pending.firstDroppedAt
			}
			if current.dropped >= gapSealEvery {
				marker, markerMeta, markerBlind, err := a.buildGapMarker(current, lastSeq, prevHash)
				if err != nil {
					return model.AuditEvent{}, err
				}
				if err := a.persistEvent(ctx, marker, markerMeta, markerBlind); err != nil {
					return model.AuditEvent{}, err
				}
				if err := a.deletePendingGap(ctx); err != nil {
					return model.AuditEvent{}, err
				}
				return model.AuditEvent{}, nil
			}
			if err := a.recordDrop(ctx, current.firstDroppedAt); err != nil {
				return model.AuditEvent{}, err
			}
			return model.AuditEvent{}, nil
		}
	}

	if sealsPending {
		if err := a.persistEvent(ctx, marker, markerMeta, markerBlind); err != nil {
			return model.AuditEvent{}, err
		}
		if err := a.deletePendingGap(ctx); err != nil {
			return model.AuditEvent{}, err
		}
	}
	if err := a.persistEvent(ctx, ev, metaJSON, blind); err != nil {
		return model.AuditEvent{}, err
	}
	return ev, nil
}

// auditGap is one pending degrade episode. dropped is the number of sequence
// positions the eventual marker must declare; firstDroppedAt remains stable for
// the entire episode.
type auditGap struct {
	dropped        int64
	firstDroppedAt string
}

// pendingGap reads the tenant's degrade episode after lockTenant has serialized
// this chain's appenders.
func (a *auditLog) pendingGap(ctx context.Context) (auditGap, bool, error) {
	q := a.dia.Rebind("SELECT dropped, first_dropped_at FROM " +
		a.relation(auditSpoolGapsTable) + " WHERE tenant_id = ?")
	var gap auditGap
	err := a.tx.QueryRowContext(ctx, q, a.tenant.String()).Scan(&gap.dropped, &gap.firstDroppedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return auditGap{}, false, nil
	}
	if err != nil {
		return auditGap{}, false, wrapUnavailableErr(err)
	}
	return gap, true, nil
}

// recordDrop increments mutable episode state without advancing either the
// ledger or its usage counter. ON CONFLICT deliberately preserves the first
// timestamp while incrementing the durable count.
func (a *auditLog) recordDrop(ctx context.Context, firstDroppedAt string) error {
	q := a.dia.Rebind("INSERT INTO " + a.relation(auditSpoolGapsTable) +
		" (tenant_id, dropped, first_dropped_at) VALUES (?, 1, ?) " +
		"ON CONFLICT (tenant_id) DO UPDATE SET dropped = " + auditSpoolGapsTable + ".dropped + 1")
	_, err := a.tx.ExecContext(ctx, q, a.tenant.String(), firstDroppedAt)
	return wrapUnavailableErr(err)
}

// deletePendingGap clears mutable episode state only after its signed marker is
// in-chain. A later error rolls both operations back with the caller's tx.
func (a *auditLog) deletePendingGap(ctx context.Context) error {
	q := a.dia.Rebind("DELETE FROM " + a.relation(auditSpoolGapsTable) + " WHERE tenant_id = ?")
	_, err := a.tx.ExecContext(ctx, q, a.tenant.String())
	return wrapUnavailableErr(err)
}

// buildGapMarker constructs the only legitimate audit.gap event. Its hash link
// remains continuous while its sequence skips the dropped positions.
func (a *auditLog) buildGapMarker(gap auditGap, lastSeq int64, prevHash []byte) (model.AuditEvent, string, []byte, error) {
	return a.buildEvent(model.AuditDraft{
		Actor:      model.ActorSystem,
		ActorKind:  model.ActorSystem,
		Action:     store.ActionAuditGap,
		TargetKind: "core.audit_gap",
		Meta: map[string]any{
			store.GapMetaFromSeq: lastSeq + 1,
			store.GapMetaToSeq:   lastSeq + gap.dropped,
			store.GapMetaCount:   gap.dropped,
			store.GapMetaReason:  store.GapReasonSpoolFull,
			store.GapMetaAt:      gap.firstDroppedAt,
		},
	}, lastSeq+gap.dropped+1, prevHash)
}

// buildEvent applies the normal canonical hash and per-event signature flow to
// both caller drafts and internal gap markers.
func (a *auditLog) buildEvent(d model.AuditDraft, seq int64, prevHash []byte) (model.AuditEvent, string, []byte, error) {
	metaJSON, err := canon.CanonicalMeta(d.Meta)
	if err != nil {
		return model.AuditEvent{}, "", nil, err
	}
	// One fresh blind per record, from the CSPRNG, so the metadata commitment that
	// travels off-box is hiding rather than a dictionary-attackable digest. This
	// runs for gap markers too — they reach buildEvent directly, and their metadata
	// is the lowest-entropy in the ledger, so they are exactly the records that
	// would leak under an unblinded rule.
	//
	// When the write gate is closed the record is sealed under the LEGACY rule with
	// no blind, so a node still running the previous binary can verify it. That is
	// a deliberate, operator-visible downgrade for the duration of a rollout, not a
	// fallback: nothing here silently picks the weaker rule.
	var blind []byte
	if a.blindMeta {
		blind = make([]byte, canon.BlindLen)
		if _, err := rand.Read(blind); err != nil {
			return model.AuditEvent{}, "", nil, fmt.Errorf("audit: metadata blind: %w", err)
		}
		// Fail closed on the VALUE, not only on the error. Under Go 1.26 crypto/rand
		// does not report a failure by returning one — it kills the process — so the
		// branch above is a guard against a substituted reader, not against the
		// platform. What must not happen silently is sealing a record with a blind
		// that does not hide: an all-zero blind makes the commitment a deterministic
		// function of the metadata again, reopening the confirmation oracle for that
		// record while everything downstream still looks correct. A real CSPRNG
		// yields this with probability 2^-256, so refusing costs nothing and the
		// refusal is the honest outcome: no row, no marker, no evidence written under
		// a rule that is not the one being claimed.
		if allZero(blind) {
			return model.AuditEvent{}, "", nil, fmt.Errorf("audit: refusing to seal an event with an all-zero metadata blind: the commitment would not be hiding, which reopens the confirmation oracle the blind exists to close; the CSPRNG is not delivering entropy")
		}
	}
	commitment, err := canon.MetaCommitmentFor(blind, metaJSON)
	if err != nil {
		return model.AuditEvent{}, "", nil, err
	}
	ev := model.AuditEvent{
		ID:             model.NewID(),
		TenantID:       a.tenant,
		Seq:            seq,
		OccurredAt:     a.clock.Now(),
		Actor:          d.Actor,
		ActorKind:      d.ActorKind,
		Action:         d.Action,
		TargetKind:     d.TargetKind,
		TargetID:       d.TargetID,
		Meta:           d.Meta,
		MetaCommitment: commitment,
		MetaBlinded:    blind != nil,
		PayloadHash:    d.PayloadHash,
		PrevHash:       prevHash,
		// Sig is a detached Ed25519 signature (audit checkpoints, core/audit). It
		// is excluded from the hash preimage by design (see canon), so it is
		// persisted but does not alter the chain hash it attests.
		Sig: d.Sig,
	}
	pre := canon.Event{
		TenantID:       ev.TenantID.String(),
		Seq:            ev.Seq,
		OccurredAt:     ev.OccurredAt.String(),
		Actor:          ev.Actor,
		ActorKind:      ev.ActorKind,
		Action:         ev.Action,
		TargetKind:     string(ev.TargetKind),
		TargetID:       ev.TargetID.String(),
		MetaCommitment: ev.MetaCommitment,
		PayloadHash:    ev.PayloadHash,
		PrevHash:       ev.PrevHash,
	}
	// EventHash validates the width invariants itself, so a wrong-width digest can
	// never reach the preimage encoder — which zero-pads and truncates to keep the
	// preimage unambiguous, and would otherwise emit a well-formed hash over a stub
	// nobody could explain later.
	ev.Hash, err = canon.EventHash(pre)
	if err != nil {
		return model.AuditEvent{}, "", nil, err
	}
	// Per-event signatures bind tenant, sequence and the computed chain hash.
	// Draft-carried checkpoint signatures stay in their distinct domain and are
	// never overwritten.
	if len(ev.Sig) == 0 && a.signEvent != nil {
		ev.Sig = a.signEvent(ev.TenantID.String(), ev.Seq, ev.Hash)
	}
	return ev, metaJSON, blind, nil
}

// persistEvent inserts one already-sealed event, advances the head, and accounts
// its exact logical bytes when the spool budget is enabled. Internal gap markers
// use this same path and are sanctioned overflow: no guard is applied here.
func (a *auditLog) persistEvent(ctx context.Context, ev model.AuditEvent, metaJSON string, blind []byte) error {
	q := a.dia.Rebind(`INSERT INTO ` + a.relation(auditTable) + `
(id, tenant_id, seq, occurred_at, actor, actor_kind, action, target_kind, target_id, meta, meta_blind, payload_hash, prev_hash, hash, sig)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	_, err := a.tx.ExecContext(ctx, q,
		ev.ID.String(), ev.TenantID.String(), ev.Seq, ev.OccurredAt.String(),
		ev.Actor, ev.ActorKind, ev.Action, string(ev.TargetKind), ev.TargetID.String(),
		metaJSON, blind, ev.PayloadHash, ev.PrevHash, ev.Hash, ev.Sig)
	if err != nil {
		return mapWriteErr(err)
	}
	if err := a.advanceHead(ctx, ev.Seq, ev.Hash); err != nil {
		return err
	}
	// The Merkle tree grows in the row's own transaction, gap markers included, so
	// on a ledger written since core v24 it is never behind the chain. A ledger that
	// predates v24 is completed a bounded number of leaves at a time.
	if err := a.extendTree(ctx, ev.Seq, auditTreeCatchUpPerAppend); err != nil {
		return err
	}
	if a.spoolMaxBytes > 0 {
		q = a.dia.Rebind("UPDATE " + a.relation(auditSpoolUsageTable) +
			" SET bytes = bytes + ? WHERE id = 1")
		if _, err := a.tx.ExecContext(ctx, q, auditEventSpoolBytes(ev, metaJSON, blind)); err != nil {
			return wrapUnavailableErr(err)
		}
	}
	return nil
}

// budgetWouldExceed performs overflow-safe max-budget arithmetic.
func budgetWouldExceed(usage, additional, limit int64) bool {
	return usage > limit || additional > limit-usage
}

// lockSpoolUsage reads and, on Postgres, locks the single global usage row so
// budget checks across tenants serialize with the additive update. SQLite's
// single-writer connection already supplies that serialization and does not
// support SELECT FOR UPDATE.
func (a *auditLog) lockSpoolUsage(ctx context.Context) (int64, error) {
	q := "SELECT bytes FROM " + a.relation(auditSpoolUsageTable) + " WHERE id = 1"
	if a.dia.Name() == store.EnginePostgres {
		q += " FOR UPDATE"
	}
	var usage int64
	if err := a.tx.QueryRowContext(ctx, q).Scan(&usage); err != nil {
		return 0, wrapUnavailableErr(err)
	}
	return usage, nil
}

// auditEventSpoolBytes mirrors the INSERT bindings exactly. Strings use the
// same String conversions, seq is the fixed eight-byte logical integer, and
// nil byte slices naturally contribute zero through len.
//
// blind is a separate parameter rather than a field of ev because the event
// carries the derived COMMITMENT, not the blind that produced it: the blind is
// stored material that never enters the in-memory event. Omitting it would
// under-count every blinded row by BlindLen bytes, and this counter is not
// bookkeeping — it gates audit-spool policy admission, which decides when evidence stops
// being recorded and starts being declared dropped in a signed gap marker. An
// under-count moves that threshold, so the ledger would admit more than the
// operator's configured budget before degrading.
func auditEventSpoolBytes(ev model.AuditEvent, metaJSON string, blind []byte) int64 {
	return int64(len(ev.ID.String()) +
		len(ev.TenantID.String()) +
		8 +
		len(ev.OccurredAt.String()) +
		len(ev.Actor) +
		len(ev.ActorKind) +
		len(ev.Action) +
		len(string(ev.TargetKind)) +
		len(ev.TargetID.String()) +
		len(metaJSON) +
		len(blind) +
		len(ev.PayloadHash) +
		len(ev.PrevHash) +
		len(ev.Hash) +
		len(ev.Sig))
}

// advanceHead records the new chain tip for the tenant. The head lets Verify
// detect deletion of the most-recent events (which leaves no sequence gap). The
// head is not itself signed, so a determined attacker with full database write
// access could tamper both consistently; cryptographic completeness (a signed
// head) is the deferred Ed25519 checkpoint work. It still catches accidental
// truncation and naive tampering, on top of the append-only triggers.
func (a *auditLog) advanceHead(ctx context.Context, seq int64, hash []byte) error {
	q := a.dia.Rebind("INSERT INTO " + a.relation(auditHeadsTable) +
		" (tenant_id, seq, hash) VALUES (?, ?, ?) " +
		"ON CONFLICT (tenant_id) DO UPDATE SET seq = excluded.seq, hash = excluded.hash")
	_, err := a.tx.ExecContext(ctx, q, a.tenant.String(), seq, hash)
	return wrapUnavailableErr(err)
}

// head returns the recorded chain tip for the tenant, or ok=false if none.
func (a *auditLog) head(ctx context.Context) (seq int64, hash []byte, ok bool, err error) {
	q := a.dia.Rebind("SELECT seq, hash FROM " +
		a.relation(auditHeadsTable) + " WHERE tenant_id = ?")
	err = a.tx.QueryRowContext(ctx, q, a.tenant.String()).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	return seq, hash, true, nil
}

// lockTenant serializes concurrent appends for this tenant. On Postgres it takes
// a per-tenant advisory lock for the transaction; on SQLite the single-writer
// model already serializes writers, so it is a no-op.
func (a *auditLog) lockTenant(ctx context.Context) error {
	if a.dia.Name() != store.EnginePostgres {
		return nil
	}
	_, err := a.tx.ExecContext(ctx,
		"SELECT pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended($1, 0))", a.tenant.String())
	return wrapUnavailableErr(err)
}

// LockAppends implements store.AuditAppendLocker. It lets a multi-step
// ceremony acquire every transaction-scoped lock on which Append may wait
// before taking its final database-time observation. The order deliberately
// matches Append: tenant first, then the global spool-usage row when budget
// accounting is enabled. Both locks are re-entrant for the same Postgres
// transaction; SQLite is already single-writer and does not use FOR UPDATE.
func (a *auditLog) LockAppends(ctx context.Context) error {
	if a.readOnly {
		return store.ErrReadOnly
	}
	if err := a.noteLock(); err != nil {
		return err
	}
	// Same notice Append gives before its own lockTenant. This capability takes the
	// SAME per-tenant audit lock, so without it the tracker never learns that audit
	// was taken first and prepare cannot refuse the inverse order before it becomes a
	// cycle. Nothing reaches this through AuthMutate today -- its only production
	// consumer transacts with Mutate -- but the capability is handed out on the public
	// AuthScope.Audit surface, so an unreached hole is tomorrow's blind spot.
	if a.directoryWriter != nil {
		a.directoryWriter.noteAudit()
	}
	if err := a.lockTenant(ctx); err != nil {
		return err
	}
	if a.spoolMaxBytes > 0 {
		_, err := a.lockSpoolUsage(ctx)
		return err
	}
	return nil
}

// chainEnd is where the next event joins the chain: the tip audit_heads records, or
// the last surviving row when no tip is recorded (a ledger older than the table) or
// rows run past it.
//
// The recorded tip wins when the rows end below it, or end at it with another hash:
// events were removed or replaced under a live head. Appending after the last
// surviving row instead moved the recorded tip down to it, and the very next write
// (any sign-in, the checkpoint an engine writes when it starts) erased the one record
// of the cut: `audit verify` answered tail-truncated before a restart and ok after
// it. Continuing from the recorded tip keeps the cut where it was made, as a gap
// (seq-gap) or a broken link (prev-mismatch) that every later verify names, and the
// server goes on recording.
func (a *auditLog) chainEnd(ctx context.Context) (int64, []byte, error) {
	lastSeq, lastHash, err := a.tail(ctx)
	if err != nil {
		return 0, nil, err
	}
	headSeq, headHash, hasHead, err := a.head(ctx)
	if err != nil {
		return 0, nil, wrapUnavailableErr(err)
	}
	if hasHead && headSeq >= lastSeq {
		return headSeq, headHash, nil
	}
	return lastSeq, lastHash, nil
}

// tail returns the tenant's highest sequence number and its hash, or (0,
// ZeroHash) for an empty chain.
func (a *auditLog) tail(ctx context.Context) (int64, []byte, error) {
	q := a.dia.Rebind("SELECT seq, hash FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? ORDER BY seq DESC LIMIT 1")
	var seq int64
	var hash []byte
	err := a.tx.QueryRowContext(ctx, q, a.tenant.String()).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, canon.ZeroHash(), nil
	}
	if err != nil {
		return 0, nil, wrapUnavailableErr(err)
	}
	return seq, hash, nil
}

// Verify walks the tenant's live chain from fromSeq and reports the first
// structural break. If fromSeq lands inside a declared hole, anchoring at the
// last physical row at or below fromSeq-1 verifies a slightly earlier superset
// so the marker can declare that hole. Declared-gap authenticity is proved
// separately by the marker's per-event Ed25519 signature in
// audit.VerifyEvents/the archive verifier with pinned keys; olivares audit
// verify runs all three checks.
//
// A walk that starts exactly at an audit.recover marker whose physical
// predecessor is missing verifies that recovery epoch from the marker's own
// backward link: the marker follows the recorded head, the rows below it are
// quarantined by its signed evidence, and the end of that range may have been
// cut. The marker's authenticity is proved by its signature, as for audit.gap.
func (a *auditLog) Verify(ctx context.Context, fromSeq int64) (store.VerifyReport, error) {
	if fromSeq < 1 {
		fromSeq = 1
	}
	anchorSeq, expectedPrev, err := a.anchorAtOrBelow(ctx, fromSeq-1)
	if err != nil {
		return store.VerifyReport{}, err
	}
	expectedSeq := anchorSeq + 1
	if anchorSeq < fromSeq-1 {
		prev, ok, err := a.recoveryAnchor(ctx, fromSeq)
		if err != nil {
			return store.VerifyReport{}, err
		}
		if ok {
			expectedSeq, expectedPrev = fromSeq, prev
		}
	}

	q := a.dia.Rebind("SELECT " + columnList(auditColumns) + " FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND seq >= ? ORDER BY seq ASC")
	rows, err := a.tx.QueryContext(ctx, q, a.tenant.String(), expectedSeq)
	if err != nil {
		return store.VerifyReport{}, err
	}
	defer rows.Close()

	var report store.VerifyReport
	for rows.Next() {
		ev, metaJSON, _, err := scanAudit(rows)
		if err != nil {
			// An illegal row shape is a chain break to REPORT, not an error to
			// propagate: the ledger is readable and the answer is "this row is not a
			// legal record". Reporting it as unavailability would let an altered
			// discriminator read as an outage.
			var bad malformedRowErr
			if errors.As(err, &bad) {
				report.Checked++
				report.BreakAt, report.Reason = bad.seq, "meta-blind-malformed"
				return report, nil
			}
			return store.VerifyReport{}, err
		}
		report.Checked++
		if ev.Seq != expectedSeq {
			if ev.Action != store.ActionAuditGap {
				report.BreakAt, report.Reason = expectedSeq, "seq-gap"
				return report, nil
			}
			if !declaresGap(metaJSON, expectedSeq, ev.Seq) {
				report.BreakAt, report.Reason = ev.Seq, "gap-mismatch"
				return report, nil
			}
			report.DeclaredGaps++
			expectedSeq = ev.Seq
		} else if ev.Action == store.ActionAuditGap {
			// A marker is meaningful only when its own sequence follows the hole
			// it declares. The reserved-action guard leaves no legitimate writer
			// for an in-place marker.
			report.BreakAt, report.Reason = ev.Seq, "gap-mismatch"
			return report, nil
		}
		if !bytesEqual(ev.PrevHash, expectedPrev) {
			report.BreakAt, report.Reason = ev.Seq, "prev-mismatch"
			return report, nil
		}
		want, err := canon.EventHash(canon.Event{
			TenantID:       ev.TenantID.String(),
			Seq:            ev.Seq,
			OccurredAt:     ev.OccurredAt.String(),
			Actor:          ev.Actor,
			ActorKind:      ev.ActorKind,
			Action:         ev.Action,
			TargetKind:     string(ev.TargetKind),
			TargetID:       ev.TargetID.String(),
			MetaCommitment: ev.MetaCommitment,
			PayloadHash:    ev.PayloadHash,
			PrevHash:       ev.PrevHash,
		})
		if err != nil {
			// Same stance as a malformed blind: a stored digest of the wrong width is
			// an illegal record, and naming it beats reporting an outage.
			report.BreakAt, report.Reason = ev.Seq, "malformed-record"
			return report, nil
		}
		if !bytesEqual(want, ev.Hash) {
			report.BreakAt, report.Reason = ev.Seq, "hash-mismatch"
			return report, nil
		}
		expectedPrev = ev.Hash
		expectedSeq++
	}
	if err := rows.Err(); err != nil {
		return store.VerifyReport{}, err
	}

	// Tail-truncation check: the recorded head must match the last verified
	// event. A head ahead of the chain means the most-recent events were
	// deleted (no sequence gap is left behind, so the walk alone cannot see it).
	lastSeq := expectedSeq - 1
	headSeq, headHash, hasHead, err := a.head(ctx)
	if err != nil {
		return store.VerifyReport{}, err
	}
	if hasHead {
		switch {
		case headSeq > lastSeq:
			report.BreakAt, report.Reason = lastSeq+1, "tail-truncated"
			return report, nil
		case headSeq == lastSeq && lastSeq >= fromSeq && !bytesEqual(headHash, expectedPrev):
			report.BreakAt, report.Reason = lastSeq, "head-mismatch"
			return report, nil
		}
	}

	// An empty range proves nothing. In particular, post-erasure and compliance
	// callers must not be able to turn an absent ledger into "verified" evidence
	// through vacuous truth.
	if report.Checked == 0 {
		report.Reason = "no-events"
		return report, nil
	}
	report.OK = true
	return report, nil
}

// declaresGap delegates the single acceptance rule shared by live and archive
// verification to core/store.
func declaresGap(metaJSON string, expectedSeq, markerSeq int64) bool {
	return store.DeclaresGap(metaJSON, expectedSeq, markerSeq)
}

// Head returns the tenant's current chain tip (highest seq + its hash), reading
// the actual last event, or ok=false for an empty chain.
func (a *auditLog) Head(ctx context.Context) (store.HeadRef, bool, error) {
	seq, hash, err := a.tail(ctx)
	if err != nil {
		return store.HeadRef{}, false, err
	}
	if seq == 0 {
		return store.HeadRef{}, false, nil
	}
	return store.HeadRef{Seq: seq, Hash: hash}, true, nil
}

// RecordedHead implements store.RecordedHeadReader: the tip recorded in
// audit_heads, which is NOT the same question as Head (the last surviving event
// row). Only a caller that can see both can tell an emptied ledger from an empty
// one — see the interface doc.
func (a *auditLog) RecordedHead(ctx context.Context) (store.HeadRef, bool, error) {
	seq, hash, ok, err := a.head(ctx)
	if err != nil || !ok {
		return store.HeadRef{}, false, err
	}
	return store.HeadRef{Seq: seq, Hash: hash}, true, nil
}

// Walk streams the tenant's events in sequence order from fromSeq.
func (a *auditLog) Walk(ctx context.Context, fromSeq int64, fn func(model.AuditEvent) error) error {
	q := a.dia.Rebind("SELECT " + columnList(auditColumns) + " FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND seq >= ? ORDER BY seq ASC")
	rows, err := a.tx.QueryContext(ctx, q, a.tenant.String(), fromSeq)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		ev, _, _, err := scanAudit(rows)
		if err != nil {
			return err
		}
		if err := fn(ev); err != nil {
			return err
		}
	}
	return rows.Err()
}

// WalkFiltered implements store.FilteredWalker (CUTS A3): the audit list's
// filter set applied in SQL over the (tenant_id, seq) walk, so a filtered list
// decodes only matching rows — the AU2-05 measurement was 63.7 ms of decode for
// a needle filter, and the model for the same answer in SQL is 4.5 ms.
// Prefixes compare as substr equality with a CHARACTER count (review: a byte
// count would truncate multibyte prefixes mid-string; SQLite and PostgreSQL
// substr both count characters), never LIKE — exactly strings.HasPrefix.
// Q is applied IN GO after the structural predicates, with the handler's own
// Unicode rules (strings.ToLower + strings.Contains): SQLite's lower() folds
// ASCII only and PostgreSQL has no instr, so no SQL rendering of Q keeps the
// published semantics on both engines.
func (a *auditLog) WalkFiltered(ctx context.Context, fromSeq int64, f store.AuditFilter, fn func(model.AuditEvent) error) error {
	return a.walkFiltered(ctx, "seq >= ?", fromSeq, "ASC", f, func(ev model.AuditEvent, _ string) error { return fn(ev) })
}

// WalkFilteredCanonical implements store.FilteredCanonicalWalker: WalkFiltered, with the
// canonical metadata scanAudit already reads for each row instead of discarding it.
func (a *auditLog) WalkFilteredCanonical(ctx context.Context, fromSeq int64, f store.AuditFilter, fn func(ev model.AuditEvent, metaCanonical string) error) error {
	return a.walkFiltered(ctx, "seq >= ?", fromSeq, "ASC", f, fn)
}

// WalkAction implements store.ActionWalker. Both equalities and the order are those of the
// (tenant_id, action, occurred_at, seq) index, so neither engine reads the tenant's other
// events or sorts.
func (a *auditLog) WalkAction(ctx context.Context, action string, fn func(ev model.AuditEvent, metaCanonical string) error) error {
	q := a.dia.Rebind("SELECT " + columnList(auditColumns) + " FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND action = ? ORDER BY occurred_at ASC, seq ASC")
	rows, err := a.tx.QueryContext(ctx, q, a.tenant.String(), action)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		ev, meta, _, err := scanAudit(rows)
		if err != nil {
			return err
		}
		if err := fn(ev, meta); err != nil {
			return err
		}
	}
	return rows.Err()
}

// WalkFilteredDesc implements store.FilteredReverseWalker: WalkFiltered's predicates
// and Q rule unchanged, over seq <= toSeq, newest first.
func (a *auditLog) WalkFilteredDesc(ctx context.Context, toSeq int64, f store.AuditFilter, fn func(model.AuditEvent) error) error {
	return a.walkFiltered(ctx, "seq <= ?", toSeq, "DESC", f, func(ev model.AuditEvent, _ string) error { return fn(ev) })
}

// filterPredicates renders the structural predicates of an AuditFilter (every field
// but Q) as WHERE terms and their arguments, for the filtered walks and the count.
func (a *auditLog) filterPredicates(f store.AuditFilter) ([]string, []any, error) {
	var where []string
	var args []any
	if f.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, f.Actor)
	}
	// Prefixes compare as EXACT BYTES (substr length-prefix equality), never as
	// LIKE patterns: SQLite's LIKE is case-insensitive by default and _ / % are
	// wildcards, while the contract is strings.HasPrefix.
	if f.ActionPrefix != "" {
		where = append(where, "substr(action, 1, ?) = ?")
		args = append(args, utf8.RuneCountInString(f.ActionPrefix), f.ActionPrefix)
	}
	// A suffix is the same rule from the other end: the action is at least that long, and
	// its last characters equal it. The length test keeps a short action from reaching
	// the substr call with a start before the first character. Several suffixes are ORed
	// in one term, so an action that ends in more than one of them is still one row.
	var suffixTerms []string
	for _, suffix := range f.ActionSuffixes {
		if suffix == "" {
			continue
		}
		n := utf8.RuneCountInString(suffix)
		suffixTerms = append(suffixTerms, "(length(action) >= ? AND substr(action, length(action) - ? + 1) = ?)")
		args = append(args, n, n, suffix)
	}
	if len(suffixTerms) > 0 {
		where = append(where, "("+strings.Join(suffixTerms, " OR ")+")")
	}
	for _, excluded := range f.ExcludeActionPrefixes {
		where = append(where, "substr(action, 1, ?) <> ?")
		args = append(args, utf8.RuneCountInString(excluded), excluded)
	}
	// An excluded suffix is the suffix rule above, negated: an action shorter than the
	// suffix cannot end in it and stays.
	for _, excluded := range f.ExcludeActionSuffixes {
		if excluded == "" {
			continue
		}
		n := utf8.RuneCountInString(excluded)
		where = append(where, "NOT (length(action) >= ? AND substr(action, length(action) - ? + 1) = ?)")
		args = append(args, n, n, excluded)
	}
	for _, excluded := range f.ExcludeActions {
		where = append(where, "action <> ?")
		args = append(args, excluded)
	}
	if f.TargetKind != "" {
		where = append(where, "target_kind = ?")
		args = append(args, f.TargetKind)
	}
	if f.TargetID != "" {
		where = append(where, "target_id = ?")
		args = append(args, f.TargetID)
	}
	if f.Since != nil {
		where = append(where, "occurred_at >= ?")
		args = append(args, model.NewTimestamp(*f.Since).String())
	}
	if f.Until != nil {
		where = append(where, "occurred_at <= ?")
		args = append(args, model.NewTimestamp(*f.Until).String())
	}
	if f.Tool != "" || f.Folder != "" {
		clause, runArgs, err := a.runFactsPredicate(f)
		if err != nil {
			return nil, nil, err
		}
		where = append(where, clause)
		args = append(args, runArgs...)
	}
	return where, args, nil
}

// CountFiltered implements store.FilteredCounter: the filtered walks' predicates as one
// COUNT, so nothing is decoded. Q is a Go rule over decoded rows and is refused. With
// Since set, the count starts after the newest event recorded before it (a backwards
// walk of the (tenant_id, seq) key that stops at the first older event), so its cost
// follows the events since, not the ledger's length. Events are appended in time order,
// which makes every event after that one a match for Since.
func (a *auditLog) CountFiltered(ctx context.Context, f store.AuditFilter) (int64, error) {
	if f.Q != "" {
		return 0, store.ErrAuditFilterUnavailable
	}
	where := []string{"tenant_id = ?"}
	args := []any{a.tenant.String()}
	if f.Since != nil {
		var before sql.NullInt64
		probe := a.dia.Rebind("SELECT seq FROM " + a.relation(auditTable) +
			" WHERE tenant_id = ? AND occurred_at < ? ORDER BY seq DESC LIMIT 1")
		err := a.tx.QueryRowContext(ctx, probe, a.tenant.String(), model.NewTimestamp(*f.Since).String()).Scan(&before)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if before.Valid {
			where = append(where, "seq > ?")
			args = append(args, before.Int64)
		}
	}
	preds, predArgs, err := a.filterPredicates(f)
	if err != nil {
		return 0, err
	}
	where, args = append(where, preds...), append(args, predArgs...)
	q := a.dia.Rebind("SELECT COUNT(*) FROM " + a.relation(auditTable) + " WHERE " + strings.Join(where, " AND "))
	var n int64
	if err := a.tx.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// walkFiltered is the one filtered walk: seqCond bounds the sequence and order is
// the scan direction; both are the two fixed literals of its callers above. fn gets
// each matching event and the canonical metadata it stores.
func (a *auditLog) walkFiltered(ctx context.Context, seqCond string, seq int64, order string, f store.AuditFilter, fn func(model.AuditEvent, string) error) error {
	where := []string{"tenant_id = ?", seqCond}
	args := []any{a.tenant.String(), seq}
	preds, predArgs, err := a.filterPredicates(f)
	if err != nil {
		return err
	}
	where, args = append(where, preds...), append(args, predArgs...)
	sqlText := "SELECT " + columnList(auditColumns) + " FROM " + a.relation(auditTable) +
		" WHERE " + strings.Join(where, " AND ") + " ORDER BY seq " + order
	// The bound goes to the store, so it stops reading at Limit rows. Q still filters in
	// Go below, so a walk with Q reads unbounded and stops by Limit there instead.
	if f.Limit > 0 && f.Q == "" {
		sqlText += " LIMIT ?"
		args = append(args, f.Limit)
	}
	q := a.dia.Rebind(sqlText)
	rows, err := a.tx.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	// Q keeps the handler's Unicode rules exactly (review), so it runs in Go on
	// the structurally-narrowed rows — not in SQL, where lower() folds ASCII
	// only on SQLite and instr does not exist on PostgreSQL.
	var needle string
	if f.Q != "" {
		needle = strings.ToLower(f.Q)
	}
	yielded := 0
	for rows.Next() {
		ev, meta, _, err := scanAudit(rows)
		if err != nil {
			return err
		}
		if needle != "" && !auditQMatch(ev, needle) {
			continue
		}
		if err := fn(ev, meta); err != nil {
			return err
		}
		if yielded++; f.Limit > 0 && yielded >= f.Limit {
			return nil
		}
	}
	return rows.Err()
}

// The facts the tool and folder filters read, and the approval entries they
// follow. The sessions module owns the columns (modules/sessions/runtime_schema.go:
// provider_driver, workspace_path, approval_ref) and the governance module the
// approval kind; the run table and kind are the engine's fixed relation
// (custodial_relation.go).
const (
	auditRunToolColumn     = "provider_driver"
	auditRunFolderColumn   = "workspace_path"
	auditRunApprovalColumn = "approval_ref"
	auditApprovalKind      = model.Kind("governance.approval")
)

// hasAuditRunFacts reports whether the registered sessions.run entity carries
// the columns the tool and folder filters read. Nothing else is trusted: a
// differently shaped table of that name must not turn the filter into an SQL error.
func (r *registry) hasAuditRunFacts() bool {
	if r == nil {
		return false
	}
	desc, ok := r.lookup(custodyRunKind)
	if !ok || desc.Table != custodyRunTable {
		return false
	}
	have := map[string]bool{}
	for _, field := range desc.Fields {
		have[field.Name] = true
	}
	return have[auditRunToolColumn] && have[auditRunFolderColumn] && have[auditRunApprovalColumn]
}

func (r *registry) hasAuditRunWorkspace() bool {
	if r == nil {
		return false
	}
	desc, ok := r.lookup(custodyRunKind)
	if !ok || desc.Table != custodyRunTable {
		return false
	}
	have := map[string]bool{}
	for _, field := range desc.Fields {
		have[field.Name] = true
	}
	return have[custodyRunRefColumn] && have[custodyRunLineageColumn]
}

// runFactsPredicate renders ?tool and ?folder as one predicate over the ledger
// row: the entry targets a sessions.run row with those facts, or the approval
// that such a run names. Both are exact matches on the tenant's own runs. A
// store that does not register the facts refuses, because an empty page would
// claim there is nothing and an ignored filter would claim everything.
//
// ponytail: provider_driver and workspace_path are not indexed, so a filtered
// request reads the tenant's runs once and probes that set for each ledger row,
// the same cost class as the unindexed actor and target_id filters; upgrade
// trigger: a filtered list that is slow on a real tenant, then index the two
// columns in the sessions schema.
func (a *auditLog) runFactsPredicate(f store.AuditFilter) (string, []any, error) {
	if !a.runFacts {
		return "", nil, store.ErrAuditFilterUnavailable
	}
	conds := []string{"tenant_id = ?"}
	subArgs := []any{a.tenant.String()}
	if f.Tool != "" {
		conds = append(conds, auditRunToolColumn+" = ?")
		subArgs = append(subArgs, f.Tool)
	}
	if f.Folder != "" {
		conds = append(conds, auditRunFolderColumn+" = ?")
		subArgs = append(subArgs, f.Folder)
	}
	from := " FROM " + a.relation(custodyRunTable) + " WHERE " + strings.Join(conds, " AND ")
	// An entry without a target id stores "" and must never meet a run whose
	// approval_ref is "": the approval branch needs a real id on both sides.
	clause := "((target_kind = ? AND target_id IN (SELECT " + model.ColID + from + "))" +
		" OR (target_kind = ? AND target_id <> '' AND target_id IN (SELECT " + auditRunApprovalColumn + from + ")))"
	args := []any{string(custodyRunKind)}
	args = append(args, subArgs...)
	args = append(args, string(auditApprovalKind))
	args = append(args, subArgs...)
	return clause, args, nil
}

// auditQMatch is the handler's q rule, verbatim: a case-insensitive substring
// over action, actor, target kind and target id (Go's strings.ToLower, full
// Unicode). needle is already lowered.
func auditQMatch(ev model.AuditEvent, needle string) bool {
	targetID := ""
	if !ev.TargetID.IsZero() {
		targetID = ev.TargetID.String()
	}
	return strings.Contains(strings.ToLower(ev.Action), needle) ||
		strings.Contains(strings.ToLower(ev.Actor), needle) ||
		strings.Contains(strings.ToLower(string(ev.TargetKind)), needle) ||
		strings.Contains(strings.ToLower(targetID), needle)
}

// WalkCanonical implements store.CanonicalWalker: the same SELECT and ordering
// as Walk, but yielding the STORED canonical meta string scanAudit already
// returns instead of discarding it. That string is the authoritative MetaDigest
// input (canon), so a consumer (archival export) can re-derive
// canon.EventHash offline with no round-trip ambiguity.
func (a *auditLog) WalkCanonical(ctx context.Context, fromSeq int64, fn func(ev model.AuditEvent, metaCanonical string, metaBlind []byte) error) error {
	q := a.dia.Rebind("SELECT " + columnList(auditColumns) + " FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND seq >= ? ORDER BY seq ASC")
	rows, err := a.tx.QueryContext(ctx, q, a.tenant.String(), fromSeq)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		ev, meta, blind, err := scanAudit(rows)
		if err != nil {
			return err
		}
		if err := fn(ev, meta, blind); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ReadVerifiedAuditAnchor implements store.VerifiedAuditAnchorReader. The
// target and its immediate predecessor are selected by one statement so a
// concurrent append cannot move a separately-read head underneath the proof.
// Two canonical hashes are sufficient for this receipt-local claim: the
// target row is well formed and links to the exact stored predecessor. Full
// chain/tail verification remains AuditLog.Verify's separate responsibility.
func (a *auditLog) ReadVerifiedAuditAnchor(
	ctx context.Context,
	seq int64,
) (model.AuditEvent, string, bool, error) {
	if seq < 1 {
		return model.AuditEvent{}, "", false, nil
	}
	relation := a.relation(auditTable)
	query := a.dia.Rebind("SELECT " + columnList(auditColumns) + " FROM " + relation +
		" WHERE tenant_id = ? AND seq IN (SELECT seq FROM " + relation +
		" WHERE tenant_id = ? AND seq <= ? ORDER BY seq DESC LIMIT 2) ORDER BY seq ASC")
	rows, err := a.tx.QueryContext(ctx, query, a.tenant.String(), a.tenant.String(), seq)
	if err != nil {
		return model.AuditEvent{}, "", false, err
	}
	defer rows.Close()
	type canonicalRow struct {
		event model.AuditEvent
		meta  string
	}
	selected := make([]canonicalRow, 0, 2)
	for rows.Next() {
		event, meta, _, scanErr := scanAudit(rows)
		if scanErr != nil {
			return model.AuditEvent{}, "", false, scanErr
		}
		selected = append(selected, canonicalRow{event: event, meta: meta})
	}
	if err := rows.Err(); err != nil {
		return model.AuditEvent{}, "", false, err
	}
	if len(selected) == 0 || selected[len(selected)-1].event.Seq != seq {
		return model.AuditEvent{}, "", false, nil
	}
	verifyHash := func(event model.AuditEvent) error {
		want, hashErr := canon.EventHash(canon.Event{
			TenantID: event.TenantID.String(), Seq: event.Seq,
			OccurredAt: event.OccurredAt.String(), Actor: event.Actor,
			ActorKind: event.ActorKind, Action: event.Action,
			TargetKind: string(event.TargetKind), TargetID: event.TargetID.String(),
			MetaCommitment: event.MetaCommitment, PayloadHash: event.PayloadHash,
			PrevHash: event.PrevHash,
		})
		if hashErr != nil || !bytesEqual(want, event.Hash) {
			return fmt.Errorf("audit anchor seq %d has an invalid canonical hash", event.Seq)
		}
		return nil
	}
	target := selected[len(selected)-1]
	if err := verifyHash(target.event); err != nil {
		return model.AuditEvent{}, "", false, err
	}
	if seq == 1 {
		if len(selected) != 1 || !bytesEqual(target.event.PrevHash, make([]byte, 32)) {
			return model.AuditEvent{}, "", false, fmt.Errorf("audit anchor seq 1 has a predecessor")
		}
	} else {
		if len(selected) != 2 || selected[0].event.Seq != seq-1 {
			return model.AuditEvent{}, "", false, fmt.Errorf("audit anchor seq %d lacks its predecessor", seq)
		}
		predecessor := selected[0].event
		if err := verifyHash(predecessor); err != nil {
			return model.AuditEvent{}, "", false, err
		}
		if !bytesEqual(target.event.PrevHash, predecessor.Hash) {
			return model.AuditEvent{}, "", false, fmt.Errorf("audit anchor seq %d breaks predecessor linkage", seq)
		}
	}
	return target.event, target.meta, true, nil
}

// Compile-time proof the ledger exposes the canonical-walk and connection-use capabilities.
var _ store.CanonicalWalker = (*auditLog)(nil)
var _ store.ActionWalker = (*auditLog)(nil)
var _ store.VerifiedAuditAnchorReader = (*auditLog)(nil)
var _ store.ConnectionUseReader = (*auditLog)(nil)
var _ store.WorkspaceConnectionUseReader = (*auditLog)(nil)

const (
	auditConnectionUseAction      = "sessions.connection.used"
	defaultConnectionUsePageLimit = 1000
	maxConnectionUsePageLimit     = 1000
)

// ReadConnectionUses implements store.ConnectionUseReader for tenant-wide callers.
func (a *auditLog) ReadConnectionUses(ctx context.Context, q store.ConnectionUseQuery) (store.ConnectionUsePage, error) {
	return a.readConnectionUses(ctx, "", q)
}

// ReadWorkspaceConnectionUses implements store.WorkspaceConnectionUseReader for confined scopes.
func (a *auditLog) ReadWorkspaceConnectionUses(ctx context.Context, workspace model.ID, q store.ConnectionUseQuery) (store.ConnectionUsePage, error) {
	if workspace.IsZero() {
		return store.ConnectionUsePage{}, fmt.Errorf("%w: confinement workspace id is zero", store.ErrWorkspaceConfinement)
	}
	return a.readConnectionUses(ctx, workspace, q)
}

func (a *auditLog) readConnectionUses(ctx context.Context, workspace model.ID, q store.ConnectionUseQuery) (store.ConnectionUsePage, error) {
	if !workspace.IsZero() && !a.runWorkspace {
		return store.ConnectionUsePage{}, store.ErrAuditFilterUnavailable
	}
	if q.Since != nil && q.Until != nil && !q.Since.Before(*q.Until) {
		return store.ConnectionUsePage{}, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > maxConnectionUsePageLimit {
		limit = defaultConnectionUsePageLimit
	}
	where := []string{"a.tenant_id = ?", "a.action = ?"}
	args := []any{a.tenant.String(), auditConnectionUseAction}
	if q.Since != nil {
		where = append(where, "a.occurred_at >= ?")
		args = append(args, model.NewTimestamp(*q.Since).String())
	}
	if q.Until != nil {
		where = append(where, "a.occurred_at < ?")
		args = append(args, model.NewTimestamp(*q.Until).String())
	}
	if q.AfterOccurredAt != nil {
		afterTS := model.NewTimestamp(*q.AfterOccurredAt).String()
		where = append(where, "(a.occurred_at > ? OR (a.occurred_at = ? AND a.seq > ?))")
		args = append(args, afterTS, afterTS, q.AfterSeq)
	} else if q.AfterSeq > 0 {
		where = append(where, "a.seq > ?")
		args = append(args, q.AfterSeq)
	}
	if !workspace.IsZero() {
		var wsCond string
		if a.dia.Name() == store.EnginePostgres {
			wsCond = "a.meta LIKE '{%' AND EXISTS (SELECT 1 FROM " + a.relation(custodyRunTable) +
				" r WHERE r.tenant_id = a.tenant_id AND r." + custodyRunLineageColumn + " = ? AND r." +
				custodyRunRefColumn + " = (a.meta::jsonb ->> 'run_ref'))"
		} else {
			wsCond = "json_valid(a.meta) AND EXISTS (SELECT 1 FROM " + a.relation(custodyRunTable) +
				" r WHERE r.tenant_id = a.tenant_id AND r." + custodyRunLineageColumn + " = ? AND r." +
				custodyRunRefColumn + " = json_extract(a.meta, '$.run_ref'))"
		}
		where = append(where, wsCond)
		args = append(args, workspace.String())
	}
	args = append(args, limit+1)
	query := a.dia.Rebind("SELECT a.seq, a.occurred_at, a.meta FROM " + a.relation(auditTable) +
		" a WHERE " + strings.Join(where, " AND ") + " ORDER BY a.occurred_at ASC, a.seq ASC LIMIT ?")
	rows, err := a.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return store.ConnectionUsePage{}, err
	}
	defer rows.Close()

	page := store.ConnectionUsePage{Items: make([]store.ConnectionUseEvent, 0, min(limit, 64))}
	scanned := 0
	var lastAt time.Time
	var lastSeq int64
	for rows.Next() {
		var seq int64
		var occurredRaw, metaCanonical string
		if err := rows.Scan(&seq, &occurredRaw, &metaCanonical); err != nil {
			return store.ConnectionUsePage{}, err
		}
		scanned++
		if scanned > limit {
			page.HasMore = true
			nextAt := lastAt
			page.NextOccurredAt = &nextAt
			page.NextSeq = lastSeq
			break
		}
		ts, err := model.ParseTimestamp(occurredRaw)
		if err != nil {
			return store.ConnectionUsePage{}, err
		}
		lastAt = ts.Time()
		lastSeq = seq
		var meta struct {
			Connection string `json:"connection"`
			RunRef     string `json:"run_ref"`
		}
		if err := json.Unmarshal([]byte(metaCanonical), &meta); err != nil || meta.Connection == "" || meta.RunRef == "" {
			continue
		}
		page.Items = append(page.Items, store.ConnectionUseEvent{
			Seq:        seq,
			OccurredAt: ts,
			Connection: meta.Connection,
			RunRef:     meta.RunRef,
		})
	}
	if err := rows.Err(); err != nil {
		return store.ConnectionUsePage{}, err
	}
	return page, nil
}

// anchorAtOrBelow returns the last physical row at or below seq, or the genesis
// anchor when no such row exists. The non-exact lookup is what lets Verify
// begin from a sequence position inside a declared hole.
func (a *auditLog) anchorAtOrBelow(ctx context.Context, seq int64) (int64, []byte, error) {
	q := a.dia.Rebind("SELECT seq, hash FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND seq <= ? ORDER BY seq DESC LIMIT 1")
	var anchorSeq int64
	var h []byte
	err := a.tx.QueryRowContext(ctx, q, a.tenant.String(), seq).Scan(&anchorSeq, &h)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, canon.ZeroHash(), nil
	}
	if err != nil {
		return 0, nil, err
	}
	return anchorSeq, h, nil
}

// recoveryAnchor returns the backward link of the audit.recover marker at seq,
// or ok=false when the row at seq is absent or is not such a marker.
func (a *auditLog) recoveryAnchor(ctx context.Context, seq int64) ([]byte, bool, error) {
	q := a.dia.Rebind("SELECT action, prev_hash FROM " + a.relation(auditTable) +
		" WHERE tenant_id = ? AND seq = ?")
	var action string
	var prev []byte
	err := a.tx.QueryRowContext(ctx, q, a.tenant.String(), seq).Scan(&action, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return prev, action == store.ActionAuditRecover, nil
}

// rowScanner is the row-reading surface shared by *sql.Row and *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanAudit reads one ledger row into an AuditEvent plus its stored canonical
// meta string (needed to recompute the chain hash without round-trip ambiguity).
// malformedRowErr marks a stored audit row whose own shape is illegal, and
// carries the sequence so Verify can name the break instead of failing opaquely.
// It is deliberately distinct from an I/O error: an unreadable database makes
// verification UNAVAILABLE, while an illegal row is a finding ABOUT the ledger.
type malformedRowErr struct {
	seq int64
	id  string
	err error
}

func (e malformedRowErr) Error() string {
	return fmt.Sprintf("audit event %s seq %d: %v", e.id, e.seq, e.err)
}

func (e malformedRowErr) Unwrap() error { return e.err }

func scanAudit(rs rowScanner) (model.AuditEvent, string, []byte, error) {
	var (
		ev                      model.AuditEvent
		id, tenantID            string
		targetKind, targetID    string
		occurredAt, meta        string
		metaBlind               []byte
		payloadHash, prev, hash []byte
		sig                     []byte
	)
	if err := rs.Scan(&id, &tenantID, &ev.Seq, &occurredAt, &ev.Actor, &ev.ActorKind,
		&ev.Action, &targetKind, &targetID, &meta, &metaBlind, &payloadHash, &prev, &hash, &sig); err != nil {
		return model.AuditEvent{}, "", nil, err
	}
	ts, err := model.ParseTimestamp(occurredAt)
	if err != nil {
		return model.AuditEvent{}, "", nil, err
	}
	ev.ID = model.ID(id)
	ev.TenantID = model.TenantID(tenantID)
	ev.OccurredAt = ts
	ev.TargetKind = model.Kind(targetKind)
	ev.TargetID = model.ID(targetID)
	ev.Meta = nil // the canonical string is authoritative; callers re-parse if needed
	// The commitment IS resolved here, unlike Meta: it is the hash input every read
	// path needs and the one value the projections carry off-box, so resolving it
	// once at the decoder is what stops the choice of rule (blinded vs the legacy
	// unblinded digest, keyed on the stored blind) from diverging between Verify,
	// the export, the archive and the push feed.
	//
	// Resolving here also makes the decoder the single gate on the discriminator:
	// a row whose blind is neither absent nor BlindLen bytes never becomes an
	// in-memory event at all, so no downstream path has to remember to check it.
	ev.MetaCommitment, err = canon.MetaCommitmentFor(metaBlind, meta)
	if err != nil {
		return model.AuditEvent{}, "", nil, malformedRowErr{seq: ev.Seq, id: id, err: err}
	}
	// The rule travels with the row. Without this the derived commitment is 32
	// opaque bytes with no way to tell which rule made it, and every projection
	// downstream would have to guess — which is how the legacy unblinded digest
	// would end up on the wire.
	ev.MetaBlinded = metaBlind != nil
	ev.PayloadHash = payloadHash
	ev.PrevHash = prev
	ev.Hash = hash
	ev.Sig = sig
	return ev, meta, metaBlind, nil
}

// columnList joins column names for a SELECT.
func columnList(cols []string) string {
	out := ""
	for i, c := range cols {
		if i > 0 {
			out += ", "
		}
		out += c
	}
	return out
}

// bytesEqual is a constant-length-agnostic equality for digests.
func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// allZero reports whether every byte is zero.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
