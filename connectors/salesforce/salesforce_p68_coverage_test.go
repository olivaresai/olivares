// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

type p68SFRoundTripper func(*http.Request) (*http.Response, error)

func (f p68SFRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p68SFResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestValidSalesforceIDAndBuildSOQLP68(t *testing.T) {
	validIDs := []string{
		"0015g00000AbCdE",
		"0015g00000AbCdEFGH",
		"500000000000001AAA",
	}
	for _, id := range validIDs {
		if !validSalesforceID(id) {
			t.Fatalf("validSalesforceID(%q) = false, want true", id)
		}
	}
	invalidIDs := []string{
		"",
		"0015g00000AbCd",
		"0015g00000AbCdEF",
		"0015g00000AbCdEFGHI",
		"0015g00000AbC-E",
		"0015g00000' OR 1=1",
	}
	for _, id := range invalidIDs {
		if validSalesforceID(id) {
			t.Fatalf("validSalesforceID(%q) = true, want false", id)
		}
	}

	full, err := buildSOQL("Account", "")
	if err != nil || strings.Contains(full, "WHERE") || !strings.HasSuffix(full, "FROM Account ORDER BY SystemModstamp ASC") {
		t.Fatalf("full SOQL unexpected: %q err=%v", full, err)
	}
	inc, err := buildSOQL("Case", "2026-05-15T14:22:00Z")
	if err != nil || !strings.Contains(inc, "WHERE SystemModstamp > 2026-05-15T14:22:00Z") {
		t.Fatalf("incremental SOQL unexpected: %q err=%v", inc, err)
	}

	if got := parseTime("not-a-timestamp"); !got.IsZero() {
		t.Fatalf("invalid parseTime = %v, want zero", got)
	}
	if got := parseTime(" 2026-05-15T14:22:00.000Z "); !got.Equal(time.Date(2026, 5, 15, 14, 22, 0, 0, time.UTC)) {
		t.Fatalf("valid parseTime = %v", got)
	}
}

func TestExportModeOpenListFetchAndContextCancelP68(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument || s.Descriptor().Name != Name {
		t.Fatalf("Kind=%q Descriptor.Name=%q", s.Kind(), s.Descriptor().Name)
	}

	// Empty export_path opens cleanly with 0 docs.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty export_path: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%d, %q, %v)", len(refs), next, err)
	}

	// Export file skips empty IDs and populates ACL/SpaceRef.
	dir := t.TempDir()
	exportFile := filepath.Join(dir, "accounts.json")
	payload := `{"records":[
		{"attributes":{"type":"Account"},"Id":"   ","Name":"Skip"},
		{"attributes":{"type":"Account"},"Id":"0015g00000AbCdE","Name":"Acme Corp","Description":"Primary account","SystemModstamp":"2026-05-15T14:22:00.000Z","OwnerId":"005000000000001","SharingModel":"Private"}
	],"done":true}`
	if err := os.WriteFile(exportFile, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": exportFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "0015g00000AbCdE")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.SpaceRef != "sobject:Account" || doc.Attributes["sobject_type"] != "Account" || doc.Body != "Primary account" {
		t.Fatalf("Fetch doc unexpected: %+v", doc)
	}

	// Canceled context is honored before reading store.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(canceled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("List canceled = %v, want context.Canceled", err)
	}
	if _, err := s.Fetch(canceled, "0015g00000AbCdE"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch canceled = %v, want context.Canceled", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestLiveListCursorAndErrorPathsP68(t *testing.T) {
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("newLiveClient without base_url should fail")
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"base_url":       "https://org.example.salesforce.com/",
		"credential_ref": "tok-p68",
		"sobject_types":  "Case, Account",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	var gotURLs []string
	var gotAuth string
	s.live.http = &http.Client{Transport: p68SFRoundTripper(func(req *http.Request) (*http.Response, error) {
		gotURLs = append(gotURLs, req.URL.String())
		gotAuth = req.Header.Get("Authorization")
		if strings.Contains(req.URL.Path, "next-page-bad-status") {
			return p68SFResp(503, "unavailable"), nil
		}
		if strings.Contains(req.URL.Path, "next-page-bad-json") {
			return p68SFResp(200, "{broken"), nil
		}
		return p68SFResp(200, `{"records":[{"Id":"500000000000001","Name":"Ticket 1","SystemModstamp":"2026-06-01T00:00:00Z"},{"Id":""}],"nextRecordsUrl":"/services/data/v59.0/query/01gNEXT","done":false}`), nil
	})}

	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List live first page: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "500000000000001" || !strings.HasPrefix(next, sfListCursorPrefix) {
		t.Fatalf("List live = (%+v, %q)", refs, next)
	}
	if gotAuth != "Bearer tok-p68" || !strings.Contains(gotURLs[0], "FROM+Case") {
		t.Fatalf("auth=%q url=%q", gotAuth, gotURLs[0])
	}

	// Returned cursor resolves against baseURL.
	if _, _, err := s.List(context.Background(), next); err != nil {
		t.Fatalf("List live cursor: %v", err)
	}
	if gotURLs[1] != "https://org.example.salesforce.com/services/data/v59.0/query/01gNEXT" {
		t.Fatalf("resolved cursor URL = %q", gotURLs[1])
	}

	if _, _, err := s.List(context.Background(), "/next-page-bad-status"); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("bad status err = %v, want HTTP 503", err)
	}
	if _, _, err := s.List(context.Background(), "/next-page-bad-json"); err == nil || !strings.Contains(err.Error(), "parse list response") {
		t.Fatalf("bad json err = %v, want parse list response", err)
	}
}

