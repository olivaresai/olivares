// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/sdk"
)

var _ contentsource.LiveSource = (*Source)(nil)

const (
	defaultRegion  = "us-east-1"
	defaultTimeout = 30 * time.Second

	s3SigningService    = "s3"
	s3DeltaCursorPrefix = "s3delta:"
	// maxRefusalBytes bounds what is read of an answer that says why there is no object.
	maxRefusalBytes = 16 << 10
)

type liveClient struct {
	http      *http.Client
	endpoint  string
	bucket    string
	prefix    string
	region    string
	pathStyle bool
	creds     awssig.Creds
	now       func() time.Time
}

func newLiveClient(cfg sdk.Config) (*liveClient, error) {
	bucket := strings.TrimSpace(cfg.Get("bucket"))
	if bucket == "" {
		return nil, errors.New("s3content: bucket is required for live mode")
	}
	region := strings.TrimSpace(cfg.Get("region"))
	if region == "" {
		region = defaultRegion
	}
	endpoint := strings.TrimSpace(cfg.Get("endpoint"))
	endpointSet := endpoint != ""
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://s3.%s.amazonaws.com", region)
	}
	creds, err := credentials(cfg)
	if err != nil {
		return nil, err
	}
	return &liveClient{
		http:      &http.Client{Timeout: cfg.GetDuration("timeout", defaultTimeout), Transport: keyguard.Transport(nil)},
		endpoint:  strings.TrimRight(endpoint, "/"),
		bucket:    bucket,
		prefix:    strings.TrimSpace(cfg.Get("prefix")),
		region:    region,
		pathStyle: endpointSet || cfg.GetBool("path_style", false),
		creds:     creds,
		now:       time.Now,
	}, nil
}

// OmitsDeletes says that DeltaList never names a deleted document (contentsource.DeletionBlind).
func (s *Source) OmitsDeletes() bool { return true }

// DeltaList walks ListObjectsV2 and reports objects modified after sinceToken.
//
// ┌─────────────────────────────────────────────────────────────────────────────┐
// │ KNOWN LIMITATION — S3 LISTOBJECTSV2 CANNOT REPORT OBJECT DELETIONS         │
// │                                                                             │
// │ ListObjectsV2 only surfaces objects that currently exist. DeltaList never  │
// │ emits ChangeDeleted; deleted objects are detected by full-list             │
// │ reconciliation, comparing List's live object set with the indexed set.     │
// └─────────────────────────────────────────────────────────────────────────────┘
func (s *Source) DeltaList(ctx context.Context, sinceToken string) (contentsource.DeltaPage, error) {
	if s.live == nil {
		return contentsource.DeltaPage{}, fmt.Errorf("s3content: DeltaList requires live mode: %w", contentsource.ErrNoDelta)
	}
	sinceTime, continuation, maxSeen, expired, err := decodeDeltaCursor(sinceToken)
	if err != nil {
		return contentsource.DeltaPage{}, err
	}
	if expired {
		return contentsource.DeltaPage{Expired: true}, nil
	}

	result, err := s.live.listObjects(ctx, continuation)
	if err != nil {
		return contentsource.DeltaPage{}, err
	}
	page := contentsource.DeltaPage{}
	for _, obj := range result.Contents {
		key := strings.TrimSpace(obj.Key)
		if key == "" {
			continue
		}
		modifiedAt := parseTime(obj.LastModified)
		if !sinceTime.IsZero() && !modifiedAt.After(sinceTime) {
			continue
		}
		if modifiedAt.After(maxSeen) {
			maxSeen = modifiedAt
		}
		page.Changes = append(page.Changes, contentsource.DeltaEntry{
			DocRef: contentsource.DocRef{
				DocID:       content.Truncate(key, content.MaxRefLen),
				Title:       content.Truncate(path.Base(key), content.MaxTitleLen),
				ContentType: contentTypeForKey(key),
				ModifiedAt:  modifiedAt,
			},
			ChangeKind: contentsource.ChangeContent,
		})
	}
	if next := strings.TrimSpace(result.NextContinuationToken); result.IsTruncated && next != "" {
		page.NextToken = encodeDeltaCursor(sinceTime, next, maxSeen)
		return page, nil
	}
	if !maxSeen.IsZero() {
		page.ResumeToken = maxSeen.UTC().Format(time.RFC3339)
	}
	return page, nil
}

