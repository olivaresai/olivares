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
// provided»). Whatever this host reads of its container, the step is a docker exec, its restart a
// docker restart, and the Compose form is the last line, saying where it runs.
func TestTheContainerNextStepIsNotACompose(t *testing.T) {
	lines := strings.Split(editionSwitchNote(withEdition(editionSwitchStep(installContainer, false), "business")), "\n")
	if len(lines) != 4 ||
		!strings.HasPrefix(lines[1], "Next step: docker exec -i -e OLIVARES_UPGRADE_TOKEN ") ||
		!strings.HasSuffix(lines[1], " olivares upgrade --edition business --yes") ||
		!strings.HasPrefix(lines[2], "Then restart the container: docker restart ") ||
		strings.Contains(lines[2], "docker compose") ||
		!strings.HasPrefix(lines[3], "With Docker Compose, the same from the clone of the repository you started it from: ") {
		t.Fatalf("the step after license install in a container:\n%s", strings.Join(lines, "\n"))
	}
}
