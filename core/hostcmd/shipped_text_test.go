// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// textLines gives report each line of text with its number, one that ends in a backslash joined to the next.
func textLines(text string, report func(number int, line string)) {
	first, joined := 1, ""
	for i, line := range strings.Split(text, "\n") {
		part, continues := strings.CutSuffix(line, `\`)
		joined += part
		if !continues {
			report(first, joined)
			first, joined = i+2, ""
		}
	}
}

// shippedLines gives report each line of the guides, the console's texts and the strings of the Go sources, tests aside,
// and is the number of files it read. It passes over a file in which no word of words stands. The trees are named one by
// one because scripts/ci-go-reached.py reads the names: a change under one of them runs the tests that call this.
func shippedLines(t *testing.T, words []string, report func(path string, line int, text string)) int {
	t.Helper()
	read := 0
	lines := func(path string, first int, text string) {
		textLines(text, func(number int, line string) { report(path, first+number-1, line) })
	}
	look := func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); strings.HasPrefix(name, ".") || name == "node_modules" || name == "dist" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		switch ext := filepath.Ext(path); {
		case strings.Contains(entry.Name(), "_test.") || strings.Contains(entry.Name(), ".test."),
			path == "../../core/hostcmd/label_port.go":
			return nil
		case ext != ".go" && ext != ".md" && ext != ".mdx" && ext != ".ts" && ext != ".tsx" && ext != ".json":
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		read++
		if !slices.ContainsFunc(words, func(word string) bool { return strings.Contains(string(source), word) }) {
			return nil
		}
		if filepath.Ext(path) != ".go" {
			lines(path, 1, string(source))
			return nil
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, source, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
				if text, err := strconv.Unquote(literal.Value); err == nil {
					lines(path, files.Position(literal.Pos()).Line, text)
				}
			}
			return true
		})
		return nil
	}
	for _, tree := range []string{
		"../../docs-site", "../../docs", "../../modules", "../../core", "../../cmd", "../../web", "../../appliance",
		"../../connectors", "../../sdk", "../../clients", "../../packaging", "../../deploy", "../../examples",
		"../../README.md", "../../INSTALL.md", "../../CHANGELOG.md",
	} {
		// The public tree has no appliance.
		if err := filepath.WalkDir(tree, look); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return read
}
