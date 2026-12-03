// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package agenttoolsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/license"
)

func TestCommunityDeclaredToolInstallerErrorAnswersEditionRequired(t *testing.T) {
	rec := httptest.NewRecorder()
	installerError(rec, toolinstall.DeclaredToolRefusal())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			Edition    string `json:"edition"`
			Capability string `json:"capability"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v (%s)", err, rec.Body.String())
	}
	if body.Error.Code != "edition_required" {
		t.Fatalf("code = %q, want edition_required", body.Error.Code)
	}
	if body.Error.Edition != license.EditionBusiness {
		t.Fatalf("edition = %q, want %q", body.Error.Edition, license.EditionBusiness)
	}
	if body.Error.Capability != "catalog" {
		t.Fatalf("capability = %q, want catalog", body.Error.Capability)
	}
	if !strings.Contains(body.Error.Message, "Olivares AI Business") {
		t.Fatalf("message = %q, want Olivares AI Business", body.Error.Message)
	}
}
