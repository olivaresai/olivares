// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sapodata

import (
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

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const (
	sapListCursorPrefix  = "saplist:"
	sapDeltaCursorPrefix = "sapdelta:"
	sapResumePrefix      = "sapresume:"
)

var validODataIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)

func validateEntitySet(name string) error {
	if !validODataIdentRe.MatchString(name) {
		return fmt.Errorf("sapodata: invalid entity_set %q", name)
	}
	return nil
}

// liveClient holds the runtime state for SAP OData v4 API access.
type liveClient struct {
	http        *http.Client
	baseURL     string
	servicePath string
	session     *signin.Session
	entitySets  []string
}

// newLiveClient constructs a liveClient from resolved configuration.
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	baseURLRaw := strings.TrimSpace(cfg.Get("base_url"))
	if baseURLRaw == "" {
		return nil, errors.New("sapodata: base_url is required for live mode")
	}
	baseURL, err := content.ValidateBaseURL(baseURLRaw)
	if err != nil {
		return nil, fmt.Errorf("sapodata: invalid base_url: %w", err)
	}
	servicePath := strings.TrimSpace(cfg.Get("service_path"))
	if servicePath == "" {
		return nil, errors.New("sapodata: service_path is required for live mode")
	}
	authScheme := strings.TrimSpace(cfg.Get("auth_scheme"))
	if authScheme == "" {
		authScheme = schemeBasic
	}
	tokenURLRaw := strings.TrimSpace(cfg.Get("token_url"))
	if authScheme == schemeBTP && tokenURLRaw == "" {
		return nil, errors.New("sapodata: token_url is required for oauth2_btp auth scheme")
	}
	var tokenURL string
	if tokenURLRaw != "" {
		validated, verr := content.ValidateBaseURL(tokenURLRaw)
		if verr != nil {
			return nil, fmt.Errorf("sapodata: invalid token_url: %w", verr)
		}
		tokenURL = validated
	}
	session, err := newSession(authScheme, tokenURL, strings.TrimSpace(cfg.Get("client_id")), strings.TrimSpace(cfg.Get("credential_ref")))
	if err != nil {
		return nil, fmt.Errorf("sapodata: %w", err)
	}

	var entitySets []string
	if raw := strings.TrimSpace(cfg.Get("entity_sets")); raw != "" {
		for _, es := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(es); s != "" {
				if err := validateEntitySet(s); err != nil {
					return nil, err
				}
				entitySets = append(entitySets, s)
			}
		}
	}

	return &liveClient{
		http:        content.NewLiveHTTPClient(0),
		baseURL:     baseURL,
		servicePath: strings.TrimRight(servicePath, "/"),
		session:     session,
		entitySets:  entitySets,
	}, nil
}

// validateDeltaLink checks that a delta or pagination link URL targets the
// same origin as the configured baseURL and enforces HTTPS, preventing SSRF
// and credential exfiltration via a crafted sinceToken or cursor.
func (lc *liveClient) validateDeltaLink(link string) (string, error) {
	validated, err := content.ValidateSameOriginURL(lc.baseURL, link)
	if err != nil {
		return "", fmt.Errorf("sapodata: delta link %w", err)
	}
	return validated, nil
}

func (lc *liveClient) allEntitySets() []string {
	if len(lc.entitySets) > 0 {
		return lc.entitySets
	}
	return []string{"EntitySet"}
}

// --- OData v4 delta response shape ---------------------------------------------

type odataDeltaResponse struct {
	Value     []odataEntity `json:"value"`
	NextLink  string        `json:"@odata.nextLink"`
	DeltaLink string        `json:"@odata.deltaLink"`
}

type sapListCursor struct {
	SetIdx  int    `json:"i"`
	NextURL string `json:"u,omitempty"`
}

type sapDeltaCursor struct {
	SetIdx    int               `json:"i"`
	NextURL   string            `json:"u,omitempty"`
	PrevLinks map[string]string `json:"p,omitempty"`
	NewLinks  map[string]string `json:"n,omitempty"`
}

type sapResumeToken struct {
	Links map[string]string `json:"links"`
}

func encodeSAPListCursor(c sapListCursor) string {
	b, _ := json.Marshal(c)
	return sapListCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeSAPListCursor(raw string, numSets int, lc *liveClient) (sapListCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sapListCursorPrefix))
	if err != nil {
		return sapListCursor{}, fmt.Errorf("sapodata: decode list cursor: %w", err)
	}
	var c sapListCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sapListCursor{}, fmt.Errorf("sapodata: parse list cursor: %w", err)
	}
	if c.SetIdx < 0 || c.SetIdx >= numSets {
		return sapListCursor{}, errors.New("sapodata: list cursor entity set index out of range")
	}
	if c.NextURL != "" {
		validated, err := lc.validateDeltaLink(c.NextURL)
		if err != nil {
			return sapListCursor{}, err
		}
		c.NextURL = validated
	}
	return c, nil
}

