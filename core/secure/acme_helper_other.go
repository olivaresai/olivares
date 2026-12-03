// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package secure

import "errors"

// The DNS-01 helper hands credentials over in Linux memory files (memfd_create): elsewhere the
// providers it builds are refused rather than built in the engine's process.
func startDNS01Helper([]string, [][]byte) (*dns01HelperProvider, error) {
	return nil, errors.New("the DNS-01 helper needs Linux")
}

// RunDNS01Helper refuses: there is no DNS-01 helper outside Linux.
func RunDNS01Helper() int { return 70 }
