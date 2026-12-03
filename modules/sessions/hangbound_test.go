// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import "time"

// testHangBound is how long a test waits for concurrent work (a goroutine, a child
// process, a stream) that must finish, before it reports a hang. A correct run
// returns at once; the bound only keeps a deadlock from holding the package until
// go test's own -timeout. It is minutes, not seconds, because a gate host under disk
// or CPU load can take far longer than a few seconds to schedule a healthy test, and
// a wall-clock failure there says nothing about the code. A bound that is itself the
// property under test (a timeout, a ceiling, a budget) does not use it.
const testHangBound = 2 * time.Minute
