// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// A scheduled backup or restore test saves «running» before it starts (its claim) and its
// outcome when it ends. This file is what happens to one that does not reach its end:
//
//   - The server is stopped: the canceled run saves «failed» with the reason «interrupted».
//   - The server is killed, or loses its leadership: nothing is saved, and «running» stays.
//     The leader finds it at its next start or tick and saves the same outcome for it
//     (settleInterruptedRuns).
//
// Either way it then runs again once. A second try that is cut short too waits for its
// scheduled time, so a backup that brings the server down does not do it at every start.

const (
	// drInterruptedSettle is how long the leader waits, after it finds a run nobody finished,
	// before it starts one. The node that had claimed it may still be alive without its
	// leadership: it learns that at its next election poll and cancels the run within a second
	// more (whileLeading), so the two never run at once.
	drInterruptedSettle = 15 * time.Second
	// drOutcomeTimeout bounds the save of an outcome during a stop. It fits in the share of the
	// engine's stop that the periodic jobs have.
	drOutcomeTimeout = 5 * time.Second
)

func (d drSchedule) retriesBackup() bool {
	return d.LastRunStatus == drJobFailed && d.LastRunFailureReason == drFailureInterrupted && !d.LastRunRetry
}

func (d drSchedule) retriesVerification() bool {
	return d.LastVerifyStatus == drJobFailed && d.LastVerifyFailureReason == drFailureInterrupted && !d.LastVerifyRetry
}

// stoppedDuring is what a run that a stop cut short says; what names it («backup»).
func stoppedDuring(what string, retry bool) string {
	return fmt.Sprintf("the server stopped before this %s finished; %s", what, afterInterruption(retry))
}

// noOutcomeOf is what a run that nobody finished says. A server restored from a scheduled
// backup has one too: the copy holds the claim of the very backup that made it.
func noOutcomeOf(what string, retry bool) string {
	return fmt.Sprintf("this %s has no recorded result: the server ended without warning while it ran, or was restored from a copy made during it; %s", what, afterInterruption(retry))
}

func afterInterruption(retry bool) string {
	if retry {
		return "it was already the second try, so the next one runs at its scheduled time"
	}
	return "it runs again once, shortly after the server starts"
}

// settleInterruptedRuns gives «failed», reason «interrupted», to a saved run that says
// «running». Only the leader calls it, under scheduleOpMu, which this process holds for as long
// as it runs one: so nobody is running it, except a node that has just lost its leadership and
// can no longer save (drInterruptedSettle).
func (s *Server) settleInterruptedRuns(ctx context.Context) error {
	next := s.drSvc.scheduleSnapshot()
	backup, verification := next.LastRunStatus == drJobRunning, next.LastVerifyStatus == drJobRunning
	if !backup && !verification {
		return nil
	}
	action := ""
	if backup {
		next.LastRunStatus = drJobFailed
		next.LastRunFailureReason = drFailureInterrupted
		next.LastRunError = noOutcomeOf("backup", next.LastRunRetry)
	}
	if verification {
		next.LastVerifyStatus = drJobFailed
		next.LastVerifyFailureReason = drFailureInterrupted
		next.LastVerifyError = noOutcomeOf("restore test", next.LastVerifyRetry)
		action = "dr.verify." + drJobFailed
	}
	err := s.persistDRSchedule(ctx, next, action)
	if err != nil && action != "" {
		// A ledger that takes no entry must not leave the claim as it is (runDueVerification).
		s.log.Error("dr: could not audit an interrupted restore test", "err", err)
		err = s.saveDRSchedule(ctx, next)
	}
	if err != nil {
		return fmt.Errorf("dr schedule: record an interrupted run: %w", err)
	}
	s.drSvc.setSchedule(func(d *drSchedule) { *d = next })
	s.drSvc.interruptedSeen = time.Now()
	s.log.Warn("dr: a scheduled run was interrupted", "backup", backup, "restore_test", verification)
	return nil
}

// recordCutShortOr records a failed scheduled backup: as interrupted when ctx was canceled
// under it, which is why it failed, and with its own error otherwise.
func (s *Server) recordCutShortOr(ctx context.Context, now time.Time, retry bool, errMsg, failureReason string, unknown []string) {
	if ctx.Err() != nil {
		s.log.Warn("dr: the scheduled backup was cut short", "err", errMsg)
		errMsg, failureReason, unknown = stoppedDuring("backup", retry), drFailureInterrupted, nil
	}
	s.recordScheduledRun(ctx, now, drJobFailed, errMsg, failureReason, unknown)
}

// afterStop is a context to save an outcome with, whether or not a stop canceled ctx.
func afterStop(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), drOutcomeTimeout)
}

// whileLeading is ctx, canceled too when this node stops being the leader: the new one may
// start the same run (drInterruptedSettle).
func (s *Server) whileLeading(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !s.st.Leader().Active() {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

// stillLeading asks the store, not this process's memory, whether this node is the leader.
func (s *Server) stillLeading(ctx context.Context) error {
	if fencer, ok := s.st.Leader().(store.EpochFencer); ok {
		_, err := fencer.FencedEpoch(ctx)
		return err
	}
	if !s.st.Leader().Active() {
		return errors.New("this node is no longer the leader")
	}
	return nil
}
