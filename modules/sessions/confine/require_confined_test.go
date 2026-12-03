// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A confinement the test was not given skips it where the host cannot confine, and FAILS it where the environment
// says the host must: under the variable the runner was proved able to confine, so a skip there would be a silent pass.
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
		{"only the value 1 requires", refused, "yes", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(RequireConfinementEnv, tc.env)
			var ft fakeT
			RequireConfined(&ft, tc.why)
			if got := ft.skipped != ""; got != tc.wantSkip {
				t.Fatalf("skipped = %q, want skip %v", ft.skipped, tc.wantSkip)
			}
			if got := ft.failed != ""; got != tc.wantFatal {
				t.Fatalf("failed = %q, want fatal %v", ft.failed, tc.wantFatal)
			}
			if tc.wantFatal && !strings.Contains(ft.failed, RequireConfinementEnv) {
				t.Fatalf("a failure must name %s: %q", RequireConfinementEnv, ft.failed)
			}
			if tc.why != nil && !strings.Contains(ft.skipped+ft.failed, tc.why.Error()) {
				t.Fatalf("the verdict must say what was refused: %q", ft.skipped+ft.failed)
			}
		})
	}
}

// rawConfinementSkip is a test that decides by itself to skip for a confinement the host did not give. Such a skip
// ignores RequireConfinementEnv, so a runner that lost the confinement passes the test having run none of it.
var rawConfinementSkip = regexp.MustCompile(`\bt\.Skipf?\(\s*"[^"]*(no confinement|Landlock|user and mount namespaces?|user and network namespace\b|user-namespace|cannot confine|private view of processes)`)

// Every confinement skip of the sessions module goes through this package's helpers.
func TestEveryConfinementSkipOfTheSessionsModuleGoesThroughTheHelpers(t *testing.T) {
	var found []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "require_confined_test.go" {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(body), "\n") {
			if rawConfinementSkip.MatchString(line) {
				found = append(found, path+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("%d confinement skips decide by themselves; use RequireLandlock, RequireProcessView or RequireConfined:\n%s", len(found), strings.Join(found, "\n"))
	}
}
