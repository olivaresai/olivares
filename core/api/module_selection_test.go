// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

type fixedModuleSelection struct{ dto ModuleSelectionDTO }

func (f fixedModuleSelection) ModuleSelection(context.Context) (ModuleSelectionDTO, error) {
	return f.dto, nil
}

func (f fixedModuleSelection) SelectModules(context.Context, auth.Principal, []string) (ModuleSelectionDTO, error) {
	return f.dto, nil
}

// The read side says, per module, whether turning it on or off applies in the
// running engine (no restart). A module that applies only at the next start must
// carry applies_live=false on the wire: an omitted field would read as "unknown".
func TestModuleSelectionSaysWhichChangesApplyLive(t *testing.T) {
	s := &Server{log: slog.Default(), moduleSelection: fixedModuleSelection{dto: ModuleSelectionDTO{
		Modules: []ModuleStateDTO{
			{Name: "finops", AppliesLive: true},
			{Name: "eventing", AppliesLive: false},
		},
	}}}
	rec := httptest.NewRecorder()
	s.handleModuleSelection(rec, httptest.NewRequest(http.MethodGet, "/v1/console/modules", nil), ModuleContext{})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Modules []map[string]any `json:"modules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON (%v): %s", err, rec.Body.String())
	}
	want := map[string]bool{"finops": true, "eventing": false}
	if len(body.Modules) != len(want) {
		t.Fatalf("modules = %v, want %d", body.Modules, len(want))
	}
	for _, m := range body.Modules {
		name, _ := m["name"].(string)
		got, present := m["applies_live"]
		if !present {
			t.Errorf("%s: applies_live is absent from %v", name, m)
			continue
		}
		if got != want[name] {
			t.Errorf("%s: applies_live = %v, want %v", name, got, want[name])
		}
	}
}

// The published schema declares the field, so the SDKs and the console type it.
func TestModuleSelectionSchemaDeclaresAppliesLive(t *testing.T) {
	schemas := OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)
	sel := schemas["ModuleSelection"].(map[string]any)
	item := sel["properties"].(map[string]any)["modules"].(map[string]any)["items"].(map[string]any)
	props := item["properties"].(map[string]any)
	if _, ok := props["applies_live"]; !ok {
		t.Fatalf("ModuleSelection.modules[].applies_live is not in the schema; properties = %v", props)
	}
}

// The two ways a saved module change can fail keep their 503 codes: the console and
// the CLI branch on them.
func TestModuleSelectionKeepsItsTwo503Codes(t *testing.T) {
	s := &Server{log: slog.Default()}
	for _, c := range []struct {
		err  error
		code string
	}{
		{ErrModulesNotRecorded, "modules_not_recorded"},
		{ErrModulesRestartUnavailable, "modules_restart_unavailable"},
	} {
		rec := httptest.NewRecorder()
		s.writeError(rec, httptest.NewRequest(http.MethodPut, "/v1/console/modules", nil), c.err)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%v: status = %d, want 503", c.err, rec.Code)
		}
		if code, _ := decodeErrorBody(t, rec); code != c.code {
			t.Errorf("%v: code = %q, want %q", c.err, code, c.code)
		}
	}
}
