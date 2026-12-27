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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const cfDeltaCursorPrefix = "cfdelta:"

// liveClient holds the runtime state for Confluence Cloud REST API v2 access.
type liveClient struct {
	http     *http.Client
	session  *signin.Session
	spaceKey string
	baseURL  string

	mu      sync.Mutex
	spaceID string // the id of spaceKey, once asked
	seen    recent
}

// newLiveClient constructs a liveClient from resolved configuration.
// The credential_ref setting is expected to hold the already-resolved token (the
// composition root resolves the secret reference before Open): with email, an API token of
// that account; without it, an OAuth access token.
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
	scheme, credential := "Bearer", strings.TrimSpace(cfg.Get("credential_ref"))
	if email := strings.TrimSpace(cfg.Get("email")); email != "" {
		if credential == "" || keyguard.IsPrivateKey(credential) {
			return nil, signin.Errorf("Confluence needs the API token of %s in credential_ref", email)
		}
		scheme, credential = "Basic", base64.StdEncoding.EncodeToString([]byte(email+":"+credential))
	}
	session, err := signin.Stored("Confluence", scheme, credential)
	if err != nil {
		return nil, err
	}
	return &liveClient{
		http:     content.NewLiveHTTPClient(0),
		session:  session,
		spaceKey: spaceKey,
		baseURL:  strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/wiki"), // as the browser shows it
	}, nil
}

// statusError is an answer that is not 200, 401 or 403.
type statusError struct {
	what   string
	status int
}

func (e statusError) Error() string {
	return fmt.Sprintf("confluence: %s returned HTTP %d", e.what, e.status)
}

// UpstreamStatus is the HTTP status of the answer (contentsource.Refused).
func (e statusError) UpstreamStatus() int { return e.status }

// refused reports that the API refused this one request: it has no such list, or keeps it from
// this credential. An answer that the credential itself is not good (401) tells nothing of the
// list, and neither does a failure that may pass.
func refused(err error) bool {
	status := 0
	var answered statusError
	var public *contentsource.PublicError
	switch {
	case errors.As(err, &answered):
		status = answered.status
	case errors.As(err, &public):
		status = public.Status
	}
	return status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusNotFound
}

// getJSON reads one answer of the API into out. what names the call in an error.
func (lc *liveClient) getJSON(ctx context.Context, what, reqURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return fmt.Errorf("confluence: build %s request: %w", what, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := lc.session.Do(lc.http, req)
	if err != nil {
		return fmt.Errorf("confluence: %s request: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return statusError{what, resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return fmt.Errorf("confluence: read %s body: %w", what, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("confluence: parse %s response: %w", what, err)
	}
	return nil
}

// space returns the id of the configured space: the API lists pages by the id, and people
// know the key. A key that is no space's and is a number is taken as the id itself.
func (lc *liveClient) space(ctx context.Context) (string, error) {
	lc.mu.Lock()
	id := lc.spaceID
	lc.mu.Unlock()
	if id != "" {
		return id, nil
	}
	var found struct {
		Results []struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"results"`
	}
	if err := lc.getJSON(ctx, "space", lc.baseURL+"/wiki/api/v2/spaces?keys="+url.QueryEscape(lc.spaceKey), &found); err != nil {
		return "", err
	}
	for _, sp := range found.Results {
		if strings.EqualFold(sp.Key, lc.spaceKey) {
			id = strings.TrimSpace(sp.ID)
		}
	}
	if id == "" {
		if _, err := strconv.ParseUint(lc.spaceKey, 10, 64); err != nil {
			return "", signin.Errorf("Confluence has no space with the key %q that this credential can see", lc.spaceKey)
		}
		id = lc.spaceKey
	}
	lc.mu.Lock()
	lc.spaceID = id
	lc.mu.Unlock()
	return id, nil
}

// pagesURL is the first page of the space's list, oldest change first.
func (lc *liveClient) pagesURL(ctx context.Context) (string, error) {
	id, err := lc.space(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/wiki/api/v2/spaces/%s/pages?sort=modified-date&limit=100", lc.baseURL, url.PathEscape(id)), nil
}

// --- Confluence Cloud v2 API response shapes ---------------------------------

type confluenceV2PagesResponse struct {
	Results []confluenceV2Page `json:"results"`
	Links   struct {
		Next string `json:"next"`
	} `json:"_links"`
}

type confluenceV2Page struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	SpaceID    string `json:"spaceId"`
	ParentID   string `json:"parentId"`
	ParentType string `json:"parentType"`
	Version    struct {
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
	Body struct {
		Storage struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
}

type confluenceV2PermissionsResponse struct {
	Results []confluenceV2Permission `json:"results"`
	Links   struct {
		Next string `json:"next"`
	} `json:"_links"`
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

// OmitsDeletes says that DeltaList never names a deleted document (contentsource.DeletionBlind).
func (s *Source) OmitsDeletes() bool { return true }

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
		return contentsource.DeltaPage{}, fmt.Errorf("confluence: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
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
		var err error
		if reqURL, err = s.live.pagesURL(ctx); err != nil {
			return contentsource.DeltaPage{}, err
		}
	}
	var pr confluenceV2PagesResponse
	if err := s.live.getJSON(ctx, "delta", reqURL, &pr); err != nil {
		return contentsource.DeltaPage{}, err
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
		var err error
		if reqURL, err = s.live.pagesURL(ctx); err != nil {
			return nil, "", err
		}
	}
	var pr confluenceV2PagesResponse
	if err := s.live.getJSON(ctx, "list", reqURL, &pr); err != nil {
		return nil, "", err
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
	var p confluenceV2Page
	reqURL := fmt.Sprintf("%s/wiki/api/v2/pages/%s?body-format=storage", s.live.baseURL, url.PathEscape(docID))
	if err := s.live.getJSON(ctx, "fetch", reqURL, &p); err != nil {
		return contentsource.Document{}, err
	}
	return contentsource.Document{
		Source:      contentsource.SourceConfluence,
		DocID:       content.Truncate(docID, content.MaxRefLen),
		Title:       content.Truncate(p.Title, content.MaxTitleLen),
		Body:        content.Truncate(p.Body.Storage.Value, content.MaxBodyBytes),
		ContentType: "text/html",
		SpaceRef:    "space:" + s.live.spaceKey,
		ModifiedAt:  parseTime(p.Version.CreatedAt),
	}, nil
}

// safeNextURL resolves and validates a Confluence _links.next URL, enforcing
// same-origin and HTTPS against s.live.baseURL. A link that is a path starts at /wiki also
// when the API is reached through https://api.atlassian.com/ex/confluence/<cloud id>.
func (s *Source) safeNextURL(next string) (string, error) {
	next = strings.TrimSpace(next)
	if next == "" {
		return "", nil
	}
	if base, err := url.Parse(s.live.baseURL); err == nil && base.Path != "" && strings.HasPrefix(next, "/wiki/") {
		next = base.EscapedPath() + next
	}
	validated, err := content.ValidateSameOriginURL(s.live.baseURL, next)
	if err != nil {
		return "", fmt.Errorf("confluence: unsafe _links.next URL: %w", err)
	}
	return validated, nil
}
