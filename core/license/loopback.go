// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import "net/netip"

// LoopbackHTTPHost reports whether host, as url.URL.Hostname returns it, is a literal loopback address
// (127.0.0.0/8 or ::1). Those are the only hosts a license key or a package credential may reach over plain http.
// A name is never one, localhost included: what a name resolves to is not pinned when the request leaves.
func LoopbackHTTPHost(host string) bool {
	a, err := netip.ParseAddr(host)
	return err == nil && a.Zone() == "" && a.Unmap().IsLoopback()
}
