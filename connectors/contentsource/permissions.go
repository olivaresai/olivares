// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource

import (
	"context"
	"errors"
	"net/http"
)

// NoReader is a permission reference no identity holds. A source gives it for a document
// whose permissions it read and that nobody it can name may read. An empty list says
// something else: the source has no permissions for the document, and the host applies the
// knowledge base's default.
const NoReader = "__no_reader"

// Readers is acl, or NoReader when acl names nobody.
func Readers(acl []string) []string {
	if len(acl) == 0 {
		return []string{NoReader}
	}
	return acl
}

// ErrNoPermissions is what FetchACL returns when the source, as configured, reads no
// permissions apart from its documents: an export has them in the file or not at all.
var ErrNoPermissions = errors.New("the source reads no permissions apart from its documents")

// ReadersUnknown is the error of a FetchACL that read everything it gives except who may read
// the document. The result beside it holds the labels and the classification. Any other error
// leaves those unknown too, and they can be what keeps the document from a reader.
type ReadersUnknown struct{ Err error }

func (e ReadersUnknown) Error() string { return e.Err.Error() }
func (e ReadersUnknown) Unwrap() error { return e.Err }

// OnlyReaders turns the error of a source without labels or classifications into
// ReadersUnknown. A FetchACL defers it.
func OnlyReaders(err *error) {
	if *err != nil && !errors.Is(*err, ErrNoPermissions) {
		*err = ReadersUnknown{*err}
	}
}

// Refused reports that err is what a source that works answers about one document: it is gone
// (HTTP 404 or 410), or kept from the connector (403). It tells nothing of the next document.
// An error without a status, a limit on requests (429), a refused credential (401) and a
// failure of the source (5xx) may be the answer to every one.
func Refused(err error) bool {
	status := 0
	var answered interface{ UpstreamStatus() int }
	var public *PublicError
	switch {
	case errors.As(err, &answered):
		status = answered.UpstreamStatus()
	case errors.As(err, &public):
		status = public.Status
	}
	return status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusGone
}

// WithReaders is what FetchACL answered, with acl in place of the source's own permissions:
// for a host that decides by itself who reads. Permissions the source could not read then
// change nothing. A label it could not read stays an error.
func WithReaders(acl []string, res ACLResult, err error) (ACLResult, error) {
	var unknown ReadersUnknown
	if errors.As(err, &unknown) {
		err = nil
	}
	res.ACL = acl
	return res, err
}

// FetchWithPermissions fetches a document and, when it comes without permissions, asks its
// source for them. denied says why the source could not give them, or could not say which
// labels the document has; the document then names NoReader. Nothing may store or show a
// source's document with the permissions of Fetch alone: several vendors give them only in a
// request of their own.
func FetchWithPermissions(ctx context.Context, src Source, docID string) (doc Document, denied, err error) {
	doc, err = src.Fetch(ctx, docID)
	if err != nil || len(doc.ACL) > 0 {
		return doc, nil, err
	}
	live, ok := src.(LiveSource)
	if !ok {
		return doc, nil, nil
	}
	res, err := live.FetchACL(ctx, docID)
	switch {
	case errors.Is(err, ErrNoPermissions):
		return doc, nil, nil
	case err != nil:
		if ctx.Err() != nil {
			return Document{}, nil, ctx.Err()
		}
		doc.ACL, denied = []string{NoReader}, err
	default:
		doc.ACL = res.ACL
	}
	if len(doc.ExternalLabels) == 0 {
		doc.ExternalLabels = res.ExternalLabels
	}
	if doc.Classification == "" {
		doc.Classification = res.Classification
	}
	return doc, denied, nil
}
