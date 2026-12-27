// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// RestoreReport is the structured outcome of verifying a restored store against
// the manifest it was restored from. OK is true only when the restore is
// ledger-continuity-safe: every tenant chain is internally consistent, every
// per-event signature verifies against the restored key, every checkpoint
// verifies, the restored signing-key fingerprint matches the manifest, and (in
// TipExact mode) every restored tip equals the manifest tip.
type RestoreReport struct {
	OK       bool           `json:"ok"`
	Engine   string         `json:"engine"`
	TipMatch string         `json:"tip_match_mode"`
	Tenants  []TenantVerify `json:"tenants"`
	Key      KeyVerify      `json:"audit_key"`
	Problems []string       `json:"problems,omitempty"`
	// KeyServiceMissing is true when all that failed is what a key service may have signed and
	// cpVerifier has no key of one: nobody judged the ledger.
	KeyServiceMissing bool `json:"-"`
}

// TenantVerify is one tenant chain's post-restore verification.
type TenantVerify struct {
	Tenant           string `json:"tenant"`
	System           bool   `json:"system,omitempty"`
	ChainOK          bool   `json:"chain_ok"`
	ChainReason      string `json:"chain_reason,omitempty"`
	EventsOK         bool   `json:"events_ok"`
	EventsReason     string `json:"events_reason,omitempty"`
	EventsSigned     int    `json:"events_signed"`
	EventsTotal      int    `json:"events_total"`
	CheckpointsOK    bool   `json:"checkpoints_ok"`
	CheckpointReason string `json:"checkpoint_reason,omitempty"`
	// CheckpointNote is an ADVISORY note (not a failure) — e.g. a restored young
	// estate that never sealed a checkpoint. Integrity is still proven by the chain
	// verify + per-event signatures; the missing off-box anchor is informational.
	CheckpointNote string `json:"checkpoint_note,omitempty"`
	// TipOK is the tip-match outcome. In TipExact mode a false TipOK fails the
	// tenant; in TipAdvisory mode TipOK is informational (TipNote explains).
	TipOK bool `json:"tip_ok"`
	// Missing is true when the manifest recorded a non-empty chain for this tenant
	// but the restored store has NO events for it — a lost chain. It ALWAYS fails
	// the restore, in both tip modes (an empty restored chain verifies vacuously,
	// so the chain/tip checks would otherwise miss it in advisory mode).
	Missing     bool   `json:"missing,omitempty"`
	RestoredSeq int64  `json:"restored_seq"`
	ManifestSeq int64  `json:"manifest_seq"`
	TipNote     string `json:"tip_note,omitempty"`
	// restoredHash and manifestHash name the two heads when the sequence numbers
	// agree and the hashes do not, which "restored seq 7 != manifest seq 7" hid.
	restoredHash, manifestHash string
}

// KeyVerify is the restored audit signing key's fingerprint check.
type KeyVerify struct {
	Match       bool   `json:"match"`
	ManifestPub string `json:"manifest_pub_sha256"`
	RestoredPub string `json:"restored_pub_sha256"`
	Note        string `json:"note,omitempty"`
}

// RestoreVerify proves a restored store is ledger-continuity-safe against the
// manifest it was restored from. st is the restored store; auditPub is the PUBLIC
// key of the restored on-box audit signing key (the caller derives it from the
// restored key file); cpVerifier covers the checkpoint key(s). It runs, per tenant
// in the manifest: the chain verification (store Verify), the per-event signature
// check (against the RESTORED key — a wrong key fails here), the checkpoint
// signature check, and a tip comparison against the manifest. It also checks the
// restored key fingerprint against the manifest, so an omitted or substituted key
// is caught two ways (signatures fail AND fingerprint mismatches).
//
// priors are the audit keys the server knows a rotation retired (audit.Signer.PriorKeys):
// they verify what they signed, and a ledger whose last key is one of them is this
// installation's from before the rotation.
//
// This is the gate the runbook's restore step blocks on: a non-OK report means
// the restore is NOT safe (do not resume writes), with Problems listing why.
func RestoreVerify(ctx context.Context, st store.Store, m *Manifest, auditPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, priors ...ed25519.PublicKey) (*RestoreReport, error) {
	return restoreVerify(ctx, BuildOptions{}.auditView(st), func() ([]model.TenantID, error) {
		return enumerateTenants(ctx, st)
	}, m, auditPub, cpVerifier, priors)
}

// RestoreVerifyFromReader applies the same ledger, key, checkpoint, tip and
// extra-tenant checks to an offline SQLite snapshot, without runtime admission.
func RestoreVerifyFromReader(ctx context.Context, reader store.DRReader, m *Manifest, auditPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, priors ...ed25519.PublicKey) (*RestoreReport, error) {
	return restoreVerify(ctx, reader.ViewAudit, func() ([]model.TenantID, error) {
		return enumerateTenantOrgs(ctx, reader.ListOrgs)
	}, m, auditPub, cpVerifier, priors)
}

