// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// A client generated from the published document can send only what the document lists: a
// folder's files could not be read, written, made or deleted with it, because their path
// was named in the description and not among the parameters.
func TestRoutesPublishTheQueryParametersTheyRead(t *testing.T) {
	for _, tc := range []struct {
		route string
		// required, then optional.
		required, optional []string
	}{
		{"GET /workspaces/{ref}/files", nil, []string{"path", "limit", "cursor"}},
		{"DELETE /workspaces/{ref}/files", []string{"path"}, []string{"recursive"}},
		{"GET /workspaces/{ref}/files/stat", nil, []string{"path"}},
		{"GET /workspaces/{ref}/files/raw", []string{"path"}, []string{"rev"}},
		{"PUT /workspaces/{ref}/files/raw", []string{"path"}, []string{"documents"}},
		{"GET /workspaces/{ref}/files/archive", []string{"path"}, nil},
		{"POST /workspaces/{ref}/files/dir", []string{"path"}, nil},
		{"GET /workspaces/{ref}/git-trust", nil, []string{"path"}},
		{"DELETE /workspaces/{ref}/git-trust", nil, []string{"path"}},
		{"GET /runs/{ref}/git-trust", nil, []string{"path"}},
		{"DELETE /runs/{ref}/git-trust", nil, []string{"path"}},
		{"GET /runs/{ref}/diff/file", []string{"path"}, nil},
		{"GET /runs/{ref}/changes/file", []string{"path"}, []string{"rev", "turn", "side"}},
		{"POST /runs/{ref}/queue/{id}/steer", nil, []string{"interrupt"}},
		{"GET /stream", nil, []string{"ref", "live_ref", "run_ref"}},
		{"GET /source-items", []string{"url", "workspace_ref"}, nil},
		{"DELETE /network-folders/{name}", nil, []string{"force", "keep_workspace", "host_handled"}},
		{"POST /providers/{ref}/test", nil, []string{"deep"}},
		{"GET /runs", nil, []string{"state", "provider_profile_ref", "live_ref", "claude_session_id"}},
		{"GET /workspaces", nil, []string{"root_path", "state"}},
		{"GET /provider-profiles", nil, []string{"state", "limit", "cursor"}},
		{"GET /provider-accounts", nil, []string{"environment", "driver", "state", "limit", "cursor"}},
		{"GET /templates", nil, []string{"builtin", "include_archived", "missions", "limit", "cursor"}},
		{"GET /schedules", nil, []string{"owner", "limit", "cursor"}},
		{"GET /schedules/{id}/runs", nil, []string{"limit"}},
		{"GET /bridges", nil, []string{"owner", "limit", "cursor"}},
		{"GET /bridges/{id}/events", nil, []string{"limit", "cursor"}},
	} {
		method, pattern, _ := strings.Cut(tc.route, " ")
		doc := sessionsParameters(method, pattern)
		for _, name := range append(slices.Clone(tc.required), tc.optional...) {
			at := slices.IndexFunc(doc, func(p map[string]any) bool { return p["name"] == name && p["in"] == "query" })
			if at < 0 {
				t.Errorf("%s does not publish its query parameter %s", tc.route, name)
				continue
			}
			if want := slices.Contains(tc.required, name); (doc[at]["required"] == true) != want {
				t.Errorf("%s publishes %s with required=%v, want %v", tc.route, name, doc[at]["required"], want)
			}
		}
	}
	if doc := sessionsParameters(http.MethodGet, "/workspaces/{ref}/files/archive"); doc[0]["schema"].(map[string]any)["type"] != "array" {
		t.Error("the archive's path is repeatable, so it is published as a list")
	}
}
