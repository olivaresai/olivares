// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A launch that names the engine's control endpoints (here a session MCP endpoint its network
// policy relays) but carries no origin stamp of its run is refused before anything starts, with a
// reason that names the missing stamp: every call it made to those endpoints would be refused at
// the first request otherwise. The same launch with its run's stamp, and a launch that names no
// control endpoint, are not refused. The Business build's central launcher (LaunchRuntime) asks
// the same function before it sends a launch to a node.
func TestALaunchNamingTheEnginesControlsWithoutAStampIsRefused(t *testing.T) {
	controlled := LaunchSpec{RunOn: "node-1", NetworkPolicy: &egress.Policy{
		Providers: []string{"https://api.example.test/"},
		Controls:  []string{"http://127.0.0.1:8447/session/mcp"},
	}}
	if err := ControlStampRefusal(controlled); err == nil || !strings.Contains(err.Error(), "origin stamp") {
		t.Fatalf("a launch naming the engine's controls without a stamp = %v, want refused naming the missing origin stamp", err)
	}
	stamped := controlled
	stamped.Origin = "the-runs-origin"
	if err := ControlStampRefusal(stamped); err != nil {
		t.Fatalf("the same launch with its run's stamp was refused: %v", err)
	}
	plain := LaunchSpec{RunOn: "node-1", NetworkPolicy: &egress.Policy{Providers: []string{"https://api.example.test/"}}}
	if err := ControlStampRefusal(plain); err != nil {
		t.Fatalf("a launch naming no control endpoint was refused: %v", err)
	}
	hook := LaunchSpec{RunOn: "node-1", Env: []EnvVar{{Name: envHookPEPURL, Value: "http://127.0.0.1:8447/"}}}
	if err := ControlStampRefusal(hook); err == nil {
		t.Fatal("a launch naming the engine's hook endpoint without a stamp was not refused")
	}
}
