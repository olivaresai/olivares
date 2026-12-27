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
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const (
	azDeltaCursorPrefix = "azdelta:"
	azKeyCursorPrefix   = "azkey:" // List: go on after this document id

	// pageSize is the most documents one search returns. A search for 1,000 that finds
	// more answers with 1,000 and no link to the rest, so a full page is followed by a
	// search for what comes after its last document:
	// https://learn.microsoft.com/azure/search/search-pagination-page-layout
	pageSize = 1000
)

// errKeyOrder is what an index with more than one page answers for when its key cannot
// order the documents. The attributes of a field are set when it is created.
var errKeyOrder = fmt.Errorf("azureaisearch: the index has %d documents or more and its field \"id\" is not both sortable and filterable, so the rest cannot be listed; add those attributes to the field in a new index", pageSize)

// quoteOData writes a string constant of a filter.
func quoteOData(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }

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

// listFields returns the select value for lists, which need no content.
func (lc *liveClient) listFields() string {
	fields := []string{"id", lc.titleField}
	if lc.timestampField != "" {
		fields = append(fields, lc.timestampField)
	}
	return strings.Join(fields, ",")
}

// azDeltaCursor goes on inside one pass: at NextURL, or after the document AfterID whose
// timestamp is AfterTime (empty: it has none).
type azDeltaCursor struct {
	NextURL   string `json:"u,omitempty"`
	HighWater string `json:"hw,omitempty"`
	AfterID   string `json:"id,omitempty"`
	AfterTime string `json:"t,omitempty"`
}

// filter selects what comes after the cursor's document, ordered by timestamp and id.
// Documents without a timestamp come first.
func (c azDeltaCursor) filter(field string) string {
	id := quoteOData(c.AfterID)
	if c.AfterTime == "" {
		return fmt.Sprintf("(%s eq null and id gt %s) or %s ne null", field, id, field)
	}
	return fmt.Sprintf("%s gt %s or (%s eq %s and id gt %s)", field, c.AfterTime, field, c.AfterTime, id)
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
	if c.AfterID == "" {
		validatedURL, err := content.ValidateSameOriginURL(endpoint, c.NextURL)
		if err != nil {
			return azDeltaCursor{}, fmt.Errorf("azureaisearch: invalid delta cursor URL: %w", err)
		}
		c.NextURL = validatedURL
	} else if c.AfterTime != "" {
		if _, _, err := content.ValidateRFC3339(c.AfterTime); err != nil {
			return azDeltaCursor{}, fmt.Errorf("azureaisearch: invalid delta cursor time: %w", err)
		}
	}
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
// after strict RFC3339 validation. Without a timestamp_field there is no list of
// changes and the engine lists the index instead.
//
// Timestamps never expire — Expired is always false. All returned entries carry
// ChangeContent: the search API does not distinguish ACL-only changes from
// content changes.
//
// ┌─────────────────────────────────────────────────────────────────────────────┐
// │ KNOWN LIMITATION — AZURE AI SEARCH CANNOT REPORT DOCUMENT DELETIONS        │
// │                                                                             │
// │ Search/list responses only surface documents that currently exist. Deleted │
// │ documents are found by the listing the engine runs after each delta         │
// │ (OmitsDeletes).                                                             │
// └─────────────────────────────────────────────────────────────────────────────┘
//
// ResumeToken is the RFC3339 timestamp of the most recently modified changed
// document on the final page of the pass.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}

	if s.live.timestampField == "" {
		return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: DeltaList requires timestamp_field: %w", contentsource.ErrNoDelta)
	}

	var (
		latestModifiedAt time.Time
		sr               searchResponse
		ordered          = true // by timestamp and id, so that a full page can be followed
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
		var err error
		if cur.AfterID != "" {
			sr, err = s.live.searchDelta(ctx, cur.filter(s.live.timestampField), true)
		} else {
			sr, err = s.live.search(ctx, "delta", http.MethodGet, cur.NextURL, nil)
		}
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
	} else {
		filter := ""
		if trimmed != "" {
			_, canonical, err := content.ValidateRFC3339(trimmed)
			if err != nil {
				return contentsource.DeltaPage{}, fmt.Errorf("azureaisearch: invalid sinceToken: %w", err)
			}
			filter = fmt.Sprintf("%s gt %s", s.live.timestampField, canonical)
		}
		var err error
		sr, err = s.live.searchDelta(ctx, filter, true)
		if isBadRequest(err) {
			// The id of this index may not be sortable. By the timestamp alone a full page
			// ends the pass, and the next sync goes on from its last timestamp.
			ordered = false
			sr, err = s.live.searchDelta(ctx, filter, false)
		}
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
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
		return page, nil
	}
	if ordered && len(sr.Value) >= pageSize {
		last := sr.Value[len(sr.Value)-1]
		next := azDeltaCursor{HighWater: hw, AfterID: extractDocID(last)}
		if next.AfterID == "" {
			return contentsource.DeltaPage{}, errors.New("azureaisearch: a document has no text id")
		}
		if t := parseTimestampField(last, s.live.timestampField); !t.IsZero() {
			next.AfterTime = t.UTC().Format(time.RFC3339Nano)
		}
		page.NextToken = encodeDeltaCursor(next)
		return page, nil
	}
	page.ResumeToken = hw
	return page, nil
}

