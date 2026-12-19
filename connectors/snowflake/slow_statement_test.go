// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
	"github.com/olivaresai/olivares/sdk"
)

// The connector asks Snowflake to run a statement for up to 60 seconds, so it waits for one.
func TestAStatementOf45SecondsIsWaitedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boundedhttptest.Serve(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(45 * time.Second):
			}
			_, _ = io.WriteString(w, `{"data":[["1"]]}`)
		})
		lc, err := newLiveClient(sdk.Config{Settings: map[string]string{"account": "acme", "user": "reader", "tables": "docs"}})
		if err != nil {
			t.Fatal(err)
		}
		lc.baseURL = "http://acme.example"
		start := time.Now()
		res, err := lc.executeSQL(context.Background(), "SELECT 1", nil)
		if took := time.Since(start); err != nil || len(res.Data) != 1 || took != 45*time.Second {
			t.Errorf("after %s: %+v, %v; want the row after 45s", took, res, err)
		}
	})
}
