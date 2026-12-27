// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// terminalAPI is a harness with confinement wired, one registered folder and a real
// HTTP server in front of the engine, because the stream is a long response.
type terminalAPI struct {
	h      *harness
	srv    *httptest.Server
	tenant model.TenantID
	admin  string
	ref    string
	root   string // the folder's root
}

func newTerminalAPI(t *testing.T, opts ...Option) *terminalAPI {
	t.Helper()
	h := newHarness(t, New(append([]Option{WithConfinement([]string{t.TempDir()}, false)}, opts...)...))
	h.m.UseAccountsRoot(t.TempDir()) // where each person's terminal HOME is kept, as the engine wires it
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "terminals")
	root := t.TempDir()
	folder := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
	if folder.code != http.StatusCreated {
		t.Fatalf("register folder = %d %s", folder.code, folder.raw)
	}
	srv := httptest.NewServer(h.srv.Handler())
	t.Cleanup(srv.Close)
	return &terminalAPI{h: h, srv: srv, tenant: tenant, admin: admin, ref: folder.body["workspace_ref"].(string), root: root}
}

func (a *terminalAPI) path(suffix string) string {
	return "/v1/m/sessions/workspaces/" + a.ref + "/terminals" + suffix
}

func (a *terminalAPI) start(token string) resp {
	return a.h.doJSON(http.MethodPost, a.path(""), token, map[string]any{"rows": 24, "cols": 80}, tenantHdr(a.tenant))
}

// stream opens the output of a terminal and returns the decoded bytes as they arrive.
func (a *terminalAPI) stream(t *testing.T, token, id string, from uint64) (<-chan string, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.srv.URL+a.path("/"+id+"/stream?from="+strconv.FormatUint(from, 10)), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Olivares-Tenant", a.tenant.String())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("stream = %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				var d struct {
					Data string `json:"d"`
				}
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d)
				switch event {
				case "out":
					b, _ := base64.StdEncoding.DecodeString(d.Data)
					out <- string(b)
				case "exit":
					out <- "\x00exit:" + strings.TrimPrefix(line, "data: ")
				case "replay":
					out <- "\x00replay:" + strings.TrimPrefix(line, "data: ")
				}
			}
		}
	}()
	return out, cancel
}

func collect(t *testing.T, out <-chan string, want string) string {
	t.Helper()
	var seen bytes.Buffer
	timeout := time.After(testHangBound)
	for !strings.Contains(seen.String(), want) {
		select {
		case s, ok := <-out:
			if !ok {
				t.Fatalf("the stream ended before %q, saw %q", want, seen.String())
			}
			seen.WriteString(s)
		case <-timeout:
			t.Fatalf("waiting for %q, saw %q", want, seen.String())
		}
	}
	return seen.String()
}

func TestTerminalAPIStartTypeAndClose(t *testing.T) {
	a := newTerminalAPI(t)
	started := a.start(a.admin)
	if started.code != http.StatusCreated {
		t.Fatalf("start = %d %s", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	// The console names the shell in the drawer's title row.
	if shell, _ := started.body["shell"].(string); shell != filepath.Base(terminalProgram()) {
		t.Fatalf("start names the shell %q, want %q", shell, filepath.Base(terminalProgram()))
	}
	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo ans-$((6*7))\r"}, tenantHdr(a.tenant))
	if in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	collect(t, out, "ans-42")
	size := a.h.doJSON(http.MethodPost, a.path("/"+id+"/size"), a.admin, map[string]any{"rows": 30, "cols": 100}, tenantHdr(a.tenant))
	if size.code != http.StatusOK {
		t.Fatalf("size = %d %s", size.code, size.raw)
	}
	closed := a.h.do(http.MethodDelete, a.path("/"+id), a.admin, tenantHdr(a.tenant))
	if closed.code != http.StatusOK {
		t.Fatalf("close = %d %s", closed.code, closed.raw)
	}
	collect(t, out, "\x00exit")
	again := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "x"}, tenantHdr(a.tenant))
	if again.code != http.StatusNotFound {
		t.Fatalf("input after close = %d, want 404", again.code)
	}
}

// A terminal this host cannot confine says what the host is missing, not an internal error.
func TestTerminalAPISaysWhatTheHostIsMissing(t *testing.T) {
	a := newTerminalAPI(t)
	saved := confineCommand
	t.Cleanup(func() { confineCommand = saved })
	// Longer than an answer that is cut short (redactErr): the way out is at its end.
	missing := &confine.HostLimitError{Msg: "this host lacks a setting" + strings.Repeat(" that a session needs", 10) + "; set it"}
	confineCommand = func(context.Context, confine.Policy, bool, *os.File, []confine.ReadFile, []*os.File, []string, []confine.ReadFile, string, string, ...string) (*exec.Cmd, confine.State, error) {
		return nil, confine.State{Mode: confine.ModeLandlock}, missing
	}
	if got := a.start(a.admin); got.code != http.StatusBadGateway || !strings.Contains(got.raw, missing.Msg) {
		t.Fatalf("start = %d %s, want 502 with what the host lacks", got.code, got.raw)
	}
	if err := sftpStartErr(missing); !strings.Contains(err.Error(), missing.Msg) {
		t.Errorf("an SFTP session says %q, want what the host lacks", err)
	}
	if err := terminalNetworkErr(missing); !strings.Contains(err.Error(), missing.Msg) {
		t.Errorf("a terminal without its network boundary says %q, want what the host lacks", err)
	}
}

