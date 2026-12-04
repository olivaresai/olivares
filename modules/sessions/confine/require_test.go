// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"fmt"
	"strings"
	"testing"
)

// fakeT records what a helper does with the test: it never stops the goroutine, so each case reads one verdict.
type fakeT struct{ skipped, failed string }

func (*fakeT) Helper()                             {}
func (f *fakeT) Skipf(format string, args ...any)  { f.skipped = fmt.Sprintf(format, args...) }
func (f *fakeT) Fatalf(format string, args ...any) { f.failed = fmt.Sprintf(format, args...) }

// A test that needs Landlock skips where the host has none, and FAILS where the environment says the host must have it:
// a skip is a pass, so a runner that lost Landlock would otherwise turn every confinement test green.
func TestRequireLandlockSkipsOrFailsByTheEnvironment(t *testing.T) {
	landlock3 := State{Mode: ModeLandlock, ABI: 3}
	landlock1 := State{Mode: ModeLandlock, ABI: 1}
	none := State{Mode: ModeNone, Reason: "landlock is not enabled"}
	for _, tc := range []struct {
		name      string
		state     State
		minABI    int
		env       string
		wantSkip  bool
		wantFatal bool
	}{
		{"landlock present", landlock3, 3, "", false, false},
		{"landlock present, required", landlock3, 3, "1", false, false},
		{"abi below the one asked, not required", landlock1, 3, "", true, false},
		{"abi below the one asked, required", landlock1, 3, "1", false, true},
		{"no landlock, not required", none, 0, "", true, false},
		{"no landlock, required", none, 0, "1", false, true},
		{"only the value 1 requires", none, 0, "true", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(RequireConfinementEnv, tc.env)
			var ft fakeT
			requireHost(&ft, tc.state, tc.minABI)
			if got := ft.skipped != ""; got != tc.wantSkip {
				t.Fatalf("skipped = %q, want skip %v", ft.skipped, tc.wantSkip)
			}
			if got := ft.failed != ""; got != tc.wantFatal {
				t.Fatalf("failed = %q, want fatal %v", ft.failed, tc.wantFatal)
			}
			// The message names what is missing and, when it fails, the variable that made it fail.
			if tc.wantFatal && !strings.Contains(ft.failed, RequireConfinementEnv) {
				t.Fatalf("a failure must name %s: %q", RequireConfinementEnv, ft.failed)
			}
			if (tc.wantSkip || tc.wantFatal) && !strings.Contains(ft.skipped+ft.failed, tc.state.String()) {
				t.Fatalf("the verdict must carry the host's state %q: %q", tc.state.String(), ft.skipped+ft.failed)
			}
		})
	}
}
