// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

const faultPath = "/v1/m/fault/things"

// faultModule answers its one read with the error err gives, through the writer every
// product module has: a function that is handed the response writer and the error, and no
// request. wrap, when not nil, is a writer the module lays over its own first.
type faultModule struct {
	err  func(context.Context) error
	wrap func(http.ResponseWriter) http.ResponseWriter
}

func (*faultModule) APINamespace() string { return "fault" }

func (*faultModule) Permissions() []auth.Permission { return []auth.Permission{"fault:thing:read"} }

func (m *faultModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/things", "fault:thing:read", func(w http.ResponseWriter, r *http.Request, _ api.ModuleContext) {
		err := m.err(r.Context())
		if err == nil {
			api.WriteJSON(w, http.StatusOK, map[string]any{"items": []any{}})
			return
		}
		if m.wrap != nil {
			w = m.wrap(w)
		}
		status, body, _ := api.StoreErrorBodyForRequest(api.RequestContext(w), err)
		api.WriteJSON(w, status, body)
	})
}

// fails makes the module's read fail with err.
func (m *faultModule) fails(err error) { m.err = func(context.Context) error { return err } }

// faultHarness is a server with the module, its log, and an administrator's request for the
// module's read: get sends it with the id req-7f3a.
func faultHarness(t *testing.T, things *faultModule) (h *harness, logs *aboveInfo, get func() resp) {
	t.Helper()
	h, logs = abandonHarness(t, nil, things)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "module-fault"))
	hdr["X-Request-ID"] = "req-7f3a"
	logs.take()
	return h, logs, func() resp { return h.do("GET", faultPath, admin, nil, hdr) }
}

// A module route's 500 says «internal error» and nothing more. The server's log is where an
// administrator who copied the request id finds the reason, and until this line it held the
// request at INFO and no reason: a damaged database looked like a server with nothing to say.
func TestModuleFaultIsLoggedWithItsRequest(t *testing.T) {
	things := new(faultModule)
	_, logs, get := faultHarness(t, things)
	things.fails(fmt.Errorf("list things: %w", errors.New("database disk image is malformed (11)")))

	r := get()
	if r.code != http.StatusInternalServerError || r.hdr.Get("X-Request-ID") != "req-7f3a" {
		t.Fatalf("a failed read = %d with the id %q, want 500 with the id the request came with", r.code, r.hdr.Get("X-Request-ID"))
	}
	if strings.Contains(r.raw, "malformed") || !strings.Contains(r.raw, `"message":"internal error"`) {
		t.Errorf("the answer carries more than «internal error»: %s", r.raw)
	}
	want := "ERROR api: request failed err=list things: database disk image is malformed (11) path=" + faultPath + " request_id=req-7f3a"
	if got := logs.take(); len(got) != 1 || got[0] != want {
		t.Errorf("above INFO the server logged\n  %s\nwant one line\n  %s", strings.Join(got, "\n  "), want)
	}
}

// A refusal the server gives on purpose is no fault: at ERROR it would teach an
// administrator to skip the lines that are.
func TestModuleRefusalLogsNoFault(t *testing.T) {
	things := new(faultModule)
	_, logs, get := faultHarness(t, things)
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"not found", store.ErrNotFound, http.StatusNotFound},
		{"conflict", store.ErrConflict, http.StatusConflict},
		{"another workspace", store.ErrWorkspaceConfinement, http.StatusForbidden},
		{"another region", store.ErrResidencyViolation, http.StatusForbidden},
		{"an add-on without its license", license.AddonRequired("reporting", "reporting.posture"), http.StatusForbidden},
		{"a license that is not activated", license.ErrNotActivated, http.StatusForbidden},
		{"a suspended organization", store.ErrTenantSuspended, http.StatusLocked},
		{"an organization out of service", store.ErrTenantNotInService, http.StatusLocked},
		{"a query that cannot be read", store.ErrCursorWithSort, http.StatusBadRequest},
		{"a role this server does not give", auth.ErrRoleUnavailable, http.StatusNotImplemented},
		{"an audit export this edition does not have", audit.ErrBusinessAudit, http.StatusNotImplemented},
		{"a standby", store.ErrNotLeader, http.StatusServiceUnavailable},
		{"a full audit spool", store.ErrAuditSpoolFull, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			things.fails(fmt.Errorf("list things: %w", tc.err))
			if r := get(); r.code != tc.want {
				t.Fatalf("answer = %d %s, want %d", r.code, r.raw, tc.want)
			}
			if got := logs.take(); len(got) != 0 {
				t.Errorf("an expected refusal logged above INFO: %s", strings.Join(got, " | "))
			}
		})
	}
}

