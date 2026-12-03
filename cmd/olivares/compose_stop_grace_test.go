// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// TestComposeStopGraceOutlastsTheDrain pins that the shipped Compose files let the
// engine finish its stop. Docker kills a container 10 s after SIGTERM unless
// stop_grace_period says otherwise, and the engine drains its listeners for up to
// shutdownDrainBudget before it stops sessions and closes the store; a kill inside
// that window is an unclean stop on every `docker compose up -d` after a pull. The
// grace leaves the drain budget plus as much again for what follows it. An overlay
// that leaves the key unset keeps the base value.
func TestComposeStopGraceOutlastsTheDrain(t *testing.T) {
	want := 2 * shutdownDrainBudget
	paths, err := filepath.Glob(filepath.Join("..", "..", "deploy", "compose", "docker-compose*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no compose files found: %v", err)
	}
	for _, path := range paths {
		name := filepath.Base(path)
		raw := readComposeOlivares(t, name).StopGracePeriod
		if raw == "" && name != "docker-compose.yml" {
			continue
		}
		if got, err := time.ParseDuration(raw); err != nil || got < want {
			t.Errorf("%s: services.olivares.stop_grace_period = %q (%v); want at least %s", name, raw, err, want)
		}
	}
}

// TestEngineStopFitsTheShippedGrace pins the whole stop of serve inside the smallest stop grace
// shipped, as TestWorktreeSetupWaitLeavesHTTPResponseHeadroom does for its sum. Every step of serve's
// stop after SIGTERM has a named bound, and each is counted here by its name, in the order serve
// runs them:
//   - shutdownDrainBudget: the HTTP and gRPC listeners drain;
//   - editionAuxShutdownBound: the edition's auxiliary listeners drain;
//   - finalCheckpointBound: the final audit checkpoint;
//   - agentToolsCloseBound: the engine's Close ends the agent tools (model servers, install jobs);
//   - runtimeStopBound: the engine's Close waits for its loops and its runtime (the HA label's
//     demotion runs inside this deadline, adding nothing);
//   - editionCloseBound: the edition's resources resign leadership (editionResignBound) and are
//     released, with editionReleaseShare of their own;
//   - releaseBound: the traces flush and the bus, the plugin directory, the vector index's pool,
//     the rate-limit store and the WIF broker close, side by side;
//   - storeCloseBound: the store resigns leadership (store.ResignOnCloseBound) and closes,
//     waiting for its queries in flight.
//
// A step past its bound is named in Close's error and left behind: none holds the stop. Their
// sum must end before Compose's stop_grace_period kills the container, which systemd's
// TimeoutStopSec does not undercut.
// stop bound: 20 drain + 5 aux + 10 checkpoint + 5 agent tools + 30 runtime + 7 edition
// + 5 release + 7 store = 89 s < 90 s compose grace <= 90 s systemd.
func TestEngineStopFitsTheShippedGrace(t *testing.T) {
	steps := []struct {
		name  string
		bound time.Duration
	}{
		{"shutdownDrainBudget", shutdownDrainBudget},
		{"editionAuxShutdownBound", editionAuxShutdownBound},
		{"finalCheckpointBound", finalCheckpointBound},
		{"agentToolsCloseBound", agentToolsCloseBound},
		{"runtimeStopBound", runtimeStopBound},
		{"editionCloseBound", editionCloseBound},
		{"releaseBound", releaseBound},
		{"storeCloseBound", storeCloseBound},
	}
	// The edition's release has time of its own after its resignation, so a slow resignation
	// that succeeds does not leave the release named as an overrun and running on.
	if editionCloseBound <= editionResignBound {
		t.Errorf("editionCloseBound %s leaves the edition's release nothing past its resignation (%s)", editionCloseBound, editionResignBound)
	}
	// The store's close leaves its queries in flight time of their own after its resignation.
	if storeCloseBound <= store.ResignOnCloseBound {
		t.Errorf("storeCloseBound %s leaves the store's queries nothing past its resignation (%s)", storeCloseBound, store.ResignOnCloseBound)
	}
	var stop time.Duration
	var named []string
	for _, step := range steps {
		if step.bound <= 0 {
			t.Errorf("%s is %s: a step of the stop without a bound", step.name, step.bound)
		}
		stop += step.bound
		named = append(named, fmt.Sprintf("%s %s", step.name, step.bound))
	}
	paths, err := filepath.Glob(filepath.Join("..", "..", "deploy", "compose", "docker-compose*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no compose files found: %v", err)
	}
	var smallest time.Duration
	for _, path := range paths {
		raw := readComposeOlivares(t, filepath.Base(path)).StopGracePeriod
		if raw == "" {
			continue // an overlay that leaves the key unset keeps the base file's value
		}
		grace, err := time.ParseDuration(raw)
		if err != nil {
			t.Fatalf("%s: stop_grace_period %q: %v", filepath.Base(path), raw, err)
		}
		if smallest == 0 || grace < smallest {
			smallest = grace
		}
	}
	if smallest == 0 {
		t.Fatal("no shipped compose file sets stop_grace_period")
	}
	if stop >= smallest {
		t.Errorf("the stop (%s = %s) is not inside the smallest compose grace %s", strings.Join(named, " + "), stop, smallest)
	}
	unit, err := os.ReadFile(filepath.Join("..", "..", "packaging", "systemd", "olivares.service"))
	if err != nil {
		t.Fatal(err)
	}
	var timeout time.Duration
	for _, line := range strings.Split(string(unit), "\n") {
		if value, ok := strings.CutPrefix(line, "TimeoutStopSec="); ok {
			if timeout, err = time.ParseDuration(value); err != nil {
				t.Fatalf("TimeoutStopSec=%q: %v", value, err)
			}
		}
	}
	if timeout == 0 {
		t.Fatal("packaging/systemd/olivares.service sets no TimeoutStopSec: systemd's default is not a stated bound")
	}
	if smallest > timeout {
		t.Errorf("the compose grace %s is longer than systemd's TimeoutStopSec %s", smallest, timeout)
	}
}
