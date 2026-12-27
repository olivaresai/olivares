// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package notion

import (
	"context"
	"net/http"
	"testing"
)

// Notion's search is no complete inventory, so the page itself is asked for.
func TestNotionConfirmDeleted(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		gone, fail bool
	}{
		{name: "still there", status: 200, body: `{"object":"page","archived":false,"in_trash":false}`},
		{name: "in the trash", status: 200, body: `{"object":"page","in_trash":true}`, gone: true},
		{name: "archived", status: 200, body: `{"object":"page","archived":true}`, gone: true},
		{name: "missing or no longer shared", status: 404, body: `{}`, gone: true},
		{name: "token refused", status: 401, body: `{}`, fail: true},
		{name: "too many requests", status: 429, body: `{}`, fail: true},
		{name: "not JSON", status: 200, body: `<html>`, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/pages/p-1" || r.Header.Get("Notion-Version") == "" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer cleanup()
			gone, err := s.ConfirmDeleted(context.Background(), "p-1")
			if gone != tc.gone || (err != nil) != tc.fail {
				t.Fatalf("ConfirmDeleted = (%v, %v), want gone %v, failure %v", gone, err, tc.gone, tc.fail)
			}
		})
	}
}
