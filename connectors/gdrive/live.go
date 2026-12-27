// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gdrive

import (
	"context"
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
	"github.com/olivaresai/olivares/connectors/internal/signin"
	"github.com/olivaresai/olivares/sdk"
)

// Compile-time assertion: *Source always satisfies LiveSource (methods are
// defined unconditionally; they return errors when not in live mode).
var _ contentsource.LiveSource = (*Source)(nil)

const (
	vendor = "Google Drive"
	// readScope lets a service account read files, their permissions and their labels.
	readScope = "https://www.googleapis.com/auth/drive.readonly"
	// changesPrefix marks a change position taken before a full listing. Earlier versions
	// stored a bare one without ever listing the files that were already there.
	changesPrefix = "gdrive:"

	appsPrefix   = "application/vnd.google-apps."
	folderType   = appsPrefix + "folder"
	shortcutType = appsPrefix + "shortcut"
	// filesQuery leaves out what is in the trash and what holds no content of its own.
	filesQuery = "trashed = false and mimeType != '" + folderType + "' and mimeType != '" + shortcutType + "'"
)

// tokenURL is where a service account gets its tokens. Only a test changes it.
var tokenURL = signin.GoogleTokenURL

// exportTypes says how each Google document is read as text. A spreadsheet gives its first
// sheet, which is all that Drive exports as text.
// https://developers.google.com/workspace/drive/api/guides/ref-export-formats
var exportTypes = map[string]string{
	appsPrefix + "document":     "text/plain",
	appsPrefix + "presentation": "text/plain",
	appsPrefix + "spreadsheet":  "text/csv",
}

// liveClient holds the runtime state for Google Drive API v3 access.
type liveClient struct {
	http    *http.Client
	session *signin.Session
	driveID string
	apiBase string
	now     func() time.Time
}

// newLiveClient constructs a liveClient from resolved configuration. The credential_ref
// setting holds the already-resolved credential: the composition root resolves the secret
// reference before Open.
func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	apiBase := strings.TrimSpace(cfg.Get("api_base"))
	if apiBase == "" {
		apiBase = "https://www.googleapis.com/drive/v3"
	}
	apiBase, err := content.ValidateBaseURL(apiBase)
	if err != nil {
		return nil, fmt.Errorf("gdrive: invalid api_base: %w", err)
	}
	session, err := signin.Google(vendor, tokenURL, strings.TrimSpace(cfg.Get("credential_ref")), readScope)
	if err != nil {
		return nil, err
	}
	return &liveClient{
		http:    content.NewDownloadHTTPClient(0), // a file's own bytes may come from another Google host
		session: session,
		driveID: strings.TrimSpace(cfg.Get("drive_id")),
		apiBase: apiBase,
		now:     time.Now,
	}, nil
}

// --- Google Drive API response shapes --------------------------------------------

type driveChangesResponse struct {
	NextPageToken     string             `json:"nextPageToken"`
	NewStartPageToken string             `json:"newStartPageToken"`
	Changes           []driveChangeEntry `json:"changes"`
}

type driveChangeEntry struct {
	ChangeType string           `json:"changeType"`
	FileID     string           `json:"fileId"`
	Removed    bool             `json:"removed"`
	File       *driveFileDetail `json:"file"`
}

type driveFileDetail struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	MimeType     string   `json:"mimeType"`
	ModifiedTime string   `json:"modifiedTime"`
	Trashed      bool     `json:"trashed"`
	Parents      []string `json:"parents"`
	Capabilities struct {
		CanDownload *bool `json:"canDownload"`
	} `json:"capabilities"`
}

type driveFilesListResponse struct {
	NextPageToken string            `json:"nextPageToken"`
	Files         []driveFileDetail `json:"files"`
}

func (f driveFileDetail) ref() contentsource.DocRef {
	return contentsource.DocRef{
		DocID:       content.Truncate(f.ID, content.MaxRefLen),
		Title:       content.Truncate(f.Name, content.MaxTitleLen),
		ContentType: contentTypeFor(f.MimeType),
		ModifiedAt:  parseTime(f.ModifiedTime),
	}
}