// A terminal whose shell the kernel does not start in its namespaces names the container's options
// that allow them, as a session of a tool does: before, it said "operation not permitted" alone.
func TestTerminalAPIStartTheKernelRefusesNamesTheContainersOptions(t *testing.T) {
	a := newTerminalAPI(t)
	savedCommand, savedMissing := confineCommand, hostBoundaryMissing
	t.Cleanup(func() { confineCommand, hostBoundaryMissing = savedCommand, savedMissing })
	refused := &os.PathError{Op: "fork/exec", Path: "/proc/self/exe", Err: syscall.EPERM}
	confineCommand = func(ctx context.Context, p confine.Policy, required bool, folder *os.File, judged []confine.ReadFile, files []*os.File, noDelete []string, readFiles []confine.ReadFile, domain, program string, args ...string) (*exec.Cmd, confine.State, error) {
		cmd, state, err := savedCommand(ctx, p, required, folder, judged, files, noDelete, readFiles, domain, program, args...)
		if err == nil {
			cmd.Err = refused // what Start answers
		}
		return cmd, state, err
	}
	hostBoundaryMissing = func() string { return "unprivileged user and network namespaces: " + refused.Error() }
	got := a.start(a.admin)
	if got.code != http.StatusBadGateway {
		t.Fatalf("start = %d %s, want 502", got.code, got.raw)
	}
	for _, want := range []string{"operation not permitted", "--security-opt seccomp=olivares-sessions.json", "--security-opt apparmor=olivares-sessions", "/usr/share/olivares/"} {
		if !strings.Contains(got.raw, want) {
			t.Errorf("the refused start does not name %q: %s", want, got.raw)
		}
	}
}

// restart stops the engine's module, which ends every shell, and starts it again.
func (a *terminalAPI) restart(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := a.h.m.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := a.h.m.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
}

// startTyped starts a terminal, types an echo into it and waits until its output shows.
func (a *terminalAPI) startTyped(t *testing.T) string {
	t.Helper()
	started := a.start(a.admin)
	id, _ := started.body["terminal"].(string)
	if started.code != http.StatusCreated || id == "" {
		t.Fatalf("start = %d %s", started.code, started.raw)
	}
	typed := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo kept-$((6*7))\r"}, tenantHdr(a.tenant))
	if typed.code != http.StatusOK {
		t.Fatalf("input = %d %s", typed.code, typed.raw)
	}
	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	collect(t, out, "kept-42")
	return id
}

// A terminal's history survives a restart and its shell does not: the
// person finds the terminal ended, reads what it printed, and is told the server restarted.
func TestTerminalAPIHistorySurvivesARestart(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	id := a.startTyped(t)
	a.restart(t)

	listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant))
	items, _ := listed.body["items"].([]any)
	if listed.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("list after a restart = %d %s, want the one terminal", listed.code, listed.raw)
	}
	item, _ := items[0].(map[string]any)
	if item["terminal"] != id || item["exited"] != true || item["reason"] != "the server restarted" {
		t.Fatalf("listed %v, want %s ended because the server restarted", item, id)
	}
	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	seen := collect(t, out, "\x00exit:")
	if !strings.HasPrefix(seen, "\x00replay:") || !strings.Contains(seen, "kept-42") || !strings.Contains(seen, `"reason":"the server restarted"`) {
		t.Fatalf("stream after a restart = %q, want the replay, the history, then the exit with its reason", seen)
	}
	typed := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo live\r"}, tenantHdr(a.tenant))
	if typed.code != http.StatusGone {
		t.Fatalf("input after a restart = %d %s, want 410: the shell did not survive", typed.code, typed.raw)
	}
	// The ended terminal does not count against a new one in the folder.
	for range terminalMaxPerPerson {
		if again := a.start(a.admin); again.code != http.StatusCreated {
			t.Fatalf("a new terminal after a restart = %d %s", again.code, again.raw)
		}
	}
}

// Only the terminal's person reads its history after a restart, as before it.
func TestTerminalAPIRestoredHistoryIsHiddenFromAnotherPerson(t *testing.T) {
	a := newTerminalAPI(t, WithTerminalHistoryRoot(t.TempDir()))
	id := a.startTyped(t)
	a.restart(t)
	editor := a.h.userToken(a.admin, a.tenant, "e@terminals.test", auth.RoleEditor)
	listed := a.h.do(http.MethodGet, a.path(""), editor, tenantHdr(a.tenant))
	if items, ok := listed.body["items"].([]any); listed.code != http.StatusOK || !ok || len(items) != 0 {
		t.Fatalf("another person's list = %d %s, want 200 and no terminals", listed.code, listed.raw)
	}
	for _, req := range []struct{ method, suffix string }{{http.MethodGet, "/stream"}, {http.MethodDelete, ""}} {
		if r := a.h.do(req.method, a.path("/"+id+req.suffix), editor, tenantHdr(a.tenant)); r.code != http.StatusNotFound {
			t.Errorf("%s %s by another person = %d, want 404", req.method, req.suffix, r.code)
		}
	}
	if a.h.m.terminals.get(id) == nil {
		t.Fatal("another person removed the history")
	}
}

// Closing an ended terminal removes its history, in memory and at rest, for good.
func TestTerminalAPICloseRemovesTheHistory(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	id := a.startTyped(t)
	a.restart(t)
	file := filepath.Join(root, a.tenant.String(), id)
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("history at rest after a restart: %v", err)
	}
	if closed := a.h.do(http.MethodDelete, a.path("/"+id), a.admin, tenantHdr(a.tenant)); closed.code != http.StatusOK {
		t.Fatalf("close = %d %s", closed.code, closed.raw)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("history at rest after the close: %v, want it removed", err)
	}
	a.restart(t)
	if listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant)); len(listed.body["items"].([]any)) != 0 {
		t.Fatalf("list after the close and another restart = %s, want none", listed.raw)
	}
}

