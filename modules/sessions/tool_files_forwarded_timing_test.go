// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix && masktiming

package sessions

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// The time the one-time mask takes on a large home: a tool history of 2 GiB of JSON lines and a
// SQLite store of 500 MiB, scanned (a dry run) and masked. Run by hand:
// go test -tags masktiming -v ./modules/sessions -run '^TestTheTimeOfTheMaskOnALargeHome$'
func TestTheTimeOfTheMaskOnALargeHome(t *testing.T) {
	f, _, _ := forwardedMaskFixture(t)
	prof := f.loginProfile(t, "A large home", "")
	dir := filepath.Join(prof.ConfigHome, "projects", "-large")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(dir, "history.jsonl")
	out, err := os.Create(history)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(out, 1<<20)
	plain := `{"type":"assistant","message":{"content":"` + strings.Repeat("ordinary output of a tool ", 30) + `"}}` + "\n"
	var written, lines int64
	for written < 2<<30 {
		line := plain
		if lines%10000 == 0 {
			line = earlierLine(forwardedCanary)
		}
		n, _ := w.WriteString(line)
		written += int64(n)
		lines++
	}
	if err := errors.Join(w.Flush(), out.Close()); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "state.sqlite")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE logs (id INTEGER PRIMARY KEY, body TEXT)`); err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	body := strings.Repeat("a row of what the tool keeps ", 140)
	for i := 0; i < 500<<20/len(body); i++ {
		row := body
		if i%10000 == 0 {
			row = forwardedCanary + " " + body
		}
		if _, err := tx.Exec(`INSERT INTO logs (body) VALUES (?)`, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tx.Commit(), db.Close()); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{history, store} {
		info, _ := os.Stat(file)
		t.Logf("%s: %d bytes", filepath.Base(file), info.Size())
	}
	names := []string{"SESSION_VALUE_TEST_REGION"}
	began := time.Now()
	report, err := f.m.MaskForwardedVariables(context.Background(), f.tenant, names, true)
	t.Logf("TIMING dry run (scan only): %s, report %+v", time.Since(began), report)
	if err != nil {
		t.Fatal(err)
	}
	began = time.Now()
	report, err = f.m.MaskForwardedVariables(context.Background(), f.tenant, names, false)
	t.Logf("TIMING mask: %s, masked %d places in %d files, unproven %v", time.Since(began), report.Masked, report.Files, report.Unproven)
	if err != nil || len(report.Unproven) != 0 || report.Masked == 0 || report.Files != 3 {
		t.Fatalf("the mask of the large home: %+v, %v", report, err)
	}
}
