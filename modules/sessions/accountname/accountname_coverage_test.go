// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package accountname

import (
	"errors"
	"strings"
	"testing"
)

func TestLetters_BijectiveBase26Boundaries(t *testing.T) {
	t.Parallel()

	cases := []struct {
		n    int
		want string
	}{
		{0, ""},
		{1, "a"},
		{2, "b"},
		{26, "z"},
		{27, "aa"},
		{28, "ab"},
		{52, "az"},
		{53, "ba"},
		{702, "zz"},
		{703, "aaa"},
	}
	for _, tc := range cases {
		if got := letters(tc.n); got != tc.want {
			t.Errorf("letters(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestCandidate_NonPositiveAndPositivePositions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		driver string
		n      int
		want   string
	}{
		{"claude", -1, "claude"},
		{"claude", 0, "claude"},
		{"claude", 1, "claude"},
		{"claude", 2, "claude-b"},
		{"claude", 26, "claude-z"},
		{"claude", 27, "claude-aa"},
	}
	for _, tc := range cases {
		if got := Candidate(tc.driver, tc.n); got != tc.want {
			t.Errorf("Candidate(%q, %d) = %q, want %q", tc.driver, tc.n, got, tc.want)
		}
	}
}

func TestNextName_NilTakenAndExhaustionNearMaxLen(t *testing.T) {
	t.Parallel()

	got, err := NextName("codex", nil)
	if err != nil || got != "codex" {
		t.Fatalf("NextName(\"codex\", nil) = (%q, %v), want (\"codex\", nil)", got, err)
	}

	// A MaxLen driver only fits its bare name; once taken, every suffixed candidate exceeds MaxLen.
	fullLenDriver := strings.Repeat("a", MaxLen)
	if got, err := NextName(fullLenDriver, nil); err != nil || got != fullLenDriver {
		t.Fatalf("NextName(fullLenDriver, nil) = (%q, %v), want (%q, nil)", got, err, fullLenDriver)
	}
	_, err = NextName(fullLenDriver, map[string]bool{fullLenDriver: true})
	if !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName(fullLenDriver, taken) err = %v, want wrapping ErrNoFreeName", err)
	}

	// A MaxLen-1 driver also cannot fit any "-<letter>" suffix (adds 2 bytes).
	nearFullDriver := strings.Repeat("b", MaxLen-1)
	_, err = NextName(nearFullDriver, map[string]bool{nearFullDriver: true})
	if !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName(nearFullDriver, taken) err = %v, want wrapping ErrNoFreeName", err)
	}

	// A MaxLen-2 driver fits bare + "-b" .. "-z" (26 candidates), then exhausts before "-aa".
	roomForOneSuffix := strings.Repeat("c", MaxLen-2)
	taken := make(map[string]bool, 26)
	for n := 1; n <= 26; n++ {
		name, err := NextName(roomForOneSuffix, taken)
		if err != nil {
			t.Fatalf("NextName at slot %d: %v", n, err)
		}
		taken[name] = true
	}
	if _, err := NextName(roomForOneSuffix, taken); !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName after filling 1-letter suffixes err = %v, want wrapping ErrNoFreeName", err)
	}
}