// A terminal that ended with a restart is removed seven days after it ended.
func TestTerminalAPIRestoredHistoryIsRemovedAfterSevenDays(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	id := a.startTyped(t)
	a.restart(t)
	file := filepath.Join(root, a.tenant.String(), id)
	old := time.Now().Add(-7*24*time.Hour - time.Minute)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	a.restart(t)
	if listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant)); len(listed.body["items"].([]any)) != 0 {
		t.Fatalf("list eight days after = %s, want none", listed.raw)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("history at rest seven days after: %v, want it removed", err)
	}
}

func TestTerminalAPIRefusesAPersonWithoutTheRight(t *testing.T) {
	a := newTerminalAPI(t)
	viewer := a.h.viewerToken(a.admin, a.tenant, "v@terminals.test")
	r := a.start(viewer)
	if r.code != http.StatusForbidden {
		t.Fatalf("a viewer's start = %d %s, want a refusal", r.code, r.raw)
	}
	if n := len(a.h.m.terminals.byID); n != 0 {
		t.Fatalf("a refused start left %d shells", n)
	}
}

func TestTerminalAPIRefusesAnAPITokenWithStepUp(t *testing.T) {
	a := newTerminalAPI(t)
	issued := a.h.doJSON("POST", "/v1/tokens", a.admin, map[string]any{"name": "ci", "tenant": a.tenant.String(), "role": auth.RoleEditor}, nil)
	token, _ := issued.body["token"].(string)
	if issued.code != http.StatusCreated || token == "" {
		t.Fatalf("token = %d %s", issued.code, issued.raw)
	}
	r := a.start(token)
	if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
		t.Fatalf("a token's start = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if n := len(a.h.m.terminals.byID); n != 0 {
		t.Fatalf("a refused start left %d shells", n)
	}
}

