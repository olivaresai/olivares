// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const cfDeltaCursorPrefix = "cfdelta:"

// liveClient holds the runtime state for Confluence Cloud REST API v2 access.
type liveClient struct {
	http     *http.Client
	spaceKey string
	baseURL  string
	token    string
}

// newLiveClient constructs a liveClient from resolved configuration.
// The credential_ref setting is expected to hold the already-resolved bearer
// token (the composition root resolves the secret reference before Open).
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	spaceKey := strings.TrimSpace(cfg.Get("space_key"))
	if spaceKey == "" {
		return nil, errors.New("confluence: space_key is required for live mode")
	}
	baseURLRaw := strings.TrimSpace(cfg.Get("base_url"))
	if baseURLRaw == "" {
		return nil, errors.New("confluence: base_url is required for live mode")
	}
	baseURL, err := content.ValidateBaseURL(baseURLRaw)
	if err != nil {
		return nil, fmt.Errorf("confluence: invalid base_url: %w", err)
	}
	token := strings.TrimSpace(cfg.Get("credential_ref"))
	return &liveClient{
		http:     content.NewLiveHTTPClient(0),
		spaceKey: spaceKey,
		baseURL:  baseURL,
		token:    token,
	}, nil
}

// --- Confluence Cloud v2 API response shapes ---------------------------------

type confluenceV2PagesResponse struct {
	Results []confluenceV2Page `json:"results"`
	Links   struct {
		Next string `json:"next"`
	} `json:"_links"`
}

type confluenceV2Page struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	SpaceID string `json:"spaceId"`
	Version struct {
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
}

type confluenceV2PermissionsResponse struct {
	Results []confluenceV2Permission `json:"results"`
}