func restoreVerify(ctx context.Context, view auditViewFunc, enumerate func() ([]model.TenantID, error), m *Manifest, auditPub ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, priors []ed25519.PublicKey) (*RestoreReport, error) {
	if m == nil {
		return nil, fmt.Errorf("dr: RestoreVerify nil manifest")
	}
	rep := &RestoreReport{OK: true, Engine: m.EngineKind, TipMatch: m.TipMatch}

	// Audit key fingerprint continuity: the restored key must be the SAME key the
	// ledger was signed with, or every per-event signature is meaningless.
	rep.Key = verifyAuditKey(m, auditPub, priors)
	if !rep.Key.Match {
		rep.OK = false
		rep.Problems = append(rep.Problems, "audit signing key fingerprint mismatch: "+rep.Key.Note)
	}

	carried, err := m.priorAuditKeys(priors)
	if err != nil {
		return nil, err
	}
	ofKeyService := 0   // the problems of what a key service may have signed
	unknownKey := false // an event that no key at hand verifies
	for _, mt := range m.Tenants {
		t, err := model.ParseTenantID(mt.Tenant)
		if err != nil {
			return nil, fmt.Errorf("dr: manifest tenant %q: %w", mt.Tenant, err)
		}
		tv, err := verifyTenant(ctx, view, t, mt, auditPub, priors, carried, cpVerifier, m.TipMatch)
		if err != nil {
			return nil, err
		}
		rep.Tenants = append(rep.Tenants, tv)
		if !tv.ChainOK {
			rep.OK = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("tenant %s chain: %s", short(mt.Tenant), tv.ChainReason))
		}
		if !tv.EventsOK {
			rep.OK = false
			if tv.EventsReason == audit.ReasonKeyRotationSig {
				ofKeyService++
			} else {
				unknownKey = true
			}
			rep.Problems = append(rep.Problems, fmt.Sprintf("tenant %s per-event signatures: %s", short(mt.Tenant), tv.EventsReason))
		}
		if !tv.CheckpointsOK {
			rep.OK = false
			ofKeyService++
			rep.Problems = append(rep.Problems, fmt.Sprintf("tenant %s checkpoints: %s", short(mt.Tenant), tv.CheckpointReason))
		}
		if m.TipMatch == TipExact && !tv.TipOK {
			rep.OK = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("tenant %s tip: restored seq %d hash %s != manifest seq %d hash %s", short(mt.Tenant), tv.RestoredSeq, short(tv.restoredHash), tv.ManifestSeq, short(tv.manifestHash)))
		}
		// A non-empty manifest chain ENTIRELY absent from the restored store is a lost
		// chain — always a failure, in BOTH tip modes. An empty restored chain passes
		// the chain/event checks vacuously and, in advisory mode, the tip mismatch is
		// not fatal, so without this the loss would go undetected.
		if tv.Missing {
			rep.OK = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("tenant %s chain is MISSING from the restored store (manifest tip seq %d)", short(mt.Tenant), mt.HeadSeq))
		}
	}

	if unknownKey && len(carried) > 0 {
		var retired []string
		for _, k := range carried {
			retired = append(retired, PubFingerprint(k))
		}
		rep.Problems = append(rep.Problems, "part of this ledger is signed with audit keys that a rotation retired (sha256 "+strings.Join(retired, ", ")+
			"), and this server does not know them: give it the sealed audit key with its rotation history, as the server that took the backup has it")
	}

	// Detect tenants present in the restored store but ABSENT from the manifest — a
	// foreign/wrong bundle or a restore into an unclean store.
	//
	// This was `if eerr == nil { … }` and NOTHING ELSE, which made it the one place
	// in this file where a check that could not run left no trace. caught by
	// the external contrast: on Postgres without a BYPASSRLS admin pool the
	// enumeration fails closed, so eerr was non-nil, the block was skipped,
	// and rep.OK — which starts true — stayed true. RestoreVerify then certified a
	// restore whose foreign-bundle check never happened, and OK is what authorizes
	// resuming writes. The comment that stood here said this "can only miss an
	// extra, never produce a false positive"; that is true only if a false positive
	// means falsely REPORTING an extra tenant. At the level of the report it is the
	// dangerous direction: OK=true is exactly the false positive that matters, and
	// it is the same "I could not look" vs "there is nothing there" confusion that
	// Exists to end.
	//
	// So an enumeration that cannot be trusted is a PROBLEM, not a silence. The
	// sentence is a constant keyed on the cause and never interpolates eerr: these
	// strings are joined into the console's failure text (dr_handler.go), so a
	// wrapped store error would carry its DSN there exactly as it once did through
	// the API's error envelope.
	storeTenants, eerr := enumerate()
	switch {
	case errors.Is(eerr, store.ErrEnumerationNotAuthoritative):
		rep.OK = false
		rep.Problems = append(rep.Problems, "cannot rule out a foreign bundle or an unclean restore: this store's tenant enumeration is NOT authoritative (Postgres with no BYPASSRLS admin pool), so the extra-tenant check could not run. Verify with --admin-dsn pointing at a NOSUPERUSER BYPASSRLS role")
	case eerr != nil:
		rep.OK = false
		rep.Problems = append(rep.Problems, "cannot rule out a foreign bundle or an unclean restore: enumerating the restored store's tenants failed, so the extra-tenant check could not run")
	default:
		inManifest := make(map[string]bool, len(m.Tenants))
		for _, mt := range m.Tenants {
			inManifest[mt.Tenant] = true
		}
		for _, t := range storeTenants {
			if !inManifest[t.String()] {
				rep.OK = false
				rep.Problems = append(rep.Problems, fmt.Sprintf("restored store has tenant %s not in the manifest (wrong bundle or unclean restore)", short(t.String())))
			}
		}
	}
	if ofKeyService > 0 && cpVerifier.OffBox().Empty() {
		rep.KeyServiceMissing = ofKeyService == len(rep.Problems)
		rep.Problems = append(rep.Problems, "checkpoints and key rotations that a key service signed (Olivares AI Business, OLIVARES_LEDGER_SIGNER) verify only with its key, and this restore had none")
	}
	return rep, nil
}

