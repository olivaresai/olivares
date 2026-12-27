// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// Wrap(Ready) behind a stage that gives the helper its own ready (, item 1): the
// descriptor Wrap's payload names is not the one Exec marks close-on-exec, so the program
// inherited the write end of the caller's handshake and could forge "ready" or hold it
// open. The helper closes it; the caller reads the end of its pipe as a refusal.
func TestTheAdoptedReadyIsClosedWhenTheStageInFrontGivesItsOwn(t *testing.T) {
	RequireLandlock(t, 0)
	wrapRead, wrapReady, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer wrapRead.Close()
	stageRead, stageReady, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stageRead.Close()
	cmd := exec.Command("/bin/sh", "-c", `echo forged >&3; exit 0`)
	if _, err := Wrap(cmd, Policy{ReadOnly: []string{"/bin", "/lib", "/lib64", "/usr"}, Ready: wrapReady}); err != nil {
		t.Fatal(err)
	}
	if got := len(cmd.ExtraFiles); got != 2 || cmd.ExtraFiles[0] != wrapReady {
		t.Fatalf("Wrap passed %d files, want its ready (fd 3) and the mount layer", got)
	}
	stageFD := 3 + len(cmd.ExtraFiles)
	cmd.Args = append([]string{cmd.Path, "__owned_stage_ready_helper", strconv.Itoa(stageFD)}, cmd.Args[2:]...)
	cmd.ExtraFiles = append(cmd.ExtraFiles, stageReady)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = wrapReady.Close()
	_ = stageReady.Close()
	out, _ := io.ReadAll(stageRead)
	if !strings.HasPrefix(string(out), "ready") {
		t.Fatalf("the stage's ready read %q, want ready", out)
	}
	forged, _ := io.ReadAll(wrapRead)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the confined program: %v", err)
	}
	if len(forged) != 0 {
		t.Fatalf("the confined program wrote %q to the caller's handshake", forged)
	}
}

// A ready descriptor number above any the engine passes is refused, not truncated by the
// kernel to another descriptor of the helper (, item 3): here the write end of a pipe.
func TestTheHelperRefusesAReadyDescriptorBeyondTheBound(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fd := int(w.Fd())
	payload, err := json.Marshal(request{ReadyFD: 1<<32 + fd})
	if err != nil {
		t.Fatal(err)
	}
	// No program: Exec refuses it before anything else, so nothing is confined here.
	if code := RunHelperWithReady([]string{policyArg, string(payload), "--", ""}, nil); code != 126 {
		t.Fatalf("the helper returned %d, want 126", code)
	}
	_ = w.Close()
	if got, _ := io.ReadAll(r); len(got) != 0 {
		t.Fatalf("the helper wrote %q to descriptor %d, the truncation of the one it was named", got, fd)
	}
}
