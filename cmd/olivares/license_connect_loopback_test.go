// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
	"time"
)

// The connect endpoint reaches plain http only at a literal loopback address; a name, localhost included, is refused
// before any request is built.
func TestConnectEndpointPlainHTTPOnlyAtALoopbackAddress(t *testing.T) {
	for _, ok := range []string{"https://licenses.olivares.ai", "http://127.0.0.1:8787", "http://[::1]:8787"} {
		if _, err := newConnectEndpoint(ok, time.Second); err != nil {
			t.Fatalf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://localhost:8787", "http://10.0.0.5:8787", "http://licenses.olivares.ai", "http://127.0.0.1.nip.io"} {
		_, err := newConnectEndpoint(bad, time.Second)
		if err == nil || !strings.Contains(err.Error(), "loopback address") {
			t.Fatalf("%s: not refused with its reason: %v", bad, err)
		}
	}
}
