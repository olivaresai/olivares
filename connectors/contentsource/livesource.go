// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource

import (
	"context"
	"errors"
)

// LiveSource extends Source with live API-backed sync capabilities. A connector
// that implements LiveSource serves Source.List and Source.Fetch from the live
// upstream API in live mode; any embedded offline Store is export-mode only. It
// also supports delta-based change tracking and ACL-only refresh. DeltaList
// receives the persisted resume cursor on the first call of a pass; if a
// returned page carries NextToken, the caller passes that token back immediately
// to drain intra-pass pagination. Only ResumeToken is persisted for the next
// sync cycle. The knowledge module checks for this interface at sync time; a
// Source that does not implement it falls back to full-list reconciliation with
// orphan detection.
type LiveSource interface {
	Source
	DeltaList(ctx context.Context, sinceToken string) (DeltaPage, error)
	FetchACL(ctx context.Context, docID string) (ACLResult, error)
}

// ErrNoDelta is what DeltaList returns when the source, as configured, has no list of
// changes (an export, or a table without a modification date). The host then lists the
// whole source instead.
var ErrNoDelta = errors.New("the source has no list of changes")

// DeletionBlind is a LiveSource whose changes never name a deleted document. After each
// delta the host lists the source once and removes what it no longer has.
type DeletionBlind interface {
	OmitsDeletes() bool
}

// DeletionConfirmer is a Source whose listing may miss documents that still exist. Before
// the host removes a document the listing no longer has, it asks here. True means that the
// document is gone or can no longer be read with this credential. An error means unknown,
// and the document stays.
type DeletionConfirmer interface {
	ConfirmDeleted(ctx context.Context, docID string) (bool, error)
}

type DeltaPage struct {
	Changes []DeltaEntry
	// NextToken is strictly intra-pass pagination: non-empty means more pages
	// are available now and DeltaList must be called again with this token;
	// empty means the current delta pass is complete.
	NextToken string
	// ResumeToken is the cursor to persist for the NEXT sync cycle. A connector sets
	// it on the final page of a pass (empty on intermediate pages, and empty when the
	// connector cannot produce a fresh cursor; the engine then keeps the previous one).
	ResumeToken string
	// Expired asks the engine to list every document instead: the token no longer says
	// where the changes start, or there was none and the source has no changes from
	// before it. A ResumeToken given with it was taken before that listing, and the next
	// pass starts from it.
	Expired bool
}

type DeltaEntry struct {
	DocRef     DocRef
	ChangeKind ChangeKind
}

type ChangeKind string

const (
	ChangeContent  ChangeKind = "content"
	ChangeACL      ChangeKind = "acl"
	ChangeMetadata ChangeKind = "metadata"
	ChangeDeleted  ChangeKind = "deleted"
)

type ACLResult struct {
	ACL            []string
	ExternalLabels []string
	Classification string
}
