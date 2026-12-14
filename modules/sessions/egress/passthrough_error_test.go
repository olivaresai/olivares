// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// The pass-through proxy answers a refused destination 403 and a failed dial 502; a store
// or license refusal, were one to reach its writer, is answered as the product answers it.
func TestPassThroughErrorAnswers(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"a control destination", errControlDestination, http.StatusForbidden},
		{"a refused dial", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, http.StatusBadGateway},
		{"a canceled dial", context.Canceled, http.StatusBadGateway},
		{"a suspended organization", store.ErrTenantSuspended, http.StatusLocked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			passThroughError(rec, fmt.Errorf("pass-through: %w", c.err))
			if rec.Code != c.status {
				t.Fatalf("answered %d, want %d (body %q)", rec.Code, c.status, rec.Body.String())
			}
		})
	}
}
