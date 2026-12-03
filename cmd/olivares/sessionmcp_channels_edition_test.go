//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// A build without channels offers no channel or handoff tool and answers each one with the
// edition that holds it, whatever the license says.
func TestAnEditionWithoutChannelsNamesOlivaresAIEngineerForEveryChannelTool(t *testing.T) {
	if sessionChannelSurface != nil {
		t.Fatal("this build carries the channel tools")
	}
	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer} {
		e := newAutonomyEdge(t)
		e.edition = edition
		listed := toolNames(t, e.h, e.bearer)
		for _, name := range agentChannelToolNames {
			if _, ok := listed[name]; ok {
				t.Errorf("%s is offered by a build without channels (%s)", name, edition)
			}
			out, code := e.call(t, name, map[string]any{})
			if code != 0 || out["http_status"] != float64(http.StatusForbidden) {
				t.Fatalf("%s (%s) = %v %d, want the edition's 403", name, edition, out, code)
			}
			body, _ := out["body"].(map[string]any)
			refusal, _ := body["error"].(map[string]any)
			if message, _ := refusal["message"].(string); !strings.Contains(message, "Olivares AI Engineer") || refusal["code"] != "edition_required" || refusal["edition"] != license.EditionEngineer {
				t.Fatalf("%s refusal = %v", name, refusal)
			}
		}
		if len(e.routes)+len(e.launches) != 0 {
			t.Fatal("a refused channel tool reached a route")
		}
	}
}
