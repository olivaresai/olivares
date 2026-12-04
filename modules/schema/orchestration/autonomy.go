// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package orchestration

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// maxRefLen bounds an agent reference the reader looks up.
const maxRefLen = 1024

// AutonomyDeclarations contains only active schedule intent for one exact agent
// reference. It says nothing about fired work, safety or external orchestration.
type AutonomyDeclarations struct {
	State      string
	Scheduled  bool
	Autonomous bool
}

// DeclaredAutonomy reads one bounded, tenant-pinned page of native declarations.
// none_declared means no active declaration in this scope, never non-autonomy.
// partial means the native page did not cover all matching declarations. Positive
// flags remain declaration evidence; absence in that page proves nothing.
// data is the tenant-scoped handle the reader is given; a nil handle is an error.
func DeclaredAutonomy(ctx context.Context, data api.ModuleData, tenant model.TenantID, agentRef string) (AutonomyDeclarations, error) {
	result := AutonomyDeclarations{State: "unknown"}
	if data == nil {
		return result, errors.New("orchestration autonomy source unavailable")
	}
	ref := strings.TrimSpace(agentRef)
	if tenant.IsZero() || ref == "" || utf8.RuneCountInString(ref) > maxRefLen {
		return result, nil
	}
	err := data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(ScheduleKind)
		if err != nil {
			return err
		}
		records, page, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(ColSubjectKind, "agent"), eq(ColSubjectRef, ref), eq(ColDesiredStat, "active")}, Limit: listCap})
		if err != nil {
			return err
		}
		result.State = "none_declared"
		for _, rec := range records {
			result.State = "declared"
			result.Scheduled = true
			switch rec.String(ColTriggerKind) {
			case "cron", "event":
				result.Autonomous = true
			}
		}
		if page.HasMore {
			result.State = "partial"
		}
		return nil
	})
	if err != nil {
		return AutonomyDeclarations{State: "unknown"}, err
	}
	return result, nil
}
