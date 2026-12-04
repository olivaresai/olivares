// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// ⛔ WHY IT EXISTS, and it is a defect of MINE caught by the `the model` contrast of 2026-08-26.
//
// The console asks for the store's maximum with `EVIDENCE_PAGE`
// (`web/src/features/console/evidence-page.ts`, re-exported by `web/src/features/models/api.ts`), and I wrote a TypeScript case that said «ties the
// constant to the store's REAL maximum» by comparing it with... ANOTHER TYPESCRIPT LITERAL. The
// comment claimed a Go<->TS link that the code did not create: mutating `maxLimit` here from 1000 to
// 999 left that battery **4/4 green, rc 0 and without a message**. A comment is not a
// contract; the contract is this reading.
//
// ⛔ THE DIRECTION MATTERS. This test lives on the Go side and READS the console file, not the
//
//	other way round, because the number belongs to the store: if the maximum changes here, it is the console that is left
//	asking for a ceiling that no longer exists. Parity is asserted where the value is born.
//
// ⛔ COULD NOT CHECK != THEY MATCH. If the console file is not there or the literal is not found,
//
//	this FAILS instead of passing silently: a cross-check that cannot read its other half has
//	verified nothing, and a green for not having looked is the failure this house has been hunting for months.
//	Same class as the parities of `cmd/olivares/openapi_beta_coverage_test.go`.
func TestEvidencePageMatchesStoreMaxLimit(t *testing.T) {
	const ruta = "../../../../web/src/features/console/evidence-page.ts"

	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("COULD NOT CHECK: cannot read %s: %v", ruta, err)
	}

	re := regexp.MustCompile(`(?m)^export const EVIDENCE_PAGE\s*=\s*(\d+)`)
	m := re.FindSubmatch(datos)
	if m == nil {
		t.Fatalf("COULD NOT CHECK: cannot find `export const EVIDENCE_PAGE = <n>` in %s; "+
			"if the constant was renamed, this contract has to be repointed, not deleted", ruta)
	}

	consola, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatalf("COULD NOT CHECK: EVIDENCE_PAGE is not an integer: %q", m[1])
	}

	if consola != maxLimit {
		t.Fatalf("the console asks for %d and the store serves at most %d.\n"+
			"  The console sends `limit=EVIDENCE_PAGE` to ask for the MAXIMUM PAGE ALLOWED — not the\n"+
			"  full list: above the maximum the store still clips and that is declared with\n"+
			"  `has_more`, not with this number. If the two\n"+
			"  numbers diverge, it either asks for less (list silently clipped) or more (the store\n"+
			"  clips it anyway and nobody says so).\n"+
			"  Change BOTH: %s and sqlstore/generic.go:maxLimit.", consola, maxLimit, ruta)
	}
}