// The unsaved administrative step-up default (core/auth StepUpFor) is confined to
// the administrative actions of release gate J2; a terminal is ordinary work. An
// administrator who holds a passkey usable at this address (the harness's request
// host, example.com) still opens one at sign-in strength while no policy is saved,
// as before the default existed. Measured at 170269dfc: 403 step_up_required
// (review of).
func TestTerminalAPIIsNotGatedByTheUnsavedStepUpDefault(t *testing.T) {
	a := newTerminalAPI(t)
	me := a.h.do(http.MethodGet, "/v1/auth/whoami", a.admin, nil)
	userID, _ := me.body["user_id"].(string)
	if me.code != http.StatusOK || userID == "" {
		t.Fatalf("whoami = %d %s", me.code, me.raw)
	}
	ctx := context.Background()
	if err := a.h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{
			UserID: model.ID(userID), CredentialID: "dGVybWluYWwta2V5", Credential: []byte(`{}`),
			RPID: "example.com",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := a.start(a.admin); r.code != http.StatusCreated {
		t.Fatalf("a passkey holder's terminal on a server with no step-up policy saved = %d %s, want 201", r.code, r.raw)
	}
}

func TestTerminalAPIHidesATerminalFromAnotherPerson(t *testing.T) {
	a := newTerminalAPI(t)
	started := a.start(a.admin)
	id, _ := started.body["terminal"].(string)
	editor := a.h.userToken(a.admin, a.tenant, "e@terminals.test", auth.RoleEditor)
	// The list answers 200 only to someone holding the folder's rights: empty, and not refused.
	listed := a.h.do(http.MethodGet, a.path(""), editor, tenantHdr(a.tenant))
	if items, ok := listed.body["items"].([]any); listed.code != http.StatusOK || !ok || len(items) != 0 {
		t.Fatalf("another person's list = %d %s, want 200 and no terminals", listed.code, listed.raw)
	}
	for _, req := range []struct{ method, suffix string }{{http.MethodPost, "/input"}, {http.MethodPost, "/size"}, {http.MethodGet, "/stream"}, {http.MethodDelete, ""}} {
		r := a.h.doJSON(req.method, a.path("/"+id+req.suffix), editor, map[string]any{"data": "x", "rows": 10, "cols": 10}, tenantHdr(a.tenant))
		if r.code != http.StatusNotFound {
			t.Errorf("%s %s by another person = %d, want 404", req.method, req.suffix, r.code)
		}
	}
	if a.h.m.terminals.get(id) == nil {
		t.Fatal("another person ended the terminal")
	}
}

// A stream that will replay history says first where that history ends, so the console can
// tell old output from new; a stream with nothing to replay gets no such frame.
func TestTerminalAPIMarksWhereReplayEnds(t *testing.T) {
	a := newTerminalAPI(t)
	id, _ := a.start(a.admin).body["terminal"].(string)
	if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo hist-$((6*7))\r"}, tenantHdr(a.tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	term := a.h.m.terminals.get(id)
	readUntil(t, term, "hist-42")

	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	var first string
	select {
	case first = <-out:
	case <-time.After(10 * time.Second):
		t.Fatal("no frame from the stream")
	}
	raw, ok := strings.CutPrefix(first, "\x00replay:")
	if !ok {
		t.Fatalf("first frame = %q, want the replay marker", first)
	}
	var marker struct {
		End uint64 `json:"end"`
	}
	if err := json.Unmarshal([]byte(raw), &marker); err != nil {
		t.Fatalf("replay data %q: %v", raw, err)
	}
	term.mu.Lock()
	histEnd := term.base + uint64(bytes.Index(term.buf, []byte("hist-42"))+len("hist-42"))
	outputEnd := term.base + uint64(len(term.buf))
	term.mu.Unlock()
	if marker.End < histEnd || marker.End > outputEnd {
		t.Fatalf("replay end = %d, want the history (%d) covered and at most the output end (%d)", marker.End, histEnd, outputEnd)
	}
	collect(t, out, "hist-42")

	live, stop := a.stream(t, a.admin, id, 1<<40) // past the end: nothing to replay
	defer stop()
	if closed := a.h.do(http.MethodDelete, a.path("/"+id), a.admin, tenantHdr(a.tenant)); closed.code != http.StatusOK {
		t.Fatalf("close = %d %s", closed.code, closed.raw)
	}
	if seen := collect(t, live, "\x00exit"); strings.Contains(seen, "\x00replay") {
		t.Fatalf("a stream with nothing to replay got a marker: %q", seen)
	}
}

func TestTerminalAPIRevokedFolderRightEndsShell(t *testing.T) {
	for _, right := range []auth.TrusteeRight{auth.TrusteeWrite, auth.TrusteeCreate, auth.TrusteeErase} {
		for _, endpoint := range []string{"input", "size", "stream"} {
			t.Run(fmt.Sprint(right)+"/"+endpoint, func(t *testing.T) {
				m, tenant, _, folder := terminalHarness(t)
				principal := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3}
				var revoked atomic.Bool // the shell's watch reads it from its own goroutine
				mc := api.ModuleContext{Tenant: tenant, Principal: principal, Resource: auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}, Admission: func(_ context.Context, q auth.Request) bool {
					canonical, _ := right.Question(principal, tenant, q.Resource)
					return !revoked.Load() || q.Route.CedarAction != string(canonical.Permission)
				}}
				request := func(body string) *http.Request {
					req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
					rc := chi.NewRouteContext()
					rc.URLParams.Add("ref", folder.WorkspaceRef)
					req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
					return req
				}
				rec := httptest.NewRecorder()
				m.handleStartTerminal(rec, request(`{}`), mc)
				if rec.Code != http.StatusCreated {
					t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
				}
				var started struct {
					Terminal string `json:"terminal"`
				}
				_ = json.Unmarshal(rec.Body.Bytes(), &started)
				term := m.terminals.get(started.Terminal)
				revoked.Store(true)
				body := `{"data":"touch unsealed\r"}`
				if endpoint == "size" {
					body = `{"rows":24,"cols":80}`
				}
				req := request(body)
				chi.RouteContext(req.Context()).URLParams.Add("tid", started.Terminal)
				rec = httptest.NewRecorder()
				switch endpoint {
				case "input":
					m.handleTerminalInput(rec, req, mc)
				case "size":
					m.handleTerminalSize(rec, req, mc)
				case "stream":
					// Bound a broken variant that incorrectly accepts the stream.
					ctx, cancel := context.WithTimeout(req.Context(), time.Second)
					defer cancel()
					m.handleTerminalStream(rec, req.WithContext(ctx), mc)
				}
				if rec.Code != http.StatusForbidden {
					t.Errorf("revoked %v: %d %s", right, rec.Code, rec.Body.String())
				}
				select {
				case <-term.done():
				case <-time.After(testHangBound):
					t.Fatal("revoked terminal stayed alive")
				}
				if _, err := m.terminalOf(tenant, folder.WorkspaceRef, term.id, terminalWhoOf(mc)); err == nil {
					t.Fatal("revoked terminal remains accessible")
				}
			})
		}
	}
}

// A terminal id lives only in the browser that started it. A person who lost it (another
// browser, cleared site data, a private window) still holds the slot, so the API must say
// which terminals are theirs and let them close one.
func TestTerminalAPIListsMyTerminalsWhenTheIDsAreLost(t *testing.T) {
	a := newTerminalAPI(t)
	started := map[string]bool{}
	for i := 0; i < terminalMaxPerPerson; i++ {
		r := a.start(a.admin)
		id, _ := r.body["terminal"].(string)
		if r.code != http.StatusCreated || id == "" {
			t.Fatalf("start %d = %d %s", i, r.code, r.raw)
		}
		started[id] = true
	}
	if r := a.start(a.admin); r.code != http.StatusTooManyRequests {
		t.Fatalf("start over the limit = %d %s, want 429", r.code, r.raw)
	}
	listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant))
	items, _ := listed.body["items"].([]any)
	if listed.code != http.StatusOK || len(items) != terminalMaxPerPerson {
		t.Fatalf("list = %d %s, want the %d terminals", listed.code, listed.raw, terminalMaxPerPerson)
	}
	var first string
	for _, it := range items {
		id, _ := it.(map[string]any)["terminal"].(string)
		if !started[id] {
			t.Fatalf("listed %q, which this person never started", id)
		}
		first = id
	}
	if closed := a.h.do(http.MethodDelete, a.path("/"+first), a.admin, tenantHdr(a.tenant)); closed.code != http.StatusOK {
		t.Fatalf("close a listed terminal = %d %s", closed.code, closed.raw)
	}
	if r := a.start(a.admin); r.code != http.StatusCreated {
		t.Fatalf("start after freeing a slot = %d %s", r.code, r.raw)
	}
	// Another person's list holds none of them.
	viewer := a.h.viewerToken(a.admin, a.tenant, "list-v@terminals.test")
	if r := a.h.do(http.MethodGet, a.path(""), viewer, tenantHdr(a.tenant)); r.code == http.StatusOK {
		t.Fatalf("a viewer without the rights listed terminals: %s", r.raw)
	}
}

