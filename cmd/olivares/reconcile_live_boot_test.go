// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The first start of a paid edition prepares the store once. The licensed defaults write the
// activation file during that start, after bootModuleProfile built the modules from the file
// as it was; the modules the activation adds are not boot-bound, so the engine runs them
// before serving instead of restarting, which prepared the whole store a second time (6 to 9
// minutes without service on 4 GiB guests).
func TestReconcileBeforeServingAppliesLiveActivatedModulesWithoutDoubleBoot(t *testing.T) {
	prevEdition := thisEdition.name
	thisEdition.name = "enterprise"
	t.Cleanup(func() { thisEdition.name = prevEdition })

	prevActivationModules := thisEdition.activationModules
	thisEdition.activationModules = func(addon string) []string {
		switch addon {
		case "reporting":
			return []string{"reporting", "notify"}
		case "nis2incident":
			return []string{"compliance"}
		default:
			return nil
		}
	}
	t.Cleanup(func() { thisEdition.activationModules = prevActivationModules })

	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	// Simulate an existing Community node whose module-profile.json has only standard modules.
	if err := saveNodeModuleSelection(dir, standardModuleSelection(), productSettingsT); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(context.Background(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             discardLogger(),
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if eng.moduleProfile.Active("compliance") || eng.moduleProfile.Active("reporting") {
		t.Fatalf("precondition failed: booted profile unexpectedly already activated compliance/reporting: %v", eng.moduleProfile.ActiveNames())
	}

	// Simulate armLicensedDefaults writing enterprise-activation.json during boot after
	// bootModuleProfile already ran (so the node file is newer than the empty DB record).
	nis2Active := ActivationEntry{Addon: "nis2incident", Env: "OLIVARES_NIS2INCIDENT_CONFIG", Value: "/x/nis2.json", State: ActivationActive}
	saveFile(t, dir, activationWith(reportingActive, nis2Active))

	// reconcileBeforeServing must import the activation and apply the live module additions
	// without requesting a self-restart.
	if err := reconcileBeforeServing(context.Background(), eng, discardLogger()); err != nil {
		t.Fatalf("reconcileBeforeServing returned %v, want nil (no double boot)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, settingsRestartMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reconcileBeforeServing created restart marker %s: err=%v", settingsRestartMarker, err)
	}
	for _, wantMod := range []string{"compliance", "reporting", "notify"} {
		if !eng.moduleOn(wantMod) {
			t.Errorf("module %q is not active in live profile after reconcileBeforeServing", wantMod)
		}
		if !eng.moduleProfile.Active(wantMod) {
			t.Errorf("module %q is not active in eng.moduleProfile after reconcileBeforeServing", wantMod)
		}
		if eng.live != nil && !eng.live.Runs(wantMod) {
			t.Errorf("runtime is not running module %q after reconcileBeforeServing", wantMod)
		}
	}
}

// A change of a boot-bound module (eventing), which the running engine cannot follow, still
// restarts before serving.
func TestReconcileBeforeServingStillRestartsForBootBoundModuleChanges(t *testing.T) {
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	// Boot with boot-bound "eventing" explicitly selected.
	if err := saveNodeModuleSelection(dir, append(standardModuleSelection(), "eventing"), productSettingsT); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(context.Background(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             discardLogger(),
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Deployment settings record turns off boot-bound "eventing".
	p := newProductSettings(eng.store, dir)
	if err := p.writeModules(context.Background(), operator(t), "deployment.settings.modules", []string{"consoleviews"}); err != nil {
		t.Fatal(err)
	}

	var restart *selfRestartError
	err = reconcileBeforeServing(context.Background(), eng, discardLogger())
	if !errors.As(err, &restart) {
		t.Fatalf("boot-bound module change returned %v, want selfRestartError", err)
	}
}

type standbyActivationStore struct {
	store.Store
	leader *electedByTest
}

func (s *standbyActivationStore) Leader() store.LeaderElector { return s.leader }

func (s *standbyActivationStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if !s.leader.leads {
		return store.ErrNotLeader
	}
	return s.Store.Mutate(ctx, tenant, fn)
}

// A standby whose deployment settings call for another module applies or refuses the
// change without logging a ledger error, journals the audit record in the data
// directory, and the server that leads appends it to the ledger once.
func TestStandbyLiveModuleChangeReachesTheLedgerOnceWhenAServerLeads(t *testing.T) {
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	if err := saveNodeModuleSelection(dir, standardModuleSelection(), productSettingsT); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	eng, err := boot(context.Background(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             log,
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// Record a live-applicable module ("notify") in deployment settings while module-profile.json
	// still holds standardModuleSelection(), simulating a standby starting after another server changed settings.
	p := newProductSettings(eng.store, dir)
	if err := p.writeModules(context.Background(), operator(t), "deployment.settings.modules", append(standardModuleSelection(), "notify")); err != nil {
		t.Fatal(err)
	}
	if err := saveNodeModuleSelection(dir, standardModuleSelection(), productSettingsT); err != nil {
		t.Fatal(err)
	}

	st := &standbyActivationStore{Store: eng.store, leader: &electedByTest{eng.store.Leader(), false}}
	eng.store = st
	if eng.live != nil {
		eng.live.settings.st = st
		eng.live.log = log
	}
	said.Reset()

	if err := reconcileBeforeServing(context.Background(), eng, log); err != nil {
		t.Fatalf("standby reconcileBeforeServing = %v, want nil", err)
	}
	if !eng.moduleOn("notify") {
		t.Fatal("standby did not turn on notify")
	}
	if strings.Contains(said.String(), "level=ERROR") {
		t.Fatalf("standby logged an error: %s", said.String())
	}

	countApplied := func() (int, model.AuditEvent) {
		t.Helper()
		var n int
		var last model.AuditEvent
		err := st.Custody(context.Background(), model.SystemTenantID, func(sc store.CustodyScope) error {
			return sc.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
				if ev.Action == "deployment.settings.modules.apply.applied" {
					n++
					last = ev
				}
				return nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		return n, last
	}
	if n, _ := countApplied(); n != 0 {
		t.Fatalf("ledger already has %d applied entries while still on standby", n)
	}

	// Now a server leads: dataDirectoryWatch drains the journal once, and a second look adds nothing.
	st.leader.leads = true
	w := newDataDirectoryWatch(newProductSettings(st, dir), st.Leader(), nil, log)
	if err := w.look(context.Background()); err != nil {
		t.Fatalf("leader look: %v", err)
	}
	if err := w.look(context.Background()); err != nil {
		t.Fatalf("second leader look: %v", err)
	}
	drainActivationAuditJournal(context.Background(), st, dir, log)

	if strings.Contains(said.String(), "level=ERROR") {
		t.Fatalf("leader drain logged an error: %s", said.String())
	}
	n, ev := countApplied()
	if n != 1 {
		t.Fatalf("ledger has %d deployment.settings.modules.apply.applied entries after leading, want 1", n)
	}
	if ev.Actor != "system:module-activation" || ev.ActorKind != model.ActorSystem || ev.TargetKind != "core.deployment_settings" {
		t.Fatalf("ledger event = %+v, want system:module-activation on core.deployment_settings", ev)
	}
}
