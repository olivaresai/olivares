// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package notion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
)

// threePages answers the search in three pages, newest edit first, and counts them.
func threePages(t *testing.T, asked *[]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			StartCursor string            `json:"start_cursor"`
			Sort        map[string]string `json:"sort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Sort["direction"] != "descending" || req.Sort["timestamp"] != "last_edited_time" {
			t.Errorf("sort = %v: every page must keep the order", req.Sort)
		}
		*asked = append(*asked, req.StartCursor)
		page := map[string][3]string{
			"":   {"p-3", "2026-06-03T00:00:00.000Z", `"c2"`},
			"c2": {"p-2", "2026-06-02T00:00:00.000Z", `"c3"`},
			"c3": {"p-1", "2026-06-01T00:00:00.000Z", `null`},
		}[req.StartCursor]
		_, _ = fmt.Fprintf(w, `{"results":[{"object":"page","id":%q,"last_edited_time":%q,"properties":{
			"Status":{"id":"x","type":"status","status":{"name":"Open"}},
			"Name":{"id":"title","type":"title","title":[{"plain_text":"Page "},{"plain_text":%q}]}}}],
			"has_more":%v,"next_cursor":%s}`, page[0], page[1], page[0], page[2] != "null", page[2])
	})
}

func TestNotionDeltaListReadsEveryPage(t *testing.T) {
	var asked []string
	s, cleanup := openLiveSource(t, threePages(t, &asked))
	defer cleanup()
	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range page.Changes {
		got = append(got, c.DocRef.DocID+"="+c.DocRef.Title)
	}
	if want := []string{"p-3=Page p-3", "p-2=Page p-2", "p-1=Page p-1"}; !slices.Equal(got, want) {
		t.Errorf("changes = %q, want %q", got, want)
	}
	if page.ResumeToken != "2026-06-03T00:00:00Z" {
		t.Errorf("ResumeToken = %q", page.ResumeToken)
	}
}

// The search is newest first: what comes after a page already read was read too.
func TestNotionDeltaListStopsAtWhatItHasRead(t *testing.T) {
	var asked []string
	s, cleanup := openLiveSource(t, threePages(t, &asked))
	defer cleanup()
	page, err := s.DeltaList(context.Background(), "2026-06-02T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Changes) != 1 || page.Changes[0].DocRef.DocID != "p-3" {
		t.Errorf("changes = %+v, want p-3", page.Changes)
	}
	if !slices.Equal(asked, []string{"", "c2"}) {
		t.Errorf("asked for %q, want the first two pages", asked)
	}
}

func TestNotionDeltaListRefusesACursorThatRepeats(t *testing.T) {
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[],"has_more":true,"next_cursor":"same"}`))
	}))
	defer cleanup()
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("an endless search was accepted")
	}
}
