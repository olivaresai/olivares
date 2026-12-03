// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"crypto/rand"
	"os"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestASessionCannotInspectTheEnginesProcess: beside its environment and memory
// (TestASessionCannotReadTheEnginesEnvironment), a confined session child on a server with a
// single person cannot list the engine's descriptors (/proc/<engine>/fd), follow one, read their
// details (fdinfo, listed or one), read its command line, follow its root or working-directory
// links, or attach to it with ptrace (the engine is not the
// person's process, however many people the server has). The child runs as the engine's user, so
// the kernel's user check refuses none of them: its private view of processes, where the engine
// is not seen, and its confinement do. The unconfined probe is the control: it reaches every one
// of them, so a refusal below is the child's, not a probe that cannot see.
func TestASessionCannotInspectTheEnginesProcess(t *testing.T) {
	requireIsolationHost(t)
	serverOfPeople(t, nil, 1)
	marker := make([]byte, 32)
	if _, err := rand.Read(marker); err != nil {
		t.Fatal(err)
	}
	open := probeEngine(t, nil, marker)
	if open["fd"] != "ok" || open["cmdline"] != "ok" {
		t.Fatalf("unconfined control: %v; want the probe to list the engine's descriptors and read its command line", open)
	}
	t.Logf("unconfined control: fd %s, fdinfo %s, cmdline %s, root %s, cwd %s, ptrace %s",
		open["fd"], open["fdinfo"], open["cmdline"], open["root"], open["cwd"], open["ptrace"])

	got := probeEngine(t, &confine.Policy{ReadWrite: []string{t.TempDir()}}, marker)
	if got["self-environ"] != "ok" {
		t.Fatalf("a confined child could not read its own environment (%v): the probe proves nothing", got)
	}
	rows := []struct{ probe, what string }{
		{"fd", "list the engine's descriptor numbers"},
		{"cmdline", "read the engine's command line"},
		{"fd-0", "follow one of the engine's descriptors"},
		{"fdinfo", "list the engine's descriptor details"},
		{"fdinfo-0", "read a descriptor's details"},
		{"root", "follow the engine's root link"},
		{"cwd", "follow the engine's working-directory link"},
		{"ptrace", "attach to the engine with ptrace"},
	}
	if err := onePersonHostView(t); err != nil {
		// A host that cannot give the view keeps the host's view for a single person, and says so
		// (withPrivateProcesses): the kernel gives the descriptor numbers and the command line there.
		t.Logf("this host gives no private view of processes (%v): fd %s, cmdline %s not asserted", err, got["fd"], got["cmdline"])
		rows = rows[2:]
	}
	for _, row := range rows {
		if !keptFrom(got[row.probe]) {
			t.Errorf("a confined session child on a server of one person could %s: %s %q, want it refused or out of its view", row.what, row.probe, got[row.probe])
		}
	}
}

// onePersonHostView is why this host gives a confined child no private view of processes, or
// nil. Without the view a server of one person keeps the host's, where the kernel gives a
// child the engine's descriptor numbers and command line, so a test of those rows leaves them
// unasserted and says so. Under OLIVARES_TEST_REQUIRE_CONFINEMENT=1 the host must give the
// view (every shipped deployment does), and a host without it fails the test instead.
func onePersonHostView(t *testing.T) error {
	t.Helper()
	err := confine.ProcessViewUnavailable()
	if err != nil && os.Getenv(confine.RequireConfinementEnv) == "1" {
		t.Fatalf("%s=1 and this host gives a confined child no private view of processes (%v): "+
			"a session of a server of one person would list the engine's descriptors and read its command line here",
			confine.RequireConfinementEnv, err)
	}
	return err
}