// A database that cannot be reached is answered 503 with its own code, and is still a fault
// an administrator has to hear of. A core route logs it at ERROR (writeError); a module
// route is where the console finds it first.
func TestModuleRouteLogsADatabaseThatCannotBeReached(t *testing.T) {
	things := new(faultModule)
	_, logs, get := faultHarness(t, things)
	things.fails(fmt.Errorf("list things: %w: connection refused", store.ErrStoreUnavailable))
	if r := get(); r.code != http.StatusServiceUnavailable || strings.Contains(r.raw, "refused") {
		t.Fatalf("answer = %d %s, want 503 without the cause", r.code, r.raw)
	}
	got := logs.take()
	if len(got) != 1 || !strings.HasPrefix(got[0], "ERROR ") || !strings.Contains(got[0], "connection refused") || !strings.HasSuffix(got[0], "request_id=req-7f3a") {
		t.Errorf("above INFO the server logged %q, want one ERROR with the cause and the request id", got)
	}
}

// The text of a fault may be a dependency's, and hold what it was given to connect with.
// The line keeps what tells an administrator where it failed, and no credential.
func TestModuleFaultLineHoldsNoCredentialAndIsBounded(t *testing.T) {
	things := new(faultModule)
	_, logs, get := faultHarness(t, things)
	const given = "hunter2hunter2"
	things.fails(errors.New("cannot connect to postgres://olivares:" + given + "@db.internal:5432/olivares" + strings.Repeat("; the connection was reset", 300)))
	r := get()
	got := logs.take()
	if len(got) != 1 {
		t.Fatalf("above INFO the server logged %d lines, want one", len(got))
	}
	if strings.Contains(got[0], given) || strings.Contains(r.raw, given) {
		t.Error("the password is in the log or in the answer")
	}
	if !strings.Contains(got[0], "@db.internal:5432/olivares") {
		t.Errorf("the line lost the address that failed: %.200s", got[0])
	}
	if len(got[0]) > 4500 || !strings.Contains(got[0], "[truncated ") || !strings.HasSuffix(got[0], "request_id=req-7f3a") {
		t.Errorf("the line is %d bytes long and ends %q, want the text bounded and the request id kept", len(got[0]), got[0][max(0, len(got[0])-80):])
	}
}

// A caller who leaves is no fault of the server: every point of the read at which they can
// leave is answered 408 and logs nothing. What failed beside their leaving is the server's,
// and is logged at WARN without the caller's part, as a core route logs it.
func TestModuleReadItsCallerLeftLogsNoFault(t *testing.T) {
	things := &faultModule{err: func(ctx context.Context) error { return ctx.Err() }}
	h, logs := abandonHarness(t, nil, things)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "module-left"))
	hdr["X-Request-ID"] = "req-7f3a"
	whole, answers := h.leaveAtEveryPoint(logs, "GET", faultPath, admin, nil, hdr, nil)
	if whole.code != http.StatusOK {
		t.Fatalf("the read of a caller who stays = %d %s", whole.code, whole.raw)
	}
	requireAbandoned408(t, "module read", whole, answers)

	own, leave := context.WithCancel(context.Background())
	defer leave()
	things.err = func(context.Context) error {
		leave()
		return errors.Join(fmt.Errorf("list things: %w", context.Canceled), errors.New("release the binding: disk full"))
	}
	if r := h.serveWithin(own, "GET", faultPath, admin, nil, hdr); r.code != http.StatusRequestTimeout {
		t.Fatalf("answer = %d %s, want 408: its caller left", r.code, r.raw)
	}
	want := "WARN api: abandoned request met a fault err=release the binding: disk full path=" + faultPath + " request_id=req-7f3a"
	if got := logs.take(); len(got) != 1 || got[0] != want {
		t.Errorf("above INFO the server logged %q, want %q", got, want)
	}

	// The same cancellation while the caller is still there is a dependency's, or the
	// server's own: the 500 stays and says why.
	things.fails(fmt.Errorf("list things: %w", context.Canceled))
	if r := h.do("GET", faultPath, admin, nil, hdr); r.code != http.StatusInternalServerError {
		t.Fatalf("answer = %d %s, want 500: nobody left", r.code, r.raw)
	}
	if got := logs.take(); len(got) != 1 || !strings.HasPrefix(got[0], "ERROR ") || !strings.Contains(got[0], "context canceled") {
		t.Errorf("above INFO the server logged %q, want one ERROR that names the cancellation", got)
	}
}

