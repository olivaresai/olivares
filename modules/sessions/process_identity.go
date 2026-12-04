// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// A run's process identity is what the engine recorded of the process it launched last
// (colRunProcessIdentity): the node (this engine's environment), the boot of that node, the
// pid, the process's start time in clock ticks after boot, and the launch it was started
// for. A pid alone names a different process once it is reused; node, boot, pid and start
// time together name one process, so a later engine can tell whether the process a lost
// handle left behind still exists, and end it if it does. The launch ties the identity to
// the observation that retired that launch, so it never stands for another launch. It is
// recorded only for a native run on the local engine: a container's process is the
// container runtime's client, not the session, and a remote node's pid means nothing here.
type processIdentity struct {
	env    string
	boot   string
	pid    int
	start  uint64
	launch string // "-" when the run held no launch reservation
}

func (p processIdentity) String() string {
	return p.env + " " + p.boot + " " + strconv.Itoa(p.pid) + " " + strconv.FormatUint(p.start, 10) + " " + p.launch
}

// names reports whether the identity is of the process launch started.
func (p processIdentity) names(launch model.ID) bool {
	if launch.IsZero() {
		return p.launch == "-"
	}
	return p.launch == launch.String()
}

// parseProcessIdentity reads a recorded identity; anything else is no identity.
func parseProcessIdentity(s string) (processIdentity, bool) {
	f := strings.Fields(s)
	if len(f) != 5 {
		return processIdentity{}, false
	}
	pid, err := strconv.Atoi(f[2])
	if err != nil || pid <= 0 {
		return processIdentity{}, false
	}
	start, err := strconv.ParseUint(f[3], 10, 64)
	if err != nil || start == 0 {
		return processIdentity{}, false
	}
	return processIdentity{env: f[0], boot: f[1], pid: pid, start: start, launch: f[4]}, true
}

// processPresence is what this engine can establish of a recorded process.
type processPresence int

const (
	// processUnknown: the process is not this node's, or this node cannot read it.
	processUnknown processPresence = iota
	// processGone: no process with this identity exists (it exited, its pid now names
	// another process, or the node booted since).
	processGone
	// processPresent: the very process is still running on this node.
	processPresent
)

// recordedProcessIdentity is the identity to store for a run's newly launched process with
// pid, or nil when there is none to store (see processIdentity). rec is the run's row.
func (m *Module) recordedProcessIdentity(rec model.Record, pid int) any {
	env := m.rt.environmentRef
	if pid <= 0 || env == "" || strings.ContainsAny(env, " \t\n") {
		return nil
	}
	if rec.String(colRunOn) != "" {
		return nil
	}
	if s := rec.String(colIsolation); s != "" && s != string(IsolationNative) {
		return nil
	}
	id, ok := localProcessIdentity(env, pid)
	if !ok {
		return nil
	}
	id.launch = "-"
	if s := rec.String(colRuntimeLaunchID); s != "" && !strings.ContainsAny(s, " \t\n") {
		id.launch = s
	}
	return id.String()
}

// presenceOf establishes whether the recorded process id still exists on this node.
func (m *Module) presenceOf(id processIdentity) processPresence {
	if m.rt.environmentRef == "" || id.env != m.rt.environmentRef {
		return processUnknown
	}
	return localProcessPresence(id)
}
