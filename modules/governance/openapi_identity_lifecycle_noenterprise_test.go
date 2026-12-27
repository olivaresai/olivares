//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"strings"
	"testing"
)

// A build without Identity & Scale answers each lifecycle action on a non-human identity with 501
// (identity_noenterprise.go), and its document says so, with the text that build answers.
func TestTheIdentityLifecycleActionsPublishThe501OfABuildWithoutThem(t *testing.T) {
	for _, pattern := range []string{"/nhi/{ref}/rotate", "/nhi/{ref}/offboard", "/nhi/{ref}/offboard/finalize", "/nhi/{ref}/restore", "/nhi/{ref}/quarantine/lift"} {
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, pattern)
		entry, ok := doc.Responses["501"].(map[string]any)
		if !ok {
			t.Errorf("POST %s does not publish this build's 501", pattern)
			continue
		}
		if description, _ := entry["description"].(string); !strings.Contains(description, ErrIdentityRequiresBusiness.Error()) {
			t.Errorf("POST %s publishes the 501 %q, without the text this build answers", pattern, description)
		}
	}
}
