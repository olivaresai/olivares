// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions"
)

// claudeOutsideRange is a Claude Code release below the range this engine declares.
const claudeOutsideRange = "2.1.261"

// claudeRange returns the declared range and checks the fixture versions against it, so a
// later change of the range fails here and not as a puzzling assertion below.
func claudeRange(t *testing.T) driverfacts.Facts {
	t.Helper()
	facts, ok := driverfacts.Lookup("claude")
	if !ok {
		t.Fatal("no claude row in the driver table")
	}
	if state, _ := facts.Compatibility(claudeOutsideRange); state != driverfacts.CompatUnsupported {
		t.Fatalf("fixture: %s is %q against %s..%s, want unsupported", claudeOutsideRange, state, facts.SupportedFrom, facts.SupportedBelow)
	}
	if state, _ := facts.Compatibility(facts.SupportedFrom); state != driverfacts.CompatSupported {
		t.Fatalf("fixture: %s is %q, want supported", facts.SupportedFrom, state)
	}
	return facts
}

// installClaudeAt installs a signed fixture release of Claude Code into root through the
// real CLI, the way an operator does.
func installClaudeAt(t *testing.T, f *agentToolFixture, root, version string) {
	t.Helper()
	f.publish(version)
	args := []string{"agent", "tool", "install", "--driver", "claude", "--platform", "linux-x64", "--root", root, "--source", f.srv.URL, "--version", version, "--yes"}
	if code, stdout, stderr := f.run(args...); code != exitcode.OK {
		t.Fatalf("install %s: code %d\nstdout %s\nstderr %s", version, code, stdout, stderr)
	}
}

// compatRoutes keeps the handlers a module mounts, so a test calls one route of the module
// the composition root built.
type compatRoutes map[string]api.ModuleHandler

func (r compatRoutes) Handle(method, pattern string, _ auth.Permission, h api.ModuleHandler) {
	r[method+" "+pattern] = h
}

func (r compatRoutes) HandleEntity(method, pattern string, _ auth.Permission, _ api.EntityRef, h api.ModuleHandler) {
	r[method+" "+pattern] = h
}

// sessionToolRows answers GET /v1/m/sessions/tools from the sessions module as the engine
// composes it over dataDir, keyed by tool.
func sessionToolRows(t *testing.T, dataDir string) map[string]map[string]any {
	t.Helper()
	routes := compatRoutes{}
	sessions.New(buildSessionRuntimeOptions(func(string) string { return "" }, nil, dataDir, nil)...).APIRoutes(routes)
	h := routes["GET /tools"]
	if h == nil {
		t.Fatal("the sessions module mounts no GET /tools")
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/v1/m/sessions/tools", nil), api.ModuleContext{})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /tools = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v\n%s", err, rec.Body)
	}
	rows := map[string]map[string]any{}
	for _, row := range body.Tools {
		key, _ := row["key"].(string)
		rows[key] = row
	}
	return rows
}

// The tool's status in GET /v1/m/sessions/tools says `unsupported`, with the sentence
// naming the supported range, when the release a session of the tool runs is outside the
// range this release declares; for a supported release it says `supported` and nothing
// more. The values are the installer inventory's own, not a second reading.
func TestSessionToolsSayWhenTheInstalledReleaseIsOutsideTheSupportedRange(t *testing.T) {
	facts := claudeRange(t)
	f := newAgentToolFixture(t)
	dataDir := filepath.Dir(f.root)

	installClaudeAt(t, f, f.root, claudeOutsideRange)
	inv, err := toolInstallEngine(context.Background()).List(context.Background(), f.root)
	if err != nil || len(inv.Installed) != 1 || inv.Installed[0].Compatibility != driverfacts.CompatUnsupported {
		t.Fatalf("inventory %+v %v, want one unsupported release", inv, err)
	}
	rows := sessionToolRows(t, dataDir)
	claude := rows["claude"]
	if claude["compatibility"] != driverfacts.CompatUnsupported || claude["compatibility_note"] != inv.Installed[0].CompatibilityNote {
		t.Fatalf("claude row = %v, want compatibility unsupported and the inventory's sentence %q", claude, inv.Installed[0].CompatibilityNote)
	}
	// The release judged and the declared range travel as fields, so a console says the
	// sentence in its reader's language instead of relaying the engine's English.
	if claude["compatibility_version"] != claudeOutsideRange || claude["supported_from"] != facts.SupportedFrom || claude["supported_below"] != facts.SupportedBelow {
		t.Fatalf("claude row = %v, want version %s and range %s..%s", claude, claudeOutsideRange, facts.SupportedFrom, facts.SupportedBelow)
	}
	note, _ := claude["compatibility_note"].(string)
	for _, want := range []string{claudeOutsideRange, facts.SupportedFrom, facts.SupportedBelow} {
		if !strings.Contains(note, want) {
			t.Fatalf("sentence %q does not name %s", note, want)
		}
	}
	// A tool with nothing installed here says nothing about compatibility.
	for key, row := range rows {
		if key == "claude" {
			continue
		}
		if _, has := row["compatibility"]; has {
			t.Fatalf("%s has nothing installed and reads %v", key, row)
		}
		if _, has := row["compatibility_version"]; has {
			t.Fatalf("%s has nothing installed and names a release: %v", key, row)
		}
		// The declared range is the release's own fact, told with or without an install.
		if f, ok := driverfacts.Lookup(key); ok && f.SupportedFrom != "" && f.SupportedBelow != "" {
			if row["supported_from"] != f.SupportedFrom || row["supported_below"] != f.SupportedBelow {
				t.Fatalf("%s row = %v, want range %s..%s", key, row, f.SupportedFrom, f.SupportedBelow)
			}
		} else if _, has := row["supported_from"]; has {
			t.Fatalf("%s declares no range and reads %v", key, row)
		}
	}

	// A supported release installed after it is the one a session runs: supported, no sentence.
	installClaudeAt(t, f, f.root, facts.SupportedFrom)
	claude = sessionToolRows(t, dataDir)["claude"]
	if claude["compatibility"] != driverfacts.CompatSupported || claude["compatibility_version"] != facts.SupportedFrom {
		t.Fatalf("claude row = %v, want compatibility supported for %s", claude, facts.SupportedFrom)
	}
	if _, has := claude["compatibility_note"]; has {
		t.Fatalf("a supported release carries a sentence: %v", claude)
	}
}

