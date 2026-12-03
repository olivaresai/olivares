// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"strings"
)

// apparmorUsernsRestriction is the switch with which AppArmor restricts unprivileged user
// namespaces (Ubuntu 24.04 and later turn it on). Under it a program creates the user and
// mount namespaces that confine each session only under a profile that grants it `userns`:
// the .deb installs one for /usr/bin/olivares, and a binary anywhere else needs its own.
const apparmorUsernsRestriction = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"

// debBinary is where the .deb installs the binary its own AppArmor profile names.
const debBinary = "/usr/bin/olivares"

// apparmorSlug names a binary's profile after its path, as /etc/apparmor.d names profiles:
// the path without its leading slash, slashes as dots, and every byte other than a letter, a
// digit, a dot, a dash or an underscore as an underscore. scripts/install.sh's apparmor_slug
// is the same.
func apparmorSlug(path string) string {
	b := []byte(strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "."))
	for i, c := range b {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			b[i] = '_'
		}
	}
	return string(b)
}

// apparmorUnnamable: a profile cannot name the path exactly, because it holds a quote, a
// backslash, a character AppArmor reads as a pattern (* ? [ ] { } ^) or a control character.
// scripts/install.sh's apparmor_unnamable is the same.
func apparmorUnnamable(path string) bool {
	if strings.ContainsAny(path, "\"'\\*?[]{}^") {
		return true
	}
	for _, c := range []byte(path) {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

// apparmorUsernsStep is the one root command that installs and loads a profile letting the
// binary at path create user namespaces: the command scripts/install.sh prints when it stops
// on such a host (its --apparmor-step), byte for byte. It says nothing of who may change the
// path: apparmorUsernsRemedy offers it only for a path root alone can change.
func apparmorUsernsStep(path string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("the binary path must be absolute: %s", path)
	}
	if apparmorUnnamable(path) {
		return "", fmt.Errorf("the binary path %s holds a quote, a backslash, a pattern character (* ? [ ] { } ^) or a control character, which an AppArmor profile cannot name exactly", path)
	}
	slug := apparmorSlug(path)
	return fmt.Sprintf(`printf '%%s\n' 'abi <abi/4.0>,' 'include <tunables/global>' 'profile olivares-engine-%s "%s" flags=(unconfined) {' '  userns,' '}' | sudo tee /etc/apparmor.d/%s >/dev/null && sudo apparmor_parser -r /etc/apparmor.d/%s`,
		slug, path, slug, slug), nil
}

// apparmorUsernsRemedy is what lets the binary at path confine sessions on a host whose
// AppArmor restricts unprivileged user namespaces, or "" when this host does not (read reads
// the switch). AppArmor attaches a profile by path, so the root command is named only for a
// path root alone can change (rootAlone says why another account could, or nil): any program
// written to a path an ordinary account may write would run with the user namespaces the
// restriction keeps from it.
func apparmorUsernsRemedy(read func(string) ([]byte, error), path string, rootAlone func(string) error) string {
	if read == nil {
		return ""
	}
	raw, err := read(apparmorUsernsRestriction)
	if err != nil || strings.TrimSpace(string(raw)) != "1" {
		return ""
	}
	const why = "this host restricts unprivileged user namespaces (kernel.apparmor_restrict_unprivileged_userns=1, as Ubuntu 24.04 and later do), so the engine confines a session only under an AppArmor profile that lets its binary create them"
	if path == debBinary {
		return why + ": load the one the package installs (sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares), then restart the engine"
	}
	step, err := apparmorUsernsStep(path)
	if err != nil {
		return why + ": " + err.Error() + "; install the .deb, which brings its profile, or install the binary as root into a directory only root can write, such as /usr/local/bin"
	}
	owner := errors.New("it was not checked")
	if rootAlone != nil {
		owner = rootAlone(path)
	}
	if owner != nil {
		return why + ": install the .deb, which brings its profile (recommended), or install the binary as root into a directory only root can write, such as /usr/local/bin, and allow that path (olivares doctor run from there names the command). No AppArmor profile is offered for " + path + ": " + owner.Error() + ", and any program written there would run with the user namespaces this host keeps from ordinary programs"
	}
	return why + ": install the .deb, which brings its profile (recommended), or allow " + path + " once, as root, then restart the engine: " + step
}
