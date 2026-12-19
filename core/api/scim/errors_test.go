// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package scim

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestConstants(t *testing.T) {
	if ContentType != "application/scim+json" {
		t.Fatalf("ContentType = %q, want %q", ContentType, "application/scim+json")
	}
	if MsgError != "urn:ietf:params:scim:api:messages:2.0:Error" {
		t.Fatalf("MsgError = %q, want %q", MsgError, "urn:ietf:params:scim:api:messages:2.0:Error")
	}

	keywords := []struct {
		name string
		got  string
		want string
	}{
		{"TypeInvalidFilter", TypeInvalidFilter, "invalidFilter"},
		{"TypeInvalidSyntax", TypeInvalidSyntax, "invalidSyntax"},
		{"TypeInvalidValue", TypeInvalidValue, "invalidValue"},
		{"TypeInvalidPath", TypeInvalidPath, "invalidPath"},
		{"TypeNoTarget", TypeNoTarget, "noTarget"},
		{"TypeUniqueness", TypeUniqueness, "uniqueness"},
		{"TypeMutability", TypeMutability, "mutability"},
	}
	for _, tc := range keywords {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestNewError(t *testing.T) {
	cases := []struct {
		name       string
		httpStatus int
		scimType   string
		detail     string
		wantStatus string
	}{
		{
			name:       "bad request invalid filter",
			httpStatus: http.StatusBadRequest,
			scimType:   TypeInvalidFilter,
			detail:     "unsupported filter operator",
			wantStatus: "400",
		},
		{
			name:       "bad request invalid syntax",
			httpStatus: http.StatusBadRequest,
			scimType:   TypeInvalidSyntax,
			detail:     "malformed JSON payload",
			wantStatus: "400",
		},
		{
			name:       "bad request invalid value",
			httpStatus: http.StatusBadRequest,
			scimType:   TypeInvalidValue,
			detail:     "missing required userName",
			wantStatus: "400",
		},
		{
			name:       "bad request invalid path",
			httpStatus: http.StatusBadRequest,
			scimType:   TypeInvalidPath,
			detail:     "unknown attribute path",
			wantStatus: "400",
		},
		{
			name:       "not found no target",
			httpStatus: http.StatusNotFound,
			scimType:   TypeNoTarget,
			detail:     "resource does not exist",
			wantStatus: "404",
		},
		{
			name:       "conflict uniqueness",
			httpStatus: http.StatusConflict,
			scimType:   TypeUniqueness,
			detail:     "userName already exists",
			wantStatus: "409",
		},
		{
			name:       "bad request mutability",
			httpStatus: http.StatusBadRequest,
			scimType:   TypeMutability,
			detail:     "attribute is immutable",
			wantStatus: "400",
		},
		{
			name:       "not implemented without scimType",
			httpStatus: http.StatusNotImplemented,
			scimType:   "",
			detail:     "SCIM endpoint requires Business edition",
			wantStatus: "501",
		},
		{
			name:       "zero status",
			httpStatus: 0,
			scimType:   "",
			detail:     "unspecified status",
			wantStatus: "0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NewError(tc.httpStatus, tc.scimType, tc.detail)
			if !slices.Equal(got.Schemas, []string{MsgError}) {
				t.Errorf("Schemas = %v, want [%q]", got.Schemas, MsgError)
			}
			if got.Status != tc.wantStatus {
				t.Errorf("Status = %q, want %q", got.Status, tc.wantStatus)
			}
			if got.ScimType != tc.scimType {
				t.Errorf("ScimType = %q, want %q", got.ScimType, tc.scimType)
			}
			if got.Detail != tc.detail {
				t.Errorf("Detail = %q, want %q", got.Detail, tc.detail)
			}
		})
	}
}

func TestErrorJSONSerialization(t *testing.T) {
	cases := []struct {
		name         string
		err          Error
		wantScimType bool
	}{
		{
			name:         "with scimType",
			err:          NewError(http.StatusConflict, TypeUniqueness, "duplicate userName"),
			wantScimType: true,
		},
		{
			name:         "without scimType omits field",
			err:          NewError(http.StatusForbidden, "", "forbidden"),
			wantScimType: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.err)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("json.Unmarshal into map: %v", err)
			}

			// RFC 7644 §3.12 requires status to be a JSON string, never a JSON number.
			statusVal, ok := m["status"].(string)
			if !ok {
				t.Fatalf("status JSON value has type %T (%v), want string", m["status"], m["status"])
			}
			if statusVal != tc.err.Status {
				t.Errorf("status = %q, want %q", statusVal, tc.err.Status)
			}
			if !strings.Contains(string(raw), `"status":"`+tc.err.Status+`"`) {
				t.Errorf("raw JSON %s does not encode status as a string", raw)
			}

			_, hasScimType := m["scimType"]
			if hasScimType != tc.wantScimType {
				t.Errorf("has scimType key = %v, want %v (raw: %s)", hasScimType, tc.wantScimType, raw)
			}

			var roundTrip Error
			if err := json.Unmarshal(raw, &roundTrip); err != nil {
				t.Fatalf("json.Unmarshal into Error: %v", err)
			}
			if !slices.Equal(roundTrip.Schemas, tc.err.Schemas) ||
				roundTrip.Detail != tc.err.Detail ||
				roundTrip.Status != tc.err.Status ||
				roundTrip.ScimType != tc.err.ScimType {
				t.Errorf("round-trip mismatch: got %+v, want %+v", roundTrip, tc.err)
			}
		})
	}
}

func TestErrorHTTPStatus(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   int
	}{
		{name: "200", status: "200", want: http.StatusOK},
		{name: "400", status: "400", want: http.StatusBadRequest},
		{name: "404", status: "404", want: http.StatusNotFound},
		{name: "409", status: "409", want: http.StatusConflict},
		{name: "501", status: "501", want: http.StatusNotImplemented},
		{name: "empty defaults to 500", status: "", want: http.StatusInternalServerError},
		{name: "zero defaults to 500", status: "0", want: http.StatusInternalServerError},
		{name: "non-numeric defaults to 500", status: "not-a-status", want: http.StatusInternalServerError},
		{name: "whitespace padded defaults to 500", status: " 400 ", want: http.StatusInternalServerError},
		{name: "negative passes through", status: "-1", want: -1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := Error{Status: tc.status}
			if got := e.HTTPStatus(); got != tc.want {
				t.Errorf("Error{Status: %q}.HTTPStatus() = %d, want %d", tc.status, got, tc.want)
			}
		})
	}
}
