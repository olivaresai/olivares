// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// `audit verify` says when the record was last attested, as the Audit page does
// («attested through entry N by the checkpoint of T»): latest_attested_at is the
// canonical time of the newest valid checkpoint, and null while none exists.
func TestAuditVerifySaysWhenTheRecordWasLastAttested(t *testing.T) {
	for _, checkpoint := range []bool{true, false} {
		name := "unattested"
		if checkpoint {
			name = "attested"
		}
		t.Run(name, func(t *testing.T) {
			before := time.Now().Add(-time.Minute)
			f := newRecoveryCLIFixture(t, checkpoint, false)
			cmd := newAuditCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			args := []string{"verify", "--tenant", f.tenant.String(), "--data-dir", f.dataDir}
			if checkpoint {
				args = append(args, "--pubkey", f.pubSpec)
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("verify: %v\n%s", err, out.String())
			}
			var report map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatalf("report: %v\n%s", err, out.String())
			}
			raw, ok := report["latest_attested_at"]
			if !ok {
				t.Fatalf("report has no latest_attested_at:\n%s", out.String())
			}
			var at *string
			if err := json.Unmarshal(raw, &at); err != nil {
				t.Fatalf("latest_attested_at = %s, want a string or null: %v", raw, err)
			}
			if !checkpoint {
				if at != nil {
					t.Fatalf("latest_attested_at = %q with no checkpoint, want null", *at)
				}
				return
			}
			if at == nil {
				t.Fatalf("latest_attested_at = null over an attested record:\n%s", out.String())
			}
			ts, err := model.ParseTimestamp(*at)
			if err != nil || ts.Time().Before(before) || ts.Time().After(time.Now().Add(time.Minute)) {
				t.Fatalf("latest_attested_at = %q (%v), want the checkpoint's time, just now", *at, err)
			}
		})
	}
}
