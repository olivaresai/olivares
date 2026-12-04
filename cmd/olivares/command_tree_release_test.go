// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"io"
	"runtime"
	"testing"
	"weak"

	"github.com/spf13/cobra"
)

// A command tree the process is done with is released. `olivares ui` builds a fresh tree
// for every screen it runs (runOlivares), and this package's tests build one per command
// line they try; cobra keeps every flag whose completion is registered in one
// package-level map for the life of the process, so a flag value pointing back at its
// command kept every tree ever built: 2.7 MiB a tree, and 180-190-test shards of this
// package past a 4 GiB memory ceiling.
func TestAFinishedCommandTreeIsReleased(t *testing.T) {
	t.Parallel()
	tree := finishedCommandTree(t)
	for i := 0; i < 5 && tree.Value() != nil; i++ {
		runtime.GC()
	}
	if tree.Value() != nil {
		t.Fatal("a root command that ran and was dropped is still reachable: something the process keeps holds the whole command tree")
	}
}

// finishedCommandTree runs `olivares --version` on a fresh root and keeps only a weak
// pointer to it. It is its own frame so nothing on the caller's stack holds the root.
//
//go:noinline
func finishedCommandTree(t *testing.T) weak.Pointer[cobra.Command] {
	t.Helper()
	root := newRootCmd()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"--version"})
	if err := root.Execute(); err != nil {
		t.Fatalf("olivares --version: %v", err)
	}
	return weak.Make(root)
}
