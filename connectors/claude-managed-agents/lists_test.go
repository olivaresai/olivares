// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

// TestListsFollowNextPage walks every list the way the platform pages it: the answer names
// next_page, the next request sends it as page, and after_id is not a parameter it knows.
func TestListsFollowNextPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for key := range q {
			if key != "limit" && key != "page" {
				t.Errorf("%s: undocumented parameter %q", r.URL.Path, key)
			}
		}
		switch q.Get("page") {
		case "":
			_, _ = w.Write([]byte(`{"data":[{"id":"one"}],"next_page":"p2"}`))
		case "p2":
			_, _ = w.Write([]byte(`{"data":[{"id":"two"}],"next_page":null}`))
		default:
			t.Errorf("%s: unexpected page %q", r.URL.Path, q.Get("page"))
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	for _, bound := range []int{5, 1} {
		c := p36NewTestClient(srv.URL, bound)
		lists := map[string]func() (int, error){
			"vaults":          func() (int, error) { l, err := c.fetchVaults(ctx); return len(l), err },
			"credentials":     func() (int, error) { l, err := c.fetchCredentials(ctx, "vlt_1"); return len(l), err },
			"memory stores":   func() (int, error) { l, err := c.fetchMemoryStores(ctx); return len(l), err },
			"memory versions": func() (int, error) { l, err := c.fetchMemoryVersions(ctx, "memstore_1"); return len(l), err },
			"agents":          func() (int, error) { l, err := c.fetchAgents(ctx); return len(l), err },
			"environments":    func() (int, error) { l, err := c.fetchEnvironments(ctx); return len(l), err },
		}
		for name, fetch := range lists {
			n, err := fetch()
			if bound == 5 && (n != 2 || err != nil) {
				t.Errorf("%s: got (%d, %v), want both pages", name, n, err)
			}
			if bound == 1 && (n != 1 || !errors.Is(err, errListPageLimit)) {
				t.Errorf("%s at the page bound: got (%d, %v), want what was read and errListPageLimit", name, n, err)
			}
		}
	}
}

// TestCutListIsObservedAndReported proves that a list longer than max_pages is not silent:
// what was read is observed and the pass says that the surface is not complete.
func TestCutListIsObservedAndReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"agent_1","skills":[{"type":"custom","skill_id":"skill_1","version":"1"}]}],"next_page":"more"}`))
	}))
	defer srv.Close()
	s := openTestSource(t, map[string]string{cfgAPIKey: "sk-ant-test", cfgBaseURL: srv.URL, cfgMaxPages: "1"})
	sink := &fakeSink{}
	s.refreshAgents(context.Background(), sink, testTime)

	edges, degraded := len(sink.edges()), 0
	for _, o := range sink.all() {
		if f, ok := o.(model.FindingReport); ok && strings.Contains(f.Title, "degraded") {
			degraded++
		}
	}
	if edges == 0 || degraded != 1 {
		t.Fatalf("edges=%d degraded=%d, want the skill edge and one degraded finding", edges, degraded)
	}
}

// TestSessionQueriesAsDocumented proves the filters the platform reads: statuses[] for the
// active sessions, and the idle events alone, newest first, for a pending confirmation.
func TestSessionQueriesAsDocumented(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v1/sessions":
			if got := fmt.Sprint(q["statuses[]"]); got != "[idle running rescheduling]" {
				t.Errorf("statuses[] = %s", got)
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/v1/sessions/sesn_1/events":
			if q.Get("types[]") != "session.status_idle" {
				t.Errorf("types[] = %q", q.Get("types[]"))
			}
			// The list is chronological unless order=desc is asked for.
			first, last := `{"type":"session.status_idle","stop_reason":{"type":"end_turn"}}`,
				`{"type":"session.status_idle","stop_reason":{"type":"requires_action","event_ids":["sevt_1"]}}`
			if q.Get("order") == "desc" {
				first, last = last, first
			}
			_, _ = w.Write([]byte(`{"data":[` + first + `,` + last + `]}`))
		}
	}))
	defer srv.Close()
	c := p36NewTestClient(srv.URL, 5)
	if _, err := c.fetchActiveSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, awaiting, err := c.fetchAwaitingConfirmation(context.Background(), "sesn_1")
	if err != nil || !awaiting || n != 1 {
		t.Fatalf("got (%d, %v, %v), want the latest idle to be awaiting one confirmation", n, awaiting, err)
	}
}
