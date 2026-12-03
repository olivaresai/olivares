// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

// licenseRenewalDiagnostic is an optional edition capability. The holder's edition
// implementation reads a non-sensitive, credential-scoped diagnostic offline;
// status reads must never initiate renewal or change entitlements. Community has
// no renewal client and therefore supplies no implementation.
func licenseRenewalDiagnostic(holder *licenseHolder) string {
	if provider, ok := any(holder).(interface{ LicenseRenewalDiagnostic() string }); ok {
		return provider.LicenseRenewalDiagnostic()
	}
	return ""
}
