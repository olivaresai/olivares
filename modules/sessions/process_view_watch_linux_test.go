// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// secondPersonSays is what every child the engine ends for a second person says ended it.
const secondPersonSays = "a second person joined this server"

// TestASecondPersonEndsWhatSeesTheHostsProcesses (owner's decision on): on a host that
// cannot give a private view of processes, a session, a terminal and an SFTP session started
// while the server had one person see the host's processes. When a second person joins, the engine ends each of them and says why, and a
// resumed session runs with a view of only its own processes.
func TestASecondPersonEndsWhatSeesTheHostsProcesses(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	asAHostWithoutAProcessViewForOnePerson(t)
	hostView := func(t *testing.T, who string, state confine.State) {
		t.Helper()
		if state.Mode != confine.ModeLandlock || !strings.Contains(state.Reason, "a single person on this server") {
			t.Fatalf("%s on a server of one person: confinement %q, want the host's view of processes", who, state)
		}
	}

	t.Run("a session, and its resume", func(t *testing.T) {
		// Only the process view's count names two people: the module's own count, which its
		// owner policy for logins reads, stays at the harness's one person.
		serverOfPeople(t, nil, 1)
		m, st, tenant, prof := openCodeHarness(t, AuthSourceAccountHome)
		ctx := context.Background()
		setOpenCodeFixture(t, prof, openCodeFixture{SessionID: "ses-second-person"})
		first, err := openCodeLaunch(t, m, tenant, prof)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, first.RunRef, "user:u1", model.ActorUser) })
		lr, ok := m.rt.getLive(tenant, first.RunRef)
		if !ok {
			t.Fatal("the session is not live")
		}
		state, _ := confinementOf(lr.proc)
		hostView(t, "the session", state)

		serverOfPeople(t, nil, 2)
		waitFor(t, "the session to stop", func() bool {
			d, err := m.getRun(ctx, tenant, first.RunRef)
			return err == nil && d.State == stateStopped
		})
		said := false
		for _, ev := range listRunEvents(t, st, tenant, first.RunRef) {
			if ev.Event == "stopped" && strings.Contains(ev.Detail, secondPersonSays) && strings.Contains(ev.Detail, "resume") {
				said = true
			}
		}
		if !said {
			t.Fatalf("the session stopped without saying a second person joined: %+v", listRunEvents(t, st, tenant, first.RunRef))
		}

		setOpenCodeFixture(t, prof, openCodeFixture{RecordPath: filepath.Join(prof.ConfigHome, "resume.json"), ResumeEmptyObject: true})
		resumed, err := m.resumeRun(ctx, tenant, first.RunRef, "user:u1", model.ActorUser, "")
		if err != nil {
			t.Fatalf("resume: %v", err)
		}
		t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, resumed.RunRef, "user:u1", model.ActorUser) })
		again, ok := m.rt.getLive(tenant, first.RunRef)
		if !ok {
			t.Fatal("the resumed session is not live")
		}
		if state, _ := confinementOf(again.proc); state.Mode != confine.ModeLandlock || strings.Contains(state.Reason, "single person") {
			t.Fatalf("the resumed session: confinement %q, want a view of only its own processes", state)
		}
		// It keeps running: the engine ends only what sees the host's processes. The resume
		// continues the turn the engine cut, so once that turn ends the session may be idle.
		time.Sleep(6 * time.Second)
		if d, err := m.getRun(ctx, tenant, first.RunRef); err != nil || (d.State != stateRunning && d.State != stateIdle) {
			t.Fatalf("the resumed session = %q, %v; want it still running or idle", d.State, err)
		}
		if _, ok := m.rt.getLive(tenant, first.RunRef); !ok {
			t.Fatal("the resumed session was ended")
		}
	})

	t.Run("a terminal", func(t *testing.T) {
		serverOfPeople(t, nil, 1)
		a := newTerminalAPI(t)
		started := a.start(a.admin)
		id, _ := started.body["terminal"].(string)
		if started.code != http.StatusCreated || id == "" {
			t.Fatalf("start = %d %s", started.code, started.raw)
		}
		reason, _ := started.body["confinement_reason"].(string)
		hostView(t, "the terminal", confine.State{Mode: confine.Mode(fmt.Sprint(started.body["confinement"])), Reason: reason})
		out, stop := a.stream(t, a.admin, id, 0)
		defer stop()

		serverOfPeople(t, nil, 2)
		seen := collect(t, out, "\x00exit:")
		if exit := seen[strings.Index(seen, "\x00exit:"):]; !strings.Contains(exit, secondPersonSays) {
			t.Fatalf("the terminal's exit frame %q does not say a second person joined", exit)
		}
		waitFor(t, "the close entry", func() bool {
			return len(startEntryMeta(t, a.h.st, a.tenant, "sessions.terminal.close")) == 1
		})
		if got := startEntryMeta(t, a.h.st, a.tenant, "sessions.terminal.close")[0]["reason"]; got != "second_person" {
			t.Fatalf("the terminal's close entry says %v, want second_person", got)
		}
	})

	t.Run("an SFTP session", func(t *testing.T) {
		serverOfPeople(t, nil, 1)
		r := newSFTPRig(t)
		key, _ := r.connect(r.person(func(auth.TrusteeRight) bool { return false }))
		open := r.command(key)
		in, err := open.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		open.Stdout, open.Stderr = &stderr, &stderr
		if err := open.Start(); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintln(in, "ls")
		waitFor(t, "the session to open", func() bool { return r.openSessions() == 1 })
		var starts []map[string]any
		waitFor(t, "the start entry", func() bool {
			starts = startEntryMeta(t, r.st, r.tenant, "sessions.sftp.start")
			return len(starts) == 1
		})
		reason, _ := starts[0]["confinement_reason"].(string)
		hostView(t, "the SFTP session", confine.State{Mode: confine.Mode(fmt.Sprint(starts[0]["confinement"])), Reason: reason})

		serverOfPeople(t, nil, 2)
		waitFor(t, "the session to end", func() bool { return r.openSessions() == 0 })
		_ = in.Close()
		ended := make(chan error, 1)
		go func() { ended <- open.Wait() }()
		select {
		case <-ended:
		case <-time.After(testHangBound):
			_ = open.Process.Kill()
			t.Fatal("the client stayed connected")
		}
		if !strings.Contains(stderr.String(), secondPersonSays) {
			t.Errorf("the SFTP client was not told a second person joined: %q", stderr.String())
		}
		waitFor(t, "the end entry", func() bool { return len(startEntryMeta(t, r.st, r.tenant, "sessions.sftp.end")) == 1 })
		if got := startEntryMeta(t, r.st, r.tenant, "sessions.sftp.end")[0]["reason"]; got != "second_person" {
			t.Fatalf("the SFTP end entry says %v, want second_person", got)
		}
	})
}

