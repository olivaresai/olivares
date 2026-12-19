// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestScopeGitLabRepoAndNumericIDP49(t *testing.T) {
	if numericID("") || numericID("12a") || numericID("-1") {
		t.Fatalf("expected non-numeric strings to return false")
	}
	if !numericID("0") || !numericID("123456") {
		t.Fatalf("expected all-digit strings to return true")
	}

	if err := scopeGitLabRepo("acme", "acme/platform/service"); err != nil {
		t.Fatalf("expected valid nested repo path, got %v", err)
	}
	badCases := []struct {
		group string
		repo  string
	}{
		{"", "acme/service"},
		{"acme", "other/service"},
		{"acme", "acme"},
		{"acme", "acme//service"},
		{"acme", "acme/./service"},
		{"acme", "acme/../secret"},
		{"acme", "acme/12345"},
	}
	for _, tc := range badCases {
		if err := scopeGitLabRepo(tc.group, tc.repo); !errors.Is(err, ErrUnknownRef) {
			t.Fatalf("scopeGitLabRepo(%q, %q) = %v, want ErrUnknownRef", tc.group, tc.repo, err)
		}
	}
}

func TestMapDiffStatusAndMapReadErrP49(t *testing.T) {
	resp429 := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"30"}},
	}
	err429 := mapDiffStatus(resp429)
	var rl *rateLimitError
	if !errors.As(err429, &rl) || rl.RetryAfter() != "30" || rl.Error() != "gitlab: rate limited" {
		t.Fatalf("mapDiffStatus(429) = %v, want rateLimitError(30)", err429)
	}

	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusNotFound}); !errors.Is(err, ErrUnknownRef) {
		t.Fatalf("404 err = %v, want ErrUnknownRef", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusUnauthorized}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("401 err = %v, want ErrForbidden", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusForbidden}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("403 err = %v, want ErrForbidden", err)
	}
	if err := mapDiffStatus(&http.Response{StatusCode: http.StatusBadGateway}); !errors.Is(err, ErrUpstream) {
		t.Fatalf("502 err = %v, want ErrUpstream", err)
	}

	if err := mapReadErr(errReadCap); !errors.Is(err, ErrDiffTooLarge) {
		t.Fatalf("mapReadErr(errReadCap) = %v, want ErrDiffTooLarge", err)
	}
	if ErrDiffTooLarge.Error() != "gitlab: diff too large" {
		t.Fatalf("ErrDiffTooLarge.Error() = %q", ErrDiffTooLarge.Error())
	}
	if err := mapReadErr(io.ErrUnexpectedEOF); !errors.Is(err, ErrUpstream) {
		t.Fatalf("mapReadErr(other) = %v, want ErrUpstream", err)
	}
}

func TestCapReaderAndSkipJSONValueP49(t *testing.T) {
	exact := &capReader{r: strings.NewReader("hello"), max: 5}
	got, err := io.ReadAll(exact)
	if err != nil || string(got) != "hello" {
		t.Fatalf("exact capReader = (%q, %v), want (hello, nil)", string(got), err)
	}

	over := &capReader{r: strings.NewReader("hello!"), max: 5}
	_, err = io.ReadAll(over)
	if !errors.Is(err, errReadCap) {
		t.Fatalf("over capReader err = %v, want errReadCap", err)
	}

	dec := json.NewDecoder(strings.NewReader(`{"nested":{"a":[1,true,null,{"k":"v"}]}} "after"`))
	if err := skipJSONValue(dec); err != nil {
		t.Fatalf("skipJSONValue nested object unexpected error: %v", err)
	}
	tok, err := dec.Token()
	if err != nil || tok != "after" {
		t.Fatalf("token after skipJSONValue = (%v, %v), want (after, nil)", tok, err)
	}

	badDec := json.NewDecoder(strings.NewReader(`{"unterminated": [1, 2`))
	if err := skipJSONValue(badDec); err == nil {
		t.Fatalf("expected error on truncated JSON")
	}
}

func TestParseGitLabCompareAndBoundsP49(t *testing.T) {
	payload := `{
		"commit": {"id": "abc", "meta": [1, 2]},
		"compare_timeout": true,
		"diffs": [
			{"old_path": "a.go", "new_path": "a.go", "diff": "@@ -1 +1 @@\n-old\n+new\n@@ -10 +10 @@\n+line2"},
			{"old_path": "old.txt", "new_path": "new.txt", "renamed_file": true, "diff": ""},
			{"old_path": "img.png", "new_path": "img.png", "diff": "Binary files a/img.png and b/img.png differ"},
			{"old_path": "big.log", "new_path": "big.log", "too_large": true, "diff": "@@ -1 +1 @@\n+x"},
			{"old_path": "gone.txt", "new_path": "", "deleted_file": true, "diff": ""},
			{"old_path": "", "new_path": "added.txt", "new_file": true, "diff": "@@ -0,0 +1 @@\n+hi"}
		]
	}`
	diff, err := parseGitLabCompare(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("parseGitLabCompare unexpected error: %v", err)
	}
	if !diff.Truncated {
		t.Fatalf("expected diff.Truncated true due to compare_timeout and too_large")
	}
	if len(diff.Files) != 6 {
		t.Fatalf("len(diff.Files) = %d, want 6", len(diff.Files))
	}
	if diff.Files[0].Status != "modified" || len(diff.Files[0].Hunks) != 2 {
		t.Fatalf("file[0] = %+v", diff.Files[0])
	}
	if diff.Files[1].Status != "renamed" || diff.Files[1].PreviousPath != "old.txt" || diff.Files[1].Binary || diff.Files[1].Truncated {
		t.Fatalf("file[1] pure rename = %+v", diff.Files[1])
	}
	if !diff.Files[2].Binary {
		t.Fatalf("file[2] expected Binary=true")
	}
	if !diff.Files[3].Truncated || len(diff.Files[3].Hunks) != 1 {
		t.Fatalf("file[3] too_large = %+v", diff.Files[3])
	}
	if diff.Files[4].Path != "gone.txt" || diff.Files[4].Status != "removed" || diff.Files[4].Binary {
		t.Fatalf("file[4] deleted = %+v", diff.Files[4])
	}
	if diff.Files[5].Status != "added" || len(diff.Files[5].Hunks) != 1 {
		t.Fatalf("file[5] added = %+v", diff.Files[5])
	}

	nullDiffs, err := parseGitLabCompare(strings.NewReader(`{"diffs": null}`))
	if err != nil || len(nullDiffs.Files) != 0 || nullDiffs.Truncated {
		t.Fatalf("null diffs = (%+v, %v)", nullDiffs, err)
	}
	if _, err := parseGitLabCompare(bytes.NewReader([]byte(`[]`))); !errors.Is(err, ErrUpstream) {
		t.Fatalf("non-object root err = %v, want ErrUpstream", err)
	}

	if got := cutAtBound("abc", 0); got != "" {
		t.Fatalf("cutAtBound(0) = %q, want empty", got)
	}
	if got := cutAtBound("abc", 10); got != "abc" {
		t.Fatalf("cutAtBound(10) = %q, want abc", got)
	}
	if got := cutAtBound("line1\nline2\nline3", 8); got != "line1\n" {
		t.Fatalf("cutAtBound newline = %q, want line1\\n", got)
	}
	// Multi-byte UTF-8 rune (U+00E9 is 2 bytes): remain=2 cuts before the partial rune.
	if got := cutAtBound("a\u00e9b", 2); got != "a" {
		t.Fatalf("cutAtBound UTF-8 = %q, want a", got)
	}
}
