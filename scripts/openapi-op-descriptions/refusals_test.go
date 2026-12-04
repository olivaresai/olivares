// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// pendingPlacement are the families the Community build registers only to refuse whose
// placement needs a row of section 3.15 of EDITIONS.md that the owner has not written yet
// (rows are governed text). A key with a space names one operation; any other names a path
// and everything under it. When a family is placed, its operations leave the Community
// documents and its entry must leave this list.
var pendingPlacement = map[string]string{
	"/v1/m/governance/approvals/review-quality": "no row of EDITIONS section 3 names approval review quality",
	"/v1/m/governance/rbac/permission-groups":   "R20, permission groups (Business)",
}

func pendingKey(op string) (string, bool) {
	_, path, _ := strings.Cut(op, " ")
	for key := range pendingPlacement {
		if key == op {
			return key, true
		}
		if !strings.Contains(key, " ") && (path == key || strings.HasPrefix(path, key+"/")) {
			return key, true
		}
	}
	return "", false
}

// TestCommunityDocumentsCarryNoRefusalOnlyRoute fails when the Community documents describe
// an operation the Community build registers only to refuse (a `!enterprise` handler twin
// that answers 403 or 501 and nothing else), unless it reads or removes what is stored under
// a family placed with reads below, or its family waits for its placement row.
func TestCommunityDocumentsCarryNoRefusalOnlyRoute(t *testing.T) {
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
	routes, err := enumerateModuleRoutes(root)
	if err != nil {
		t.Fatal(err)
	}
	refusing, used := 0, map[string]bool{}
	var leaks []string
	for _, r := range routes {
		if !r.refuses {
			continue
		}
		refusing++
		k := r.key()
		if m.withheld[k] {
			continue // the Community documents leave it out
		}
		if place.storedRead(k) {
			continue // a stored read or removal, which every edition keeps
		}
		if key, ok := pendingKey(k); ok {
			used[key] = true
			continue
		}
		leaks = append(leaks, k+" ("+r.where()+")")
	}
	if refusing < 40 {
		t.Fatalf("found %d routes the Community build only refuses: the classifier reads no twin", refusing)
	}
	sort.Strings(leaks)
	for _, leak := range leaks {
		t.Errorf("the Community documents describe %s, which the Community build only refuses: place its family in core/api/edition_routes.go (with its row in EDITIONS 3.15)", leak)
	}
	for key, why := range pendingPlacement {
		if !used[key] {
			t.Errorf("pendingPlacement names %s (%s), which no published refusal-only operation matches any more: remove it", key, why)
		}
	}
}
