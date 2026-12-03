// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// hostGoRoot is the root of a Go toolchain present on the host running this test binary, symlinks resolved.
// runtime.GOROOT() is the GOROOT variable of this process or, without it, the root of the toolchain that built the
// binary; CI builds the test binaries on one runner and runs them on another (train 297: built on dev-11, run on dev-4),
// so that root is used only when its go command is here, else the toolchain of the go command on PATH.
func hostGoRoot(t *testing.T) string {
	t.Helper()
	root := runtime.GOROOT() //nolint:staticcheck // SA1019: the builder's toolchain, used when it is on this host
	if info, err := os.Stat(filepath.Join(root, "bin", "go")); root == "" || err != nil || !info.Mode().IsRegular() {
		tool, err := exec.LookPath("go")
		if err != nil {
			t.Fatalf("no Go toolchain on this host: %s is not here and go is not on PATH: %v", root, err)
		}
		query := exec.Command(tool, "env", "GOROOT") // #nosec G204 -- the go command on PATH
		query.Dir = t.TempDir()
		query.Env = hostGoEnv("GOTOOLCHAIN=local")
		out, err := query.Output()
		if err != nil {
			t.Fatalf("%s env GOROOT: %v", tool, err)
		}
		root = strings.TrimSpace(string(out))
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// hostGoTool is the go command of hostGoRoot.
func hostGoTool(t *testing.T) string {
	t.Helper()
	return filepath.Join(hostGoRoot(t), "bin", "go")
}

// hostGoEnv is this process's environment without GOROOT, plus extra: a go command finds its own root from where it is,
// and a GOROOT naming another toolchain would make it compile with that one's library.
func hostGoEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOROOT=") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}
