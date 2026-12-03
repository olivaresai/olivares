// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Shared vaults are Business (EDITIONS X7, ent:shared-vaults), and the Community build does not
// carry them (EDITIONS rule 5 and section 3.15: it refuses the module's reads too). In this build
// a vault item is only ever its owner's: vault/<user-id>/. An item of a shared vault that a
// licensed server stored (vault/<vault-id>/<item>) is no person's here, so a grant at the vault's
// folder opens nothing. Writing, revealing, reading the code of or removing the item answers 403
// edition_required naming Olivares AI Business (rule 5: below its edition a capability refuses new
// work naming the edition), and the list leaves it out. The item stays in the store and in
// `olivares dr backup`, and the same server reads it again with a license. The licensed code is
// vault_shared_enterprise.go.

// sharedVaultRefusal is the answer to any use of a stored shared vault's item in this build.
var sharedVaultRefusal = NewEditionRequired(license.EditionBusiness, "shared-vaults", "A shared vault")

// mayUseVaultItem decides whether p holds right on the vault item name: the owner of a personal
// item, and nobody else. An item of a stored shared vault answers sharedVaultRefusal; any other
// name that is not the caller's is refused as another person's item is. No folder is ever
// returned, so nothing is written to a shared vault's ledger.
func (s *Server) mayUseVaultItem(ctx context.Context, p auth.Principal, tenant model.TenantID, name string, _ auth.TrusteeRight) (auth.ResourceAttrs, bool, error) {
	if ownsVaultItem(p, name) {
		return auth.ResourceAttrs{}, true, nil
	}
	shared, err := s.storedSharedVault(ctx, tenant, name)
	if err != nil {
		return auth.ResourceAttrs{}, false, err
	}
	if shared {
		return auth.ResourceAttrs{}, false, sharedVaultRefusal
	}
	return auth.ResourceAttrs{}, false, nil
}

// storedSharedVault reports whether name is an item of a shared vault stored in tenant: a folder
// resource whose URI carries auth.SharedVaultURIPrefix, named by the canonical spelling of its id.
// It only reads the stored folder; it opens nothing.
func (s *Server) storedSharedVault(ctx context.Context, tenant model.TenantID, name string) (bool, error) {
	rest, ok := strings.CutPrefix(name, auth.PersonalVaultPrefix)
	if !ok || name != strings.TrimSpace(name) {
		return false, nil
	}
	owner, item, ok := strings.Cut(rest, "/")
	id, err := model.ParseID(owner)
	if !ok || item == "" || err != nil || id.String() != owner {
		return false, nil
	}
	var folder model.Resource
	err = s.st.View(ctx, tenant, func(sc store.Scope) (e error) {
		folder, e = sc.Resources().Get(ctx, id)
		return e
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return folder.Kind == "folder" && strings.HasPrefix(folder.URI, auth.SharedVaultURIPrefix), nil
}

// recordSharedVaultUse records the use of a shared vault's item. This build opens none, so there
// is never one to record.
func (s *Server) recordSharedVaultUse(context.Context, auth.Principal, model.TenantID, auth.ResourceAttrs, string) error {
	return nil
}

// vaultLister decides which vault items one list shows: the caller's own.
type vaultLister struct {
	p auth.Principal
}

func (s *Server) newVaultLister(p auth.Principal, _ model.TenantID) *vaultLister {
	return &vaultLister{p: p}
}

// visible reports whether the list shows the vault item name to the caller.
func (l *vaultLister) visible(_ context.Context, name string) (bool, error) {
	return ownsVaultItem(l.p, name), nil
}
