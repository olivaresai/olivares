// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fabworkserp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestOpenValidationAndTrailingSlashNormalizationP56(t *testing.T) {
	ctx := context.Background()

	c := New()
	if err := c.Open(ctx, sdk.Config{Settings: map[string]string{}}); err == nil || !strings.Contains(err.Error(), "base_url is required") {
		t.Fatalf("Open missing base_url = %v, want required error", err)
	}
	if err := c.Open(ctx, sdk.Config{Settings: map[string]string{"base_url": "not a valid uri"}}); err == nil || !strings.Contains(err.Error(), "base_url is invalid") {
		t.Fatalf("Open invalid base_url = %v, want invalid error", err)
	}
	if err := c.Open(ctx, sdk.Config{Settings: map[string]string{"base_url": "https://erp.example.invalid///", "token": "tok-1"}}); err != nil {
		t.Fatalf("Open valid base_url: %v", err)
	}
	if c.baseURL != "https://erp.example.invalid" || c.token != "tok-1" || c.backend == nil {
		t.Errorf("unexpected state after Open: baseURL=%q token=%q backend=%v", c.baseURL, c.token, c.backend)
	}
}

func TestUnopenedAndUnsupportedLiveBackendErrorsP56(t *testing.T) {
	ctx := context.Background()
	unopened := New()

	if _, _, err := unopened.List(ctx, ""); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("unopened List err = %v", err)
	}
	if _, err := unopened.Fetch(ctx, "po-1"); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("unopened Fetch err = %v", err)
	}
	if err := unopened.Close(ctx); err != nil {
		t.Errorf("unopened Close err = %v", err)
	}

	// fakeBackend implements backend but not liveBackend.
	basic := newWithBackend(&fakeBackend{})
	if _, err := basic.DeltaList(ctx, ""); err == nil || !strings.Contains(err.Error(), "does not support deltas") {
		t.Errorf("DeltaList on non-liveBackend = %v", err)
	}
	if _, err := basic.FetchACL(ctx, "po-1"); err == nil || !strings.Contains(err.Error(), "does not support ACL refresh") {
		t.Errorf("FetchACL on non-liveBackend = %v", err)
	}
}

func TestContextCancellationAcrossAllMethodsP56(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := newWithBackend(&fakeBackend{})
	if _, _, err := c.List(ctx, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := c.Fetch(ctx, "doc-1"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}
	if _, err := c.DeltaList(ctx, "tok"); err == nil {
		t.Error("DeltaList should fail on canceled context")
	}
	if _, err := c.FetchACL(ctx, "doc-1"); err == nil {
		t.Error("FetchACL should fail on canceled context")
	}
}

func TestERPClientAuthHeaderQueryAndErrorHandlingP56(t *testing.T) {
	var gotAuth, gotCursor string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCursor = r.URL.Query().Get("cursor")
		switch r.URL.Path {
		case "/fw/v1/documents":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"documents":[],"next_cursor":"next-2"}`))
		case "/fw/v1/documents/bad-json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{not-json`))
		default:
			http.Error(w, "upstream failure", http.StatusBadGateway)
		}
	}))
	defer srv.Close()

	client := &erpClient{baseURL: srv.URL, token: "secret-abc", client: srv.Client()}
	refs, next, err := client.List(context.Background(), "cur-1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 0 || next != "next-2" {
		t.Errorf("List = (%v, %q), want ([], next-2)", refs, next)
	}
	if gotAuth != "Bearer secret-abc" || gotCursor != "cur-1" {
		t.Errorf("auth=%q cursor=%q", gotAuth, gotCursor)
	}

	if _, err := client.Fetch(context.Background(), "bad-json"); err == nil || !strings.Contains(err.Error(), "decode FabWorks response") {
		t.Errorf("bad JSON Fetch err = %v", err)
	}
	if _, err := client.Fetch(context.Background(), "missing"); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("502 Fetch err = %v", err)
	}
}

func TestParseTimeAndCloneMapHelpersP56(t *testing.T) {
	if !parseTime("").IsZero() {
		t.Error("parseTime(\"\") should be zero")
	}
	if !parseTime("not-a-timestamp").IsZero() {
		t.Error("parseTime(invalid) should be zero")
	}
	ts := parseTime("2026-07-09T14:00:00+02:00")
	want := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	if !ts.Equal(want) || ts.Location() != time.UTC {
		t.Errorf("parseTime = %v (%v), want %v UTC", ts, ts.Location(), want)
	}

	orig := map[string]string{"plant": "fw-austin", "module": "purchasing"}
	cloned := cloneMap(orig)
	cloned["uri"] = "fabworks://erp/1"
	if _, exists := orig["uri"]; exists {
		t.Error("mutating cloned map affected original map")
	}
	if cloned["plant"] != "fw-austin" || cloned["module"] != "purchasing" {
		t.Errorf("cloned map missing original keys: %+v", cloned)
	}
	if empty := cloneMap(nil); empty == nil || len(empty) != 0 {
		t.Errorf("cloneMap(nil) = %#v, want empty non-nil map", empty)
	}
}
