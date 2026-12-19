// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

type stubRemedyCaseError struct {
	key string
}

func (e stubRemedyCaseError) Error() string      { return "stub remedy case" }
func (e stubRemedyCaseError) RemedyCase() string { return e.key }

func TestErrorBody_Coverage(t *testing.T) {
	cases := []struct {
		name        string
		code        string
		message     string
		wantRemedy  bool
		wantKey     string
		wantEdition string
		wantAction  string
	}{
		{
			name:       "code with shared remedy",
			code:       "bad_request",
			message:    "missing name",
			wantRemedy: true,
			wantKey:    "correct_and_resend",
		},
		{
			name:       "code with unique remedy",
			code:       "weak_password",
			message:    "too short",
			wantRemedy: true,
			wantKey:    "weak_password",
		},
		{
			name:       "code without remedy",
			code:       "not_found",
			message:    "missing row",
			wantRemedy: false,
		},
		{
			name:       "license_not_activated includes activation command",
			code:       "lic" + "ense_not_activated",
			message:    "activate first",
			wantRemedy: true,
			wantKey:    "lic" + "ense_not_activated",
			wantAction: license.ActivationCommand,
		},
		{
			name:        "business edition refusal includes edition and shared remedy key",
			code:        "departments_unavailable",
			message:     "needs business",
			wantRemedy:  true,
			wantKey:     "available_in_business",
			wantEdition: license.EditionBusiness,
		},
		{
			name:        "enterprise edition refusal includes enterprise edition",
			code:        "org" + "anizations_unavailable",
			message:     "needs enterprise",
			wantRemedy:  true,
			wantKey:     "org" + "anizations_unavailable",
			wantEdition: license.EditionEnterprise,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := ErrorBody(tc.code, tc.message)
			inner, ok := body["error"].(map[string]string)
			if !ok {
				t.Fatalf("error envelope type = %T, want map[string]string", body["error"])
			}
			if inner["code"] != tc.code {
				t.Fatalf("code = %q, want %q", inner["code"], tc.code)
			}
			if inner["message"] != tc.message {
				t.Fatalf("message = %q, want %q", inner["message"], tc.message)
			}
			if tc.wantRemedy {
				if inner["remedy"] == "" {
					t.Fatal("expected non-empty remedy")
				}
				if inner["remedy_key"] != tc.wantKey {
					t.Fatalf("remedy_key = %q, want %q", inner["remedy_key"], tc.wantKey)
				}
			} else {
				if _, exists := inner["remedy"]; exists {
					t.Fatalf("unexpected remedy %q", inner["remedy"])
				}
				if _, exists := inner["remedy_key"]; exists {
					t.Fatalf("unexpected remedy_key %q", inner["remedy_key"])
				}
			}
			if inner["edition"] != tc.wantEdition {
				t.Fatalf("edition = %q, want %q", inner["edition"], tc.wantEdition)
			}
			if inner["action"] != tc.wantAction {
				t.Fatalf("action = %q, want %q", inner["action"], tc.wantAction)
			}
		})
	}
}

func TestDomainClaimedBodyAndModuleErrorBody_Coverage(t *testing.T) {
	t.Run("plain error keeps base domain_claimed envelope", func(t *testing.T) {
		body := domainClaimedBody(errors.New("claimed"), "domain is already claimed")
		inner := body["error"].(map[string]string)
		if inner["code"] != "domain_claimed" {
			t.Fatalf("code = %q, want domain_claimed", inner["code"])
		}
		if _, ok := inner["domain"]; ok {
			t.Fatal("did not expect domain field for non-DomainClaimedError")
		}
	})

	t.Run("direct DomainClaimedError populates domain and holder fields", func(t *testing.T) {
		err := &auth.DomainClaimedError{
			Domain:     "example.com",
			HolderKind: auth.DomainHolderDirectory,
			HolderName: "Corp Directory",
		}
		body := domainClaimedBody(err, "claimed by Corp Directory")
		inner := body["error"].(map[string]string)
		if inner["domain"] != "example.com" {
			t.Fatalf("domain = %q, want example.com", inner["domain"])
		}
		if inner["held_by_kind"] != auth.DomainHolderDirectory {
			t.Fatalf("held_by_kind = %q, want %q", inner["held_by_kind"], auth.DomainHolderDirectory)
		}
		if inner["held_by"] != "Corp Directory" {
			t.Fatalf("held_by = %q, want Corp Directory", inner["held_by"])
		}
	})

	t.Run("wrapped DomainClaimedError omits empty holder name", func(t *testing.T) {
		err := fmt.Errorf("save failed: %w", &auth.DomainClaimedError{
			Domain:     "other.example",
			HolderKind: auth.DomainHolderOtherScope,
		})
		body := domainClaimedBody(err, "claimed in another scope")
		inner := body["error"].(map[string]string)
		if inner["domain"] != "other.example" {
			t.Fatalf("domain = %q, want other.example", inner["domain"])
		}
		if inner["held_by_kind"] != auth.DomainHolderOtherScope {
			t.Fatalf("held_by_kind = %q, want %q", inner["held_by_kind"], auth.DomainHolderOtherScope)
		}
		if _, ok := inner["held_by"]; ok {
			t.Fatal("expected empty held_by to be omitted")
		}
	})

	t.Run("ModuleErrorBody uses module_error code", func(t *testing.T) {
		body := ModuleErrorBody("beta module failed")
		inner := body["error"].(map[string]string)
		if inner["code"] != "module_error" || inner["message"] != "beta module failed" {
			t.Fatalf("unexpected ModuleErrorBody: %#v", inner)
		}
	})
}

