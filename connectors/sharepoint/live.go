// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

// liveClient holds the runtime state for Microsoft Graph API access.
type liveClient struct {
	http         *http.Client
	downloadHTTP *http.Client
	siteID       string
	driveID      string
	graphBase    string
	session      *signin.Session
	now          func() time.Time
}

// newLiveClient constructs a liveClient from resolved configuration.
// graph_base and login_base are not declared settings: they are for Microsoft's national
// clouds, and a workspace, which may use only declared ones, cannot name another host for a
// credential.
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	siteID := setting(cfg, "site_id")
	if siteID == "" {
		return nil, errors.New("sharepoint: site_id is required for live mode")
	}
	driveID := setting(cfg, "drive_id")
	graphBaseRaw := setting(cfg, "graph_base")
	if graphBaseRaw == "" {
		graphBaseRaw = "https://graph.microsoft.com/v1.0"
	}
	graphBase, err := content.ValidateBaseURL(graphBaseRaw)
	if err != nil {
		return nil, fmt.Errorf("sharepoint: invalid graph_base: %w", err)
	}
	session, err := newSession(cfg, graphBase)
	if err != nil {
		return nil, fmt.Errorf("sharepoint: %w", err)
	}
	return &liveClient{
		http:         content.NewLiveHTTPClient(0),
		downloadHTTP: content.NewDownloadHTTPClient(0),
		siteID:       siteID,
		driveID:      driveID,
		graphBase:    graphBase,
		session:      session,
		now:          time.Now,
	}, nil
}

func setting(cfg sdk.Config, key string) string { return strings.TrimSpace(cfg.Get(key)) }

// root is the library the source reads: drive_id's, or else the site's default one.
func (lc *liveClient) root() string {
	if lc.driveID != "" {
		return lc.graphBase + "/drives/" + url.PathEscape(lc.driveID)
	}
	return lc.graphBase + "/sites/" + url.PathEscape(lc.siteID) + "/drive"
}

func (lc *liveClient) item(docID string) (string, error) {
	if strings.TrimSpace(docID) == "" {
		return "", errors.New("sharepoint: docID is required")
	}
	return lc.root() + "/items/" + url.PathEscape(docID), nil
}

// changesSelect is what a list of changes says of each item. It has no permissions: an item
// has them in a request of its own (FetchACL).
const changesSelect = "?$select=id,name,parentReference,lastModifiedDateTime,file,folder,package,root,deleted"

// graphDeltaResponse is the shape of a Microsoft Graph delta endpoint response.
type graphDeltaResponse struct {
	DeltaLink string      `json:"@odata.deltaLink"`
	NextLink  string      `json:"@odata.nextLink"`
	Value     []driveItem `json:"value"`
}

// DeltaList returns one page of the changes since sinceToken. A token is the link Microsoft
// Graph gave to go on with, after the ID of the library it is for (saveLink); it must share
// graphBase's origin before it is sent the Bearer token. A link that has expired, and one of
// another library, give an Expired page with today's link, so that the engine lists the
// library and then goes on from there.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("sharepoint: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}
	reqURL := s.live.root() + "/root/delta" + changesSelect
	if sinceToken = strings.TrimSpace(sinceToken); sinceToken != "" {
		driveID, link, ok := strings.Cut(sinceToken, " ")
		if !ok {
			driveID, link = "", sinceToken
		}
		var err error
		if reqURL, err = content.ValidateSameOriginURL(s.live.graphBase, link); err != nil {
			return contentsource.DeltaPage{}, fmt.Errorf("sharepoint: invalid delta link: %w", err)
		}
		if driveID != s.live.driveID {
			return s.live.startAgain(ctx)
		}
	}
	var gr graphDeltaResponse
	switch err := s.live.getJSON(ctx, "delta", reqURL, &gr); {
	case isStatus(err, http.StatusGone), isStatus(err, http.StatusNotFound):
		return s.live.startAgain(ctx)
	case err != nil:
		return contentsource.DeltaPage{}, err
	}
	nextLink, err := s.live.nextLink(gr.NextLink)
	if err != nil {
		return contentsource.DeltaPage{}, err
	}
	page := contentsource.DeltaPage{NextToken: s.live.saveLink(nextLink), ResumeToken: s.live.saveLink(gr.DeltaLink)}
	for _, item := range gr.Value {
		if strings.TrimSpace(item.ID) == "" || !item.holdsContent() {
			continue
		}
		entry := contentsource.DeltaEntry{DocRef: item.ref(), ChangeKind: contentsource.ChangeContent}
		if item.Deleted != nil {
			entry.ChangeKind = contentsource.ChangeDeleted
		}
		page.Changes = append(page.Changes, entry)
	}
	return page, nil
}

