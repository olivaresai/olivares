// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/runtime/sandboxrt"
)

// A Community build does not carry the red team: the Community export
// withholds modules/redteam. Its registry placeholder registers the red-team tables
// (modules/schema/redteam) and keeps the refusal the module answered (modules.json
// refusal): a signed-in call under /v1/m/redteam answers 501 with the Business sentence,
// and a caller who is not signed in 401. The licensed build constructs the module on an
// isolation runtime (wire_redteam_enterprise.go).
func newRedteamModules(*sandboxrt.Engine, *slog.Logger) []api.Module { return nil }