// A step-up that went stale is an answer to that request, not the end of a shell the person
// may have a build running in: only a proven loss of the right closes it.
func TestTerminalAPIStaleStepUpAnswersAndKeepsTheShell(t *testing.T) {
	m, tenant, _, folder := terminalHarness(t)
	fresh := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3}
	admit := func(_ context.Context, _ auth.Request) bool { return true }
	node := auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}
	mcOf := func(p auth.Principal) api.ModuleContext {
		return api.ModuleContext{Tenant: tenant, Principal: p, Resource: node, Admission: admit}
	}
	request := func(body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("ref", folder.WorkspaceRef)
		return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
	}
	rec := httptest.NewRecorder()
	m.handleStartTerminal(rec, request(`{}`), mcOf(fresh))
	var started struct {
		Terminal string `json:"terminal"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	term := m.terminals.get(started.Terminal)
	if rec.Code != http.StatusCreated || term == nil {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	stale := fresh
	stale.AAL = 0 // the same person, a request whose step-up is no longer satisfied
	req := request(`{"data":"echo kept\r"}`)
	chi.RouteContext(req.Context()).URLParams.Add("tid", started.Terminal)
	rec = httptest.NewRecorder()
	m.handleTerminalInput(rec, req, mcOf(stale))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "step_up_required") {
		t.Fatalf("stale step-up = %d %s, want 403 step_up_required", rec.Code, rec.Body.String())
	}
	select {
	case <-term.done():
		t.Fatal("a stale step-up closed the shell")
	case <-time.After(500 * time.Millisecond):
	}
}

// Leaving the page closes the browser's stream while the stream is asking whether the person
// still holds the folder's rights. The authorizer fails closed on a question whose request
// ended, so that answer is a refusal that proves nothing: it must not end the shell the
// person comes back to.
func TestTerminalAPILeavingThePageKeepsTheShell(t *testing.T) {
	m, tenant, _, folder := terminalHarness(t)
	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), AAL: 3}
	var leave context.CancelFunc
	// As the server's Admits does: a question asked under a request that ended is refused.
	admit := func(ctx context.Context, _ auth.Request) bool {
		if leave != nil {
			leave()
		}
		return ctx.Err() == nil
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: person, Resource: auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}, Admission: admit}
	request := func(ctx context.Context, tid string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rc := chi.NewRouteContext()
		rc.URLParams.Add("ref", folder.WorkspaceRef)
		if tid != "" {
			rc.URLParams.Add("tid", tid)
		}
		return req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	}
	rec := httptest.NewRecorder()
	m.handleStartTerminal(rec, request(context.Background(), ""), mc)
	var started struct {
		Terminal string `json:"terminal"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	term := m.terminals.get(started.Terminal)
	if rec.Code != http.StatusCreated || term == nil {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	t.Cleanup(func() { term.close("test") })
	// The page goes away while its stream asks.
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	leave = cancel
	m.handleTerminalStream(httptest.NewRecorder(), request(ctx, started.Terminal), mc)
	leave = nil
	select {
	case <-term.done():
		t.Fatalf("leaving the page ended the shell (%s)", term.closeReason())
	case <-time.After(500 * time.Millisecond):
	}
	// Coming back finds the same shell, with its output.
	if _, err := m.terminalOf(tenant, folder.WorkspaceRef, term.id, terminalWhoOf(mc)); err != nil {
		t.Fatalf("the shell is gone after leaving the page: %v", err)
	}
}

// A shell nobody reads from must still end when its person loses standing: signed out, or no
// longer a member. No request reaches it, so the module asks again on its own, as it does for
// an open SFTP session, and a failure to ask never ends it.
func TestTerminalDetachedShellEndsWhenItsPersonLosesStanding(t *testing.T) {
	old := sftpRecheckInterval
	sftpRecheckInterval = 100 * time.Millisecond
	oldGrace := terminalUnverifiedGrace
	terminalUnverifiedGrace = 500 * time.Millisecond
	t.Cleanup(func() { sftpRecheckInterval, terminalUnverifiedGrace = old, oldGrace })
	f, admin, tenant := detachedTerminalFixture(t)
	ctx := context.Background()
	for i, tc := range []struct {
		name, reason string
		lose         func(t *testing.T, token, folderRef string)
	}{
		{"signed out", "access_revoked", func(t *testing.T, token, _ string) {
			if got := f.do("POST", "/v1/auth/logout", token, nil); got.code != http.StatusNoContent {
				t.Fatalf("logout = %d %s", got.code, got.raw)
			}
		}},
		// A membership that is gone is a proven loss (auth.TenantAccessLost): the shell ends at
		// once, not after the grace for evidence that cannot be read.
		{"membership removed", "access_revoked", func(t *testing.T, token, _ string) {
			p, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
				all, _, err := as.Memberships().List(ctx, model.Query{Limit: 100})
				if err != nil {
					return err
				}
				for _, ms := range all {
					if ms.UserID == p.UserID && ms.TargetTenantID == tenant {
						return as.Memberships().Delete(ctx, ms.ID)
					}
				}
				return fmt.Errorf("no membership of %s in the tenant", p.UserID)
			}); err != nil {
				t.Fatal(err)
			}
		}},
		// Removed by an administrator from this organization, while another one keeps them:
		// their credential still signs in there, and the shell here ends at once.
		{"removed, still in another organization", "access_revoked", func(t *testing.T, token, _ string) {
			p, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			other := f.createOrg(admin, "terminal-standing-other")
			if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
				_, err := as.Memberships().Create(ctx, model.Membership{UserID: p.UserID, TargetTenantID: other, Role: auth.RoleEditor})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if got := f.do("DELETE", "/v1/members/"+p.UserID.String(), admin, tenantHdr(tenant)); got.code != http.StatusNoContent {
				t.Fatalf("remove the person = %d %s", got.code, got.raw)
			}
			if got := f.do("GET", "/v1/auth/whoami", token, nil); got.code != http.StatusOK {
				t.Fatalf("the person's credential no longer signs in to the other organization: %d %s", got.code, got.raw)
			}
		}},
		// The person stays a member but is demoted to a role that holds no right in the folder.
		{"right withdrawn", "access_revoked", func(t *testing.T, token, _ string) {
			p, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
				all, _, err := as.Memberships().List(ctx, model.Query{Limit: 100})
				if err != nil {
					return err
				}
				for _, ms := range all {
					if ms.UserID == p.UserID && ms.TargetTenantID == tenant {
						ms.Role = auth.RoleViewer
						_, err := as.Memberships().Update(ctx, ms)
						return err
					}
				}
				return fmt.Errorf("no membership of %s in the tenant", p.UserID)
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"folder disabled", "access_revoked", func(t *testing.T, _, folderRef string) {
			setSnapshotRegistration(t, f.m, tenant, folderRef, colWsState, wsDisabled)
		}},
		{"folder content denied", "access_revoked", func(t *testing.T, token, _ string) {
			p, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			testsupport.SeedCedar(t, f.st, tenant,
				`forbid(principal in User::"`+p.UserID.String()+`", action == Action::"sessions:workspace-content:read", resource);`+"\n", f.gov)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := f.member(t, admin, tenant, fmt.Sprintf("term-person-%d@test.io", i), model.ID(""))
			listed := f.do("GET", "/v1/m/sessions/workspaces", token, tenantHdr(tenant))
			items, _ := listed.body["items"].([]any)
			if listed.code != http.StatusOK || len(items) != 1 {
				t.Fatalf("list folders: %d %s; want the person's own folder", listed.code, listed.raw)
			}
			ref := items[0].(map[string]any)["workspace_ref"].(string)
			started := f.doJSON("POST", "/v1/m/sessions/workspaces/"+ref+"/terminals", token, map[string]any{}, tenantHdr(tenant))
			id, _ := started.body["terminal"].(string)
			term := f.m.terminals.get(id)
			if started.code != http.StatusCreated || term == nil {
				t.Fatalf("start = %d %s", started.code, started.raw)
			}
			select {
			case <-term.done():
				t.Fatalf("the shell ended before the person lost anything (%s)", term.closeReason())
			case <-time.After(500 * time.Millisecond):
			}
			tc.lose(t, token, ref)
			select {
			case <-term.done():
			case <-time.After(testHangBound):
				term.close("test")
				t.Fatalf("%s: the detached shell still runs", tc.name)
			}
			if got := term.closeReason(); got != tc.reason {
				t.Errorf("close reason = %q, want %s", got, tc.reason)
			}
		})
	}
}

