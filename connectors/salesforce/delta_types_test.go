// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// readUpTo is the date each object type was read up to, in a ResumeToken.
func readUpTo(t *testing.T, token string) map[string]string {
	t.Helper()
	cur, err := decodeDeltaCursor(token, 1, "https://org.example.com")
	if err != nil {
		t.Fatalf("resume token %q: %v", token, err)
	}
	if !strings.HasPrefix(token, sfDeltaCursorPrefix) || cur.NextURL != "" || cur.ObjectIdx != 0 {
		t.Fatalf("resume token %q = %+v, want the start of a pass", token, cur)
	}
	return cur.Dates
}

type orgRecord struct {
	id string
	at time.Time
}

// fakeOrg answers the queries of the connector as a Salesforce organization is
// documented to: it filters and sorts by SystemModstamp, honors a LIMIT, gives pages of
// pageSize and writes the zone as "+0000". It was written from the documentation, not
// recorded from an organization.
type fakeOrg struct {
	pageSize int
	records  map[string][]orgRecord
	queries  []string
}

var soqlRe = regexp.MustCompile(`^SELECT Id,SystemModstamp FROM (\w+)(?: WHERE SystemModstamp > (\S+))? ORDER BY SystemModstamp ASC(?: LIMIT (\d+))?$`)

func (o *fakeOrg) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q, from := r.URL.Query().Get("q"), 0
	if locator, ok := strings.CutPrefix(r.URL.Path, "/services/data/v59.0/query/"); ok {
		at, rest, _ := strings.Cut(locator, "~")
		from, _ = strconv.Atoi(at)
		q = rest
	} else {
		o.queries = append(o.queries, q)
	}
	m := soqlRe.FindStringSubmatch(q)
	if m == nil {
		http.Error(w, "MALFORMED_QUERY: "+q, http.StatusBadRequest)
		return
	}
	var rows []orgRecord
	for _, rec := range o.records[m[1]] {
		if m[2] == "" || rec.at.After(parseTime(m[2])) {
			rows = append(rows, rec)
		}
	}
	slices.SortStableFunc(rows, func(a, b orgRecord) int { return a.at.Compare(b.at) })
	if limit, err := strconv.Atoi(m[3]); err == nil && len(rows) > limit {
		rows = rows[:limit]
	}
	next := ""
	page := rows[from:]
	if len(page) > o.pageSize {
		page = page[:o.pageSize]
		next = fmt.Sprintf(`"nextRecordsUrl":"/services/data/v59.0/query/%d~%s",`, from+o.pageSize, strings.ReplaceAll(q, " ", "%20"))
	}
	var out []string
	for _, rec := range page {
		out = append(out, fmt.Sprintf(`{"Id":%q,"SystemModstamp":%q}`, rec.id, rec.at.Format("2006-01-02T15:04:05.000+0000")))
	}
	_, _ = fmt.Fprintf(w, `{%s"done":%t,"records":[%s]}`, next, next == "", strings.Join(out, ","))
}

func (o *fakeOrg) add(sobjectType, prefix string, n int, first time.Time, step time.Duration) {
	for i := range n {
		o.records[sobjectType] = append(o.records[sobjectType], orgRecord{fmt.Sprintf("%s%012d", prefix, len(o.records[sobjectType])), first.Add(time.Duration(i) * step)})
	}
}

func openOrg(t *testing.T, o *fakeOrg, types string) *Source {
	t.Helper()
	srv := httptest.NewServer(o)
	t.Cleanup(srv.Close)
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live", "base_url": srv.URL, "credential_ref": "test-token", "sobject_types": types,
	}}); err != nil {
		t.Fatal(err)
	}
	return s
}

// pass reads one whole incremental pass and returns the ids and the token to save.
func pass(t *testing.T, s *Source, token string) (ids []string, resume string) {
	t.Helper()
	for {
		page, err := s.DeltaList(context.Background(), token)
		if err != nil {
			t.Fatalf("DeltaList(%q): %v", token, err)
		}
		for _, c := range page.Changes {
			ids = append(ids, c.DocRef.DocID)
		}
		if page.NextToken == "" {
			return ids, page.ResumeToken
		}
		token = page.NextToken
	}
}

func unique(ids []string) int {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return len(set)
}

var lastMonth = time.Now().UTC().AddDate(0, -1, 0).Truncate(time.Second)

