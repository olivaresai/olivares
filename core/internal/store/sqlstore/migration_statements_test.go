// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// writeMigrationStatementsEnv, when set to a path prefix, makes the test below write the current fingerprints to
// <prefix>.<engine>.json instead of comparing them. It is how a baseline is made, at the commit it describes.
const writeMigrationStatementsEnv = "OLIVARES_WRITE_MIGRATION_STATEMENTS"

func renderedCoreMigrations(t *testing.T, engine store.Engine) map[string]string {
	t.Helper()
	got, err := RenderedMigrationPlan(engine)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// An applied migration is never edited (AGENTS.md: «Migrations are append-only»). This holds it on what a database
// applies, per dialect: every version in the baseline must still render to the same statements. A version that is
// not in the baseline is new and allowed; one that is in it and has changed or gone is red, whatever Go moved.
func TestAppliedCoreMigrationStatementsNeverChange(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			got := renderedCoreMigrations(t, engine)
			if prefix := os.Getenv(writeMigrationStatementsEnv); prefix != "" {
				data, err := json.MarshalIndent(got, "", " ")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(prefix+"."+string(engine)+".json", append(data, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			path := "testdata/migration-statements." + string(engine) + ".json"
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("the baseline of applied core migrations is missing: %v", err)
			}
			var want map[string]string
			if err := json.Unmarshal(data, &want); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if len(want) == 0 {
				t.Fatalf("%s holds no migration", path)
			}
			keys := make([]string, 0, len(want))
			for key := range want {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			var bad []string
			for _, key := range keys {
				switch have, ok := got[key]; {
				case !ok:
					bad = append(bad, key+" disappeared")
				case have != want[key]:
					bad = append(bad, key+" changed")
				}
			}
			if len(bad) > 0 {
				t.Fatalf("applied core migration(s) edited on %s: %s: add a new version instead", engine, strings.Join(bad, ", "))
			}
		})
	}
}
