// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// countingRefusals counts the answers that refuse their caller (401, 403, 429) and changes
// no answer; a success, a malformed request and the gate's own failure are no block.
func TestCountingRefusalsCountsOnlyRefusals(t *testing.T) {
	n := 0
	for _, tc := range []struct {
		status int
		block  bool
	}{
		{http.StatusOK, false}, {http.StatusBadRequest, false}, {http.StatusUnauthorized, true},
		{http.StatusForbidden, true}, {http.StatusTooManyRequests, true}, {http.StatusServiceUnavailable, false},
	} {
		before := n
		h := countingRefusals(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte("answer"))
		}), "org-a", func(_ context.Context, org model.TenantID) {
			if org != "org-a" {
				t.Errorf("counted for %q, want the gate's organization", org)
			}
			n++
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
		if rec.Code != tc.status || rec.Body.String() != "answer" {
			t.Fatalf("%d: the answer changed to %d %q", tc.status, rec.Code, rec.Body.String())
		}
		if counted := n > before; counted != tc.block {
			t.Errorf("%d counted as a block = %v, want %v", tc.status, counted, tc.block)
		}
	}
	// No counter: the handler is returned as it is.
	inner := http.NotFoundHandler()
	if got := countingRefusals(inner, "", nil); got == nil {
		t.Fatal("no handler without a counter")
	}
}
