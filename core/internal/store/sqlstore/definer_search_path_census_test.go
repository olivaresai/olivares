// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// EVERY SECURITY DEFINER ROUTINE IN THE TREE PINS ITS SEARCH PATH, WITH pg_temp LAST.
//
// A definer routine runs with its owner's privileges and resolves the relations and types its
// body names through pg_temp first unless its search path names pg_temp. This census reads every
// CREATE FUNCTION / CREATE PROCEDURE statement in the tree's Go sources and .sql files (tests
// excluded) and refuses a SECURITY DEFINER one that pins no search path at all, or whose search
// path does not end in pg_temp. ALTER ... SECURITY DEFINER is refused outright.
//
// The only exceptions are the forms already shipped, which an append-only change cannot edit:
// they are replaced on every database by the lineage edition 3 (lineage_definer_path.go) and the
// control plane's migration 017. Each is named with its exact count, so a new definer in one of
// those files is still refused.
var definerPathFrozen = map[string]int{
	// Lineage editions 1 and 2 (core v8 and the lineage guard tracker v1/v2); edition 3 is
	// hardenLineageObject over them.
	"core/internal/store/sqlstore/lineage.go":           1,
	"core/internal/store/sqlstore/lineage_functions.go": 1,
	// Core v10's User authority lock; edition 3 alters its search path.
	"core/internal/store/sqlstore/userauthority_migration.go": 1,
	// Shipped control-plane migrations, replaced by 017 up; 017 down restores exactly them.
	"cloud/control-plane/migrations/009_cloud_control_rls.up.sql":                   2,
	"cloud/control-plane/migrations/010_billing_event_idempotency_function.up.sql":  1,
	"cloud/control-plane/migrations/012_billing_events_delivery_claim.up.sql":       2,
	"cloud/control-plane/migrations/012_billing_events_delivery_claim.down.sql":     1,
	"cloud/control-plane/migrations/015_contract_billing_customer_namespace.up.sql": 1,
	"cloud/control-plane/migrations/017_definer_search_path.down.sql":               5,
}

var (
	routineHeader   = regexp.MustCompile(`(?is)\bCREATE\s+(?:OR\s+REPLACE\s+)?(?:FUNCTION|PROCEDURE)\b(.*?)\bAS\s+\$`)
	definerClause   = regexp.MustCompile(`(?i)\bSECURITY\s+DEFINER\b`)
	searchPathSet   = regexp.MustCompile(`(?i)\bSET\s+search_path\s*(?:=|\bTO\b)\s*([^\n"$]*?)\s*(?:\bAS\b|\n|$)`)
	alterDefiner    = regexp.MustCompile(`(?is)\bALTER\s+(?:FUNCTION|PROCEDURE|ROUTINE)\b[^;]*?\bSECURITY\s+DEFINER\b`)
	pgTempLastInSet = regexp.MustCompile(`(?i),\s*pg_temp\s*$`)
)

// definerPathViolations returns, for one file's text, the definer statements that pin no search
// path or do not end it in pg_temp, and how many pin pg_catalog alone (the frozen form).
func definerPathViolations(text string) (unpinned, open []string) {
	for _, m := range routineHeader.FindAllStringSubmatch(text, -1) {
		header := m[1]
		if !definerClause.MatchString(header) {
			continue
		}
		set := searchPathSet.FindStringSubmatch(header)
		label := strings.Join(strings.Fields(header), " ")
		if len(label) > 120 {
			label = label[:120]
		}
		switch {
		case set == nil:
			unpinned = append(unpinned, label)
		case !pgTempLastInSet.MatchString(set[1]):
			open = append(open, label)
		}
	}
	for _, m := range alterDefiner.FindAllString(text, -1) {
		unpinned = append(unpinned, "ALTER to SECURITY DEFINER: "+strings.Join(strings.Fields(m), " "))
	}
	return unpinned, open
}

func TestEverySecurityDefinerPinsItsSearchPathWithPgTempLast(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "core", "internal", "store", "sqlstore")); err != nil {
		t.Fatalf("repository root not found from the package: %v", err)
	}
	found := map[string]int{}
	var problems []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "design", "dist", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if (!strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, ".sql")) || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		unpinned, open := definerPathViolations(string(raw))
		for _, u := range unpinned {
			problems = append(problems, rel+": SECURITY DEFINER without a pinned search_path: "+u)
		}
		if len(open) > 0 {
			found[rel] = len(open)
			if want, frozen := definerPathFrozen[rel]; !frozen || want != len(open) {
				for _, o := range open {
					problems = append(problems, rel+": SECURITY DEFINER whose search_path does not end in pg_temp: "+o)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The Community export withholds the control plane (and the edition manifest, which marks
	// the export as other tests read it): a frozen file the exported tree does not carry is not
	// there to count. In the development tree a missing frozen file is still a change.
	_, manifestErr := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv"))
	exported := os.IsNotExist(manifestErr)
	for rel, want := range definerPathFrozen {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); exported && os.IsNotExist(err) {
			continue
		}
		if found[rel] != want {
			problems = append(problems, rel+": frozen definer count changed; a shipped form left or was added")
		}
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("%d definer search path problems:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

func TestDefinerPathCensusCatches(t *testing.T) {
	for _, tc := range []struct {
		name          string
		text          string
		unpinned, bad int
	}{
		{"no search path", "CREATE FUNCTION f() RETURNS void LANGUAGE sql SECURITY DEFINER AS $$ SELECT 1 $$", 1, 0},
		{"pg_catalog only", "CREATE FUNCTION f() RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog AS $$ SELECT 1 $$", 0, 1},
		{"pg_temp first", "CREATE OR REPLACE FUNCTION f()\nRETURNS void\nSECURITY DEFINER\nSET search_path = pg_temp, pg_catalog\nAS $f$ SELECT 1 $f$", 0, 1},
		{"pg_temp last", "CREATE FUNCTION f() RETURNS void SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$ SELECT 1 $$", 0, 0},
		{"Go concatenation", `"CREATE FUNCTION public." + name + "() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $lineage$"`, 0, 1},
		{"invoker", "CREATE FUNCTION f() RETURNS void SECURITY INVOKER SET search_path = pg_catalog AS $$ SELECT 1 $$", 0, 0},
		{"altered to definer", "ALTER FUNCTION f() SECURITY DEFINER;", 1, 0},
	} {
		unpinned, open := definerPathViolations(tc.text)
		if len(unpinned) != tc.unpinned || len(open) != tc.bad {
			t.Errorf("%s: unpinned %d open %d, want %d %d", tc.name, len(unpinned), len(open), tc.unpinned, tc.bad)
		}
	}
}
