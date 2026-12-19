// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

// In Community (!enterprise) builds, air-gap kit assembly, import, registry
// mirroring, and offline leases are refused with exit code 9 naming Olivares AI
// Enterprise while `olivares airgap verify` and `olivares airgap status` remain
// available offline.
func init() {
	airgapBundleCmdFn = defaultAirgapBundleStubCmd
	airgapImportCmdFn = defaultAirgapImportStubCmd
	airgapMirrorCmdFn = defaultAirgapMirrorStubCmd
	airgapLeaseCmdFn = defaultAirgapLeaseStubCmd
}
