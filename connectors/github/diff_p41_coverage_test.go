// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScopeGitHubRepoAndMapStatusP41(t *testing.T) {
	if err := scopeGitHubRepo("AcmeOrg", "acmeorg/service-api"); err != nil {
		t.Errorf("case-insensitive org match failed: %v", err)
	}
	for _, bad := range []string{"", "acmeorg", "acmeorg/a/b", "/repo", "acmeorg/", "./repo", "acmeorg/..", "otherorg/repo"} {
		if err := scopeGitHubRepo("acmeorg", bad); !errors.Is(err, ErrUnknownRef) {
			t.Errorf("scopeGitHubRepo(acmeorg, %q) = %v, want ErrUnknownRef", bad, err)
		}
	}

	// mapDiffStatus: rate limit (429 and 403 with X-RateLimit-Remaining: 0).
	h403 := http.Header{}
	h403.Set("X-RateLimit-Remaining", "0")
	h403.Set("Retry-After", "30")
	for _, resp := range []*http.Response{
		{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": []string{"60"}}},
		{StatusCode: http.StatusForbidden, Header: h403},
	} {
		err := mapDiffStatus(resp)
		var rle *rateLimitError
		if !errors.As(err, &rle) || rle.RetryAfter() == "" {
			t.Errorf("status %d -> %v, want *rateLimitError with RetryAfter", resp.StatusCode, err)
		}
	}

	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}}); !errors.Is(err, ErrUnknownRef) {
		t.Errorf("404 -> %v, want ErrUnknownRef", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}}); !errors.Is(err, ErrForbidden) {
		t.Errorf("401 -> %v, want ErrForbidden", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusForbidden, Header: http.Header{}}); !errors.Is(err, ErrForbidden) {
		t.Errorf("403 -> %v, want ErrForbidden", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}}); !errors.Is(err, ErrUpstream) {
		t.Errorf("502 -> %v, want ErrUpstream", err)
	}

	if err := mapReadErr(errReadCap); !errors.Is(err, ErrDiffTooLarge) {
		t.Errorf("mapReadErr(errReadCap) = %v, want ErrDiffTooLarge", err)
	}
	if err := mapReadErr(io.ErrUnexpectedEOF); !errors.Is(err, ErrUpstream) {
		t.Errorf("mapReadErr(other) = %v, want ErrUpstream", err)
	}
}

func TestClassifyGitHubFileAndSplitUnifiedHunksP41(t *testing.T) {
	if got := splitUnifiedHunks(""); got != nil {
		t.Errorf("splitUnifiedHunks('') = %v, want nil", got)
	}
	patch := "@@ -1,2 +1,2 @@\n-old\n+new\n@@ -10,1 +10,2 @@\n ctx\n+added"
	hunks := splitUnifiedHunks(patch)
	wantHunks := []string{
		"@@ -1,2 +1,2 @@\n-old\n+new",
		"@@ -10,1 +10,2 @@\n ctx\n+added",
	}
	if !reflect.DeepEqual(hunks, wantHunks) {
		t.Fatalf("splitUnifiedHunks = %#v, want %#v", hunks, wantHunks)
	}

	// File with patch gets split hunks.
	p := patch
	dfPatch := classifyGitHubFile(ghCompareFile{Filename: "a.go", Status: "modified", Patch: &p})
	if len(dfPatch.Hunks) != 2 || dfPatch.Binary || dfPatch.Truncated {
		t.Errorf("patched file = %+v", dfPatch)
	}

	// Pure rename (0 changes, no patch) is neither binary nor truncated.
	dfRename := classifyGitHubFile(ghCompareFile{Filename: "b.go", PreviousFilename: "a.go", Status: "renamed", Changes: 0})
	if dfRename.Binary || dfRename.Truncated || dfRename.PreviousPath != "a.go" {
		t.Errorf("pure rename = %+v", dfRename)
	}

	// Missing patch with additions/deletions is marked Truncated.
	dfTrunc := classifyGitHubFile(ghCompareFile{Filename: "big.go", Status: "modified", Additions: 500})
	if !dfTrunc.Truncated || dfTrunc.Binary {
		t.Errorf("missing patch with additions = %+v", dfTrunc)
	}

	// Removed file with no patch and 0 line counts is not marked binary.
	dfRemoved := classifyGitHubFile(ghCompareFile{Filename: "gone.bin", Status: "removed"})
	if dfRemoved.Binary || dfRemoved.Truncated {
		t.Errorf("removed file = %+v", dfRemoved)
	}

	// Added/modified file with no patch and 0 line counts is marked Binary.
	dfBin := classifyGitHubFile(ghCompareFile{Filename: "logo.png", Status: "added"})
	if !dfBin.Binary || dfBin.Truncated {
		t.Errorf("binary file = %+v", dfBin)
	}
}

