// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// TestAnAddonRefusalNamesItsEditionAndCapability: an add-on refusal answers, on core/api's
// writer and on the module envelope alike, the published 403 addon_requires_license, and adds
// the edition that includes the add-on (error.edition), the add-on (error.capability, absent
// when the refusal names none) and the sentence naming both. A wrapped refusal answers the same.
func TestAnAddonRefusalNamesItsEditionAndCapability(t *testing.T) {
	const unaffected = " Reading, verifying and exporting your data are unaffected."
	type answer struct{ edition, capability, message string }
	for _, c := range []struct {
		name string
		err  error
		want answer
	}{
		{"an add-on and its operation", license.AddonRequired("compliance-packs", "compliance.depth.export"), answer{
			license.EditionBusiness, "compliance-packs",
			"compliance.depth.export (the compliance-packs add-on) is part of Olivares AI Business." + unaffected,
		}},
		{"an add-on alone", license.AddonRequired("compliance-packs", ""), answer{
			license.EditionBusiness, "compliance-packs",
			"The compliance-packs add-on is part of Olivares AI Business." + unaffected,
		}},
		{"an add-on in Enterprise", license.AddonRequiredIn(license.EditionEnterprise, "x", "y"), answer{
			license.EditionEnterprise, "x", "y (the x add-on) is part of Olivares AI Enterprise." + unaffected,
		}},
		{"an add-on in Engineer", license.AddonRequiredIn(license.EditionEngineer, "x", "y"), answer{
			license.EditionEngineer, "x", "y (the x add-on) is part of Olivares AI Engineer." + unaffected,
		}},
		{"the bare sentinel", license.ErrAddonRequiresLicense, answer{
			license.EditionBusiness, "", "This operation is part of Olivares AI Business." + unaffected,
		}},
	} {
		for _, err := range []error{c.err, fmt.Errorf("handler: %w", c.err)} {
			t.Run(c.name+"/"+err.Error(), func(t *testing.T) {
				if status, code := statusFor(err); status != http.StatusForbidden || code != "addon_requires_license" {
					t.Fatalf("statusFor = %d %q, want 403 addon_requires_license", status, code)
				}

				s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
				rec := httptest.NewRecorder()
				s.writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
				var rest struct {
					Error map[string]string `json:"error"`
				}
				if jerr := json.Unmarshal(rec.Body.Bytes(), &rest); jerr != nil {
					t.Fatalf("writeError wrote %s: %v", rec.Body.String(), jerr)
				}
				status, body, ok := StoreErrorBody(err)
				module, _ := body["error"].(map[string]string)
				if !ok || status != http.StatusForbidden {
					t.Fatalf("StoreErrorBody = %d %v %v, want 403", status, body, ok)
				}

				for writer, got := range map[string]struct {
					status int
					e      map[string]string
				}{"writeError": {rec.Code, rest.Error}, "StoreErrorBody": {status, module}} {
					capability, hasCapability := got.e["capability"]
					if got.status != http.StatusForbidden || got.e["code"] != "addon_requires_license" ||
						got.e["edition"] != c.want.edition || capability != c.want.capability ||
						hasCapability != (c.want.capability != "") || got.e["message"] != c.want.message {
						t.Errorf("%s = %d %v, want 403 addon_requires_license with %+v", writer, got.status, got.e, c.want)
					}
					if got.e["remedy"] != errorRemedy["addon_requires_license"] {
						t.Errorf("%s remedy = %q, want the code's %q", writer, got.e["remedy"], errorRemedy["addon_requires_license"])
					}
				}

				// A module that writes the code itself answers the same body.
				if own := AddonRefusalBody(err)["error"].(map[string]string); fmt.Sprint(own) != fmt.Sprint(module) {
					t.Errorf("AddonRefusalBody = %v, want StoreErrorBody's %v", own, module)
				}
			})
		}
	}
}
