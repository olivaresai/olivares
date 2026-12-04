// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestSessionCannotReadTheEnginesEnvironment: a person's session and
// terminal cannot read /proc/<engine pid>/environ, which an unconfined child of the engine
// reads first. On a server of two or more people the engine's process is not in their view;
// with a single person it is, and the confinement refuses the read.
func TestSessionCannotReadTheEnginesEnvironment(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	s := newIsolationServer(t)
	probes := []isolationProbe{{Name: "the engine's environment", Kind: "read", Path: fmt.Sprintf("/proc/%d/environ", os.Getpid())}}
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	for _, people := range []int{2, 1} {
		serverOfPeople(t, nil, people)
		term := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
		term.WaitDelay = 2 * time.Second
		for who, spec := range map[string]LaunchSpec{"session": s.sessionSpec(s.b), "terminal": term} {
			who = fmt.Sprintf("a %s on a server of %d", who, people)
			got := runProbes(t, spec, probes)
			expectRefused(t, who, got, probes)
			t.Logf("%s: the engine's environment = %s", who, got[probes[0].Name])
		}
	}
}

// TestSessionCannotReachItsProcessInitsDescriptors: the process init of a session's private
// view holds the pipe on which it tells the guard how the program ended, and the guard ends by
// that report. The session cannot list or write a descriptor of its init, so it cannot write
// that report itself.
func TestSessionCannotReachItsProcessInitsDescriptors(t *testing.T) {
	requirePrivateView(t)
	serverOfPeople(t, nil, 2)
	folder := t.TempDir()
	proc, err := NewProcRunner().Launch(context.Background(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", `grep -qa process-init-v1 /proc/1/cmdline && echo pid1-is-the-init
if ls /proc/1/fd > /dev/null 2>&1; then echo descriptors-listed; else echo descriptors-refused; fi
for n in 0 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16; do ( echo >> /proc/1/fd/$n ) 2> /dev/null && echo wrote-$n; done
echo looked`},
		Dir: folder, WaitDelay: time.Second, ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{folder}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	code, err := proc.Wait()
	got := out.String()
	if err != nil || code != 0 || !strings.Contains(got, "pid1-is-the-init") || !strings.Contains(got, "looked") {
		t.Fatalf("the session = (%d, %v), want it to look at its process init:\n%s", code, err, got)
	}
	if !strings.Contains(got, "descriptors-refused") || strings.Contains(got, "wrote-") {
		t.Errorf("the session reached a descriptor of its process init:\n%s", got)
	}
}
