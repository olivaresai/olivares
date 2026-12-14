// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// replacedEngineStage is the test binary standing for an engine whose binary an update replaced
// while it ran (runReplacedEngine).
const replacedEngineStage = "__owned_replaced_engine"

// runReplacedEngine replaces the file at its own path as a package update does (a new file
// renamed over it), with a program that only says it ran, then starts a session's program.
func runReplacedEngine() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	if err := os.WriteFile(self+".new", []byte("#!/bin/sh\necho the-replaced-file-ran\nexit 3\n"), 0o755); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	if err := os.Rename(self+".new", self); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	cmd, _, err := Command(context.Background(), Policy{ReadWrite: []string{os.Getenv("WORK")}}, "/bin/sh", "-c", "echo the-program-ran")
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	fmt.Printf("%s", out)
	if err != nil {
		fmt.Println("launch:", err)
	}
	return 0
}

// The session helper is the engine's own image (coreconfine.SelfImage), so a session started after
// an update replaced the engine's binary, before the service restarted, runs under the helper of
// the engine that started it.
func TestTheSessionHelperIsTheEnginesOwnImageAfterItsFileWasReplaced(t *testing.T) {
	requireLandlock(t)
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(t.TempDir(), "olivares")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(engine, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(engine, replacedEngineStage)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "WORK=" + t.TempDir()}
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the engine: %v\n%s", err, got)
	}
	if strings.Contains(string(got), "the-replaced-file-ran") || !strings.Contains(string(got), "the-program-ran") {
		t.Fatalf("the session helper was not the engine's own image:\n%s", got)
	}
}