func (s *Source) listLive(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	if s.live == nil {
		return nil, "", errors.New("s3content: List requires live mode")
	}
	result, err := s.live.listObjects(ctx, strings.TrimSpace(cursor))
	if err != nil {
		return nil, "", err
	}
	refs := make([]contentsource.DocRef, 0, len(result.Contents))
	for _, obj := range result.Contents {
		key := strings.TrimSpace(obj.Key)
		if key == "" {
			continue
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       content.Truncate(key, content.MaxRefLen),
			Title:       content.Truncate(path.Base(key), content.MaxTitleLen),
			ContentType: contentTypeForKey(key),
			ModifiedAt:  parseTime(obj.LastModified),
		})
	}
	next := ""
	if result.IsTruncated {
		next = strings.TrimSpace(result.NextContinuationToken)
	}
	return refs, next, nil
}

func (s *Source) fetchLive(ctx context.Context, key string) (contentsource.Document, error) {
	if s.live == nil {
		return contentsource.Document{}, errors.New("s3content: Fetch requires live mode")
	}
	resp, err := s.live.open(ctx, s.live.s3URL(key, ""))
	if err != nil {
		return contentsource.Document{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := s.ReadText(ctx, resp.Body)
	if err != nil {
		return contentsource.Document{}, fmt.Errorf("s3content: read response body: %w", err)
	}
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// Without the permissions the document has none, and contentsource.FetchWithPermissions
	// asks for them again.
	acl, classification, err := s.live.fetchACLAndClassification(ctx, key)
	if unknown := (contentsource.ReadersUnknown{}); err != nil && !errors.As(err, &unknown) {
		return contentsource.Document{}, err
	}
	doc := contentsource.Document{
		Source:         contentsource.SourceS3,
		DocID:          content.Truncate(key, content.MaxRefLen),
		Title:          content.Truncate(path.Base(key), content.MaxTitleLen),
		ACL:            content.CleanACL(acl),
		Classification: classification,
		SpaceRef:       "s3:" + s.live.bucket,
		Attributes:     map[string]string{"key": key},
	}
	text.Describe(&doc, contentType)
	return doc, nil
}

func (s *Source) FetchACL(ctx context.Context, key string) (contentsource.ACLResult, error) {
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("s3content: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}
	acl, classification, err := s.live.fetchACLAndClassification(ctx, key)
	return contentsource.ACLResult{
		ACL:            content.CleanACL(acl),
		Classification: classification,
	}, err
}

func (lc *liveClient) listObjects(ctx context.Context, continuation string) (s3ListBucketResult, error) {
	values := url.Values{}
	values.Set("list-type", "2")
	if lc.prefix != "" {
		values.Set("prefix", lc.prefix)
	}
	if continuation != "" {
		values.Set("continuation-token", continuation)
	}
	reqURL := lc.s3URL("", values.Encode())
	body, err := lc.doGET(ctx, reqURL, content.MaxBodyBytes*16)
	if err != nil {
		return s3ListBucketResult{}, err
	}
	var result s3ListBucketResult
	if err := xml.Unmarshal(body, &result); err != nil {
		return s3ListBucketResult{}, fmt.Errorf("s3content: parse ListObjectsV2 response: %w", err)
	}
	return result, nil
}

// fetchACLAndClassification reads who an object is shared with and its classification tag. A
// store that has no such request (HTTP 501, as Cloudflare R2 for tags) has none of it to
// give, as one that names nobody (aclFromPolicy): without permissions, the knowledge base's
// default applies. When only the permissions cannot be read, the error is a
// contentsource.ReadersUnknown.
func (lc *liveClient) fetchACLAndClassification(ctx context.Context, key string) ([]string, string, error) {
	var policy s3AccessControlPolicy
	aclErr := lc.getXML(ctx, "GetObjectAcl", lc.s3URL(key, "acl"), &policy)
	if notImplemented(aclErr) {
		aclErr = nil
	}
	var tagging s3Tagging
	if err := lc.getXML(ctx, "GetObjectTagging", lc.s3URL(key, "tagging"), &tagging); err != nil && !notImplemented(err) {
		err = fmt.Errorf("the tags of the object could not be read: %w", err)
		if aclErr != nil {
			err = fmt.Errorf("%w; %w", aclErr, err)
		}
		return nil, "", err
	}
	if aclErr != nil {
		return nil, classificationFromTags(tagging), contentsource.ReadersUnknown{Err: aclErr}
	}
	return aclFromPolicy(policy), classificationFromTags(tagging), nil
}

func (lc *liveClient) getXML(ctx context.Context, what, reqURL string, out any) error {
	body, err := lc.doGET(ctx, reqURL, content.MaxBodyBytes)
	if err != nil {
		return err
	}
	if err := xml.Unmarshal(body, out); err != nil {
		return fmt.Errorf("s3content: parse %s response: %w", what, err)
	}
	return nil
}

// statusError is an answer that is not 200.
type statusError int

func (e statusError) Error() string {
	return fmt.Sprintf("s3content: request returned HTTP %d", int(e))
}

// UpstreamStatus is the HTTP status of the answer (contentsource.Refused).
func (e statusError) UpstreamStatus() int { return int(e) }

func notImplemented(err error) bool {
	var status statusError
	return errors.As(err, &status) && status == http.StatusNotImplemented
}

// open sends one signed request and returns an answer of 200 with its body open.
func (lc *liveClient) open(ctx context.Context, reqURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("s3content: build request: %w", err)
	}
	awssig.Sign(req, nil, s3SigningService, lc.region, lc.creds, lc.now())
	resp, err := lc.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3content: request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		var refusal struct {
			Code string `xml:"Code"`
		}
		if resp.StatusCode == http.StatusForbidden && xml.NewDecoder(io.LimitReader(resp.Body, maxRefusalBytes)).Decode(&refusal) == nil && refusal.Code == "InvalidObjectState" {
			return nil, fmt.Errorf("s3content: the object is archived and cannot be read until it is restored: %w", contentsource.ErrSkipDocument)
		}
		return nil, statusError(resp.StatusCode)
	}
	return resp, nil
}

func (lc *liveClient) doGET(ctx context.Context, reqURL string, limit int64) ([]byte, error) {
	resp, err := lc.open(ctx, reqURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, fmt.Errorf("s3content: read response body: %w", err)
	}
	return body, nil
}

func (lc *liveClient) s3URL(key, rawQuery string) string {
	base, _ := url.Parse(lc.endpoint)
	u := *base
	// The object key is URI-encoded with the AWS SigV4 rules (slashes kept as
	// segment separators) and mirrored into RawPath so the wire path equals the
	// canonical path awssig signs from EscapedPath(). Go's laxer default path
	// escaping leaves '+', '=' or '$' raw, which S3 re-canonicalizes strictly on
	// its side — a key with those bytes would fail with SignatureDoesNotMatch.
	escapedBucket := awssig.URIEncode(lc.bucket, false)
	escapedKey := awssig.URIEncode(key, false)
	if lc.pathStyle {
		if key == "" {
			u.Path, u.RawPath = "/"+lc.bucket, "/"+escapedBucket
		} else {
			u.Path, u.RawPath = "/"+lc.bucket+"/"+key, "/"+escapedBucket+"/"+escapedKey
		}
	} else {
		u.Host = lc.bucket + "." + u.Host
		if key == "" {
			u.Path, u.RawPath = "/", "/"
		} else {
			u.Path, u.RawPath = "/"+key, "/"+escapedKey
		}
	}
	u.RawQuery = rawQuery
	return u.String()
}

type s3ListBucketResult struct {
	Contents              []s3ListedObject `xml:"Contents"`
	IsTruncated           bool             `xml:"IsTruncated"`
	NextContinuationToken string           `xml:"NextContinuationToken"`
}

type s3ListedObject struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
}

