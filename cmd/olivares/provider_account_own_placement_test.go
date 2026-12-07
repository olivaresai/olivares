// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ownProviderAccountDecls are the declarations of a person's own provider accounts as the
// engine serves them under /v1/m/sessions/provider-accounts: the permissions and the route
// table that mount them, the account as its reader sees it, and the handlers that list, read,
// make and claim a person's own account.
//
// The second group is the account's own usage read, which every edition shows on that read
// (EDITIONS U7: the limit windows of each account a person may use, with the percentage used, 2026-11-08 and 2026-11-16 17:49Z): the usage windows and plan the account's
// tool reported (the contract types, the sources the engine wires to the agenttools probe, the
// bound a single read waits, the window as its reader sees it and withUsage, which adds them),
// and the plan-limit failover that reads the same usage (accountWithRoom). The Usage page,
// usage across sessions (EDITIONS U2), is not among them.
var ownProviderAccountDecls = []string{
	"providerAccountPermissions", "providerAccountRoutes", "providerAccountDTO", "toProviderAccountDTO",
	"accountDTOFor", "accountDTOWithUsage", "createOwnProviderAccountRequest",
	"handleListProviderAccounts", "handleGetProviderAccount", "handleCreateOwnProviderAccount",
	"handleClaimProviderAccount", "CreateOwnProviderAccount",

	"AccountUsage", "AccountCredit", "AccountUsageSource", "AccountPlanSource", "accountUsageWait",
	"accountUsageDTO", "withUsage", "usedUpUntil", "accountWithRoom",
}

// EDITIONS P1 and P2: your own providers and their profiles, private to their owner, are in
// every edition. Each file that declares a person's own provider accounts ships in the
// Community export because Community places it: the exporter keeps it, and no row of
// ci/edition-export-debt.txt is what keeps it. A shared provider (EDITIONS P5, an account
// nobody owns) stays Engineer's, refused at its route below Engineer
// (TestCommunityServesAPersonTheirOwnProviderAccount).
func TestAPersonsOwnProviderAccountsArePlacedInCommunity(t *testing.T) {
	root := filepath.Join("..", "..")
	dir := filepath.Join(root, "modules", "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	declaredIn := map[string]string{}
	var files []string
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		rel := "modules/sessions/" + e.Name()
		holds := false
		for _, d := range f.Decls {
			var names []string
			switch d := d.(type) {
			case *ast.FuncDecl:
				names = append(names, d.Name.Name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						names = append(names, spec.Name.Name)
					case *ast.ValueSpec:
						for _, n := range spec.Names {
							names = append(names, n.Name)
						}
					}
				}
			}
			for _, name := range names {
				if slices.Contains(ownProviderAccountDecls, name) {
					declaredIn[name] = rel
					holds = true
				}
			}
		}
		if holds {
			files = append(files, rel)
		}
	}
	for _, name := range ownProviderAccountDecls {
		if declaredIn[name] == "" {
			t.Errorf("no file of modules/sessions declares %s: the own-account surface moved, update ownProviderAccountDecls", name)
		}
	}
	if len(files) == 0 {
		t.Fatal("no file of modules/sessions holds a person's own provider accounts")
	}

	if exportedTree() {
		// The Community export: what it holds compiled; the files are here.
		return
	}
	if carriesWithheldModules() {
		// The licensed build composes the commercial overlay into this tree, and the exporter refuses
		// to select from it: what the Community export withholds is asked in the development tree.
		return
	}
	withheld := consoleExportWithheld(t, files)
	debt, err := os.ReadFile(filepath.Join(root, ".github", "ci", "edition-export-debt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	debtRows := strings.Split(string(debt), "\n")
	for _, file := range files {
		if withheld[file] {
			t.Errorf("the Community export withholds %s: a person's own provider accounts are placed above Community (ci/edition-paths.tsv), EDITIONS P1 and P2 keep them in Community", file)
		}
		if slices.Contains(debtRows, "path\t"+file) {
			t.Errorf("ci/edition-export-debt.txt ships %s: a person's own provider accounts are Community by their placement, not by a debt row", file)
		}
	}
}
