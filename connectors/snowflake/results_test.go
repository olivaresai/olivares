// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
	"github.com/olivaresai/olivares/sdk"
)

const rowType = `"rowType":[{"name":"ID","type":"fixed"},{"name":"TITLE","type":"text"},{"name":"CONTENT","type":"text"},{"name":"LAST_MODIFIED","type":"timestamp_ntz"}]`

// The parts of a result after the first come from the statement's own address, compressed
// and without a description of the columns.
func TestEveryPartOfAResultIsRead(t *testing.T) {
	var sent sfStatementRequest
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&sent)
			_, _ = io.WriteString(w, `{"statementHandle":"h-1","resultSetMetaData":{`+rowType+`,"partitionInfo":[{"rowCount":1},{"rowCount":1},{"rowCount":1}]},
				"data":[["1","One",null,"1781514000.000000000"]]}`)
			return
		}
		if r.URL.Path != "/api/v2/statements/h-1" || r.Header.Get("Authorization") == "" {
			t.Errorf("asked for %s without what the answer said", r.URL)
		}
		row := map[string]string{
			"1": `{"data":[["2","Two",null,"1781517600.250000000"]]}`,
			"2": `{"data":[["3","Three",null,"1781521200.123456789"]]}`,
		}[r.URL.Query().Get("partition")]
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		_, _ = io.WriteString(z, row)
		_ = z.Close()
	}))
	defer cleanup()
	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Changes) != 3 || page.Changes[2].DocRef.DocID != "3" {
		t.Fatalf("changes = %+v, want the three rows", page.Changes)
	}
	if want := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC); !page.Changes[0].DocRef.ModifiedAt.Equal(want) {
		t.Errorf("ModifiedAt = %v, want %v", page.Changes[0].DocRef.ModifiedAt, want)
	}
	if page.ResumeToken != "2026-06-15T11:00:00.123456789Z" {
		t.Errorf("ResumeToken = %q, want the last timestamp in full", page.ResumeToken)
	}

	// What was read last is not asked for again: the comparison is with that very instant.
	if _, err := s.DeltaList(context.Background(), page.ResumeToken); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent.Statement, `"LAST_MODIFIED" > ?::TIMESTAMP_TZ`) || sent.Bindings["1"].Value != "2026-06-15T11:00:00.123456789+00:00" || sent.Parameters["TIMEZONE"] != "UTC" {
		t.Errorf("statement = %+v", sent)
	}
}

func TestReadableTime(t *testing.T) {
	for _, tc := range []struct{ typ, in, want string }{
		{"timestamp_ntz", "1616173619.000000000", "2021-03-19T17:06:59Z"},
		{"timestamp_ltz", "1616173619.5", "2021-03-19T17:06:59.5Z"},
		{"timestamp_tz", "1616173619.000000000 1500", "2021-03-19T17:06:59Z"},
		{"timestamp_ntz", "-1.250000000", "1969-12-31T23:59:58.75Z"},
		{"date", "18262", "2020-01-01T00:00:00Z"},
		{"timestamp_ntz", "2026-06-15T10:00:00Z", "2026-06-15T10:00:00Z"},
		{"timestamp_ntz", "", ""},
	} {
		if got := readableTime(tc.typ, tc.in); got != tc.want {
			t.Errorf("readableTime(%s, %q) = %q, want %q", tc.typ, tc.in, got, tc.want)
		}
	}
}

// Snowflake answers 202 after 45 seconds and the result later.
func TestARunningStatementIsWaitedFor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		polls int // unfinished answers before the result; -1: it never ends
		ok    bool
	}{{"ends", 3, true}, {"never ends", -1, false}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				asked := 0
				boundedhttptest.Serve(t, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodPost:
						w.WriteHeader(http.StatusAccepted)
						_, _ = io.WriteString(w, `{"code":"333334","statementHandle":"h-2","message":"in progress"}`)
					case asked == tc.polls:
						_, _ = io.WriteString(w, `{"data":[["1"]]}`)
					default:
						asked++
						w.WriteHeader([]int{http.StatusAccepted, http.StatusTooManyRequests}[asked%2])
						_, _ = io.WriteString(w, `{"statementHandle":"h-2"}`)
					}
				})
				lc, err := newLiveClient(sdk.Config{Settings: map[string]string{"account": "acme", "user": "reader", "tables": "docs"}})
				if err != nil {
					t.Fatal(err)
				}
				lc.baseURL = "http://acme.example"
				res, err := lc.executeSQL(context.Background(), "SELECT 1", nil)
				if (err == nil) != tc.ok || tc.ok && len(res.Data) != 1 {
					t.Fatalf("result = %+v, %v", res, err)
				}
			})
		})
	}
}

func TestAMissingNameSaysHowNamesAreRead(t *testing.T) {
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"code":"002003","message":"SQL compilation error: Object 'x' does not exist"}`)
	}))
	defer cleanup()
	if _, _, err := s.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "capital letters") {
		t.Fatalf("err = %v", err)
	}
}
