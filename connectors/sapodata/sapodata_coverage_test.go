// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sapodata

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSAPODataDescriptorAndHelpersCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeContentSource {
		t.Errorf("Descriptor = %q / %q", d.Name, d.Type)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	entityTests := []struct {
		id   string
		want string
	}{
		{"Materials('MAT001')", "Materials"},
		{"PlainID", "PlainID"},
		{"('LeadingParen')", "('LeadingParen')"},
	}
	for _, tc := range entityTests {
		if got := extractEntitySet(tc.id); got != tc.want {
			t.Errorf("extractEntitySet(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}

	wantTime := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if got := parseTime("  2026-07-01T12:00:00+02:00 "); !got.Equal(wantTime) || got.Location() != time.UTC {
		t.Errorf("parseTime offset = %v, want %v UTC", got, wantTime)
	}
	if !parseTime("bad").IsZero() {
		t.Error("parseTime should return zero on invalid input")
	}

	doc := toDocument(odataEntity{
		ID:          "Orders('O1')",
		Name:        "Order 1",
		Description: "Desc",
		AuthGroup:   "   ",
		Attributes:  map[string]string{"plant": "1000"},
	})
	if len(doc.ACL) != 0 || doc.SpaceRef != "entity_set:Orders" || doc.Attributes["plant"] != "1000" {
		t.Errorf("unexpected doc: %+v", doc)
	}
}

func TestSAPODataLiveClientHelpersCoverage(t *testing.T) {
	lcDefault, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"base_url":     "https://sap.example.com/",
		"service_path": "/odata/",
	}})
	if err != nil {
		t.Fatalf("newLiveClient default: %v", err)
	}
	if lcDefault.authScheme != "basic" || lcDefault.baseURL != "https://sap.example.com" || lcDefault.servicePath != "/odata" {
		t.Errorf("unexpected defaults: %+v", lcDefault)
	}
	if got := lcDefault.entitySet(); got != "EntitySet" {
		t.Errorf("default entitySet = %q, want EntitySet", got)
	}
	if got, err := lcDefault.entityPath("O'1"); err != nil || got != "EntitySet('O%27%271')" {
		t.Errorf("entityPath raw = (%q, %v), want EntitySet('O%%27%%271')", got, err)
	}
	if got, err := lcDefault.entityPath("Materials('M1')"); err != nil || got != "Materials('M1')" {
		t.Errorf("entityPath parens = (%q, %v), want Materials('M1')", got, err)
	}

	// setAuth branches: empty token, basic, oauth2_btp.
	authTests := []struct {
		name   string
		scheme string
		token  string
		want   string
	}{
		{name: "empty token", scheme: "basic", token: "", want: ""},
		{name: "basic", scheme: "basic", token: "abc", want: "Basic abc"},
		{name: "oauth2_btp", scheme: "oauth2_btp", token: "tok", want: "Bearer tok"},
	}
	for _, tc := range authTests {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "https://sap.example.com/test", nil)
			(&liveClient{authScheme: tc.scheme, token: tc.token}).setAuth(req)
			if got := req.Header.Get("Authorization"); got != tc.want {
				t.Errorf("Authorization = %q, want %q", got, tc.want)
			}
		})
	}

	// validateDeltaLink branches.
	linkTests := []struct {
		name    string
		link    string
		wantErr bool
	}{
		{name: "same host case-insensitive", link: "https://SAP.EXAMPLE.COM/odata/Materials?$skiptoken=1", wantErr: false},
		{name: "scheme mismatch", link: "http://sap.example.com/odata/Materials", wantErr: true},
		{name: "host mismatch", link: "https://other.example.com/odata/Materials", wantErr: true},
		{name: "invalid url", link: "://bad-url", wantErr: true},
	}
	for _, tc := range linkTests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lcDefault.validateDeltaLink(tc.link)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateDeltaLink(%q) err = %v, wantErr = %v", tc.link, err, tc.wantErr)
			}
		})
	}
}

