// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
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

// runReplacedEngine is an engine, run from a copy of the test binary, that replaces the file at its
// own path the way a package update does (a new file renamed over it) with a program that only
// says it ran, and then starts a confined program through its helper.
func runReplacedEngine() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	next := self + ".new"
	if err := os.WriteFile(next, []byte("#!/bin/sh\necho the-replaced-file-ran\nexit 3\n"), 0o755); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	if err := os.Rename(next, self); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	cmd := exec.Command("/bin/sh", "-c", "echo the-program-ran")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if _, err := Wrap(cmd, Policy{ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	out, err := cmd.CombinedOutput()
	fmt.Printf("%s", out)
	if err != nil {
		fmt.Println("launch:", err)
	}
	return 0
}

// From 1.0.2 on the engine starts its helper from its own image, never from the file at its path:
// an update that replaced that file while the engine runs leaves every launch on the binary the
// engine is, whatever the new file takes. (Through the path, the new file ran in the helper's
// place: here a program that only says it ran; in the field a newer helper that refused the
// engine's arguments.)
func TestTheHelperIsTheEnginesOwnImageAfterItsFileWasReplaced(t *testing.T) {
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
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the engine: %v\n%s", err, got)
	}
	if strings.Contains(string(got), "the-replaced-file-ran") || !strings.Contains(string(got), "the-program-ran") {
		t.Fatalf("the helper was not the engine's own image:\n%s", got)
	}
}

// outlivedEngineStage is the test binary standing for an engine of an earlier release that an
// update outlived: it starts its helper from the file at its path, as releases before 1.0.2 did.
const outlivedEngineStage = "__owned_outlived_engine"

// runOutlivedEngine replaces the file at its own path with a copy of itself (another file, as an
// update leaves), then starts the helper from that path with an argument form the helper does not
// take, as an engine of another release would, and prints what the helper reported on its ready
// pipe.
func runOutlivedEngine() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	src, err := os.ReadFile(self)
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	if err := os.WriteFile(self+".new", src, 0o755); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	if err := os.Rename(self+".new", self); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	read, write, err := os.Pipe()
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	cmd := exec.Command(self, "__owned_stage_ready_helper", "3", "--policy-v9", "{}", "--", "/bin/true")
	cmd.ExtraFiles = []*os.File{write}
	if err := cmd.Start(); err != nil {
		fmt.Println("error:", err)
		return 1
	}
	_ = write.Close()
	reason, _ := io.ReadAll(read)
	_ = cmd.Wait()
	fmt.Printf("reason=%s", reason)
	return 0
}

// A helper started by an engine that an update outlived (the engine runs the binary the update
// replaced; the helper is the new file at its path) and that refuses what the engine sent says
// so, with the remedy: the update restarts the service, or `systemctl restart`. The engine of an
// earlier release quotes this reason in its refusal. (It said only "invalid explicit
// confinement payload", and the engine added "enable unprivileged user/network namespaces and
// Landlock on the engine host" on a host that had them.)
func TestARefusedHelperNamesTheEngineAnUpdateOutlived(t *testing.T) {
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(engine, body, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command(engine, outlivedEngineStage).CombinedOutput()
	if err != nil {
		t.Fatalf("the engine: %v\n%s", err, got)
	}
	for _, want := range []string{"invalid explicit confinement payload", "runs the binary an update replaced", "sudo systemctl restart olivares"} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("the refusal does not say %q:\n%s", want, got)
		}
	}
	// The same refusal, from a helper its own engine started (nothing replaced), says nothing of it.
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if code := RunHelperWithReady([]string{"--policy-v9", "{}", "--", "/bin/true"}, write); code != 126 {
		t.Fatalf("code %d", code)
	}
	_ = write.Close()
	plain, _ := io.ReadAll(read)
	if strings.Contains(string(plain), "update") {
		t.Fatalf("a helper of the engine's own binary blamed an update: %s", plain)
	}
}
