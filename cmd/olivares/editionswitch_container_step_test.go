// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
)

// The walk of the published 1.0.0 ran the printed `docker compose exec …` on a `docker run`
// container and at the root of the repository clone: both exited 1 («no configuration file
// provided»). Whatever this host reads of its container, the step is one docker exec that runs from
// any folder, for docker run and Compose alike, and no restart follows it: the server restarts itself.
func TestTheContainerNextStepIsNotACompose(t *testing.T) {
	note := editionSwitchNote(withEdition(editionSwitchStep(installContainer, false), "business"))
	lines := strings.Split(note, "\n")
	if len(lines) != 3 ||
		!strings.HasPrefix(lines[1], "Next step: docker exec -it ") ||
		!strings.HasSuffix(lines[1], " olivares activate") ||
		strings.Contains(note, "docker compose") || strings.Contains(note, "docker restart") || strings.Contains(note, "OLIVARES_UPGRADE_TOKEN") {
		t.Fatalf("the step after license install in a container:\n%s", note)
	}
}
