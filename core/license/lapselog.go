// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"log/slog"
	"sync/atomic"
)

// LapseLog logs the licence's answer to a background job that asks it at every pass (a
// pump, a forwarder, a delivery engine) only when the answer changes: once when the license
// that held the job starts refusing it, naming the refusal, and once when it holds the job
// again. The passes in between log nothing. A refusal since the process started (a lapse at
// boot, or a license that never held the job) is no change and logs nothing. The zero value
// is ready and safe for concurrent use.
type LapseLog struct{ state atomic.Int32 }

const (
	lapseUnknown       int32 = iota // no answer yet
	lapseHeld                       // the last answer held the job
	lapseRefused                    // the license refused after it held the job (logged)
	lapseRefusedAtBoot              // the license refused since the start (not logged)
)

// Note records the answer the job just got (nil: the license holds it). A nil log is
// slog.Default(). first reports that this was the first answer since the process started,
// so a caller can say once at startup that a job waits for its license.
func (l *LapseLog) Note(log *slog.Logger, job string, answer error) (first bool) {
	if log == nil {
		log = slog.Default()
	}
	if answer != nil {
		if l.state.CompareAndSwap(lapseHeld, lapseRefused) {
			log.Warn("the license does not hold this job; it is paused until the license holds it again",
				"job", job, "license", answer.Error())
			return false
		}
		return l.state.CompareAndSwap(lapseUnknown, lapseRefusedAtBoot)
	}
	switch l.state.Swap(lapseHeld) {
	case lapseRefused:
		log.Info("the license holds this job again; it resumed", "job", job)
	case lapseUnknown:
		return true
	}
	return false
}
