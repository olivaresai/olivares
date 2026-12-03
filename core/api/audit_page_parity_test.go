// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// ⛔ WHY IT EXISTS. The console asks for the LEDGER maximum with `AUDIT_PAGE_MAX`
// (`web/src/lib/api/endpoints.ts`), and that number is NOT the generic store's even though today they
// coincide: `auditListInto` (handlers_audit.go) **falls back to 100** if asked for more than its
// cap, while `sqlstore/generic.go` CLAMPS to its own. Sharing a constant would mean that raising the generic
// cap —a legitimate change in its family— would turn this call into the minimum exactly when it
// asks for the maximum.
//
// ⛔ THE DIRECTION MATTERS: it lives on the Go side and READS the console file, because the number belongs
// to the engine. It is the same contract as `sqlstore/evidence_page_parity_test.go` and
// `sqlstore/core_list_page_parity_test.go`; this one covers the third family, which did not have it.
//
// ⛔ COULD NOT CHECK != THEY MATCH. If either half is missing, this FAILS instead of
// passing silently: a cross-check that cannot read its other side has verified nothing.
func TestAuditPageMaxMatchesHandlerBound(t *testing.T) {
	const rutaWeb = "../../web/src/lib/api/endpoints.ts"
	const rutaGo = "handlers_audit.go"

	web, err := os.ReadFile(rutaWeb)
	if err != nil {
		t.Fatalf("COULD NOT CHECK: cannot read %s: %v", rutaWeb, err)
	}
	mw := regexp.MustCompile(`(?m)^export const AUDIT_PAGE_MAX\s*=\s*(\d+)`).FindSubmatch(web)
	if mw == nil {
		t.Fatalf("COULD NOT CHECK: cannot find `export const AUDIT_PAGE_MAX = <n>` in %s; "+
			"if the constant was renamed, this contract has to be repointed, not deleted", rutaWeb)
	}
	consola, err := strconv.Atoi(string(mw[1]))
	if err != nil {
		t.Fatalf("COULD NOT CHECK: AUDIT_PAGE_MAX is not an integer: %q", mw[1])
	}

	// The handler's cap is a literal in its guard; it is read from there and not from a constant
	// because there is none. If the guard changes shape, this FAILS and has to be repointed.
	src, err := os.ReadFile(rutaGo)
	if err != nil {
		t.Fatalf("COULD NOT CHECK: cannot read %s: %v", rutaGo, err)
	}
	mg := regexp.MustCompile(`limit\s*<=\s*0\s*\|\|\s*limit\s*>\s*(\d+)`).FindSubmatch(src)
	if mg == nil {
		t.Fatalf("COULD NOT CHECK: cannot find the guard `limit <= 0 || limit > <n>` in %s; "+
			"if the handler changed shape, this contract has to be repointed", rutaGo)
	}
	motor, err := strconv.Atoi(string(mg[1]))
	if err != nil {
		t.Fatalf("COULD NOT CHECK: the handler's cap is not an integer: %q", mg[1])
	}

	if consola != motor {
		t.Fatalf("the console asks for %d and the ledger accepts at most %d.\n"+
			"  And here exceeding it is NOT clamped: `auditListInto` goes back to 100 when the value exceeds its\n"+
			"  cap, so a console that asks for too much gets the MINIMUM exactly when it thinks it asks for\n"+
			"  the maximum — the quietest failure of the two possible.\n"+
			"  Change BOTH: %s and the guard in %s.", consola, motor, rutaWeb, rutaGo)
	}
}
