// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The member door admits with no permission, so it stays on the three approval routes it
// was made for: the published document marks exactly those, and no
// Go source outside core/api and the governance module's route table names the door.
// TestBetaOpenAPIMatchesCommittedSnapshot keeps the document equal to the registration.
// memberDoorName matches the door's two identifiers as whole words, not inside another
// name (validateTaskHandleMembers).
var memberDoorName = regexp.MustCompile(`\b(HandleMember|MemberRouteRegistrar)\b`)

func TestMemberDoorServesOnlyTheApprovalAsks(t *testing.T) {
	// The approvals are stable, so the member routes are in openapi.json; the beta document
	// is read too, so a member route published as beta is found as well.
	var got []string
	for _, file := range []string{"openapi.json", "openapi.beta.json"} {
		raw, err := os.ReadFile("../../web/openapi/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		for path, ops := range doc.Paths {
			for method, rawOp := range ops {
				var op struct {
					Scope string `json:"x-olivares-scope"`
				}
				if json.Unmarshal(rawOp, &op) == nil && op.Scope == "member" {
					got = append(got, strings.ToUpper(method)+" "+path)
				}
			}
		}
	}
	slices.Sort(got)
	want := []string{
		"GET /v1/m/governance/approvals",
		"GET /v1/m/governance/approvals/{id}",
		"POST /v1/m/governance/approvals/{id}/decisions",
	}
	if !slices.Equal(got, want) {
		t.Errorf("member-door routes = %v, want only %v", got, want)
	}

	allowed := map[string]bool{
		"modules/governance/governance.go": true,
		// The edition walk's registrar records every route a module registers, through each door the
		// engine's registrar offers (a module that asserts a door and does not find it refuses to
		// register); it serves nothing. The routes the member door serves are the list above.
		"cmd/olivares/edition_gate_walk_noenterprise_test.go": true,
	}
	licensedReader := regexp.MustCompile(`\b(HandleMemberCollectionRead|MemberCollectionReader)\b`)
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("../..", path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasPrefix(rel, "core/api/") || allowed[rel] {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if licensedReader.Match(src) && rel != "modules/governance/scopedadmin_reads_enterprise.go" {
			t.Errorf("%s names the licensed member collection reader outside the grants route table", rel)
		}
		if memberDoorName.Match(src) {
			t.Errorf("%s names the member door; it serves only the governance approval asks", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
