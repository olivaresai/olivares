// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A terminal whose shell ended before it took any input is kept, ended, so the person who
// opened it reads what ended it (keepEnded). These tests hold what may read it, and when it
// goes: only its opener while they hold the folder's rights, until its time is up or the
// engine restarts. They wait on the engine's own signals (the terminal kept, the terminal
// done), never on a sleep.

// endedEarlyWhy is how the reason of such a terminal's exit frame starts.
const endedEarlyWhy = "the shell ended before it took any input"

// watchKeptTerminals sets how long the engine keeps such a terminal, and has it say on the
// returned channel, each time it keeps one, the time the terminal is kept for; the timer is
// then armed as the engine arms it. Call it before the harness, so that the engine's own
// timer is put back only after the module stopped.
func watchKeptTerminals(t *testing.T, endedFor time.Duration) <-chan time.Duration {
	t.Helper()
	was, wasFor := terminalEndedTimer, terminalEndedFor
	t.Cleanup(func() { terminalEndedTimer, terminalEndedFor = was, wasFor })
	kept := make(chan time.Duration, 8)
	terminalEndedFor = endedFor
	terminalEndedTimer = func(d time.Duration, f func()) *time.Timer {
		kept <- d
		return was(d, f)
	}
	return kept
}

// keptTerminal is a person whose folder rights can be withdrawn, and a terminal of theirs
// whose shell ended at its start and that the engine kept for keptFor.
type keptTerminal struct {
	m       *Module
	tenant  model.TenantID
	folder  workspaceDTO
	opener  api.ModuleContext
	deny    *atomic.Bool
	term    *terminal
	keptFor time.Duration
}

func newKeptTerminal(t *testing.T, kept <-chan time.Duration, opts ...Option) *keptTerminal {
	t.Helper()
	if filepath.Base(terminalProgram()) != "bash" {
		t.Skip("the start file of this test is bash's; this host's terminals run " + terminalProgram())
	}
	m, _, tenant, _ := newRuntimeHarness(t, append([]Option{WithConfinement([]string{t.TempDir()}, false)}, opts...)...)
	m.UseAccountsRoot(t.TempDir()) // where each person's terminal HOME is kept, as the engine wires it
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	deny := new(atomic.Bool)
	opener := api.ModuleContext{
		Tenant:    tenant,
		Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3},
		Resource:  auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()},
		Admission: func(context.Context, auth.Request) bool { return !deny.Load() },
	}
	ctx := context.Background()
	start := func() *terminal {
		t.Helper()
		term, err := m.startTerminal(ctx, tenant, folder.WorkspaceRef, terminalWhoOf(opener), 24, 80)
		if err != nil {
			t.Fatalf("startTerminal: %v", err)
		}
		t.Cleanup(func() { term.close("test") })
		return term
	}
	// A first terminal has the person's next shells end at their start. It took input, so it
	// ends as any terminal does.
	first := start()
	if err := first.send(ctx, `printf '%s\n' 'kill -SYS $$' > "$HOME/.bash_profile"; printf '%s\n' 'kill -SYS $$' > "$HOME/.bashrc"; exit`+"\r"); err != nil {
		t.Fatalf("write the start file: %v", err)
	}
	select {
	case <-first.done():
	case <-time.After(testHangBound):
		t.Fatal("the terminal that wrote the start file did not end")
	}
	k := &keptTerminal{m: m, tenant: tenant, folder: folder, opener: opener, deny: deny, term: start()}
	select {
	case k.keptFor = <-kept:
	case <-time.After(testHangBound):
		t.Fatal("the engine did not keep the terminal whose shell ended at its start")
	}
	return k
}

// anotherPerson is someone else in the tenant who holds the same folder rights.
func (k *keptTerminal) anotherPerson() api.ModuleContext {
	other := k.opener
	other.Principal = auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3}
	other.Admission = func(context.Context, auth.Request) bool { return true }
	return other
}

// terminalRoute is one of the routes that name a terminal.
type terminalRoute struct{ method, suffix string }

var namedTerminalRoutes = []terminalRoute{
	{http.MethodPost, "/input"}, {http.MethodPost, "/size"}, {http.MethodGet, "/stream"}, {http.MethodDelete, ""},
}

