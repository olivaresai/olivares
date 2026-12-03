// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"crypto/ed25519"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/governance"
)

// The Community registry supplies the catalog namespace and its table declarations.
func newCatalogWiring(ed25519.PrivateKey, *governance.Module, sourcescopeModulePort) (func(http.Handler), []api.Module) {
	return nil, nil
}

func (*bootState) bindCatalogToolInstaller() {}
