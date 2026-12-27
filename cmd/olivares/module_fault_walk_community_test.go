//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "testing"

// An administrator whose list answers «internal error» has the request id of that answer and
// nothing else. On a server whose database is damaged the lists answer so, and the log held
// the request at INFO and no reason: there was nowhere to start. Now one line says why,
// under that id, whatever module the route belongs to.
func TestEveryModuleReadOfADamagedDatabaseSaysWhyInTheLog(t *testing.T) {
	failed := readADamagedDatabase(t)
	if len(failed) < 20 || !failed["/v1/m/governance/approvals"] {
		t.Fatalf("%d reads answered 500, the list of approvals among them: %v; the test looked at too little",
			len(failed), failed["/v1/m/governance/approvals"])
	}
}