func TestSAPODataContextAndExportErrorsCoverage(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := s.Fetch(canceled, "id"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}

	dir := t.TempDir()
	valid := filepath.Join(dir, "odata.json")
	if err := os.WriteFile(valid, []byte(`{"value":[{"@odata.id":"  "},{"@odata.id":"Materials('M1')","Name":"Mat"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": valid}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	refs, _, err := s2.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "Materials('M1')" {
		t.Fatalf("refs = %+v, err = %v", refs, err)
	}

	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": bad}}); err == nil {
		t.Error("Open should fail on bad JSON")
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": filepath.Join(dir, "missing.json")}}); err == nil {
		t.Error("Open should fail on missing path")
	}
}

func TestSAPODataLiveDeletionsFallbacksAndErrorsCoverage(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.RawQuery, "$deltatoken=!"):
			_, _ = w.Write([]byte(`{"value":[
				{"@odata.id":"  "},
				{"@odata.id":"Materials('M-DEL')","Name":"","Description":""},
				{"@odata.id":"Materials('M-OK')","Name":"Bolt","Description":"Steel"}
			]}`))
		case strings.Contains(r.URL.RawQuery, "$top=100"):
			_, _ = w.Write([]byte(`{"value":[
				{"@odata.id":"  "},
				{"@odata.id":"Materials('M-DEL')","Name":"","Description":""},
				{"@odata.id":"Materials('M-OK')","Name":"Bolt","Description":"Steel"}
			]}`))
		case strings.Contains(r.URL.RawQuery, "$select=AuthorizationGroup"):
			_, _ = w.Write([]byte(`{"@odata.id":"Materials('M-NOACL')","AuthorizationGroup":""}`))
		default:
			// Empty @odata.id in fetch response falls back to docID.
			_, _ = w.Write([]byte(`{"Name":"Bolt","Description":"Steel"}`))
		}
	})
	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(page.Changes) != 2 || page.Changes[0].ChangeKind != contentsource.ChangeDeleted || page.Changes[1].ChangeKind != contentsource.ChangeContent {
		t.Fatalf("unexpected delta changes: %+v", page.Changes)
	}

	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "Materials('M-OK')" {
		t.Fatalf("List = %+v, err = %v", refs, err)
	}
	if _, _, err := s.List(context.Background(), "https://evil.example.com/steal"); err == nil {
		t.Error("List should reject mismatched cursor host")
	}

	doc, err := s.Fetch(context.Background(), "M-RAW")
	if err != nil || doc.SpaceRef != "entity_set:M-RAW" {
		t.Fatalf("Fetch fallback = %+v, err = %v", doc, err)
	}

	aclRes, err := s.FetchACL(context.Background(), "O'1")
	if err != nil || len(aclRes.ACL) != 0 {
		t.Fatalf("FetchACL empty = %+v, err = %v", aclRes, err)
	}

	// HTTP 500 and bad JSON error paths.
	errSrc, errCleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "err", http.StatusInternalServerError)
	}))
	defer errCleanup()
	if _, err := errSrc.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("DeltaList HTTP 500 err = %v", err)
	}
	if _, _, err := errSrc.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("List HTTP 500 err = %v", err)
	}
	if _, err := errSrc.Fetch(context.Background(), "M1"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("Fetch HTTP 500 err = %v", err)
	}
	if _, err := errSrc.FetchACL(context.Background(), "M1"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("FetchACL HTTP 500 err = %v", err)
	}

	badSrc, badCleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{bad`))
	}))
	defer badCleanup()
	if _, err := badSrc.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "parse delta") {
		t.Errorf("DeltaList bad JSON err = %v", err)
	}
	if _, _, err := badSrc.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "parse list") {
		t.Errorf("List bad JSON err = %v", err)
	}
	if _, err := badSrc.Fetch(context.Background(), "M1"); err == nil || !strings.Contains(err.Error(), "parse fetch") {
		t.Errorf("Fetch bad JSON err = %v", err)
	}
	if _, err := badSrc.FetchACL(context.Background(), "M1"); err == nil || !strings.Contains(err.Error(), "parse acl") {
		t.Errorf("FetchACL bad JSON err = %v", err)
	}
}