func TestLiveFetchFallbackAcrossSObjectTypesP68(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":          "live",
		"base_url":      "https://org.example.salesforce.com",
		"sobject_types": "Account,Case",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	if _, err := s.Fetch(context.Background(), "bad-id"); err == nil || !strings.Contains(err.Error(), "invalid record ID") {
		t.Fatalf("invalid ID err = %v", err)
	}

	s.live.http = &http.Client{Transport: p68SFRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/Account/") {
			return p68SFResp(404, `[{"errorCode":"NOT_FOUND"}]`), nil
		}
		if strings.Contains(req.URL.Path, "/Case/500000000000001") {
			return p68SFResp(200, `{"Name":"Case Alpha","OwnerId":"005000000000009","SharingModel":"Read","SystemModstamp":"2026-06-02T10:00:00Z"}`), nil
		}
		if strings.Contains(req.URL.Path, "/Case/500000000000500") {
			return p68SFResp(500, `error`), nil
		}
		return p68SFResp(404, `not found`), nil
	})}

	doc, err := s.Fetch(context.Background(), "500000000000001")
	if err != nil {
		t.Fatalf("Fetch fallback: %v", err)
	}
	if doc.SpaceRef != "sobject:Case" || doc.Title != "Case Alpha" || doc.ContentType != "application/json" {
		t.Fatalf("fetched doc unexpected: %+v", doc)
	}

	if _, err := s.Fetch(context.Background(), "500000000000500"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("HTTP 500 err = %v", err)
	}
	if _, err := s.Fetch(context.Background(), "500000000000404"); err == nil || !strings.Contains(err.Error(), "not found in any configured SObject type") {
		t.Fatalf("all-404 err = %v", err)
	}
}

func TestDeltaListAndFetchACLEdgeCasesP68(t *testing.T) {
	// Export-mode source rejects live-only methods.
	exp := New()
	if _, err := exp.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("DeltaList in export mode should fail")
	}
	if _, err := exp.FetchACL(context.Background(), "0015g00000AbCdE"); err == nil {
		t.Fatal("FetchACL in export mode should fail")
	}

	s := New()
	_ = s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":          "live",
		"base_url":      "https://org.example.salesforce.com",
		"sobject_types": "Account,Case",
	}})
	s.live.http = &http.Client{Transport: p68SFRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/query") {
			if strings.Contains(req.URL.RawQuery, "Account") {
				return p68SFResp(200, `{"records":[{"Id":"0015g00000AbCdE","Name":"A1","SystemModstamp":"2026-06-01T10:00:00Z"},{"Id":"  "}]}`), nil
			}
			return p68SFResp(200, `{"records":[{"Id":"500000000000001","Name":"C1","SystemModstamp":"2026-06-05T15:30:00Z"}]}`), nil
		}
		if strings.Contains(req.URL.Path, "/Account/") {
			return p68SFResp(404, `not found`), nil
		}
		if strings.Contains(req.URL.Path, "/Case/500000000000001") {
			return p68SFResp(200, `{"Id":"500000000000001","OwnerId":"005000000000007"}`), nil
		}
		return p68SFResp(500, `server error`), nil
	})}

	page1, err := s.DeltaList(context.Background(), "2026-05-01T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList page 1: %v", err)
	}
	if len(page1.Changes) != 1 || !strings.HasPrefix(page1.NextToken, sfDeltaCursorPrefix) || page1.ResumeToken != "" {
		t.Fatalf("DeltaList page 1 = %+v", page1)
	}
	page2, err := s.DeltaList(context.Background(), page1.NextToken)
	if err != nil {
		t.Fatalf("DeltaList page 2: %v", err)
	}
	if len(page2.Changes) != 1 || page2.NextToken != "" || !maps.Equal(readUpTo(t, page2.ResumeToken), map[string]string{"Account": "2026-06-01T10:00:00Z", "Case": "2026-06-05T15:30:00Z"}) {
		t.Fatalf("DeltaList page 2 = %+v", page2)
	}

	if _, err := s.FetchACL(context.Background(), "short"); err == nil {
		t.Fatal("FetchACL invalid ID should fail")
	}
	acl, err := s.FetchACL(context.Background(), "500000000000001")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if len(acl.ACL) != 1 || acl.ACL[0] != "owner:005000000000007" {
		t.Fatalf("FetchACL = %+v, want [owner:005000000000007]", acl)
	}
	if _, err := s.FetchACL(context.Background(), "500000000000999"); err == nil {
		t.Fatal("FetchACL missing across all types should fail")
	}
}
