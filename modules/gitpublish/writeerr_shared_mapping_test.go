// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// A store or license refusal that reaches the route writer unworded is answered as the
// product answers it on every route; this module's own wording of the store's sentinels
// (another tenant's or a confined folder is not found) and its own refusals stay first.
func TestWriteErrAnswersAStoreRefusalAsTheProductDoes(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"a suspended organization", store.ErrTenantSuspended, http.StatusLocked, "tenant_suspended"},
		{"a standby node", store.ErrNotLeader, http.StatusServiceUnavailable, "not_leader"},
		{"another tenant's folder stays not found", store.ErrTenantViolation, http.StatusNotFound, "not_found"},
		{"a confined folder stays not found", store.ErrWorkspaceConfinement, http.StatusNotFound, "not_found"},
		{"a missing row is not found", store.ErrNotFound, http.StatusNotFound, "not_found"},
		{"its own refusal", errSeparationOfDuty, http.StatusForbidden, "separation_of_duty"},
		{"unread rights data keeps its own code", authError(auth.ErrRightsDataUnavailable), http.StatusServiceUnavailable, "rights_data_unavailable"},
		{"anything else stays authority_unavailable", errors.New("forge unreachable"), http.StatusServiceUnavailable, "authority_unavailable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeErr(rec, fmt.Errorf("publish: %w", c.err))
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if rec.Code != c.status || body.Error.Code != c.code {
				t.Fatalf("answered %d %q, want %d %q (body %s)", rec.Code, body.Error.Code, c.status, c.code, rec.Body.String())
			}
			if c.code == "rights_data_unavailable" && rec.Header().Get("Retry-After") != "5" {
				t.Fatalf("Retry-After = %q, want 5", rec.Header().Get("Retry-After"))
			}
		})
	}
}
