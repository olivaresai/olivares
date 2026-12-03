// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"slices"

	"github.com/olivaresai/olivares/core/auth"
)

// followLicense is the licenseService.afterApply of a running engine: when the edition a
// license entitles changes (a license installed, removed or reloaded), the modules this
// edition names for it (thisEdition.freshInstallModules) are added to the module selection,
// but only while that selection is still the default and only for the ones it does not
// hold. It goes through the same recorded, audited, live path as the console's module
// selection, so no session is stopped and a failure leaves the selection as it was.
func followLicense(svc moduleSelectionService, log *slog.Logger) func(context.Context, string) {
	return func(ctx context.Context, licensed string) {
		if thisEdition.freshInstallModules == nil {
			return
		}
		selected := svc.current().Selected()
		doc, found, err := svc.settings.load(ctx)
		if err != nil {
			log.Warn("modules: the selection could not be read after a license change; it is left as it was", "err", err)
			return
		}
		if found && doc.Modules != nil {
			selected, _ = knownModules(doc.Modules.Selected)
		}
		add := licensedModulesToAdd(selected, licensed)
		if len(add) == 0 {
			return
		}
		actor, err := auth.NewSystemOperator("license/modules", "add the modules this edition runs by default when its license is applied")
		if err != nil {
			log.Warn("modules: could not record the modules this license adds", "err", err)
			return
		}
		if _, err := svc.SelectModules(ctx, actor, append(slices.Clone(selected), add...)); err != nil {
			log.Warn("modules: the modules this license adds were not applied; turn them on in Settings > Modules", "modules", add, "err", err)
			return
		}
		log.Info("modules: the license applied adds the modules this edition runs by default", "modules", add)
	}
}
