// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A profile whose home this server made is named at the next start. The naming ran while the
// server was still starting, before it knew the folder of those homes, so it read the
// profile's own home as the server's data, refused it, and warned of it at every start.
func TestAProfileInAHomeThisServerMadeIsNamedAtTheNextStart(t *testing.T) {
	d := newDepartmentEngine(t)
	ref := d.keyProfile("Team key")
	name := func(st store.Store) string {
		t.Helper()
		var name string
		if err := st.View(t.Context(), d.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext("sessions.provider_profile")
			if err != nil {
				return err
			}
			rows, _, err := repo.List(t.Context(), model.Query{Filters: []model.Filter{{Column: "profile_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
			if err == nil && len(rows) == 1 {
				name = rows[0].String("account_name")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return name
	}
	if got := name(d.s.eng.store); got != "" {
		t.Fatalf("a new profile is already named %q: this test needs one that is not", got)
	}
	dir := d.s.eng.dataDir
	if err := d.s.eng.Close(); err != nil {
		t.Fatal(err)
	}
	var logs lockedBuffer
	eng, err := boot(t.Context(), bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: slog.New(slog.NewTextHandler(&logs, nil)), ApplyModuleProfile: true, ServeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	for end := time.Now().Add(testHangBound); name(eng.store) == "" && time.Now().Before(end); {
		if strings.Contains(logs.String(), "could not be named") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if name(eng.store) == "" || strings.Contains(logs.String(), "could not be named") {
		t.Fatalf("the profile is not named after the start; the log says:\n%s", linesWith(logs.String(), "named"))
	}
}

// linesWith is the lines of log that hold part.
func linesWith(log, part string) string {
	var out []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, part) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
