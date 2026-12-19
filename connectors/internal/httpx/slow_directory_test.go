// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package httpx

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
)

// A directory page that is slow to build, or large on a slow link, is read whole. A timeout
// the connector sets is the only one: no shorter wait for headers under it.
func TestASlowDirectoryIsRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		doer   Doer
		answer http.HandlerFunc
		want   time.Duration
	}{
		{"slow page", nil, boundedhttptest.JSON(45*time.Second, 1, 0), 45 * time.Second},
		{"large page", nil, boundedhttptest.JSON(0, 61, 5*time.Second), 5 * time.Minute},
		{"slow page, given client", &http.Client{}, boundedhttptest.JSON(45*time.Second, 1, 0), 45 * time.Second},
		{"slow page within the connector's timeout", &http.Client{Timeout: 30 * time.Second}, boundedhttptest.JSON(25*time.Second, 1, 0), 25 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				boundedhttptest.Serve(t, tc.answer)
				start := time.Now()
				err := New("http://directory.example", tc.doer, nil, nil).GetJSON(context.Background(), "/users", nil, nil)
				if took := time.Since(start); err != nil || took != tc.want {
					t.Errorf("after %s: %v; want the page after %s", took, err, tc.want)
				}
			})
		})
	}
}
