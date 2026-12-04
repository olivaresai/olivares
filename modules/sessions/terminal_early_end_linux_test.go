// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A shell that ends before it took any input is what a person sees when the host refuses
// something the shell needs at its start (a system call, a file). These tests make the
// person's real shell end that way through its own start file, which the person writes from
// a first terminal, and read the answers the routes give for the second.

// endAtStart has the person's next shells run line when they start, and ends the terminal
// it was typed into: a terminal that took input ends as it always did.
func (a *terminalAPI) endAtStart(t *testing.T, line string) {
	t.Helper()
	if filepath.Base(terminalProgram()) != "bash" {
		t.Skip("the start file of this test is bash's; this host's terminals run " + terminalProgram())
	}
	started := a.start(a.admin)
	if started.code != http.StatusCreated {
		t.Fatalf("start = %d %s", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin,
		map[string]any{"data": "printf '%s\\n' '" + line + "' > \"$HOME/.bash_profile\"; printf '%s\\n' '" + line + "' > \"$HOME/.bashrc\"; exit\r"}, tenantHdr(a.tenant))
	if in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	seen := collect(t, out, "\x00exit:")
	if frame := seen[strings.Index(seen, "\x00exit:")+len("\x00exit:"):]; frame != `{"code":0}` {
		t.Fatalf("a terminal that took input ended with the frame %s, want {\"code\":0}", frame)
	}
	waitFor(t, "the terminal that took input is gone", func() bool {
		return a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "x"}, tenantHdr(a.tenant)).code == http.StatusNotFound
	})
}

