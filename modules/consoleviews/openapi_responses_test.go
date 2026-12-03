// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// A tab request publishes the request it records (201) or the one already recorded for the same
// tab (200), so the licensed console reads its answer from the generated contract. The schema is
// written here because the recorder ships with Olivares AI Business; access_request_openapi_test.go
// holds it to the recorder's Go type in that build.
func TestTheTabRequestPublishesTheRequestItRecords(t *testing.T) {
	t.Parallel()
	doc, ok := (&Module{}).OperationDocumentation(http.MethodPost, "/access-requests")
	if !ok {
		t.Fatal("POST /access-requests is not documented")
	}
	if got := oastest.SuccessStatuses(doc); !slices.Equal(got, []string{"200", "201"}) {
		t.Fatalf("POST /access-requests publishes the successes %v, want [200 201]", got)
	}
	for _, status := range []string{"200", "201"} {
		body := oastest.Body(doc, status)
		properties, _ := body["properties"].(map[string]any)
		var names []string
		for name := range properties {
			names = append(names, name)
		}
		slices.Sort(names)
		if want := []string{"created_at", "feature_id", "id", "mine", "note", "requester"}; !reflect.DeepEqual(names, want) {
			t.Errorf("%s publishes %v, want %v", status, names, want)
		}
	}
}
