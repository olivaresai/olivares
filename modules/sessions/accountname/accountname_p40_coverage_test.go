// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package accountname

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func p40Taken(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

func TestCandidateBijectiveBase26TransitionsP40(t *testing.T) {
	t.Parallel()

	cases := []struct {
		n    int
		want string
	}{
		{-5, "codex"},
		{0, "codex"},
		{1, "codex"},
		{2, "codex-b"},
		{26, "codex-z"},
		{27, "codex-aa"},
		{52, "codex-az"},
		{53, "codex-ba"},
		{702, "codex-zz"},
		{703, "codex-aaa"},
	}
	for _, tc := range cases {
		if got := Candidate("codex", tc.n); got != tc.want {
			t.Errorf("Candidate(codex, %d) = %q, want %q", tc.n, got, tc.want)
		}
		if got := Candidate("codex", tc.n); got == "codex-a" {
			t.Fatalf("Candidate(codex, %d) emitted forbidden -a suffix", tc.n)
		}
	}
}

func TestValidateASCIIBoundaryCharactersP40(t *testing.T) {
	t.Parallel()

	valid := []string{
		"a",
		"z",
		"a0",
		"a9",
		"a-",
		"a--b-0-9",
		strings.Repeat("z", MaxLen),
	}
	for _, name := range valid {
		if err := Validate(name); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", name, err)
		}
	}

	invalid := []string{
		"",
		"`abc", // byte before 'a'
		"{abc", // byte after 'z'
		"a/b",  // byte before '0'
		"a:b",  // byte after '9'
		"a@b",  // '@'
		"a[b",  // '['
		"A",
		"Z",
		"0a",
		"9a",
		"-a",
		strings.Repeat("a", MaxLen+1),
	}
	for _, name := range invalid {
		err := Validate(name)
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("Validate(%q) = %v, want error wrapping ErrInvalidName", name, err)
		}
	}
}

func TestNextNameExhaustionReturnsErrNoFreeNameP40(t *testing.T) {
	t.Parallel()

	// Driver of length MaxLen (32): only the bare name fits; taking it exhausts the sequence.
	driver32 := strings.Repeat("a", MaxLen)
	if _, err := NextName(driver32, p40Taken(driver32)); !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName(len=32, bare taken) = %v, want ErrNoFreeName", err)
	}

	// Driver of length MaxLen-1 (31): "-b" would be 33 > 32, so taking bare name exhausts it.
	driver31 := strings.Repeat("b", MaxLen-1)
	if _, err := NextName(driver31, p40Taken(driver31)); !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName(len=31, bare taken) = %v, want ErrNoFreeName", err)
	}

	// Driver of length MaxLen-2 (30): bare + "-b".."-z" (26 names) fit; "-aa" is 33 > 32.
	driver30 := strings.Repeat("c", MaxLen-2)
	taken := p40Taken(driver30)
	for n := 2; n <= 26; n++ {
		taken[Candidate(driver30, n)] = true
	}
	if _, err := NextName(driver30, taken); !errors.Is(err, ErrNoFreeName) {
		t.Fatalf("NextName(len=30, all 26 taken) = %v, want ErrNoFreeName", err)
	}
}

func TestNextNameNilTakenAndInvalidDriversP40(t *testing.T) {
	t.Parallel()

	got, err := NextName("claude", nil)
	if err != nil || got != "claude" {
		t.Fatalf("NextName(claude, nil) = (%q, %v), want (%q, nil)", got, err, "claude")
	}

	invalidDrivers := []string{
		"",
		"Claude",
		"1bot",
		"-bot",
		"bad_driver",
		strings.Repeat("a", MaxLen+1),
	}
	for _, drv := range invalidDrivers {
		name, err := NextName(drv, nil)
		if name != "" || !errors.Is(err, ErrInvalidName) {
			t.Errorf("NextName(%q, nil) = (%q, %v), want (\"\", ErrInvalidName)", drv, name, err)
		}
	}
}

func TestNextNameAndValidateConcurrentP40(t *testing.T) {
	t.Parallel()

	taken := p40Taken("claude", "claude-b", "claude-c")
	var wg sync.WaitGroup
	errs := make(chan string, 32)

	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name, err := NextName("claude", taken)
			if err != nil || name != "claude-d" {
				errs <- "unexpected NextName result"
				return
			}
			if err := Validate(name); err != nil {
				errs <- "generated name failed Validate"
				return
			}
			if Candidate("claude", 27) != "claude-aa" {
				errs <- "unexpected Candidate(27)"
			}
		}()
	}
	wg.Wait()
	close(errs)

	for msg := range errs {
		t.Fatal(msg)
	}
}
