// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// RECOVER-NO-FP: `license connect recover` told the operator to check that the approval page shows
// the same fingerprint and printed none: its report carried the current key's fingerprint only, and
// a recover is signed by the proposed key (after a lost data directory there is no current key).
// Every approval request now carries, in the JSON and in the sentence, the fingerprint of the key
// that made it: the one the service answers as pop_fingerprint and its approval page shows.
func TestTheApprovalRequestNamesTheFingerprintThePortalShows(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	check := func(what string, code int, rep map[string]any) string {
		t.Helper()
		if code != exitcode.OK || rep["status"] != "approval_pending" {
			t.Fatalf("%s = %d %v", what, code, rep)
		}
		req, _ := rep["request"].(map[string]any)
		got, _ := req["fingerprint"].(string)
		want := answeredFingerprint(stub, requestIDOf(t, rep))
		if want == "" || got != want {
			t.Fatalf("%s: request.fingerprint = %q, the service answered %q", what, got, want)
		}
		if hint := c.outputs[len(c.outputs)-1]; !strings.Contains(hint, "check that it shows the fingerprint "+want+", approve it") {
			t.Fatalf("%s: the sentence does not name %s:\n%s", what, want, hint)
		}
		return requestIDOf(t, rep)
	}

	code, rep := c.start()
	stub.approve(check("start", code, rep))
	code, rep = c.start()
	if code != exitcode.OK || rep["status"] != "bound" {
		t.Fatalf("completion = %d %v", code, rep)
	}
	dep := rep["deployment_id"].(string)

	if err := os.Remove(filepath.Join(c.dir, connectDirName, connectIdentityFileName)); err != nil {
		t.Fatal(err)
	}
	code, rep = c.run("recover", "--deployment", dep, "--evidence", c.purchaseEvidence())
	check("recover", code, rep)
	// Asked again before the approval, it still names it.
	code, rep = c.run("recover", "--deployment", dep)
	check("recover, repeated", code, rep)
	if code, rep := c.run("status"); code != exitcode.OK {
		t.Fatalf("status = %d %v", code, rep)
	} else if req, _ := rep["request"].(map[string]any); req["fingerprint"] == nil {
		t.Fatalf("status does not show the pending request's fingerprint: %v", rep)
	}
	c.assertNoSecretsLeaked()
}

// answeredFingerprint is the pop_fingerprint the service answered for a request: what its approval
// page shows.
func answeredFingerprint(stub *connectStub, requestID string) string {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for _, st := range stub.stored {
		var b map[string]any
		if json.Unmarshal(st.body, &b) == nil && b["request_id"] == requestID {
			if fp, _ := b["pop_fingerprint"].(string); fp != "" {
				return fp
			}
		}
	}
	return ""
}
