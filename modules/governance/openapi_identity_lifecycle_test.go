// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// Each lifecycle action on a non-human identity publishes, in every build, its outcome for the
// successes of the Olivares AI Business build (200 ran, 202 waiting for approval), so the licensed
// console reads the outcome from the generated contract, and the 502 of a source that did not do its
// part. Which build publishes a 501 is the tagged pair's
// (openapi_identity_lifecycle_noenterprise_test.go, nhi_openapi_test.go).
func TestTheIdentityLifecycleActionsPublishTheirOutcome(t *testing.T) {
	for _, action := range []struct {
		pattern   string
		successes []string
		source    bool
	}{
		{"/nhi/{ref}/rotate", []string{"200", "202"}, true},
		{"/nhi/{ref}/offboard", []string{"200", "202"}, true},
		{"/nhi/{ref}/offboard/finalize", []string{"200", "202"}, true},
		{"/nhi/{ref}/restore", []string{"200"}, true},
		{"/nhi/{ref}/quarantine/lift", []string{"200"}, false},
	} {
		pattern := action.pattern
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, pattern)
		if got := oastest.SuccessStatuses(doc); !slices.Equal(got, action.successes) {
			t.Errorf("POST %s publishes the successes %v, want %v", pattern, got, action.successes)
		}
		for _, status := range action.successes {
			properties, _ := oastest.Body(doc, status)["properties"].(map[string]any)
			var names []string
			for name := range properties {
				names = append(names, name)
			}
			slices.Sort(names)
			if want := []string{"approval_ref", "at_source", "detail", "new_credential_ref", "new_secret", "status"}; !reflect.DeepEqual(names, want) {
				t.Errorf("POST %s %s publishes %v, want %v", pattern, status, names, want)
			}
		}
		if _, asks := doc.Responses["502"]; asks != action.source {
			t.Errorf("POST %s publishes the 502 of a source that did not do its part: %v, want %v", pattern, asks, action.source)
		}
	}
}

// Registering an agent identity answers 201 when it creates the lifecycle row and 200 when it promotes an
// identity the roster already held, both without a body: the Business handler writes only the status.
// The contract published a JSON object for 200 and no 201, so the console typed the answer by hand.
func TestRegisteringAnAgentPublishesItsBodylessAnswers(t *testing.T) {
	doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, "/agents")
	if got := oastest.SuccessStatuses(doc); !slices.Equal(got, []string{"200", "201"}) {
		t.Fatalf("POST /agents publishes the successes %v, want [200 201]", got)
	}
	for _, status := range []string{"200", "201"} {
		if body := oastest.Body(doc, status); body != nil {
			t.Errorf("POST /agents %s publishes the JSON body %v, want none", status, body)
		}
	}
}
