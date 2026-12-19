// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sapodata

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSourceMetadataAndExportEdgeCasesP37(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) < 7 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %v, want ClassDocument", s.Kind())
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Empty export_path succeeds with empty store.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty export_path: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%v, %q, %v)", refs, next, err)
	}

	// Canceled context on List and Fetch.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(cctx, ""); err == nil {
		t.Fatal("List(canceled) = nil, want error")
	}
	if _, err := s.Fetch(cctx, "Materials('M1')"); err == nil {
		t.Fatal("Fetch(canceled) = nil, want error")
	}

	// Export file with blank ID skipped, valid entity mapped.
	dir := t.TempDir()
	expFile := filepath.Join(dir, "odata.json")
	payload := `{
		"value": [
			{"@odata.id": "  ", "Name": "Skipped"},
			{
				"@odata.id": "Materials('MAT1')",
				"Name": "Bolt",
				"Description": "M8 Steel Bolt",
				"LastChangeDateTime": "2026-06-01T10:00:00Z",
				"AuthorizationGroup": " Z_MAT_READ ",
				"_attributes": {"plant": "1000"}
			}
		]
	}`
	if err := os.WriteFile(expFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "Materials('MAT1')")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.SpaceRef != "entity_set:Materials" || doc.Attributes["plant"] != "1000" || strings.Join(doc.ACL, ",") != "role:Z_MAT_READ" {
		t.Fatalf("unexpected doc: %+v", doc)
	}

	// Non-live mode rejects live-only methods.
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("DeltaList export mode = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "MAT1"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("FetchACL export mode = %v", err)
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil {
		t.Fatal("listLive with nil liveClient = nil, want error")
	}
	if _, err := s.fetchLive(context.Background(), "MAT1"); err == nil {
		t.Fatal("fetchLive with nil liveClient = nil, want error")
	}
}

func TestLiveConfigAndHelpersP37(t *testing.T) {
	// Missing required live config fields.
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"service_path": "/svc"}}); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("missing base_url = %v", err)
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"base_url": "https://sap.example.com"}}); err == nil || !strings.Contains(err.Error(), "service_path") {
		t.Fatalf("missing service_path = %v", err)
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"base_url":     "https://sap.example.com",
		"service_path": "/svc",
		"auth_scheme":  "oauth2_btp",
	}}); err == nil || !strings.Contains(err.Error(), "token_url") {
		t.Fatalf("missing token_url for oauth2_btp = %v", err)
	}

	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"base_url":     "https://sap.example.com/",
		"service_path": "/sap/opu/odata4/",
		"entity_sets":  " Materials , Orders ",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if lc.entitySet() != "Materials" {
		t.Errorf("entitySet() = %q, want Materials", lc.entitySet())
	}
	if got, err := lc.entityPath("Materials('M1')"); err != nil || got != "Materials('M1')" {
		t.Errorf("entityPath(qualified) = (%q, %v)", got, err)
	}
	if got, err := lc.entityPath("M'1"); err != nil || got != "Materials('M%27%271')" {
		t.Errorf("entityPath(raw) = (%q, %v)", got, err)
	}

	lcDefault := &liveClient{baseURL: "https://sap.example.com"}
	if lcDefault.entitySet() != "EntitySet" {
		t.Errorf("default entitySet() = %q", lcDefault.entitySet())
	}

	// validateDeltaLink SSRF protection.
	if _, err := lc.validateDeltaLink("https://sap.example.com/next"); err != nil {
		t.Errorf("validateDeltaLink same host: %v", err)
	}
	if _, err := lc.validateDeltaLink("http://sap.example.com/next"); err == nil {
		t.Error("validateDeltaLink scheme mismatch = nil, want error")
	}
	if _, err := lc.validateDeltaLink("https://evil.example.com/next"); err == nil {
		t.Error("validateDeltaLink host mismatch = nil, want error")
	}

	if got := extractEntitySet("Orders('O1')"); got != "Orders" {
		t.Errorf("extractEntitySet = %q", got)
	}
	if got := extractEntitySet("PlainID"); got != "PlainID" {
		t.Errorf("extractEntitySet(plain) = %q", got)
	}
	if !parseTime("bad").IsZero() {
		t.Error("parseTime(bad) should be zero")
	}
	if got := parseTime("2026-06-01T12:00:00+02:00"); got.Location() != time.UTC || got.Hour() != 10 {
		t.Errorf("parseTime(offset) = %v", got)
	}
}

