// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"io/fs"
	"strings"
	"testing"
)

func TestSELinuxPolicyBehindNamesAnOlderPolicyPackage(t *testing.T) {
	const installed, absent = true, false
	records := func(release string) func() ([]byte, error) {
		return func() ([]byte, error) { return []byte(release + "\n"), nil }
	}
	none := func() ([]byte, error) { return nil, fs.ErrNotExist }
	unreadable := func() ([]byte, error) { return nil, fs.ErrPermission }
	for _, tc := range []struct {
		name   string
		stat   bool
		read   func() ([]byte, error)
		found  string
		behind bool
	}{
		{"no policy package", absent, none, "", false},
		{"a package that records no release (1.0.0-56 and earlier)", installed, none, "", true},
		{"an older release", installed, records("1.0.0-56.el10"), "1.0.0-56.el10", true},
		{"the release before the floor, which records its release", installed, records("1.0.0-60.el10"), "1.0.0-60.el10", true},
		{"the floor", installed, records("1.0.0-61.el10"), "1.0.0-61.el10", false},
		{"the floor without a dist suffix (openSUSE)", installed, records("1.0.0-61"), "1.0.0-61", false},
		{"a newer release", installed, records("1.0.0-62.el10"), "1.0.0-62.el10", false},
		{"a newer version", installed, records("1.0.1-1.el10"), "1.0.1-1.el10", false},
		{"a release ten times larger is newer, not older", installed, records("1.0.0-610"), "1.0.0-610", false},
		{"a record that cannot be read gives no verdict", installed, unreadable, "", false},
		{"a record that cannot be parsed gives no verdict", installed, records("garbage"), "garbage", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found, behind := SELinuxPolicyBehind(tc.stat, tc.read)
			if found != tc.found || behind != tc.behind {
				t.Fatalf("SELinuxPolicyBehind = %q, %v; want %q, %v", found, behind, tc.found, tc.behind)
			}
			if known := SELinuxPolicyReleaseKnown(found); known != (found != "" && found != "garbage") {
				t.Fatalf("SELinuxPolicyReleaseKnown(%q) = %v", found, known)
			}
		})
	}
}

func TestSELinuxPolicyBehindAdviceNamesWhatIsFoundWhatIsNeededAndTheCommand(t *testing.T) {
	for found, want := range map[string]string{
		"1.0.0-52.el10": "olivares-selinux 1.0.0-52.el10 and this engine needs olivares-selinux " + SELinuxPolicyFloor,
		"":              "an olivares-selinux older than 1.0.0-57, which records no release,",
	} {
		got := SELinuxPolicyBehindAdvice(found)
		for _, part := range []string{want, "sudo dnf upgrade olivares-selinux", "sudo zypper install"} {
			if !strings.Contains(got, part) {
				t.Errorf("advice for %q lacks %q: %s", found, part, got)
			}
		}
	}
}
