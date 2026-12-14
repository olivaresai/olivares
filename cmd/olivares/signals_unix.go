// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"syscall"
)

// terminationSignals are the signals that end a CLI license command cleanly so it finishes any
// in-flight durable store, releases its lock, and hands written files to the data directory's
// account (including SIGHUP from a dropped SSH session).
func terminationSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}
