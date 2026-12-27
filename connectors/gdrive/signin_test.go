// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/connectors/internal/signin/signintest"
	"github.com/olivaresai/olivares/sdk"
)

// A service account's key file signs in by itself, and its key is not sent.
func TestDriveSignsInWithAServiceAccount(t *testing.T) {
	key := signintest.NewKey(t)
	mux := http.NewServeMux()
	srv := signintest.Server(t, mux, key.PEM, key.OneLine)
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if claims, ok := key.Claims(r.FormValue("assertion")); !ok || claims["scope"] != readScope {
			t.Errorf("claims = %v (signed %v)", claims, ok)
		}
		_, _ = w.Write([]byte(`{"access_token":"minted","expires_in":3599}`))
	})
	mux.HandleFunc("/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer minted" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"files":[{"id":"f1","name":"Plan"}]}`))
	})
	tokenURL = srv.URL + "/token"
	t.Cleanup(func() { tokenURL = signin.GoogleTokenURL })
	file, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "reader@project.example", "private_key": key.PEM,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live", "api_base": srv.URL + "/v3", "credential_ref": string(file),
	}}); err != nil {
		t.Fatal(err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 {
		t.Fatalf("List = %v, %v", refs, err)
	}
}

// The credential goes to api_base with every request, so it must be an https address. Only the
// machine itself can be asked in the clear.
func TestDriveRefusesAnAddressInTheClear(t *testing.T) {
	for base, ok := range map[string]bool{
		"": true, "https://drive.example/v3/": true, "http://127.0.0.1:8080": true,
		"http://drive.example/v3": false, "https://reader:secret@drive.example": false, "drive.example": false,
	} {
		err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode": "live", "api_base": base, "credential_ref": "token-1",
		}})
		if (err == nil) != ok {
			t.Errorf("api_base %q: %v", base, err)
		}
	}
}

// Drive tells changes only from a position on, so the first pass asks for a full listing and
// keeps the position from before it. So does one that has a position of an earlier version,
// which never listed.
func TestDriveListsTheFilesThatWereAlreadyThere(t *testing.T) {
	var asked url.Values
	s, cleanup := openLiveGDriveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/changes/startPageToken" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		asked = r.URL.Query()
		_, _ = w.Write([]byte(`{"startPageToken":"900"}`))
	}))
	defer cleanup()
	for _, since := range []string{"", "812"} {
		page, err := s.DeltaList(context.Background(), since)
		if err != nil || !page.Expired || page.ResumeToken != "gdrive:900" || page.NextToken != "" || len(page.Changes) != 0 {
			t.Errorf("since %q: %+v, %v", since, page, err)
		}
	}
	if asked.Get("driveId") != "drive1" || asked.Get("supportsAllDrives") != "true" {
		t.Errorf("the position asked for is not the shared drive's: %v", asked)
	}
}

func TestDriveChangesOfASharedDrive(t *testing.T) {
	var asked url.Values
	s, cleanup := openLiveGDriveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()
		_, _ = w.Write([]byte(`{"newStartPageToken":"901","changes":[
			{"changeType":"drive","driveId":"drive1"},
			{"changeType":"file","fileId":"folder","file":{"id":"folder","mimeType":"application/vnd.google-apps.folder"}},
			{"changeType":"file","fileId":"link","file":{"id":"link","mimeType":"application/vnd.google-apps.shortcut"}},
			{"changeType":"file","fileId":"bin","file":{"id":"bin","mimeType":"text/plain","trashed":true}},
			{"changeType":"file","fileId":"doc","file":{"id":"doc","mimeType":"text/plain"}}]}`))
	}))
	defer cleanup()
	page, err := s.DeltaList(context.Background(), "gdrive:900")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range page.Changes {
		got = append(got, c.DocRef.DocID+" "+string(c.ChangeKind))
	}
	if want := []string{"bin deleted", "doc content"}; !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	for name, want := range map[string]string{"driveId": "drive1", "includeItemsFromAllDrives": "true", "supportsAllDrives": "true", "pageToken": "900"} {
		if asked.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, asked.Get(name), want)
		}
	}
	if strings.Contains(asked.Get("fields"), "labels") || !strings.Contains(asked.Get("fields"), "trashed") {
		t.Errorf("fields = %q", asked.Get("fields"))
	}
}

// The permissions of a file and its labels have requests of their own, in pages. A
// permission that lets nobody read the file now is left out.
func TestDrivePermissionsInPages(t *testing.T) {
	s, cleanup := openLiveGDriveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path + " " + q.Get("pageToken") {
		case "/files/f1/permissions ":
			if q.Get("supportsAllDrives") != "true" {
				t.Error("the permissions of a shared drive's file were not asked for")
			}
			_, _ = w.Write([]byte(`{"nextPageToken":"p2","permissions":[{"id":"g1","type":"group"},{"id":"old","type":"user","deleted":true},{"id":"web","type":"anyone","view":"published"}]}`))
		case "/files/f1/permissions p2":
			_, _ = w.Write([]byte(`{"permissions":[{"id":"u1","type":"user","expirationTime":"2026-03-01T00:00:00Z"},{"id":"u2","type":"user","expirationTime":"2026-05-01T00:00:00Z"}]}`))
		case "/files/f1/listLabels ":
			_, _ = w.Write([]byte(`{"nextPageToken":"l2","labels":[{"id":"a"}]}`))
		case "/files/f1/listLabels l2":
			_, _ = w.Write([]byte(`{"labels":[{"id":"b"}]}`))
		case "/files/f2/permissions ", "/files/f2/listLabels ", "/files/f3/permissions ":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cleanup()
	s.live.now = func() time.Time { return time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC) }
	got, err := s.FetchACL(context.Background(), "f1")
	if err != nil || !slices.Equal(got.ACL, []string{"group:g1", "user:u2"}) || !slices.Equal(got.ExternalLabels, []string{"gdrive:a", "gdrive:b"}) {
		t.Errorf("FetchACL = %+v, %v", got, err)
	}
	if got, err = s.FetchACL(context.Background(), "f2"); err != nil || !slices.Equal(got.ACL, []string{contentsource.NoReader}) {
		t.Errorf("a file nobody may read = %+v, %v", got, err)
	}
	if got, err = s.FetchACL(context.Background(), "f3"); err == nil || !strings.Contains(err.Error(), "labels of the file could not be read") {
		t.Errorf("a file whose labels are not known = %+v, %v; want an error that names the labels", got, err)
	}
}

func TestDriveReadsOnlyText(t *testing.T) {
	files := map[string]struct{ mime, body, query string }{
		"doc":     {appsPrefix + "document", "words", "mimeType=text%2Fplain"},
		"slides":  {appsPrefix + "presentation", "words", "mimeType=text%2Fplain"},
		"sheet":   {appsPrefix + "spreadsheet", "a,b", "mimeType=text%2Fcsv"},
		"note":    {"text/plain", "words", "alt=media&supportsAllDrives=true"},
		"drawing": {appsPrefix + "drawing", "", ""},
		"photo":   {"image/jpeg", "\xff\xd8\xff\xe0\x00\x10JFIF\x00", "alt=media&supportsAllDrives=true"},
		"scan":    {"application/pdf", "%PDF-1.7 ...", "alt=media&supportsAllDrives=true"},
		"report":  {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "PK\x03\x04words", "alt=media&supportsAllDrives=true"},
		"kept":    {"text/plain", "words", ""}, // its owner lets nobody download it
	}
	s, cleanup := openLiveGDriveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.Split(r.URL.Path, "/")[2]
		if r.URL.Query().Has("fields") {
			if !strings.Contains(r.URL.Query().Get("fields"), "capabilities(canDownload)") {
				t.Errorf("%s was not asked whether it can be downloaded", id)
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"name":%q,"mimeType":%q,"capabilities":{"canDownload":%t}}`, id, id, files[id].mime, id != "kept")
			return
		}
		if r.URL.RawQuery != files[id].query || strings.HasSuffix(r.URL.Path, "/export") != strings.HasPrefix(files[id].mime, appsPrefix) {
			t.Errorf("%s was asked for as %s", id, r.URL)
		}
		_, _ = w.Write([]byte(files[id].body))
	}))
	defer cleanup()
	s.UseExtractor(wordsExtractor{})
	for id, want := range map[string]string{"doc": "words", "slides": "words", "sheet": "a,b", "note": "words", "report": "words"} {
		if doc, err := s.Fetch(context.Background(), id); err != nil || doc.Body != want {
			t.Errorf("%s = %q, %v; want %q", id, doc.Body, err, want)
		}
	}
	for _, id := range []string{"drawing", "photo", "scan", "kept"} {
		if doc, err := s.Fetch(context.Background(), id); !errors.Is(err, contentsource.ErrSkipDocument) {
			t.Errorf("%s = %q, %v; want a skip", id, doc.Body, err)
		}
	}
}

