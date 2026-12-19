// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package chosenpw

import (
	"net/http"
	"testing"
)

func TestAfterRequestEarlyReturnsCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		method string
		path   string
		code   int
		body   map[string]any
	}{
		{name: "wrong_method", method: http.MethodGet, path: "/v1/users", code: http.StatusCreated, body: map[string]any{"id": "u-1"}},
		{name: "wrong_path", method: http.MethodPost, path: "/v1/sessions", code: http.StatusCreated, body: map[string]any{"id": "u-1"}},
		{name: "status_ok_not_created", method: http.MethodPost, path: "/v1/users", code: http.StatusOK, body: map[string]any{"id": "u-1"}},
		{name: "status_bad_request", method: http.MethodPost, path: "/v1/users", code: http.StatusBadRequest, body: map[string]any{"id": "u-1"}},
		{name: "nil_body", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, body: nil},
		{name: "missing_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, body: map[string]any{"email": "user@example.com"}},
		{name: "empty_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, body: map[string]any{"id": ""}},
		{name: "non_string_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, body: map[string]any{"id": 12345}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Passing nil store proves non-matching requests return before touching the store.
			AfterRequest(t, nil, tc.method, tc.path, tc.code, tc.body)
		})
	}
}

func TestAfterRawEarlyReturnsCoverage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		method string
		path   string
		code   int
		raw    []byte
	}{
		{name: "wrong_method_ignores_invalid_json", method: http.MethodGet, path: "/v1/users", code: http.StatusCreated, raw: []byte("{invalid")},
		{name: "wrong_path_ignores_invalid_json", method: http.MethodPost, path: "/v1/other", code: http.StatusCreated, raw: []byte("{invalid")},
		{name: "wrong_status_ignores_invalid_json", method: http.MethodPost, path: "/v1/users", code: http.StatusForbidden, raw: []byte("{invalid")},
		{name: "valid_json_missing_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, raw: []byte(`{"email":"user@example.com"}`)},
		{name: "valid_json_empty_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, raw: []byte(`{"id":""}`)},
		{name: "valid_json_numeric_id", method: http.MethodPost, path: "/v1/users", code: http.StatusCreated, raw: []byte(`{"id":42}`)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Passing nil store proves non-matching or id-less payloads return before touching the store.
			AfterRaw(t, nil, tc.method, tc.path, tc.code, tc.raw)
		})
	}
}
