// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

// Name is the connector's globally unique identifier.
const Name = "olivares.fs-content"

// listPageSize is how many DocRefs one List page returns.
const listPageSize = 100

// ErrDocumentNotFound is returned by Fetch for a file the folder does not hold: an id the
// last walk did not index, or a file deleted since. It is a skip: one file that went away
// between the listing and its read never fails the whole sync, and the next listing no
// longer names it.
var ErrDocumentNotFound = fmt.Errorf("fscontent: document not found: %w", contentsource.ErrSkipDocument)

// errClosed is not a skip: a source closed under a running sync says nothing about its files.
var errClosed = errors.New("fscontent: the source is closed")

// Source is the filesystem knowledge content source. The zero value is not usable;
// call New. It holds a confined os.Root over the configured directory and the index of
// its last walk (metadata only — bodies are read lazily at Fetch). Every listing starts
// with a new walk, so a sync sees the files added, edited and deleted since the last one.
type Source struct {
	sc        *sourceConfig
	extractor contentsource.RichDocExtractor

	walking sync.Mutex   // one walk at a time, so the index only moves forward
	mu      sync.RWMutex // guards the fields below; held for reading while a file is read
	root    *os.Root
	index   []fileEntry // sorted by rel
	byRel   map[string]fileEntry
	stats   walkStats
}

var (
	_ contentsource.Source               = (*Source)(nil)
	_ contentsource.PagedSource          = (*Source)(nil)
	_ contentsource.CompletenessReporter = (*Source)(nil)
)

// Option configures a Source at construction.
type Option func(*Source)

// WithExtractor injects the sandboxed rich-document extractor the engine provides.
// With it set, the connector ingests OOXML files (DOCX/PPTX/XLSX) by handing their
// bytes to the out-of-process extractor; without it, rich documents are skipped and
// counted (the connectors module must never build the extractor itself — it lives in
// the AGPL engine, which owns the plugin-confinement sandbox). A nil extractor is
// ignored, so the option is always safe to pass.
func WithExtractor(ext contentsource.RichDocExtractor) Option {
	return func(s *Source) {
		if ext != nil {
			s.extractor = ext
		}
	}
}

// New returns a filesystem content source.
func New(opts ...Option) *Source {
	s := &Source{}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Descriptor returns the connector's self-description and configuration schema.
func (s *Source) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name:        Name,
		Version:     "0.1.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeContentSource,
		Title:       "File server (local / NFS / SMB content)",
		Surfaces:    []string{"knowledge.document"},
		Description: "Ingests files from a directory tree as governed knowledge documents (read confined to the root by construction — symlink-escape and traversal refused — with POSIX owner/group/ACL mapped to Document ACLs and xattr classification). Distinct from the filelog log SINK.",
		ConfigFields: []sdk.ConfigField{
			{Key: fMode, Type: sdk.FieldString, Default: "live", Description: "\"live\" (default; reads the real tree) or \"export\" (declared; a snapshot is never presented as live)"},
			{Key: fRoot, Type: sdk.FieldString, Description: "the directory tree to ingest (a local path or an NFS/SMB mount). All access is confined to this root."},
			{Key: fInclude, Type: sdk.FieldString, Description: "comma-separated globs (relative to root or basename) to include; empty = everything"},
			{Key: fExclude, Type: sdk.FieldString, Description: "comma-separated globs to exclude"},
			{Key: fMaxFileBytes, Type: sdk.FieldString, Default: "1048576", Description: "per-file body cap in bytes (larger files are truncated and marked); hard-capped at 1 MiB"},
			{Key: fMaxFiles, Type: sdk.FieldString, Default: "100000", Description: "maximum files the walk ingests (I/O budget for a large mount)"},
			{Key: fMaxTotalBytes, Type: sdk.FieldString, Default: "1073741824", Description: "total read-budget in bytes for a full walk"},
			{Key: fTextOnly, Type: sdk.FieldBool, Default: "true", Description: "ingest only text/document extensions; binaries are skipped and counted"},
			{Key: fMapPOSIXACL, Type: sdk.FieldBool, Default: "true", Description: "map POSIX owner/group + POSIX.1e ACL entries to Document ACLs"},
			{Key: fClassifyDef, Type: sdk.FieldString, Description: "default classification label for every file (an xattr overrides it per file)"},
			{Key: fClassXattr, Type: sdk.FieldString, Default: "user.classification", Description: "xattr read as a per-file classification label"},
			{Key: fLabelsXattr, Type: sdk.FieldString, Default: "user.olivares.labels", Description: "xattr read as comma-separated external sensitivity labels for retrieval DLP"},
			{Key: fUserPrefix, Type: sdk.FieldString, Default: "user:", Description: "prefix for a user principal reference in the mapped ACL"},
			{Key: fGroupPrefix, Type: sdk.FieldString, Default: "group:", Description: "prefix for a group principal reference in the mapped ACL"},
			{Key: fSpaceRef, Type: sdk.FieldString, Description: "logical container label for provenance (defaults to file:<root>)"},
		},
	}
}

// Kind declares this source ingests knowledge documents.
func (s *Source) Kind() contentsource.ContentClass { return contentsource.ClassDocument }

// Open validates configuration and opens the confined root; the files are read by each
// listing. A source with no root opens as an EMPTY source (declared offline), never a
// hard failure.
func (s *Source) Open(_ context.Context, cfg sdk.Config) error {
	sc, err := parseConfig(cfg)
	if err != nil {
		return err
	}
	// Rich-document extraction is enabled iff the engine injected an extractor. The
	// walk uses this to decide whether OOXML files are indexed at all (otherwise they
	// remain a counted binary skip, as before this connector could extract them).
	sc.extractor = s.extractor
	sc.extractRichDocs = s.extractor != nil
	s.sc = &sc
	if sc.root == "" {
		return nil
	}
	root, err := openRoot(sc.root)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.root = root
	s.mu.Unlock()
	return nil
}

