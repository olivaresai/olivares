// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// offerEditionModules gives the selection of this deployment the modules that the edition
// licensed runs by default (thisEdition.freshInstallModules) and that no edition it was given
// before has: once for each edition, recorded in ModulesOfferedAt. It only adds. A selection
// recorded before ModulesOfferedAt was kept may already say no to them, so there they are
// added only while it is still the default one (licensedModulesToAdd), or that one with what
// the first activation added to it, which nobody chose either. While no administrator
// has saved a selection (PreviewsHidden), a missing one is nobody's choice, whatever was
// offered: 1.0.6 recorded the offer of modules it did not add. It reports what it added and
// whether the document changed; "" is no answer about the license and changes nothing.
func (doc *productSettingsDoc) offerEditionModules(licensed string) (added []string, changed bool) {
	if licensed == "" || doc.Modules == nil {
		return nil, false
	}
	if thisEdition.freshInstallModules == nil {
		// This build runs no edition's modules: the licensed build gives them at its first start.
		licensed = license.EditionCommunity
	}
	offered := doc.ModulesOfferedAt
	covered := offered != "" && license.EditionCovers(offered, licensed)
	if offered == "" && !doc.PreviewsHidden {
		var given []string
		if doc.ActivationDefaultsApplied && thisEdition.activationDefaults != nil {
			given = thisEdition.activationDefaults(nil, doc.Activation)
		}
		added = licensedModulesToAdd(doc.Modules.Selected, licensed, given...)
	} else {
		had := freshModuleSelection(offered)
		if doc.PreviewsHidden {
			had = standardModuleSelection()
		}
		for _, name := range freshModuleSelection(licensed) {
			if !slices.Contains(had, name) && !slices.Contains(doc.Modules.Selected, name) {
				added = append(added, name)
			}
		}
		if covered && len(added) == 0 {
			return nil, false
		}
	}
	if len(added) > 0 {
		sel := *doc.Modules
		sel.Selected = sortedUnion(sel.Selected, added)
		doc.Modules = &sel
	}
	if !covered {
		doc.ModulesOfferedAt = licensed
	}
	return added, true
}

// followLicense is the licenseService.afterApply of a running engine: when the edition a
// license entitles changes (a license installed, removed or reloaded), the module selection is
// given that edition's modules (offerEditionModules), as the next start would. It goes through
// the same recorded, audited, live path as the console's module selection, so no session is
// stopped: what the running engine can follow turns on now, and what it can only build when it
// starts (bootBoundModules) turns on at once when no session runs and at the next start
// otherwise.
func followLicense(svc moduleSelectionService, log *slog.Logger) func(context.Context, string) {
	return func(ctx context.Context, licensed string) {
		if thisEdition.freshInstallModules == nil {
			return
		}
		doc, found, err := svc.settings.load(ctx)
		if err != nil {
			log.Warn("modules: the selection could not be read after a license change; it is left as it was", "err", err)
			return
		}
		if !found || doc.Modules == nil {
			doc.Modules = &moduleSelectionDoc{Version: moduleProfileVersion, Selected: svc.current().Selected()}
		}
		known, _ := knownModules(doc.Modules.Selected)
		added, changed := doc.offerEditionModules(licensed)
		if !changed {
			return
		}
		actor, err := auth.NewSystemOperator("license/modules", "add the modules this edition runs by default when its license is applied")
		if err != nil {
			log.Warn("modules: could not record the modules this license adds", "err", err)
			return
		}
		if len(added) == 0 {
			offered := doc.ModulesOfferedAt
			if err := svc.settings.update(ctx, actor, "deployment.settings.modules.license", map[string]any{"selected": known}, func(current *productSettingsDoc) {
				current.ModulesOfferedAt = offered
			}); err != nil {
				log.Warn("modules: could not record that this license adds no module", "err", err)
			}
			return
		}
		switch _, err := svc.selectModules(ctx, actor, append(slices.Clone(known), added...), doc.ModulesOfferedAt); {
		case errors.Is(err, api.ErrModulesRestartUnavailable):
			log.Warn("modules: the modules this license adds are selected; the ones that do not run yet start with the engine's next start", "modules", added, "err", err)
		case err != nil:
			log.Warn("modules: the modules this license adds were not applied; turn them on in Settings > Modules", "modules", added, "err", err)
		default:
			log.Info("modules: the license adds the modules this edition runs by default; Settings > Modules turns any of them off", "modules", added)
		}
	}
}
