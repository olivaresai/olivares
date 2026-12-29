// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// liveModuleProfile is the module profile this node runs now. It starts as the
// profile the boot resolved and changes when an activation turns modules on or off
// (liveActivation.Apply). The API, the module page and the periodic jobs ask it, so
// they follow a change without a restart.
type liveModuleProfile struct{ p atomic.Pointer[moduleProfile] }

func newLiveModuleProfile(p moduleProfile) *liveModuleProfile {
	l := &liveModuleProfile{}
	l.p.Store(&p)
	return l
}

// Load is the profile the node runs now.
func (l *liveModuleProfile) Load() moduleProfile { return *l.p.Load() }

// Active reports whether the module with this API namespace runs now.
func (l *liveModuleProfile) Active(namespace string) bool { return l.p.Load().Active(namespace) }

// errBootBound is Apply's refusal of a change the running engine cannot follow:
// it turns on or off a module whose wiring the engine builds when it starts. Only
// this refusal is applied by restarting the engine, or in part (moduleSelectionService).
var errBootBound = errors.New("the engine builds this wiring when it starts, so the change applies at the next start")

// liveActivation applies the deployment settings' modules to the running engine: the
// modules an activation adds start, the ones it takes away pause, and the profile
// the rest of the engine reads follows. The settings are the one source: Apply
// reads the module selection and the activation they record now.
type liveActivation struct {
	// mu serializes Apply: two administrators' changes meet one after the other, each
	// reading the settings the previous one left.
	mu       sync.Mutex
	settings *productSettings
	profile  *liveModuleProfile
	rt       *runtime.Runtime
	log      *slog.Logger
}

// Apply makes the engine run the modules the deployment settings call for. A module
// that fails to change state undoes the ones already changed, so the engine never
// runs half of an activation; the profile changes only when every module followed.
// Its outcome is recorded in the ledger as deployment.settings.modules.apply.<outcome>:
// applied, refused, rolled_back or undo_failed.
func (l *liveActivation) Apply(ctx context.Context) error { return l.apply(ctx, false) }

// ApplyNow is Apply for a change that turns a boot-bound module on or off while the engine
// cannot restart: everything the running engine can follow, it follows (followNow), and the
// rest waits for the next start, named in the ledger's applied entry as waiting. The
// activation overlay waits too: what reads it is built when the engine starts.
func (l *liveActivation) ApplyNow(ctx context.Context) error { return l.apply(ctx, true) }

func (l *liveActivation) apply(ctx context.Context, inPart bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	m, err := l.settings.Activation(ctx)
	if err != nil {
		return fmt.Errorf("read the activation: %w", err)
	}
	doc, found, err := l.settings.load(ctx)
	if err != nil {
		return err
	}
	have := l.profile.Load()
	selected := have.Selected()
	if found && doc.Modules != nil {
		selected, _ = knownModules(doc.Modules.Selected)
	}
	want, err := resolveModuleProfileWith(selected, activationModules(m))
	if err != nil {
		return fmt.Errorf("resolve the modules: %w", err)
	}
	bound := bootBoundChange(have, want)
	if len(bound) > 0 {
		if !inPart {
			l.record(ctx, "refused", map[string]any{"modules": bound})
			return fmt.Errorf("%w: %s", errBootBound, strings.Join(bound, ", "))
		}
		want = followNow(have, want)
	}
	runs := l.engineRuns(have)
	var changed []string
	for _, name := range allModuleSelection() {
		if want.Active(name) == runs(name) {
			continue
		}
		if err := l.rt.SetModuleActive(ctx, moduleCatalog[name].Name, want.Active(name)); err != nil {
			failure := fmt.Errorf("%s: %w", name, err)
			outcome := "rolled_back"
			for _, back := range changed {
				if rerr := l.rt.SetModuleActive(ctx, moduleCatalog[back].Name, !want.Active(back)); rerr != nil {
					// The engine now differs from its profile; the next Apply reads
					// what the engine runs (engineRuns), so it converges.
					l.log.Error("activation: could not undo a module change", "module", back, "err", rerr)
					failure = errors.Join(failure, fmt.Errorf("undo %s: %w", back, rerr))
					outcome = "undo_failed"
				}
			}
			l.record(ctx, outcome, map[string]any{"failed": name, "changed": changed})
			return failure
		}
		changed = append(changed, name)
	}
	if len(bound) == 0 {
		publishActivationOverlay(m)
	}
	l.profile.p.Store(&want)
	if len(changed) > 0 {
		l.log.Info("activation: the running engine now runs the modules the activation calls for", "changed", changed, "now", want.ActiveNames())
		started, stopped := []string{}, []string{}
		for _, name := range changed {
			if want.Active(name) {
				started = append(started, name)
			} else {
				stopped = append(stopped, name)
			}
		}
		meta := map[string]any{"started": started, "stopped": stopped}
		if len(bound) > 0 {
			meta["waiting"] = bound
		}
		l.record(ctx, "applied", meta)
	}
	return nil
}

// Runs reports whether the engine runs the catalog module with this namespace now,
// as the runtime says (engineRuns).
func (l *liveActivation) Runs(name string) bool { return l.engineRuns(l.profile.Load())(name) }

// engineRuns reports whether the engine runs a catalog module now, read from the
// runtime rather than the profile, so a change that could not be undone is seen
// and the next Apply converges. A module the runtime does not hold, or one that
// failed to initialize (it cannot change state), keeps the profile's answer.
func (l *liveActivation) engineRuns(have moduleProfile) func(string) bool {
	status := map[string]runtime.Status{}
	for _, st := range l.rt.Status() {
		if st.Type == sdk.TypeModule {
			status[st.Name] = st.Status
		}
	}
	return func(name string) bool {
		st, ok := status[moduleCatalog[name].Name]
		if !ok || st == runtime.StatusFailed {
			return have.Active(name)
		}
		return st == runtime.StatusRunning
	}
}

// record appends the outcome of one Apply to the ledger. On a standby, where the
// ledger takes no writes, it journals the entry in the data directory so the next
// server that leads appends it without logging a false error.
func (l *liveActivation) record(ctx context.Context, outcome string, meta map[string]any) {
	action := "deployment.settings.modules.apply." + outcome
	err := l.settings.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: "system:module-activation", ActorKind: model.ActorSystem,
			Action: action, TargetKind: "core.deployment_settings",
			Meta: meta,
		})
		return err
	})
	if errors.Is(err, store.ErrNotLeader) && l.settings.dataDir != "" {
		err = recordActivationAuditEntry(l.settings.dataDir, activationAuditRecord{
			At: l.settings.now().UTC().Format(time.RFC3339), Actor: "system:module-activation",
			ActorKind: model.ActorSystem, Action: action, TargetKind: "core.deployment_settings",
			Meta: meta,
		})
	}
	if err != nil {
		l.log.Error("activation: the outcome is not in the ledger", "outcome", outcome, "err", err)
	}
}