func encodeSAPDeltaCursor(c sapDeltaCursor) string {
	b, _ := json.Marshal(c)
	return sapDeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeSAPDeltaCursor(raw string, numSets int, lc *liveClient) (sapDeltaCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sapDeltaCursorPrefix))
	if err != nil {
		return sapDeltaCursor{}, fmt.Errorf("sapodata: decode delta cursor: %w", err)
	}
	var c sapDeltaCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sapDeltaCursor{}, fmt.Errorf("sapodata: parse delta cursor: %w", err)
	}
	if c.SetIdx < 0 || c.SetIdx >= numSets {
		return sapDeltaCursor{}, errors.New("sapodata: delta cursor entity set index out of range")
	}
	if c.NextURL != "" {
		validated, err := lc.validateDeltaLink(c.NextURL)
		if err != nil {
			return sapDeltaCursor{}, err
		}
		c.NextURL = validated
	}
	return c, nil
}

func encodeSAPResumeToken(links map[string]string) string {
	b, _ := json.Marshal(sapResumeToken{Links: links})
	return sapResumePrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeSAPResumeToken(raw string) (map[string]string, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sapResumePrefix))
	if err != nil {
		return nil, fmt.Errorf("sapodata: decode resume token: %w", err)
	}
	var rt sapResumeToken
	if err := json.Unmarshal(b, &rt); err != nil {
		return nil, fmt.Errorf("sapodata: parse resume token: %w", err)
	}
	if rt.Links == nil {
		rt.Links = map[string]string{}
	}
	return rt.Links, nil
}

