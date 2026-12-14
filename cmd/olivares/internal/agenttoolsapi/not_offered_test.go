// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
)

// A tool this release offers no more (driverfacts NotOffered: Gemini CLI) is not installed anew:
// its plan is refused with the reason, under the code an unknown tool gets. A server
// that already has it is planned as before, so its install still updates.
func TestAToolNotOfferedIsNotPlannedAnew(t *testing.T) {
	m, err := New(context.Background(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	plan := func() (int, string, string) {
		r := httptest.NewRequest("POST", "/plans", strings.NewReader(`{"driver":"gemini-cli","version":"latest"}`))
		w := httptest.NewRecorder()
		m.plan(w, r, api.ModuleContext{})
		var body struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body.Error.Code, body.Error.Message
	}

	m.SetProgramResolver(func(string) string { return "" })
	status, code, message := plan()
	if status != 400 || code != toolinstall.KindUnsupportedProvider || message != "Gemini CLI is not offered by this release: Google's official tool is Antigravity." {
		t.Fatalf("not installed: %d %s %q", status, code, message)
	}

	program := filepath.Join(t.TempDir(), "gemini")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetProgramResolver(func(string) string { return program })
	if _, _, message := plan(); strings.Contains(message, "not offered") {
		t.Fatalf("an installed copy was refused as not offered: %q", message)
	}
}
