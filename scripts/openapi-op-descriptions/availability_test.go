// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCommunityAvailabilityDescriptions(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	m, err := compose(root)
	if err != nil {
		t.Fatal(err)
	}
	place, err := readPlacement(root)
	if err != nil {
		t.Fatal(err)
	}
	// claimed counts the routes the rows check per handler file, total the routes
	// that file declares a handler for: a route no row names must fail the test, not
	// go unchecked.
	claimed, total := map[string]int{}, map[string]int{}
	for _, tc := range []struct {
		// source is the file that declares the handler, not the one that registers the
		// route: the review-quality route is registered in approval_reviewquality_noenterprise.go
		// and answers with the businessRequired declared in emergency_noenterprise.go.
		pkg, source, description string
		// route, when set, keeps only the routes under this pattern: one handler file
		// can answer for the seams of several Business capabilities.
		route string
		count int
	}{
		// deploy is withheld whole: the Community build links no deploy
		// module, and its registry placeholder refuses the namespace, so no row checks it here.
		// finops is withheld whole: the Community build links no finops module, so
		// no row checks its stand-in here; the licensed table reads scripts/openapi-op-catalog-licensed.tsv.
		{"governance", "emergency_noenterprise.go", "Returns HTTP 403 with edition_required because break-glass access requires Olivares AI Business; no break-glass action is performed.", "/breakglass", 7},
		{"governance", "emergency_noenterprise.go", "Returns HTTP 403 with edition_required because approval review quality requires Olivares AI Business; no report is produced.", "/approvals/review-quality", 1},
		// Shared vaults answer with the same businessRequired (shared_vaults_noenterprise.go):
		// the list, the create, the shares and their candidates.
		{"governance", "emergency_noenterprise.go", "Returns HTTP 403 with edition_required because shared vaults require Olivares AI Business; no vault or share is read or changed.", "/vaults", 6},
		// redteam is withheld whole: the Community build links no red team module,
		// and its registry placeholder keeps the module's refusal, so no row checks its stand-in here.
		// security is withheld whole: the Community build links no security
		// module, so no row checks its forensic export stand-in here.
		// A build without the licensed code composes the observability stand-in
		// (cmd/olivares/observability_standin_noenterprise.go), not this module: the export
		// route answers the edition refusal of local tracing (V12, Engineer), and this file's
		// 501 is never served.
		{"observability", "export_community.go", "Answers a route of local tracing, which this build does not carry, with the edition refusal of the module's placement.", "", 1},
		// posture-export is withheld whole: its registry placeholder keeps the
		// module's refusal; the licensed table reads scripts/openapi-op-catalog-licensed.tsv.
		{"sessions", "channels_noenterprise.go", "Returns HTTP 403 with edition_required because channels, the inbox, handoffs, decision requests and protocol bindings are part of Olivares AI Engineer; nothing is read or changed.", "", 28},
		// The list of work items and the read of one are refused too: a Community build does not
		// carry the code that reads stored work items, nor their session attachments.
		{"sessions", "workitems_noenterprise.go", "Returns HTTP 403 with edition_required because work items, their decisions and leases are part of Olivares AI Engineer; nothing is read or changed.", "", 30},
		// Session templates and the usage page (U2) are Engineer: a Community build does not
		// carry their code and refuses every route of them, the reads included.
		{"sessions", "edition_templates_noenterprise.go", "Returns HTTP 403 with edition_required because session templates are part of Olivares AI Engineer; no template is read or changed.", "", 8},
		{"sessions", "bridge_noenterprise.go", "Returns HTTP 403 with edition_required because bidirectional thread bridges are part of Olivares AI Engineer; nothing is read or changed.", "", 8},
		{"sessions", "edition_usage_noenterprise.go", "Returns HTTP 403 with edition_required because the usage page is part of Olivares AI Engineer; nothing is read.", "", 3},
	} {
		name := tc.pkg
		if tc.route != "" {
			name += strings.ReplaceAll(tc.route, "/", "_")
		}
		t.Run(name, func(t *testing.T) {
			routes, err := routesInPackage(filepath.Join(root, modulesDirRel, tc.pkg), root)
			if err != nil {
				t.Fatal(err)
			}
			file := tc.pkg + "/" + tc.source
			count, inFile := 0, 0
			for _, route := range routes {
				if !strings.HasPrefix(route.handlerPos, filepath.Join(modulesDirRel, tc.pkg, tc.source)+":") {
					continue
				}
				inFile++
				if tc.route != "" && route.pattern != tc.route && !strings.HasPrefix(route.pattern, tc.route+"/") {
					continue
				}
				count++
				t.Run(route.key(), func(t *testing.T) {
					if got := m.entries[route.key()].description; got != tc.description {
						t.Errorf("composed description = %q, want %q", got, tc.description)
					}
					// The Community documents describe only what the Community build serves: an
					// operation its placement leaves out is absent from them, and the composed
					// description above is what the licensed documents carry.
					if m.withheld[route.key()] {
						if place.community(route.key()) {
							t.Errorf("the Community documents leave out %s, which the placement keeps in Community", route.key())
						}
						if got, published := m.published[route.key()]; published && got != "" {
							t.Errorf("published description = %q, want the operation absent from the Community documents", got)
						}
						return
					}
					if got := m.published[route.key()]; got != tc.description {
						t.Errorf("published description = %q, want %q", got, tc.description)
					}
				})
			}
			total[file] = inFile
			claimed[file] += count
			if count != tc.count {
				t.Errorf("got %d availability registrations, want %d", count, tc.count)
			}
		})
	}
	for file, n := range total {
		if claimed[file] != n {
			t.Errorf("%s declares the handler of %d routes and the rows check %d: every one needs a row", file, n, claimed[file])
		}
	}
}
