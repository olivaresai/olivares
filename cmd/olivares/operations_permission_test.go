// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/permcensus"
	"github.com/olivaresai/olivares/core/auth"
)

// operationsPermissions reads, from the console source of this tree, the permission the
// Operations entry asks for (web/src/features/operations/views.tsx) and the one its status
// section asks for (operations-view.tsx). Both files are Community (ci/edition-paths.tsv).
func operationsPermissions(t *testing.T) (entry, status string) {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "features", "operations", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	entries := regexp.MustCompile(`permission: '([^']+)'`).FindAllStringSubmatch(read("views.tsx"), -1)
	if len(entries) != 1 {
		t.Fatalf("views.tsx: want one Operations entry with a permission, found %d", len(entries))
	}
	sections := regexp.MustCompile(`can\('([^']+)'\) \? <StatusSection />`).FindAllStringSubmatch(read("operations-view.tsx"), -1)
	if len(sections) != 1 {
		t.Fatalf("operations-view.tsx: want one permission guard on <StatusSection />, found %d", len(sections))
	}
	return entries[0][1], sections[0][1]
}

// The Operations page is Community and depends on no Engineer module. The
// console offers a page when the permission it asks for is in the set GET /v1/auth/whoami
// hands it: auth.EffectivePermissions over what this build's modules declare and their
// routes require (core/api/whoami_perms.go). An administrator must hold what the entry
// and its status section ask for, and a member, who has no Operations, must not.
//
// It is read on what this tree composes, and again with every health-namespace module
// left out. The exported Community tree composes the Engineer health module today
// (export debt, measured on batch 43's community-export job), so the second reading is
// the one that shows the page does not need it.
func TestCommunityOperationsPageAsksACorePermission(t *testing.T) {
	modules, err := moduleDocumentModules()
	if err != nil {
		t.Fatal(err)
	}
	inv := permcensus.Build(modules)
	entry, status := operationsPermissions(t)
	for _, tc := range []struct{ what, perm string }{
		{"the Operations entry", entry},
		{"the Operations status section", status},
	} {
		d, ok := inv.Declared[tc.perm]
		if !ok {
			t.Errorf("%s asks for %s, which this build declares in no form", tc.what, tc.perm)
			continue
		}
		if !slices.Contains(d.Forms, "core") {
			t.Errorf("%s asks for %s, declared only by %v: a Community page must not depend on a module's permission", tc.what, tc.perm, d.Forms)
		}
	}
	for _, reading := range []struct {
		name          string
		withoutHealth bool
	}{
		{"with the modules this tree composes", false},
		{"without any health-namespace module", true},
	} {
		var catalog []auth.Permission
		for _, m := range inv.Modules {
			if reading.withoutHealth && m.Namespace == "health" {
				continue
			}
			for _, p := range m.Permissions {
				catalog = append(catalog, auth.Permission(p))
			}
			for _, r := range m.Routes {
				catalog = append(catalog, auth.Permission(r.Perm))
			}
		}
		admin := auth.EffectivePermissions(auth.RoleAdmin, catalog, false)
		member := auth.EffectivePermissions(auth.RoleMember, catalog, false)
		for _, tc := range []struct{ what, perm string }{
			{"the Operations entry", entry},
			{"the Operations status section", status},
		} {
			if !slices.Contains(admin, auth.Permission(tc.perm)) {
				t.Errorf("%s: an administrator is not offered %s: %s is not in their effective set", reading.name, tc.what, tc.perm)
			}
			if slices.Contains(member, auth.Permission(tc.perm)) {
				t.Errorf("%s: a member is offered %s: %s is in their effective set", reading.name, tc.what, tc.perm)
			}
		}
	}
}
