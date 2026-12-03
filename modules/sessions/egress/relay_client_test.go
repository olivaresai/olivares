// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"net"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// The test clients of the relay's sockets (proxy.sock, ready.sock, pv.sock) reach them as the
// engine and the relay do, through unixsock.Dial. A client's own net.Dial of the path fails
// with «invalid argument» under a TMPDIR whose socket paths are over the unix-socket limit,
// as on a runner with a long work directory, and the test would then fail before the code
// it tests. No test dials one of these sockets any other way.

// dialSocket connects a test client to socket within timeout, through unixsock.Dial.
func dialSocket(socket string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return unixsock.Dial(ctx, socket)
}
