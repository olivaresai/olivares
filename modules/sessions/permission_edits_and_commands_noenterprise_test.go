//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// editsAndCommandsTools is the built-in allowlist as the launch hands it to Claude Code:
// the rule set permission_modes.go summarizes as «Reads, edits files and runs commands
// without asking. Other tools are refused.»
const editsAndCommandsTools = "Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write"

// templateRows counts the stored session templates of a tenant. Zero means no template
// was seeded, read or written: the built-in template catalog seeds itself the first time
// anything reads it.
func templateRows(t *testing.T, h *harness, tenant model.TenantID) int {
	t.Helper()
	n := 0
	if err := h.m.Data.View(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(t.Context(), model.Query{Limit: 100})
		n = len(rows)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// The Community floor (owner decision 2026-11-16 08:15Z, item 3): «Edit files and run
// commands» is the New session default, and its rules are the engine's own, not a
// session template. A session started with it gets them, on a launch, an access
// change and a return to it, and nothing on the way reads the template catalog.
func TestEditsAndCommandsStartsWithItsBuiltInRulesWithoutTemplates(t *testing.T) {
	h, runner, admin, tenant := attachHTTPHarness(t)
	runner.initSID = "conversation-edits-and-commands"
	wantRules := func(what string) {
		t.Helper()
		spec := runner.lastSpec()
		if mode, _ := argvValue(spec.Args, "--permission-mode"); mode != permModeDontAsk {
			t.Fatalf("%s: --permission-mode %q, want dontAsk (only dontAsk refuses an unlisted tool)", what, mode)
		}
		if tools, _ := argvValue(spec.Args, "--allowedTools"); tools != editsAndCommandsTools {
			t.Fatalf("%s: --allowedTools %q, want %q", what, tools, editsAndCommandsTools)
		}
	}

	// What the console's New session and `olivares session start` send for it: no mode,
	// and the permission's own reference.
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{
		"transport": "stream-json", "permission_mode": "", "template_id": EditsAndCommandsRef,
	})
	waitFor(t, "conversation id", func() bool {
		d, _ := h.m.getRun(t.Context(), tenant, ref)
		return d.ClaudeSessionID == "conversation-edits-and-commands"
	})
	wantRules("launch")
	d, err := h.m.getRun(t.Context(), tenant, ref)
	if err != nil || d.PermissionMode != permModeDontAsk || d.TemplateID != EditsAndCommandsRef {
		t.Fatalf("run = mode %q template %q err %v, want dontAsk under %q", d.PermissionMode, d.TemplateID, err, EditsAndCommandsRef)
	}

	// Supervised for a turn, then back: the rules come back without a template.
	idle := func() {
		runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"result","subtype":"success","result":"ready"}`)}
		waitFor(t, "idle turn", func() bool { rec, _ := h.m.loadRun(t.Context(), tenant, ref); return h.m.queueHold(rec) == "" })
	}
	idle()
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/resume", admin, map[string]any{"permission_mode": "default"}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("supervised = %d %s", r.code, r.raw)
	}
	if d, _ := h.m.getRun(t.Context(), tenant, ref); d.TemplateID != "" {
		t.Fatalf("supervised kept template %q", d.TemplateID)
	}
	if tools, ok := argvValue(runner.lastSpec().Args, "--allowedTools"); ok {
		t.Fatalf("supervised still auto-approves %q", tools)
	}
	idle()
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/resume", admin, map[string]any{"permission_mode": permModeDontAsk}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("back to edits and commands = %d %s", r.code, r.raw)
	}
	wantRules("back to edits and commands")
	if d, _ := h.m.getRun(t.Context(), tenant, ref); d.TemplateID != EditsAndCommandsRef {
		t.Fatalf("back to edits and commands: template %q, want %q", d.TemplateID, EditsAndCommandsRef)
	}

	if n := templateRows(t, h, tenant); n != 0 {
		t.Fatalf("the launch read the session template catalog: %d template rows seeded", n)
	}
}

// The rule set itself: the hook policy and every other tool's launch read it as the
// edits-and-commands preset, and a narrower mode named beside it is refused rather than
// widened or silently kept.
func TestEditsAndCommandsRuleSet(t *testing.T) {
	p := CreateRunParams{TemplateID: EditsAndCommandsRef}
	if err := applyEditsAndCommands(&p); err != nil {
		t.Fatal(err)
	}
	if got := launchPreset(p); got != PresetEditsAndCommands {
		t.Fatalf("preset = %q, want %q", got, PresetEditsAndCommands)
	}
	if got := strings.Join(p.AllowedTools, ","); got != editsAndCommandsTools {
		t.Fatalf("allowed = %q", got)
	}
	// The PermissionTable row reads the same rules.
	for _, row := range PermissionTable() {
		if row.Name != DefaultPermission {
			continue
		}
		if got := row.Tools[0].Receives; len(got) != 2 || got[1] != "--allowedTools "+editsAndCommandsTools {
			t.Fatalf("Claude Code receives %q", got)
		}
	}
	for _, named := range []string{"plan", "default", "acceptEdits"} {
		p := CreateRunParams{TemplateID: EditsAndCommandsRef, PermissionMode: named}
		var re *runErr
		if err := applyEditsAndCommands(&p); !errors.As(err, &re) || re.status != http.StatusForbidden {
			t.Fatalf("%s beside edits and commands: err %v, want 403", named, err)
		}
	}
	// The allowlist is handed out as a copy: no launch can change another's.
	p.AllowedTools[0] = "WebFetch"
	if got := strings.Join(editsAndCommandsAllowedTools(), ","); got != editsAndCommandsTools {
		t.Fatalf("the rule set changed: %q", got)
	}
}
