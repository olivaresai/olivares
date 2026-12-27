// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"log/slog"
	"sync/atomic"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// SessionMountsCheck is the engine's own answer, from its start, to whether a confined child gets
// read-only mounts for everything it may not write (confine.CheckRestReadOnly). The record of the
// view of processes (ProcessViewCheck) carries it to `olivares doctor`.
type SessionMountsCheck struct {
	// State is SessionMountsGiven, SessionMountsRefused or SessionMountsUnanswered.
	State string `json:"state"`
	// Cause is what the engine met, as the kernel said it; empty when given.
	Cause string `json:"cause,omitempty"`
	// Remedy names the setting of this deployment that allows them; empty when given.
	Remedy string `json:"remedy,omitempty"`
}

const (
	SessionMountsGiven = "given"
	// SessionMountsRefused: the host gives a child its namespaces and refuses the mount call in them.
	// On a server of one person children start, and Landlock alone keeps them from what they may not
	// write; from two people on they are not started (SeveralPeopleNeedReadOnlyMounts).
	SessionMountsRefused = "refused"
	// SessionMountsUnanswered: the check failed in any other way. A child is not started until one
	// of its own launches gets an answer.
	SessionMountsUnanswered = "unanswered"
)

var lastSessionMounts atomic.Pointer[SessionMountsCheck]

// checkRestReadOnly and restReadOnlyAnswer are the confinement's; a test replaces them.
var (
	checkRestReadOnly  = confine.CheckRestReadOnly
	restReadOnlyAnswer = confine.RestReadOnlyAnswer
)

// CheckSessionMounts makes the check on the engine's data directory and keeps its answer. The
// composition root calls it when the engine starts, before any confined child.
func CheckSessionMounts(dataDir string) SessionMountsCheck {
	check := SessionMountsCheck{State: SessionMountsGiven}
	if confine.Probe().Mode != confine.ModeLandlock {
		// No child is confined on this host, which its own check reports.
		return check
	}
	if err := checkRestReadOnly(dataDir); err != nil {
		check = sessionMountsRefusal(SessionMountsUnanswered, err)
	}
	if _, refused := restReadOnlyAnswer(); refused != nil {
		check.State = SessionMountsRefused
	}
	lastSessionMounts.Store(&check)
	return check
}

// SessionMounts is the engine's answer now, for the security posture; ok is false where the engine
// has not checked.
func SessionMounts() (check SessionMountsCheck, ok bool) {
	last := lastSessionMounts.Load()
	if last == nil {
		return SessionMountsCheck{}, false
	}
	if last.State == SessionMountsUnanswered {
		// A launch since the start may have had the answer.
		switch given, refused := restReadOnlyAnswer(); {
		case refused != nil:
			return sessionMountsRefusal(SessionMountsRefused, refused), true
		case given:
			return SessionMountsCheck{State: SessionMountsGiven}, true
		}
	}
	return *last, true
}

// noteSessionMounts records the answer a launch got where the engine had none from its start, for
// `olivares doctor`. Every launcher of this package calls it once its command is built.
func noteSessionMounts() {
	last := lastSessionMounts.Load()
	if last == nil || last.State != SessionMountsUnanswered {
		return
	}
	now, _ := SessionMounts()
	if now.State == SessionMountsUnanswered || !lastSessionMounts.CompareAndSwap(last, &now) {
		return
	}
	slog.Info("sessions: the host answered for the read-only mounts of a session, which the engine could not try when it started", "state", now.State, "cause", now.Cause)
	if view := lastProcessViewCheck.Load(); view != nil {
		again := *view
		again.SessionMounts = &now
		keepProcessView(again)
	}
}

func sessionMountsRefusal(state string, err error) SessionMountsCheck {
	return SessionMountsCheck{State: state, Cause: err.Error(), Remedy: coreconfine.HostRemedy(deploymentOfEngine(), err.Error())}
}
