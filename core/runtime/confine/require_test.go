// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type fakeRequireT struct{ skipped, failed string }

func (*fakeRequireT) Helper()                             {}
func (f *fakeRequireT) Skipf(format string, args ...any)  { f.skipped = fmt.Sprintf(format, args...) }
func (f *fakeRequireT) Fatalf(format string, args ...any) { f.failed = fmt.Sprintf(format, args...) }

// A test that needs Landlock skips where the host has none, and fails where
// OLIVARES_TEST_REQUIRE_CONFINEMENT=1 requires confinement: a skip is a pass, so a runner
// that lost Landlock must turn the suite red instead of green.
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
		{"abi below minimum, not required", landlock1, 3, "", true, false},
		{"abi below minimum, required", landlock1, 3, "1", false, true},
		{"no landlock, not required", none, 0, "", true, false},
		{"no landlock, required", none, 0, "1", false, true},
		{"only value 1 requires", none, 0, "true", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(RequireConfinementEnv, tc.env)
			var ft fakeRequireT
			requireHost(&ft, tc.state, tc.minABI)
			if got := ft.skipped != ""; got != tc.wantSkip {
				t.Fatalf("skipped = %q, want skip %v", ft.skipped, tc.wantSkip)
			}
			if got := ft.failed != ""; got != tc.wantFatal {
				t.Fatalf("failed = %q, want fatal %v", ft.failed, tc.wantFatal)
			}
			if tc.wantFatal && !strings.Contains(ft.failed, RequireConfinementEnv) {
				t.Fatalf("failure must name %s: %q", RequireConfinementEnv, ft.failed)
			}
			if (tc.wantSkip || tc.wantFatal) && !strings.Contains(ft.skipped+ft.failed, tc.state.String()) {
				t.Fatalf("verdict must carry host state %q: %q", tc.state.String(), ft.skipped+ft.failed)
			}
		})
	}
}

// A mount or namespace confinement that the host refused skips where confinement is optional,
// and fails where OLIVARES_TEST_REQUIRE_CONFINEMENT=1 requires it.
func TestRequireConfinedSkipsOrFailsByTheEnvironment(t *testing.T) {
	refused := errors.New("user and mount namespaces are refused")
	for _, tc := range []struct {
		name                string
		why                 error
		env                 string
		wantSkip, wantFatal bool
	}{
		{"given", nil, "", false, false},
		{"given, required", nil, "1", false, false},
		{"not given, not required", refused, "", true, false},
		{"not given, required", refused, "1", false, true},
		{"only value 1 requires", refused, "yes", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(RequireConfinementEnv, tc.env)
			var ft fakeRequireT
			RequireConfined(&ft, tc.why)
			if got := ft.skipped != ""; got != tc.wantSkip {
				t.Fatalf("skipped = %q, want skip %v", ft.skipped, tc.wantSkip)
			}
			if got := ft.failed != ""; got != tc.wantFatal {
				t.Fatalf("failed = %q, want fatal %v", ft.failed, tc.wantFatal)
			}
			if tc.wantFatal && !strings.Contains(ft.failed, RequireConfinementEnv) {
				t.Fatalf("failure must name %s: %q", RequireConfinementEnv, ft.failed)
			}
			if tc.why != nil && !strings.Contains(ft.skipped+ft.failed, tc.why.Error()) {
				t.Fatalf("verdict must carry refusal %q: %q", tc.why.Error(), ft.skipped+ft.failed)
			}
		})
	}
}

var rawCoreConfinementSkip = regexp.MustCompile(`\bt\.Skipf?\(\s*"[^"]*(no confinement|Landlock|user and (mount|network) namespaces?|cannot confine|private view of processes)`)

// Every Landlock, user-namespace and mount-namespace skip in core/runtime goes through RequireLandlock or RequireConfined.
func TestEveryConfinementSkipOfCoreRuntimeGoesThroughTheHelpers(t *testing.T) {
	var found []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "require_test.go" {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(body), "\n") {
			if rawCoreConfinementSkip.MatchString(line) {
				found = append(found, path+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("%d core/runtime confinement skips decide by themselves; use RequireLandlock or RequireConfined:\n%s", len(found), strings.Join(found, "\n"))
	}
}
