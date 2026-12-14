// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !release

package entitledrepo

import (
	_ "embed"
	"os"
	"strings"
)

// devKey is the rehearsal key of the private candidate channel (26CC3DEBB937AA6C3576087E99FB18A1B60F80BC).
//
//go:embed keys/rc-test.asc
var devKey []byte

// EnvPackageRepositoryKey names an armored public key file a development build trusts instead, for a test
// channel signed with a key of its own. A release build does not read it (key_release.go).
const EnvPackageRepositoryKey = "OLIVARES_PACKAGE_REPOSITORY_KEY"

// PackageRepositoryKey is the OpenPGP public key the private channel is verified with: in a development build the
// rehearsal key, or the file $OLIVARES_PACKAGE_REPOSITORY_KEY names.
func PackageRepositoryKey() []byte {
	if p := strings.TrimSpace(os.Getenv(EnvPackageRepositoryKey)); p != "" {
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "BEGIN PGP PUBLIC KEY BLOCK") {
			return b
		}
	}
	return devKey
}
