// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

// asked is a live source with one document, and what it answers about its permissions.
type asked struct {
	contentsource.LiveSource
	doc contentsource.Document
	acl contentsource.ACLResult
	err error
}

func (a asked) Fetch(context.Context, string) (contentsource.Document, error) { return a.doc, nil }
func (a asked) FetchACL(context.Context, string) (contentsource.ACLResult, error) {
	return a.acl, a.err
}

func TestFetchWithPermissions(t *testing.T) {
	refused := errors.New("HTTP 403")
	for name, c := range map[string]struct {
		src    asked
		acl    []string
		denied error
	}{
		"in the document": {asked{doc: contentsource.Document{ACL: []string{"group:a"}}, err: refused}, []string{"group:a"}, nil},
		"asked apart":     {asked{acl: contentsource.ACLResult{ACL: []string{"group:b"}}}, []string{"group:b"}, nil},
		"none to give":    {asked{}, nil, nil},
		"an export":       {asked{err: contentsource.ErrNoPermissions}, nil, nil},
		"not answered":    {asked{err: refused}, []string{contentsource.NoReader}, refused},
	} {
		t.Run(name, func(t *testing.T) {
			doc, denied, err := contentsource.FetchWithPermissions(context.Background(), c.src, "d")
			if err != nil || !errors.Is(denied, c.denied) || !slices.Equal(doc.ACL, c.acl) {
				t.Fatalf("acl %v, denied %v, err %v; want %v, %v", doc.ACL, denied, err, c.acl, c.denied)
			}
		})
	}
}

type answered int

func (answered) Error() string         { return "answered" }
func (a answered) UpstreamStatus() int { return int(a) }

// Only an answer about the one document is a refusal. What the source could answer about every
// document is not.
func TestRefused(t *testing.T) {
	for status, want := range map[int]bool{0: false, 400: false, 401: false, 403: true, 404: true, 410: true, 429: false, 500: false, 503: false} {
		public := &contentsource.PublicError{Text: "no", Status: status}
		for _, err := range []error{answered(status), public, contentsource.ReadersUnknown{Err: fmt.Errorf("acl: %w", public)}} {
			if got := contentsource.Refused(err); got != want {
				t.Errorf("HTTP %d as %T: Refused = %v, want %v", status, err, got, want)
			}
		}
	}
	if contentsource.Refused(errors.New("HTTP 404")) || contentsource.Refused(nil) {
		t.Error("an error without a status is not a refusal")
	}
}

// A sync that is stopped did not learn that nobody may read the document.
func TestFetchWithPermissionsWhenStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := contentsource.FetchWithPermissions(ctx, asked{err: context.Canceled}, "d"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
}

// A host that decides by itself who reads does not need the source's permissions, but a label
// that was not read may be what keeps the document from a reader.
func TestWithReaders(t *testing.T) {
	refused := errors.New("HTTP 403")
	for name, c := range map[string]struct {
		err    error
		acl    []string
		denied error
	}{
		"all was read":           {nil, nil, nil},
		"the readers were not":   {contentsource.ReadersUnknown{Err: refused}, nil, nil},
		"wrapped":                {fmt.Errorf("source docs: %w", contentsource.ReadersUnknown{Err: refused}), nil, nil},
		"the labels were not":    {refused, []string{contentsource.NoReader}, refused},
		"an export has none":     {contentsource.ErrNoPermissions, nil, nil},
		"nor does a marked call": {marked(contentsource.ErrNoPermissions), nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			acl := contentsource.ACLResult{ACL: []string{"group:theirs"}, ExternalLabels: []string{"secret"}}
			if c.denied != nil || errors.Is(c.err, contentsource.ErrNoPermissions) {
				acl = contentsource.ACLResult{}
			}
			doc, denied, err := contentsource.FetchWithPermissions(context.Background(), ownReaders{asked{acl: acl, err: c.err}}, "d")
			if err != nil || !errors.Is(denied, c.denied) || !slices.Equal(doc.ACL, c.acl) || !slices.Equal(doc.ExternalLabels, acl.ExternalLabels) {
				t.Fatalf("acl %v, labels %v, denied %v, err %v; want %v, %v, %v", doc.ACL, doc.ExternalLabels, denied, err, c.acl, acl.ExternalLabels, c.denied)
			}
		})
	}
}

// ownReaders is a host's wrapper of a source, for documents whose readers it decides.
type ownReaders struct{ contentsource.LiveSource }

func (s ownReaders) FetchACL(ctx context.Context, id string) (contentsource.ACLResult, error) {
	res, err := s.LiveSource.FetchACL(ctx, id)
	return contentsource.WithReaders(nil, res, err)
}

func marked(err error) error {
	contentsource.OnlyReaders(&err)
	return err
}

// The labels that came with unknown readers are stored with the document.
func TestFetchWithPermissionsKeepsTheLabels(t *testing.T) {
	unread := contentsource.ReadersUnknown{Err: errors.New("HTTP 403")}
	src := asked{acl: contentsource.ACLResult{ExternalLabels: []string{"secret"}, Classification: "confidential"}, err: unread}
	doc, denied, err := contentsource.FetchWithPermissions(context.Background(), src, "d")
	if err != nil || !errors.Is(denied, unread) || !slices.Equal(doc.ACL, []string{contentsource.NoReader}) ||
		!slices.Equal(doc.ExternalLabels, []string{"secret"}) || doc.Classification != "confidential" {
		t.Fatalf("%+v, denied %v, err %v", doc, denied, err)
	}
}
