// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestSalesforceDescriptorCloseAndOpenValidation(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) != 8 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"mode": "live"}}); err == nil || !strings.Contains(err.Error(), "base_url is required") {
		t.Fatalf("expected base_url required error, got %v", err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":      "live",
		"base_url":  "https://myorg.my.salesforce.com///",
		"login_url": "https://test.salesforce.com/",
	}}); err != nil {
		t.Fatalf("Open(live defaults): %v", err)
	}
	if s.live.baseURL != "https://myorg.my.salesforce.com" {
		t.Errorf("baseURL = %q", s.live.baseURL)
	}
	if s.live.loginURL != "https://test.salesforce.com" {
		t.Errorf("loginURL = %q", s.live.loginURL)
	}
	wantTypes := []string{"Account", "Case", "Knowledge__kav", "ContentDocument"}
	if !reflect.DeepEqual(s.live.sobjectTypes, wantTypes) {
		t.Errorf("sobjectTypes = %v, want %v", s.live.sobjectTypes, wantTypes)
	}
}

func TestSalesforceValidIDAndBuildSOQLTable(t *testing.T) {
	idCases := []struct {
		name string
		id   string
		want bool
	}{
		{"valid-15-char", "001Dn000000001A", true},
		{"valid-18-char", "ka0Dn000000EXAMPLE", true},
		{"too-short-14", "001Dn000000001", false},
		{"invalid-len-16", "001Dn000000001AB", false},
		{"too-long-19", "ka0Dn000000EXAMPLE1", false},
		{"contains-hyphen", "001Dn00000-001A", false},
		{"contains-quote", "001Dn00000'001A", false},
		{"empty", "", false},
	}
	for _, tc := range idCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validSalesforceID(tc.id); got != tc.want {
				t.Errorf("validSalesforceID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}

	soqlFull, err := buildSOQL("Account", "")
	if err != nil || strings.Contains(soqlFull, "WHERE") || !strings.Contains(soqlFull, "FROM Account ORDER BY SystemModstamp ASC LIMIT 200") {
		t.Errorf("unexpected full SOQL: %q err=%v", soqlFull, err)
	}
	soqlInc, err := buildSOQL("Case", "2026-05-01T00:00:00Z")
	if err != nil || !strings.Contains(soqlInc, "WHERE SystemModstamp > 2026-05-01T00:00:00Z ORDER BY SystemModstamp ASC LIMIT 200") {
		t.Errorf("unexpected incremental SOQL: %q err=%v", soqlInc, err)
	}
}

func TestSalesforceParseTimeAndToDocumentTable(t *testing.T) {
	timeCases := []struct {
		name     string
		in       string
		wantZero bool
		wantHour int
	}{
		{"empty", "", true, 0},
		{"invalid", "bad-date", true, 0},
		{"ms-utc", "2026-05-15T14:22:00.000Z", false, 14},
		{"offset-to-utc", "2026-05-15T16:22:00+02:00", false, 14},
	}
	for _, tc := range timeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if got.IsZero() != tc.wantZero {
				t.Fatalf("parseTime(%q).IsZero() = %v, want %v", tc.in, got.IsZero(), tc.wantZero)
			}
			if !tc.wantZero && (got.Location() != time.UTC || got.Hour() != tc.wantHour) {
				t.Errorf("parseTime(%q) = %v, want UTC hour %d", tc.in, got, tc.wantHour)
			}
		})
	}

	rec := sfRecord{ID: "001Dn000000001A", Name: "Acme"}
	rec.Attributes.Type = "Account"
	doc := toDocument(rec)
	if len(doc.ACL) != 0 || doc.SpaceRef != "sobject:Account" || doc.Attributes["sobject_type"] != "Account" {
		t.Errorf("unexpected toDocument without owner/sharing: %+v", doc)
	}
}

func TestSalesforceCanceledContextAndExportSkipsBlankID(t *testing.T) {
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.json")
	if err := os.WriteFile(exportPath, []byte(`{"records":[{"Id":" ","Name":"Skip"},{"Id":"001Dn000000001A","Name":"Keep","attributes":{"type":"Account"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": exportPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "001Dn000000001A" {
		t.Fatalf("expected 1 ref, got %+v", refs)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(ctx, ""); err != context.Canceled {
		t.Errorf("List canceled err = %v, want context.Canceled", err)
	}
	if _, err := s.Fetch(ctx, "001Dn000000001A"); err != context.Canceled {
		t.Errorf("Fetch canceled err = %v, want context.Canceled", err)
	}
}

func TestSalesforceLiveErrorAndFallbackPaths(t *testing.T) {
	t.Run("fetch-and-acl-fallback-across-sobject-types", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/sobjects/Account/") {
				http.NotFound(w, r)
				return
			}
			if strings.Contains(r.URL.Path, "/sobjects/Case/") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"Name":"Support Case","OwnerId":"005OWNER99","SharingModel":"Private"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode":          "live",
			"base_url":      srv.URL,
			"sobject_types": "Account,Case",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		doc, err := s.Fetch(context.Background(), "500Dn000000001A")
		if err != nil {
			t.Fatalf("Fetch fallback: %v", err)
		}
		if doc.SpaceRef != "sobject:Case" || doc.Attributes["sobject_type"] != "Case" || strings.Join(doc.ACL, ",") != "owner:005OWNER99,sharing:Private" {
			t.Errorf("unexpected fallback doc: %+v", doc)
		}

		acl, err := s.FetchACL(context.Background(), "500Dn000000001A")
		if err != nil {
			t.Fatalf("FetchACL fallback: %v", err)
		}
		if strings.Join(acl.ACL, ",") != "owner:005OWNER99" {
			t.Errorf("unexpected fallback ACL: %+v", acl)
		}
	})

	t.Run("fetch-invalid-id-and-not-found-errors", func(t *testing.T) {
		s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer cleanup()

		if _, err := s.Fetch(context.Background(), "bad-id"); err == nil || !strings.Contains(err.Error(), "invalid record ID") {
			t.Fatalf("expected invalid record ID error, got %v", err)
		}
		if _, err := s.Fetch(context.Background(), "001Dn000000001A"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected not found error, got %v", err)
		}
		if _, err := s.FetchACL(context.Background(), "001Dn000000001A"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected FetchACL not found error, got %v", err)
		}
	})

	t.Run("http-500-and-bad-json-errors", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
		}{
			{"http-500", http.StatusInternalServerError, "err"},
			{"bad-json", http.StatusOK, "{broken"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer cleanup()

				if _, err := s.DeltaList(context.Background(), "2026-05-01T00:00:00Z"); err == nil {
					t.Error("expected DeltaList error")
				}
				if _, _, err := s.List(context.Background(), ""); err == nil {
					t.Error("expected List error")
				}
				if _, err := s.Fetch(context.Background(), "001Dn000000001A"); err == nil {
					t.Error("expected Fetch error")
				}
			})
		}
	})
}
