// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// hookpepevidence.go shares evidence handling between the Codex and Grok hook PEPs.
// Extracting it from codexhookpep.go preserved the three hash domains, the separation
// of operations from effects, and ledger error handling.
//
// Sharing rather than copying preserves three corrections: key by external session
// ID rather than resolved SID; use the payload digest when no call ID exists; and
// encode what an entry IS in its role, never what its verdict WAS. Separate copies
// could drift when one changes. hookGovernanceProfile supplies each engine's identity.
//
// Claude's `hookEvidenceBinding` in `modules/sessions/hookpep/claudehookpep.go` uses
// a different idempotency contract. Its per-decision nonce
// (`hookpep.MetaDecisionAttemptID`) is shared by a decision and its compensation to
// deduplicate an internal double-write after an ambiguous commit. Codex keys the call
// by alias, event, discriminator and role, independently of its outcome, to deduplicate
// a hook redelivered by the agent. Unifying them would change the ledger contract;
// this core is shared by Codex/Grok while Claude keeps its own implementation.
//
// Hash domains and ActionRoot remain in each engine's profile. Sharing them would
// make different engines' decisions indistinguishable in the ledger, which
// TestLedgerActionIsCodexNotClaude prevents.

// hookFact is the NEUTRAL view of a governed call and its response. It exists because each engine
// has its own session package with its own types, and the evidence core cannot
// depend on either without dragging in the other.
//
// Fields an engine does not have are left empty, and that is correct: the hash is length-
// prefixed, so an absent field cannot be confused with another shifted one.
type engineFact struct {
	Event string
	Tool  string
	// Discriminator tells two calls of the SAME event in the SAME session apart, and goes ONLY in the
	// operation key. It is the engine's call id when there is one, and the payload digest
	// when there is not — lifecycle events carry no id, and a poorer fallback would collapse
	// all the starts of a session into a single key.
	Discriminator string
	// CallID is the RAW call id, without the fallback, and goes only in the REQUEST hash.
	//
	// ⛔ They are two fields and not one on purpose. The original uses the value WITH fallback for the
	//    operation key and the value WITHOUT fallback to describe the request, and confusing them
	//    changes the digests of all lifecycle events —the ones that carry no id— without
	//    any shape test noticing: they would still be valid hashes, just different ones. A
	//    record whose digests change value without changing meaning breaks backward
	//    rebind detection.
	CallID string
	// ExternalSessionID is the engine's id, NOT the resolved sid. It is so on purpose: identity merges
	// are explicit and audited, and after one the same alias resolves to the WINNER;
	// keying on the sid would give one fact two ids across a merge.
	ExternalSessionID string
	ResourceKind      string
	ResourceRef       string
	Mode              string
	Model             string
	PermissionMode    string
	PayloadDigest     string
	Verdict           string
	Reason            string
	PolicyVersion     string
}

// engineEvidenceBinding derives the {OperationID, EffectDigest} pair.
//
// OperationID identifies WHICH governed act this is; EffectDigest describes WHAT was done about
// it. The store demands it: the same operation with another effect is an `ErrEvidenceRebind` and
// not a second silent entry. That is why the OperationID carries NO part of the outcome.
//
// The EffectDigest deliberately does NOT carry the resolved sid: that is our internal name for the
// session and it MOVES when two identities merge; a digest that moved with it would make
// the retry of a legitimate ALLOW after a merge read as a rebind, and the rule
// «an allow without a receipt is downgraded» would manufacture a DENY out of an accounting event.
func engineEvidenceBinding(p hookGovernanceProfile, tenant model.TenantID, f engineFact, actor actorRef, role string) sdk.EvidenceBinding {
	alias := p.Provider + ":" + f.ExternalSessionID
	op := engineHash(p.OperationDomain, tenant.String(), alias, f.Event, f.Discriminator, role)

	request := engineHash(p.DecisionDomain,
		f.Event, f.Tool, f.CallID, f.ResourceKind, f.ResourceRef, f.Mode,
		f.Model, f.PermissionMode, f.PayloadDigest)
	effect := engineHash(p.EffectDomain, tenant.String(), p.Surface, role,
		request, f.Verdict, f.Reason, actor.name, actor.kind, f.PolicyVersion)

	return sdk.EvidenceBinding{
		OperationID:  sdk.OperationID(op),
		EffectDigest: sdk.EffectDigest(effect),
	}
}

// engineLedgerAction is the record's verb: «<root>.<verdict>». The root goes per engine so that
// two engines never write the same action. An empty verdict is treated as DENY: not knowing
// what was decided cannot be recorded as a permit.
func engineLedgerAction(p hookGovernanceProfile, verdict, denyName string) string {
	if verdict == "" {
		verdict = denyName
	}
	return p.ActionRoot + "." + verdict
}

// engineHash puts the length first so that ("ab","c") and ("a","bc") cannot produce the same
// digest.
func engineHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// engineClassifyStoreFault maps a transaction error onto the evidence-fault taxonomy.
// An UNRECOGNIZED error is not «no fault»: it is classified as a write fault, so that the
// receipt rejects instead of assuming the record is fine.
func engineClassifyStoreFault(err error) sdk.EvidenceFault {
	switch {
	case err == nil:
		return sdk.EvidenceFaultNone
	case errors.Is(err, store.ErrAuditSpoolFull):
		return sdk.EvidenceFaultSpoolFull
	case errors.Is(err, store.ErrNotLeader):
		return sdk.EvidenceFaultLedgerUnavailable
	default:
		return sdk.EvidenceFaultWriteError
	}
}