// ask sends one request on the kept terminal's route as mc, and returns the answer.
func (k *keptTerminal) ask(mc api.ModuleContext, route terminalRoute) *httptest.ResponseRecorder {
	body := ""
	switch route.suffix {
	case "/input":
		body = `{"data":"echo x\r"}`
	case "/size":
		body = `{"rows":24,"cols":80}`
	}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	rc := chi.NewRouteContext()
	rc.URLParams.Add("ref", k.folder.WorkspaceRef)
	rc.URLParams.Add("tid", k.term.id)
	req := httptest.NewRequest(route.method, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	switch route.suffix {
	case "/input":
		k.m.handleTerminalInput(rec, req, mc)
	case "/size":
		k.m.handleTerminalSize(rec, req, mc)
	case "/stream":
		k.m.handleTerminalStream(rec, req, mc)
	default:
		k.m.handleCloseTerminal(rec, req, mc)
	}
	return rec
}

// exitFrame is the exit frame a stream answered, or nil when it answered none.
func exitFrame(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := rec.Body.String()
	at := strings.LastIndex(body, "event: exit\ndata: ")
	if at < 0 {
		return nil
	}
	var frame map[string]any
	data, _, _ := strings.Cut(body[at+len("event: exit\ndata: "):], "\n")
	if err := json.Unmarshal([]byte(data), &frame); err != nil {
		t.Fatalf("exit frame %q: %v", data, err)
	}
	return frame
}

// isGone reports whether the engine holds the kept terminal no more.
func (k *keptTerminal) isGone() bool {
	select {
	case <-k.term.done():
	default:
		return false
	}
	return k.m.terminals.get(k.term.id) == nil
}

func (k *keptTerminal) waitGone(t *testing.T, why string) {
	t.Helper()
	select {
	case <-k.term.done():
	case <-time.After(testHangBound):
		t.Fatalf("the kept terminal is still there %s", why)
	}
	if k.m.terminals.get(k.term.id) != nil {
		t.Fatalf("the kept terminal is done but still held %s", why)
	}
}

// answersNotFound has every route of the terminal answer 404 to mc, with nothing of it.
func (k *keptTerminal) answersNotFound(t *testing.T, who string, mc api.ModuleContext) {
	t.Helper()
	for _, route := range namedTerminalRoutes {
		rec := k.ask(mc, route)
		if body := rec.Body.String(); rec.Code != http.StatusNotFound || strings.Contains(body, endedEarlyWhy) || strings.Contains(body, "event: ") {
			t.Errorf("%s %s by %s = %d %q, want 404 and nothing of the terminal", route.method, route.suffix, who, rec.Code, body)
		}
	}
}

func TestATerminalThatEndedAtItsStartIsHiddenFromAnotherPerson(t *testing.T) {
	t.Run("while its opener holds the right", func(t *testing.T) {
		k := newKeptTerminal(t, watchKeptTerminals(t, terminalEndedFor))
		k.answersNotFound(t, "another person", k.anotherPerson())
		if k.isGone() {
			t.Fatal("another person's requests removed the kept terminal")
		}
		// Its opener still reads it, and what ended it.
		frame := exitFrame(t, k.ask(k.opener, terminalRoute{http.MethodGet, "/stream"}))
		if why, _ := frame["reason"].(string); !strings.HasPrefix(why, endedEarlyWhy) || frame["signal"] != "SIGSYS" {
			t.Fatalf("its opener's stream ended with %v, want the reason %q… and the signal SIGSYS", frame, endedEarlyWhy)
		}
		if in := k.ask(k.opener, terminalRoute{http.MethodPost, "/input"}); in.Code != http.StatusGone || !strings.Contains(in.Body.String(), endedEarlyWhy) {
			t.Fatalf("its opener's input = %d %s, want 410 with the cause", in.Code, in.Body.String())
		}
	})

	t.Run("after its opener's right was withdrawn", func(t *testing.T) {
		k := newKeptTerminal(t, watchKeptTerminals(t, terminalEndedFor))
		k.deny.Store(true)
		for i, route := range namedTerminalRoutes {
			rec := k.ask(k.opener, route)
			body := rec.Body.String()
			// The first request is refused for the lost right (403, or 404 where the folder
			// itself is no longer the person's to see), and that proven loss removes the
			// terminal, as it ends a running one: the requests after it find nothing (404),
			// which is what tells the console the shell is gone.
			refused := rec.Code == http.StatusForbidden || rec.Code == http.StatusNotFound
			if i > 0 {
				refused = rec.Code == http.StatusNotFound
			}
			if !refused || strings.Contains(body, endedEarlyWhy) || strings.Contains(body, "event: ") {
				t.Errorf("%s %s by its opener without the right = %d %q, want a refusal and nothing of the terminal", route.method, route.suffix, rec.Code, body)
			}
		}
		k.waitGone(t, "after its opener lost the right")
		// It does not come back with the right.
		k.deny.Store(false)
		k.answersNotFound(t, "its opener, whose right came back", k.opener)
		k.answersNotFound(t, "another person", k.anotherPerson())
	})
}

func TestATerminalThatEndedAtItsStartIsGoneAfterItsTime(t *testing.T) {
	if terminalEndedFor != 10*time.Minute {
		t.Fatalf("a terminal whose shell ended at its start is kept for %s, want ten minutes", terminalEndedFor)
	}
	const shortened = time.Millisecond
	k := newKeptTerminal(t, watchKeptTerminals(t, shortened))
	if k.keptFor != shortened {
		t.Fatalf("the terminal is kept for %s, want the %s set", k.keptFor, shortened)
	}
	k.waitGone(t, "after its time")
	k.answersNotFound(t, "its opener", k.opener)
}

func TestATerminalThatEndedAtItsStartIsGoneAfterARestart(t *testing.T) {
	// A server that keeps terminal histories across a restart keeps none of this one.
	root := t.TempDir()
	k := newKeptTerminal(t, watchKeptTerminals(t, terminalEndedFor), WithTerminalHistoryRoot(root))
	if frame := exitFrame(t, k.ask(k.opener, terminalRoute{http.MethodGet, "/stream"})); frame == nil {
		t.Fatal("its opener could not read the kept terminal before the restart")
	}
	ctx := context.Background()
	if err := k.m.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	k.waitGone(t, "after the engine stopped")
	if err := k.m.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	if held := k.m.terminals.get(k.term.id); held != nil {
		t.Fatalf("the restarted engine holds the terminal again (restored %v)", held.restored)
	}
	k.answersNotFound(t, "its opener", k.opener)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("ref", k.folder.WorkspaceRef)
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	k.m.handleListTerminals(rec, req, k.opener)
	var listed struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); rec.Code != http.StatusOK || err != nil || len(listed.Items) != 0 {
		t.Fatalf("its opener's list after the restart = %d %s, want 200 and no terminal", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, k.tenant.String(), k.term.id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("history at rest after the restart: %v, want none", err)
	}
}
