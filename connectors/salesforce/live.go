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
	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/connectors/internal/signin"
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
	session      *signin.Session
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
		loginURLRaw = "https://" + loginHost
	}
	loginURL, err := content.ValidateBaseURL(loginURLRaw)
	if err != nil {
		return nil, fmt.Errorf("salesforce: invalid login_url: %w", err)
	}
	session, err := newSession(loginURL, strings.TrimSpace(cfg.Get("client_id")),
		strings.TrimSpace(cfg.Get("username")), strings.TrimSpace(cfg.Get("credential_ref")))
	if err != nil {
		return nil, fmt.Errorf("salesforce: %w", err)
	}
	return &liveClient{
		http:         content.NewLiveHTTPClient(0),
		baseURL:      baseURL,
		session:      session,
		sobjectTypes: sobjectTypes,
	}, nil
}

type sfListCursor struct {
	ObjectIdx int    `json:"i"`
	NextURL   string `json:"u,omitempty"`
}

// sfDeltaCursor is where an incremental read is. The one a pass ends with holds only
// Dates, and the next pass starts from it.
type sfDeltaCursor struct {
	ObjectIdx int    `json:"i"`
	NextURL   string `json:"u,omitempty"`
	// Dates is the SystemModstamp each object type was read up to, by type. The types
	// share no date: a new Case must not move the date of the Accounts still unread.
	Dates map[string]string `json:"d,omitempty"`
	// Until is the date the type being read may not pass (sfSettle).
	Until string `json:"t,omitempty"`
}

// sfSettle is how far before a query's own time its date stays. A record saved in the
// same second as the query, or by a transaction still open then, can have a
// SystemModstamp the query did not see: the next pass reads that minute again.
const sfSettle = time.Minute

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
	for sobjectType, date := range c.Dates {
		_, canonical, err := content.ValidateRFC3339(date)
		if err != nil {
			return sfDeltaCursor{}, fmt.Errorf("salesforce: invalid delta cursor date of %q: %w", sobjectType, err)
		}
		c.Dates[sobjectType] = canonical
	}
	if c.Until != "" {
		if _, _, err := content.ValidateRFC3339(c.Until); err != nil {
			return sfDeltaCursor{}, fmt.Errorf("salesforce: invalid delta cursor limit: %w", err)
		}
	}
	return c, nil
}

// OmitsDeletes says that DeltaList never names a deleted document (contentsource.DeletionBlind).
func (s *Source) OmitsDeletes() bool { return true }

