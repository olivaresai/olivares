// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// The engine records what it found about the confinement of a session, for olivares doctor. A command
// that only opens the engine's data runs outside what confines the engine: it leaves that record as
// it is, whether or not it opens the data read-only.
func TestOnlyTheServingEngineRecordsItsConfinementCheck(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, sessions.ProcessViewCheckFile)
	start := func(cfg bootConfig) {
		t.Helper()
		prepareCompositionTestBoot(t)
		cfg.DataDir, cfg.Engine, cfg.Version, cfg.Logger = dir, "sqlite", "test", discardLogger()
		eng, err := boot(t.Context(), cfg)
		if err != nil {
			t.Fatalf("boot (serve %v, read-only %v): %v", cfg.ServeMode, cfg.ReadOnly, err)
		}
		if err := eng.Close(); err != nil {
			t.Fatalf("close (serve %v, read-only %v): %v", cfg.ServeMode, cfg.ReadOnly, err)
		}
	}
	start(bootConfig{ServeMode: true})
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("the serving engine left no record: %v", err)
	}
	const engines = "{\"deployment\":\"the engine's own answer\"}\n"
	if err := os.WriteFile(record, []byte(engines), 0o640); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []bootConfig{{}, {ReadOnly: true}} {
		start(cfg)
		if got, err := os.ReadFile(record); err != nil || string(got) != engines {
			t.Errorf("after a command opened the data (read-only %v) the record is %q (%v), want the engine's", cfg.ReadOnly, got, err)
		}
	}
}