func openRoot(path string) (*os.Root, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("fscontent: cannot stat root %q: %w", path, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("fscontent: root %q is not a directory", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("fscontent: cannot open root %q: %w", path, err)
	}
	return root, nil
}

// rescan walks the folder as it is now and replaces the index. A root that is missing or
// cannot be opened is an error, never an empty folder: an outage is not a deletion.
func (s *Source) rescan() error {
	if s.sc == nil || s.sc.root == "" {
		return nil // opened with no root: an empty source
	}
	s.walking.Lock()
	defer s.walking.Unlock()
	root, err := s.currentRoot()
	if err != nil {
		return err
	}
	entries, stats, err := walk(root, s.sc)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	byRel := make(map[string]fileEntry, len(entries))
	for _, e := range entries {
		byRel[e.rel] = e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return errClosed
	}
	s.index, s.byRel, s.stats = entries, byRel, stats
	return nil
}

// currentRoot is the confined root of the configured path. The open one keeps naming the
// directory it was opened on, so a folder that was replaced or mounted again since is
// opened again.
func (s *Source) currentRoot() (*os.Root, error) {
	s.mu.RLock()
	root := s.root
	s.mu.RUnlock()
	if root == nil {
		return nil, errClosed
	}
	now, err := os.Stat(s.sc.root)
	if err != nil {
		return nil, fmt.Errorf("fscontent: cannot stat root %q: %w", s.sc.root, err)
	}
	if was, err := root.Stat("."); err == nil && os.SameFile(was, now) {
		return root, nil
	}
	fresh, err := openRoot(s.sc.root)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil { // closed meanwhile
		_ = fresh.Close()
		return nil, errClosed
	}
	_ = s.root.Close()
	s.root = fresh
	return fresh, nil
}

// List returns one page of the folder's files; the first page walks the folder again.
func (s *Source) List(ctx context.Context, cursor string) ([]contentsource.DocRef, string, error) {
	refs, next, _, err := s.ListPage(ctx, cursor, 0, 0)
	return refs, next, err
}

// cursorPrefix marks a cursor of this source: the path of the last file returned. A page
// resumes after that path in the index of the latest walk, so a walk started meanwhile by
// another sync never makes this one miss a file that is still there.
const cursorPrefix = "after:"

// ListPage is List bounded by the host's ceilings. complete is the verdict of the walk the
// page was read from, so overlapping syncs do not answer for each other.
func (s *Source) ListPage(ctx context.Context, cursor string, maxItems, maxBytes int) ([]contentsource.DocRef, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}
	after, resumed := strings.CutPrefix(cursor, cursorPrefix)
	switch {
	case cursor == "":
		if err := s.rescan(); err != nil {
			return nil, "", false, err
		}
	case !resumed:
		return nil, "", false, fmt.Errorf("fscontent: invalid cursor %q", cursor)
	}
	if maxItems <= 0 {
		maxItems = listPageSize
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	start := 0
	if resumed {
		start = sort.Search(len(s.index), func(i int) bool { return s.index[i].rel > after })
	}
	var (
		refs []contentsource.DocRef
		size int
	)
	for _, e := range s.index[start:] {
		size += 2*len(e.rel) + len(e.title) + len(e.contentType) // the id, the cursor and the labels
		if len(refs) == maxItems || (maxBytes > 0 && size > maxBytes && len(refs) > 0) {
			return refs, cursorPrefix + refs[len(refs)-1].DocID, s.stats.complete(), nil
		}
		refs = append(refs, contentsource.DocRef{
			DocID:       e.rel,
			Title:       e.title,
			ContentType: e.contentType,
			ModifiedAt:  e.changed,
		})
	}
	return refs, "", s.stats.complete(), nil
}

// Fetch reads one indexed file's body confined to the root and returns its governed
// Document. Even a hostile docID is safe: os.Root refuses to open anything outside the
// root, so a traversal / symlink-escape id cannot read a foreign file.
func (s *Source) Fetch(ctx context.Context, docID string) (contentsource.Document, error) {
	if err := ctx.Err(); err != nil {
		return contentsource.Document{}, err
	}
	s.mu.RLock()
	walked := s.byRel != nil
	s.mu.RUnlock()
	if !walked {
		if err := s.rescan(); err != nil {
			return contentsource.Document{}, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	fe, ok := s.byRel[docID]
	switch {
	case s.root == nil && s.sc != nil && s.sc.root != "":
		return contentsource.Document{}, errClosed
	case !ok || s.root == nil:
		return contentsource.Document{}, ErrDocumentNotFound
	}
	doc, err := readDocument(ctx, s.root, s.sc, fe)
	if errors.Is(err, os.ErrNotExist) {
		return contentsource.Document{}, ErrDocumentNotFound
	}
	return doc, err
}

// ListingComplete reports whether the last walk enumerated the whole tree (no I/O
// budget cut-off and no swallowed read error). It is the contentsource.
// CompletenessReporter capability: when false, the knowledge module must NOT
// orphan-delete against this source's listing, because an absent document may be one
// the walk failed to reach (a transient NFS/SMB error) rather than one truly removed —
// deleting it would destroy data on a source blip. An unopened / rootless source is
// trivially complete (it lists nothing and deletes nothing).
func (s *Source) ListingComplete() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stats.complete()
}

// Close releases the confined root, after the file being read now.
func (s *Source) Close(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root != nil {
		err := s.root.Close()
		s.root = nil
		return err
	}
	return nil
}
