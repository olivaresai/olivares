// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureaisearch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const azDeltaCursorPrefix = "azdelta:"

var (
	validAzureIndexRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	validAzureFieldRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_/-]{0,127}$`)
)

func validateAzureField(kind, name string) error {
	if !validAzureFieldRe.MatchString(name) {
		return fmt.Errorf("azureaisearch: invalid %s %q", kind, name)
	}
	return nil
}

// liveClient holds the runtime state for Azure AI Search REST API access.
type liveClient struct {
	http           *http.Client
	endpoint       string
	indexName      string
	apiKey         string
	authScheme     string
	securityField  string
	timestampField string
	contentField   string
	titleField     string
}

// newLiveClient constructs a liveClient from resolved configuration.
// The credential_ref setting is expected to hold the already-resolved API key
// or token (the composition root resolves the secret reference before Open).
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	endpointRaw := strings.TrimSpace(cfg.Get("endpoint"))
	if endpointRaw == "" {
		return nil, errors.New("azureaisearch: endpoint is required for live mode")
	}
	endpoint, err := content.ValidateBaseURL(endpointRaw)
	if err != nil {
		return nil, fmt.Errorf("azureaisearch: invalid endpoint: %w", err)
	}
	indexName := strings.TrimSpace(cfg.Get("index_name"))
	if indexName == "" {
		return nil, errors.New("azureaisearch: index_name is required for live mode")
	}
	if !validAzureIndexRe.MatchString(indexName) {
		return nil, fmt.Errorf("azureaisearch: invalid index_name %q", indexName)
	}
	authScheme := strings.TrimSpace(cfg.Get("auth_scheme"))
	if authScheme == "" {
		authScheme = "api_key"
	}
	contentField := strings.TrimSpace(cfg.Get("content_field"))
	if contentField == "" {
		contentField = "content"
	}
	if err := validateAzureField("content_field", contentField); err != nil {
		return nil, err
	}
	titleField := strings.TrimSpace(cfg.Get("title_field"))
	if titleField == "" {
		titleField = "title"
	}
	if err := validateAzureField("title_field", titleField); err != nil {
		return nil, err
	}
	securityField := strings.TrimSpace(cfg.Get("security_field"))
	if securityField != "" {
		if err := validateAzureField("security_field", securityField); err != nil {
			return nil, err
		}
	}
	timestampField := strings.TrimSpace(cfg.Get("timestamp_field"))
	if timestampField != "" {
		if err := validateAzureField("timestamp_field", timestampField); err != nil {
			return nil, err
		}
	}
	return &liveClient{
		http:           content.NewLiveHTTPClient(0),
		endpoint:       endpoint,
		indexName:      indexName,
		apiKey:         strings.TrimSpace(cfg.Get("credential_ref")),
		authScheme:     authScheme,
		securityField:  securityField,
		timestampField: timestampField,
		contentField:   contentField,
		titleField:     titleField,
	}, nil
}

// apiVersion is the Azure AI Search REST API version used by this connector.
const apiVersion = "2024-07-01"

// setAuth sets the authentication header on the request according to the
// configured auth scheme.
func (lc *liveClient) setAuth(req *http.Request) {
	switch lc.authScheme {
	case "managed_identity":
		if lc.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+lc.apiKey)
		}
	default: // api_key
		if lc.apiKey != "" {
			req.Header.Set("api-key", lc.apiKey)
		}
	}
}

// selectFields returns the comma-separated select value for search queries.
func (lc *liveClient) selectFields() string {
	fields := []string{"id", lc.titleField, lc.contentField}
	if lc.timestampField != "" {
		fields = append(fields, lc.timestampField)
	}
	if lc.securityField != "" {
		fields = append(fields, lc.securityField)
	}
	return strings.Join(fields, ",")
}

type azDeltaCursor struct {
	NextURL   string `json:"u"`
	HighWater string `json:"hw,omitempty"`
}

func encodeDeltaCursor(c azDeltaCursor) string {
	b, _ := json.Marshal(c)
	return azDeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeDeltaCursor(raw, endpoint string) (azDeltaCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, azDeltaCursorPrefix))
	if err != nil {
		return azDeltaCursor{}, fmt.Errorf("azureaisearch: decode delta cursor: %w", err)
	}
	var c azDeltaCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return azDeltaCursor{}, fmt.Errorf("azureaisearch: parse delta cursor: %w", err)
	}
	validatedURL, err := content.ValidateSameOriginURL(endpoint, c.NextURL)
	if err != nil {
		return azDeltaCursor{}, fmt.Errorf("azureaisearch: invalid delta cursor URL: %w", err)
	}
	c.NextURL = validatedURL
	if c.HighWater != "" {
		_, canonical, err := content.ValidateRFC3339(c.HighWater)
		if err != nil {
			return azDeltaCursor{}, fmt.Errorf("azureaisearch: invalid delta cursor high-water: %w", err)
		}
		c.HighWater = canonical
	}
	return c, nil
}

// DeltaList queries the Azure AI Search index for documents modified since
// sinceToken. sinceToken is an RFC3339 timestamp (or an intra-pass NextToken
// returned by an earlier DeltaList call); when empty the full index is
// queried. Filtering uses the configured timestamp_field in an OData filter
// after strict RFC3339 validation.
//
// Timestamps never expire — Expired is always false. All returned entries carry
// ChangeContent: the search API does not distinguish ACL-only changes from
// content changes.
//
// ┌─────────────────────────────────────────────────────────────────────────────┐
// │ KNOWN LIMITATION — AZURE AI SEARCH CANNOT REPORT DOCUMENT DELETIONS        │
// │                                                                             │
// │ Search/list responses only surface documents that currently exist. Deleted │
// │ documents are detected by full-list reconciliation: comparing List's live   │
// │ document set with the indexed set and deleting disappeared IDs.             │
// └─────────────────────────────────────────────────────────────────────────────┘
//
// ResumeToken is the RFC3339 timestamp of the most recently modified changed
// document on the final page of the pass.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, errors.New("azureaisearch: DeltaList requires live mode")
	}

	var (
		req              *http.Request
		latestModifiedAt time.Time
		err              error
	)

	trimmed := strings.TrimSpace(sinceToken)
	if strings.HasPrefix(trimmed, azDeltaCursorPrefix) {
		cur, derr := decodeDeltaCursor(trimmed, s.live.endpoint)
		if derr != nil {
			return contentsource.DeltaPage{}, derr
		}
		if cur.HighWater != "" {
			latestModifiedAt = parseTime(cur.HighWater)
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, cur.NextURL, nil)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: build delta next request: %w", err)
		}
	} else {
		var canonicalSince string
		if trimmed != "" {
			_, canonical, verr := content.ValidateRFC3339(trimmed)
			if verr != nil {
				return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: invalid sinceToken: %w", verr)
			}
			canonicalSince = canonical
		}

		reqURL := fmt.Sprintf(
			"%s/indexes/%s/docs/search?api-version=%s",
			s.live.endpoint, url.PathEscape(s.live.indexName), apiVersion,
		)

		// Azure AI Search POST /docs/search uses unprefixed JSON body fields
		// (top, select, orderby, filter), not GET query-parameter $-prefixes.
		body := map[string]any{
			"search": "*",
			"top":    1000,
			"select": s.live.selectFields(),
		}
		if s.live.timestampField != "" {
			body["orderby"] = s.live.timestampField + " asc"
			if canonicalSince != "" {
				body["filter"] = fmt.Sprintf("%s gt %s", s.live.timestampField, canonicalSince)
			}
		}

		bodyBytes, merr := json.Marshal(body)
		if merr != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: marshal search body: %w", merr)
		}

		req, err = http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: build delta request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
	}

	s.live.setAuth(req)
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: delta request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: delta returned HTTP %d", resp.StatusCode)
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: read delta body: %w", err)
	}

	var sr searchResponse
	if err := json.Unmarshal(respBody, &sr); err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: parse delta response: %w", err)
	}

	// Timestamps never expire — Expired is always false.
	page := contentsource.DeltaPage{}
	for _, raw := range sr.Value {
		docID := extractDocID(raw)
		if docID == "" {
			continue
		}
		title := stringField(raw, s.live.titleField)
		modifiedAt := parseTimestampField(raw, s.live.timestampField)

		if modifiedAt.After(latestModifiedAt) {
			latestModifiedAt = modifiedAt
		}

		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(docID, content.MaxRefLen),
				Title:       content.Truncate(title, content.MaxTitleLen),
				ContentType: "text/plain",
				ModifiedAt:  modifiedAt,
			},
			ChangeKind: contentsource.ChangeContent,
		})
	}

	hw := ""
	if !latestModifiedAt.IsZero() {
		hw = latestModifiedAt.UTC().Format(time.RFC3339)
	}

	if nextLink := strings.TrimSpace(sr.NextLink); nextLink != "" {
		validatedNext, err := content.ValidateSameOriginURL(s.live.endpoint, nextLink)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: unsafe @odata.nextLink: %w", err)
		}
		page.NextToken = encodeDeltaCursor(azDeltaCursor{
			NextURL:   validatedNext,
			HighWater: hw,
		})
	} else {
		page.ResumeToken = hw
	}

	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("azureaisearch: List requires live mode")
	}

	reqURL := strings.TrimSpace(cursor)
	if reqURL != "" {
		validated, err := content.ValidateSameOriginURL(s.live.endpoint, reqURL)
		if err != nil {
			return nil, "", fmt.Errorf("azureaisearch: invalid list cursor: %w", err)
		}
		reqURL = validated
	} else {
		values := url.Values{}
		values.Set("api-version", apiVersion)
		values.Set("$select", s.live.selectFields())
		values.Set("$top", "1000")
		reqURL = fmt.Sprintf("%s/indexes/%s/docs?%s", s.live.endpoint, url.PathEscape(s.live.indexName), values.Encode())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("azureaisearch: build list request: %w", err)
	}
	s.live.setAuth(req)
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("azureaisearch: list request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("azureaisearch: list returned HTTP %d", resp.StatusCode)
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return nil, "", fmt.Errorf("azureaisearch: read list body: %w", err)
	}
	var sr searchResponse
	if err := json.Unmarshal(respBody, &sr); err != nil {
		return nil, "", fmt.Errorf("azureaisearch: parse list response: %w", err)
	}

	nextLink := strings.TrimSpace(sr.NextLink)
	if nextLink != "" {
		validatedNext, err := content.ValidateSameOriginURL(s.live.endpoint, nextLink)
		if err != nil {
			return nil, "", fmt.Errorf("azureaisearch: unsafe @odata.nextLink: %w", err)
		}
		nextLink = validatedNext
	}

	refs := make([]contentsource.DocRef, 0, len(sr.Value))
	for _, raw := range sr.Value {
		docID := extractDocID(raw)
		if docID == "" {
			continue
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(docID, content.MaxRefLen),
			Title:       content.Truncate(stringField(raw, s.live.titleField), content.MaxTitleLen),
			ContentType: "application/json",
			ModifiedAt:  parseTimestampField(raw, s.live.timestampField),
		})
	}
	return refs, nextLink, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("azureaisearch: Fetch requires live mode")
	}
	if strings.TrimSpace(docID) == "" {
		return contentsource.Document{}, errors.New("azureaisearch: docID is required")
	}
	values := url.Values{}
	values.Set("api-version", apiVersion)
	values.Set("$select", s.live.selectFields())
	reqURL := fmt.Sprintf(
		"%s/indexes/%s/docs/%s?%s",
		s.live.endpoint, url.PathEscape(s.live.indexName), url.PathEscape(docID), values.Encode(),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("azureaisearch: build fetch request: %w", err)
	}
	s.live.setAuth(req)
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("azureaisearch: fetch request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return contentsource.Document{}, fmt.Errorf("azureaisearch: fetch returned HTTP %d", resp.StatusCode)
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("azureaisearch: read fetch body: %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(respBody, &raw); err != nil {
		return contentsource.Document{}, fmt.Errorf("azureaisearch: parse fetch response: %w", err)
	}
	return contentsource.Document{
		Source:      contentsource.SourceAzureAISearch,
		DocID:       content.Truncate(docID, content.MaxRefLen),
		Title:       content.Truncate(stringField(raw, s.live.titleField), content.MaxTitleLen),
		Body:        string(respBody),
		ContentType: "application/json",
		ACL:         content.CleanACL(extractACL(raw, s.live.securityField)),
		SpaceRef:    "index:" + s.live.indexName,
		ModifiedAt:  parseTimestampField(raw, s.live.timestampField),
	}, nil
}

// FetchACL fetches the security field for a single document from the index and
// returns its ACL entries as "principal:<value>".
//
// If no security_field is configured, an empty ACLResult is returned.
func (s *Source) FetchACL(ctx context.Context, docID string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, errors.New("azureaisearch: FetchACL requires live mode")
	}

	// If no security field is configured, there are no ACL entries to fetch.
	if s.live.securityField == "" {
		return contentsource.ACLResult{}, nil
	}
	if strings.TrimSpace(docID) == "" {
		return contentsource.ACLResult{}, errors.New("azureaisearch: docID is required")
	}

	values := url.Values{}
	values.Set("api-version", apiVersion)
	values.Set("$select", s.live.securityField)
	reqURL := fmt.Sprintf(
		"%s/indexes/%s/docs/%s?%s",
		s.live.endpoint, url.PathEscape(s.live.indexName), url.PathEscape(docID), values.Encode(),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: build acl request: %w", err)
	}
	s.live.setAuth(req)
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: acl request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: acl returned HTTP %d", resp.StatusCode)
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: read acl body: %w", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(respBody, &raw); err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: parse acl response: %w", err)
	}

	acl := extractACL(raw, s.live.securityField)
	return contentsource.ACLResult{
		ACL: content.CleanACL(acl),
	}, nil
}
