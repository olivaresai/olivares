// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The compliance module (retention, legal holds, erasure with key shred, the frameworks and
// their evidence) is part of Olivares AI Business, and the
// Community export withholds it: the registry placeholder holds the compliance namespace
// and its tables, and this build adds no compliance port and holds no module. What every
// edition does with the records it stores stays (storedrecords.go): a stored legal hold
// vetoes every destruction path, blocks the retirement of the account it names, and a
// restore applies every tombstoned erasure again.

// The types of editionPorts' compliance fields hold nothing in a Community build: nothing here
// fills or reads them (wire_compliance_enterprise.go declares the licensed ones).
type (
	complianceProfileResolverPort      = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceRetentionGovernorPort    = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceRegulatoryPackagerPort   = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	compliancePOAMBuilderPort          = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceAIMSPackagerPort         = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceDepthPackagerPort        = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceNIS2IncidentPackagerPort = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceCryptoShredBinder        = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	complianceLongHorizonHoldPort      = struct{} //nolint:unused // the type of an editionPorts field, used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
)

// complianceSet holds nothing in a Community build.
type complianceSet struct{}

func (s complianceSet) forProfile(moduleProfile) complianceSet { return s }

// useData binds nothing in a Community build.
func (complianceSet) useData(api.ModuleData) {}

// onHoldLifecycle binds nothing in a Community build: it places no legal hold.
func (complianceSet) onHoldLifecycle(
	func(context.Context, model.TenantID, sessions.HoldDetachTarget) (sessions.HoldPlacementOutcome, error),
	func(model.TenantID) []sessions.NotDetachedFile,
) {
}

// useErasedSpace gives nothing to a Community build, which executes no erasure: the replay of a
// restore has its own (complianceRecords).
func (complianceSet) useErasedSpace(store.ErasedSpaceReclaimer) {}

// newComplianceModules constructs nothing in a Community build.
func newComplianceModules(*approvalBridge, holdChecker, *accountEraserAdapter, *erasureTombstoneLog, claudeEraserConfig, claudeFilesConfig, *slog.Logger) (complianceSet, []api.Module) {
	return complianceSet{}, nil
}

// scheduleRetentionSweep runs no sweep in a Community build: retention schedules are
// Business, so it warns once about the purge schedules the store holds.
func (b *bootState) scheduleRetentionSweep(ctx context.Context) {
	warnStoredPurgeSchedules(ctx, b.st, b.set.complianceRecords, b.log)
}

// registerLongHorizonHold registers nothing in a Community build: it has no legal holds
// to reconcile onto the archive.
func (*bootState) registerLongHorizonHold() {}

// bindComplianceCryptoShred binds nothing in a Community build: it has no crypto-shred
// coordinator.
func (*bootState) bindComplianceCryptoShred(audit.ArchiveSink) {}