// saveLink is a link with the library it is for. The site's default library has no ID here,
// and its links stay as earlier versions stored them.
func (lc *liveClient) saveLink(link string) string {
	link = strings.TrimSpace(link)
	if link == "" || lc.driveID == "" {
		return link
	}
	return lc.driveID + " " + link
}

// startAgain asks for a full listing, with the link the next changes start from. The link is
// taken before the listing, so nothing that changes meanwhile is lost.
func (lc *liveClient) startAgain(ctx context.Context) (contentsource.DeltaPage, error) {
	var gr graphDeltaResponse
	if err := lc.getJSON(ctx, "delta", lc.root()+"/root/delta?token=latest", &gr); err != nil {
		return contentsource.DeltaPage{}, err
	}
	if strings.TrimSpace(gr.DeltaLink) == "" {
		return contentsource.DeltaPage{}, errors.New("sharepoint: the answer has no @odata.deltaLink")
	}
	return contentsource.DeltaPage{Expired: true, ResumeToken: lc.saveLink(gr.DeltaLink)}, nil
}

// nextLink checks the link to the next page of an answer.
func (lc *liveClient) nextLink(link string) (string, error) {
	if link = strings.TrimSpace(link); link == "" {
		return "", nil
	}
	link, err := content.ValidateSameOriginURL(lc.graphBase, link)
	if err != nil {
		return "", fmt.Errorf("sharepoint: unsafe @odata.nextLink: %w", err)
	}
	return link, nil
}

// holdsContent reports that an item is a file. A deleted item no longer says what it was.
func (item driveItem) holdsContent() bool {
	return item.Deleted != nil || item.Folder == nil && item.Package == nil && item.Root == nil
}

func (item driveItem) ref() contentsource.DocRef {
	return contentsource.DocRef{
		DocID:       content.Truncate(item.ID, content.MaxRefLen),
		Title:       content.Truncate(item.Name, content.MaxTitleLen),
		ContentType: "text/plain",
		ModifiedAt:  parseTime(item.LastModifiedDateTime),
	}
}

// listLive enumerates driveItems through Microsoft Graph delta without a
// persisted delta token. The List cursor is the Graph @odata.nextLink only;
// @odata.deltaLink is ignored because List is a snapshot enumeration path.
func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("sharepoint: List requires live mode")
	}
	reqURL := s.live.root() + "/root/delta" + changesSelect
	if cursor = strings.TrimSpace(cursor); cursor != "" {
		var err error
		if reqURL, err = content.ValidateSameOriginURL(s.live.graphBase, cursor); err != nil {
			return nil, "", fmt.Errorf("sharepoint: invalid list cursor: %w", err)
		}
	}
	var gr graphDeltaResponse
	if err := s.live.getJSON(ctx, "list", reqURL, &gr); err != nil {
		return nil, "", err
	}
	nextLink, err := s.live.nextLink(gr.NextLink)
	if err != nil {
		return nil, "", err
	}
	refs := make([]contentsource.DocRef, 0, len(gr.Value))
	for _, item := range gr.Value {
		if strings.TrimSpace(item.ID) != "" && item.Deleted == nil && item.holdsContent() {
			refs = append(refs, item.ref())
		}
	}
	return refs, nextLink, nil
}

// fetchLive downloads a drive item body through Microsoft Graph. Graph may
// redirect to a pre-signed download URL; downloadHTTP follows that redirect
// while stripping Authorization/Cookie headers and blocking HTTPS downgrades.
func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("sharepoint: Fetch requires live mode")
	}
	itemURL, err := s.live.item(docID)
	if err != nil {
		return contentsource.Document{}, err
	}
	resp, err := s.live.get(ctx, "fetch", s.live.downloadHTTP, itemURL+"/content")
	if err != nil {
		if errors.As(err, new(statusError)) && s.live.hasNoContent(ctx, itemURL) {
			return contentsource.Document{}, fmt.Errorf("sharepoint: the item is a folder or has no file content: %w", contentsource.ErrSkipDocument)
		}
		return contentsource.Document{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := s.ReadText(ctx, resp.Body)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("sharepoint: read fetch body: %w", err)
	}
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	doc := contentsource.Document{
		Source:   contentsource.SourceSharePoint,
		DocID:    content.Truncate(docID, content.MaxRefLen),
		Title:    contentDispositionTitle(resp.Header.Get("Content-Disposition")),
		SpaceRef: "site:" + s.live.siteID,
	}
	text.Describe(&doc, contentType)
	return doc, nil
}

