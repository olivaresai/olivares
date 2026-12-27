//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// This build has no directory groups, so no request is ever sent to one.

type approvalFallback struct{} //nolint:unused // used by modules/governance/approval_fallback.go (//go:build enterprise)

type askedCaller struct{}

func (askedCaller) any() bool                                  { return false }
func (askedCaller) in(model.Record) bool                       { return false }
func (askedCaller) decides(model.Record, string) (bool, error) { return false, nil }

func (*Module) askedGroups(context.Context, api.ModuleContext) askedCaller { return askedCaller{} }

func (*Module) askedApprovers(string) (auth.Approvers, bool) { return auth.Approvers{}, false }

func (*Module) askedPeople(context.Context, api.ModuleContext) map[string][]auth.Principal {
	return nil
}

func (*Module) askFallbackGroups(context.Context, api.ModuleContext) int { return 0 }

func (*Module) escalationTitle(model.Record) string { return "" }

func (*Module) fallbackGroupExists(http.ResponseWriter, *http.Request, model.TenantID, *policyRequest, map[string]any) bool {
	return true
}
