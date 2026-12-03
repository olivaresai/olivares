// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A document a message names is converted for the session, and the Markdown is written
// beside it, by the engine. The folder is judged first; once its name leads to
// another folder, nothing of that folder is read into the message and nothing is written
// there.
func TestADocumentMentionIsConvertedInTheFolderThatWasJudged(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	folders := map[string]string{"b": "the session's own", "other": "another person's"}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range folders {
		if err := os.MkdirAll(filepath.Join(parent, name, "docs"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, name, "docs", "a.pdf"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	folder, other := filepath.Join(parent, "b"), filepath.Join(parent, "other")
	ref := registerTestWorkspace(t, m, tenant, folder)
	m.UseDocumentConverter(func(_ context.Context, _ string, data []byte) ([]byte, error) {
		return append([]byte("converted: "), data...), nil
	})
	rec := model.Record{colRunRef: "run-document", colWorkspaceRef: ref, colRunWorkspacePath: folder}
	ws, err := m.resolveWorkspace(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()

	back := swapFolderName(t, folder, other)
	suffix, err := m.convertDocumentMention(ctx, tenant, rec, ws, folder, "docs/a.pdf", 1<<20)
	back()
	if err == nil || strings.Contains(suffix, folders["other"]) {
		t.Errorf("after the folder's name was swapped the conversion answered %q, %v: want a refusal and nothing of the other folder", suffix, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(other, "docs")); len(entries) != 1 {
		t.Errorf("the other folder's docs hold %d entries, want only its own a.pdf: the Markdown was written there", len(entries))
	}

	suffix, err = m.convertDocumentMention(ctx, tenant, rec, ws, folder, "docs/a.pdf", 1<<20)
	if err != nil || !strings.Contains(suffix, folders["b"]) {
		t.Fatalf("with the name at rest the conversion = %q, %v, want the session's own document", suffix, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(folder, "docs")); len(entries) != 2 {
		t.Errorf("the session's docs hold %d entries, want a.pdf and its Markdown", len(entries))
	}
}
