// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A ledger with an entry edited in the middle AND its newest entries cut, with no write since:
// the recorded head stands above the last row. An append continues from the recorded head, so
// the recovery marker lands right after it, and the quarantine must reach it. `audit recover`
// seals the whole corrupt range, the missing entries included, and `audit verify` then answers
// `recovered` from the marker on. Its report also says when the record was last attested, as
// `audit verify` does.
func TestAuditRecoverSealsAMidLedgerBreakWhoseTailWasCut(t *testing.T) {
	f := newRecoveryCLIFixture(t, true, false)
	ctx := context.Background()

	// Five more entries after the fixture's tail, so the edit below is mid-ledger.
	prepareCompositionTestBoot(t)
	eng, err := auditBoot(auditCommandForTest(ctx), f.dataDir, "sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := eng.store.Mutate(ctx, f.tenant, func(sc store.Scope) error {
			_, aerr := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: "user:later", ActorKind: model.ActorUser, Action: "agent.update", TargetKind: "core.agent",
			})
			return aerr
		}); err != nil {
			t.Fatal(err)
		}
	}
	var recorded store.HeadRef
	if err := eng.store.View(ctx, f.tenant, func(sc store.Scope) error {
		var ok bool
		recorded, ok, err = sc.Audit().Head(ctx)
		if err == nil && !ok {
			t.Fatal("no head")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = eng.Close()

	breakAt := f.breakAt // the fixture's tail entry, now followed by five more
	raw := openRecoveryAttackDB(t, f)
	if _, err := raw.Exec("DROP TRIGGER IF EXISTS audit_events_no_update"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE audit_events SET action = 'tampered' WHERE tenant_id = ? AND seq = ?", f.tenant.String(), breakAt); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DROP TRIGGER IF EXISTS audit_events_no_delete"); err != nil {
		t.Fatal(err)
	}
	// Cut the two newest entries; audit_heads still records the old tip.
	if _, err := raw.Exec("DELETE FROM audit_events WHERE tenant_id = ? AND seq > ?", f.tenant.String(), recorded.Seq-2); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	out, err := runRecoveryCLI(t, f, approvedRecoveryDeps(f, true),
		"--dry-run=false", "--reason", "mid-ledger edit and a cut tail", "--requested-by", "svc:test")
	if err != nil {
		t.Fatalf("recover over a mid-ledger break and a cut tail: %v\n%s", err, out)
	}
	report := decodeRecoveryCommandReport(t, out)
	if report.Status != "recovered" || report.Evidence == nil {
		t.Fatalf("recover = status %q, want recovered\n%s", report.Status, out)
	}
	if report.Evidence.QuarantinedFrom != breakAt || report.Evidence.QuarantinedTo != recorded.Seq {
		t.Fatalf("quarantine = [%d..%d], want [%d..%d] (the cut entries included)",
			report.Evidence.QuarantinedFrom, report.Evidence.QuarantinedTo, breakAt, recorded.Seq)
	}
	if report.RecoverSeq != recorded.Seq+1 {
		t.Fatalf("marker at %d, want %d (right after the recorded head)", report.RecoverSeq, recorded.Seq+1)
	}

	// The readable time, in the report and in its proof; the old field keeps its form.
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out[strings.IndexByte(out, '{'):]), &top); err != nil {
		t.Fatal(err)
	}
	for _, where := range []map[string]json.RawMessage{top, func() map[string]json.RawMessage {
		var proof map[string]json.RawMessage
		if err := json.Unmarshal(top["proof"], &proof); err != nil {
			t.Fatal(err)
		}
		return proof
	}()} {
		var at string
		if err := json.Unmarshal(where["latest_attested_at"], &at); err != nil || at == "" {
			t.Fatalf("latest_attested_at = %s (%v), want the attesting checkpoint's time", where["latest_attested_at"], err)
		}
		if _, err := model.ParseTimestamp(at); err != nil {
			t.Fatalf("latest_attested_at = %q is not a canonical time: %v", at, err)
		}
		var cps struct{ LatestAttestedAt json.RawMessage }
		if err := json.Unmarshal(where["checkpoints"], &cps); err != nil || string(cps.LatestAttestedAt) != "{}" {
			t.Fatalf("checkpoints.LatestAttestedAt = %s, want its old form kept", cps.LatestAttestedAt)
		}
	}

	verifyOut, verr := runAuditVerifyForRecovery(t, f, false)
	if verr != nil || !strings.Contains(verifyOut, `"status": "recovered"`) {
		t.Fatalf("verify after the recovery = %v\n%s", verr, verifyOut)
	}
}
