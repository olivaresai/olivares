// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import "testing"

// The same launch with egress under a TMPDIR whose relay socket paths are over the
// unix-socket limit (108 bytes with its NUL), as a runner's work directory can be: the engine
// binds the relay's sockets and runs the container, which then never reports ready. Before,
// the relay refused at its proxy socket and the runtime was never exercised. The path is not
// shortened here: the engine is what must cope with it.
func TestContainerRunner_RefusesWhenRelayDoesNotBecomeReadyUnderALongTMPDIR(t *testing.T) {
	longTempDir(t)
	refusesWhenRelayDoesNotBecomeReady(t)
}
