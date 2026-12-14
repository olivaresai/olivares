// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A refused target request names the field to change: the code stays
// invalid_request and the status 400, the message says which field is missing
// or wrong.
func TestATargetRefusalNamesTheField(t *testing.T) {
	h := newHarness(t)
	create := handlerFor(t, h.m, http.MethodPost, "/targets")
	update := handlerFor(t, h.m, http.MethodPut, "/targets/{id}")
	ws := h.ws.String()
	for _, tc := range []struct {
		name, id, field string
		route           string
		body            map[string]any
	}{
		{"empty create", "", "workspace_id", "create", map[string]any{}},
		{"folder only", "", "credential_binding_id", "create", map[string]any{"workspace_id": ws}},
		{"no repository", "", "repository_binding_id", "create", map[string]any{"workspace_id": ws, "credential_binding_id": "cb1"}},
		{"no prefix", "", "push_prefix", "create", map[string]any{"workspace_id": ws, "credential_binding_id": "cb1", "repository_binding_id": "rb1"}},
		{"prefix without slash", "", "push_prefix", "create", map[string]any{"workspace_id": ws, "credential_binding_id": "cb1", "repository_binding_id": "rb1", "push_prefix": "olivares"}},
		{"bad merge base", "", "merge_bases", "create", map[string]any{"workspace_id": ws, "credential_binding_id": "cb1", "repository_binding_id": "rb1", "push_prefix": "olivares/", "merge_bases": []string{"ma..in"}}},
		{"update without prefix", h.target.ID.String(), "push_prefix", "update", map[string]any{"expected_version": h.target.Version}},
	} {
		handler := create
		if tc.route == "update" {
			handler = update
		}
		rec := call(handler, h.admin(), map[string]string{"create": http.MethodPost, "update": http.MethodPut}[tc.route], tc.id, tc.body)
		var body struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v %s", tc.name, err, rec.Body.String())
		}
		if rec.Code != http.StatusBadRequest || body.Error.Code != "invalid_request" {
			t.Errorf("%s: %d %s, want 400 invalid_request", tc.name, rec.Code, rec.Body.String())
		}
		if !strings.HasPrefix(body.Error.Message, tc.field+" ") {
			t.Errorf("%s: message %q does not name %s", tc.name, body.Error.Message, tc.field)
		}
	}
}