func verifyAuditKey(m *Manifest, auditPub ed25519.PublicKey, priors []ed25519.PublicKey) KeyVerify {
	restored := PubFingerprint(auditPub)
	kr, ok := m.auditKey()
	if !ok {
		return KeyVerify{Match: false, RestoredPub: restored, Note: "manifest records no audit-role key"}
	}
	kv := KeyVerify{ManifestPub: kr.PubSHA256, RestoredPub: restored}
	kv.Match = keyMatches(kr.PubSHA256, restored)
	for _, prior := range priors {
		if !kv.Match && keyMatches(kr.PubSHA256, PubFingerprint(prior)) {
			kv.Match = true
			kv.Note = "the ledger is signed with an audit key this server retired in a rotation; what follows is signed with the one in use"
		}
	}
	if !kv.Match {
		kv.Note = "restored audit key is not the key the ledger was signed with"
		if _, carried, _ := m.AuditSigningKey(); !carried {
			kv.Note = "the ledger is signed with a key the operator holds (sha256 " + kr.PubSHA256 +
				"), which the bundle does not carry, and this restore was given another (sha256 " + restored + ")"
		}
	}
	return kv
}

func verifyTenant(ctx context.Context, view auditViewFunc, t model.TenantID, mt TenantTip, auditPub ed25519.PublicKey, priors, carried []ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier, tipMode string) (TenantVerify, error) {
	tv := TenantVerify{Tenant: mt.Tenant, System: mt.System, ManifestSeq: mt.HeadSeq}
	// Custody, not View: a restore must be provable for EVERY tenant in the bundle,
	// including one whose service was withdrawn when the backup was taken.
	err := view(ctx, t, func(log store.AuditLog) error {
		chain, err := log.Verify(ctx, 1)
		if err != nil {
			return err
		}
		tv.ChainOK = chain.OK
		tv.ChainReason = chain.Reason

		events, proven, err := verifyEvents(ctx, log, auditPub, priors, carried, cpVerifier)
		if err != nil {
			return err
		}
		tv.EventsOK = events.OK
		tv.EventsReason = events.Reason
		tv.EventsSigned = events.Signed
		tv.EventsTotal = events.Events

		tv.CheckpointsOK = true
		if cpVerifier != nil && !cpVerifier.Empty() {
			cp, err := audit.VerifyCheckpointsWith(ctx, log, cpVerifier.With(proven...))
			if err != nil {
				return err
			}
			// a restored estate that never sealed a checkpoint (Checkpoints == 0)
			// is NOT a broken restore — the chain verify + per-event signatures already
			// prove the ledger's integrity; a checkpoint is an additional off-box anchor a
			// young estate legitimately lacks. The audit layer (anti-vacuous-truth,
			// 01e72b69) reports CheckpointReport.OK=false / "no-checkpoints" for the empty
			// case; classify that ADVISORY here rather than a hard restore failure. A
			// checkpoint that IS present but fails to verify (tamper/mismatch) still fails.
			if cp.Checkpoints == 0 {
				tv.CheckpointNote = cp.Reason
			} else {
				tv.CheckpointsOK = cp.OK
				tv.CheckpointReason = cp.Reason
			}
		}

		head, has, err := log.Head(ctx)
		if err != nil {
			return err
		}
		var restoredHash string
		if has {
			tv.RestoredSeq = head.Seq
			restoredHash = hex.EncodeToString(head.Hash)
		}
		// The manifest recorded events for this tenant but the restored store has
		// none: the chain was lost (not merely truncated within RPO).
		tv.Missing = !has && mt.HeadSeq > 0
		tv.restoredHash, tv.manifestHash = restoredHash, mt.HeadHash
		tv.TipOK = tv.RestoredSeq == mt.HeadSeq && restoredHash == mt.HeadHash
		if !tv.TipOK {
			if tipMode == TipAdvisory {
				tv.TipNote = tipDelta(tv.RestoredSeq, mt.HeadSeq)
			} else {
				tv.TipNote = "restored tip differs from the backed-up tip (incomplete or wrong-bundle restore)"
			}
		}
		return nil
	})
	if err != nil {
		return TenantVerify{}, err
	}
	return tv, nil
}

