// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"
)

// isStepUpRefusal reports whether r is the refusal storing the secret itself answers
// (core/api handlePutSecret).
func isStepUpRefusal(r resp) bool {
	e, _ := r.body["error"].(map[string]any)
	return r.code == http.StatusForbidden && e["code"] == "step_up_required"
}

func wantStepUpRefusal(t *testing.T, what string, r resp) {
	t.Helper()
	if !isStepUpRefusal(r) {
		t.Errorf("%s = %d %s, want 403 step_up_required", what, r.code, r.raw)
	}
}
