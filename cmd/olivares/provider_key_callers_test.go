// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// providerKeyCallers is every caller of the sessions module's OpenProviderKey, the one release
// of a provider record's key for a model call the engine makes for a person, and the call it
// makes. The other openers of a record's key (a session launch, a connection test) are in
// secretValuePlaces with their own rules.
var providerKeyCallers = []struct{ file, function, why string }{
	{"cmd/olivares/modelsguardedtext.go", "resolveCredential",
		"the development Chat seam's DeepSeek profile: one call to DeepSeek's chat endpoint, after the profile's evidence and budget gates"},
	{"cmd/olivares/modelsrecordcall.go", "sessionsRecordKeys",
		"a model call on a provider record (models.RecordDispatcher): one call to the record's own endpoint in its wire format, after the models module reserved its spend"},
}

// Every call of OpenProviderKey outside tests is listed in providerKeyCallers, and every
// listed caller still calls it: a new caller is added with the call it makes.
func TestProviderKeyCallers(t *testing.T) {
	const root = "../.."
	var found []string
	for _, dir := range []string{"core", "modules", "cmd", "connectors", "sdk"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(source), "OpenProviderKey(") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "OpenProviderKey" {
							found = append(found, filepath.ToSlash(rel)+" "+fn.Name.Name)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("read the source under %s: %v", dir, err)
		}
	}
	var listed []string
	for _, c := range providerKeyCallers {
		if c.why == "" {
			t.Errorf("%s %s is listed without the call it makes", c.file, c.function)
		}
		listed = append(listed, c.file+" "+c.function)
	}
	for _, place := range found {
		if !slices.Contains(listed, place) {
			t.Errorf("%s opens a provider record's key and is not in providerKeyCallers: add it with the call it makes", place)
		}
	}
	for _, place := range listed {
		// The Community export withholds the licensed files that call it.
		file, _, _ := strings.Cut(place, " ")
		if _, err := os.Stat(filepath.Join(root, file)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if !slices.Contains(found, place) {
			t.Errorf("providerKeyCallers names %s, and the source has no such call: take it off the list", place)
		}
	}
}