// detachedTerminalFixture is a server with a signed-in administrator and an organization, and
// the confinement, personal folders and request authority a watched terminal needs.
func detachedTerminalFixture(t *testing.T) (f *streamConfinementFixture, admin string, tenant model.TenantID) {
	t.Helper()
	f = newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	WithConfinement([]string{t.TempDir()}, false)(f.m)
	f.m.UseAccountsRoot(t.TempDir()) // where each person's terminal HOME is kept, as the engine wires it
	f.m.CommunicationAuthority = NewCommunicationRequestAuthority(f.authr, f.authz)
	admin = f.adminLogin()
	return f, admin, f.createOrg(admin, "terminal-standing")
}

// The watch's own 10 s deadline can run out inside the rights question. The authorizer fails
// closed on a question whose context expired, and that refusal reads as a 403: it must not end
// a shell the person may have a build running in. It is an unverified check, which ends the
// shell only when it persists for terminalUnverifiedGrace.
func TestTerminalWatchDeadlineInsideTheRightsQuestionIsNotALoss(t *testing.T) {
	oldTick, oldDeadline, oldGrace := sftpRecheckInterval, terminalWatchDeadline, terminalUnverifiedGrace
	t.Cleanup(func() {
		sftpRecheckInterval, terminalWatchDeadline, terminalUnverifiedGrace = oldTick, oldDeadline, oldGrace
	})
	for _, tc := range []struct {
		name, reason string
		grace        time.Duration
	}{
		{"within the grace the shell keeps running", "", time.Hour},
		{"past the grace it ends as unverified", "access_unverified", 600 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sftpRecheckInterval, terminalWatchDeadline, terminalUnverifiedGrace = 50*time.Millisecond, 100*time.Millisecond, tc.grace
			f, admin, tenant := detachedTerminalFixture(t)
			token := f.member(t, admin, tenant, "deadline@test.io", model.ID(""))
			listed := f.do("GET", "/v1/m/sessions/workspaces", token, tenantHdr(tenant))
			items, _ := listed.body["items"].([]any)
			if listed.code != http.StatusOK || len(items) != 1 {
				t.Fatalf("list folders: %d %s; want the person's own folder", listed.code, listed.raw)
			}
			folder := items[0].(map[string]any)
			p, err := f.authr.Authenticate(context.Background(), token)
			if err != nil {
				t.Fatal(err)
			}
			// As the server's Admits does: a question whose context expired is refused.
			var slow atomic.Bool
			mc := api.ModuleContext{Tenant: tenant, Principal: p,
				Resource: auth.ResourceAttrs{Kind: "resource", ID: folder["resource_id"].(string)},
				Admission: func(ctx context.Context, _ auth.Request) bool {
					if slow.Load() {
						<-ctx.Done()
					}
					return ctx.Err() == nil
				}}
			term, err := f.m.startTerminal(context.Background(), tenant, folder["workspace_ref"].(string), terminalWhoOf(mc), 24, 80)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { term.close("test") })
			go f.m.terminalWatch(term, mc)
			slow.Store(true)
			select {
			case <-term.done():
				if got := term.closeReason(); got != tc.reason {
					t.Fatalf("the watch's own deadline ended the shell as %q, want %q", got, tc.reason)
				}
			case <-time.After(3 * time.Second):
				if tc.reason != "" {
					t.Fatalf("the shell still runs past the unverified grace")
				}
			}
		})
	}
}

