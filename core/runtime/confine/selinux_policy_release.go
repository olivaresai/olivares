// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// SELinuxPolicyReleaseFile is where olivares-selinux 1.0.0-57 and later record their own Version-Release (for example
// 1.0.0-57.el10). An older policy package records none.
const SELinuxPolicyReleaseFile = "/usr/share/olivares-selinux/release"

// SELinuxPolicyFloor is the oldest olivares-selinux this engine runs under: the Version-Release of the policy package
// built from this tree, which the product's rpm requires (packaging/nfpm/packages.json; appliance/selinux/test_spec.py
// checks they agree). An update can still leave an older one (rpm -U --nodeps, a tarball over a package install, a
// repository that pins the policy package), and the rules this engine needs are then missing.
const SELinuxPolicyFloor = "1.0.0-62"

// SELinuxPolicyBehind reports an installed policy package older than SELinuxPolicyFloor. installed says the policy
// package is installed (one of SELinuxPolicyPackages is there); read returns its release record, the contents of
// SELinuxPolicyReleaseFile. found is the release it records, or "" when it records none (1.0.0-56 and earlier). behind
// is false where no policy package is installed, where its record could not be read for another reason than its
// absence, and where it is the floor or newer.
func SELinuxPolicyBehind(installed bool, read func() ([]byte, error)) (found string, behind bool) {
	if !installed {
		return "", false
	}
	body, err := read()
	if errors.Is(err, fs.ErrNotExist) {
		return "", true
	}
	if err != nil {
		return "", false
	}
	found = strings.TrimSpace(string(body))
	older, ok := olderRelease(found, SELinuxPolicyFloor)
	return found, ok && older
}

// SELinuxPolicyBehindAdvice says what is installed, what this engine needs and the command that brings it, for the
// engine's refusal of a session and for olivares doctor. found is SELinuxPolicyBehind's, or the release rpm names.
func SELinuxPolicyBehindAdvice(found string) string {
	have := "an olivares-selinux older than 1.0.0-57, which records no release,"
	if found != "" {
		have = "olivares-selinux " + found
	}
	return fmt.Sprintf("the SELinux policy package on this host is %s and this engine needs olivares-selinux %s or "+
		"later, so SELinux refuses what its sessions need. Install the policy package of the engine's release: sudo dnf "+
		"upgrade olivares-selinux (from the release files, sudo dnf install ./olivares-selinux_*_linux_noarch.rpm; on "+
		"openSUSE, sudo zypper install --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm)", have, SELinuxPolicyFloor)
}

// SELinuxPolicyReleaseKnown reports whether found is a release SELinuxPolicyBehind can compare
// (VERSION-RELEASE, as 1.0.0-58.el10): an empty or unparseable record gives no verdict.
func SELinuxPolicyReleaseKnown(found string) bool {
	_, ok := releaseParts(found)
	return ok
}

// olderRelease reports whether release a (Version-Release, the release's dist suffix ignored) is older than b. ok is
// false when either cannot be read.
func olderRelease(a, b string) (older, ok bool) {
	pa, okA := releaseParts(a)
	pb, okB := releaseParts(b)
	if !okA || !okB {
		return false, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] < pb[i], true
		}
	}
	return false, true
}

// releaseParts reads 1.0.0-58.el10 as [1 0 0 58].
func releaseParts(s string) ([4]int, bool) {
	var parts [4]int
	version, release, found := strings.Cut(s, "-")
	if !found {
		return parts, false
	}
	fields := strings.Split(version, ".")
	if len(fields) != 3 {
		return parts, false
	}
	release, _, _ = strings.Cut(release, ".")
	for i, f := range append(fields, release) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}
