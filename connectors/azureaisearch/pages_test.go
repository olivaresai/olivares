// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureaisearch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

type indexed struct{ id, at string }

var (
	idAfter   = regexp.MustCompile(`^id gt '((?:[^']|'')*)'$`)
	since     = regexp.MustCompile(`^lastModified gt (\S+)$`)
	afterNull = regexp.MustCompile(`^\(lastModified eq null and id gt '([^']*)'\) or lastModified ne null$`)
	afterTime = regexp.MustCompile(`^lastModified gt (\S+) or \(lastModified eq (\S+) and id gt '([^']*)'\)$`)
)

// index is a stand-in for Azure AI Search as its documentation describes it: at most
// 1,000 documents an answer, no link after a full one, and a 400 for a sort or a filter
// on a field that lacks the attribute.
func index(t *testing.T, docs []indexed, keySortable bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		filter, order := r.URL.Query().Get("$filter"), r.URL.Query().Get("$orderby")
		if strings.Contains(r.URL.RawQuery, "+") {
			t.Errorf("query %q has a plus sign for a space", r.URL.RawQuery)
		}
		fields := r.URL.Query().Get("$select")
		if r.Method == http.MethodPost {
			var body struct {
				Filter, Orderby, Select string
				Top                     int
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			filter, order, fields = body.Filter, body.Orderby, body.Select
		}
		if strings.Contains(fields, "content") {
			t.Errorf("select %q asks for the text of every document", fields)
		}
		if !keySortable && (strings.Contains(order, "id") || strings.Contains(filter, "id gt")) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		keep := func(d indexed) bool { return true }
		if m := idAfter.FindStringSubmatch(filter); m != nil {
			keep = func(d indexed) bool { return d.id > strings.ReplaceAll(m[1], "''", "'") }
		} else if m := since.FindStringSubmatch(filter); m != nil {
			keep = func(d indexed) bool { return d.at > m[1] }
		} else if m := afterNull.FindStringSubmatch(filter); m != nil {
			keep = func(d indexed) bool { return d.at != "" || d.id > m[1] }
		} else if m := afterTime.FindStringSubmatch(filter); m != nil {
			keep = func(d indexed) bool { return d.at > m[1] || d.at == m[2] && d.id > m[3] }
		} else if filter != "" {
			t.Errorf("filter %q is not one this stand-in knows", filter)
		}
		var out []indexed
		for _, d := range docs {
			if keep(d) {
				out = append(out, d)
			}
		}
		slices.SortStableFunc(out, func(a, b indexed) int {
			byID := 0
			if strings.HasSuffix(order, "id asc") {
				byID = cmp.Compare(a.id, b.id)
			}
			if strings.HasPrefix(order, "lastModified") {
				return cmp.Or(cmp.Compare(a.at, b.at), byID)
			}
			return byID
		})
		value := []map[string]any{}
		for _, d := range out[:min(len(out), 1000)] {
			v := map[string]any{"id": d.id, "title": d.id, "lastModified": nil}
			if d.at != "" {
				v["lastModified"] = d.at
			}
			value = append(value, v)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": value})
	})
}

// documents returns n documents. The first 1,200 have no timestamp and the rest share one,
// so both a page of documents without one and a page of equal ones end in the middle.
func documents(n int) []indexed {
	out := make([]indexed, n)
	for i := range out {
		out[i].id = fmt.Sprintf("doc-%05d", (i*7919)%n)
		if i >= 1200 {
			out[i].at = "2026-06-20T09:00:00.123Z"
		}
	}
	return out
}

func distinct(t *testing.T, got []string, want int) {
	t.Helper()
	slices.Sort(got)
	if all := len(got); all != want || len(slices.Compact(got)) != want {
		t.Errorf("read %d documents, want %d, each once", all, want)
	}
}

func listAll(s *Source) (ids []string, err error) {
	for cursor := ""; ; {
		refs, next, err := s.List(context.Background(), cursor)
		for _, r := range refs {
			ids = append(ids, r.DocID)
		}
		if err != nil || next == "" {
			return ids, err
		}
		cursor = next
	}
}

func TestListReadsMoreThanOnePage(t *testing.T) {
	s, cleanup := openLiveSource(t, index(t, documents(3001), true), "")
	defer cleanup()
	ids, err := listAll(s)
	if err != nil {
		t.Fatal(err)
	}
	distinct(t, ids, 3001)
}

func TestDeltaReadsMoreThanOnePage(t *testing.T) {
	s, cleanup := openLiveSource(t, index(t, documents(3001), true), "")
	defer cleanup()
	var ids []string
	resume := ""
	for token := ""; ; {
		page, err := s.DeltaList(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range page.Changes {
			ids = append(ids, c.DocRef.DocID)
		}
		resume = page.ResumeToken
		if token = page.NextToken; token == "" {
			break
		}
		if resume != "" {
			t.Fatal("a page that is not the last gave a resume token")
		}
	}
	distinct(t, ids, 3001)
	if resume != "2026-06-20T09:00:00Z" {
		t.Errorf("ResumeToken = %q", resume)
	}
}

// The attributes of a key cannot be added later. An index without them works as it did
// while one page holds it, and says why when it does not.
func TestIndexWhoseKeyCannotBeSorted(t *testing.T) {
	small, cleanup := openLiveSource(t, index(t, documents(900), false), "")
	defer cleanup()
	ids, err := listAll(small)
	if err != nil {
		t.Fatal(err)
	}
	distinct(t, ids, 900)
	if _, err := small.DeltaList(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	large, cleanupLarge := openLiveSource(t, index(t, documents(1500), false), "")
	defer cleanupLarge()
	ids, err = listAll(large)
	if err == nil || !strings.Contains(err.Error(), "sortable and filterable") {
		t.Fatalf("err = %v, want the reason", err)
	}
	distinct(t, ids, 1000)
}

// Without a timestamp field every document would come back as a change.
func TestNoTimestampFieldMeansNoListOfChanges(t *testing.T) {
	s, cleanup := openLiveSource(t, index(t, documents(3), true), "")
	defer cleanup()
	s.live.timestampField = ""
	if _, err := s.DeltaList(context.Background(), ""); !errors.Is(err, contentsource.ErrNoDelta) {
		t.Fatalf("err = %v, want ErrNoDelta", err)
	}
}