func TestLiveListFetchDeltaAndACLP37(t *testing.T) {
	var gotAuth string
	var srvURL string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Query().Get("$deltatoken") == "expired":
			w.WriteHeader(http.StatusGone)
		case r.URL.Query().Get("$deltatoken") != "":
			_, _ = io.WriteString(w, `{
				"value": [
					{"@odata.id": " "},
					{"@odata.id": "Materials('M1')", "Name": "Updated Bolt", "Description": "Steel", "LastChangeDateTime": "2026-06-02T00:00:00Z"},
					{"@odata.id": "Materials('M2')", "Name": "", "Description": ""}
				],
				"@odata.nextLink": "`+srvURL+`/sap/Materials?$skiptoken=2",
				"@odata.deltaLink": "`+srvURL+`/sap/Materials?$deltatoken=next"
			}`)
		case r.URL.Query().Get("$select") == "AuthorizationGroup":
			_, _ = io.WriteString(w, `{"AuthorizationGroup":"Z_SALES"}`)
		case strings.Contains(r.URL.Path, "Materials("):
			_, _ = io.WriteString(w, `{"Name":"Bolt","Description":"Steel","AuthorizationGroup":"Z_MAT","LastChangeDateTime":"2026-06-02T00:00:00Z"}`)
		default:
			_, _ = io.WriteString(w, `{
				"value": [
					{"@odata.id": "Materials('M1')", "Name": "Bolt", "Description": "Steel"},
					{"@odata.id": "Materials('M_DEL')", "Name": "", "Description": ""}
				],
				"@odata.nextLink": "`+srvURL+`/sap/Materials?$skip=100"
			}`)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"base_url":       srv.URL,
		"service_path":   "/sap",
		"entity_sets":    "Materials",
		"auth_scheme":    "oauth2_btp",
		"token_url":      srv.URL + "/oauth/token",
		"credential_ref": "btp-bearer-p37",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	// List live skips empty name+description entries and returns nextLink.
	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List live: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "Materials('M1')" || !strings.Contains(next, "$skip=100") {
		t.Fatalf("List live = (%+v, %q)", refs, next)
	}
	if gotAuth != "Bearer btp-bearer-p37" {
		t.Fatalf("Authorization = %q, want Bearer", gotAuth)
	}

	// List live rejects cross-host cursor (SSRF guard).
	if _, _, err := s.List(context.Background(), "https://evil.example.com/sap/Materials"); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("List cross-host cursor = %v", err)
	}

	// DeltaList initial call maps content + deletion marker.
	delta, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(delta.Changes) != 2 || delta.Changes[0].ChangeKind != contentsource.ChangeContent || delta.Changes[1].ChangeKind != contentsource.ChangeDeleted {
		t.Fatalf("DeltaList changes = %+v", delta.Changes)
	}
	if delta.NextToken == "" || delta.ResumeToken == "" {
		t.Fatalf("DeltaList tokens missing: %+v", delta)
	}

	// DeltaList 410 Gone sets Expired=true.
	expPage, err := s.DeltaList(context.Background(), srv.URL+"/sap/Materials?$deltatoken=expired")
	if err != nil || !expPage.Expired {
		t.Fatalf("DeltaList 410 = (%+v, %v), want Expired=true", expPage, err)
	}

	// DeltaList SSRF check.
	if _, err := s.DeltaList(context.Background(), "https://evil.example.com/sap/Materials?$deltatoken=1"); err == nil {
		t.Fatal("DeltaList cross-host = nil, want error")
	}

	// Fetch live falls back to docID when @odata.id omitted.
	doc, err := s.Fetch(context.Background(), "M1")
	if err != nil {
		t.Fatalf("Fetch live: %v", err)
	}
	if doc.Title != "Bolt" || strings.Join(doc.ACL, ",") != "role:Z_MAT" {
		t.Fatalf("Fetch live doc = %+v", doc)
	}

	// FetchACL returns PFCG role.
	acl, err := s.FetchACL(context.Background(), "M'1")
	if err != nil || strings.Join(acl.ACL, ",") != "role:Z_SALES" {
		t.Fatalf("FetchACL = (%+v, %v)", acl, err)
	}

	// Basic auth header check.
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	(&liveClient{authScheme: "basic", token: "dXNlcjpwYXNz"}).setAuth(req)
	if req.Header.Get("Authorization") != "Basic dXNlcjpwYXNz" {
		t.Fatalf("basic auth header = %q", req.Header.Get("Authorization"))
	}
}
