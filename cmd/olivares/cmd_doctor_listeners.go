// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// doctorListenersCheck reports the optional parts the engine started without, because it could
// not listen on the address each one's setting gives. It reads what the engine recorded at its
// last start (console.json), and names the server when another one that shares the data directory
// started last. A part somebody turned on and nothing serves fails the check: the console and the
// sessions work, and what that part should answer or enforce does not.
func doctorListenersCheck(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "listeners", Status: "not_applicable"}
	if deps.readFile == nil || dataDir == "" {
		c.Detail = "this run has no engine data directory to read"
		return c
	}
	body, err := deps.readFile(filepath.Join(dataDir, consoleStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		c.Detail = "no engine has recorded a start in this data directory"
		return c
	}
	var state consoleState
	if err == nil {
		state, err = parseConsoleState(dataDir, body)
	}
	if err != nil {
		c.Status, c.Detail = "unknown", "the engine's record of its last start could not be read: "+err.Error()
		c.Remediation = "run olivares doctor as root on the engine host once the engine has started"
		return c
	}
	started := checkedBy(state.Server) + " started at " + state.BootedAt.Format(time.RFC3339)
	if len(state.NotListening) == 0 {
		c.Status, c.Detail = "pass", started+" with every listener its settings turn on"
		return c
	}
	var without, files []string
	for _, left := range state.NotListening {
		without = append(without, "without its "+left.Part+": "+left.Cause)
		files = append(files, strings.TrimSuffix(left.Setting, ".listen"))
	}
	c.Status, c.Detail = "fail", started+" "+strings.Join(without, "; and ")
	c.Remediation = stepOn(state.Server, "set \"listen\" to an address nothing else on that host listens on, in the file named by "+
		strings.Join(files, " and in the file named by ")+", then restart the engine (sudo systemctl restart olivares)")
	return c
}
