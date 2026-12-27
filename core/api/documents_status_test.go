// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

func TestServerInfoDocumentConversionAvailability(t *testing.T) {
	code := ""
	h := newHarnessOpts(t, func(o *api.Options) {
		o.DocumentConversionUnavailable = func() string { return code }
	})

	// Available: both fields are omitted.
	r := h.do("GET", "/v1/server-info", "", nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("server-info available = %d %s", r.code, r.raw)
	}
	if _, ok := r.body["document_conversion_unavailable"]; ok {
		t.Fatalf("server-info carries document_conversion_unavailable when available: %v", r.body)
	}
	if _, ok := r.body["document_conversion_unavailable_code"]; ok {
		t.Fatalf("server-info carries document_conversion_unavailable_code when available: %v", r.body)
	}
	if _, ok := r.body["document_conversion_unavailable_reason"]; ok {
		t.Fatalf("unauthenticated server-info must never expose document_conversion_unavailable_reason: %v", r.body)
	}

	// Unavailable: anonymous server-info carries only the boolean and stable machine code
	// (no host paths, install layout, or raw English reason).
	for _, wantCode := range []string{"converter_missing", "confinement_unavailable"} {
		code = wantCode
		r = h.do("GET", "/v1/server-info", "", nil, nil)
		if r.code != http.StatusOK {
			t.Fatalf("server-info unavailable (%s) = %d %s", wantCode, r.code, r.raw)
		}
		if r.body["document_conversion_unavailable"] != true {
			t.Fatalf("document_conversion_unavailable = %v, want true", r.body["document_conversion_unavailable"])
		}
		if r.body["document_conversion_unavailable_code"] != wantCode {
			t.Fatalf("document_conversion_unavailable_code = %v, want %q", r.body["document_conversion_unavailable_code"], wantCode)
		}
		if _, ok := r.body["document_conversion_unavailable_reason"]; ok {
			t.Fatalf("unauthenticated server-info must not expose document_conversion_unavailable_reason: %v", r.body)
		}
	}
}
