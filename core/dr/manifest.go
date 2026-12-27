// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// BuildOptions carry the bundle metadata the caller has already determined (the
// snapshot it took and the keys it sealed) into the manifest.
type BuildOptions struct {
	// EngineKind is "sqlite" or "postgres".
	EngineKind string
	// Version is the engine binary version (operability).
	Version string
	// Edition is the product edition ("community", "engineer", "business").
	Edition string
	// Store is the snapshot descriptor (method/file/size/sha256), filled by the
	// caller after it took the snapshot.
	Store StoreSnapshot
	// Keys is the list of sealed signing keys in the bundle, by public fingerprint.
	Keys []KeyRef
	// PriorKeys are the audit keys a rotation retired (audit.Signer.PriorKeys), oldest first.
	// They verify what they signed, and the manifest names them (Manifest.PriorAuditKeys).
	PriorKeys []ed25519.PublicKey
	// TipMatch is TipExact (manifest built from the snapshot itself) or
	// TipAdvisory (built from the live store). See the constants.
	TipMatch string
	// Now is the backup instant (RFC3339 UTC is recorded). The caller injects it so
	// the manifest is deterministic in tests.
	Now time.Time
	// Notes is free-form operator context (no secrets).
	Notes string
	// Ledger, when set, serves every chain read from its read-only snapshot
	// instead of Store.Custody. A backup taken beside a serving Postgres node needs
	// it: that backup's own engine is a standby, and Custody is a read-write door
	// that refuses a standby with ErrNotLeader, although the manifest only reads.
	// Nil reads through Custody, as SQLite (a private copy) and the API handler
	// (always the active node) do. The caller opens and closes it.
	Ledger store.AuditReader
}

// BuildManifest reads every tenant chain tip (including the system tenant) from
// st and verifies each chain at backup time, producing the control record for a
// DR bundle. eventPub is the on-box audit verification key (per-event signatures);
// cpVerifier covers the checkpoint key(s). A backup is only ever CERTIFIED over a
// chain that is already green — a tenant whose chain does not verify is recorded
// with VerifiedAtBackup=false and a reason, so the caller can refuse to capture a
// corrupt ledger as if it were a good restore point.
func BuildManifest(ctx context.Context, st store.Store, eventPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, opts BuildOptions) (*Manifest, error) {
	return buildManifest(ctx, func() ([]model.TenantID, error) { return enumerateTenants(ctx, st) }, opts.auditView(st), eventPub, cpVerifier, opts)
}

// BuildManifestFromReader verifies and inventories an existing SQLite snapshot
// without requiring a runtime Store or migrating the snapshot.
func BuildManifestFromReader(ctx context.Context, reader store.DRReader, eventPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, opts BuildOptions) (*Manifest, error) {
	return buildManifest(ctx, func() ([]model.TenantID, error) {
		return enumerateTenantOrgs(ctx, reader.ListOrgs)
	}, reader.ViewAudit, eventPub, cpVerifier, opts)
}

func buildManifest(ctx context.Context, enumerate func() ([]model.TenantID, error), view auditViewFunc, eventPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, opts BuildOptions) (*Manifest, error) {
	if opts.TipMatch != TipExact && opts.TipMatch != TipAdvisory {
		return nil, fmt.Errorf("dr: BuildManifest invalid TipMatch %q", opts.TipMatch)
	}
	tenants, err := enumerate()
	if err != nil {
		return nil, err
	}
	// EVERY tenant gets a real, verified TenantTip — including one whose service is
	// withdrawn. This used to substitute a free-text note for the tip of a withdrawn
	// tenant, because the tip read went through the guarded View and was denied.
	// A note is not a control record: RestoreVerify only ever verifies the tenants
	// listed in m.Tenants, so that tenant's chain, signatures, checkpoints and tip
	// were never checked and `dr verify` could still report PASSED. The physical
	// rows were in the copy; the certification of continuity needed to trust them
	// was not, and the report said otherwise. Reading a chain tip is custodial, so
	// it goes through store.Custody (or opts.Ledger) and is no longer denied.
	notes := opts.Notes

	m := &Manifest{
		Format:     ManifestFormat,
		CreatedAt:  opts.Now.UTC().Format(time.RFC3339),
		EngineKind: opts.EngineKind,
		Version:    opts.Version,
		Edition:    opts.Edition,
		Store:      opts.Store,
		Keys:       opts.Keys,
		TipMatch:   opts.TipMatch,
		Notes:      notes,
	}
	if err := m.recordAuditSigner(eventPub); err != nil {
		return nil, err
	}
	for _, k := range opts.PriorKeys {
		m.PriorAuditKeys = append(m.PriorAuditKeys, PriorAuditKey{PublicKey: base64.StdEncoding.EncodeToString(k), PubSHA256: PubFingerprint(k)})
	}
	for _, t := range tenants {
		tip, err := tenantTip(ctx, view, t, eventPub, opts.PriorKeys, cpVerifier)
		if err != nil {
			return nil, fmt.Errorf("dr: tip for tenant %s: %w", t, err)
		}
		m.Tenants = append(m.Tenants, tip)
	}
	return m, nil
}

// enumerateTenants returns every business tenant plus the reserved system tenant,
// de-duplicated and order-stable. Service state is NOT a filter here: a tenant
// whose service is withdrawn is still in the estate, still in the physical copy,
// and still owed a verifiable chain tip — the whole point of the grace period.
//
// On Postgres without a BYPASSRLS admin pool it FAILS CLOSED: ListOrgs returns
// store.ErrEnumerationNotAuthoritative and this function propagates it, so a backup
// is refused rather than written over a tenant set nobody enumerated.
//
// It used to return an empty set there, and this comment used to say so and put
// the duty on the caller ("must check the count"). Moved the refusal into the
// read itself for exactly that reason — a duty spread across callers is inherited
// by whoever is written next — so there is no count for a caller to check any more.
func enumerateTenants(ctx context.Context, st store.Store) ([]model.TenantID, error) {
	return enumerateTenantOrgs(ctx, func(ctx context.Context) (orgs []model.Org, err error) {
		err = st.System(ctx, func(sys store.SystemScope) error {
			orgs, err = sys.ListOrgs(ctx)
			return err
		})
		return orgs, err
	})
}

