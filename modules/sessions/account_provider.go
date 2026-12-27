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
//
// The state of the bound record travels with them: the account stays active when its provider
// is revoked or disabled, and a start on it is refused, so a page that offers accounts to
// start on has to be told. It is absent where the account runs on its tool's own sign-in,
// and where the record cannot be read.

// accountProvider is the provider_kind, provider_name and provider_state of an account's read.
func (m *Module) accountProvider(ctx context.Context, tenant model.TenantID, driver, recordRef string) (kind, name, state string) {
	if recordRef != "" {
		rec, err := m.GetProviderRecord(ctx, tenant, recordRef)
		if err != nil {
			return "", "", ""
		}
		if rec.RevokedAt != "" {
			return "", "", rec.State
		}
		return rec.Kind, rec.DisplayName, rec.State
	}
	if f, ok := driverfacts.Lookup(driver); ok {
		return f.Vendor, "", ""
	}
	return "", "", ""
}

// profileDTO is a profile's read with the provider it runs on.
func (m *Module) profileDTO(ctx context.Context, p ProviderProfile) providerProfileDTO {
	dto := m.toProfileDTO(p)
	dto.ProviderKind, dto.ProviderName, dto.ProviderState = m.accountProvider(ctx, p.Tenant, p.Driver, p.ProviderRecordRef)
	return dto
}

// AccountLoginFile answers whether an account's home on this node holds its tool's own login,
// by looking for the file the tool keeps it in: it runs no tool and opens no login, so a list
// asks it for every row. known is false when the files do not tell. home and configHome are the
// account's two directories.
type AccountLoginFile func(driver, home, configHome string) (present, known bool)

// accountDTO is a named account's read with the provider it runs on, and whether its home
// holds the tool's own login.
func (m *Module) accountDTO(ctx context.Context, a ProviderAccount) providerAccountDTO {
	dto := toProviderAccountDTO(a)
	dto.ProviderKind, dto.ProviderName, dto.ProviderState = m.accountProvider(ctx, a.ProviderProfile.Tenant, a.Driver, a.ProviderRecordRef)
	dto.LoginPresent = m.accountLoginPresent(a)
	return dto
}

// accountLoginPresent is the login_present of an account's read; nil is not known. Only an
// account that signs in with its tool's own login has one, and only the node that holds its
// home can look.
func (m *Module) accountLoginPresent(a ProviderAccount) *bool {
	if m.Dependencies == nil || m.AccountLogin == nil || a.State != ProfileActive ||
		a.AuthSource != AuthSourceAccountHome || a.ProviderRecordRef != "" {
		return nil
	}
	if env, err := m.localEnvironment(); err != nil || a.EnvironmentRef != env {
		return nil
	}
	present, known := m.AccountLogin(a.Driver, a.UserHome, a.ConfigHome)
	if !known {
		return nil
	}
	return &present
}
