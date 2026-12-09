// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// exportedTree reports whether this is the Community export. The export withholds
// ci/edition-paths.tsv, the placement manifest every development and licensed tree carries,
// so its absence is the export and nothing else (modules/registry reads it the same way).
func exportedTree() bool {
	_, err := os.Stat(filepath.Join("..", "..", ".github", "ci", "edition-paths.tsv"))
	return errors.Is(err, fs.ErrNotExist)
}

// exportSelection is the Community export's own selection of paths, read once per test binary.
var exportSelection struct {
	once    sync.Once
	shipped map[string]bool
	err     error
	stderr  string
}

// exportShips is every path the Community export carries, as scripts/export-public.sh --manifest
// prints it: the selection after every rule the exporter applies (the edition manifest and its
// debt, and the trees and files it never publishes). Only a tree with the manifest asks.
func exportShips(t *testing.T) map[string]bool {
	t.Helper()
	exportSelection.once.Do(func() {
		cmd := exec.Command("bash", filepath.Join("scripts", "export-public.sh"), "--manifest")
		cmd.Dir = filepath.Join("..", "..")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if exportSelection.err = cmd.Run(); exportSelection.err != nil {
			exportSelection.stderr = stderr.String()
			return
		}
		exportSelection.shipped = map[string]bool{}
		for _, line := range strings.Split(stdout.String(), "\n") {
			if line != "" {
				exportSelection.shipped[line] = true
			}
		}
	})
	if exportSelection.err != nil {
		t.Fatalf("the export's selection (scripts/export-public.sh --manifest) failed: %v\n%s", exportSelection.err, exportSelection.stderr)
	}
	if len(exportSelection.shipped) < 1000 {
		t.Fatalf("scripts/export-public.sh --manifest printed %d paths: that is not the export's selection", len(exportSelection.shipped))
	}
	return exportSelection.shipped
}

// The censuses below name files and tests that the Community export does not carry. The
// exported tree skips such a name only when what it names is absent there, logs each skip and
// counts them; it fails when it skips more than these numbers. The development tree skips
// nothing and computes each number from the export's own selection (exportShips), whatever
// rule leaves a file out: a census that names one more such file or test fails there until
// its number is updated.
const (
	// exportedNoneCitationSkips: None citations, in tables the export carries, of code it does
	// not carry (TestEveryNoneCitesALineThatExists): the channel tables citing
	// cmd/olivares/mcpdurabletasks.go (8), the stand-ins of agent roles and AI terms citing the
	// licensed implementation (6 and 5), the sign-in assurance catalog citing
	// core/auth/federation/assurance.go (3), and, with the evals module withheld (EDITIONS R16),
	// the sandbox stand-in's two suite references citing modules/evals/scoreoutputs.go twice
	// each (4) and the core eval results
	// table citing modules/evals/runs.go (1), and, with the compliance module withheld (EDITIONS
	// A6, A11), the workspace residency table citing modules/compliance/residency.go (2). The
	// orchestration workflow table's citation of
	// modules/orchestration/workflow_work_run.go is its stand-in's own reader, exempt once the
	// export withholds the whole module (EDITIONS R31), and so are the red-team tables'
	// citations of cmd/olivares/sandboxrt.go since the export withholds the red team (EDITIONS
	// R28) and modules/schema/redteam declares its tables. With the circuit-breaker gate
	// withheld (EDITIONS R27), the circuit-breaker rule and state tables cite
	// cmd/olivares/internal/inferencepep/circuitbreakergate.go (8). With orchestration withheld
	// (EDITIONS R31), the provider profile's session work grant cites
	// modules/sessions/orchestration_work.go, which mints and confines it (2). With workstation
	// inventory withheld (EDITIONS fleet check-in), the workstation_tool table cites
	// modules/governance/workstation_inventory.go (3).
	exportedNoneCitationSkips = 43
	// exportedDoorTestSkips: tests named by a session door's row whose files the export
	// withholds (TestEveryPublishedOperationThatNamesASessionIsClassified).
	exportedDoorTestSkips = 32
)
