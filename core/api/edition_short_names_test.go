// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bufio"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// shortEditionName finds an edition named without its product name: «Business», «Engineer» or
// «Enterprise» not preceded by «Olivares AI ». The editions are Olivares AI Engineer, Olivares AI
// Business and Olivares AI Enterprise (an internal design note (not shipped)), so «requires Business», «is a Business
// feature» and «the Business edition» say a short form that is not the name.
var shortEditionName = regexp.MustCompile(`(^|[^\w/])(Business|Engineer|Enterprise)([^\w/]|$)`)

// notAnEditionName are the places where the word is not an Olivares AI edition: another vendor's
// plan and a name beside a slash. A literal that is exactly the word is judged by the caller.
var notAnEditionName = []string{"Gemini ", "ChatGPT ", "Claude ", "Vault ", "1Password ", "Standard or "}

// shortEditionNames returns each short edition name in a sentence.
func shortEditionNames(sentence string) []string {
	if sentence == "Business" || sentence == "Engineer" || sentence == "Enterprise" {
		return nil // the name's own part: "Olivares AI %s" is built from it
	}
	var found []string
	for _, loc := range shortEditionName.FindAllStringSubmatchIndex(sentence, -1) {
		start, end := loc[4], loc[5]
		before, after := sentence[:start], sentence[end:]
		if strings.HasSuffix(before, "Olivares AI ") || strings.HasPrefix(after, " identity: ID-JAG") ||
			regexp.MustCompile(`^-[a-z]*gated`).MatchString(after) {
			continue
		}
		vendor := false
		for _, name := range notAnEditionName {
			if strings.HasSuffix(before, name) {
				vendor = true
			}
		}
		if !vendor {
			from := max(0, start-30)
			found = append(found, sentence[from:min(len(sentence), end+30)])
		}
	}
	return found
}

// migrationBoundLiterals are literals an applied migration's content hash covers
// (scripts/check-migration-hashes.py). An applied migration is never edited, so their wording stays
// as it is; scripts/check-edition-names.py holds the same list. Key: path, NUL, unquoted literal.
var migrationBoundLiterals = map[string]bool{
	"core/internal/store/sqlstore/commercial_admission_graph.go\x00%w: a Business node cannot drop its profile delta": true,
}

// TestNoServedSentenceNamesAnEditionInShortForm: every sentence the engine, its modules and its
// command line serve names an edition in full. It reads each string literal of the Go source of
// core, modules and cmd (tests and testdata aside) and the two catalogs the published operation
// descriptions and the environment help are generated from, so a refusal, a help line or a
// description that says «requires Business» fails here, with its file and line, until it says
// «requires Olivares AI Business». The error code, the status and the fields do not change.
// scripts/check-edition-names.py holds the same rule without Go.
func TestNoServedSentenceNamesAnEditionInShortForm(t *testing.T) {
	root := filepath.Join("..", "..")
	scanned := 0
	for _, dir := range []string{"core", "modules", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "node_modules" || name == "testdata" || name == "dist" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			scanned++
			rel, _ := filepath.Rel(root, path)
			var s scanner.Scanner
			fset := token.NewFileSet()
			file := fset.AddFile(path, fset.Base(), len(src))
			s.Init(file, src, nil, 0)
			for {
				pos, tok, lit := s.Scan()
				if tok == token.EOF {
					break
				}
				if tok != token.STRING {
					continue
				}
				value, err := strconv.Unquote(lit)
				if err != nil {
					value = lit
				}
				if migrationBoundLiterals[filepath.ToSlash(rel)+"\x00"+value] {
					continue
				}
				for _, context := range shortEditionNames(value) {
					t.Errorf("%s:%d names an edition without its product name: «%s»", filepath.ToSlash(rel), fset.Position(pos).Line, context)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 500 {
		t.Fatalf("only %d Go files were read; the census would pass on nothing", scanned)
	}
	for _, catalog := range []string{"scripts/openapi-op-catalog.tsv", "scripts/config-env-catalog.tsv"} {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(catalog)))
		if err != nil {
			t.Fatal(err)
		}
		in := bufio.NewScanner(f)
		in.Buffer(make([]byte, 1<<20), 1<<20)
		line, rows := 0, 0
		for in.Scan() {
			line++
			if strings.HasPrefix(in.Text(), "#") {
				continue
			}
			_, text, ok := strings.Cut(in.Text(), "\t")
			if !ok {
				continue
			}
			rows++
			for _, context := range shortEditionNames(text) {
				t.Errorf("%s:%d names an edition without its product name: «%s»", catalog, line, context)
			}
		}
		f.Close()
		if rows < 50 {
			t.Fatalf("%s has %d rows; the census read nothing", catalog, rows)
		}
	}
}
