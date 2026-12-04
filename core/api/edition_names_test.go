// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// editionWithoutAI matches an edition named as «Olivares Business»: the products are Olivares AI Community,
// Olivares AI Engineer, Olivares AI Business and Olivares AI Enterprise (an internal design note (not shipped)).
var editionWithoutAI = regexp.MustCompile(`Olivares (Business|Engineer|Community|Enterprise)\b`)

// TestEditionRemediesNameTheProductWithAI: the remedy table is what docs/api-errors.md is generated from, so
// a remedy that says «Available in Olivares Business» ends up in the public reference.
func TestEditionRemediesNameTheProductWithAI(t *testing.T) {
	if len(errorRemedy) == 0 {
		t.Fatal("the remedy table is empty; nothing was read")
	}
	for code, remedy := range errorRemedy {
		if m := editionWithoutAI.FindString(remedy); m != "" {
			t.Errorf("errorRemedy[%q] = %q names %q: write %q", code, remedy, m, strings.Replace(m, "Olivares ", "Olivares AI ", 1))
		}
	}
}

// TestEngineStringsNameEditionsWithAI: no string literal of the engine, the modules or the CLI names an edition
// without «AI». A refusal is what a person reads when a capability is not in their edition, so the product name
// in it is the one on the price list. Test files are not read: they assert the strings this test guards.
func TestEngineStringsNameEditionsWithAI(t *testing.T) {
	read := 0
	for _, root := range []string{"../../core", "../../modules", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "testdata", "node_modules", "vendor", "dist":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				t.Errorf("%s: %v", path, perr)
				return nil
			}
			read++
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
					return true
				}
				if m := editionWithoutAI.FindString(text); m != "" {
					t.Errorf("%s: names %q: write %q", fset.Position(lit.Pos()), m, strings.Replace(m, "Olivares ", "Olivares AI ", 1))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", root, err)
		}
	}
	if read < 100 {
		t.Fatalf("read only %d Go files; the tree was not found", read)
	}
}
