// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"strings"
	"testing"
)

// The console's log floor takes the credential after Basic in an Authorization header, and
// nothing from a line that only names the scheme.
func TestTheLogFloorTakesBasicCredentialsOnly(t *testing.T) {
	const credential = "bWFyeTpub3QtYS1yZWFsLW9uZQ=="
	for _, before := range []string{
		"Authorization: Basic ", "proxy-authorization: basic ", `{"Authorization":"Basic `, "map[Authorization:[Basic ", "auth: Basic ",
	} {
		got, n := logRedactFloor(before + credential + " status=401")
		if n == 0 || strings.Contains(got, credential[:8]) || !strings.HasSuffix(got, " status=401") {
			t.Errorf("%q: %d redactions, %q", before, n, got)
		}
	}
	for _, line := range []string{
		"basic authentication is off for this listener", "Basic auth required", `WWW-Authenticate: Basic realm="registry"`,
		"authorization: the caller has basic access only", "authorization basic check passed", "Authorization: Basic authentication is required", "unsupported scheme for Proxy-Authorization: Basic",
		"authorization=basic status=401",
	} {
		if got, n := logRedactFloor(line); got != line || n != 0 {
			t.Errorf("logRedactFloor(%q) = %q", line, got)
		}
	}
}
