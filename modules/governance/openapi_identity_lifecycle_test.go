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

// Each lifecycle action on a non-human identity publishes, in every build, its outcome for the two
// successes of the Olivares AI Business build (200 ran, 202 waiting for approval), so the licensed
// console reads the outcome from the generated contract. Which build publishes a 501 is the tagged
// pair's (openapi_identity_lifecycle_noenterprise_test.go, nhi_openapi_test.go).
func TestTheIdentityLifecycleActionsPublishTheirOutcome(t *testing.T) {
	for _, pattern := range []string{"/nhi/{ref}/rotate", "/nhi/{ref}/offboard", "/nhi/{ref}/offboard/finalize"} {
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, pattern)
		if got := oastest.SuccessStatuses(doc); !slices.Equal(got, []string{"200", "202"}) {
			t.Errorf("POST %s publishes the successes %v, want [200 202]", pattern, got)
		}
		for _, status := range []string{"200", "202"} {
			properties, _ := oastest.Body(doc, status)["properties"].(map[string]any)
			var names []string
			for name := range properties {
				names = append(names, name)
			}
			slices.Sort(names)
			if want := []string{"approval_ref", "detail", "new_credential_ref", "new_secret", "status"}; !reflect.DeepEqual(names, want) {
				t.Errorf("POST %s %s publishes %v, want %v", pattern, status, names, want)
			}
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
