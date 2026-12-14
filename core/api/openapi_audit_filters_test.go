// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"slices"
	"testing"
)

// The audit list operations and the export publish every filter their handler reads
// (parseAuditFilters), and the export its range and its CSV answer: a generated client, the
// console's included, can then send what the engine answers.
func TestTheAuditReadsPublishEveryFilterTheyRead(t *testing.T) {
	paths := buildOpenAPI()["paths"].(map[string]any)
	names := func(path string) []string {
		var out []string
		for _, p := range paths[path].(map[string]any)["get"].(map[string]any)["parameters"].([]any) {
			param := p.(map[string]any)
			if param["in"] == "query" {
				out = append(out, param["name"].(string))
			}
		}
		return out
	}
	filters := []string{"since", "until", "actor", "action", "target_kind", "target_id", "q", "exclude_internal"}
	for path, more := range map[string][]string{
		"/v1/audit":        {"from", "limit", "exclude_action", "tool", "folder", "order"},
		"/v1/audit/system": {"from", "limit", "exclude_action", "order"},
		"/v1/audit/export": {"format", "from", "to", "tool", "folder"},
	} {
		got := names(path)
		for _, want := range append(slices.Clone(filters), more...) {
			if !slices.Contains(got, want) {
				t.Errorf("GET %s does not publish %q, which its handler reads (published: %v)", path, want, got)
			}
		}
	}
	content := paths["/v1/audit/export"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	for _, ct := range []string{"text/plain", "application/x-ndjson", "text/csv"} {
		if _, ok := content[ct]; !ok {
			t.Errorf("GET /v1/audit/export does not publish its %s answer", ct)
		}
	}
}
