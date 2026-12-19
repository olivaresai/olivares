// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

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
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

// defaultSObjectTypes is the default set of SObject types to sync when none
// are configured.
const defaultSObjectTypes = "Account,Case,Knowledge__kav,ContentDocument"

const (
	salesforceAPIVersion = "v59.0"
	sfListCursorPrefix   = "sflist:"
	sfDeltaCursorPrefix  = "sfdelta:"
)

// validSObjectTypeRe strictly matches valid Salesforce SObject API names
// (e.g. Account, Knowledge__kav, CustomObj__c) so SOQL FROM clauses cannot
// be injected.
var validSObjectTypeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,127}$`)

func validateSObjectType(sobjectType string) error {
	if !validSObjectTypeRe.MatchString(sobjectType) {
		return fmt.Errorf("salesforce: invalid sobject_type %q", sobjectType)
	}
	return nil
}

// liveClient holds the runtime state for Salesforce REST API access.
type liveClient struct {
	http         *http.Client
	baseURL      string
	token        string
	clientID     string
	username     string
	loginURL     string
	sobjectTypes []string
}

// newLiveClient constructs a liveClient from resolved configuration.
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	baseURLRaw := strings.TrimSpace(cfg.Get("base_url"))
	if baseURLRaw == "" {
		return nil, errors.New("salesforce: base_url is required for live mode")
	}
	baseURL, err := content.ValidateBaseURL(baseURLRaw)
	if err != nil {
		return nil, fmt.Errorf("salesforce: invalid base_url: %w", err)
	}
	sobjectTypesRaw := strings.TrimSpace(cfg.Get("sobject_types"))
	if sobjectTypesRaw == "" {
		sobjectTypesRaw = defaultSObjectTypes
	}
	var sobjectTypes []string
	for _, t := range strings.Split(sobjectTypesRaw, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if err := validateSObjectType(t); err != nil {
			return nil, err
		}
		sobjectTypes = append(sobjectTypes, t)
	}
	if len(sobjectTypes) == 0 {
		return nil, errors.New("salesforce: at least one sobject_type is required for live mode")
	}
	loginURLRaw := strings.TrimSpace(cfg.Get("login_url"))
	if loginURLRaw == "" {
		loginURLRaw = "https://login.salesforce.com"
	}
	loginURL, err := content.ValidateBaseURL(loginURLRaw)
	if err != nil {
		return nil, fmt.Errorf("salesforce: invalid login_url: %w", err)
	}
	return &liveClient{
		http:         content.NewLiveHTTPClient(0),
		baseURL:      baseURL,
		token:        strings.TrimSpace(cfg.Get("credential_ref")),
		clientID:     strings.TrimSpace(cfg.Get("client_id")),
		username:     strings.TrimSpace(cfg.Get("username")),
		loginURL:     loginURL,
		sobjectTypes: sobjectTypes,
	}, nil
}

type sfListCursor struct {
	ObjectIdx int    `json:"i"`
	NextURL   string `json:"u,omitempty"`
}

type sfDeltaCursor struct {
	ObjectIdx int    `json:"i"`
	NextURL   string `json:"u,omitempty"`
	Since     string `json:"s,omitempty"`
	HighWater string `json:"hw,omitempty"`
}

func encodeListCursor(c sfListCursor) string {
	b, _ := json.Marshal(c)
	return sfListCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeListCursor(raw string, numObjects int, baseURL string) (sfListCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sfListCursorPrefix))
	if err != nil {
		return sfListCursor{}, fmt.Errorf("salesforce: decode list cursor: %w", err)
	}
	var c sfListCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sfListCursor{}, fmt.Errorf("salesforce: parse list cursor: %w", err)
	}
	if c.ObjectIdx < 0 || c.ObjectIdx >= numObjects {
		return sfListCursor{}, errors.New("salesforce: list cursor object index out of range")
	}
	if c.NextURL != "" {
		validated, err := content.ValidateSameOriginURL(baseURL, c.NextURL)
		if err != nil {
			return sfListCursor{}, fmt.Errorf("salesforce: invalid cursor URL: %w", err)
		}
		c.NextURL = validated
	}
	return c, nil
}

func encodeDeltaCursor(c sfDeltaCursor) string {
	b, _ := json.Marshal(c)
	return sfDeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeDeltaCursor(raw string, numObjects int, baseURL string) (sfDeltaCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sfDeltaCursorPrefix))
	if err != nil {
		return sfDeltaCursor{}, fmt.Errorf("salesforce: decode delta cursor: %w", err)
	}
	var c sfDeltaCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return sfDeltaCursor{}, fmt.Errorf("salesforce: parse delta cursor: %w", err)
	}
	if c.ObjectIdx < 0 || c.ObjectIdx >= numObjects {
		return sfDeltaCursor{}, errors.New("salesforce: delta cursor object index out of range")
	}
	if c.NextURL != "" {
		validated, err := content.ValidateSameOriginURL(baseURL, c.NextURL)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("salesforce: invalid delta next URL: %w", err)
		}
		c.NextURL = validated
	}
	if c.Since != "" {
		_, canonical, err := content.ValidateRFC3339(c.Since)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("salesforce: invalid delta cursor since: %w", err)
		}
		c.Since = canonical
	}
	if c.HighWater != "" {
		_, canonical, err := content.ValidateRFC3339(c.HighWater)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("salesforce: invalid delta cursor high-water: %w", err)
		}
		c.HighWater = canonical
	}
	return c, nil
}

// DeltaList queries each configured SObject type page by page for records
// modified since sinceToken (an RFC3339 high-water SystemModstamp, or an
// intra-pass NextToken returned by an earlier DeltaList call). If sinceToken is
// empty, all records are returned (full sync). NextToken drains intra-pass
// pagination across pages and SObject types; ResumeToken is set only on the
// final page of the pass. Expired is always false (timestamps never expire in
// Salesforce).
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, errors.New("salesforce: DeltaList requires live mode")
	}
	if len(s.live.sobjectTypes) == 0 {
		return contentsource.DeltaPage{}, nil
	}

	var (
		objIdx           int
		nextURL          string
		canonicalSince   string
		latestModifiedAt time.Time
	)
	trimmed := strings.TrimSpace(sinceToken)
	switch {
	case trimmed == "":
	case strings.HasPrefix(trimmed, sfDeltaCursorPrefix):
		cur, err := decodeDeltaCursor(trimmed, len(s.live.sobjectTypes), s.live.baseURL)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		objIdx = cur.ObjectIdx
		nextURL = cur.NextURL
		canonicalSince = cur.Since
		if cur.HighWater != "" {
			latestModifiedAt = parseTime(cur.HighWater)
		}
	default:
		_, canonical, err := content.ValidateRFC3339(trimmed)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("salesforce: invalid sinceToken: %w", err)
		}
		canonicalSince = canonical
	}

	sobjectType := s.live.sobjectTypes[objIdx]
	reqURL := nextURL
	if reqURL == "" {
		soql, err := buildSOQL(sobjectType, canonicalSince)
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		reqURL = fmt.Sprintf("%s/services/data/%s/query?q=%s", s.live.baseURL, salesforceAPIVersion, url.QueryEscape(soql))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: build delta request: %w", err)
	}
	if s.live.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: delta request for %s: %w", sobjectType, err)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	_ = resp.Body.Close()
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: read delta body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: delta returned HTTP %d for %s", resp.StatusCode, sobjectType)
	}

	var qr sfQueryResult
	if err := json.Unmarshal(body, &qr); err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: parse delta response: %w", err)
	}

	page := contentsource.DeltaPage{}
	for _, r := range qr.Records {
		if strings.TrimSpace(r.ID) == "" {
			continue
		}
		modifiedAt := parseTime(r.SystemModstamp)
		if modifiedAt.After(latestModifiedAt) {
			latestModifiedAt = modifiedAt
		}
		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(r.ID, content.MaxRefLen),
				Title:       content.Truncate(r.Name, content.MaxTitleLen),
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

	nextRec := strings.TrimSpace(qr.NextRecordsURL)
	switch {
	case nextRec != "":
		validatedNext, err := content.ValidateSameOriginURL(s.live.baseURL, nextRec)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("salesforce: unsafe nextRecordsUrl: %w", err)
		}
		page.NextToken = encodeDeltaCursor(sfDeltaCursor{
			ObjectIdx: objIdx,
			NextURL:   validatedNext,
			Since:     canonicalSince,
			HighWater: hw,
		})
	case objIdx+1 < len(s.live.sobjectTypes):
		page.NextToken = encodeDeltaCursor(sfDeltaCursor{
			ObjectIdx: objIdx + 1,
			Since:     canonicalSince,
			HighWater: hw,
		})
	default:
		page.ResumeToken = hw
	}

	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("salesforce: List requires live mode")
	}
	if len(s.live.sobjectTypes) == 0 {
		return nil, "", nil
	}

	var (
		objIdx int
		reqURL string
	)
	trimmed := strings.TrimSpace(cursor)
	switch {
	case trimmed == "":
		objIdx = 0
	case strings.HasPrefix(trimmed, sfListCursorPrefix):
		cur, err := decodeListCursor(trimmed, len(s.live.sobjectTypes), s.live.baseURL)
		if err != nil {
			return nil, "", err
		}
		objIdx = cur.ObjectIdx
		reqURL = cur.NextURL
	default:
		// Accept a direct same-origin/relative nextRecordsUrl cursor only after
		// strict origin + HTTPS validation.
		validated, err := content.ValidateSameOriginURL(s.live.baseURL, trimmed)
		if err != nil {
			return nil, "", fmt.Errorf("salesforce: invalid list cursor: %w", err)
		}
		reqURL = validated
	}

	if reqURL == "" {
		sobjectType := s.live.sobjectTypes[objIdx]
		if err := validateSObjectType(sobjectType); err != nil {
			return nil, "", err
		}
		soql := fmt.Sprintf("SELECT Id,Name,SystemModstamp FROM %s ORDER BY SystemModstamp ASC LIMIT 200", sobjectType)
		reqURL = fmt.Sprintf("%s/services/data/%s/query?q=%s", s.live.baseURL, salesforceAPIVersion, url.QueryEscape(soql))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("salesforce: build list request: %w", err)
	}
	if s.live.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.live.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("salesforce: list request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("salesforce: list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return nil, "", fmt.Errorf("salesforce: read list body: %w", err)
	}
	var qr sfQueryResult
	if err := json.Unmarshal(body, &qr); err != nil {
		return nil, "", fmt.Errorf("salesforce: parse list response: %w", err)
	}
	refs := make([]contentsource.DocRef, 0, len(qr.Records))
	for _, r := range qr.Records {
		if strings.TrimSpace(r.ID) == "" {
			continue
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(r.ID, content.MaxRefLen),
			Title:       content.Truncate(r.Name, content.MaxTitleLen),
			ContentType: "application/json",
			ModifiedAt:  parseTime(r.SystemModstamp),
		})
	}

	var nextCursor string
	nextRec := strings.TrimSpace(qr.NextRecordsURL)
	switch {
	case nextRec != "":
		validatedNext, err := content.ValidateSameOriginURL(s.live.baseURL, nextRec)
		if err != nil {
			return nil, "", fmt.Errorf("salesforce: unsafe nextRecordsUrl: %w", err)
		}
		nextCursor = encodeListCursor(sfListCursor{
			ObjectIdx: objIdx,
			NextURL:   validatedNext,
		})
	case objIdx+1 < len(s.live.sobjectTypes):
		nextCursor = encodeListCursor(sfListCursor{
			ObjectIdx: objIdx + 1,
		})
	}
	return refs, nextCursor, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("salesforce: Fetch requires live mode")
	}
	if !validSalesforceID(docID) {
		return contentsource.Document{}, fmt.Errorf("salesforce: invalid record ID %q", docID)
	}

	for _, sobjectType := range s.live.sobjectTypes {
		reqURL := fmt.Sprintf(
			"%s/services/data/%s/sobjects/%s/%s",
			s.live.baseURL, salesforceAPIVersion, url.PathEscape(sobjectType), url.PathEscape(docID),
		)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			return contentsource.Document{}, fmt.Errorf("salesforce: build fetch request: %w", err)
		}
		if s.live.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.live.token)
		}
		req.Header.Set("Accept", "application/json")

		resp, err := s.live.http.Do(req)
		if err != nil {
			return contentsource.Document{}, fmt.Errorf("salesforce: fetch request: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
		closeErr := resp.Body.Close()
		if readErr != nil {
			return contentsource.Document{}, fmt.Errorf("salesforce: read fetch body: %w", readErr)
		}
		if closeErr != nil {
			return contentsource.Document{}, fmt.Errorf("salesforce: close fetch body: %w", closeErr)
		}
		if resp.StatusCode == http.StatusNotFound {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return contentsource.Document{}, fmt.Errorf("salesforce: fetch returned HTTP %d", resp.StatusCode)
		}
		var r sfRecord
		if err := json.Unmarshal(body, &r); err != nil {
			return contentsource.Document{}, fmt.Errorf("salesforce: parse fetch response: %w", err)
		}
		if strings.TrimSpace(r.ID) == "" {
			r.ID = docID
		}
		if strings.TrimSpace(r.Attributes.Type) == "" {
			r.Attributes.Type = sobjectType
		}
		var acl []string
		if ownerID := strings.TrimSpace(r.OwnerID); ownerID != "" {
			acl = append(acl, "owner:"+ownerID)
		}
		if sharing := strings.TrimSpace(r.SharingModel); sharing != "" {
			acl = append(acl, "sharing:"+sharing)
		}
		return contentsource.Document{
			Source:      contentsource.SourceSalesforce,
			DocID:       content.Truncate(docID, content.MaxRefLen),
			Title:       content.Truncate(r.Name, content.MaxTitleLen),
			Body:        string(body),
			ContentType: "application/json",
			ACL:         content.CleanACL(acl),
			SpaceRef:    "sobject:" + r.Attributes.Type,
			ModifiedAt:  parseTime(r.SystemModstamp),
			Attributes:  map[string]string{"sobject_type": r.Attributes.Type},
		}, nil
	}
	return contentsource.Document{}, fmt.Errorf("salesforce: record %s not found in any configured SObject type", docID)
}

// buildSOQL constructs the SOQL query for incremental or full sync of a given
// SObject type after strictly validating both sobjectType and sinceToken.
func buildSOQL(sobjectType, sinceToken string) (string, error) {
	if err := validateSObjectType(sobjectType); err != nil {
		return "", err
	}
	q := fmt.Sprintf(
		"SELECT Id,Name,Description,SystemModstamp,OwnerId FROM %s",
		sobjectType,
	)
	if sinceToken != "" {
		_, canonical, err := content.ValidateRFC3339(sinceToken)
		if err != nil {
			return "", fmt.Errorf("salesforce: invalid sinceToken: %w", err)
		}
		q += fmt.Sprintf(" WHERE SystemModstamp > %s", canonical)
	}
	q += " ORDER BY SystemModstamp ASC LIMIT 200"
	return q, nil
}

// validSalesforceID reports whether s looks like a valid Salesforce record ID
// (15 or 18 alphanumeric characters). Rejecting anything else prevents SOQL
// injection when the ID is used in query parameters or URL paths.
func validSalesforceID(s string) bool {
	n := len(s)
	if n != 15 && n != 18 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// FetchACL queries Salesforce for the owner of the record identified by docID
// and returns an ACLResult with owner-based entries. It uses the sObject REST
// endpoint (not SOQL) to avoid injection risks.
func (s *Source) FetchACL(ctx context.Context, docID string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, errors.New("salesforce: FetchACL requires live mode")
	}
	if !validSalesforceID(docID) {
		return contentsource.ACLResult{}, fmt.Errorf("salesforce: invalid record ID %q", docID)
	}

	// Use the sObject row endpoint instead of SOQL to avoid injection.
	for _, sobjectType := range s.live.sobjectTypes {
		reqURL := fmt.Sprintf(
			"%s/services/data/%s/sobjects/%s/%s?fields=Id,OwnerId",
			s.live.baseURL, salesforceAPIVersion, url.PathEscape(sobjectType), url.PathEscape(docID),
		)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			return contentsource.ACLResult{}, fmt.Errorf("salesforce: build ACL request: %w", err)
		}
		if s.live.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.live.token)
		}
		req.Header.Set("Accept", "application/json")

		resp, err := s.live.http.Do(req)
		if err != nil {
			return contentsource.ACLResult{}, fmt.Errorf("salesforce: ACL request: %w", err)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes))
		_ = resp.Body.Close()
		if err != nil {
			return contentsource.ACLResult{}, fmt.Errorf("salesforce: read ACL body: %w", err)
		}

		if resp.StatusCode == http.StatusNotFound {
			continue // not found in this type, try next
		}
		if resp.StatusCode != http.StatusOK {
			continue
		}

		var r sfRecord
		if err := json.Unmarshal(body, &r); err != nil {
			return contentsource.ACLResult{}, fmt.Errorf("salesforce: parse ACL response: %w", err)
		}

		var acl []string
		if ownerID := strings.TrimSpace(r.OwnerID); ownerID != "" {
			acl = append(acl, "owner:"+ownerID)
		}

		return contentsource.ACLResult{
			ACL: content.CleanACL(acl),
		}, nil
	}

	return contentsource.ACLResult{}, fmt.Errorf("salesforce: record %s not found in any configured SObject type", docID)
}
