// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScopeGitLabRepoAndNumericIDP51(t *testing.T) {
	if numericID("") || numericID("12a3") || numericID("-5") {
		t.Fatal("expected non-digits to return false from numericID")
	}
	if !numericID("0") || !numericID("42019") {
		t.Fatal("expected all-digit strings to return true from numericID")
	}

	valid := []struct {
		group string
		repo  string
	}{
		{"acme", "acme/app"},
		{"acme", "acme/sub/service"},
		{"acme/platform", "acme/platform/core"},
	}
	for _, tc := range valid {
		if err := scopeGitLabRepo(tc.group, tc.repo); err != nil {
			t.Errorf("scopeGitLabRepo(%q, %q) = %v, want nil", tc.group, tc.repo, err)
		}
	}

	invalid := []struct {
		group string
		repo  string
	}{
		{"", "acme/app"},
		{"acme", "other/app"},
		{"acme", "acme/"},
		{"acme", "acme/./app"},
		{"acme", "acme/../app"},
		{"acme", "acme/12345"},
		{"acme", "acme/sub//app"},
	}
	for _, tc := range invalid {
		if err := scopeGitLabRepo(tc.group, tc.repo); !errors.Is(err, ErrUnknownRef) {
			t.Errorf("scopeGitLabRepo(%q, %q) = %v, want ErrUnknownRef", tc.group, tc.repo, err)
		}
	}
}

func TestClassifyGitLabDiffAndSplitUnifiedHunksP51(t *testing.T) {
	if got := splitUnifiedHunks(""); got != nil {
		t.Fatalf("splitUnifiedHunks(empty) = %#v, want nil", got)
	}
	patch := "@@ -1,2 +1,2 @@\n-old\n+new\n@@ -10,1 +10,1 @@\n-a\n+b"
	hunks := splitUnifiedHunks(patch)
	if len(hunks) != 2 || !strings.HasPrefix(hunks[0], "@@ -1,2") || !strings.HasPrefix(hunks[1], "@@ -10,1") {
		t.Fatalf("splitUnifiedHunks = %#v, want 2 hunks", hunks)
	}

	pureRename := classifyGitLabDiff(glCompareDiff{
		OldPath:     "old.go",
		NewPath:     "new.go",
		RenamedFile: true,
	}, "new.go", "renamed")
	if pureRename.Binary || pureRename.Truncated || pureRename.PreviousPath != "old.go" || len(pureRename.Hunks) != 0 {
		t.Fatalf("unexpected pure rename classification: %+v", pureRename)
	}

	tooLargeText := classifyGitLabDiff(glCompareDiff{
		NewPath:  "big.go",
		Diff:     "@@ -1 +1 @@\n+line",
		TooLarge: true,
	}, "big.go", "modified")
	if !tooLargeText.Truncated || tooLargeText.Binary || len(tooLargeText.Hunks) != 1 {
		t.Fatalf("unexpected too_large text classification: %+v", tooLargeText)
	}

	tooLargeBin := classifyGitLabDiff(glCompareDiff{
		NewPath:  "big.bin",
		Diff:     "Binary files a/big.bin and b/big.bin differ",
		TooLarge: true,
	}, "big.bin", "modified")
	if !tooLargeBin.Truncated || len(tooLargeBin.Hunks) != 0 {
		t.Fatalf("unexpected too_large binary classification: %+v", tooLargeBin)
	}

	binDiff := classifyGitLabDiff(glCompareDiff{
		NewPath: "img.png",
		Diff:    "Binary files /dev/null and b/img.png differ",
		NewFile: true,
	}, "img.png", "added")
	if !binDiff.Binary {
		t.Fatalf("expected binary flag for Binary files diff: %+v", binDiff)
	}

	emptyDeleted := classifyGitLabDiff(glCompareDiff{
		OldPath:     "gone.txt",
		DeletedFile: true,
	}, "gone.txt", "removed")
	if emptyDeleted.Binary {
		t.Fatalf("deleted file with empty diff should not be marked binary: %+v", emptyDeleted)
	}
}

