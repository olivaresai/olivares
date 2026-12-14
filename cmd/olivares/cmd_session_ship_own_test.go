// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// A ship commits this session's changes only, and says so: what it committed and, apart,
// what it left uncommitted in the folder and why. Only the person's own session is named.
func TestSessionShipListsWhatItCommittedAndWhatItLeftOut(t *testing.T) {
	f := shipEngine(t, 200, map[string]any{"state": "shipped", "branch": "olivares/feature", "commit": "0123456789abcdef0123456789abcdef01234567", "committed": true,
		"pull_request_url": "https://github.com/acme/widgets/pull/7",
		"committed_paths":  []any{"a.txt"},
		"left_out": []any{
			map[string]any{"path": "b.txt", "reason": "other_session"},
			map[string]any{"path": "c.txt", "reason": "other_session", "session_run": "r2", "session_name": "docs pass"},
			map[string]any{"path": "notes.md", "reason": "outside_session"},
		}}, shipTarget1)
	out, _, err := execSessionCLI(t, nil, append([]string{"session", "ship", "feature"}, sessionCreds(f.URL)...)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Committed this session's changes (1):\n  a.txt\n",
		"Left out, uncommitted in the folder (3):\n",
		"  b.txt: changed outside this session, while another session of this folder was working\n",
		"  c.txt: changed outside this session, while another session of this folder was working (your session docs pass)\n",
		"  notes.md: changed outside this session\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

// With nothing of the session's left to commit, the ship commits nothing and says why,
// listing the left-out changes from the 409 body (N11).
func TestSessionShipSaysWhenNothingIsTheSessions(t *testing.T) {
	f := shipEngine(t, 409, map[string]any{
		"error":              map[string]any{"code": "nothing_to_ship", "message": "m"},
		"reason":             "nothing_of_this_session",
		"left_out":           []any{map[string]any{"path": "b.txt", "reason": "other_person"}},
		"left_out_truncated": true,
	}, shipTarget1)
	_, _, err := execSessionCLI(t, nil, append([]string{"session", "ship", "feature"}, sessionCreds(f.URL)...)...)
	if err == nil || exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "Nothing this session changed is left to commit") ||
		!strings.Contains(err.Error(), "b.txt: another person was working in this folder at that time") ||
		!strings.Contains(err.Error(), "more changes than these 200") {
		t.Fatalf("err = %v (exit %d)", err, exitcode.From(err))
	}
}

// N2: truncation note is printed even when left_out is empty.
func TestSessionShipPrintsTruncationNoteEvenWhenLeftOutEmpty(t *testing.T) {
	f := shipEngine(t, 200, map[string]any{
		"state": "shipped", "branch": "olivares/feature", "commit": "0123456789abcdef0123456789abcdef01234567",
		"committed": true, "committed_paths": []any{"a.txt"}, "left_out": []any{}, "left_out_truncated": true,
	}, shipTarget1)
	out, _, err := execSessionCLI(t, nil, append([]string{"session", "ship", "feature"}, sessionCreds(f.URL)...)...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "more changes than these 200") {
		t.Fatalf("output = %q, want truncation note", out)
	}
}

// Push preview: before pushing, the CLI says what will be pushed (including commits already
// on the branch not made by this session, without naming unseen people).
func TestSessionShipPreviewBeforePushShowsAheadCommits(t *testing.T) {
	f := shipEngine(t, 200, map[string]any{
		"state": "shipped", "branch": "olivares/feature", "commit": "0123456789abcdef0123456789abcdef01234567",
		"committed": false, "committed_paths": []any{}, "left_out": []any{},
	}, shipTarget1)
	f.shipPreview = map[string]any{
		"repository": true, "branch": "olivares/feature",
		"ship": map[string]any{
			"commit": []any{}, "left_out": []any{}, "truncated": false,
			"push": map[string]any{
				"ahead": 2, "other_commits": 1,
				"commits": []any{
					map[string]any{"sha": "1111111111112222", "subject": "Session fix", "by_this_session": true, "yours": true, "author": "Ana Lima"},
					map[string]any{"sha": "3333333333334444", "subject": "Other branch commit", "by_this_session": false},
				},
			},
		},
	}
	out, _, err := execSessionCLI(t, nil, append([]string{"session", "ship", "feature"}, sessionCreds(f.URL)...)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Nothing of this session to commit; branch is ahead by 2 commit(s) (1 not made by this session) that will be pushed.",
		"111111111111 Session fix (this session)",
		"333333333333 Other branch commit",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}
