// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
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
				Status string `json:"status"`
			}
			if jerr := json.Unmarshal(out.Bytes(), &report); jerr != nil {
				t.Fatalf("verify = %v (exit %d), printed no report: %v\n%s", err, code, jerr, out.String())
			}
			if report.Status != tc.status || code != tc.exit {
				t.Fatalf("verify = status %q exit %d (%v), want status %q exit %d", report.Status, code, err, tc.status, tc.exit)
			}
		})
	}
}