type wordsExtractor struct{}

func (wordsExtractor) Extract(context.Context, contentsource.RichDocKind, []byte) (string, string, error) {
	return "words", "docx", nil
}

// Drive gives the permissions and the labels of a file apart, and either can be refused.
func TestDriveSaysWhichAnswerIsMissing(t *testing.T) {
	refused := map[string]string{} // the requests refused for each file
	s, cleanup := openLiveGDriveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		part := strings.Split(r.URL.Path, "/") // "", files, <id>, <what>
		if len(part) == 4 && strings.Contains(refused[part[2]], part[3]) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"permissions":[{"id":"g1","type":"group"}],"labels":[{"id":"secret"}]}`))
	}))
	defer cleanup()
	for id, tc := range map[string]struct {
		refuse  string
		readers bool // only the readers are unknown
		labels  []string
		says    []string
	}{
		"readers": {"permissions", true, []string{"gdrive:secret"}, []string{"acl request: Google Drive refused the access (HTTP 403)"}},
		"labels":  {"listLabels", false, nil, []string{"labels of the file could not be read"}},
		"both":    {"permissions listLabels", false, nil, []string{"acl request: Google Drive refused the access (HTTP 403)", "labels of the file could not be read"}},
	} {
		refused[id] = tc.refuse
		got, err := s.FetchACL(context.Background(), id)
		var unknown contentsource.ReadersUnknown
		if !contentsource.Refused(err) || errors.As(err, &unknown) != tc.readers || len(got.ACL) != 0 || !slices.Equal(got.ExternalLabels, tc.labels) {
			t.Errorf("%s: %+v, %v (only the readers: %v); want labels %v", id, got, err, errors.As(err, &unknown), tc.labels)
			continue
		}
		for _, want := range tc.says {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the error does not say %q: %v", id, want, err)
			}
		}
	}
}
