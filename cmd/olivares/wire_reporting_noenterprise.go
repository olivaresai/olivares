// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/governance"
)

// Reports are part of Olivares AI Business, and the Community export
// withholds them: the registry placeholder holds the reporting namespace and
// its tables, and this build adds no reporting port, holds no module and schedules no
// report.

// reportingPorts holds nothing in a Community build.
type reportingPorts struct{} //nolint:unused // used by cmd/olivares/reportingadapters.go (//go:build enterprise)

// reportingSet holds nothing in a Community build.
type reportingSet struct{}

func (s reportingSet) forProfile(moduleProfile) reportingSet { return s }

// newReportingModule builds nothing in a Community build.
func newReportingModule(complianceSet, *governance.Module, mcpc.ToolPinVerifier, *slog.Logger) (reportingSet, []api.Module) {
	return reportingSet{}, nil
}

// bindReportPeople binds nothing in a Community build: it holds no reporting module to
// read the organization's people for.
func bindReportPeople(*bootState) {}

// bindReportScheduleMail binds nothing in a Community build: it holds no reporting
// module to mail scheduled reports from.
func bindReportScheduleMail(*bootState) {}
