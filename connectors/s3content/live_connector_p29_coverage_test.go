// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestNewLiveClientAndS3URLP29(t *testing.T) {
	if _, err := newLiveClient(sdk.Config{}); err == nil || !strings.Contains(err.Error(), "bucket is required") {
		t.Fatalf("newLiveClient(empty) = %v, want bucket required error", err)
	}

	// Default AWS endpoint uses virtual-hosted style unless path_style=true.
	lcVH, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"bucket": "my-docs",
		"region": "eu-west-1",
	}})
	if err != nil {
		t.Fatalf("newLiveClient(vh): %v", err)
	}
	if lcVH.pathStyle {
		t.Fatal("expected virtual-hosted style when endpoint is omitted")
	}
	gotVH := lcVH.s3URL("dir/a+b=c.txt", "list-type=2")
	if gotVH != "https://my-docs.s3.eu-west-1.amazonaws.com/dir/a%2Bb%3Dc.txt?list-type=2" {
		t.Fatalf("virtual-hosted s3URL = %q", gotVH)
	}
	if gotRoot := lcVH.s3URL("", "list-type=2"); gotRoot != "https://my-docs.s3.eu-west-1.amazonaws.com/?list-type=2" {
		t.Fatalf("virtual-hosted root s3URL = %q", gotRoot)
	}

	// Custom endpoint defaults to path-style.
	lcPS, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"bucket":   "my-docs",
		"endpoint": "https://minio.local:9000/",
	}})
	if err != nil {
		t.Fatalf("newLiveClient(ps): %v", err)
	}
	if !lcPS.pathStyle || lcPS.region != defaultRegion {
		t.Fatalf("pathStyle=%v region=%q", lcPS.pathStyle, lcPS.region)
	}
	if gotPS := lcPS.s3URL("notes/file.md", "acl"); gotPS != "https://minio.local:9000/my-docs/notes/file.md?acl" {
		t.Fatalf("path-style s3URL = %q", gotPS)
	}
	if gotPSRoot := lcPS.s3URL("", "list-type=2"); gotPSRoot != "https://minio.local:9000/my-docs?list-type=2" {
		t.Fatalf("path-style root s3URL = %q", gotPSRoot)
	}
}

func TestDeltaCursorEncodeDecodeP29(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	maxSeen := time.Date(2026, 6, 2, 12, 30, 0, 0, time.UTC)

	tok := encodeDeltaCursor(since, "cont-tok-1", maxSeen)
	gotSince, gotCont, gotMax, expired, err := decodeDeltaCursor(tok)
	if err != nil || expired {
		t.Fatalf("decodeDeltaCursor(valid) err=%v expired=%v", err, expired)
	}
	if !gotSince.Equal(since) || gotCont != "cont-tok-1" || !gotMax.Equal(maxSeen) {
		t.Fatalf("decoded = (%v, %q, %v)", gotSince, gotCont, gotMax)
	}

	// Empty token.
	s0, c0, m0, exp0, err0 := decodeDeltaCursor("  ")
	if err0 != nil || exp0 || !s0.IsZero() || c0 != "" || !m0.IsZero() {
		t.Fatalf("decodeDeltaCursor(empty) = (%v, %q, %v, %v, %v)", s0, c0, m0, exp0, err0)
	}

	// Plain RFC3339 resume token.
	s1, c1, m1, exp1, err1 := decodeDeltaCursor("2026-06-05T08:00:00Z")
	if err1 != nil || exp1 || c1 != "" || !m1.IsZero() || s1.Year() != 2026 {
		t.Fatalf("decodeDeltaCursor(rfc3339) = (%v, %q, %v, %v, %v)", s1, c1, m1, exp1, err1)
	}

	// Corrupt / invalid tokens degrade to expired=true.
	badTokens := []string{
		"not-a-timestamp",
		s3DeltaCursorPrefix + "!!!invalid-base64!!!",
		s3DeltaCursorPrefix + base64.RawURLEncoding.EncodeToString([]byte("{bad-json")),
		s3DeltaCursorPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"since":"bad","continuation":"c"}`)),
		s3DeltaCursorPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"max":"bad","continuation":"c"}`)),
	}
	for _, bt := range badTokens {
		_, _, _, exp, err := decodeDeltaCursor(bt)
		if err != nil || !exp {
			t.Errorf("decodeDeltaCursor(%q) = (expired=%v, err=%v), want (true, nil)", bt, exp, err)
		}
	}
}