// DeltaList returns one page of the changes since sinceToken. Drive tells changes only from
// a position on: without one, and with one stored before there was a listing, the page is
// Expired with today's position, so that the engine lists every file and then goes on from
// there.
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("gdrive: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}
	pageToken, ok := strings.CutPrefix(sinceToken, changesPrefix)
	if !ok {
		return s.live.startAgain(ctx)
	}
	values := s.live.inDrive(url.Values{
		"pageToken": {pageToken},
		"pageSize":  {"100"},
		"fields":    {"changes(changeType,fileId,removed,file(id,name,mimeType,modifiedTime,trashed)),newStartPageToken,nextPageToken"},
	})
	var cr driveChangesResponse
	switch err := s.live.getJSON(ctx, "changes", "/changes", values, &cr); {
	case isStatus(err, http.StatusGone):
		return s.live.startAgain(ctx)
	case err != nil:
		return contentsource.DeltaPage{}, err
	}

	var page contentsource.DeltaPage
	switch {
	case cr.NextPageToken != "":
		page.NextToken = changesPrefix + cr.NextPageToken
	case cr.NewStartPageToken != "":
		page.ResumeToken = changesPrefix + cr.NewStartPageToken
	}
	for _, ch := range cr.Changes {
		if strings.TrimSpace(ch.FileID) == "" { // a change of a shared drive itself
			continue
		}
		entry := contentsource.DeltaEntry{
			DocRef:     contentsource.DocRef{DocID: content.Truncate(ch.FileID, content.MaxRefLen), ContentType: "text/plain"},
			ChangeKind: contentsource.ChangeContent,
		}
		switch {
		case ch.Removed || ch.File != nil && ch.File.Trashed:
			entry.ChangeKind = contentsource.ChangeDeleted
		case ch.File != nil && !holdsContent(ch.File.MimeType):
			continue
		case ch.File != nil:
			ch.File.ID = ch.FileID
			entry.DocRef = ch.File.ref()
		}
		page.Changes = append(page.Changes, entry)
	}
	return page, nil
}

// startAgain asks for a full listing, with the position the next changes start from. The
// position is taken before the listing, so nothing that changes meanwhile is lost.
func (lc *liveClient) startAgain(ctx context.Context) (contentsource.DeltaPage, error) {
	var start struct {
		StartPageToken string `json:"startPageToken"`
	}
	values := url.Values{"supportsAllDrives": {"true"}}
	if lc.driveID != "" {
		values.Set("driveId", lc.driveID)
	}
	if err := lc.getJSON(ctx, "startPageToken", "/changes/startPageToken", values, &start); err != nil {
		return contentsource.DeltaPage{}, err
	}
	if start.StartPageToken == "" {
		return contentsource.DeltaPage{}, errors.New("gdrive: startPageToken is missing from the answer")
	}
	return contentsource.DeltaPage{Expired: true, ResumeToken: changesPrefix + start.StartPageToken}, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("gdrive: List requires live mode")
	}
	values := s.live.inDrive(url.Values{
		"pageSize": {"100"},
		"q":        {filesQuery},
		"fields":   {"nextPageToken,files(id,name,mimeType,modifiedTime)"},
	})
	if s.live.driveID != "" {
		values.Set("corpora", "drive")
	}
	if token := strings.TrimSpace(cursor); token != "" {
		values.Set("pageToken", token)
	}
	var lr driveFilesListResponse
	if err := s.live.getJSON(ctx, "list", "/files", values, &lr); err != nil {
		return nil, "", err
	}
	refs := make([]contentsource.DocRef, 0, len(lr.Files))
	for _, f := range lr.Files {
		if strings.TrimSpace(f.ID) != "" {
			refs = append(refs, f.ref())
		}
	}
	return refs, lr.NextPageToken, nil
}

func (s *Source) fetchLive(ctx context.Context, docID string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("gdrive: Fetch requires live mode")
	}
	path := "/files/" + url.PathEscape(docID)
	var meta driveFileDetail
	if err := s.live.getJSON(ctx, "metadata", path, url.Values{
		"fields":            {"id,name,mimeType,modifiedTime,parents,capabilities(canDownload)"},
		"supportsAllDrives": {"true"},
	}, &meta); err != nil {
		return contentsource.Document{}, err
	}
	if can := meta.Capabilities.CanDownload; can != nil && !*can {
		return contentsource.Document{}, fmt.Errorf("gdrive: the account may not download this file: %w", contentsource.ErrSkipDocument)
	}

	values := url.Values{"alt": {"media"}, "supportsAllDrives": {"true"}}
	contentType, export := exportTypes[meta.MimeType]
	if export {
		path += "/export"
		values = url.Values{"mimeType": {contentType}}
	} else if strings.HasPrefix(meta.MimeType, appsPrefix) {
		return contentsource.Document{}, fmt.Errorf("gdrive: a file of type %s has no text to read: %w", meta.MimeType, contentsource.ErrSkipDocument)
	}
	resp, err := s.live.get(ctx, "fetch", path, values)
	if err != nil {
		return contentsource.Document{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := s.ReadText(ctx, resp.Body)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("gdrive: read fetch body: %w", err)
	}
	if !export {
		contentType = strings.TrimSpace(resp.Header.Get("Content-Type"))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
	}
	doc := contentsource.Document{
		Source:     contentsource.SourceGDrive,
		DocID:      content.Truncate(docID, content.MaxRefLen),
		Title:      content.Truncate(meta.Name, content.MaxTitleLen),
		ModifiedAt: parseTime(meta.ModifiedTime),
		Attributes: map[string]string{"mime_type": meta.MimeType},
	}
	if len(meta.Parents) > 0 {
		doc.SpaceRef = "folder:" + meta.Parents[0]
	}
	text.Describe(&doc, contentType)
	return doc, nil
}

