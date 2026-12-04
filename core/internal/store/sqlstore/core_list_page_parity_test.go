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

// ⛔ WHY IT EXISTS, and it is THE SAME defect that the 2026-08-26 contrast already caught on
// `EVIDENCE_PAGE` — repeated under another name.
//
// The console asks for the store's maximum with `LIST_CEILING` (`web/src/lib/api/endpoints.ts`),
// and a TypeScript test had a comment that said «ties the number to the reason it is
// this one and no other»... by comparing it with ANOTHER TYPESCRIPT LITERAL (`expect(LIST_CEILING)
// .toBe(1000)`). That ties nothing: mutating `maxLimit` here from 1000 to 500 left that battery
// entirely green. A review on 2026-08-27 found it, and the
// file next door —`evidence_page_parity_test.go`— already carried the lesson. A
// comment is not a contract; the contract is this reading.
//
// ⛔ THE DIRECTION MATTERS. It lives on the Go side and READS the console file, not the other way round,
// because the number belongs to the store: if the maximum changes here, it is the console that is left asking for
// a ceiling that no longer exists.
//
// ⛔ COULD NOT CHECK != THEY MATCH. If the file is not there or the literal does not appear, this FAILS instead
// of passing silently: a cross-check that cannot read its other half has verified nothing.
func TestCoreListPageMaxMatchesStoreMaxLimit(t *testing.T) {
	const ruta = "../../../../web/src/lib/api/endpoints.ts"

	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("COULD NOT CHECK: cannot read %s: %v", ruta, err)
	}

	re := regexp.MustCompile(`(?m)^export const LIST_CEILING\s*=\s*(\d+)`)
	m := re.FindSubmatch(datos)
	if m == nil {
		t.Fatalf("COULD NOT CHECK: cannot find `export const LIST_CEILING = <n>` in %s; "+
			"if the constant was renamed, this contract has to be repointed, not deleted", ruta)
	}

	consola, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatalf("COULD NOT CHECK: LIST_CEILING is not an integer: %q", m[1])
	}

	if consola != maxLimit {
		t.Fatalf("the console asks for %d and the store serves at most %d.\n"+
			"  `LIST_CEILING` is the ceiling that the console sends in `?limit` to the lists of the\n"+
			"  CORE (`/v1/users`, `/v1/agents`), which reach this generic repository. If the two\n"+
			"  numbers diverge, it either asks for less —a shorter list than the engine would give— or\n"+
			"  more, and then %s:maxLimit silently clamps it and the ceiling written in the console\n"+
			"  stops being the one that applies.\n"+
			"  Change BOTH: %s and sqlstore/generic.go:maxLimit.", consola, maxLimit, "generic.go", ruta)
	}
}