// DeltaList reads the records of each configured SObject type that changed since the
// date that type was read up to, page by page. sinceToken is a token of an earlier
// call: the NextToken of this pass, or the ResumeToken of the last one. Empty reads
// every record. So does an RFC3339 date, the token 1.0.5 and earlier saved: they kept
// one date for all the types and read at most 200 records of each, so the date does not
// say what was read. ResumeToken is set only on the final page of the pass. Expired is
// always false (timestamps never expire in Salesforce).
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}
	if len(s.live.sobjectTypes) == 0 {
		return contentsource.DeltaPage{}, nil
	}

	var cur sfDeltaCursor
	trimmed := strings.TrimSpace(sinceToken)
	switch {
	case trimmed == "":
	case strings.HasPrefix(trimmed, sfDeltaCursorPrefix):
		var err error
		if cur, err = decodeDeltaCursor(trimmed, len(s.live.sobjectTypes), s.live.baseURL); err != nil {
			return contentsource.DeltaPage{}, err
		}
	default:
		if _, _, err := content.ValidateRFC3339(trimmed); err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("salesforce: invalid sinceToken: %w", err)
		}
	}
	if cur.Dates == nil {
		cur.Dates = map[string]string{}
	}

	sobjectType := s.live.sobjectTypes[cur.ObjectIdx]
	reqURL := cur.NextURL
	if reqURL == "" {
		soql, err := buildSOQL(sobjectType, cur.Dates[sobjectType])
		if err != nil {
			return contentsource.DeltaPage{}, err
		}
		reqURL = fmt.Sprintf("%s/services/data/%s/query?q=%s", s.live.baseURL, salesforceAPIVersion, url.QueryEscape(soql))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return contentsource.DeltaPage{}, fmt.Errorf("salesforce: build delta request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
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

	if cur.NextURL == "" {
		// The first page of a type says when its query ran.
		at, err := http.ParseTime(resp.Header.Get("Date"))
		if err != nil {
			at = time.Now()
		}
		cur.Until = at.Add(-sfSettle).UTC().Format(time.RFC3339)
	}
	until := parseTime(cur.Until)
	readUpTo := parseTime(cur.Dates[sobjectType])

	page := contentsource.DeltaPage{}
	for _, r := range qr.Records {
		if strings.TrimSpace(r.ID) == "" {
			continue
		}
		modifiedAt := parseTime(r.SystemModstamp)
		if date := earlier(modifiedAt, until); date.After(readUpTo) {
			readUpTo = date
		}
		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(r.ID, content.MaxRefLen),
				Title:       content.Truncate(recordTitle(r), content.MaxTitleLen),
				ContentType: "text/plain",
				ModifiedAt:  modifiedAt,
			},
			ChangeKind: contentsource.ChangeContent,
		})
	}

	if !readUpTo.IsZero() {
		cur.Dates[sobjectType] = readUpTo.Format(time.RFC3339)
	}

	nextRec := strings.TrimSpace(qr.NextRecordsURL)
	switch {
	case nextRec != "":
		validatedNext, err := content.ValidateSameOriginURL(s.live.baseURL, nextRec)
		if err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("salesforce: unsafe nextRecordsUrl: %w", err)
		}
		cur.NextURL = validatedNext
		page.NextToken = encodeDeltaCursor(cur)
	case cur.ObjectIdx+1 < len(s.live.sobjectTypes):
		page.NextToken = encodeDeltaCursor(sfDeltaCursor{ObjectIdx: cur.ObjectIdx + 1, Dates: cur.Dates})
	default:
		page.ResumeToken = encodeDeltaCursor(sfDeltaCursor{Dates: cur.Dates})
	}

	return page, nil
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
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
		soql, err := buildSOQL(s.live.sobjectTypes[objIdx], "")
		if err != nil {
			return nil, "", err
		}
		reqURL = fmt.Sprintf("%s/services/data/%s/query?q=%s", s.live.baseURL, salesforceAPIVersion, url.QueryEscape(soql))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("salesforce: build list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.live.session.Do(s.live.http, req)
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
			Title:       content.Truncate(recordTitle(r), content.MaxTitleLen),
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
		req.Header.Set("Accept", "application/json")

		resp, err := s.live.session.Do(s.live.http, req)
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
			return contentsource.Document{}, httpx.Answered(resp.StatusCode, fmt.Errorf("salesforce: fetch returned HTTP %d", resp.StatusCode))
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
			Title:       content.Truncate(recordTitle(r), content.MaxTitleLen),
			Body:        string(body),
			ContentType: "application/json",
			ACL:         content.CleanACL(acl),
			SpaceRef:    "sobject:" + r.Attributes.Type,
			ModifiedAt:  parseTime(r.SystemModstamp),
			Attributes:  map[string]string{"sobject_type": r.Attributes.Type},
		}, nil
	}
	// Deleted since it was listed: a skip, so the sync does not ask for it forever.
	return contentsource.Document{}, fmt.Errorf("salesforce: record %s not found in any configured SObject type: %w", docID, contentsource.ErrSkipDocument)
}

// buildSOQL constructs the SOQL query for incremental or full sync of a given
// SObject type after strictly validating both sobjectType and sinceToken. It asks only
// for the two fields every type has: Fetch reads the record, and a field one type
// lacks (Name, on a Case) makes Salesforce refuse the query. It has no LIMIT, which
// would end the result there with no next page.
func buildSOQL(sobjectType, sinceToken string) (string, error) {
	if err := validateSObjectType(sobjectType); err != nil {
		return "", err
	}
	q := "SELECT Id,SystemModstamp FROM " + sobjectType
	if sinceToken != "" {
		_, canonical, err := content.ValidateRFC3339(sinceToken)
		if err != nil {
			return "", fmt.Errorf("salesforce: invalid sinceToken: %w", err)
		}
		q += fmt.Sprintf(" WHERE SystemModstamp > %s", canonical)
	}
	q += " ORDER BY SystemModstamp ASC"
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
// and returns an ACLResult with owner-based entries: none when its type has no
// owner. It uses the sObject REST endpoint (not SOQL) to avoid injection risks.
func (s *Source) FetchACL(ctx context.Context, docID string) (_ contentsource.ACLResult, err error) {
	defer contentsource.OnlyReaders(&err)
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("salesforce: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}
	if !validSalesforceID(docID) {
		return contentsource.ACLResult{}, fmt.Errorf("salesforce: invalid record ID %q", docID)
	}

	missing := httpx.Answered(http.StatusNotFound, fmt.Errorf("salesforce: record %s not found in any configured SObject type", docID))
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
		req.Header.Set("Accept", "application/json")

		resp, err := s.live.session.Do(s.live.http, req)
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
		if resp.StatusCode == http.StatusBadRequest {
			// The type may have no such field: a price book entry and the detail of a
			// master-detail relationship have no owner of their own. The whole record tells, as it
			// does to Fetch, which also finds one of another type.
			doc, err := s.fetchLive(ctx, docID)
			if errors.Is(err, contentsource.ErrSkipDocument) {
				break
			}
			return contentsource.ACLResult{ACL: doc.ACL}, err
		}
		if resp.StatusCode != http.StatusOK { // the record can be of this type: another one may still have it
			missing = httpx.Answered(resp.StatusCode, fmt.Errorf("salesforce: ACL returned HTTP %d", resp.StatusCode))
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

	return contentsource.ACLResult{}, missing
}
