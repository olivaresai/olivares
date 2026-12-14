// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import "testing"

func TestLoopbackHTTPHostIsALiteralLoopbackAddressOnly(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "127.8.9.10": true, "::1": true, "::ffff:127.0.0.1": true,
		"localhost": false, "LOCALHOST": false, "127.0.0.1.nip.io": false, "localhost.": false,
		"0.0.0.0": false, "::": false, "10.0.0.5": false, "128.0.0.1": false, "fe80::1": false,
		"::1%lo": false, "127.1": false, "licenses.olivares.ai": false, "": false,
	} {
		if got := LoopbackHTTPHost(host); got != want {
			t.Errorf("LoopbackHTTPHost(%q) = %v, want %v", host, got, want)
		}
	}
}
