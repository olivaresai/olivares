// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// liveModuleEstate boots one installation that runs every module and serves the
// console's module selection with a restart hook that only counts; a nil count
// boots an engine that cannot restart itself.
func liveModuleEstate(t *testing.T, cfg bootConfig, restarts *int) (*consentEstate, model.TenantID) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "")
	}
	cfg.ApplyModuleProfile = true
	cfg.Restart = nil
	if restarts != nil {
		cfg.Restart = &selfRestart{cancel: func() { *restarts++ }}
	}
	if err := saveNodeModuleSelection(cfg.DataDir, allModuleSelection(), time.Now()); err != nil {
		t.Fatal(err)
	}
	e := &consentEstate{t: t, engine: cfg.Engine}
	e.eng = reconcileModuleUpgradeEngine(t, cfg, startModuleUpgradeEngine(t, cfg))
	e.h = e.eng.api.Handler()
	t.Cleanup(func() { _ = e.eng.Close() })
	prepareCompliancePacksTestEntitlement(t)
	e.setupRoot()
	return e, e.createOrg("module-live")
}

// A boot-bound module (eventing) is never applied to the running engine. Turned
// off on an engine that cannot restart now (the restart would stop a running
// session, or the engine cannot restart itself), the change is saved, the reply is
// a success that says it needs a restart, the module keeps running until the next
// start, and the read side says it does not apply live. (The session count is
// checked in TestModuleSelectionSaysHowManySessionsRun.)
func TestABootBoundModuleChangeWaitsForTheNextStart(t *testing.T) {
	moduleUpgradeBackends(t, func(t *testing.T, cfg bootConfig, _ enginetest.DSNs) {
		e, tenant := liveModuleEstate(t, cfg, nil)
		without := slices.DeleteFunc(allModuleSelection(), func(n string) bool { return n == "eventing" || n == "siemforward" })
		r := e.do(http.MethodPut, "/v1/console/modules", e.admin, "", map[string]any{"selected": without})
		if r.code != http.StatusOK || r.body["restart_required"] != true || r.body["restarting"] == true {
			t.Fatalf("turn eventing off on an engine that cannot restart = %d %s; want 200 with restart_required", r.code, r.raw)
		}
		if st := moduleState(r.body, "eventing"); st["selected"] != false || st["running"] != true {
			t.Fatalf("the reply says eventing %v; want deselected and still running", st)
		}
		// Every other module of the change did not follow either: the engine
		// runs one whole selection, the one it started with.
		if got := moduleStatus(e.eng, moduleCatalog["siemforward"].Name); got != runtime.StatusRunning {
			t.Fatalf("siemforward runtime = %q, want running until the next start", got)
		}
		if got := moduleStatus(e.eng, moduleCatalog["eventing"].Name); got != runtime.StatusRunning {
			t.Fatalf("eventing runtime = %q, want running until the next start", got)
		}
		if got := recordedSelection(t, newProductSettings(e.eng.store, e.eng.dataDir)); slices.Contains(got, "eventing") {
			t.Fatalf("the change was not saved for the next start: %v", got)
		}
		read := e.do(http.MethodGet, "/v1/console/modules", e.admin, tenant, nil)
		st := moduleState(read.body, "eventing")
		if read.code != http.StatusOK || st["selected"] != false || st["running"] != true || st["applies_live"] != false {
			t.Fatalf("eventing after the saved change = %v (%d %s), want selected false, running true, applies_live false", st, read.code, read.raw)
		}
		var refused int
		err := e.eng.store.Custody(t.Context(), model.SystemTenantID, func(sc store.CustodyScope) error {
			return sc.Audit().Walk(t.Context(), 1, func(ev model.AuditEvent) error {
				if ev.Action == "deployment.settings.modules.apply.refused" {
					refused++
				}
				return nil
			})
		})
		if err != nil || refused != 1 {
			t.Fatalf("refused live applies in the ledger = %d (err %v), want 1", refused, err)
		}
	})
}

// An installation whose module selection an earlier release recorded keeps it
// on upgrade: the modules a new installation adds are not turned on
// behind the administrator. Turning one on afterwards applies to the running
// engine, with no restart.
func TestAnUpgradeKeepsItsModuleSelectionAndTurnsModulesOnLive(t *testing.T) {
	moduleUpgradeBackends(t, func(t *testing.T, cfg bootConfig, _ enginetest.DSNs) {
		cfg.ApplyModuleProfile = true
		published := reconcileModuleUpgradeEngine(t, cfg, startModuleUpgradeEngine(t, cfg))
		// The selection a 0.9 installation recorded: its standard modules.
		earlier := []string{"capabilities", "claude-policy", "consoleviews", "documents", "eventing", "identity", "liveingest", "skills"}
		if err := newProductSettings(published.store, published.dataDir).writeModules(t.Context(), operator(t), "deployment.settings.modules", earlier); err != nil {
			t.Fatal(err)
		}
		if err := saveNodeModuleSelection(cfg.DataDir, earlier, time.Now()); err != nil {
			t.Fatal(err)
		}
		_ = published.Close()

		restarts := 0
		cfg.Restart = &selfRestart{cancel: func() { restarts++ }}
		e := &consentEstate{t: t, engine: cfg.Engine}
		e.eng = reconcileModuleUpgradeEngine(t, cfg, startModuleUpgradeEngine(t, cfg))
		e.h = e.eng.api.Handler()
		t.Cleanup(func() { _ = e.eng.Close() })
		e.setupRoot()
		tenant := e.createOrg("module-upgrade")
		p := newProductSettings(e.eng.store, e.eng.dataDir)
		if got := recordedSelection(t, p); !slices.Equal(got, earlier) {
			t.Fatalf("upgraded selection = %v, want the recorded %v", got, earlier)
		}
		for _, ns := range []string{"health", "observability"} {
			if !slices.Contains(notEnabledOf(t, e), ns) {
				t.Fatalf("%s runs after the upgrade; the recorded selection has it off", ns)
			}
		}

		r := e.do(http.MethodPut, "/v1/console/modules", e.admin, "", map[string]any{"selected": append(slices.Clone(earlier), "health")})
		if r.code != http.StatusOK || r.body["restarting"] == true || restarts != 0 {
			t.Fatalf("turn health on after the upgrade = %d %s, restarts %d; want 200, applied live, no restart", r.code, r.raw, restarts)
		}
		if got := moduleStatus(e.eng, moduleCatalog["health"].Name); got != runtime.StatusRunning {
			t.Fatalf("health runtime = %q, want running", got)
		}
		if code, errCode := getAsAdmin(t, e, tenant.String(), "/v1/m/health/checks"); errCode == "module_not_enabled" || code >= http.StatusInternalServerError {
			t.Fatalf("GET /v1/m/health/checks after the live turn-on = %d %s", code, errCode)
		}
	})
}
