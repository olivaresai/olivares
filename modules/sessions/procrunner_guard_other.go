// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"errors"
	"os"
	"os/exec"
	"time"
)

// The session guard is Linux's: it needs a subreaper, which other systems do not
// have. There the session is the process the engine starts, as before.

type engineWatch struct{}

func watchEngine(_ *exec.Cmd, killTreeOnExit bool) (*engineWatch, error) {
	if killTreeOnExit {
		return nil, errors.New("sessions: worktree setup is unavailable on this host: descendant cleanup requires the Linux session guard")
	}
	return nil, nil
}

func (*engineWatch) started() {}

const treeKillBound time.Duration = 0

func (*engineWatch) guardOutcome() *os.File { return nil }

func (*engineWatch) endLifetime() {}

func (*engineWatch) close() {}

func (*engineWatch) with(release func()) func() { return release }

// SessionGuard is Linux's too: a program its caller starts itself is the process started.
type SessionGuard struct{}

// GuardSession leaves cmd as it is and returns no guard.
func GuardSession(*exec.Cmd) (*SessionGuard, error) { return nil, nil }

// Started does nothing without a guard.
func (*SessionGuard) Started() {}

// End does nothing without a guard.
func (*SessionGuard) End() {}

func handlesSessionGuard([]string) bool { return false }

func handlesProcessInit([]string) bool { return false }

func runProcessInit([]string) int { return 126 }

func runSessionGuard([]string) int { return 126 }