func TestCutAtBoundAndApplyDiffBoundsP41(t *testing.T) {
	if got := cutAtBound("abc", 0); got != "" {
		t.Errorf("cutAtBound remain=0 -> %q", got)
	}
	if got := cutAtBound("abc", 10); got != "abc" {
		t.Errorf("cutAtBound fits -> %q", got)
	}
	if got := cutAtBound("line1\nline2\nline3", 9); got != "line1\n" {
		t.Errorf("cutAtBound newline -> %q, want %q", got, "line1\n")
	}
	// Multi-byte UTF-8 rune (U+00E9 is 2 bytes: 0xc3 0xa9) must not be split.
	multi := "ab\u00e9cd"
	gotUTF8 := cutAtBound(multi, 3)
	if !utf8.ValidString(gotUTF8) || gotUTF8 != "ab" {
		t.Errorf("cutAtBound UTF-8 = %q (valid=%v), want %q", gotUTF8, utf8.ValidString(gotUTF8), "ab")
	}

	// Exceeding maxDiffFiles truncates file list.
	many := make([]DiffFile, maxDiffFiles+5)
	for i := range many {
		many[i] = DiffFile{Path: "f.go", Status: "modified"}
	}
	outFiles, trunc := applyDiffBounds(many)
	if !trunc || len(outFiles) != maxDiffFiles {
		t.Fatalf("applyDiffBounds file cap: len=%d trunc=%v, want (%d, true)", len(outFiles), trunc, maxDiffFiles)
	}

	// Exceeding maxDiffBytes truncates hunks and marks both file and diff truncated.
	bigHunk := strings.Repeat("a", maxDiffBytes+100)
	outBytes, truncBytes := applyDiffBounds([]DiffFile{{Path: "huge.txt", Status: "modified", Hunks: []string{bigHunk}}})
	if !truncBytes || len(outBytes) != 1 || !outBytes[0].Truncated || len(outBytes[0].Hunks[0]) != maxDiffBytes {
		t.Fatalf("applyDiffBounds byte cap failed: trunc=%v out=%+v", truncBytes, outBytes)
	}
}

func TestParseGitHubCompareAndCapReaderP41(t *testing.T) {
	// Valid compare JSON with nested ignored fields (exercises skipJSONValue on objects, arrays, primitives).
	raw := `{
		"status": "ahead",
		"commits": [{"sha": "abc", "nested": {"k": [1, 2, true, null]}}],
		"files": [
			{"filename": "main.go", "status": "modified", "patch": "@@ -1 +1 @@\n-a\n+b", "additions": 1, "deletions": 1, "changes": 2}
		]
	}`
	diff, err := parseGitHubCompare(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("parseGitHubCompare valid failed: %v", err)
	}
	if diff.Truncated || len(diff.Files) != 1 || diff.Files[0].Path != "main.go" || len(diff.Files[0].Hunks) != 1 {
		t.Fatalf("unexpected diff: %+v", diff)
	}

	// Null files array is accepted as empty.
	diffNull, err := parseGitHubCompare(strings.NewReader(`{"files":null}`))
	if err != nil || len(diffNull.Files) != 0 {
		t.Fatalf("null files -> (%+v, %v)", diffNull, err)
	}

	// Non-object root and non-array files fail with ErrUpstream.
	if _, err := parseGitHubCompare(strings.NewReader(`[]`)); !errors.Is(err, ErrUpstream) {
		t.Errorf("array root -> %v, want ErrUpstream", err)
	}
	if _, err := parseGitHubCompare(strings.NewReader(`{"files":{}}`)); !errors.Is(err, ErrUpstream) {
		t.Errorf("object files -> %v, want ErrUpstream", err)
	}

	// capReader succeeds at exact limit and returns errReadCap when exceeded by 1 byte.
	exact := &capReader{r: strings.NewReader("12345"), max: 5}
	got, err := io.ReadAll(exact)
	if err != nil || string(got) != "12345" {
		t.Fatalf("capReader exact = (%q, %v)", string(got), err)
	}

	over := &capReader{r: strings.NewReader("123456"), max: 5}
	if _, err := io.ReadAll(over); !errors.Is(err, errReadCap) {
		t.Fatalf("capReader over = %v, want errReadCap", err)
	}
}
