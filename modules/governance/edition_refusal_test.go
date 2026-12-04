// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"strings"
	"testing"
)

// wantEditionRefusal checks the edition refusal, 403 edition_required, that names edition
// in its field and in its message and carries the capability.
func wantEditionRefusal(t *testing.T, what string, r resp, edition, name, capability string) {
	t.Helper()
	e, _ := r.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != edition || e["capability"] != capability ||
		!strings.HasSuffix(msg, " is part of Olivares AI "+name+".") {
		t.Errorf("%s = %d %s, want 403 edition_required naming Olivares AI %s, capability %s", what, r.code, r.raw, name, capability)
	}
}
