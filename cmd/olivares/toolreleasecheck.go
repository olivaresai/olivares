// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/agenttoolsapi"
	"github.com/olivaresai/olivares/core/airgap"
)

// envToolReleaseCheck turns on the background check of each installed AI tool's newest
// release, which feeds «Update to x» on the AI tools page. It is an explicit opt-in, as
// the engine's own update check is: the check reaches each installed tool's vendor
// release channel, and the engine makes no outbound call by default
// (docs-site/src/content/docs/how-to/security-hardening.md).
const envToolReleaseCheck = "OLIVARES_TOOL_RELEASE_CHECK"

// startToolReleaseCheck starts the check when the setting says so on a served, writable
// engine, and reports whether it did. Off, nothing runs: the inventory's newest_releases
// stays empty and the tool's menu keeps «Update».
func startToolReleaseCheck(tools interface{ StartNewestReleaseRefresh(time.Duration) }, getenv func(string) string, serve, readOnly bool) bool {
	if airgap.EnabledFrom(getenv) || airgap.Active() {
		return false
	}
	on, err := strconv.ParseBool(strings.TrimSpace(getenv(envToolReleaseCheck)))
	if err != nil || !on || !serve || readOnly {
		return false
	}
	tools.StartNewestReleaseRefresh(agenttoolsapi.NewestReleaseInterval)
	return true
}
