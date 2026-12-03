// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

type SessionDecoySource interface {
	PlantSessionDecoys(ctx context.Context, tenant model.TenantID, runRef, home, workDir string) (cleanup func(), err error)
}

func (m *Module) prepareSessionDecoys(_, _ context.Context, _ model.TenantID, _ string, _ *LaunchSpec) error {
	return nil
}
