// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cfmcpportals

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type recorderSinkP42 struct {
	obs []model.Observation
	err error
}

func (r *recorderSinkP42) Emit(_ context.Context, o model.Observation) error {
	if r.err != nil {
		return r.err
	}
	r.obs = append(r.obs, o)
	return nil
}

func TestDecodeRowsAndAPIFaultErrorP42(t *testing.T) {
	t.Parallel()

	if rows, err := decodeRows(nil); err != nil || rows != nil {
		t.Errorf("decodeRows(nil) = (%v, %v), want (nil, nil)", rows, err)
	}
	if rows, err := decodeRows(json.RawMessage("null")); err != nil || rows != nil {
		t.Errorf("decodeRows(null) = (%v, %v), want (nil, nil)", rows, err)
	}
	if _, err := decodeRows(json.RawMessage(`{"not":"array"}`)); err == nil || !strings.Contains(err.Error(), "decode result rows") {
		t.Errorf("decodeRows(object) err = %v, want decode result rows error", err)
	}
	rows, err := decodeRows(json.RawMessage(`[{"id":"1"},{"id":"2"}]`))
	if err != nil || len(rows) != 2 {
		t.Fatalf("decodeRows(array) = (%d, %v), want (2, nil)", len(rows), err)
	}

	fMulti := &apiFault{
		status: 400,
		errs:   []apiError{{Code: 1001, Message: "bad"}, {Code: 1002, Message: "worse"}},
	}
	if got := fMulti.Error(); !strings.Contains(got, "1001: bad; 1002: worse") {
		t.Errorf("fMulti.Error() = %q", got)
	}
	fMsg := &apiFault{status: 502, msg: "non-JSON error body"}
	if got := fMsg.Error(); !strings.Contains(got, "status 502") || !strings.Contains(got, "non-JSON error body") {
		t.Errorf("fMsg.Error() = %q", got)
	}
	fBare := &apiFault{status: 500}
	if got := fBare.Error(); got != "cfmcpportals api error (status 500)" {
		t.Errorf("fBare.Error() = %q", got)
	}
}

func TestClientPaginationAndErrorModesP42(t *testing.T) {
	t.Parallel()

	var authHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/paged":
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"2"}],"result_info":{"page":2,"total_pages":2}}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"1"}],"result_info":{"page":1,"total_pages":2}}`))
		case "/non-json-err":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<html>bad gateway</html>`))
		case "/non-json-ok":
			_, _ = w.Write([]byte(`not-json`))
		case "/success-false":
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":99,"message":"leaked secret-p42-tok"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := newClient(srv.URL+"/", "secret-p42-tok", srv.Client())

	rows, err := cl.get(context.Background(), "/paged", nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("paged get = (%d, %v), want 2 rows", len(rows), err)
	}
	if authHeader != "Bearer secret-p42-tok" {
		t.Errorf("Authorization = %q, want Bearer secret-p42-tok", authHeader)
	}

	var fault *apiFault
	if _, err := cl.fetch(context.Background(), "/non-json-err", nil); !errors.As(err, &fault) || fault.status != http.StatusBadGateway || fault.msg != "non-JSON error body" {
		t.Errorf("non-json-err = %v, want 502 apiFault", err)
	}
	if _, err := cl.fetch(context.Background(), "/non-json-ok", nil); err == nil || !strings.Contains(err.Error(), "decode /non-json-ok") {
		t.Errorf("non-json-ok = %v, want decode error", err)
	}
	if _, err := cl.fetch(context.Background(), "/success-false", nil); !errors.As(err, &fault) || strings.Contains(err.Error(), "secret-p42-tok") {
		t.Errorf("success-false = %v, want redacted apiFault", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cl.get(ctx, "/paged", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled get = %v, want context.Canceled", err)
	}
}

func TestListFilteringAndDeterministicSortingP42(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/accounts/acc-1/access/ai-controls/mcp/servers":
			_, _ = w.Write([]byte(`{"success":true,"result":[
				"bad-row",
				{"id":"s0","name":"   ","http_url":"https://blank.example"},
				{"id":"s2","name":"zeta","http_url":"https://zeta.example/mcp?token=abc"},
				{"id":"s1","name":" alpha ","http_url":"https://alpha.example/mcp"}
			]}`))
		case "/accounts/acc-1/access/ai-controls/mcp/portals":
			_, _ = w.Write([]byte(`{"success":true,"result":[
				123,
				{"id":"p0","name":"","hostname":"empty.example"},
				{"id":"p2","name":"portal-b","hostname":"b.example"},
				{"id":"p1","name":"portal-a","hostname":"a.example"}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	fixed := time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)
	src := &Source{
		cfg: config{accountID: "acc-1", apiBase: srv.URL, apiToken: "tok"},
		cl:  newClient(srv.URL, "tok", srv.Client()),
		now: func() time.Time { return fixed },
	}

	sink := &recorderSinkP42{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 4 {
		t.Fatalf("emitted %d observations, want 4 (2 servers + 2 portals)", len(sink.obs))
	}

	e0 := sink.obs[0].(model.EdgeObservation)
	e1 := sink.obs[1].(model.EdgeObservation)
	e2 := sink.obs[2].(model.EdgeObservation)
	e3 := sink.obs[3].(model.EdgeObservation)
	if e0.ResourceRef != "alpha" || e1.ResourceRef != "zeta" {
		t.Errorf("server order = [%q, %q], want [alpha, zeta]", e0.ResourceRef, e1.ResourceRef)
	}
	if e2.ResourceRef != "portal-a" || e3.ResourceRef != "portal-b" {
		t.Errorf("portal order = [%q, %q], want [portal-a, portal-b]", e2.ResourceRef, e3.ResourceRef)
	}
}

func TestGatherContinuesAfterServersFailureP42(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts/acc-2/access/ai-controls/mcp/servers":
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
		case "/accounts/acc-2/access/ai-controls/mcp/portals":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"p1","name":"only-portal","hostname":"p.example"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"account_id": "acc-2",
		"api_token":  "tok-p42",
		"api_base":   srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}

	sink := &recorderSinkP42{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather should continue on servers failure: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations, want 1 health finding + 1 portal edge", len(sink.obs))
	}
	if _, ok := sink.obs[0].(model.FindingReport); !ok {
		t.Errorf("obs[0] = %T, want FindingReport", sink.obs[0])
	}
	if e, ok := sink.obs[1].(model.EdgeObservation); !ok || e.ResourceRef != "only-portal" {
		t.Errorf("obs[1] = %+v, want portal edge only-portal", sink.obs[1])
	}
}