// hasNoContent reports whether Graph says that an item is not a file. A delta names the
// folders and the root of the drive too, and a saved delta link keeps the fields that were
// asked for when it was made, so this is asked for the item whose content did not come.
// Without an answer the item may be a file.
func (lc *liveClient) hasNoContent(ctx context.Context, itemURL string) bool {
	var item struct {
		ID   string          `json:"id"`
		File json.RawMessage `json:"file"`
	}
	err := lc.getJSON(ctx, "item", itemURL+"?$select=id,file", &item)
	return err == nil && item.ID != "" && item.File == nil
}

func contentDispositionTitle(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return content.Truncate(strings.TrimSpace(params["filename"]), content.MaxTitleLen)
}

// maxPermissionPages bounds the pages of one item's permissions.
const maxPermissionPages = 1000

// FetchACL returns who may read one item: the groups and the people it is shared with,
// directly, from a folder above it or by a link made for them. A link for anyone who has it,
// or for the whole organization, names nobody and adds nobody. Microsoft Graph has no
// sensitivity label in an item, so there is none here.
// https://learn.microsoft.com/en-us/graph/api/driveitem-list-permissions
func (s *Source) FetchACL(ctx context.Context, docID string) (_ contentsource.ACLResult, err error) {
	defer contentsource.OnlyReaders(&err)
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("sharepoint: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}
	itemURL, err := s.live.item(docID)
	if err != nil {
		return contentsource.ACLResult{}, err
	}
	var acl []string
	next := itemURL + "/permissions"
	for range maxPermissionPages {
		var answer struct {
			NextLink string            `json:"@odata.nextLink"`
			Value    []graphPermission `json:"value"`
		}
		if err := s.live.getJSON(ctx, "acl", next, &answer); err != nil {
			return contentsource.ACLResult{}, err
		}
		for _, p := range answer.Value {
			if p.reads(s.live.now()) {
				acl = append(acl, p.holders()...)
			}
		}
		if next, err = s.live.nextLink(answer.NextLink); err != nil {
			return contentsource.ACLResult{}, err
		}
		if next == "" {
			return contentsource.ACLResult{ACL: contentsource.Readers(content.CleanACL(acl))}, nil
		}
	}
	return contentsource.ACLResult{}, fmt.Errorf("sharepoint: the permissions did not end after %d pages", maxPermissionPages)
}

// reads reports that p lets its holders read the item now. Every role Microsoft documents
// (read, write, owner) does; the first moment of year 1 means no end.
func (p graphPermission) reads(now time.Time) bool {
	end := parseTime(p.ExpirationDateTime)
	return end.IsZero() || now.Before(end)
}

func (p graphPermission) holders() []string {
	var acl []string
	for _, to := range append([]graphIdentities{p.GrantedToV2}, p.GrantedToIdentitiesV2...) {
		if g := to.SiteGroup.DisplayName; g != "" {
			acl = append(acl, "group:"+g)
		}
		if g := to.Group.DisplayName; g != "" {
			acl = append(acl, "group:"+g)
		} else if to.Group.ID != "" {
			acl = append(acl, "group:"+to.Group.ID)
		}
		if to.User.ID != "" {
			acl = append(acl, "user:"+to.User.ID)
		}
	}
	return acl
}

// statusError is an answer that is not 200.
type statusError struct {
	what   string
	status int
}

func (e statusError) Error() string {
	return fmt.Sprintf("sharepoint: %s returned HTTP %d", e.what, e.status)
}

// UpstreamStatus is the HTTP status of the answer (contentsource.Refused).
func (e statusError) UpstreamStatus() int { return e.status }

func isStatus(err error, status int) bool {
	var answered statusError
	return errors.As(err, &answered) && answered.status == status
}

// get sends one request, signed in, and returns an answer of 200 with its body open. what
// names the request in an error.
func (lc *liveClient) get(ctx context.Context, what string, client *http.Client, reqURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("sharepoint: build %s request: %w", what, err)
	}
	resp, err := lc.session.Do(client, req)
	if err != nil {
		return nil, fmt.Errorf("sharepoint: %s request: %w", what, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, statusError{what, resp.StatusCode}
	}
	return resp, nil
}

func (lc *liveClient) getJSON(ctx context.Context, what, reqURL string, out any) error {
	resp, err := lc.get(ctx, what, lc.http, reqURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return fmt.Errorf("sharepoint: read %s body: %w", what, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("sharepoint: parse %s response: %w", what, err)
	}
	return nil
}