// verifyEvents verifies one tenant's per-event signatures with the audit keys that may have made
// them: current, the ones the server knows a rotation retired (priors), and, of those only the
// bundle names (carried), the ones the ledger proves, returned as proven too.
//
// A carried key is proven by the boundary that retired it, signed by the key service. Whoever
// has the bundle's passphrase can write its manifest, and must not gain a key that signs
// events: the audit key, held outside the bundle by an installation that rotates it, is what
// they lack. An on-box signature on the boundary is no proof, as a stolen retired key makes one.
func verifyEvents(ctx context.Context, log store.AuditLog, current ed25519.PublicKey, priors, carried []ed25519.PublicKey, cpVerifier *audit.CheckpointVerifier) (rep audit.EventSigReport, proven []ed25519.PublicKey, err error) {
	fences, err := audit.LocateKeyFences(ctx, log, cpVerifier)
	if err != nil {
		return rep, nil, err
	}
	keys := append(audit.FenceGenerations(priors, fences), audit.FencedKey{Key: current})
	if len(carried) > 0 && cpVerifier != nil {
		fences, err := audit.LocateKeyFences(ctx, log, cpVerifier.OffBox())
		if err != nil {
			return rep, nil, err
		}
		for i, k := range audit.FenceGenerations(carried, fences) {
			if fences[audit.KeyFingerprint(carried[i])] > 0 { // another key's boundary proves nothing of this one
				keys, proven = append(keys, k), append(proven, k.Key)
			}
		}
	}
	rep, err = audit.VerifyEventsFenced(ctx, log, 1, keys)
	needBoundaries := len(keys) > 1 // a retired key was trusted
	if !rep.OK {
		needBoundaries = len(carried) > 0 // one may be missing for want of its boundary
	}
	if err != nil || !needBoundaries || cpVerifier == nil || cpVerifier.Empty() {
		return rep, proven, err
	}
	// A boundary that does not verify holds no key back, and the chain does not cover its
	// signature: damaged, it would give a retired key the rest of the ledger.
	boundaries, err := audit.VerifyKeyRotationMarkersWith(ctx, log, cpVerifier)
	if err == nil && boundaries.Valid < boundaries.Markers {
		rep.OK, rep.Reason, rep.FirstBadSeq = false, boundaries.Reason, boundaries.FirstBadSeq
	}
	return rep, proven, err
}

// priorAuditKeys returns the manifest's PriorAuditKeys that are not in known.
func (m *Manifest) priorAuditKeys(known []ed25519.PublicKey) ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for _, k := range m.PriorAuditKeys {
		raw, err := base64.StdEncoding.DecodeString(k.PublicKey)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("dr: the manifest names a retired audit key (sha256 %s) that is not a base64 Ed25519 public key", k.PubSHA256)
		}
		pub := ed25519.PublicKey(raw)
		if !slices.ContainsFunc(known, func(p ed25519.PublicKey) bool { return p.Equal(pub) }) {
			out = append(out, pub)
		}
	}
	return out, nil
}

// tipDelta describes an advisory-mode tip difference (Postgres online backup): a
// restored tip behind the manifest is the RPO window (events after the snapshot
// were lost); ahead means the live read trailed the snapshot. Neither is a
// failure — the chain self-verification above is the real guarantee.
func tipDelta(restored, manifest int64) string {
	switch {
	case restored < manifest:
		return fmt.Sprintf("restored %d events behind the live tip at backup (within RPO window)", manifest-restored)
	case restored > manifest:
		return fmt.Sprintf("restored %d events ahead of the manifest's live read (advisory tip lagged the snapshot)", restored-manifest)
	default:
		return "tip hash differs at equal sequence (advisory)"
	}
}

func short(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}
