// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A managed npm agent's launcher runs the Node.js installed with it under
// <tools>/.nodejs/<version>: a confined child that runs the agent (its session, its
// terminal, its sign-in) is granted that one folder, and a launcher that names anything
// else is granted nothing more.
func TestProgramReadDirsGrantTheNodeAnNPMAgentRuns(t *testing.T) {
	tools := t.TempDir()
	node := filepath.Join(tools, NodeFolder, "24.23.0-linux-x64")
	release := filepath.Join(tools, "kimi-code", "2.7.3-linux-x86_64")
	for _, dir := range []string{node, filepath.Join(release, "bin"), filepath.Join(release, "lib", "kimi", "node_modules")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(node, "node"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(release, "bin", "kimi")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(launcher, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("#!/bin/sh\nPATH=/usr/local/bin:/usr/bin:/bin\nexport PATH\nNODE='" + filepath.Join(node, "node") + "'\nexec \"$NODE\" x\n")
	if got := PinnedNodeDir(launcher); got != node {
		t.Fatalf("PinnedNodeDir = %q, want %q", got, node)
	}
	if dirs := ProgramReadDirs(launcher); !slices.Contains(dirs, node) || slices.Contains(dirs, tools) || slices.Contains(dirs, filepath.Join(tools, NodeFolder)) {
		t.Fatalf("ProgramReadDirs = %v, want the node folder and nothing above it", dirs)
	}
	// The launcher the installer writes where the node can be an interpreter line: a script
	// of that node. The kernel runs its interpreter in the same Landlock domain.
	write("#!" + filepath.Join(node, "node") + "\n'use strict';\nrequire('node:module').runMain();\n")
	if got := PinnedNodeDir(launcher); got != node {
		t.Fatalf("PinnedNodeDir of a script of the pinned node = %q, want %q", got, node)
	}
	if dirs := ProgramReadDirs(launcher); !slices.Contains(dirs, node) || slices.Contains(dirs, filepath.Join(tools, NodeFolder)) {
		t.Fatalf("ProgramReadDirs of a script of the pinned node = %v, want the node folder and nothing above it", dirs)
	}
	for name, body := range map[string]string{
		"a script of the host's node":           "#!/usr/bin/node\n",
		"a script of env":                       "#!/usr/bin/env node\n",
		"an interpreter with an argument":       "#!" + filepath.Join(node, "node") + " --flag\n",
		"an interpreter of the tools folder":    "#!" + filepath.Join(tools, NodeFolder, "node") + "\n",
		"an interpreter with a parent":          "#!" + node + "/../24.23.0-linux-x64/node\n",
		"a NODE line below another interpreter": "#!/usr/bin/node\nNODE='" + filepath.Join(node, "node") + "'\n",
		"the host's node":                       "#!/bin/sh\nexec node x\n",
		"a folder outside .nodejs":              "#!/bin/sh\nNODE='" + filepath.Join(tools, "kimi-code", "node") + "'\n",
		"the tools folder itself":               "#!/bin/sh\nNODE='" + filepath.Join(tools, NodeFolder, "node") + "'\n",
		"a parent reference":                    "#!/bin/sh\nNODE='" + node + "/../24.23.0-linux-x64/node'\n",
		"another program than node":             "#!/bin/sh\nNODE='" + filepath.Join(node, "sh") + "'\n",
		"an unterminated quote":                 "#!/bin/sh\nNODE='" + filepath.Join(node, "node") + "\n",
	} {
		write(body)
		if got := PinnedNodeDir(launcher); got != "" {
			t.Errorf("%s: PinnedNodeDir = %q, want none", name, got)
		}
	}
	// A link in place of the version folder grants nothing: its target would be granted.
	write("#!/bin/sh\nNODE='" + filepath.Join(tools, NodeFolder, "linked", "node") + "'\n")
	if err := os.Symlink(node, filepath.Join(tools, NodeFolder, "linked")); err != nil {
		t.Fatal(err)
	}
	if got := PinnedNodeDir(launcher); got != "" {
		t.Errorf("a linked folder: PinnedNodeDir = %q, want none", got)
	}
}