func enumerateTenantOrgs(ctx context.Context, list func(context.Context) ([]model.Org, error)) ([]model.TenantID, error) {
	orgs, err := list(ctx)
	if err != nil {
		return nil, err
	}
	var ids []model.TenantID
	for _, o := range orgs {
		ids = append(ids, o.TenantID)
	}
	// The system tenant holds auth + cross-tenant events; it has its own chain and
	// must be captured even though it is not a business org.
	ids = append(ids, model.SystemTenantID)
	seen := make(map[model.TenantID]bool, len(ids))
	out := ids[:0]
	for _, id := range ids {
		if id.IsZero() || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

// auditViewFunc runs fn over one tenant's evidence ledger.
type auditViewFunc func(ctx context.Context, tenant model.TenantID, fn func(store.AuditLog) error) error

// auditView is where the manifest reads every chain from: the caller's read-only
// Ledger when it gave one, otherwise Store.Custody.
func (o BuildOptions) auditView(st store.Store) auditViewFunc {
	if o.Ledger != nil {
		return o.Ledger.ViewAudit
	}
	return func(ctx context.Context, tenant model.TenantID, fn func(store.AuditLog) error) error {
		return st.Custody(ctx, tenant, func(sc store.CustodyScope) error { return fn(sc.Audit()) })
	}
}

// tenantTip reads one tenant's chain tip and verifies the chain, per-event
// signatures and checkpoints at backup time.
func tenantTip(ctx context.Context, view auditViewFunc, t model.TenantID, eventPub ed25519.PublicKey, priors []ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier) (TenantTip, error) {
	tip := TenantTip{Tenant: t.String(), System: t.IsSystem()}
	// A custodial read, not the service door: reading a chain tip must work for a
	// tenant whose service is withdrawn, so it still gets a real, verified tip in
	// the manifest. Both views are custodial; neither is the suspension-gated View.
	err := view(ctx, t, func(log store.AuditLog) error {
		head, has, err := log.Head(ctx)
		if err != nil {
			return err
		}
		if !has {
			// An empty chain verifies vacuously.
			tip.VerifiedAtBackup = true
			return nil
		}
		tip.HeadSeq = head.Seq
		tip.HeadHash = hex.EncodeToString(head.Hash)

		chain, err := log.Verify(ctx, 1)
		if err != nil {
			return err
		}
		events, _, err := verifyEvents(ctx, log, eventPub, priors, nil, cpVerifier)
		if err != nil {
			return err
		}
		var cp audit.CheckpointReport
		if cpVerifier != nil && !cpVerifier.Empty() {
			cp, err = audit.VerifyCheckpointsWith(ctx, log, cpVerifier)
			if err != nil {
				return err
			}
		}
		tip.Checkpoints = cp.Checkpoints
		// A chain with no checkpoint yet is PENDING, not failed (audit.CheckpointStatusPending):
		// the chain and per-event signature checks still gate the verdict, and restore already
		// treats the same state as advisory. A checkpoint that exists and does not
		// verify remains a refusal.
		cpAccepted := cpVerifier == nil || cpVerifier.Empty() || cp.Status() != audit.CheckpointStatusFailed
		tip.VerifiedAtBackup = chain.OK && events.OK && cpAccepted
		tip.VerifyReason = firstVerifyReason(chain, events, cp, cpVerifier)
		tip.EventSigsVerified = events.Signed
		tip.FirstBadEventSeq = events.FirstBadSeq
		return nil
	})
	if err != nil {
		return TenantTip{}, err
	}
	return tip, nil
}

// firstVerifyReason names the first failure across the three checks, or "".
func firstVerifyReason(chain store.VerifyReport, events audit.EventSigReport, cp audit.CheckpointReport, v *audit.CheckpointVerifier) string {
	if !chain.OK {
		return "chain:" + chain.Reason
	}
	if !events.OK {
		return "events:" + events.Reason
	}
	if v != nil && !v.Empty() && cp.Status() == audit.CheckpointStatusFailed {
		return "checkpoints:" + cp.Reason
	}
	return ""
}

// recordAuditSigner makes the manifest name the key that signs the events, eventPub.
// A carried audit key must be that key: a data directory keeps the key its first boot
// minted after the operator's key took over, and a bundle that names a key
// the ledger was not signed with restores under no key at all. When the bundle carries
// none, the signer is recorded as the operator's (OperatorKeys).
func (m *Manifest) recordAuditSigner(eventPub ed25519.PublicKey) error {
	if len(eventPub) != ed25519.PublicKeySize {
		return nil
	}
	signer := PubFingerprint(eventPub)
	carried := false
	for _, k := range m.Keys {
		if k.Role != RoleAudit {
			continue
		}
		if !keyMatches(k.PubSHA256, signer) {
			return fmt.Errorf("dr: the bundle would carry %s (sha256 %s) as the audit key, but the ledger is signed with the key in effect (sha256 %s): back up with the configuration the server signs with", k.Name, k.PubSHA256, signer)
		}
		carried = true
	}
	if !carried {
		m.OperatorKeys = append(m.OperatorKeys, KeyRef{Name: LedgerKeyFile, Role: RoleAudit, PubSHA256: signer})
	}
	return nil
}
