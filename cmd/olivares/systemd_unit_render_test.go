// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The packaged unit (packaging/systemd/olivares.service) is generated: it says so on its first line,
// and the release builder renders it again from packaging/service/systemd.service. An edit made to
// the generated copy alone is lost at the next render, and the licensed layout, rendered from the
// same template, then disagrees with the Community one. So the committed copy must be exactly what
// scripts/render-package-systemd.sh writes today.
func TestPackagedSystemdUnitIsTheRenderedTemplate(t *testing.T) {
	root := filepath.Join("..", "..")
	rendered, err := exec.Command("sh", filepath.Join(root, "scripts", "render-package-systemd.sh")).Output()
	if err != nil {
		t.Fatalf("scripts/render-package-systemd.sh: %v", err)
	}
	committed, err := os.ReadFile(filepath.Join(root, "packaging", "systemd", "olivares.service"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(rendered, committed) {
		return
	}
	renderedLines, committedLines := bytes.Split(rendered, []byte("\n")), bytes.Split(committed, []byte("\n"))
	for i := 0; i < len(renderedLines) || i < len(committedLines); i++ {
		var r, c []byte
		if i < len(renderedLines) {
			r = renderedLines[i]
		}
		if i < len(committedLines) {
			c = committedLines[i]
		}
		if !bytes.Equal(r, c) {
			t.Fatalf("packaging/systemd/olivares.service is not what scripts/render-package-systemd.sh renders from "+
				"packaging/service/systemd.service: edit the template and render again. First difference, line %d:\n"+
				"  rendered:  %q\n  committed: %q", i+1, r, c)
		}
	}
	// Every line read the same, yet the files differ: only in trailing newlines, which the
	// comparison above cannot tell from a missing line.
	t.Fatalf("packaging/systemd/olivares.service differs from what scripts/render-package-systemd.sh renders only "+
		"at its end (%d rendered bytes, %d committed): render it again", len(rendered), len(committed))
}
