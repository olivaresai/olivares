// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

type stubPagedDeltaContentSource struct {
	desc      sdk.Descriptor
	docs      map[string]sdk.Document
	acls      map[string]sdk.ACLResult
	deltaPage sdk.DeltaPage
	opened    bool
	closed    bool
}

func (s *stubPagedDeltaContentSource) Descriptor() sdk.Descriptor { return s.desc }

func (s *stubPagedDeltaContentSource) Open(_ context.Context, _ sdk.Config) error {
	s.opened = true
	return nil
}

func (s *stubPagedDeltaContentSource) List(_ context.Context, cursor string) ([]sdk.DocRef, string, error) {
	if cursor == "done" {
		return nil, "", nil
	}
	refs := make([]sdk.DocRef, 0, len(s.docs))
	for _, doc := range s.docs {
		refs = append(refs, sdk.DocRef{
			DocID:       doc.DocID,
			Title:       doc.Title,
			ContentType: doc.ContentType,
			ModifiedAt:  doc.ModifiedAt,
		})
	}
	return refs, "", nil
}

func (s *stubPagedDeltaContentSource) Fetch(_ context.Context, docID string) (sdk.Document, error) {
	doc, ok := s.docs[docID]
	if !ok {
		return sdk.Document{}, errors.New("not found")
	}
	return doc, nil
}

func (s *stubPagedDeltaContentSource) Close(_ context.Context) error {
	s.closed = true
	return nil
}

func (s *stubPagedDeltaContentSource) DeltaList(_ context.Context, _ string) (sdk.DeltaPage, error) {
	return s.deltaPage, nil
}

func (s *stubPagedDeltaContentSource) FetchACL(_ context.Context, docID string) (sdk.ACLResult, error) {
	res, ok := s.acls[docID]
	if !ok {
		return sdk.ACLResult{}, errors.New("acl not found")
	}
	return res, nil
}

func (s *stubPagedDeltaContentSource) ListPage(_ context.Context, _ string, maxItems int, maxBytes int) ([]sdk.DocRef, string, bool, error) {
	refs := make([]sdk.DocRef, 0, len(s.docs))
	for _, doc := range s.docs {
		refs = append(refs, sdk.DocRef{DocID: doc.DocID, Title: doc.Title})
		if maxItems > 0 && len(refs) >= maxItems {
			return refs, "next-cursor", true, nil
		}
	}
	if maxBytes > 0 && maxBytes < 8 {
		return refs, "", false, nil
	}
	return refs, "", true, nil
}

func TestContentSourceConstantsAndInterfaces(t *testing.T) {
	t.Parallel()

	if sdk.CapabilityContentDelta != "content.delta" {
		t.Errorf("CapabilityContentDelta = %q, want content.delta", sdk.CapabilityContentDelta)
	}

	changeCases := []struct {
		name string
		kind sdk.ChangeKind
		want string
	}{
		{"content", sdk.ChangeContent, "content"},
		{"acl", sdk.ChangeACL, "acl"},
		{"metadata", sdk.ChangeMetadata, "metadata"},
		{"deleted", sdk.ChangeDeleted, "deleted"},
	}
	for _, tc := range changeCases {
		t.Run(tc.name, func(t *testing.T) {
			if string(tc.kind) != tc.want {
				t.Errorf("ChangeKind = %q, want %q", tc.kind, tc.want)
			}
		})
	}

	// Verify compile-time satisfaction of all three content-source contracts.
	var (
		_ sdk.ContentSource      = (*stubPagedDeltaContentSource)(nil)
		_ sdk.DeltaContentSource = (*stubPagedDeltaContentSource)(nil)
		_ sdk.PagedContentSource = (*stubPagedDeltaContentSource)(nil)
	)
}

func TestContentSourceLifecycleDeltaAndPagination(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 5, 8, 30, 0, 0, time.UTC)
	src := &stubPagedDeltaContentSource{
		desc: sdk.Descriptor{
			Name:       "olivares.stub-docs",
			Version:    "1.0.0",
			APIVersion: sdk.APIVersion,
			Type:       sdk.TypeContentSource,
			Surfaces:   []string{"knowledge.document"},
		},
		docs: map[string]sdk.Document{
			"doc-1": {
				Source:         sdk.SourceKind("stub"),
				DocID:          "doc-1",
				Title:          "Runbook",
				Body:           []byte("# Runbook"),
				ContentType:    "text/markdown",
				ACL:            []string{"group:sre"},
				Classification: "internal",
				SpaceRef:       "eng",
				ModifiedAt:     now,
				Attributes:     map[string]string{"lang": "en"},
				ExternalLabels: []string{"sensitivity:internal"},
			},
		},
		acls: map[string]sdk.ACLResult{
			"doc-1": {
				ACL:            []string{"group:sre", "group:sec"},
				ExternalLabels: []string{"sensitivity:restricted"},
				Classification: "restricted",
			},
		},
		deltaPage: sdk.DeltaPage{
			Changes: []sdk.Change{
				{
					DocRef:     sdk.DocRef{DocID: "doc-1", Title: "Runbook", ModifiedAt: now},
					ChangeKind: sdk.ChangeACL,
				},
			},
			NextToken:   "",
			ResumeToken: "resume-2",
			Expired:     false,
		},
	}

	ctx := context.Background()
	if err := src.Open(ctx, sdk.Config{}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !src.opened || !src.Descriptor().Type.Valid() {
		t.Fatalf("expected opened source with valid descriptor: %+v", src.Descriptor())
	}

	refs, next, err := src.List(ctx, "")
	if err != nil || len(refs) != 1 || next != "" {
		t.Fatalf("List() = (%+v, %q, %v), want 1 ref and empty cursor", refs, next, err)
	}

	doc, err := src.Fetch(ctx, "doc-1")
	if err != nil || doc.Source != sdk.SourceKind("stub") || string(doc.Body) != "# Runbook" {
		t.Fatalf("Fetch() = (%+v, %v)", doc, err)
	}

	acl, err := src.FetchACL(ctx, "doc-1")
	if err != nil || len(acl.ACL) != 2 || acl.Classification != "restricted" {
		t.Fatalf("FetchACL() = (%+v, %v)", acl, err)
	}

	delta, err := src.DeltaList(ctx, "resume-1")
	if err != nil || len(delta.Changes) != 1 || delta.Changes[0].ChangeKind != sdk.ChangeACL || delta.ResumeToken != "resume-2" {
		t.Fatalf("DeltaList() = (%+v, %v)", delta, err)
	}

	pageCases := []struct {
		name         string
		maxItems     int
		maxBytes     int
		wantComplete bool
		wantNext     string
	}{
		{"bounded_by_items", 1, 0, true, "next-cursor"},
		{"cut_off_by_bytes", 0, 4, false, ""},
		{"unbounded_complete", 0, 0, true, ""},
	}
	for _, tc := range pageCases {
		t.Run(tc.name, func(t *testing.T) {
			pageRefs, pageNext, complete, err := src.ListPage(ctx, "", tc.maxItems, tc.maxBytes)
			if err != nil {
				t.Fatalf("ListPage: %v", err)
			}
			if len(pageRefs) != 1 || pageNext != tc.wantNext || complete != tc.wantComplete {
				t.Errorf("ListPage() = (len=%d, next=%q, complete=%v), want (1, %q, %v)",
					len(pageRefs), pageNext, complete, tc.wantNext, tc.wantComplete)
			}
		})
	}

	if err := src.Close(ctx); err != nil || !src.closed {
		t.Fatalf("Close() = %v, closed=%v", err, src.closed)
	}
}