// DeltaList calls the SAP OData v4 endpoint with delta-token change tracking
// across every configured entity set and returns a page of entity changes.
// When only one entity set is configured, sinceToken is the OData delta/next
// link URL directly (validated to match baseURL's origin). When multiple
// entity sets are configured, NextToken walks every page of every entity set
// and ResumeToken carries the per-entity-set delta links once the final entity
// set finishes.
//
// HTTP 410 Gone means the delta token has expired; the returned page carries
// Expired=true so the caller can trigger a full re-sync.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}

	entitySets := s.live.allEntitySets()
	multiSet := len(entitySets) > 1

	var (
		setIdx    int
		reqURL    string
		prevLinks map[string]string
		newLinks  map[string]string
	)
	trimmed := strings.TrimSpace(sinceToken)
	switch {
	case trimmed == "":
		prevLinks = map[string]string{}
		newLinks = map[string]string{}
	case multiSet && strings.HasPrefix(trimmed, sapDeltaCursorPrefix):
		cur, err := decodeSAPDeltaCursor(trimmed, len(entitySets), s.live)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		setIdx = cur.SetIdx
		reqURL = cur.NextURL
		prevLinks = cur.PrevLinks
		if prevLinks == nil {
			prevLinks = map[string]string{}
		}
		newLinks = cur.NewLinks
		if newLinks == nil {
			newLinks = map[string]string{}
		}
	case multiSet && strings.HasPrefix(trimmed, sapResumePrefix):
		links, err := decodeSAPResumeToken(trimmed)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		prevLinks = links
		newLinks = map[string]string{}
	default:
		// Validate any raw delta/next link URL against baseURL before issuing
		// a request (prevents SSRF and credential exfiltration).
		validated, err := s.live.validateDeltaLink(trimmed)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		reqURL = validated
		prevLinks = map[string]string{}
		newLinks = map[string]string{}
	}

	entitySet := entitySets[setIdx]
	if reqURL == "" {
		if saved := strings.TrimSpace(prevLinks[entitySet]); saved != "" {
			validated, err := s.live.validateDeltaLink(saved)
			if err != nil {
				return contentsource.DeltaPage{}, err
			}
			reqURL = validated
		} else {
			reqURL = fmt.Sprintf(
				"%s%s/%s?$deltatoken=!",
				s.live.baseURL, s.live.servicePath, url.PathEscape(entitySet),
			)
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: build delta request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: delta request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	// HTTP 410 Gone means the delta token has expired.
	if resp.StatusCode == http.StatusGone {
		return contentsource.DeltaPage{Expired: true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: delta returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: read delta body: %w", err)
	}

	var dr odataDeltaResponse
	if err := json.Unmarshal(body, &dr); err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sapodata: parse delta response: %w", err)
	}

	nextLink := strings.TrimSpace(dr.NextLink)
	if nextLink != "" {
		validatedNext, err := s.live.validateDeltaLink(nextLink)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		nextLink = validatedNext
	}

	page := contentsource.DeltaPage{}
	for _, e := range dr.Value {
		if strings.TrimSpace(e.ID) == "" {
			continue
		}
		entry := contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(e.ID, content.MaxRefLen),
				Title:       content.Truncate(e.Name, content.MaxTitleLen),
				ContentType: "text/plain",
				ModifiedAt:  parseTime(e.ModifiedAt),
			},
		}
		// An entity with an empty Name and empty Description in a delta response
		// is treated as a deletion marker.
		if strings.TrimSpace(e.Name) == "" && strings.TrimSpace(e.Description) == "" {
			entry.ChangeKind = contentsource.ChangeDeleted
		} else {
			entry.ChangeKind = contentsource.ChangeContent
		}
		page.Changes = append(page.Changes, entry)
	}

	if !multiSet {
		page.NextToken = nextLink
		page.ResumeToken = strings.TrimSpace(dr.DeltaLink)
		return page, nil
	}

	if nextLink != "" {
		page.NextToken = encodeSAPDeltaCursor(sapDeltaCursor{
			SetIdx:    setIdx,
			NextURL:   nextLink,
			PrevLinks: prevLinks,
			NewLinks:  newLinks,
		})
		return page, nil
	}

	if dl := strings.TrimSpace(dr.DeltaLink); dl != "" {
		newLinks[entitySet] = dl
	}
	if setIdx+1 < len(entitySets) {
		page.NextToken = encodeSAPDeltaCursor(sapDeltaCursor{
			SetIdx:    setIdx + 1,
			PrevLinks: prevLinks,
			NewLinks:  newLinks,
		})
		return page, nil
	}
	if len(newLinks) > 0 {
		page.ResumeToken = encodeSAPResumeToken(newLinks)
	}
	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("sapodata: List requires live mode")
	}

	entitySets := s.live.allEntitySets()
	var (
		setIdx int
		reqURL string
	)
	trimmed := strings.TrimSpace(cursor)
	switch {
	case trimmed == "":
		setIdx = 0
	case strings.HasPrefix(trimmed, sapListCursorPrefix):
		cur, err := decodeSAPListCursor(trimmed, len(entitySets), s.live)
		if err != nil {
			return nil, "", err
		}
		setIdx = cur.SetIdx
		reqURL = cur.NextURL
	default:
		validated, err := s.live.validateDeltaLink(trimmed)
		if err != nil {
			return nil, "", err
		}
		reqURL = validated
	}

	if reqURL == "" {
		reqURL = fmt.Sprintf(
			"%s%s/%s?$top=100",
			s.live.baseURL, s.live.servicePath, url.PathEscape(entitySets[setIdx]),
		)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("sapodata: build list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
	if err != nil {
		return nil, "", fmt.Errorf("sapodata: list request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("sapodata: list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return nil, "", fmt.Errorf("sapodata: read list body: %w", err)
	}
	var lr odataDeltaResponse
	if err := json.Unmarshal(body, &lr); err != nil {
		return nil, "", fmt.Errorf("sapodata: parse list response: %w", err)
	}
	refs := make([]contentsource.DocRef, 0, len(lr.Value))
	for _, e := range lr.Value {
		if strings.TrimSpace(e.ID) == "" {
			continue
		}
		if strings.TrimSpace(e.Name) == "" && strings.TrimSpace(e.Description) == "" {
			continue
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(e.ID, content.MaxRefLen),
			Title:       content.Truncate(e.Name, content.MaxTitleLen),
			ContentType: "application/json",
			ModifiedAt:  parseTime(e.ModifiedAt),
		})
	}

	var nextCursor string
	nextLink := strings.TrimSpace(lr.NextLink)
	switch {
	case nextLink != "":
		validatedNext, err := s.live.validateDeltaLink(nextLink)
		if err != nil {
			return nil, "", err
		}
		if len(entitySets) == 1 {
			nextCursor = validatedNext
		} else {
			nextCursor = encodeSAPListCursor(sapListCursor{SetIdx: setIdx, NextURL: validatedNext})
		}
	case setIdx+1 < len(entitySets):
		nextCursor = encodeSAPListCursor(sapListCursor{SetIdx: setIdx + 1})
	}
	return refs, nextCursor, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("sapodata: Fetch requires live mode")
	}

	entityPath, err := s.live.entityPath(docID)
	if err != nil {
		return contentsource.Document{}, err
	}
	reqURL := fmt.Sprintf("%s%s/%s", s.live.baseURL, s.live.servicePath, entityPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("sapodata: build fetch request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("sapodata: fetch request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return contentsource.Document{}, httpx.Answered(resp.StatusCode, fmt.Errorf("sapodata: fetch returned HTTP %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("sapodata: read fetch body: %w", err)
	}
	var e odataEntity
	if err := json.Unmarshal(body, &e); err != nil {
		return contentsource.Document{}, fmt.Errorf("sapodata: parse fetch response: %w", err)
	}
	if strings.TrimSpace(e.ID) == "" {
		e.ID = docID
	}
	var acl []string
	if g := strings.TrimSpace(e.AuthGroup); g != "" {
		acl = append(acl, "role:"+g)
	}
	return contentsource.Document{
		Source:      contentsource.SourceSAPOData,
		DocID:       content.Truncate(docID, content.MaxRefLen),
		Title:       content.Truncate(e.Name, content.MaxTitleLen),
		Body:        string(body),
		ContentType: "application/json",
		ACL:         content.CleanACL(acl),
		SpaceRef:    "entity_set:" + extractEntitySet(e.ID),
		ModifiedAt:  parseTime(e.ModifiedAt),
		Attributes:  e.Attributes,
	}, nil
}

func (lc *liveClient) entitySet() string {
	if len(lc.entitySets) > 0 {
		return lc.entitySets[0]
	}
	return "EntitySet"
}

// entityPath safely constructs an OData v4 single-entity path segment of the
// form EntitySet('escapedKey'). Both bare keys ("MAT001") and qualified OData
// IDs ("Materials('MAT001')") are supported, with strict entity-set identifier
// validation and URL/quote escaping to block path traversal.
func (lc *liveClient) entityPath(docID string) (string, error) {
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return "", errors.New("sapodata: docID is required")
	}
	if open := strings.IndexByte(docID, '('); open > 0 && strings.HasSuffix(docID, ")") {
		es := docID[:open]
		if err := validateEntitySet(es); err != nil {
			return "", fmt.Errorf("sapodata: invalid docID entity set: %w", err)
		}
		rawKey := docID[open+1 : len(docID)-1]
		if strings.HasPrefix(rawKey, "'") && strings.HasSuffix(rawKey, "'") && len(rawKey) >= 2 {
			rawKey = strings.ReplaceAll(rawKey[1:len(rawKey)-1], "''", "'")
		}
		escapedKey := url.PathEscape(strings.ReplaceAll(rawKey, "'", "''"))
		return fmt.Sprintf("%s('%s')", url.PathEscape(es), escapedKey), nil
	}
	escapedKey := url.PathEscape(strings.ReplaceAll(docID, "'", "''"))
	return fmt.Sprintf("%s('%s')", url.PathEscape(lc.entitySet()), escapedKey), nil
}

// FetchACL queries the SAP OData v4 endpoint for a single entity's
// AuthorizationGroup and returns the corresponding ACL: none when the entity has no such
// property or no value in it.
func (s *Source) FetchACL(ctx context.Context, docID string) (_ contentsource.ACLResult, err error) {
	defer contentsource.OnlyReaders(&err)
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("sapodata: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}

	entityPath, err := s.live.entityPath(docID)
	if err != nil {
		return contentsource.ACLResult{}, err
	}
	reqURL := fmt.Sprintf(
		"%s%s/%s?$select=AuthorizationGroup",
		s.live.baseURL, s.live.servicePath, entityPath,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("sapodata: build acl request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("sapodata: acl request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusNotFound, http.StatusNotImplemented:
		// The entity set may have no such property, or the service no $select. The whole entity
		// tells, as it does to Fetch. It is not asked for first: a service may leave a property
		// out of it that it gives by name.
		doc, err := s.fetchLive(ctx, docID)
		return contentsource.ACLResult{ACL: doc.ACL}, err
	default:
		return contentsource.ACLResult{}, httpx.Answered(resp.StatusCode, fmt.Errorf("sapodata: acl returned HTTP %d", resp.StatusCode))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
	if err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("sapodata: read acl body: %w", err)
	}

	var e odataEntity
	if err := json.Unmarshal(body, &e); err != nil {
		return contentsource.ACLResult{}, fmt.Errorf("sapodata: parse acl response: %w", err)
	}

	var acl []string
	if g := strings.TrimSpace(e.AuthGroup); g != "" {
		acl = append(acl, "role:"+g)
	}

	return contentsource.ACLResult{
		ACL: content.CleanACL(acl),
	}, nil
}