// holdsContent reports that a file has content of its own.
func holdsContent(mimeType string) bool { return mimeType != folderType && mimeType != shortcutType }

// inDrive adds the shared drive, when one is set, to a request for files or changes.
func (lc *liveClient) inDrive(values url.Values) url.Values {
	values.Set("supportsAllDrives", "true")
	if lc.driveID != "" {
		values.Set("driveId", lc.driveID)
		values.Set("includeItemsFromAllDrives", "true")
	}
	return values
}

// FetchACL returns who may read one file and its Workspace labels. Both have a request of
// their own: a file in a shared drive does not carry its permissions, and no file carries
// its labels. Labels that cannot be read are an error, never a file without labels: a label
// can be what keeps the file from a reader. When only the permissions cannot be read, the
// error is a contentsource.ReadersUnknown and the labels are in the result.
func (s *Source) FetchACL(ctx context.Context, docID string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("gdrive: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}
	path := "/files/" + url.PathEscape(docID)
	var acl []string
	aclErr := s.live.eachPage(ctx, "acl", path+"/permissions", url.Values{
		"fields":            {"nextPageToken,permissions(id,type,emailAddress,domain,role,view,deleted,expirationTime)"},
		"pageSize":          {"100"},
		"supportsAllDrives": {"true"},
	}, func(answer drivePage) {
		for _, p := range answer.Permissions {
			if reads(p, s.live.now()) {
				acl = append(acl, aclEntry(p)...)
			}
		}
	})
	var labels []string
	if err := s.live.eachPage(ctx, "labels", path+"/listLabels", url.Values{"maxResults": {"100"}}, func(answer drivePage) {
		for _, l := range answer.Labels {
			if l.ID != "" {
				labels = append(labels, "gdrive:"+l.ID)
			}
		}
	}); err != nil {
		err = fmt.Errorf("the labels of the file could not be read: %w", err)
		if aclErr != nil {
			err = fmt.Errorf("%w; %w", aclErr, err)
		}
		return contentsource.ACLResult{}, err
	}
	if aclErr != nil {
		return contentsource.ACLResult{ExternalLabels: labels}, contentsource.ReadersUnknown{Err: aclErr}
	}
	return contentsource.ACLResult{
		ACL:            contentsource.Readers(content.CleanACL(acl)),
		ExternalLabels: labels,
	}, nil
}

// reads reports that p lets its holder read the file now. One with a view is for a page
// published from the file, or for its name alone.
func reads(p drivePermission, now time.Time) bool {
	if p.Deleted || p.View != "" {
		return false
	}
	end := parseTime(p.ExpirationTime)
	return end.IsZero() || now.Before(end)
}

// drivePage is a page of a file's permissions or of its labels.
type drivePage struct {
	NextPageToken string            `json:"nextPageToken"`
	Permissions   []drivePermission `json:"permissions"`
	Labels        []struct {
		ID string `json:"id"`
	} `json:"labels"`
}

// maxPages bounds the pages of one file's permissions or labels.
const maxPages = 1000

func (lc *liveClient) eachPage(ctx context.Context, what, path string, values url.Values, use func(drivePage)) error {
	for range maxPages {
		var page drivePage
		if err := lc.getJSON(ctx, what, path, values, &page); err != nil {
			return err
		}
		use(page)
		if page.NextPageToken == "" {
			return nil
		}
		values.Set("pageToken", page.NextPageToken)
	}
	return fmt.Errorf("gdrive: %s did not end after %d pages", what, maxPages)
}

// statusError is an answer that is not 200.
type statusError struct {
	what   string
	status int
}

func (e statusError) Error() string {
	return fmt.Sprintf("gdrive: %s returned HTTP %d", e.what, e.status)
}

// UpstreamStatus is the HTTP status of the answer (contentsource.Refused).
func (e statusError) UpstreamStatus() int { return e.status }

func isStatus(err error, status int) bool {
	var answered statusError
	return errors.As(err, &answered) && answered.status == status
}

// get sends one request, signed in, and returns an answer of 200 with its body open. what
// names the request in an error.
func (lc *liveClient) get(ctx context.Context, what, path string, values url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lc.apiBase+path+"?"+values.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("gdrive: build %s request: %w", what, err)
	}
	resp, err := lc.session.Do(lc.http, req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: %s request: %w", what, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, statusError{what, resp.StatusCode}
	}
	return resp, nil
}

func (lc *liveClient) getJSON(ctx context.Context, what, path string, values url.Values, out any) error {
	resp, err := lc.get(ctx, what, path, values)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, content.MaxBodyBytes*16))
	if err != nil {
		return fmt.Errorf("gdrive: read %s body: %w", what, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("gdrive: parse %s response: %w", what, err)
	}
	return nil
}
