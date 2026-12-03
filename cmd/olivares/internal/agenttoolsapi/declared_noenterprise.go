// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package agenttoolsapi

import (
	"context"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

type declarationResolver struct{} //nolint:unused // carries toolDeclaration in declared_enterprise.go (//go:build enterprise)

func (*Module) declaration(context.Context, api.ModuleContext, model.TenantID, string, string) (*toolinstall.ToolDeclaration, error) {
	return nil, toolinstall.DeclaredToolRefusal()
}