func TestApplyDiffBoundsAndCutAtBoundP51(t *testing.T) {
	if got := cutAtBound("abc", 0); got != "" {
		t.Fatalf("cutAtBound(remain=0) = %q, want empty", got)
	}
	if got := cutAtBound("abc", 10); got != "abc" {
		t.Fatalf("cutAtBound(fits) = %q, want abc", got)
	}
	if got := cutAtBound("line1\nline2\nline3", 8); got != "line1\n" {
		t.Fatalf("cutAtBound(newline) = %q, want line1\\n", got)
	}
	// Multi-byte UTF-8 rune (U+00E9 is 2 bytes): cutting mid-rune must stay valid UTF-8.
	utfCut := cutAtBound("a\u00e9\u00e9", 2)
	if !utf8.ValidString(utfCut) || utfCut != "a" {
		t.Fatalf("cutAtBound(utf8) = %q, want valid UTF-8 prefix \"a\"", utfCut)
	}

	many := make([]DiffFile, maxDiffFiles+3)
	for i := range many {
		many[i] = DiffFile{Path: "f.go", Status: "modified", Hunks: []string{"@@ -1 +1 @@\n+x"}}
	}
	bounded, truncated := applyDiffBounds(many)
	if !truncated || len(bounded) != maxDiffFiles {
		t.Fatalf("applyDiffBounds(files) = (len=%d, trunc=%v), want (%d, true)", len(bounded), truncated, maxDiffFiles)
	}

	bigHunk := strings.Repeat("a", maxDiffBytes+64)
	byteBounded, byteTrunc := applyDiffBounds([]DiffFile{
		{Path: "large.txt", Status: "modified", Hunks: []string{bigHunk}},
	})
	if !byteTrunc || len(byteBounded) != 1 || !byteBounded[0].Truncated || len(byteBounded[0].Hunks[0]) != maxDiffBytes {
		t.Fatalf("applyDiffBounds(bytes) did not truncate cleanly: trunc=%v file=%+v", byteTrunc, byteBounded)
	}
}

func TestParseGitLabCompareAndCapReaderP51(t *testing.T) {
	if _, err := parseGitLabCompare(strings.NewReader(`[]`)); !errors.Is(err, ErrUpstream) {
		t.Fatalf("non-object compare JSON = %v, want ErrUpstream", err)
	}

	nullDiffs, err := parseGitLabCompare(strings.NewReader(`{"diffs":null,"compare_timeout":true,"extra":{"nested":[1,2,3]}}`))
	if err != nil {
		t.Fatalf("parseGitLabCompare(null diffs) error = %v", err)
	}
	if !nullDiffs.Truncated || len(nullDiffs.Files) != 0 {
		t.Fatalf("unexpected null diffs result: %+v", nullDiffs)
	}

	payload := `{
		"commit": {"id": "abc", "nested": [true, null, "x"]},
		"diffs": [
			{"old_path": "", "new_path": "a.go", "diff": "@@ -0,0 +1 @@\n+hi", "new_file": true},
			{"old_path": "b.go", "new_path": "", "diff": "", "deleted_file": true},
			{"old_path": "c.go", "new_path": "d.go", "diff": "", "renamed_file": true}
		]
	}`
	res, err := parseGitLabCompare(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("parseGitLabCompare error = %v", err)
	}
	wantStatuses := []string{"added", "removed", "renamed"}
	var gotStatuses []string
	for _, f := range res.Files {
		gotStatuses = append(gotStatuses, f.Status)
	}
	if !reflect.DeepEqual(gotStatuses, wantStatuses) {
		t.Fatalf("statuses = %v, want %v", gotStatuses, wantStatuses)
	}

	cr := &capReader{r: strings.NewReader("0123456789"), max: 5}
	buf, err := io.ReadAll(cr)
	if !errors.Is(err, errReadCap) {
		t.Fatalf("capReader error = %v, want errReadCap (read=%q)", err, string(buf))
	}
	if !errors.Is(mapReadErr(err), ErrDiffTooLarge) {
		t.Fatalf("mapReadErr(errReadCap) = %v, want ErrDiffTooLarge", mapReadErr(err))
	}
	if !errors.Is(mapReadErr(io.ErrUnexpectedEOF), ErrUpstream) {
		t.Fatalf("mapReadErr(other) = %v, want ErrUpstream", mapReadErr(io.ErrUnexpectedEOF))
	}
}