// TestAnUnreadablePeopleCountEndsWhatSeesTheHostsProcesses: the count is read deny closed. A
// count that cannot be read is two or more people, so a terminal that sees the host's
// processes is ended as it is when a second person joins.
func TestAnUnreadablePeopleCountEndsWhatSeesTheHostsProcesses(t *testing.T) {
	requireIsolationHost(t)
	serverOfPeople(t, nil, 1)
	asAHostWithoutAProcessViewForOnePerson(t)
	a := newTerminalAPI(t)
	started := a.start(a.admin)
	id, _ := started.body["terminal"].(string)
	if started.code != http.StatusCreated || id == "" {
		t.Fatalf("start = %d %s", started.code, started.raw)
	}
	out, stop := a.stream(t, a.admin, id, 0)
	defer stop()
	UseServerPeople(func(context.Context, int) (int, bool, error) {
		return 0, false, fmt.Errorf("the directory of people is unavailable")
	})
	seen := collect(t, out, "\x00exit:")
	if exit := seen[strings.Index(seen, "\x00exit:"):]; !strings.Contains(exit, secondPersonSays) {
		t.Fatalf("the terminal's exit frame %q does not say why it ended", exit)
	}
}

// A session whose start ran its worktree's setup in the background is supervised through the
// handle that became its tool's process (runtime_launch_background.go): the watch finds the
// tool's view of processes there, so a second person ends it like any other session. With one
// person the watch only counts what it found.
func TestTheWatchFindsASessionWhoseSetupRanInTheBackground(t *testing.T) {
	serverOfPeople(t, nil, 1)
	m, _, tenant, _ := newRuntimeHarness(t)
	tool := &fakeProc{out: make(chan OutputFrame), stopped: make(chan struct{})}
	t.Cleanup(func() { tool.finish(0) })
	start := newPreparingProcess(func() {})
	start.resolve(abiReportingProcess{Process: tool, state: confine.State{Mode: confine.ModeLandlock, Reason: singlePersonProcessView}})
	lr := &liveRun{tenant: tenant, runRef: "run-background-setup", proc: start}
	m.rt.putLive(lr)
	t.Cleanup(func() { m.rt.dropLive(tenant, lr.runRef) })
	if found := m.endHostProcessViews(); found != 1 {
		t.Fatalf("the watch found %d children that see the host's processes, want the session whose setup ran in the background", found)
	}
}

// asAHostWithoutAProcessViewForOnePerson makes privateProcesses stand for a host that cannot
// give a confined child a private view of processes while the server has one person, the only
// place a child still sees the host's processes since a one-person child has its private view, and gives the view
// from two people on (or when the count cannot be read).
func asAHostWithoutAProcessViewForOnePerson(t *testing.T) {
	t.Helper()
	saved := privateProcesses
	privateProcesses = func(cmd *exec.Cmd) error {
		if onePersonServer(context.Background()) {
			return fmt.Errorf("%w: a host that cannot (test)", confine.ErrProcessViewUnavailable)
		}
		return saved(cmd)
	}
	t.Cleanup(func() { privateProcesses = saved })
}
