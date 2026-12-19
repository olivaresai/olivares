// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

func TestTypedOrExactPreferenceP50(t *testing.T) {
	typed := []sdkmodel.FindingReport{{Kind: "typed.drift"}}
	exact := []sdkmodel.FindingReport{{Kind: "exact.drift"}}

	got := typedOrExact(typed, exact)
	if len(got) != 1 || got[0].Kind != "typed.drift" {
		t.Fatalf("expected typed findings to win, got %+v", got)
	}

	gotFallback := typedOrExact(nil, exact)
	if len(gotFallback) != 1 || gotFallback[0].Kind != "exact.drift" {
		t.Fatalf("expected exact fallback when typed is nil, got %+v", gotFallback)
	}

	gotEmpty := typedOrExact([]sdkmodel.FindingReport{}, exact)
	if len(gotEmpty) != 1 || gotEmpty[0].Kind != "exact.drift" {
		t.Fatalf("expected exact fallback when typed is empty, got %+v", gotEmpty)
	}

	gotNone := typedOrExact(nil, nil)
	if len(gotNone) != 0 {
		t.Fatalf("expected empty slice when both inputs are nil, got %+v", gotNone)
	}
}

func TestSurfaceHasContentDiffCoverageP50(t *testing.T) {
	supported := []string{
		surfaceManagedSettings,
		surfaceCodexRequirements,
		surfaceCodexManagedConfig,
		surfaceGrokRequirements,
		surfaceOpenCodeConfig,
		surfaceGeminiCLISettings,
	}
	for _, s := range supported {
		if !surfaceHasContentDiff(s) {
			t.Errorf("surfaceHasContentDiff(%q) = false, want true", s)
		}
	}

	unsupported := []string{
		"",
		"unknown-surface-p50",
		"claude-hooks",
		"managed-mcp",
	}
	for _, s := range unsupported {
		if surfaceHasContentDiff(s) {
			t.Errorf("surfaceHasContentDiff(%q) = true, want false", s)
		}
	}
}

func TestSurfaceDriftUnsupportedAndMalformedInputsP50(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	reports, supported, err := surfaceDrift("unknown-surface-p50", "host-1", []byte(`{}`), []byte(`{}`), now)
	if err != nil || supported || len(reports) != 0 {
		t.Fatalf("unsupported surface: got reports=%v supported=%v err=%v", reports, supported, err)
	}

	_, supported, err = surfaceDrift(surfaceManagedSettings, "host-1", []byte(`{not-json`), []byte(`{}`), now)
	if !supported || err == nil {
		t.Fatalf("malformed managed settings JSON: got supported=%v err=%v, want supported=true non-nil err", supported, err)
	}

	_, supported, err = surfaceDrift(surfaceCodexRequirements, "host-1", []byte(`= invalid toml`), []byte(``), now)
	if !supported || err == nil {
		t.Fatalf("malformed codex requirements TOML: got supported=%v err=%v, want supported=true non-nil err", supported, err)
	}

	sameJSON := []byte(`{"permissions":{"deny":["Bash(rm -rf *)"]}}`)
	reports, supported, err = surfaceDrift(surfaceManagedSettings, "host-1", sameJSON, sameJSON, now)
	if err != nil || !supported || len(reports) != 0 {
		t.Fatalf("identical managed settings: got reports=%v supported=%v err=%v", reports, supported, err)
	}
}

func TestGuardianStandInRequestBodyMatrixP50(t *testing.T) {
	postDecl, ok := guardianStandInRequestBody(http.MethodPost, "/guardian/rules")
	if !ok || postDecl.kind != governanceBodyful || postDecl.schema == nil {
		t.Fatalf("POST /guardian/rules: got ok=%v decl=%+v", ok, postDecl)
	}
	reqFields, _ := postDecl.schema["required"].([]string)
	for _, want := range []string{"name", "action", "mode"} {
		if !slices.Contains(reqFields, want) {
			t.Errorf("POST /guardian/rules required fields %v missing %q", reqFields, want)
		}
	}

	putDecl, ok := guardianStandInRequestBody(http.MethodPut, "/guardian/rules/{id}")
	if !ok || putDecl.kind != governanceBodyful || putDecl.schema == nil {
		t.Fatalf("PUT /guardian/rules/{id}: got ok=%v decl=%+v", ok, putDecl)
	}

	delDecl, ok := guardianStandInRequestBody(http.MethodDelete, "/guardian/rules/{id}")
	if !ok || delDecl.kind != governanceBodyless {
		t.Fatalf("DELETE /guardian/rules/{id}: got ok=%v decl=%+v", ok, delDecl)
	}

	for _, tc := range []struct {
		method, pattern string
	}{
		{http.MethodGet, "/guardian/rules"},
		{http.MethodGet, "/guardian/actions"},
		{http.MethodPost, "/guardian/unknown"},
	} {
		if _, ok := guardianStandInRequestBody(tc.method, tc.pattern); ok {
			t.Errorf("%s %s: expected ok=false", tc.method, tc.pattern)
		}
	}
}

func TestGuardianRulesRequiredReturns403EditionRefusalP50(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/guardian/rules", nil)

	guardianRulesRequired(rec, req, api.ModuleContext{})

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "edition_required") {
		t.Errorf("expected edition_required in body, got: %s", body)
	}
	if !strings.Contains(body, "guardian-rules") {
		t.Errorf("expected guardian-rules capability key in body, got: %s", body)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
}
