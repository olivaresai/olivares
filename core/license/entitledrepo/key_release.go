// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build release

package entitledrepo

import _ "embed"

// releaseKey is the production package repository key (AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8), byte for byte as
// packages.olivares.ai publishes it.
//
//go:embed keys/release.asc
var releaseKey []byte

// PackageRepositoryKey is the OpenPGP public key the private channel is verified with. A release build trusts
// the production key alone; no variable changes it.
func PackageRepositoryKey() []byte { return releaseKey }
