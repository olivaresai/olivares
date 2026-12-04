// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

// journalStream says whether w is the stream systemd connects a unit's output to, which ends in
// the journal: systemd sets JOURNAL_STREAM to that stream's "<device>:<inode>", and a descriptor
// that still is the stream has the same device and inode (systemd.exec(5)). A descriptor the unit
// redirected elsewhere does not match. A writer that wraps another (the engine's startup output
// is observed through one) is judged by the descriptor it writes to.
func journalStream(w io.Writer) bool {
	for {
		inner, ok := w.(interface{ Unwrap() io.Writer })
		if !ok {
			break
		}
		w = inner.Unwrap()
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	dev, ino, ok := strings.Cut(os.Getenv("JOURNAL_STREAM"), ":")
	if !ok {
		return false
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return false
	}
	return fmt.Sprint(st.Dev) == dev && fmt.Sprint(st.Ino) == ino
}