// OmitsDeletes says that DeltaList never names a deleted document (contentsource.DeletionBlind).
func (s *Source) OmitsDeletes() bool { return true }

// searchDelta searches the index in the order of the timestamp, and of the id when byKey.
func (lc *liveClient) searchDelta(ctx context.Context, filter string, byKey bool) (searchResponse, error) {
	// Azure AI Search POST /docs/search uses unprefixed JSON body fields
	// (top, select, orderby, filter), not GET query-parameter $-prefixes.
	body := map[string]any{
		"search":  "*",
		"top":     pageSize,
		"select":  lc.listFields(),
		"orderby": lc.timestampField + " asc",
	}
	if byKey {
		body["orderby"] = lc.timestampField + " asc,id asc"
	}
	if filter != "" {
		body["filter"] = filter
	}
	data, err := json.Marshal(body)
	if err != nil {
		return searchResponse{}, fmt.Errorf("azureaisearch: marshal search body: %w", err)
	}
	reqURL := fmt.Sprintf("%s/indexes/%s/docs/search?api-version=%s", lc.endpoint, url.PathEscape(lc.indexName), apiVersion)
	return lc.search(ctx, "delta", http.MethodPost, reqURL, data)
}

// statusError is an answer other than 200.
type statusError struct {
	what string
	code int
}

func (e statusError) Error() string {
	return fmt.Sprintf("azureaisearch: %s returned HTTP %d", e.what, e.code)
}

// UpstreamStatus is the HTTP status of the answer (contentsource.Refused).
func (e statusError) UpstreamStatus() int { return e.code }

func isBadRequest(err error) bool {
	var se statusError
	return errors.As(err, &se) && se.code == http.StatusBadRequest
}

// search sends one search and reads its answer. what names it in an error.
func (lc *liveClient) search(ctx context.Context, what, method, reqURL string, body []byte) (searchResponse, error) {
	var sr searchResponse
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bytes.NewReader(body))
	if err != nil {
		return sr, fmt.Errorf("azureaisearch: build %s request: %w", what, err)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	lc.setAuth(req)
	req.Header.Set("Accept", "application/json")
	resp, err := lc.http.Do(req)
	if err != nil {
		return sr, fmt.Errorf("azureaisearch: %s request: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return sr, statusError{what, resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return sr, fmt.Errorf("azureaisearch: read %s body: %w", what, err)
	}
	if err := json.Unmarshal(data, &sr); err != nil {
		return sr, fmt.Errorf("azureaisearch: parse %s response: %w", what, err)
	}
	return sr, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("azureaisearch: List requires live mode")
	}

	var sr searchResponse
	var err error
	ordered := true
	cursor = strings.TrimSpace(cursor)
	switch after, isKey := strings.CutPrefix(cursor, azKeyCursorPrefix); {
	case isKey:
		sr, err = s.live.searchList(ctx, "id gt "+quoteOData(after), true)
		if isBadRequest(err) {
			err = errKeyOrder
		}
	case cursor != "":
		validated, verr := content.ValidateSameOriginURL(s.live.endpoint, cursor)
		if verr != nil {
			return nil, "", fmt.Errorf("azureaisearch: invalid list cursor: %w", verr)
		}
		sr, err = s.live.search(ctx, "list", http.MethodGet, validated, nil)
	default:
		sr, err = s.live.searchList(ctx, "", true)
		if isBadRequest(err) {
			ordered = false // one page needs no order
			sr, err = s.live.searchList(ctx, "", false)
		}
	}
	if err != nil {
		return nil, "", err
	}

	nextLink := strings.TrimSpace(sr.NextLink)
	if nextLink != "" {
		validatedNext, err := content.ValidateSameOriginURL(s.live.endpoint, nextLink)
		if err != nil {
			return nil, "", fmt.Errorf("azureaisearch: unsafe @odata.nextLink: %w", err)
		}
		nextLink = validatedNext
	} else if len(sr.Value) >= pageSize {
		last := extractDocID(sr.Value[len(sr.Value)-1])
		switch {
		case last == "":
			return nil, "", errors.New("azureaisearch: a document has no text id")
		case !ordered:
			last = "" // the next call says why the rest cannot be listed; this page is stored
		}
		nextLink = azKeyCursorPrefix + last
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

// searchList lists the index in the order of the id when byKey.
func (lc *liveClient) searchList(ctx context.Context, filter string, byKey bool) (searchResponse, error) {
	values := url.Values{}
	values.Set("api-version", apiVersion)
	values.Set("$select", lc.listFields())
	values.Set("$top", strconv.Itoa(pageSize))
	if byKey {
		values.Set("$orderby", "id asc")
	}
	if filter != "" {
		values.Set("$filter", filter)
	}
	// A space goes as %20: OData does not say that a plus sign is one.
	query := strings.ReplaceAll(values.Encode(), "+", "%20")
	return lc.search(ctx, "list", http.MethodGet, fmt.Sprintf("%s/indexes/%s/docs?%s", lc.endpoint, url.PathEscape(lc.indexName), query), nil)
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
func (s *Source) FetchACL(ctx context.Context, docID string) (_ contentsource.ACLResult, err error) {
	defer contentsource.OnlyReaders(&err)
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("azureaisearch: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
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
		return contentsource.ACLResult{}, statusError{"acl", resp.StatusCode}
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