// closesOf are the recorded closes of the tenant's terminals, oldest first.
func (a *terminalAPI) closesOf(t *testing.T) []map[string]any {
	t.Helper()
	var metas []map[string]any
	ctx := context.Background()
	if err := a.h.st.View(ctx, a.tenant, func(sc store.Scope) error {
		// A walked event does not carry its metadata; the stored canonical string does.
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("canonical audit read unavailable")
		}
		return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != "sessions.terminal.close" {
				return nil
			}
			var recorded map[string]any
			if err := json.Unmarshal([]byte(meta), &recorded); err != nil {
				return err
			}
			metas = append(metas, recorded)
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return metas
}

func TestATerminalWhoseShellEndsAtItsStartSaysWhatEndedIt(t *testing.T) {
	for _, tc := range []struct {
		name, line, cause, signal, code string
	}{
		{"by a signal", "kill -SYS $$", "it was ended by signal SIGSYS: the system refused a system call it made", "SIGSYS", "-1"},
		{"by its own exit", "exit 7", "it exited with status 7", "", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTerminalAPI(t)
			logs := &runtimeObserverLogs{}
			a.h.m.log = slog.New(logs)
			a.endAtStart(t, tc.line)

			started := a.start(a.admin)
			if started.code != http.StatusCreated {
				t.Fatalf("start = %d %s", started.code, started.raw)
			}
			id, _ := started.body["terminal"].(string)
			why := "the shell ended before it took any input: " + tc.cause

			// The stream the console opens next answers with what the shell printed and what ended it.
			exitFrame := func() map[string]any {
				t.Helper()
				out, cancel := a.stream(t, a.admin, id, 0)
				defer cancel()
				seen := collect(t, out, "\x00exit:")
				var frame map[string]any
				if err := json.Unmarshal([]byte(seen[strings.Index(seen, "\x00exit:")+len("\x00exit:"):]), &frame); err != nil {
					t.Fatalf("exit frame: %v in %q", err, seen)
				}
				return frame
			}
			frame := exitFrame()
			signal, _ := frame["signal"].(string)
			if fmt.Sprint(frame["code"]) != tc.code || frame["reason"] != why || signal != tc.signal {
				t.Fatalf("exit frame = %v, want code %s, reason %q, signal %q", frame, tc.code, why, tc.signal)
			}
			// It is still there for a reader that comes a moment later, and says the same.
			if again := exitFrame(); again["reason"] != why {
				t.Fatalf("a second stream answered %v, want the reason %q", again, why)
			}
			// It takes no input, and says why.
			in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo x\r"}, tenantHdr(a.tenant))
			if in.code != http.StatusGone || !strings.Contains(in.raw, tc.cause) {
				t.Fatalf("input = %d %s, want 410 with %q", in.code, in.raw, tc.cause)
			}
			size := a.h.doJSON(http.MethodPost, a.path("/"+id+"/size"), a.admin, map[string]any{"rows": 30, "cols": 100}, tenantHdr(a.tenant))
			if size.code != http.StatusGone {
				t.Fatalf("size = %d %s, want 410", size.code, size.raw)
			}
			// It is not a terminal to use: not listed, and it holds none of the person's four.
			listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant))
			if items, _ := listed.body["items"].([]any); listed.code != http.StatusOK || len(items) != 0 {
				t.Fatalf("list = %d %s, want no terminal", listed.code, listed.raw)
			}

			// The ledger's close carries the cause.
			var last map[string]any
			waitFor(t, "the close of the ended shell is recorded", func() bool {
				closes := a.closesOf(t)
				if len(closes) < 2 {
					return false
				}
				last = closes[len(closes)-1]
				return true
			})
			recorded, _ := last["signal"].(string)
			if last["before_input"] != true || fmt.Sprint(last["exit_code"]) != tc.code || recorded != tc.signal || last["reason"] != "exit" {
				t.Fatalf("recorded close = %v, want before_input, exit_code %s, signal %q, reason exit", last, tc.code, tc.signal)
			}
			// The first terminal took input: its close is recorded as before.
			if first := a.closesOf(t)[0]; first["before_input"] != nil || first["signal"] != nil || fmt.Sprint(first["exit_code"]) != "0" {
				t.Fatalf("the close of a terminal that took input = %v, want exit_code 0 and no cause", first)
			}
			// The engine's log has one line with the same cause.
			var line string
			logs.mu.Lock()
			for _, r := range logs.records {
				if r.Message != "sessions: a terminal's shell ended before it took any input" {
					continue
				}
				r.Attrs(func(attr slog.Attr) bool {
					line += attr.Key + "=" + attr.Value.String() + " "
					return true
				})
			}
			logs.mu.Unlock()
			for _, want := range []string{"terminal=" + id + " ", "exit_code=" + tc.code + " ", "signal=" + tc.signal + " ", "cause=" + tc.cause + " "} {
				if !strings.Contains(line, want) {
					t.Fatalf("the engine's log line is %q, want %q in it", line, want)
				}
			}

			// Closing it removes it, as closing any terminal does.
			if closed := a.h.do(http.MethodDelete, a.path("/"+id), a.admin, tenantHdr(a.tenant)); closed.code != http.StatusOK {
				t.Fatalf("close = %d %s", closed.code, closed.raw)
			}
			if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "x"}, tenantHdr(a.tenant)); in.code != http.StatusNotFound {
				t.Fatalf("input after close = %d, want 404", in.code)
			}
		})
	}
}

// Shells that keep ending at their start do not use up the person's terminals, and only the
// latest of those ends stay to be read.
func TestTerminalsThatEndedAtTheirStartHoldNoneOfThePersonsTerminals(t *testing.T) {
	a := newTerminalAPI(t)
	a.endAtStart(t, "exit 3")
	var ids []string
	for i := 0; i < terminalMaxPerPerson+2; i++ {
		started := a.start(a.admin)
		if started.code != http.StatusCreated {
			t.Fatalf("start %d = %d %s", i, started.code, started.raw)
		}
		id, _ := started.body["terminal"].(string)
		out, cancel := a.stream(t, a.admin, id, 0)
		collect(t, out, "\x00exit:")
		cancel()
		ids = append(ids, id)
	}
	input := func(id string) int {
		return a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "x"}, tenantHdr(a.tenant)).code
	}
	for _, id := range ids[:2] {
		waitFor(t, "the oldest ended terminals are gone", func() bool { return input(id) == http.StatusNotFound })
	}
	for _, id := range ids[2:] {
		if code := input(id); code != http.StatusGone {
			t.Fatalf("input to one of the latest %d ended terminals = %d, want 410", terminalMaxPerPerson, code)
		}
	}
}
