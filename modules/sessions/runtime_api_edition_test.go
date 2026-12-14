// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

func TestWriteRunErrPreservesLicenseActivationRefusalOverEditionRequired(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/providers", nil)
	err := fmt.Errorf("%w: %w",
		license.ErrNotActivated,
		api.NewEditionRequired(license.EditionEngineer, "shared-providers", "Shared providers"),
	)
	writeRunErr(rec, req, err)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Edition string `json:"edition"`
			Action  string `json:"action"`
		} `json:"error"`
	}
	if jerr := json.Unmarshal(rec.Body.Bytes(), &env); jerr != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), jerr)
	}
	if env.Error.Code != "license_not_activated" || env.Error.Edition != license.EditionEngineer || env.Error.Action == "" {
		t.Fatalf("error = %+v, want code=license_not_activated edition=engineer with activation action", env.Error)
	}
}
