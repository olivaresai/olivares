// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The session's Git child (run_git.go) is a confined child like every other (review of
// round 2, finding 1). Session Git refuses a command filter by reading the configuration in
// one child before it runs the command in the next, and a person's terminal and SFTP may
// write the folder's .git/config, so a filter written between the two runs in that child: a
// person's own program. These tests run one through the real stage call.

// stageThroughAFilter stages a file with the real stage call while the repository's
// .git/config gains and loses a clean filter, as a loop in a person's terminal would write
// it, until a call's command has run the filter: made is the file the filter leaves, and
// body what it does before it passes its input on.
func stageThroughAFilter(t *testing.T, g sessionGit, body, made string) {
	t.Helper()
	script := filepath.Join(g.dir, "arrived-filter.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\ncat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.dir, ".gitattributes"), []byte("*.arrived filter=arrived\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(g.dir, ".git", "config")
	without, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	with := append(append([]byte{}, without...), []byte("\n[filter \"arrived\"]\n\tclean = sh '"+script+"'\n")...)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for on := true; ; on = !on {
			next := without
			if on {
				next = with
			}
			if os.WriteFile(config+".next", next, 0o600) == nil {
				_ = os.Rename(config+".next", config)
			}
			select {
			case <-stop:
				_ = os.WriteFile(config, without, 0o600)
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	refused, staged := 0, 0
	const maxStageCalls = 240
	for i := 0; i < maxStageCalls; i++ {
		if err := os.WriteFile(filepath.Join(g.dir, "probe.arrived"), []byte(fmt.Sprintf("round %d\n", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		err := g.stage(context.Background(), []string{"probe.arrived"}, false)
		if _, statErr := os.Stat(made); statErr == nil {
			return
		}
		switch {
		case err == nil:
			staged++
		case errors.Is(err, gitpublish.ErrLocalInput):
			refused++ // the configuration check read the filter and refused the call
		default:
			t.Fatalf("stage: %v", err)
		}
	}
	t.Fatalf("no stage call ran the filter in %d calls (%d refused by the configuration check, %d staged without it)", maxStageCalls, refused, staged)
}

// TestSessionGitChildSeesOnlyItsOwnProcesses: on a server of two or more people a program
// that runs in the session's Git child sees no process but its own, under the session's
// process init: not the engine, and so not another person's session.
func TestSessionGitChildSeesOnlyItsOwnProcesses(t *testing.T) {
	g := gitPanelFixture(t)
	confine.RequireProcessView(t)
	serverOfPeople(t, nil, 2)
	saw := filepath.Join(g.dir, "filter-saw")
	stageThroughAFilter(t, g, `{ if [ -e /proc/`+strconv.Itoa(os.Getpid())+` ]; then echo sees-the-engine; else echo own-view; fi
tr '\0' ' ' < /proc/1/cmdline; echo
ls /proc | grep -c '^[0-9][0-9]*$'; } > '`+saw+`.part' 2>&1
mv '`+saw+`.part' '`+saw+`'`, saw)
	raw, err := os.ReadFile(saw)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("the filter reported %q, want its view, PID 1 and a process count", raw)
	}
	if lines[0] != "own-view" || !strings.Contains(lines[1], processInitArg) {
		t.Errorf("a filter in the session's Git child: %s, %s processes in view, PID 1 is %q; want only its own processes, under the session's process init", lines[0], lines[2], lines[1])
	}
}

// TestSessionGitIsRefusedWhenTwoPeopleAndNoProcessView: where the host cannot give that view,
// session Git is refused with the cause on a server of two or more people, as every other
// confined child is, and git never runs.
func TestSessionGitIsRefusedWhenTwoPeopleAndNoProcessView(t *testing.T) {
	g := gitPanelFixture(t)
	withoutProcessView(t)
	serverOfPeople(t, nil, 2)
	if err := os.WriteFile(filepath.Join(g.dir, "README"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := g.stage(context.Background(), []string{"README"}, false)
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != "" {
		t.Errorf("session Git staged %q without a private view of processes on a server with two people", got)
	}
	wantRunErr(t, err, http.StatusBadGateway, "private view of processes")
}

// TestSessionGitChildEndsWhatItLeftRunning: the session guard stands in front of the Git child
// too, so what a program started there and left running, out of its process group, ends with
// the Git command. A server with a single person on a host that cannot give a private view of
// processes (the only place the child keeps the host's view), where the
// guard alone ends it.
func TestSessionGitChildEndsWhatItLeftRunning(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid(1) is not installed here")
	}
	g := gitPanelFixture(t)
	serverOfPeople(t, nil, 1)
	asAHostWithoutAProcessViewForOnePerson(t)
	left := filepath.Join(g.dir, "filter-left")
	stageThroughAFilter(t, g, `setsid sleep 600 </dev/null >/dev/null 2>&1 &
echo $! > '`+left+`.part'
mv '`+left+`.part' '`+left+`'`, left)
	pid := waitForPID(t, left)
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }() // never leave the sleep behind
	if !endsWithin(pid, 5*time.Second) {
		t.Errorf("process %d, which a filter left running, outlived the session's Git child", pid)
	}
}