type confluenceV2Permission struct {
	Principal struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"principal"`
	Operation struct {
		Key        string `json:"key"`
		TargetType string `json:"targetType"`
	} `json:"operation"`
}

type cfDeltaCursor struct {
	NextURL   string `json:"u"`
	Since     string `json:"s,omitempty"`
	HighWater string `json:"hw,omitempty"`
}

func encodeDeltaCursor(c cfDeltaCursor) string {
	b, _ := json.Marshal(c)
	return cfDeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeDeltaCursor(raw, baseURL string) (cfDeltaCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, cfDeltaCursorPrefix))
	if err != nil {
		return cfDeltaCursor{}, fmt.Errorf("confluence: decode delta cursor: %w", err)
	}
	var c cfDeltaCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return cfDeltaCursor{}, fmt.Errorf("confluence: parse delta cursor: %w", err)
	}
	validatedURL, err := content.ValidateSameOriginURL(baseURL, c.NextURL)
	if err != nil {
		return cfDeltaCursor{}, fmt.Errorf("confluence: invalid delta cursor URL: %w", err)
	}
	c.NextURL = validatedURL
	if c.Since != "" {
		_, canonical, err := content.ValidateRFC3339(c.Since)
		if err != nil {
			return cfDeltaCursor{}, fmt.Errorf("confluence: invalid delta cursor since: %w", err)
		}
		c.Since = canonical
	}
	if c.HighWater != "" {
		_, canonical, err := content.ValidateRFC3339(c.HighWater)
		if err != nil {
			return cfDeltaCursor{}, fmt.Errorf("confluence: invalid delta cursor high-water: %w", err)
		}
		c.HighWater = canonical
	}
	return c, nil
}

// DeltaList calls the Confluence Cloud v2 pages endpoint and returns pages
// modified since sinceToken. sinceToken is an ISO 8601 timestamp (the last
// sync high-water mark) or an intra-pass NextToken returned by an earlier
// DeltaList call. NextToken drains _links.next across pages before ResumeToken
// is emitted on the final page.
//
// ┌─────────────────────────────────────────────────────────────────────────────┐
// │ KNOWN LIMITATION — CONFLUENCE API CANNOT REPORT PAGE DELETIONS             │
// │                                                                             │
// │ The Confluence pages list API only surfaces pages that currently exist.     │
// │ Deleted pages can only be detected via full-list reconciliation: comparing  │
// │ List's current live page set against the previously indexed set and issuing │
// │ deletes for IDs that disappeared. The sync handler performs this orphan     │
// │ detection separately, outside of DeltaList, during full sync passes.        │
// └─────────────────────────────────────────────────────────────────────────────┘
//
// Timestamps never expire, so Expired is always false. All returned entries
// carry ChangeContent: the pages API does not distinguish ACL-only changes
// from content changes.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, errors.New("confluence: DeltaList requires live mode")
	}

	var (
		sinceTime        time.Time
		sinceStr         string
		latestModifiedAt time.Time
		reqURL           string
	)
	trimmed := strings.TrimSpace(sinceToken)
	switch {
	case trimmed == "":
	case strings.HasPrefix(trimmed, cfDeltaCursorPrefix):
		cur, err := decodeDeltaCursor(trimmed, s.live.baseURL)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		reqURL = cur.NextURL
		sinceStr = cur.Since
		if cur.Since != "" {
			sinceTime = parseTime(cur.Since)
		}
		if cur.HighWater != "" {
			latestModifiedAt = parseTime(cur.HighWater)
		}
	default:
		if t, canonical, err := content.ValidateRFC3339(trimmed); err == nil {
			sinceTime = t
			sinceStr = canonical
		}
		// On parse failure fall through with zero time (no filtering) so a bad
		// persisted timestamp triggers a full re-sync rather than a hard error.
	}

	if reqURL == "" {
		reqURL = fmt.Sprintf(
			"%s/wiki/api/v2/spaces/%s/pages?sort=modified-date&limit=100",
			s.live.baseURL, url.PathEscape(s.live.spaceKey),
		)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: build delta request: %w", err)
	}
	if s.live.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: delta request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: delta returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: read delta body: %w", err)
	}

	var pr confluenceV2PagesResponse
	if err := json.Unmarshal(body, &pr); err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: parse delta response: %w", err)
	}

	// Timestamps never expire — Expired is always false.
	page := contentsource.DeltaPage{}
	for _, p := range pr.Results {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		modifiedAt := parseTime(p.Version.CreatedAt)
		// Client-side filtering: skip pages not modified after sinceToken.
		if !sinceTime.IsZero() && !modifiedAt.After(sinceTime) {
			continue
		}
		if modifiedAt.After(latestModifiedAt) {
			latestModifiedAt = modifiedAt
		}
		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(p.ID, content.MaxRefLen),
				Title:       content.Truncate(p.Title, content.MaxTitleLen),
				ContentType: "text/html",
				ModifiedAt:  modifiedAt,
			},
			ChangeKind: contentsource.ChangeContent,
		})
	}

	hw := ""
	if !latestModifiedAt.IsZero() {
		hw = latestModifiedAt.UTC().Format(time.RFC3339)
	}

	if nextRaw := strings.TrimSpace(pr.Links.Next); nextRaw != "" {
		nextURL, err := s.safeNextURL(nextRaw)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		page.NextToken = encodeDeltaCursor(cfDeltaCursor{
			NextURL:   nextURL,
			Since:     sinceStr,
			HighWater: hw,
		})
	} else {
		page.ResumeToken = hw
	}

	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("confluence: List requires live mode")
	}
	reqURL := strings.TrimSpace(cursor)
	if reqURL != "" {
		validated, err := content.ValidateSameOriginURL(s.live.baseURL, reqURL)
		if err != nil {
			return nil, "", fmt.Errorf("confluence: invalid list cursor: %w", err)
		}
		reqURL = validated
	} else {
		reqURL = fmt.Sprintf(
			"%s/wiki/api/v2/spaces/%s/pages?sort=modified-date&limit=100",
			s.live.baseURL, url.PathEscape(s.live.spaceKey),
		)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("confluence: build list request: %w", err)
	}
	if s.live.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("confluence: list request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("confluence: list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return nil, "", fmt.Errorf("confluence: read list body: %w", err)
	}
	var pr confluenceV2PagesResponse
	if err := json.Unmarshal(body, &pr); err != nil {
		return nil, "", fmt.Errorf("confluence: parse list response: %w", err)
	}
	refs := make([]contentsource.DocRef, 0, len(pr.Results))
	for _, p := range pr.Results {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(p.ID, content.MaxRefLen),
			Title:       content.Truncate(p.Title, content.MaxTitleLen),
			ContentType: "text/html",
			ModifiedAt:  parseTime(p.Version.CreatedAt),
		})
	}
	nextURL, err := s.safeNextURL(pr.Links.Next)
	if err != nil {
		return nil, "", err
	}
	return refs, nextURL, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("confluence: Fetch requires live mode")
	}
	if strings.TrimSpace(docID) == "" {
		return contentsource.Document{}, errors.New("confluence: docID is required")
	}
	reqURL := fmt.Sprintf(
		"%s/wiki/rest/api/content/%s?expand=body.storage,version,space",
		s.live.baseURL, url.PathEscape(docID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("confluence: build fetch request: %w", err)
	}
	if s.live.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("confluence: fetch request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return contentsource.Document{}, fmt.Errorf("confluence: fetch returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("confluence: read fetch body: %w", err)
	}
	var p confluencePage
	if err := json.Unmarshal(body, &p); err != nil {
		return contentsource.Document{}, fmt.Errorf("confluence: parse fetch response: %w", err)
	}
	return contentsource.Document{
		Source:      contentsource.SourceConfluence,
		DocID:       content.Truncate(docID, content.MaxRefLen),
		Title:       content.Truncate(p.Title, content.MaxTitleLen),
		Body:        content.Truncate(p.Body.Storage.Value, content.MaxBodyBytes),
		ContentType: "text/html",
		SpaceRef:    "space:" + p.Space.Key,
		ModifiedAt:  parseTime(p.Version.When),
	}, nil
}

// safeNextURL resolves and validates a Confluence _links.next URL, enforcing
// same-origin and HTTPS against s.live.baseURL.
func (s *Source) safeNextURL(next string) (string, error) {
	next = strings.TrimSpace(next)
	if next == "" {
		return "", nil
	}
	validated, err := content.ValidateSameOriginURL(s.live.baseURL, next)
	if err != nil {
		return "", fmt.Errorf("confluence: unsafe _links.next URL: %w", err)
	}
	return validated, nil
}

// FetchACL fetches the space-level permissions for the page identified by
// docID. It makes two API calls: first to GET the page (to resolve its spaceId),
// then to GET the space permissions.
//
// Confluence has no native sensitivity labels on pages; ExternalLabels and
// Classification are always empty in the returned ACLResult.
func (s *Source) FetchACL(ctx context.Context, docID string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, errors.New("confluence: FetchACL requires live mode")
	}
	if strings.TrimSpace(docID) == "" {
		return contentsource.ACLResult{}, errors.New("confluence: docID is required")
	}

	// Step 1: fetch the page to resolve its spaceId.
	pageURL := fmt.Sprintf("%s/wiki/api/v2/pages/%s", s.live.baseURL, url.PathEscape(docID))
	pageReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: build page request: %w", err)
	}
	if s.live.token != "" {
		pageReq.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	pageReq.Header.Set("Accept", "application/json")

	pageResp, err := s.live.http.Do(pageReq)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: page request: %w", err)
	}
	defer func() { _ = pageResp.Body.Close() }()

	if pageResp.StatusCode != http.StatusOK {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: page returned HTTP %d", pageResp.StatusCode)
	}

	pageBody, err := io.ReadAll(io.LimitReader(pageResp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: read page body: %w", err)
	}

	var p confluenceV2Page
	if err := json.Unmarshal(pageBody, &p); err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: parse page response: %w", err)
	}
	spaceID := strings.TrimSpace(p.SpaceID)
	if spaceID == "" {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: page %s has no spaceId", docID)
	}

	// Step 2: fetch space-level permissions using the resolved spaceId.
	permsURL := fmt.Sprintf("%s/wiki/api/v2/spaces/%s/permissions", s.live.baseURL, url.PathEscape(spaceID))
	permsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, permsURL, nil)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: build permissions request: %w", err)
	}
	if s.live.token != "" {
		permsReq.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	permsReq.Header.Set("Accept", "application/json")

	permsResp, err := s.live.http.Do(permsReq)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: permissions request: %w", err)
	}
	defer func() { _ = permsResp.Body.Close() }()

	if permsResp.StatusCode != http.StatusOK {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: permissions returned HTTP %d", permsResp.StatusCode)
	}

	permsBody, err := io.ReadAll(io.LimitReader(permsResp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: read permissions body: %w", err)
	}

	var permsResult confluenceV2PermissionsResponse
	if err := json.Unmarshal(permsBody, &permsResult); err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: parse permissions response: %w", err)
	}

	acl := make([]string, 0, len(permsResult.Results))
	for _, perm := range permsResult.Results {
		// Only include group principals with read permission for space-level ACL.
		if strings.ToLower(perm.Principal.Type) != "group" {
			continue
		}
		if strings.ToLower(perm.Operation.Key) != "read" {
			continue
		}
		if name := strings.TrimSpace(perm.Principal.Name); name != "" {
			acl = append(acl, "group:"+name)
		} else if id := strings.TrimSpace(perm.Principal.ID); id != "" {
			acl = append(acl, "group:"+id)
		}
	}

	// Confluence does not expose native sensitivity labels on pages.
	// ExternalLabels and Classification are always empty.
	return contentsource.ACLResult{
		ACL: content.CleanACL(acl),
	}, nil
}