// toolCompatibilityRows are doctor's rows about tool releases outside the supported range.
func toolCompatibilityRows(report doctorReport) []doctorCheck {
	var rows []doctorCheck
	for _, c := range report.Checks {
		if strings.HasPrefix(c.Name, "tool-compatibility-") {
			rows = append(rows, c)
		}
	}
	return rows
}

// `olivares doctor` gives one line for a tool whose installed release is outside the
// range this release supports, naming the range; nothing for a supported one. It is a
// warning, never a failure: the release still runs.
func TestDoctorNamesTheSupportedRangeForAToolOutsideIt(t *testing.T) {
	facts := claudeRange(t)
	f := newAgentToolFixture(t)
	o, deps := doctorFixture(t)
	deps.lookPath = func(string) (string, error) { return "", errNotFound{} }
	deps.getenv = func(string) string { return "" }
	o.dataDir = filepath.Dir(f.root)

	installClaudeAt(t, f, f.root, claudeOutsideRange)
	report, _, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	rows := toolCompatibilityRows(report)
	if len(rows) != 1 {
		t.Fatalf("doctor has %d compatibility rows, want one for claude: %+v", len(rows), report.Checks)
	}
	row := rows[0]
	if row.Name != "tool-compatibility-claude" || row.Status != "warn" || row.Required {
		t.Fatalf("row = %+v, want an optional warning named tool-compatibility-claude", row)
	}
	for _, want := range []string{claudeOutsideRange, facts.SupportedFrom, facts.SupportedBelow} {
		if !strings.Contains(row.Detail, want) {
			t.Fatalf("detail %q does not name %s", row.Detail, want)
		}
	}

	installClaudeAt(t, f, f.root, facts.SupportedFrom)
	report, _, err = runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if rows := toolCompatibilityRows(report); len(rows) != 0 {
		t.Fatalf("a supported release gets doctor rows: %+v", rows)
	}
}

// A guard: the state only informs. With the only installed release of Claude Code
// outside the supported range, the program a new session launches is still that release,
// both unpinned (installedSessionProgram, the resolver the composition root wires) and
// pinned to it (the exact-version resolver's InstalledVersion). Nothing on the launch path
// reads the compatibility state.
func TestALaunchStillRunsAReleaseOutsideTheSupportedRange(t *testing.T) {
	claudeRange(t)
	f := newAgentToolFixture(t)
	installClaudeAt(t, f, f.root, claudeOutsideRange)
	exe := filepath.Join(f.root, "claude", claudeOutsideRange+"-linux-x64", "bin", "claude")

	obs := newHostToolObserverForDataDir(filepath.Dir(f.root), func(string) string { return "" })
	notOnPath := func(string) (string, error) { return "", errNotFound{} }
	if got := installedSessionProgram(obs, "claude", notOnPath); got != exe {
		t.Fatalf("an unpinned launch runs %q, want the installed unsupported release %q", got, exe)
	}
	in, err := toolInstallEngine(context.Background()).InstalledVersion(context.Background(), f.root, "claude", claudeOutsideRange)
	if err != nil || in.Executable != exe {
		t.Fatalf("a launch pinned to %s resolves %q, %v; want %q", claudeOutsideRange, in.Executable, err, exe)
	}
	if in.Compatibility != driverfacts.CompatUnsupported {
		t.Fatalf("fixture: the resolved release reads %q, want unsupported", in.Compatibility)
	}
}
