// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

type p62RoundTripFunc func(*http.Request) (*http.Response, error)

func (f p62RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p62Resp(status int, contentType, body string) *http.Response {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestS3URLAndHelpersP62(t *testing.T) {
	// Virtual-hosted style vs path style, empty key vs special-char key.
	vh := &liveClient{endpoint: "https://s3.us-east-1.amazonaws.com", bucket: "kb-docs", pathStyle: false}
	if got := vh.s3URL("", "list-type=2"); got != "https://kb-docs.s3.us-east-1.amazonaws.com/?list-type=2" {
		t.Errorf("virtual-hosted empty key URL = %q", got)
	}
	if got := vh.s3URL("dir/a+b=c$1.txt", ""); !strings.Contains(got, "https://kb-docs.s3.us-east-1.amazonaws.com/dir/a%2Bb%3Dc%241.txt") {
		t.Errorf("virtual-hosted encoded key URL = %q", got)
	}

	ps := &liveClient{endpoint: "https://minio.local:9000", bucket: "kb-docs", pathStyle: true}
	if got := ps.s3URL("", "list-type=2"); got != "https://minio.local:9000/kb-docs?list-type=2" {
		t.Errorf("path-style empty key URL = %q", got)
	}
	if got := ps.s3URL("notes/readme.md", "acl"); got != "https://minio.local:9000/kb-docs/notes/readme.md?acl" {
		t.Errorf("path-style key URL = %q", got)
	}

	if lastSegment("a/b/c.txt") != "c.txt" || lastSegment("plain") != "plain" || lastSegment("trailing/") != "trailing/" {
		t.Error("lastSegment returned unexpected result")
	}
	if !parseTime("not-a-date").IsZero() {
		t.Error("parseTime should return zero time on invalid input")
	}
	if got := parseTime("2026-06-15T08:30:00+02:00"); got.UTC().Hour() != 6 {
		t.Errorf("parseTime UTC conversion wrong: %v", got)
	}
	if got := contentTypeForKey("noext"); got != "application/octet-stream" {
		t.Errorf("contentTypeForKey(noext) = %q", got)
	}
	if got := firstNonEmpty("  ", " picked ", "other"); got != "picked" {
		t.Errorf("firstNonEmpty = %q", got)
	}
}

func TestDeltaCursorEncodeDecodeP62(t *testing.T) {
	// Empty token -> zero values, not expired.
	since, cont, maxT, expired, err := decodeDeltaCursor("")
	if err != nil || expired || !since.IsZero() || cont != "" || !maxT.IsZero() {
		t.Fatalf("empty cursor = (%v, %q, %v, %v, %v)", since, cont, maxT, expired, err)
	}

	// Plain RFC3339 token.
	since, cont, maxT, expired, err = decodeDeltaCursor("2026-06-01T12:00:00Z")
	if err != nil || expired || since.Year() != 2026 || cont != "" || !maxT.IsZero() {
		t.Fatalf("RFC3339 cursor = (%v, %q, %v, %v, %v)", since, cont, maxT, expired, err)
	}

	// Round-trip encoded cursor.
	tSince := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	tMax := time.Date(2026, 6, 2, 15, 0, 0, 0, time.UTC)
	enc := encodeDeltaCursor(tSince, "tok-page-2", tMax)
	since, cont, maxT, expired, err = decodeDeltaCursor(enc)
	if err != nil || expired || !since.Equal(tSince) || cont != "tok-page-2" || !maxT.Equal(tMax) {
		t.Fatalf("round-trip cursor = (%v, %q, %v, %v, %v)", since, cont, maxT, expired, err)
	}

	// Malformed tokens report expired=true without error.
	for _, bad := range []string{
		"not-rfc3339",
		s3DeltaCursorPrefix + "!!!invalid-base64!!!",
		s3DeltaCursorPrefix + "bm90LWpzb24", // "not-json"
	} {
		_, _, _, exp, err := decodeDeltaCursor(bad)
		if err != nil || !exp {
			t.Errorf("decodeDeltaCursor(%q) = (expired=%v, err=%v), want (true, nil)", bad, exp, err)
		}
	}
}

func TestACLPolicyAndTaggingHelpersP62(t *testing.T) {
	policy := s3AccessControlPolicy{
		Grants: []s3Grant{
			{Grantee: s3Grantee{XSIType: "CanonicalUser", ID: "canon-123", DisplayName: "ignored-pii"}},
			{Grantee: s3Grantee{Type: "CanonicalUser", DisplayName: "fallback-name"}},
			{Grantee: s3Grantee{XSIType: "Group", URI: "http://acs.amazonaws.com/groups/global/AllUsers"}},
			{Grantee: s3Grantee{Type: "AmazonCustomerByEmail", EmailAddress: "ops@example.test"}},
			{Grantee: s3Grantee{Type: "Unknown", ID: "skip"}},
		},
	}
	acl := aclFromPolicy(policy)
	want := []string{"user:canon-123", "user:fallback-name", "group:AllUsers", "email:ops@example.test"}
	if len(acl) != len(want) {
		t.Fatalf("aclFromPolicy = %v, want %v", acl, want)
	}
	for i := range want {
		if acl[i] != want[i] {
			t.Errorf("acl[%d] = %q, want %q", i, acl[i], want[i])
		}
	}

	tags := s3Tagging{Tags: []s3Tag{
		{Key: "env", Value: "prod"},
		{Key: "Classification", Value: " confidential "},
	}}
	if got := classificationFromTags(tags); got != "confidential" {
		t.Errorf("classificationFromTags = %q, want confidential", got)
	}
	if got := classificationFromTags(s3Tagging{}); got != "" {
		t.Errorf("empty tags classification = %q, want empty", got)
	}
}

func TestExportModeOpenListFetchAndErrorsP62(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument || s.Descriptor().Name != Name {
		t.Fatalf("unexpected Kind/Descriptor")
	}
	// Empty export_path -> empty store, no error.
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Error("DeltaList in export mode must fail")
	}
	if _, err := s.FetchACL(context.Background(), "k"); err == nil {
		t.Error("FetchACL in export mode must fail")
	}

	// Write a JSON export with grants and tagging.
	dir := t.TempDir()
	expPath := filepath.Join(dir, "objects.json")
	payload := `{
		"bucket": "corp-kb",
		"objects": [
			{"key": ""},
			{
				"key": "guides/onboarding.txt",
				"lastModified": "2026-06-10T12:00:00Z",
				"body": "Welcome",
				"acl": {"grants": [
					{"grantee": {"type": "Group", "uri": "http://acs.amazonaws.com/groups/global/AuthenticatedUsers"}, "permission": "READ"},
					{"grantee": {"type": "CanonicalUser", "id": "abc123", "displayName": "PII Person"}, "permission": "FULL_CONTROL"}
				]},
				"tagging": {"classification": "internal"}
			}
		]
	}`
	if err := os.WriteFile(expPath, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expPath}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "corp-kb/guides/onboarding.txt" {
		t.Fatalf("List = (%+v, %v)", refs, err)
	}
	doc, err := s.Fetch(context.Background(), "corp-kb/guides/onboarding.txt")
	if err != nil || doc.ContentType != "text/plain" || doc.Classification != "internal" || doc.SpaceRef != "s3:corp-kb" {
		t.Fatalf("Fetch = (%+v, %v)", doc, err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestLiveModeListFetchDeltaAndACLP62(t *testing.T) {
	ctx := context.Background()
	if _, err := newLiveClient(sdk.Config{}); err == nil {
		t.Error("newLiveClient without bucket must fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"mode":              "live",
		"bucket":            "docs-bucket",
		"prefix":            "kb/",
		"endpoint":          "https://s3.local.test",
		"access_key_id":     "AKIAEXAMPLE",
		"secret_access_key": "secret-example",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	s.live.now = func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	s.live.http = &http.Client{
		Transport: p62RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			q := req.URL.RawQuery
			switch {
			case strings.Contains(q, "list-type=2"):
				return p62Resp(http.StatusOK, "application/xml", `<ListBucketResult>
					<IsTruncated>true</IsTruncated>
					<NextContinuationToken>next-2</NextContinuationToken>
					<Contents><Key>kb/old.txt</Key><LastModified>2026-06-01T00:00:00Z</LastModified></Contents>
					<Contents><Key>kb/new.txt</Key><LastModified>2026-06-12T00:00:00Z</LastModified></Contents>
				</ListBucketResult>`), nil
			case q == "acl":
				return p62Resp(http.StatusOK, "application/xml", `<AccessControlPolicy><AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser"><ID>uid-1</ID></Grantee></Grant></AccessControlList></AccessControlPolicy>`), nil
			case q == "tagging":
				return p62Resp(http.StatusOK, "application/xml", `<Tagging><TagSet><Tag><Key>classification</Key><Value>restricted</Value></Tag></TagSet></Tagging>`), nil
			default:
				return p62Resp(http.StatusOK, "", "raw object body"), nil
			}
		}),
	}

	refs, next, err := s.List(ctx, "")
	if err != nil || len(refs) != 2 || next != "next-2" {
		t.Fatalf("List live = (%+v, %q, %v)", refs, next, err)
	}
	delta, err := s.DeltaList(ctx, "2026-06-05T00:00:00Z")
	if err != nil || len(delta.Changes) != 1 || delta.Changes[0].DocRef.DocID != "kb/new.txt" || delta.NextToken == "" {
		t.Fatalf("DeltaList = (%+v, %v)", delta, err)
	}
	doc, err := s.Fetch(ctx, "kb/new.txt")
	if err != nil || doc.Body != "raw object body" || doc.ContentType != "application/octet-stream" || doc.Classification != "restricted" {
		t.Fatalf("Fetch live = (%+v, %v)", doc, err)
	}
	aclRes, err := s.FetchACL(ctx, "kb/new.txt")
	if err != nil || aclRes.Classification != "restricted" || len(aclRes.ACL) != 1 {
		t.Fatalf("FetchACL = (%+v, %v)", aclRes, err)
	}
}
