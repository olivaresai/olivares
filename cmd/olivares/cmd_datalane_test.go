// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// The governed-data lane's test harness.
//
// EVERY "the command refused" assertion here is paired with a REQUEST COUNT and
// with the positive control that the same command works when the missing thing
// is supplied. Without the count, a command that is simply broken passes a
// refusal test; without the positive control, so does one that refuses
// everything.

type datalaneRequest struct {
	Method string
	// Path is what net/http hands a handler: the DECODED path.
	Path string
	// Escaped is what actually traveled: r.URL.EscapedPath(). The two differ
	// exactly when an argument contained a separator, which is the case the
	// escaping control exists for — and asserting on Path there would measure the
	// wrong guard, since %2F is decoded back to / before a handler ever sees it.
	// chi routes on RawPath when it is set, so Escaped is also what the engine's
	// router matches.
	Escaped string
	Query   url.Values
	Body    []byte
	Header  http.Header
}

// datalaneRecorder is a control plane that records what reached it and answers
// what the test told it to.
type datalaneRecorder struct {
	mu       sync.Mutex
	requests []datalaneRequest
	status   int
	body     string
	// respond, when set, overrides status/body per request.
	respond func(r datalaneRequest) (int, string)
	server  *httptest.Server
}

func newDatalaneRecorder(t *testing.T, status int, body string) *datalaneRecorder {
	t.Helper()
	rec := &datalaneRecorder{status: status, body: body}
	rec.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The recorder's own bound must sit ABOVE the bound under test. At 1 MiB it
		// equals maxDatalaneResponseSize, so a body carrying a payload AT that size
		// was recorded truncated and the instrument could no longer tell a whole
		// request from a clipped one — the boundary case is exactly where the
		// measurement matters.
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		req := datalaneRequest{
			Method: r.Method, Path: r.URL.Path, Escaped: r.URL.EscapedPath(),
			Query: r.URL.Query(), Body: raw, Header: r.Header.Clone(),
		}
		rec.mu.Lock()
		rec.requests = append(rec.requests, req)
		respond := rec.respond
		status, body := rec.status, rec.body
		rec.mu.Unlock()
		if respond != nil {
			status, body = respond(req)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			_, _ = io.WriteString(w, body)
		}
	}))
	t.Cleanup(rec.server.Close)
	return rec
}

func (r *datalaneRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

func (r *datalaneRecorder) last(t *testing.T) datalaneRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.requests) == 0 {
		t.Fatal("no request reached the control plane")
	}
	return r.requests[len(r.requests)-1]
}

func (r *datalaneRecorder) jsonBody(t *testing.T) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(r.last(t).Body, &decoded); err != nil {
		t.Fatalf("request body is not a JSON object: %v\n%s", err, r.last(t).Body)
	}
	return decoded
}

// prepareDatalaneCLITest isolates the resolution order: no config file, no
// environment, so only the flags under test can supply a server or credential.
func prepareDatalaneCLITest(t *testing.T) {
	t.Helper()
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	t.Setenv("OLIVARES_TENANT", "")
}

// execDatalane runs the real root command with a NON-TERMINAL stdin, so the
// unattended branch of confirmDestructive is the one under test and the result
// does not depend on how the suite was launched.
func execDatalane(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errb.String(), err
}

// datalaneConn returns the connection flags every family shares.
func datalaneConn(rec *datalaneRecorder) []string {
	return []string{"--server", rec.server.URL, "--token", "secret-token", "--tenant", "tenant-a"}
}

func datalaneArgs(rec *datalaneRecorder, words ...string) []string {
	return append(append([]string{}, words...), datalaneConn(rec)...)
}

func TestDatalaneEditionRequiredExitsNine(t *testing.T) {
	body := []byte(`{"error":{"code":"edition_required","edition":"business","message":"This capability is part of Olivares AI Business."}}`)
	for _, family := range []string{"catalog", "knowledge", "sourcescope"} {
		t.Run(family, func(t *testing.T) {
			err := datalaneHTTPError(family, http.StatusForbidden, body)
			if got := exitcode.From(err); got != exitcode.Edition {
				t.Fatalf("datalaneHTTPError(%q, 403 edition_required) exit = %d, want %d (%v)", family, got, exitcode.Edition, err)
			}
		})
	}
	nonEdition := []byte(`{"error":{"code":"forbidden","message":"permission denied"}}`)
	if err := datalaneHTTPError("catalog", http.StatusForbidden, nonEdition); exitcode.From(err) == exitcode.Edition {
		t.Fatalf("datalaneHTTPError(403 forbidden) must not exit %d (%v)", exitcode.Edition, err)
	}
}
