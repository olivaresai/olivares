// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// An update in place starts only while no session runs the tool, and no session starts on
// this server while it runs. Another tool, a container and another host are not held.
func TestAnUpdateHoldsOnlyItsToolsSessions(t *testing.T) {
	m := New(WithProviderDriver(NewCodexDriver()), WithProgram("/opt/claude"))
	lr := &liveRun{tenant: model.SystemTenantID, runRef: "run-in-use", program: "/npm/bin/codex"}
	m.rt.putLive(lr)
	if refs := m.LiveToolSessions("/npm/bin/codex"); !slices.Equal(refs, []string{"run-in-use"}) {
		t.Fatalf("live sessions = %v", refs)
	}
	if release, err := m.HoldToolForUpdate("codex", "/npm/bin/codex"); release != nil || !errors.Is(err, ErrToolInUse) || !strings.Contains(err.Error(), "run-in-use") {
		t.Fatalf("a live session was not named: %v", err)
	}
	lr.mu.Lock()
	lr.finalized, lr.processReaped = true, true
	lr.mu.Unlock()

	release, err := m.HoldToolForUpdate("codex", "/npm/bin/codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.HoldToolForUpdate("codex", "/npm/bin/codex"); !errors.Is(err, ErrToolInUse) {
		t.Fatalf("a second update = %v", err)
	}
	codex := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: "codex"}}
	var refusal *runErr
	if _, err := m.resolveRunProgram(t.Context(), model.SystemTenantID, codex); !errors.As(err, &refusal) || refusal.status != http.StatusConflict || !strings.Contains(refusal.msg, "Codex is being updated") {
		t.Fatalf("a start during the update = %v", err)
	}
	container, remote := codex, codex
	container.Isolation, remote.RunOn = IsolationContainer, "node-b"
	for name, p := range map[string]CreateRunParams{"container": container, "another host": remote, "another tool": {ProviderHome: &ProviderHomeSnapshot{Driver: "claude"}}} {
		if err := m.toolUpdateRefusal(p); err != nil {
			t.Errorf("%s was refused: %v", name, err)
		}
	}
	release()
	if err := m.toolUpdateRefusal(codex); err != nil {
		t.Fatalf("a start after the update = %v", err)
	}
}

func TestTheDeploymentPinIsAToolsOwnSetting(t *testing.T) {
	m := New(WithProviderDriver(NewCodexDriver()), WithDriverProgram("codex", "/opt/codex"))
	if !m.ToolPinnedByDeployment("codex") || m.ToolPinnedByDeployment("grok") {
		t.Fatal("the pin is not read by tool")
	}
}
