// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The export's selection of what it withholds (scripts/check-edition-export.py --filter-paths) takes 8-10 s
// idle and longer under load; started once per census, it pushed this package past its 25-minute go test
// limit on loaded runners. It runs at most once per test binary, and every census reads that one answer.
//
// The licensed build composes the commercial overlay into this tree, so modules/sessions holds files that
// build only with the enterprise tag, and the exporter refuses to select from it: the Community export is
// made from the development tree. As its sibling censuses do (TestShippedConsoleCallsNoRoutePlacedAboveCommunity),
// this test asks the export's selection in the development tree and in the exported tree only.
func TestTheExportSelectionRunsAtMostOncePerTestBinary(t *testing.T) {
	if carriesWithheldModules() {
		t.Skip("the licensed build composes the commercial overlay; what the Community export selects is asked " +
			"in the development tree and in the exported tree")
	}
	web := consoleSources(t, filepath.Join("..", "..", "web", "src"))
	// Every python3 the census starts from here on writes a line, then runs the real one (in the exported
	// tree, which asks no one, it fails instead).
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	then := "exit 97"
	var real string
	if !exportedTree() {
		var err error
		if real, err = exec.LookPath("python3"); err != nil {
			t.Fatal("python3 is needed to read the export's selection")
		}
		then = "exec '" + real + "' \"$@\""
	}
	shim := "#!/bin/sh\necho run >> '" + runs + "'\n" + then + "\n"
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	ran := func() int { logged, _ := os.ReadFile(runs); return strings.Count(string(logged), "run") }
	if exportedTree() {
		// The exported tree holds no edition manifest: the census withholds nothing and asks no one.
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		if got := consoleExportWithheld(t, web); len(got) != 0 {
			t.Errorf("the exported tree withholds %d console sources, want none", len(got))
		}
		if n := ran(); n != 0 {
			t.Errorf("the exported tree started the export's selection %d times, want none", n)
		}
		return
	}
	sessions, _ := filepath.Glob(filepath.Join("..", "..", "modules", "sessions", "*.go"))
	for i, path := range sessions {
		sessions[i] = filepath.ToSlash(strings.TrimPrefix(path, filepath.Join("..", "..")+string(filepath.Separator)))
	}
	if len(web) == 0 || len(sessions) == 0 {
		t.Fatalf("no sources to select: %d console, %d sessions", len(web), len(sessions))
	}
	// The exporter's own answer for the sessions files, run directly, to compare with.
	direct := exec.Command(real, "-I", filepath.Join("scripts", "check-edition-export.py"), "--filter-paths")
	direct.Dir = filepath.Join("..", "..")
	direct.Stdin = strings.NewReader(strings.Join(sessions, "\n") + "\n")
	var out bytes.Buffer
	direct.Stdout = &out
	if err := direct.Run(); err != nil {
		t.Fatalf("the exporter's selection failed: %v", err)
	}
	kept := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		kept[line] = line != ""
	}
	want := map[string]bool{}
	for _, path := range sessions {
		if !kept[path] {
			want[path] = true
		}
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	first := consoleExportWithheld(t, web)
	again := consoleExportWithheld(t, web)
	got := consoleExportWithheld(t, sessions)
	if !maps.Equal(first, again) {
		t.Error("the same sources read two different selections")
	}
	if !maps.Equal(got, want) {
		t.Errorf("the census withholds %d of the sessions files, the exporter %d", len(got), len(want))
	}
	if n := ran(); n > 1 {
		t.Fatalf("the export's selection ran %d times in this test binary; it runs at most once", n)
	}
}
