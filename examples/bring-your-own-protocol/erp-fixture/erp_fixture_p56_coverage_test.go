// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fixture

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
)

func TestFixtureMethodNotAllowedP56(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	endpoints := []string{
		"/fw/v1/documents",
		"/fw/v1/documents/po-1001",
		"/fw/v1/documents/po-1001/acl",
		"/fw/v1/changes",
	}
	for _, ep := range endpoints {
		req, err := http.NewRequest(http.MethodPost, srv.URL+ep, nil)
		if err != nil {
			t.Fatalf("new request %s: %v", ep, err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", ep, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s status = %d, want %d", ep, resp.StatusCode, http.StatusMethodNotAllowed)
		}
	}
}

func TestFixtureDocumentDetailAndNotFoundP56(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/fw/v1/documents/bom-2002")
	if err != nil {
		t.Fatalf("GET bom-2002: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var doc document
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if doc.ID != "bom-2002" || doc.SpaceRef != "plant:fw-austin" || doc.Metadata["module"] != "materials" {
		t.Fatalf("unexpected document: %+v", doc)
	}

	for _, missing := range []string{"/fw/v1/documents/does-not-exist", "/fw/v1/documents/does-not-exist/acl"} {
		r, err := http.Get(srv.URL + missing)
		if err != nil {
			t.Fatalf("GET %s: %v", missing, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", missing, r.StatusCode)
		}
	}
}

func TestFixtureChangesCursorAfterInitialP56(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/fw/v1/changes?cursor=after-initial")
	if err != nil {
		t.Fatalf("GET changes with cursor: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var feed struct {
		Changes     []change `json:"changes"`
		NextCursor  string   `json:"next_cursor"`
		ResumeToken string   `json:"resume_token"`
		Expired     bool     `json:"expired"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	if len(feed.Changes) != 0 || feed.NextCursor != "" || feed.ResumeToken != "after-initial" || feed.Expired {
		t.Fatalf("unexpected after-initial feed: %+v", feed)
	}
}

func TestStateFindAndDocumentListingOmitsBodyP56(t *testing.T) {
	s := newState()
	if d, ok := s.find("sec-9009"); !ok || d.Title == "" || d.Body == "" {
		t.Fatalf("find(sec-9009) = (%+v, %v), want populated document", d, ok)
	}
	if _, ok := s.find("unknown-id"); ok {
		t.Fatal("find(unknown-id) = true, want false")
	}

	srv := NewServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/fw/v1/documents")
	if err != nil {
		t.Fatalf("GET documents: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Documents  []document `json:"documents"`
		NextCursor string     `json:"next_cursor"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.NextCursor != "" {
		t.Errorf("next_cursor = %q, want empty", list.NextCursor)
	}
	for _, d := range list.Documents {
		if d.Body != "" {
			t.Errorf("list document %s unexpectedly included body", d.ID)
		}
		if d.URI == "" || d.ModifiedAt == "" {
			t.Errorf("list document %s missing URI or ModifiedAt: %+v", d.ID, d)
		}
	}
}

func TestFixtureConcurrentRequestsDeterministicP56(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			url := srv.URL + "/fw/v1/documents/po-1001/acl"
			if idx%2 == 0 {
				url = srv.URL + "/fw/v1/documents/po-1001"
			}
			resp, err := http.Get(url)
			if err != nil {
				errs <- err
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errs <- http.ErrNotSupported
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent request failed: %v", err)
	}
}
