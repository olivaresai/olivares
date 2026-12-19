// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package scim

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
)

func TestNewErrorFieldsAndConstantsP40(t *testing.T) {
	t.Parallel()

	if ContentType != "application/scim+json" {
		t.Fatalf("ContentType = %q, want %q", ContentType, "application/scim+json")
	}
	if MsgError != "urn:ietf:params:scim:api:messages:2.0:Error" {
		t.Fatalf("MsgError = %q, want %q", MsgError, "urn:ietf:params:scim:api:messages:2.0:Error")
	}

	keywords := map[string]string{
		"invalidFilter": TypeInvalidFilter,
		"invalidSyntax": TypeInvalidSyntax,
		"invalidValue":  TypeInvalidValue,
		"invalidPath":   TypeInvalidPath,
		"noTarget":      TypeNoTarget,
		"uniqueness":    TypeUniqueness,
		"mutability":    TypeMutability,
	}
	for want, got := range keywords {
		if got != want {
			t.Errorf("scimType constant = %q, want %q", got, want)
		}
	}

	cases := []struct {
		code     int
		wantStr  string
		scimType string
		detail   string
	}{
		{http.StatusBadRequest, "400", TypeInvalidFilter, "bad filter expression"},
		{http.StatusNotFound, "404", "", "resource not found"},
		{http.StatusConflict, "409", TypeUniqueness, "userName already exists"},
		{http.StatusUnprocessableEntity, "422", TypeInvalidValue, "invalid attribute value"},
		{http.StatusInternalServerError, "500", "", "internal failure"},
	}
	for _, tc := range cases {
		errObj := NewError(tc.code, tc.scimType, tc.detail)
		if len(errObj.Schemas) != 1 || errObj.Schemas[0] != MsgError {
			t.Errorf("NewError(%d).Schemas = %v, want [%q]", tc.code, errObj.Schemas, MsgError)
		}
		if errObj.Status != tc.wantStr {
			t.Errorf("NewError(%d).Status = %q, want %q", tc.code, errObj.Status, tc.wantStr)
		}
		if errObj.ScimType != tc.scimType {
			t.Errorf("NewError(%d).ScimType = %q, want %q", tc.code, errObj.ScimType, tc.scimType)
		}
		if errObj.Detail != tc.detail {
			t.Errorf("NewError(%d).Detail = %q, want %q", tc.code, errObj.Detail, tc.detail)
		}
		if got := errObj.HTTPStatus(); got != tc.code {
			t.Errorf("NewError(%d).HTTPStatus() = %d, want %d", tc.code, got, tc.code)
		}
	}
}

func TestErrorJSONStatusIsStringAndScimTypeOmitEmptyP40(t *testing.T) {
	t.Parallel()

	withType := NewError(http.StatusConflict, TypeUniqueness, "duplicate userName")
	raw, err := json.Marshal(withType)
	if err != nil {
		t.Fatalf("json.Marshal(withType): %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(withType): %v", err)
	}
	statusVal, ok := decoded["status"].(string)
	if !ok || statusVal != "409" {
		t.Fatalf("JSON status = %#v (%T), want string %q", decoded["status"], decoded["status"], "409")
	}
	if decoded["scimType"] != TypeUniqueness {
		t.Fatalf("JSON scimType = %#v, want %q", decoded["scimType"], TypeUniqueness)
	}
	if decoded["detail"] != "duplicate userName" {
		t.Fatalf("JSON detail = %#v, want %q", decoded["detail"], "duplicate userName")
	}
	var roundTrip Error
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}
	if roundTrip.HTTPStatus() != http.StatusConflict || roundTrip.ScimType != TypeUniqueness || roundTrip.Detail != "duplicate userName" {
		t.Fatalf("round-trip mismatch: %+v", roundTrip)
	}

	withoutType := NewError(http.StatusNotFound, "", "missing user")
	rawNoType, err := json.Marshal(withoutType)
	if err != nil {
		t.Fatalf("json.Marshal(withoutType): %v", err)
	}
	var decodedNoType map[string]any
	if err := json.Unmarshal(rawNoType, &decodedNoType); err != nil {
		t.Fatalf("json.Unmarshal(withoutType): %v", err)
	}
	if _, exists := decodedNoType["scimType"]; exists {
		t.Fatalf("empty scimType must be omitted from JSON: %s", string(rawNoType))
	}
}

func TestErrorHTTPStatusValidAndInvalidFallbacksP40(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status string
		want   int
	}{
		{"ok", "200", 200},
		{"bad request", "400", 400},
		{"conflict", "409", 409},
		{"service unavailable", "503", 503},
		{"zero falls back to 500", "0", 500},
		{"empty falls back to 500", "", 500},
		{"non-numeric falls back to 500", "not-a-code", 500},
		{"padded digits fall back to 500", " 404 ", 500},
		{"negative nonzero passes through", "-1", -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := Error{Status: tc.status}
			if got := e.HTTPStatus(); got != tc.want {
				t.Fatalf("Error{Status:%q}.HTTPStatus() = %d, want %d", tc.status, got, tc.want)
			}
		})
	}
}

func TestNewErrorDoesNotShareSchemasSliceP40(t *testing.T) {
	t.Parallel()

	first := NewError(http.StatusBadRequest, TypeInvalidSyntax, "malformed json")
	second := NewError(http.StatusBadRequest, TypeInvalidPath, "bad patch path")
	first.Schemas[0] = "urn:example:mutated"

	if len(second.Schemas) != 1 || second.Schemas[0] != MsgError {
		t.Fatalf("mutating first.Schemas affected second.Schemas: %v", second.Schemas)
	}
}

func TestErrorConcurrentConstructionAndMarshalP40(t *testing.T) {
	t.Parallel()

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan string, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			code := 400 + (idx % 10)
			e := NewError(code, TypeInvalidValue, "concurrent validation error")
			if e.HTTPStatus() != code {
				errs <- "unexpected HTTPStatus"
				return
			}
			b, err := json.Marshal(e)
			if err != nil {
				errs <- err.Error()
				return
			}
			var out Error
			if err := json.Unmarshal(b, &out); err != nil {
				errs <- err.Error()
				return
			}
			if out.HTTPStatus() != code || out.ScimType != TypeInvalidValue {
				errs <- "round-trip mismatch"
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for msg := range errs {
		t.Fatal(msg)
	}
}
