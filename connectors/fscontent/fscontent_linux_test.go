// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package fscontent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

// TestPOSIXOwnerGroupACL proves owner/group/mode are mapped: a readable file owned by
// the test's uid/gid yields a Document ACL with a user principal and mode/owner attrs.
func TestPOSIXOwnerGroupACL(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hi"), 0o640); err != nil {
		t.Fatal(err)
	}
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: root}}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	doc, err := s.Fetch(context.Background(), "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	hasUser := false
	for _, ref := range doc.ACL {
		if strings.HasPrefix(ref, "user:") {
			hasUser = true
		}
	}
	if !hasUser {
		t.Errorf("expected a user: principal in the mapped ACL, got %v", doc.ACL)
	}
	// 0640 is group-readable → the group is a mapped principal too.
	hasGroup := false
	for _, ref := range doc.ACL {
		if strings.HasPrefix(ref, "group:") {
			hasGroup = true
		}
	}
	if !hasGroup {
		t.Errorf("a group-readable file should map its group, got %v", doc.ACL)
	}
	if doc.Attributes["mode"] == "" || doc.Attributes["owner"] == "" {
		t.Errorf("owner/mode provenance missing: %v", doc.Attributes)
	}
}

// TestXattrClassificationAndLabels proves the per-file classification xattr and the
// external-labels xattr are read. Skipped when the filesystem does not support user
// xattrs (e.g. some tmpfs), rather than failing.
func TestXattrClassificationAndLabels(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "doc.txt")
	if err := os.WriteFile(path, []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.classification", []byte("confidential"), 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}
	if err := unix.Setxattr(path, "user.olivares.labels", []byte("pii,secret"), 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: root}}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	doc, err := s.Fetch(context.Background(), "doc.txt")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Classification != "confidential" {
		t.Errorf("classification = %q, want confidential", doc.Classification)
	}
	if len(doc.ExternalLabels) != 2 || doc.ExternalLabels[0] != "pii" {
		t.Errorf("external labels = %v, want [pii secret]", doc.ExternalLabels)
	}
}

// A label that the kernel does not give is not a label the file lacks: the default would open
// what the file itself may restrict. The kernel refuses a name of more than 255 bytes for any
// file, which needs no special filesystem or account.
func TestALabelThatCannotBeReadIsNotAbsent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "plan.txt"), []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused := "user." + strings.Repeat("a", 300)
	for _, tc := range []struct {
		setting, value string
		unread         bool
	}{{fClassXattr, refused, true}, {fLabelsXattr, refused, true}, {fClassXattr, "user.absent", false}, {fLabelsXattr, "user.absent", false}} {
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: root, fClassifyDef: "public", tc.setting: tc.value}}); err != nil {
			t.Fatal(err)
		}
		doc, err := s.Fetch(context.Background(), "plan.txt")
		_ = s.Close(context.Background())
		if !tc.unread {
			if err != nil || doc.Classification != "public" || doc.Body != "body" {
				t.Errorf("%s absent = %+v, %v; want the default", tc.setting, doc, err)
			}
			continue
		}
		if !errors.As(err, new(contentsource.LabelsUnknown)) || !errors.Is(err, contentsource.ErrSkipDocument) || !strings.Contains(err.Error(), tc.value) {
			t.Errorf("%s refused: err = %v, want a LabelsUnknown that names it", tc.setting, err)
		}
		if doc.Body != "" || doc.Source != SourceFilesystem || doc.DocID != "plan.txt" {
			t.Errorf("%s refused: %+v, want only the document's name", tc.setting, doc)
		}
	}
}
