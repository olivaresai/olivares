// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudecompliance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// TestEnumerationIsWholeOrAnError: what an erasure does not see stays with the provider,
// so a list that was cut must never look complete.
func TestEnumerationIsWholeOrAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"x"}],"has_more":true,"last_id":"x","next_page":"more"}`))
	}))
	defer srv.Close()
	s := p36NewComplianceSource(t, srv.URL, 2)
	if refs, err := s.EnumerateChats(context.Background(), []string{"u"}); !errors.Is(err, errMorePages) || refs != nil {
		t.Errorf("chats = %v, %v, want errMorePages and nothing", refs, err)
	}
	if refs, err := s.EnumerateProjects(context.Background(), []string{"u"}); !errors.Is(err, errMorePages) || refs != nil {
		t.Errorf("projects = %v, %v, want errMorePages and nothing", refs, err)
	}

	// The inventory and the counts keep what they read and say that it is not all.
	sink := &p36DirSink{}
	if err := s.gatherContentInventory(context.Background(), sink, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.gatherOrgDetail(context.Background(), sink, complianceOrg{UUID: "o"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"2+ project(s)", "2+ role(s), 2+ user(s)"} {
		if !strings.Contains(sink.findings[i].Title, want) {
			t.Errorf("title = %q, want %q", sink.findings[i].Title, want)
		}
	}
}

// TestEnumerationAsksForTenUsersAtMost: the API takes ten users in one request. A blank
// id is dropped, and blanks alone never list the whole organization.
func TestEnumerationAsksForTenUsersAtMost(t *testing.T) {
	var asked []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		users := r.URL.Query()["user_ids[]"]
		asked = append(asked, len(users))
		_, _ = fmt.Fprintf(w, `{"data":[{"id":"of-%s"}],"has_more":false}`, users[0])
	}))
	defer srv.Close()
	src, err := NewContentEnumerator(srv.URL, "", "test-read-key", nil)
	if err != nil {
		t.Fatal(err)
	}
	users := []string{"", "u0"}
	for i := range 12 {
		users = append(users, fmt.Sprintf("u%d", i))
	}
	for name, list := range map[string]func(context.Context, []string) ([]ContentRef, error){
		"chats": src.EnumerateChats, "projects": src.EnumerateProjects,
	} {
		asked = nil
		refs, err := list(context.Background(), users)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(asked, []int{10, 2}) || len(refs) != 2 || refs[0].ID != "of-u0" || refs[1].ID != "of-u10" {
			t.Errorf("%s: asked %v, got %+v", name, asked, refs)
		}
		asked = nil
		if refs, err := list(context.Background(), []string{"", " "}); err != nil || refs != nil || asked != nil {
			t.Errorf("%s with blank users = %v, %v after %v requests, want nothing asked", name, refs, err, asked)
		}
	}
}

// TestDirectoryReadsEveryOrganizationPage: more than one page of organizations.
func TestDirectoryReadsEveryOrganizationPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != orgsPath:
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		case r.URL.Query().Get("page") == "":
			_, _ = w.Write([]byte(`{"data":[{"uuid":"o1"}],"has_more":true,"next_page":"p2"}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"uuid":"o2"}],"has_more":false}`))
		}
	}))
	defer srv.Close()
	sink := &p36DirSink{}
	if err := p36NewComplianceSource(t, srv.URL, 5).gatherDirectory(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sink.findings[0].Title, "2 organization(s)") {
		t.Errorf("title = %q, want both organizations", sink.findings[0].Title)
	}
}

// TestActivityFeedSaysWhenThereIsMore: a feed longer than one read says so once, and a
// feed that fits does not.
func TestActivityFeedSaysWhenThereIsMore(t *testing.T) {
	for more, want := range map[bool]int{true: 1, false: 0} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"a","type":"t"}],"has_more":%t,"last_id":"a"}`, more)
		}))
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_key": "test-feed-key", "base_url": srv.URL, "max_pages": "2",
		}}); err != nil {
			t.Fatal(err)
		}
		sink := &p36DirSink{}
		if err := s.gatherActivity(context.Background(), sink); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		got := 0
		for _, f := range sink.findings {
			if strings.Contains(f.Title, "Raise max_pages") {
				got++
			}
		}
		if got != want {
			t.Errorf("has_more=%t: %d findings about the bound, want %d", more, got, want)
		}
	}
}