// The sync read the oldest 200 records of each type and saved the newest date of all
// the types, so a new Case hid the Accounts still unread for good.
func TestDeltaReadsEveryRecordOfEveryType(t *testing.T) {
	o := &fakeOrg{pageSize: 200, records: map[string][]orgRecord{}}
	o.add("Account", "001", 500, lastMonth, time.Second)
	o.add("Case", "500", 1, time.Now().Add(-time.Hour).Truncate(time.Second), 0)
	s := openOrg(t, o, "Account,Case")

	ids, resume := pass(t, s, "")
	if len(ids) != 501 || unique(ids) != 501 {
		t.Fatalf("the first pass read %d records, %d different; want 501", len(ids), unique(ids))
	}
	if ids, _ = pass(t, s, resume); len(ids) != 0 {
		t.Fatalf("with nothing changed the second pass read %v", ids)
	}

	// An Account older than the newest Case is still read.
	o.add("Account", "001", 1, lastMonth.Add(time.Hour), 0)
	if ids, _ = pass(t, s, resume); len(ids) != 1 || ids[0] != "001000000000500" {
		t.Fatalf("after one Account changed the pass read %v, want that Account", ids)
	}

	refs, cursor := 0, ""
	for {
		page, next, err := s.List(context.Background(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		refs += len(page)
		if cursor = next; cursor == "" {
			break
		}
	}
	if refs != 502 {
		t.Fatalf("List gave %d records, want 502", refs)
	}
}

func TestDeltaReadsMoreThanOnePageOfOneSecond(t *testing.T) {
	o := &fakeOrg{pageSize: 200, records: map[string][]orgRecord{}}
	o.add("Account", "001", 450, lastMonth, 0)
	ids, _ := pass(t, openOrg(t, o, "Account"), "")
	if unique(ids) != 450 {
		t.Fatalf("read %d of 450 records saved in one second", unique(ids))
	}
}

// 1.0.5 and earlier saved one date and may have skipped records before it.
func TestDeltaReadsEverythingAfterAnOldToken(t *testing.T) {
	o := &fakeOrg{pageSize: 200, records: map[string][]orgRecord{}}
	o.add("Account", "001", 300, lastMonth, time.Second)
	ids, resume := pass(t, openOrg(t, o, "Account"), time.Now().UTC().Format(time.RFC3339))
	if unique(ids) != 300 {
		t.Fatalf("read %d of 300 records", unique(ids))
	}
	want := map[string]string{"Account": lastMonth.Add(299 * time.Second).Format(time.RFC3339)}
	if got := readUpTo(t, resume); !maps.Equal(got, want) {
		t.Fatalf("read up to %v, want %v", got, want)
	}
}

// A type added to the settings later has no date yet: its old records are read, and the
// others keep theirs.
func TestDeltaReadsATypeAddedLater(t *testing.T) {
	o := &fakeOrg{pageSize: 200, records: map[string][]orgRecord{}}
	o.add("Account", "001", 3, lastMonth.Add(time.Hour), time.Second)
	o.add("Case", "500", 2, lastMonth, time.Second)
	_, resume := pass(t, openOrg(t, o, "Account"), "")
	ids, _ := pass(t, openOrg(t, o, "Case,Account"), resume)
	if !slices.Equal(ids, []string{"500000000000000", "500000000000001"}) {
		t.Fatalf("read %v, want the two Cases", ids)
	}
}

// A record saved in the same second as the query can appear after it.
func TestDeltaReadsTheLastMinuteAgain(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	o := &fakeOrg{pageSize: 200, records: map[string][]orgRecord{}}
	o.add("Account", "001", 1, now, 0)
	s := openOrg(t, o, "Account")
	_, resume := pass(t, s, "")
	o.add("Account", "001", 1, now, 0)
	if ids, _ := pass(t, s, resume); !slices.Contains(ids, "001000000000001") {
		t.Fatalf("read %v, want the record saved in the same second", ids)
	}
}

func TestDeltaRefusesABrokenDate(t *testing.T) {
	s := openOrg(t, &fakeOrg{pageSize: 1}, "Account")
	for _, cur := range []sfDeltaCursor{
		{Dates: map[string]string{"Account": "2026-01-01T00:00:00Z OR Id != null"}},
		{Until: "yesterday"},
	} {
		if _, err := s.DeltaList(context.Background(), encodeDeltaCursor(cur)); err == nil {
			t.Errorf("a cursor of %+v was accepted", cur)
		}
	}
}

func TestRecordTitle(t *testing.T) {
	for want, r := range map[string]sfRecord{
		"Acme":     {Name: "Acme", Title: "x"},
		"How to":   {Title: "How to"},
		"Printer":  {Subject: "Printer", CaseNumber: "00001026"},
		"00001026": {CaseNumber: "00001026"},
		"":         {ID: "001000000000000"},
	} {
		if got := recordTitle(r); got != want {
			t.Errorf("recordTitle(%+v) = %q, want %q", r, got, want)
		}
	}
}

func TestParseTimeAcceptsTheRESTZone(t *testing.T) {
	want := time.Date(2026, 5, 15, 14, 22, 0, 0, time.UTC)
	for _, raw := range []string{"2026-05-15T14:22:00.000+0000", "2026-05-15T14:22:00.000Z", "2026-05-15T16:22:00+02:00"} {
		if got := parseTime(raw); !got.Equal(want) {
			t.Errorf("parseTime(%q) = %v, want %v", raw, got, want)
		}
	}
}
