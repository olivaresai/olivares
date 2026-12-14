// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
)

// A verifier that finds corruption exits non-zero in every mode: a script that runs
// `olivares audit verify && echo intact` must never print "intact" over a report that
// says "corrupt". --strict only adds checks: a ledger nobody has attested yet exits 8.
func TestAuditVerifyExitsNonZeroOnCorruptionInEveryMode(t *testing.T) {
	for _, tc := range []struct {
		checkpoint, tampered, strict bool
		status                       string
		exit                         int
	}{
		{checkpoint: true, status: "ok", exit: exitcode.OK},
		{status: "unattested", exit: exitcode.OK},
		{strict: true, status: "unattested", exit: exitcode.Indeterminate},
		{tampered: true, status: "corrupt", exit: exitcode.Err},
		{tampered: true, strict: true, status: "corrupt", exit: exitcode.Err},
		{checkpoint: true, tampered: true, status: "corrupt", exit: exitcode.Err},
	} {
		name := fmt.Sprintf("checkpoint=%v/tampered=%v/strict=%v", tc.checkpoint, tc.tampered, tc.strict)
		t.Run(name, func(t *testing.T) {
			f := newRecoveryCLIFixture(t, tc.checkpoint, tc.tampered)
			cmd := newAuditCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			args := []string{"verify", "--tenant", f.tenant.String(), "--data-dir", f.dataDir}
			if tc.checkpoint {
				// The fixture signs its checkpoint off box: pin that key, as an
				// attacker-resistant verification does.
				args = append(args, "--pubkey", f.pubSpec)
			}
			if tc.strict {
				args = append(args, "--strict")
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			code := exitcode.OK
			if err != nil {
				code = exitcode.From(err)
			}
			var report struct {
				Status      string `json:"status"`
				Checkpoints struct {
					LatestAttestedSeq int64           `json:"LatestAttestedSeq"`
					LatestAttestedAt  json.RawMessage `json:"LatestAttestedAt"`
				} `json:"checkpoints"`
			}
			if jerr := json.Unmarshal(out.Bytes(), &report); jerr != nil {
				t.Fatalf("verify = %v (exit %d), printed no report: %v\n%s", err, code, jerr, out.String())
			}
			if report.Status != tc.status || code != tc.exit {
				t.Fatalf("verify = status %q exit %d (%v), want status %q exit %d", report.Status, code, err, tc.status, tc.exit)
			}
			if tc.checkpoint && !tc.tampered {
				var ts string
				if err := json.Unmarshal(report.Checkpoints.LatestAttestedAt, &ts); err != nil || ts == "" {
					t.Fatalf("checkpoints.LatestAttestedAt = %s, want RFC3339 timestamp string", string(report.Checkpoints.LatestAttestedAt))
				}
				if _, err := model.ParseTimestamp(ts); err != nil {
					t.Fatalf("checkpoints.LatestAttestedAt = %q: %v", ts, err)
				}
			} else if !tc.checkpoint && len(report.Checkpoints.LatestAttestedAt) > 0 {
				t.Fatalf("unattested checkpoints.LatestAttestedAt = %s, want omitted", string(report.Checkpoints.LatestAttestedAt))
			}
		})
	}
}

// TestAuditRecoveryReportMatchesV100Serialization verifies that auditRecoveryReport
// preserves its 1.0.0 JSON layout (model.Timestamp has no global MarshalText), while
// formatAuditVerifyCheckpoints formats LatestAttestedAt locally for audit verify.
func TestAuditRecoveryReportMatchesV100Serialization(t *testing.T) {
	ts := model.NewTimestamp(time.Date(2026, 12, 9, 1, 2, 3, 456789000, time.UTC))
	cr := audit.CheckpointReport{
		Checkpoints:       1,
		OK:                true,
		LatestAttestedSeq: 5,
		LatestAttestedAt:  ts,
	}
	rep := auditRecoveryReport{
		OK:          true,
		Status:      "ok",
		Checkpoints: cr,
		Proof:       &auditRecoveryProof{OK: true, Checkpoints: cr},
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), `"LatestAttestedAt":{}`) != 2 {
		t.Fatalf("auditRecoveryReport changed checkpoint timestamp serialization: %s", string(raw))
	}

	formatted, err := json.Marshal(formatAuditVerifyCheckpoints(cr))
	if err != nil {
		t.Fatal(err)
	}
	wantTS := `"LatestAttestedAt":"` + ts.String() + `"`
	if !strings.Contains(string(formatted), wantTS) {
		t.Fatalf("formatAuditVerifyCheckpoints = %s, want %s", string(formatted), wantTS)
	}
	zeroFormatted, err := json.Marshal(formatAuditVerifyCheckpoints(audit.CheckpointReport{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroFormatted), "LatestAttestedAt") {
		t.Fatalf("zero formatAuditVerifyCheckpoints = %s, want LatestAttestedAt omitted", string(zeroFormatted))
	}
}
