// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// OwnVaultUseAction is the ledger action of UseOwnVaultItem: the engine used an item of
// the actor's own vault at their request. It is not secret.reveal, which says a person
// read a value back: here nobody is shown the value.
const OwnVaultUseAction = "secret.own_use"

// UseOwnVaultItem opens the item called label in the actor's own vault for the engine to
// use on that person's request, and records it. It is the one way the engine uses a secret
// that people read, and its three conditions are held here, not by its caller:
//
//   - the item is the actor's own: the name is built from the actor's id
//     (PersonalVaultName), so no label reaches another person's item, a shared vault or
//     a secret that agents use;
//   - the actor is a signed-in person: a token, an agent and a session own no vault
//     (IsVaultOwner), and the deployment's store has none;
//   - the use is recorded as OwnVaultUseAction by that person, without the value, and
//     the value is returned only when that entry was written. The item's last use reads
//     SecretUsedByEngine.
//
// It asks for no step-up and spends none of the reveal budget: both guard a value shown
// to a person, and this value is shown to nobody. What the caller does with it is the
// caller's to bound, and every caller is listed in the product's one list of the places a
// stored value is opened (cmd/olivares, secretValuePlaces). It fails closed like Reveal.
func (s *SecretStore) UseOwnVaultItem(ctx context.Context, actor Principal, scope model.TenantID, label string) ([]byte, error) {
	name, ok := PersonalVaultName(actor, label)
	if !ok || scope == GlobalSecretScope {
		return nil, ClientErrorf(ErrBadSecretName, "only a signed-in person has a vault, in their organization")
	}
	row, value, err := s.open(ctx, scope, name)
	if err != nil {
		return nil, err
	}
	if err := s.recordOpening(ctx, row, actor, OwnVaultUseAction, SecretUseEngine); err != nil {
		clear(value)
		return nil, err
	}
	s.consumeOneUseSecret(ctx, scope, row.Name)
	return value, nil
}
