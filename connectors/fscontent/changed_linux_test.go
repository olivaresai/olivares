// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// The listing tells a restricted file apart from the one before: who may read it is part
// of what the knowledge base keeps. A chmod does not move the modification time.
func TestTheListingMovesWhenPermissionsChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.md")
	if err := os.WriteFile(path, []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed := func() time.Time {
		t.Helper()
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"root": dir}}); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close(context.Background()) }()
		refs, _, err := s.List(context.Background(), "")
		if err != nil || len(refs) != 1 {
			t.Fatalf("list = %v, %v", refs, err)
		}
		return refs[0].ModifiedAt
	}
	before := listed()
	if again := listed(); !again.Equal(before) {
		t.Fatalf("an untouched file moved from %v to %v", before, again)
	}
	time.Sleep(20 * time.Millisecond)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if after := listed(); !after.After(before) {
		t.Fatalf("listed %v after the chmod, %v before", after, before)
	}
}