func TestWriteStepUpPolicyUnavailable_Coverage(t *testing.T) {
	t.Run("unrelated error writes nothing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		if WriteStepUpPolicyUnavailable(rec, errors.New("other")) {
			t.Fatal("expected false for unrelated error")
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("expected empty body, got %q", rec.Body.String())
		}
	})

	t.Run("wrapped ErrStepUpPolicyUnavailable writes 503 with Retry-After", func(t *testing.T) {
		rec := httptest.NewRecorder()
		err := fmt.Errorf("gate: %w", auth.ErrStepUpPolicyUnavailable)
		if !WriteStepUpPolicyUnavailable(rec, err) {
			t.Fatal("expected true for ErrStepUpPolicyUnavailable")
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
		if got := rec.Header().Get("Retry-After"); got != "5" {
			t.Fatalf("Retry-After = %q, want 5", got)
		}
		var payload struct {
			Error map[string]string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if payload.Error["code"] != "policy_unavailable" {
			t.Fatalf("code = %q, want policy_unavailable", payload.Error["code"])
		}
		if payload.Error["message"] != auth.StepUpPolicyUnavailableSentence {
			t.Fatalf("message = %q, want %q", payload.Error["message"], auth.StepUpPolicyUnavailableSentence)
		}
	})
}

func TestRemedyKeyAndRemedyCaseOf_Coverage(t *testing.T) {
	keyCases := []struct {
		code string
		want string
	}{
		{code: "not_found", want: ""},
		{code: "unknown_code_xyz", want: ""},
		{code: "bad_request", want: "correct_and_resend"},
		{code: "invalid_request", want: "correct_and_resend"},
		{code: "business_required", want: "available_in_business"},
		{code: "step_up_required", want: "confirm_step_up"},
		{code: "exposure_requires_step_up", want: "confirm_step_up"},
		{code: "rate_limited", want: "rate_limited"},
	}
	for _, tc := range keyCases {
		if got := remedyKey(tc.code); got != tc.want {
			t.Errorf("remedyKey(%q) = %q, want %q", tc.code, got, tc.want)
		}
	}

	caseTests := []struct {
		name string
		err  error
		code string
		want string
	}{
		{
			name: "plain error",
			err:  errors.New("plain"),
			code: "role_ceiling",
			want: "",
		},
		{
			name: "matching code and case",
			err:  stubRemedyCaseError{key: auth.RoleCeilingPersonAbove},
			code: "role_ceiling",
			want: auth.RoleCeilingPersonAbove,
		},
		{
			name: "wrapped matching error",
			err:  fmt.Errorf("wrap: %w", stubRemedyCaseError{key: auth.RoleCeilingPersonAbove}),
			code: "role_ceiling",
			want: auth.RoleCeilingPersonAbove,
		},
		{
			name: "code mismatch returns empty",
			err:  stubRemedyCaseError{key: auth.RoleCeilingPersonAbove},
			code: "forbidden",
			want: "",
		},
		{
			name: "unknown case key returns empty",
			err:  stubRemedyCaseError{key: "unknown_case"},
			code: "role_ceiling",
			want: "",
		},
	}
	for _, tc := range caseTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := remedyCaseOf(tc.err, tc.code); got != tc.want {
				t.Fatalf("remedyCaseOf() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestErrorRemedyTableInvariants_Coverage(t *testing.T) {
	for code, sharedKey := range errorRemedyShared {
		if sharedKey == "" {
			t.Errorf("errorRemedyShared[%q] has empty key", code)
		}
		if errorRemedy[code] == "" {
			t.Errorf("errorRemedyShared[%q] has no non-empty entry in errorRemedy", code)
		}
	}
	for key, entry := range errorRemedyCase {
		if entry.Code == "" || entry.Remedy == "" {
			t.Errorf("errorRemedyCase[%q] must have non-empty Code and Remedy", key)
		}
		if _, ok := errorRemedy[entry.Code]; !ok {
			t.Errorf("errorRemedyCase[%q] references unknown code %q", key, entry.Code)
		}
	}
	for code, edition := range errorEdition {
		if edition == "" {
			t.Errorf("errorEdition[%q] has empty edition", code)
		}
		if _, ok := errorRemedy[code]; !ok {
			t.Errorf("errorEdition[%q] is missing from errorRemedy", code)
		}
	}
}