type s3AccessControlPolicy struct {
	Grants []s3Grant `xml:"AccessControlList>Grant"`
}

type s3Grant struct {
	Grantee    s3Grantee `xml:"Grantee"`
	Permission string    `xml:"Permission"`
}

type s3Grantee struct {
	Type         string `xml:"type,attr"`
	XSIType      string `xml:"http://www.w3.org/2001/XMLSchema-instance type,attr"`
	ID           string `xml:"ID"`
	DisplayName  string `xml:"DisplayName"`
	URI          string `xml:"URI"`
	EmailAddress string `xml:"EmailAddress"`
}

type s3Tagging struct {
	Tags []s3Tag `xml:"TagSet>Tag"`
}

type s3Tag struct {
	Key   string `xml:"Key"`
	Value string `xml:"Value"`
}

// aclFromPolicy names who may read the object. A permission to change it or to see its
// access list does not let anyone read it. When the list says something and names no reader
// known here, nobody may read the object.
func aclFromPolicy(policy s3AccessControlPolicy) []string {
	var acl []string
	says := false
	for _, grant := range policy.Grants {
		switch strings.ToUpper(strings.TrimSpace(grant.Permission)) {
		case "WRITE", "WRITE_ACP", "READ_ACP":
			says = true
			continue
		}
		g := grant.Grantee
		switch strings.ToLower(firstNonEmpty(g.XSIType, g.Type)) {
		case "canonicaluser":
			if id := strings.TrimSpace(g.ID); id != "" {
				acl = append(acl, "user:"+id)
			} else if displayName := strings.TrimSpace(g.DisplayName); displayName != "" {
				acl = append(acl, "user:"+displayName)
			} else {
				// MinIO keeps no list of an object's readers: it answers for every object with
				// this one grant, to a user it does not name.
				continue
			}
		case "group":
			if uri := strings.TrimSpace(g.URI); uri != "" {
				acl = append(acl, "group:"+lastSegment(uri))
			}
		case "amazoncustomerbyemail", "email":
			if email := strings.TrimSpace(g.EmailAddress); email != "" {
				acl = append(acl, "email:"+email)
			}
		}
		says = true
	}
	if says && len(acl) == 0 {
		return []string{contentsource.NoReader}
	}
	return acl
}

