// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "testing"

// A saved address on the port the console serves moves with it, so the address people type,
// the certificate's names and the passkey origins name the new port. An address on another
// port (a reverse proxy in front on 443) stays as it is.
func TestMoveListenPortMovesTheAddressOnTheServedPort(t *testing.T) {
	for _, tc := range []struct {
		url                string
		port, served, next int
		want               string
	}{
		{"https://olivares.lan:8443", 443, 8443, 443, "https://olivares.lan"},
		{"https://olivares.lan", 9443, 443, 9443, "https://olivares.lan:9443"},
		{"https://olivares.lan:8443", 0, 9000, 8443, "https://olivares.lan:8443"},
		{"https://olivares.lan:9000", 0, 9000, 8443, "https://olivares.lan:8443"},
		{"https://[fd00::1]:8443", 8444, 8443, 8444, "https://[fd00::1]:8444"},
		{"https://proxy.example", 9000, 8443, 9000, "https://proxy.example"},
		{"", 443, 8443, 443, ""},
	} {
		x := ConsoleExposureSettings{PublicURL: tc.url}
		x.MoveListenPort(tc.port, tc.served, tc.next)
		if x.PublicURL != tc.want || x.ListenPort != tc.port {
			t.Errorf("%q moved %d→%d (saved %d) = %q, %d; want %q", tc.url, tc.served, tc.next, tc.port, x.PublicURL, x.ListenPort, tc.want)
		}
	}
}
