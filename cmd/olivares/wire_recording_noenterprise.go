// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/sessions"
)

// newRecordingModule builds nothing in a Community build: privileged-session recording
// is part of Olivares AI Business (EDITIONS.md O3), and the export withholds it.
// The recorder is nil, so the API records no route and break-glass keeps
// the deny-closed gate; the registry placeholder holds the namespace and its tables.
func newRecordingModule(claudeInference, *sessions.Module, runtimeObservationSink, *slog.Logger) (privilegedRecorder, []api.Module) {
	return nil, nil
}