// Only a proven loss ends a shell at once; a check that could not be answered does not.
func TestTerminalAccessLostIsOnlyAProvenLoss(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		lost bool
	}{
		{"credential gone", auth.ErrUnauthenticated, true},
		{"tenant admission withdrawn", fmt.Errorf("%w: %w", auth.ErrPrincipalEvidenceUnavailable, auth.ErrPrincipalScopeAdmissionRequired), true},
		{"right refused", forbiddenErr("no"), true},
		{"folder gone", &runErr{http.StatusNotFound, "not found"}, true},
		{"store unavailable", errors.Join(&runErr{http.StatusServiceUnavailable, "folder resource is unavailable"}, forbiddenErr("inner")), false},
		{"evidence unavailable", auth.ErrPrincipalEvidenceUnavailable, false},
		{"deadline", context.DeadlineExceeded, false},
		{"cannot ask", errSFTPRefused, false},
		{"nothing wrong", nil, false},
	} {
		if got := accessLost(tc.err); got != tc.lost {
			t.Errorf("%s: accessLost = %v, want %v", tc.name, got, tc.lost)
		}
	}
}

// Restoring keeps to the host-wide budget as it goes: many retained histories (repeated
// restarts leave them for seven days) are not all held in memory at once, then cut. What
// does not fit the budget at its tail size is left on disk, not restored, newest first.
func TestTerminalAPIRestoreKeepsToTheHistoryBudget(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	const files, budget = 12, 300 << 10
	a.h.m.terminals.budget = budget
	data := bytes.Repeat([]byte(strings.Repeat("x", 1999)+"\n"), 100) // about 200 KiB each
	var ids []string                                                  // newest first
	for i := range files {
		id := fmt.Sprintf("%032x", i+1)
		hdr := terminalHistoryHeader{FolderRef: a.ref, Actor: "someone", Kind: "user", Started: time.Now().Add(-time.Hour)}
		if err := writeTerminalHistory(root, a.tenant, id, hdr, data); err != nil {
			t.Fatal(err)
		}
		ended := time.Now().Add(-time.Duration(i+1) * time.Minute)
		if err := os.Chtimes(filepath.Join(root, a.tenant.String(), id), ended, ended); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	a.restart(t)
	hub := &a.h.m.terminals
	if used := hub.used.Load(); used > budget {
		t.Errorf("restored histories hold %d bytes, over the %d budget", used, budget)
	}
	hub.mu.Lock()
	restored := len(hub.byID)
	_, newest := hub.byID[ids[0]]
	_, oldest := hub.byID[ids[files-1]]
	hub.mu.Unlock()
	if restored == 0 || restored >= files || !newest || oldest {
		t.Errorf("restored %d of %d (newest %v, oldest %v), want the newest ones only, fewer than all", restored, files, newest, oldest)
	}
	for _, id := range ids {
		if _, err := os.Stat(filepath.Join(root, a.tenant.String(), id)); err != nil {
			t.Errorf("history %s was removed with the restore: %v", id, err)
		}
	}
}

// A restored terminal that ends, by a close or by the module stopping, lets go of its expiry
// timer, whose closure would hold the terminal and its history for the seven days.
func TestTerminalAPIEndedRestoredTerminalReleasesItsExpiry(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	closedID, stoppedID := a.startTyped(t), a.startTyped(t)
	a.restart(t)
	closed, stopped := a.h.m.terminals.get(closedID), a.h.m.terminals.get(stoppedID)
	if closed == nil || stopped == nil {
		t.Fatal("the restart did not restore both terminals")
	}
	if r := a.h.do(http.MethodDelete, a.path("/"+closedID), a.admin, tenantHdr(a.tenant)); r.code != http.StatusOK {
		t.Fatalf("close = %d %s", r.code, r.raw)
	}
	a.restart(t)
	for name, term := range map[string]*terminal{"closed": closed, "stopped by a restart": stopped} {
		term.mu.Lock()
		timer := term.expiry
		term.mu.Unlock()
		if timer == nil || timer.Stop() {
			t.Errorf("the terminal %s still has a live expiry timer", name)
		}
	}
}

// A person's terminal cannot even chdir into another person's personal folder: the
// mount namespace hides every sibling under the personal files root, both from a
// personal folder terminal and from a shared folder terminal.
func TestTerminalCannotChdirIntoAnotherPersonsPersonalFolder(t *testing.T) {
	f, admin, tenant := detachedTerminalFixture(t)
	alice := f.member(t, admin, tenant, "alice@test.io", model.ID(""))
	bob := f.member(t, admin, tenant, "bob@test.io", model.ID(""))

	aliceList := f.do(http.MethodGet, "/v1/m/sessions/workspaces", alice, tenantHdr(tenant))
	if aliceList.code != http.StatusOK {
		t.Fatalf("alice list folders = %d %s", aliceList.code, aliceList.raw)
	}
	bobList := f.do(http.MethodGet, "/v1/m/sessions/workspaces", bob, tenantHdr(tenant))
	bobItems, _ := bobList.body["items"].([]any)
	if bobList.code != http.StatusOK || len(bobItems) != 1 {
		t.Fatalf("bob list folders = %d %s", bobList.code, bobList.raw)
	}
	bobFolder := bobItems[0].(map[string]any)
	bobRef := bobFolder["workspace_ref"].(string)

	alicePrincipal, err := f.authr.Authenticate(context.Background(), alice)
	if err != nil {
		t.Fatal(err)
	}
	bobPrincipal, err := f.authr.Authenticate(context.Background(), bob)
	if err != nil {
		t.Fatal(err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(f.m.rt.personalFilesRoot)
	if err != nil {
		t.Fatal(err)
	}
	aliceDir := filepath.Join(personalTenantDir(canonicalRoot, tenant), alicePrincipal.UserID.String())
	bobDir := filepath.Join(personalTenantDir(canonicalRoot, tenant), bobPrincipal.UserID.String())
	if _, err := os.Stat(aliceDir); err != nil {
		t.Fatalf("alice personal folder missing: %v", err)
	}

	base := "/v1/m/sessions/workspaces/" + bobRef + "/terminals"
	started := f.doJSON(http.MethodPost, base, bob, map[string]any{"rows": 24, "cols": 80}, tenantHdr(tenant))
	if started.code != http.StatusCreated {
		t.Fatalf("bob start terminal = %d %s", started.code, started.raw)
	}
	id := started.body["terminal"].(string)
	t.Cleanup(func() { _ = f.do(http.MethodDelete, base+"/"+id, bob, tenantHdr(tenant)) })
	out, cancel := runTerminalStream(t, f, tenant, bob, base+"/"+id+"/stream?from=0")
	defer cancel()

	cmd := fmt.Sprintf("if cd %q 2>/dev/null; then echo \"CD\"\"_REACHED\"; else echo \"CD\"\"_BLOCKED\"; fi; pwd; (echo ok > %q/bob.txt) 2>/dev/null && echo \"WROTE\"\"_OK\"; echo \"PROBE\"\"_DONE\"\r", aliceDir, bobDir)
	if in := f.doJSON(http.MethodPost, base+"/"+id+"/input", bob, map[string]any{"data": cmd}, tenantHdr(tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	seen := collect(t, out, "PROBE_DONE")
	if strings.Contains(seen, "CD_REACHED") || !strings.Contains(seen, "CD_BLOCKED") {
		t.Fatalf("bob's terminal reached alice's personal folder: %q", seen)
	}
	if !strings.Contains(seen, "WROTE_OK") {
		t.Fatalf("bob's terminal could not write to his own personal folder %q: %q", bobDir, seen)
	}
	if !strings.Contains(seen, bobDir) {
		t.Fatalf("bob's terminal pwd did not keep canonical path %q: %q", bobDir, seen)
	}

	sharedDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared := f.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": sharedDir}, tenantHdr(tenant))
	if shared.code != http.StatusCreated {
		t.Fatalf("register shared folder = %d %s", shared.code, shared.raw)
	}
	sharedRef := shared.body["workspace_ref"].(string)
	sharedBase := "/v1/m/sessions/workspaces/" + sharedRef + "/terminals"
	startedShared := f.doJSON(http.MethodPost, sharedBase, admin, map[string]any{"rows": 24, "cols": 80}, tenantHdr(tenant))
	if startedShared.code != http.StatusCreated {
		t.Fatalf("admin start shared terminal = %d %s", startedShared.code, startedShared.raw)
	}
	sharedID := startedShared.body["terminal"].(string)
	t.Cleanup(func() { _ = f.do(http.MethodDelete, sharedBase+"/"+sharedID, admin, tenantHdr(tenant)) })
	sharedOut, sharedCancel := runTerminalStream(t, f, tenant, admin, sharedBase+"/"+sharedID+"/stream?from=0")
	defer sharedCancel()

	sharedCmd := fmt.Sprintf("if cd %q 2>/dev/null; then echo \"SHARED\"\"_REACHED\"; else echo \"SHARED\"\"_BLOCKED\"; fi; echo \"SHARED\"\"_DONE\"\r", aliceDir)
	if in := f.doJSON(http.MethodPost, sharedBase+"/"+sharedID+"/input", admin, map[string]any{"data": sharedCmd}, tenantHdr(tenant)); in.code != http.StatusOK {
		t.Fatalf("shared input = %d %s", in.code, in.raw)
	}
	sharedSeen := collect(t, sharedOut, "SHARED_DONE")
	if strings.Contains(sharedSeen, "SHARED_REACHED") || !strings.Contains(sharedSeen, "SHARED_BLOCKED") {
		t.Fatalf("shared folder terminal reached alice's personal folder: %q", sharedSeen)
	}
}
