// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Under SELinux confinement (olivares_t), TERM-75 grants olivares_terminal_t devpts_t:chr_file open
// for /dev/tty only because every terminal runs in its own private devpts instance. Even on a
// one-person server, a terminal MUST fail closed rather than fall back to singlePersonProcessView
// with shared /dev/pts.
func TestSELinuxConfinedTerminalRequiresPrivatePtsEvenOnOnePersonServer(t *testing.T) {
	prevPrivate := privateProcesses
	prevCurrent := selinuxCurrentAttrFile
	prevPeople := serverPeople.Load()
	t.Cleanup(func() {
		privateProcesses = prevPrivate
		selinuxCurrentAttrFile = prevCurrent
		if prevPeople != nil {
			serverPeople.Store(prevPeople)
		} else {
			serverPeople.Store(nil)
		}
	})
	UseServerPeople(func(context.Context, int) (int, bool, error) { return 1, false, nil })
	privateProcesses = func(*exec.Cmd) error { return confine.ErrProcessViewUnavailable }

	curPath := filepath.Join(t.TempDir(), "current")
	if err := os.WriteFile(curPath, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	selinuxCurrentAttrFile = curPath

	dir := t.TempDir()
	spec := LaunchSpec{
		Dir:                   dir,
		Confinement:           &confine.Policy{ReadWrite: []string{dir}},
		ConfinementExecDomain: confine.TerminalDomain,
	}
	cmd := exec.Command("/bin/sh", "-c", "true")
	_, _, err := withPrivateProcesses(t.Context(), cmd, spec, nil, confine.State{Mode: confine.ModeLandlock, ABI: 5})
	if err == nil {
		t.Fatalf("expected SELinux-confined terminal to fail closed without private /dev/pts")
	}
	var re *runErr
	if !strings.Contains(err.Error(), "private /dev/pts") || !strings.Contains(err.Error(), "olivares_terminal_t") {
		t.Fatalf("unexpected refusal message: %v", err)
	}
	if ok := func() bool {
		if r, ok := err.(*runErr); ok {
			re = r
			return true
		}
		return false
	}(); !ok || re.status != http.StatusBadGateway {
		t.Fatalf("expected 502 runErr, got %T (%v)", err, err)
	}

	// Outside olivares_t (non-SELinux / unconfined), a one-person server keeps the existing fallback.
	if err := os.WriteFile(curPath, []byte("unconfined_u:unconfined_r:unconfined_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, _, err := withPrivateProcesses(t.Context(), cmd, spec, nil, confine.State{Mode: confine.ModeLandlock, ABI: 5})
	if err != nil {
		t.Fatalf("unconfined one-person terminal should keep fallback, got err=%v", err)
	}
	if !strings.Contains(state.Reason, singlePersonProcessView) {
		t.Fatalf("unconfined one-person fallback reason = %q; want singlePersonProcessView", state.Reason)
	}
}
