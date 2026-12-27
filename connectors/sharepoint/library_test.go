// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

// A source that names a library follows that one. A position that an earlier version stored is
// the default library's: it is not followed, and the library is listed.
func TestSharePointFollowsTheLibraryItNames(t *testing.T) {
	var asked []string
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+" "+r.URL.Query().Get("token"))
		_, _ = w.Write([]byte(`{"@odata.deltaLink":"http://` + r.Host + `/drives/drive1/root/delta?token=t9","value":[
			{"id":"root","root":{},"folder":{}},{"id":"dir","folder":{"childCount":2}},{"id":"notes","package":{"type":"oneNote"}},
			{"id":"plan","file":{"mimeType":"text/plain"}}]}`))
	}))
	defer cleanup()
	page, err := s.DeltaList(context.Background(), "")
	if err != nil || len(page.Changes) != 1 || page.Changes[0].DocRef.DocID != "plan" {
		t.Fatalf("changes = %+v, %v; want the file alone", page.Changes, err)
	}
	if refs, _, err := s.List(context.Background(), ""); err != nil || len(refs) != 1 {
		t.Fatalf("List = %+v, %v; want the file alone", refs, err)
	}
	if page, err = s.DeltaList(context.Background(), page.ResumeToken); err != nil || page.Expired {
		t.Fatalf("its own position = %+v, %v", page, err)
	}
	old := s.live.graphBase + "/sites/site1/drive/root/delta?token=t1"
	page, err = s.DeltaList(context.Background(), old)
	if err != nil || !page.Expired || page.ResumeToken != "drive1 "+s.live.graphBase+"/drives/drive1/root/delta?token=t9" {
		t.Fatalf("the default library's position = %+v, %v; want Expired with today's", page, err)
	}
	want := []string{"/drives/drive1/root/delta ", "/drives/drive1/root/delta ", "/drives/drive1/root/delta t9", "/drives/drive1/root/delta latest"}
	if !slices.Equal(asked, want) {
		t.Errorf("asked for %q, want %q", asked, want)
	}
}

// Permissions have a request of their own, in pages.
func TestSharePointPermissionsInPages(t *testing.T) {
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/drives/drive1/items/open/permissions":
			_, _ = w.Write([]byte(`{"value":[{"roles":["read"],"link":{"scope":"anonymous","type":"view"}}]}`))
		case r.URL.Path != "/drives/drive1/items/plan/permissions":
			http.NotFound(w, r)
		case r.URL.Query().Get("page") == "2":
			_, _ = w.Write([]byte(`{"value":[
				{"roles":["write"],"link":{"scope":"users"},"grantedToIdentitiesV2":[{"user":{"id":"u1","displayName":"One Person"}},{"user":{"id":"u2"}}],"expirationDateTime":"0001-01-01T00:00:00Z"},
				{"roles":["read"],"grantedToV2":{"user":{"id":"left"}},"expirationDateTime":"2026-03-01T00:00:00Z"}]}`))
		default:
			_, _ = w.Write([]byte(`{"@odata.nextLink":"http://` + r.Host + `/drives/drive1/items/plan/permissions?page=2","value":[
				{"roles":["owner"],"grantedToV2":{"siteGroup":{"displayName":"Team Owners"}}},
				{"roles":["read"],"grantedToV2":{"group":{"id":"g1"}}},
				{"roles":["read"],"grantedToV2":{"group":{"id":"g2","displayName":"Finance"}}}]}`))
		}
	}))
	defer cleanup()
	s.live.now = func() time.Time { return time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC) }
	got, err := s.FetchACL(context.Background(), "plan")
	if want := []string{"group:Team Owners", "group:g1", "group:Finance", "user:u1", "user:u2"}; err != nil || !slices.Equal(got.ACL, want) {
		t.Errorf("FetchACL = %q, %v; want %q", got.ACL, err, want)
	}
	if got, err = s.FetchACL(context.Background(), "open"); err != nil || !slices.Equal(got.ACL, []string{contentsource.NoReader}) {
		t.Errorf("a file with only an open link = %q, %v; want nobody", got.ACL, err)
	}
	if got, err = s.FetchACL(context.Background(), "gone"); !errors.As(err, new(contentsource.ReadersUnknown)) || !contentsource.Refused(err) {
		t.Errorf("an item that is not there = %+v, %v; want unknown readers of that item", got, err)
	}
}

func TestSharePointSkipsWhatIsNotText(t *testing.T) {
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("PK\x03\x04\x14\x00"))
	}))
	defer cleanup()
	if doc, err := s.Fetch(context.Background(), "plan"); !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("Fetch = %q, %v; want a skip without an extractor", doc.Body, err)
	}
}
