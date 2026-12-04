// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// A choice inside a route its edition opens, refused by the handler or the edition port that
// reads it (a connection or the member role below Business, EDITIONS.md rule 2.5), answers as
// the route gate's edition refusal does: 403 edition_required with the edition, the
// capability and the sentence that names the edition. core/api's own writer and the module
// family's (StoreErrorBody, which the sessions module's writers end in) answered it 500
// "internal error". A refusal the activation alone causes keeps license_not_activated, and an
// edition refusal goes before the add-on one.
func TestAnEditionRefusalFromAHandlerAnswersAsTheRouteGateDoes(t *testing.T) {
	refusal := NewEditionRequired(license.EditionBusiness, "connections", "A connection to the organization's machines")
	want, _ := json.Marshal(EditionRefusalBody(refusal))
	for name, err := range map[string]error{
		"bare":                    refusal,
		"wrapped":                 fmt.Errorf("granting the connection: %w", refusal),
		"with the add-on refusal": fmt.Errorf("%w: %w", license.ErrAddonRequiresLicense, refusal),
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusForbidden || got != string(want) {
				t.Errorf("writeError = %d %s, want 403 %s", rec.Code, got, want)
			}
			status, body, ok := StoreErrorBody(err)
			if got, _ := json.Marshal(body); !ok || status != http.StatusForbidden || string(got) != string(want) {
				t.Errorf("StoreErrorBody = %d %s ok=%v, want 403 %s", status, got, ok, want)
			}
			if status, msg, ok := StoreErrorStatus(err); !ok || status != http.StatusForbidden || msg != refusal.Error() {
				t.Errorf("StoreErrorStatus = %d %q ok=%v, want 403 %q", status, msg, ok, refusal.Error())
			}
		})
	}

	notActivated := fmt.Errorf("%w: %w", license.ErrNotActivated, refusal)
	if status, code := statusFor(notActivated); status != http.StatusForbidden || code != "license_not_activated" {
		t.Errorf("statusFor(not activated over an edition refusal) = %d %q, want 403 license_not_activated", status, code)
	}
	if status, body, _ := StoreErrorBody(notActivated); status != http.StatusForbidden || body["error"].(map[string]string)["code"] != "license_not_activated" {
		t.Errorf("StoreErrorBody(not activated over an edition refusal) = %d %v, want 403 license_not_activated", status, body)
	}
}

// A refusal the license's state causes (not activated on this server, not renewed, renewal
// refused) names what it refused, as the route gate's does: the edition and the capability of
// an edition refusal, or of an add-on gate's refusal (an add-on is Business, as
// addon_requires_license says, and its capability is the key EDITIONS.md gives it, `ent:` and
// the add-on). core/api's writer and the module family's dropped both, so a pending license
// refused an approval policy that changes the approval count without naming Business.
func TestALicenseStateRefusalNamesWhatItRefused(t *testing.T) {
	placed := NewEditionRequired(license.EditionBusiness, "connections", "A connection to the organization's machines")
	addon := license.AddonRequired("approval-policies", "author-policy")
	for _, state := range []struct {
		code     string
		sentinel error
	}{
		{"license_not_activated", license.ErrNotActivated},
		{"license_not_renewed", license.ErrNotRenewed},
		{"license_renewal_refused", license.ErrRenewalRefused},
	} {
		for name, c := range map[string]struct {
			err        error
			capability string
		}{
			"over an edition refusal": {fmt.Errorf("%w: %w", state.sentinel, placed), "connections"},
			"over an add-on refusal":  {fmt.Errorf("%w: %w", state.sentinel, addon), "ent:approval-policies"},
		} {
			t.Run(state.code+" "+name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), c.err)
				var written struct{ Error map[string]string }
				if err := json.Unmarshal(rec.Body.Bytes(), &written); err != nil {
					t.Fatalf("writeError body %q: %v", rec.Body.String(), err)
				}
				_, body, _ := StoreErrorBody(c.err)
				for who, e := range map[string]map[string]string{"writeError": written.Error, "StoreErrorBody": body["error"].(map[string]string)} {
					if e["code"] != state.code || e["edition"] != license.EditionBusiness || e["capability"] != c.capability {
						t.Errorf("%s = %v; want code %s, edition %s, capability %s", who, e, state.code, license.EditionBusiness, c.capability)
					}
				}
			})
		}
	}
}