func classificationFromTags(tagging s3Tagging) string {
	for _, tag := range tagging.Tags {
		if strings.EqualFold(strings.TrimSpace(tag.Key), "classification") {
			return strings.TrimSpace(tag.Value)
		}
	}
	return ""
}

func contentTypeForKey(key string) string {
	if ctype := mime.TypeByExtension(path.Ext(key)); ctype != "" {
		return ctype
	}
	return "application/octet-stream"
}

type s3DeltaCursor struct {
	Since        string `json:"since,omitempty"`
	Continuation string `json:"continuation"`
	Max          string `json:"max,omitempty"`
}

func decodeDeltaCursor(token string) (time.Time, string, time.Time, bool, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return time.Time{}, "", time.Time{}, false, nil
	}
	if strings.HasPrefix(token, s3DeltaCursorPrefix) {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, s3DeltaCursorPrefix))
		if err != nil {
			return time.Time{}, "", time.Time{}, true, nil
		}
		var cur s3DeltaCursor
		if err := json.Unmarshal(raw, &cur); err != nil {
			return time.Time{}, "", time.Time{}, true, nil
		}
		var sinceTime, maxTime time.Time
		if cur.Since != "" {
			t, err := time.Parse(time.RFC3339, cur.Since)
			if err != nil {
				return time.Time{}, "", time.Time{}, true, nil
			}
			sinceTime = t.UTC()
		}
		if cur.Max != "" {
			t, err := time.Parse(time.RFC3339, cur.Max)
			if err != nil {
				return time.Time{}, "", time.Time{}, true, nil
			}
			maxTime = t.UTC()
		}
		return sinceTime, cur.Continuation, maxTime, false, nil
	}
	t, err := time.Parse(time.RFC3339, token)
	if err != nil {
		return time.Time{}, "", time.Time{}, true, nil
	}
	return t.UTC(), "", time.Time{}, false, nil
}

func encodeDeltaCursor(since time.Time, continuation string, maxSeen time.Time) string {
	cur := s3DeltaCursor{Continuation: continuation}
	if !since.IsZero() {
		cur.Since = since.UTC().Format(time.RFC3339)
	}
	if !maxSeen.IsZero() {
		cur.Max = maxSeen.UTC().Format(time.RFC3339)
	}
	data, _ := json.Marshal(cur)
	return s3DeltaCursorPrefix + base64.RawURLEncoding.EncodeToString(data)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
