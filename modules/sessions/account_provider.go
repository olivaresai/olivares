// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// THE PROVIDER AN ACCOUNT RUNS ON, said by the engine on the account's own read.
// An account bound to a registered provider runs on that record: its kind and its name, as
// the administrator registered them (a Claude Code account on an OpenRouter key says
// OpenRouter, not Anthropic). An account bound to none signs in at its tool's own service,
// which is that tool's vendor (core/driverfacts Vendor): its kind, and no name. A bound
// record this read cannot find, or one revoked, says nothing rather than a guess. The
// console says what this read says and computes nothing.

// accountProvider is the provider_kind and provider_name of an account's read.
func (m *Module) accountProvider(ctx context.Context, tenant model.TenantID, driver, recordRef string) (kind, name string) {
	if recordRef != "" {
		rec, err := m.GetProviderRecord(ctx, tenant, recordRef)
		if err != nil || rec.RevokedAt != "" {
			return "", ""
		}
		return rec.Kind, rec.DisplayName
	}
	if f, ok := driverfacts.Lookup(driver); ok {
		return f.Vendor, ""
	}
	return "", ""
}

// profileDTO is a profile's read with the provider it runs on.
func (m *Module) profileDTO(ctx context.Context, p ProviderProfile) providerProfileDTO {
	dto := m.toProfileDTO(p)
	dto.ProviderKind, dto.ProviderName = m.accountProvider(ctx, p.Tenant, p.Driver, p.ProviderRecordRef)
	return dto
}

// accountDTO is a named account's read with the provider it runs on.
func (m *Module) accountDTO(ctx context.Context, a ProviderAccount) providerAccountDTO {
	dto := toProviderAccountDTO(a)
	dto.ProviderKind, dto.ProviderName = m.accountProvider(ctx, a.ProviderProfile.Tenant, a.Driver, a.ProviderRecordRef)
	return dto
}
