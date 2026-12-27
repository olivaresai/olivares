// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// What the store holds sealed under each engine-held key, counted without opening anything.
// A start that finds a key file holding no whole key asks it (the composition root's
// settleSealerKeys): with nothing sealed under the key, nothing is lost and a new key may
// take its place; with anything sealed, a new key would hide that it can no longer be
// opened, so none is made.

// SecretStoreHoldings counts the stored secrets (every scope; the store's check value is not
// a secret) and says whether the store records its key's check value.
func SecretStoreHoldings(ctx context.Context, st authViewer) (sealed int, checkRecorded bool, err error) {
	err = st.AuthView(ctx, func(as store.AuthScope) error {
		sealed, checkRecorded = 0, false
		return store.WalkPages(ctx, as.Secrets().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, r := range rows {
					if isSecretKeyCheck(r) {
						checkRecorded = true
						continue
					}
					sealed++
				}
				return nil
			})
	})
	return sealed, checkRecorded, err
}

// SealedTOTPFactors counts the second factors whose seed is sealed (one per enrolled account).
func SealedTOTPFactors(ctx context.Context, st authViewer) (int, error) {
	n := 0
	err := st.AuthView(ctx, func(as store.AuthScope) error {
		n = 0
		return store.WalkPages(ctx, as.TOTPCredentials().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.TOTPCredential) error {
				for _, r := range rows {
					if r.SeedSealed != "" {
						n++
					}
				}
				return nil
			})
	})
	return n, err
}

// SealedSSOSecrets counts the single sign-on configurations that hold a sealed secret (an
// OIDC client secret, a SAML service provider key).
func SealedSSOSecrets(ctx context.Context, st authViewer) (int, error) {
	n := 0
	err := st.AuthView(ctx, func(as store.AuthScope) error {
		n = 0
		return store.WalkPages(ctx, as.FederationConfigs().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.FederationConfig) error {
				for _, r := range rows {
					if r.OIDCClientSecretSealed != "" || r.SAMLSPKeySealed != "" || r.SAMLSPSignKeySealed != "" {
						n++
					}
				}
				return nil
			})
	})
	return n, err
}
