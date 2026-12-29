// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

// A listed file that the system does not let the engine read is a document whose readers are
// unknown, not a failure of the whole source: the host withholds the copy it has.
func TestAFileTheSystemRefusesHasUnknownReaders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode 000 file")
	}
	dir := t.TempDir()
	put(t, dir, "plan.md", "the plan")
	s := openDir(t, dir)
	if err := os.Chmod(filepath.Join(dir, "plan.md"), 0); err != nil {
		t.Fatal(err)
	}
	doc, err := s.Fetch(context.Background(), "plan.md")
	if !errors.As(err, new(contentsource.LabelsUnknown)) || !errors.Is(err, os.ErrPermission) || !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("a refused file: err = %v, want a LabelsUnknown that says why", err)
	}
	if doc.Body != "" || doc.Source != SourceFilesystem || doc.DocID != "plan.md" {
		t.Errorf("a refused file: %+v, want only the document's name", doc)
	}
	_, err = s.Fetch(context.Background(), "absent.md")
	if err == nil || errors.As(err, new(contentsource.LabelsUnknown)) {
		t.Errorf("an absent file: err = %v, want an error that withholds nothing", err)
	}
}
