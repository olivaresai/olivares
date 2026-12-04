// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/internal/oastest"
)

// A build without the work kernel publishes, for each work command, what every answer carries
// whatever its mode: the three verdicts, closed, with the durable code and the plan hash. The
// console reads the verdict of a work command from here.
func TestTheWorkCommandsPublishTheVerdictOfEveryAnswer(t *testing.T) {
	doc := api.ModuleOpenAPIDocument([]api.Module{New()})
	var paths map[string]any
	raw, err := json.Marshal(doc["paths"])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &paths); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		statuses     []string
	}{
		{method: "post", path: "/v1/m/sessions/work-items", statuses: []string{"200"}},
		{method: "patch", path: "/v1/m/sessions/work-items/{id}", statuses: []string{"200"}},
		{method: "post", path: "/v1/m/sessions/work-items/{id}/transitions", statuses: []string{"200"}},
		{method: "post", path: "/v1/m/sessions/work-items/{id}/lease/acquire", statuses: []string{"200"}},
		{method: "post", path: "/v1/m/sessions/decisions", statuses: []string{"200"}},
		{method: "post", path: "/v1/m/sessions/work-events/{event_id}/replay", statuses: []string{"200", "202"}},
	} {
		op := oastest.PathOp(t, paths, tc.method, tc.path)
		responses := oastest.Map(t, op["responses"], tc.path+" responses")
		var successes []string
		for status := range responses {
			if status[0] == '2' {
				successes = append(successes, status)
			}
		}
		slices.Sort(successes)
		if !slices.Equal(successes, tc.statuses) {
			t.Errorf("%s %s publishes the successes %v, want %v", tc.method, tc.path, successes, tc.statuses)
		}
		for _, status := range tc.statuses {
			response := oastest.Map(t, responses[status], tc.path+" "+status)
			content := oastest.Map(t, response["content"], tc.path+" "+status+" content")
			media := oastest.Map(t, content["application/json"], tc.path+" "+status+" media")
			schema := oastest.Map(t, media["schema"], tc.path+" "+status+" schema")
			if got := oastest.Strings(schema["required"]); !slices.Equal(got, []string{"code", "plan_hash", "verdict"}) {
				t.Errorf("%s %s %s requires %v, want code, plan_hash and verdict", tc.method, tc.path, status, got)
			}
			properties := oastest.Map(t, schema["properties"], tc.path+" "+status+" properties")
			verdict := oastest.Map(t, properties["verdict"], tc.path+" "+status+" verdict")
			if got := oastest.Strings(verdict["enum"]); !slices.Equal(got, []string{"LIMPIO", "NO_HE_PODIDO_MIRAR", "ROTO"}) {
				t.Errorf("%s %s %s publishes the verdicts %v, want the three", tc.method, tc.path, status, got)
			}
		}
	}
}
