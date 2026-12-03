// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The first hour is read in seven languages, and only the English pages are run
// (scripts/check-docs-commands.py) and held to the placement (TestFirstHourPagesMatchThePlacement).
// A translation that keeps an older walk teaches a reader steps the product no longer has:
// the six copies of the single-node tutorial still walked the old demo (a source wired by
// hand, then «reach the graph») months after the English page was rewritten. A copy of a
// first-hour page therefore carries the English page's sections, in the same number, and
// the very same command blocks: commands are not translated, so a copy whose blocks differ
// teaches something else.
func TestFirstHourLocaleCopiesFollowTheEnglishPage(t *testing.T) {
	root := filepath.Join("..", "..", "docs-site", "src", "content", "docs")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	locales := 0
	for _, e := range entries {
		// A locale is a directory that holds its own copy of the Quickstart.
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "start", "quickstart.md")); err != nil {
			continue
		}
		locales++
		for _, page := range firstHourPages {
			english := firstHourShape(t, filepath.Join(root, filepath.FromSlash(page)))
			path := filepath.Join(root, e.Name(), filepath.FromSlash(page))
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s/%s: no copy of a first-hour page", e.Name(), page)
				continue
			}
			copied := firstHourShape(t, path)
			if copied.sections != english.sections {
				t.Errorf("%s/%s: %d sections, the English page has %d", e.Name(), page, copied.sections, english.sections)
			}
			if len(copied.blocks) != len(english.blocks) {
				t.Errorf("%s/%s: %d command blocks, the English page has %d", e.Name(), page, len(copied.blocks), len(english.blocks))
				continue
			}
			for i := range english.blocks {
				if copied.blocks[i] != english.blocks[i] {
					t.Errorf("%s/%s: command block %d differs from the English page:\n%s\nwant:\n%s", e.Name(), page, i+1, copied.blocks[i], english.blocks[i])
				}
			}
		}
	}
	if locales == 0 {
		t.Fatal("no locale copy of the Quickstart: the check would pass on nothing")
	}
}

type pageShape struct {
	sections int      // `## ` headings outside code
	blocks   []string // fenced blocks, each line trimmed (indentation follows the prose)
}

func firstHourShape(t *testing.T, path string) pageShape {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var shape pageShape
	var block []string
	in := false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if in {
				shape.blocks = append(shape.blocks, strings.Join(block, "\n"))
				block = nil
			} else {
				block = []string{trimmed}
			}
			in = !in
			continue
		}
		if in {
			block = append(block, trimmed)
			continue
		}
		if strings.HasPrefix(line, "## ") {
			shape.sections++
		}
	}
	return shape
}