func TestLiveListFetchDeltaAndACLP29(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify SigV4 headers are attached.
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("list-type") == "2":
			if q.Get("continuation-token") == "" {
				_, _ = io.WriteString(w, `<ListBucketResult>
					<IsTruncated>true</IsTruncated>
					<NextContinuationToken>page-2</NextContinuationToken>
					<Contents><Key>docs/old.txt</Key><LastModified>2026-06-01T00:00:00Z</LastModified></Contents>
					<Contents><Key>docs/new.json</Key><LastModified>2026-06-03T10:00:00Z</LastModified></Contents>
					<Contents><Key>   </Key><LastModified>2026-06-03T10:00:00Z</LastModified></Contents>
				</ListBucketResult>`)
			} else {
				_, _ = io.WriteString(w, `<ListBucketResult>
					<IsTruncated>false</IsTruncated>
					<Contents><Key>docs/newer.txt</Key><LastModified>2026-06-04T12:00:00Z</LastModified></Contents>
				</ListBucketResult>`)
			}
		case r.URL.RawQuery == "acl":
			_, _ = io.WriteString(w, `<AccessControlPolicy><AccessControlList>
				<Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser"><ID>cid-1</ID></Grantee></Grant>
				<Grant><Grantee type="CanonicalUser"><DisplayName>fallback-owner</DisplayName></Grantee></Grant>
				<Grant><Grantee type="Group"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee></Grant>
				<Grant><Grantee type="AmazonCustomerByEmail"><EmailAddress>sec@example.com</EmailAddress></Grantee></Grant>
			</AccessControlList></AccessControlPolicy>`)
		case r.URL.RawQuery == "tagging":
			_, _ = io.WriteString(w, `<Tagging><TagSet>
				<Tag><Key>Team</Key><Value>sec</Value></Tag>
				<Tag><Key>Classification</Key><Value>confidential</Value></Tag>
			</TagSet></Tagging>`)
		case r.URL.Path == "/kb-bucket/docs/new.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"hello":"world"}`)
		case r.URL.Path == "/kb-bucket/docs/no-ct.bin":
			// No Content-Type header -> defaults to application/octet-stream.
			w.Header()["Content-Type"] = nil
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "rawbytes")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %q", s.Kind())
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":              "live",
		"bucket":            "kb-bucket",
		"prefix":            "docs/",
		"endpoint":          srv.URL,
		"access_key_id":     "AKIAEXAMPLE",
		"secret_access_key": "secret-example",
	}}); err != nil {
		t.Fatalf("Open(live): %v", err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	// List page 1 + page 2.
	refs1, next1, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List(page1): %v", err)
	}
	if len(refs1) != 2 || next1 != "page-2" {
		t.Fatalf("List(page1) = (%d refs, next=%q), want (2, page-2)", len(refs1), next1)
	}

	// DeltaList with sinceToken filters out docs/old.txt and returns NextToken, then ResumeToken.
	dp1, err := s.DeltaList(context.Background(), "2026-06-02T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList(p1): %v", err)
	}
	if len(dp1.Changes) != 1 || dp1.Changes[0].DocRef.DocID != "docs/new.json" || dp1.NextToken == "" {
		t.Fatalf("DeltaList(p1) = %+v", dp1)
	}
	dp2, err := s.DeltaList(context.Background(), dp1.NextToken)
	if err != nil {
		t.Fatalf("DeltaList(p2): %v", err)
	}
	if len(dp2.Changes) != 1 || dp2.ResumeToken != "2026-06-04T12:00:00Z" {
		t.Fatalf("DeltaList(p2) = %+v", dp2)
	}

	// Expired cursor short-circuits.
	dpExp, err := s.DeltaList(context.Background(), "corrupt-token")
	if err != nil || !dpExp.Expired {
		t.Fatalf("DeltaList(corrupt) = (%+v, %v), want Expired=true", dpExp, err)
	}

	// Fetch document + FetchACL.
	doc, err := s.Fetch(context.Background(), "docs/new.json")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.Body != `{"hello":"world"}` || doc.Classification != "confidential" || doc.SpaceRef != "s3:kb-bucket" {
		t.Fatalf("Fetch doc = %+v", doc)
	}
	if len(doc.ACL) != 4 {
		t.Fatalf("Fetch ACL = %v, want 4 entries", doc.ACL)
	}

	aclRes, err := s.FetchACL(context.Background(), "docs/new.json")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if aclRes.Classification != "confidential" || len(aclRes.ACL) != 4 {
		t.Fatalf("FetchACL = %+v", aclRes)
	}

	// Fetch 404 returns HTTP error.
	if _, err := s.Fetch(context.Background(), "docs/missing.txt"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("Fetch(missing) = %v, want HTTP 404", err)
	}
}

func TestNonLiveGuardsAndContextCancellationP29(t *testing.T) {
	s := New()
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("DeltaList(non-live) = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "k"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("FetchACL(non-live) = %v", err)
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("listLive(non-live) = %v", err)
	}
	if _, err := s.fetchLive(context.Background(), "k"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("fetchLive(non-live) = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(ctx, ""); err == nil {
		t.Fatal("List(canceled) = nil, want error")
	}
	if _, err := s.Fetch(ctx, "k"); err == nil {
		t.Fatal("Fetch(canceled) = nil, want error")
	}

	if got := contentTypeForKey("no-ext-file"); got != "application/octet-stream" {
		t.Errorf("contentTypeForKey(no-ext) = %q", got)
	}
	if got := classificationFromTags(s3Tagging{}); got != "" {
		t.Errorf("classificationFromTags(empty) = %q", got)
	}
}
