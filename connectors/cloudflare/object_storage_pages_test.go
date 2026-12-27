// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

// R2 lists buckets by cursor, not by page number: every page is read, and a last page
// that still carries a cursor ends the list.
func TestR2BucketsFollowTheCursor(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/"+testAccount+"/r2/buckets" {
			_, _ = io.WriteString(w, `{"success":true,"result":[]}`)
			return
		}
		calls++
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = io.WriteString(w, `{"success":true,"result":{"buckets":[{"name":"one"}]},"result_info":{"cursor":"a+/=","per_page":1,"total_count":3}}`)
		case "a+/=":
			_, _ = io.WriteString(w, `{"success":true,"result":{"buckets":[{"name":"two"}]},"result_info":{"cursor":"b","per_page":1,"total_count":3}}`)
		default:
			_, _ = io.WriteString(w, `{"success":true,"result":{"buckets":[{"name":"three"}]},"result_info":{"cursor":"b","per_page":1,"total_count":3}}`)
		}
	}))
	defer srv.Close()
	sink := &fakeSink{}
	if err := newSource(t, srv.URL, "").Gather(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	var buckets []string
	for _, o := range sink.obs {
		if e, ok := o.(model.EdgeObservation); ok && e.ResourceKind == resR2Bucket {
			buckets = append(buckets, e.ResourceRef)
		}
	}
	slices.Sort(buckets)
	if !slices.Equal(buckets, []string{"one", "three", "two"}) || calls != 3 {
		t.Fatalf("buckets = %v in %d calls, want all three in 3", buckets, calls)
	}
}

// A cursor list that does not end is an error, never a short list.
func TestACursorListThatDoesNotEndIsAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		next  func(calls int) string
		calls int
	}{
		"the same cursor":    {func(int) string { return "a" }, 2},
		"two that alternate": {func(calls int) string { return []string{"a", "b"}[calls%2] }, 3},
		"always a new one":   {strconv.Itoa, maxPages},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				_, _ = io.WriteString(w, `{"success":true,"result":[{"name":"one"}],"result_info":{"cursor":"`+tc.next(calls)+`"}}`)
			}))
			defer srv.Close()
			c := newClient(srv.URL, "tok", &http.Client{Timeout: 5 * time.Second})
			if rows, err := c.get(context.Background(), "/loop", nil, nil); err == nil || rows != nil {
				t.Errorf("get = %d rows, %v; want an error and no rows", len(rows), err)
			}
			if calls != tc.calls {
				t.Errorf("%d calls, want %d", calls, tc.calls)
			}
		})
	}
}
