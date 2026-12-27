// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// integritycheck.go reads the server's own database file for damage: when the server starts,
// once a day, and soon after a statement met damage. A damaged database answers a ping, and
// most pages work, so without it only the next backup finds out. The store keeps the result,
// and /readyz, /status, the console and doctor repeat it.

const (
	integrityJobName = "database-integrity"
	// integrityTick is how often the job asks whether a check is due; the asking reads nothing.
	integrityTick = time.Minute
	// integrityInterval is one check a day: it reads the whole file.
	integrityInterval = 24 * time.Hour
	// integrityRetry is the wait after a check that could not read the file to its end.
	integrityRetry = time.Hour
	// integritySuspectGap is the least time between two checks a suspicion asks for: an error
	// that comes from another database would otherwise read the whole file every minute.
	integritySuspectGap = 10 * time.Minute
)

const integrityRemedy = "stop the server, keep a copy of the database file with the -wal and -shm files beside it, and restore the last good backup with olivares dr restore"

type integrityJob struct {
	checker store.IntegrityChecker
	log     *slog.Logger
	now     func() time.Time
	// next is when the daily check, or the retry, is due; ended is when the last check ended.
	next, ended time.Time
}

// newIntegrityJob is nil when the store keeps no database file of its own (PostgreSQL).
func newIntegrityJob(st store.Store, log *slog.Logger) *integrityJob {
	checker, ok := st.(store.IntegrityChecker)
	if !ok {
		return nil
	}
	if _, ok := checker.Integrity(); !ok {
		return nil
	}
	return &integrityJob{checker: checker, log: log, now: time.Now}
}

// register schedules the job on the runtime's own scheduler (before Start). Its first pass runs
// at Start, in the job's goroutine, so the server does not wait for it.
func (j *integrityJob) register(rt periodicScheduler) error {
	return rt.SchedulePeriodic(integrityJobName, integrityTick, true, j.runOnce)
}

// runOnce runs a check when one is due. The log says damage once, when it is found, and a check
// that could not end each time.
func (j *integrityJob) runOnce(ctx context.Context) error {
	before, _ := j.checker.Integrity()
	now := j.now()
	suspected := before.Suspected != "" && now.Sub(j.ended) >= integritySuspectGap
	if now.Before(j.next) && !suspected {
		return nil
	}
	err := j.checker.CheckIntegrity(ctx)
	if ctx.Err() != nil {
		return nil // the server is stopping
	}
	if errors.Is(err, store.ErrIntegrityCheckStopped) {
		return nil // it gave way to an erasure or a restore: the next tick tries again
	}
	j.ended = j.now()
	if err != nil {
		j.next = j.ended.Add(integrityRetry)
		j.log.Error("the server's database file could not be read to its end, so nothing says whether it is damaged; it is tried again in an hour", "err", err)
		return nil
	}
	j.next = j.ended.Add(integrityInterval)
	if after, _ := j.checker.Integrity(); after.Damage != "" && before.Damage == "" {
		j.log.Error("the server's database file is damaged", "found", after.Damage, "remedy", integrityRemedy)
	}
	return nil
}
