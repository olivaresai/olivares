// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

func TestADecisionTheServerCouldNotJudgeSaysWhenToRetry(t *testing.T) {
	for code, want := range map[string]string{"policy_unavailable": "5", "rights_data_unavailable": "5", "step_up_required": ""} {
		w := httptest.NewRecorder()
		writeApprovalRefusal(w, approvalDecisionError{Status: http.StatusServiceUnavailable, Code: code, Message: auth.RightsDataUnavailableSentence})
		if got := w.Header().Get("Retry-After"); got != want {
			t.Errorf("%s: Retry-After = %q, want %q", code, got, want)
		}
	}
}