// throughWriter is a writer a module lays over its own to count, cache or compress; it says
// what it wraps, as http.ResponseController asks. blindWriter does not.
type throughWriter struct{ http.ResponseWriter }

func (w throughWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type blindWriter struct{ http.ResponseWriter }

// The request is found from the writer, under every writer that says what it wraps. Under
// one that does not, the reason is still logged: a line without its id is worth more than
// no line.
func TestModuleFaultFindsItsRequestUnderAWrappedWriter(t *testing.T) {
	things := new(faultModule)
	_, logs, get := faultHarness(t, things)
	things.fails(errors.New("the disk caught fire"))
	for name, tc := range map[string]struct {
		wrap func(http.ResponseWriter) http.ResponseWriter
		id   string
	}{
		"two writers that unwrap": {func(w http.ResponseWriter) http.ResponseWriter { return throughWriter{throughWriter{w}} }, "req-7f3a"},
		"one that does not":       {func(w http.ResponseWriter) http.ResponseWriter { return throughWriter{blindWriter{w}} }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			things.wrap = tc.wrap
			get()
			got := logs.take()
			if len(got) != 1 || !strings.Contains(got[0], "err=the disk caught fire ") || !strings.HasSuffix(got[0], " request_id="+tc.id) {
				t.Errorf("above INFO the server logged %q, want one line with the error and the id %q", got, tc.id)
			}
		})
	}
	if ctx := api.RequestContext(httptest.NewRecorder()); ctx != context.Background() {
		t.Errorf("a writer of no request gave the context %v", ctx)
	}
}

// The forms that only ask log nothing: the mapper that reads ok answers in its own words and
// says there why. Work with no request behind it that was canceled has ended; it did not
// fail. An error that never came is a fault of the mapper, and is said to be one.
func TestOnlyTheAnswerOfAFaultIsLogged(t *testing.T) {
	_, logs := abandonHarness(t, nil)
	logs.take() // opening the store logs its posture at WARN
	ctx := auth.WithRequest(context.Background())
	unknown := errors.New("the disk caught fire")
	if _, _, ok := api.StoreErrorStatus(unknown); ok {
		t.Error("StoreErrorStatus knows an error it cannot know")
	}
	if _, _, ok := api.StoreErrorStatusForRequest(ctx, unknown); ok {
		t.Error("StoreErrorStatusForRequest knows an error it cannot know")
	}
	api.LogRequestFailed(context.Background(), fmt.Errorf("sweep: %w", context.Canceled))
	if got := logs.take(); len(got) != 0 {
		t.Errorf("logged above INFO: %s", strings.Join(got, " | "))
	}
	api.LogRequestFailed(context.Background(), unknown)
	api.LogRequestFailed(context.Background(), nil)
	got := logs.take()
	if len(got) != 2 || got[0] != "ERROR api: request failed err=the disk caught fire path= request_id=" || !strings.HasPrefix(got[1], "ERROR ") {
		t.Errorf("logged above INFO: %q, want the fault, then the error that never came", got)
	}
}

// The line goes to the server's own logger, which feeds the console's log page. An
// administrator without a shell on the host finds the reason there, by the id in the answer.
func TestConsoleLogPageShowsWhyAModuleRouteFailed(t *testing.T) {
	things := new(faultModule)
	broker := api.NewLogBroker(slog.NewTextHandler(io.Discard, nil), 64, nil)
	h := newHarnessOpts(t, func(o *api.Options) { o.Logger, o.LogBroker = slog.New(broker), broker }, things)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "module-log-page"))
	things.fails(errors.New("no such table: things"))
	failed := h.do("GET", faultPath, admin, nil, hdr)
	id := failed.hdr.Get("X-Request-ID")
	if failed.code != http.StatusInternalServerError || id == "" {
		t.Fatalf("answer = %d with the id %q, want 500 with an id", failed.code, id)
	}
	page := h.do("GET", "/v1/console/logs/buffer", admin, nil, nil)
	if page.code != http.StatusOK {
		t.Fatalf("log page = %d %s", page.code, page.raw)
	}
	found := 0
	for _, item := range responseLogItems(t, page) {
		entry := item.(map[string]any)
		attrs, _ := entry["attrs"].(map[string]any)
		if attrs["request_id"] == id && attrs["err"] == "no such table: things" && entry["level"] == "ERROR" {
			found++
		}
	}
	if found != 1 {
		t.Errorf("the log page has %d ERROR lines with the id and the reason, want one: %s", found, page.raw)
	}
}
