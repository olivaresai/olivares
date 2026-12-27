// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// fakeIntegrityStore is a store whose check finds what the test says.
type fakeIntegrityStore struct {
	store.Store
	last   store.Integrity
	noFile bool
	checks int
	find   func() (damage string, err error)
	now    func() time.Time
}

func (f *fakeIntegrityStore) Integrity() (store.Integrity, bool) { return f.last, !f.noFile }

func (f *fakeIntegrityStore) CheckIntegrity(context.Context) error {
	f.checks++
	damage, err := f.find()
	if err == nil {
		f.last = store.Integrity{CheckedAt: f.now(), Damage: damage}
	}
	return err
}

// The server's database file is read when the server starts and once a day, and sooner after a
// statement met damage. The first finding goes to the log at level ERROR with what to do.
func TestIntegrityJobReadsTheFileOnceADay(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	now := time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)
	damage, failure := "", error(nil)
	st := &fakeIntegrityStore{now: func() time.Time { return now }, find: func() (string, error) { return damage, failure }}
	job := newIntegrityJob(st, log)
	if job == nil {
		t.Fatal("a server with a database file of its own has no job")
	}
	job.now = st.now
	step := func(what string, after time.Duration, want int) {
		t.Helper()
		now = now.Add(after)
		if err := job.runOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st.checks != want {
			t.Fatalf("%s: %d checks, want %d", what, st.checks, want)
		}
	}
	step("at the start", 0, 1)
	step("a minute later", time.Minute, 1)
	step("almost a day later", 23*time.Hour, 1)
	step("a day later", time.Hour, 2)

	st.last.Suspected = "database disk image is malformed (11)"
	step("suspected just after a check", time.Minute, 2)
	step("suspected ten minutes after it", 10*time.Minute, 3)

	failure = store.ErrIntegrityCheckStopped
	step("it gave way to an erasure", 24*time.Hour, 4)
	step("so the next tick tries again", time.Minute, 5)
	failure = errors.New("disk I/O error")
	step("the file could not be read", time.Minute, 6)
	if !strings.Contains(buf.String(), "level=ERROR") || !strings.Contains(buf.String(), "disk I/O error") {
		t.Fatalf("log = %q; want the failure at level ERROR", buf.String())
	}
	step("not again within the hour", 30*time.Minute, 6)
	buf.Reset()

	failure, damage = nil, "Tree 7 page 21: btreeInitPage() returns error code 11"
	step("an hour later", 30*time.Minute, 7)
	if got := buf.String(); strings.Count(got, "level=ERROR") != 1 || !strings.Contains(got, damage) || !strings.Contains(got, "restore the last good backup") {
		t.Fatalf("log = %q; want the damage and what to do, at level ERROR", got)
	}
	buf.Reset()
	step("the next day", 24*time.Hour, 8)
	if buf.Len() != 0 {
		t.Fatalf("log = %q; the same damage is said once", buf.String())
	}

	rt := runtime.New(runtime.Options{Logger: log})
	if err := job.register(rt); err != nil {
		t.Fatal(err)
	}
	if names := rt.JobNames(); !slices.Contains(names, integrityJobName) {
		t.Fatalf("scheduled jobs = %v, want %s", names, integrityJobName)
	}
	if newIntegrityJob(&fakeIntegrityStore{noFile: true}, log) != nil {
		t.Fatal("PostgreSQL keeps its own files: there is nothing for the job to read")
	}
}
