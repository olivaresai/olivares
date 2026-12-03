// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// wireLeaverToReplace answers the question a removal asks before it ends a person's reach
// (core/auth to_replace.go): the secrets the person's sessions were given, from
// their run rows, and, in an edition with shared vaults, the vaults the person can read now,
// with the shares that reach them and their item names (editionPorts.vaultsCouldRead). Names
// only; no value is opened.
func wireLeaverToReplace(authr *auth.Authenticator, sess *sessions.Module, gov *governance.Module) {
	if authr == nil || sess == nil {
		return
	}
	authr.UseToReplace(func(ctx context.Context, tenant model.TenantID, user model.ID) (auth.ToReplace, error) {
		var out auth.ToReplace
		var err error
		if out.SessionSecrets, err = sess.SecretsOfLauncher(ctx, tenant, user); err != nil {
			return out, err
		}
		if thisEdition.vaultsCouldRead != nil && gov != nil {
			if out.Vaults, err = thisEdition.vaultsCouldRead(ctx, gov, tenant, user); err != nil {
				return out, err
			}
			out.VaultItems = auth.VaultItemNames(out.Vaults)
		}
		return out, nil
	})
}
