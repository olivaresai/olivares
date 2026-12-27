// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// The export of a real OpenCode 2.6.7 session with a model stand-in: two prompts, a shell
// command that answered and a file read that failed.
const (
	openCode2TestFile    = "testdata/opencode-2.6.7-export.json"
	openCode2VersionLine = "opencode v2.6.7"
)

// probesAs gives m the version line its tool probe reads.
func probesAs(m *Module, line string) {
	m.rt.probeProgram = func(_ context.Context, _, path string) (ProbedProgram, error) {
		info, err := os.Stat(path)
		return ProbedProgram{Info: info, Version: line}, err
	}
}

// openCode2Runner answers as OpenCode 2 does (measured on 2.6.7): --pure and a top-level
// export print the help and exit 1, `session export` without --standalone would leave the
// tool's background service running, and a session it has not converted yet, or does not
// hold, is not found.
type openCode2Runner struct {
	inner    *fakeRunner
	export   string
	notFound int // how many exports find nothing first
	exports  []LaunchSpec
}

func (r *openCode2Runner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if !slices.Contains(spec.Args, "export") {
		return r.inner.Launch(ctx, spec)
	}
	r.exports = append(r.exports, spec)
	stdout, stderr, exit := "DESCRIPTION\n  OpenCode command line interface", "", 1
	if len(spec.Args) == 4 && slices.Equal(spec.Args[:3], []string{"session", "export", "--standalone"}) {
		stdout, stderr = "", "Session not found: "+spec.Args[3]
		if len(r.exports) > r.notFound && spec.Args[3] == openCodeTestSID {
			stdout, stderr, exit = r.export, "", 0
		}
	}
	lines := strings.Split(stdout, "\n")
	p := &fakeProc{out: make(chan OutputFrame, len(lines)+1), stopped: make(chan struct{}), exit: exit}
	for _, line := range lines {
		p.out <- OutputFrame{Stream: streamStdout, Data: []byte(line)}
	}
	if stderr != "" {
		p.out <- OutputFrame{Stream: streamStderr, Data: []byte(stderr)}
	}
	p.finish(exit)
	return p, nil
}

func openCode2Fixture(t *testing.T) (*moveFixture, *openCode2Runner) {
	t.Helper()
	f, _ := openCodeExportFixture(t, 0)
	export, err := os.ReadFile(openCode2TestFile)
	if err != nil {
		t.Fatal(err)
	}
	probesAs(f.m, openCode2VersionLine)
	r := &openCode2Runner{inner: f.fr, export: string(export)}
	f.m.rt.Runner = r
	return f, r
}

// Issue 401: a session of OpenCode 2 is handed off from the export that release has, and a
// conversation it is still converting after an update is asked for again.
func TestHandoff_FromOpenCode2ReadsItsSessionExport(t *testing.T) {
	f, runner := openCode2Fixture(t)
	runner.notFound = openCodeExportAttempts - 1

	body := handedOff(t, f)
	wantAll(t, "the transcript", body, "# Transcript of an earlier OpenCode session",
		"## User\nplease say it", `- tool: shell {"command":"echo tool-out-77","description":"say"}`, "- result: tool-out-77",
		"## Assistant\nanswer-from-double", "## User\nplease fail", "- tool: read ", "- result: File not found: /nonexistent/x")
	for _, spec := range runner.exports {
		if !slices.Equal(spec.Args, []string{"session", "export", "--standalone", openCodeTestSID}) || spec.NetworkPolicy == nil || !spec.NetworkPolicy.Offline {
			t.Fatalf("export launch = %+v", spec)
		}
	}
	if len(runner.exports) != openCodeExportAttempts {
		t.Fatalf("export launches = %d, want %d", len(runner.exports), openCodeExportAttempts)
	}
}

// The view of an OpenCode 2 session after a restart shows its conversation, as one of
// OpenCode 1 does.
func TestAttachHTTPOpenCode2SessionShowsItsStoredConversationAfterARestart(t *testing.T) {
	f, _ := openCode2Fixture(t)
	f.stop(t)
	f.m.rt.dropLive(f.tenant, f.runRef)

	var shown []string
	for _, line := range attachHistory(t, f) {
		var frame struct {
			Params struct {
				Update struct {
					Kind      string          `json:"sessionUpdate"`
					MessageID string          `json:"messageId"`
					Title     string          `json:"title"`
					Status    string          `json:"status"`
					Content   json.RawMessage `json:"content"`
				} `json:"update"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("history line %q: %v", line, err)
		}
		u := frame.Params.Update
		if u.Kind != "tool_call_update" && !strings.HasPrefix(u.MessageID, "msg_") {
			t.Fatalf("history line %q names no message", line)
		}
		shown = append(shown, strings.TrimSpace(u.Kind+" "+u.Title+" "+u.Status)+" "+string(u.Content))
	}
	want := []string{
		`user_message_chunk {"type":"text","text":"please say it"}`,
		`tool_call_update shell completed [{"type":"content","content":{"type":"text","text":"tool-out-77\n"}}]`,
		`agent_message_chunk {"type":"text","text":"answer-from-double"}`,
		`user_message_chunk {"type":"text","text":"please fail"}`,
		`tool_call_update read failed [{"type":"content","content":{"type":"text","text":"File not found: /nonexistent/x\n\nThe folder /nonexistent does not exist. The nearest folder that does is /."}}]`,
		`agent_message_chunk {"type":"text","text":"answer-from-double"}`,
	}
	if !slices.Equal(shown, want) {
		t.Fatalf("the view after a restart shows\n%s\nwant\n%s", strings.Join(shown, "\n"), strings.Join(want, "\n"))
	}
}

// A conversation OpenCode does not hold is said as that; an export command that failed for
// another reason is not said to be a deleted conversation.
func TestHandoff_FromOpenCodeSaysWhyItsExportFailed(t *testing.T) {
	f, runner := openCode2Fixture(t)
	runner.notFound = 1 << 20
	r := f.post(t, "handoff", map[string]any{"provider_profile_ref": f.b})
	if r.code != http.StatusBadGateway || !strings.Contains(r.raw, "did not find it in its account home") {
		t.Fatalf("a session OpenCode does not hold = %d %s", r.code, r.raw)
	}
	if len(runner.exports) != openCodeExportAttempts {
		t.Fatalf("export launches = %d, want %d", len(runner.exports), openCodeExportAttempts)
	}

	// A release whose version could not be read gets OpenCode 1's command, which OpenCode 2 refuses.
	f, runner = openCode2Fixture(t)
	probesAs(f.m, "")
	r = f.post(t, "handoff", map[string]any{"provider_profile_ref": f.b})
	if r.code != http.StatusBadGateway || !strings.Contains(r.raw, "its export command failed") || strings.Contains(r.raw, "deleted") {
		t.Fatalf("an export command the tool refused = %d %s", r.code, r.raw)
	}
	if len(runner.exports) != 1 {
		t.Fatalf("export launches = %d, want 1", len(runner.exports))
	}
}

// What an OpenCode 2 export holds beside the conversation is not carried, and a command the
// person ran in the session is a tool call.
func TestReadOpenCodeExport_CarriesTheConversationOfOpenCode2Only(t *testing.T) {
	const export = `{"info":{"id":"ses_1"},"messages":[
 {"id":"msg_1","type":"user","text":"build it","files":[]},
 {"id":"msg_2","type":"synthetic","text":"injected by the tool"},
 {"id":"msg_3","type":"system","text":"system words"},
 {"id":"msg_4","type":"model-switched","model":{"id":"m","providerID":"p"}},
 {"id":"msg_5","type":"assistant","content":[
   {"type":"reasoning","text":"thinking"},
   {"type":"tool","id":"call_1","name":"shell","state":{"status":"error","input":{"command":"make"},"error":{"type":"tool.execution","message":"exit 2"}}},
   {"type":"tool","id":"call_2","name":"read","state":{"status":"streaming","input":"{\"pa"}},
   {"type":"tool","id":"call_3","name":"read","state":{"status":"completed","input":{"path":"a"},"content":[{"type":"text","text":"one"},{"type":"file","uri":"x"},{"type":"text","text":"two"}]}},
   {"type":"text","text":"it failed"}]},
 {"id":"msg_6","type":"shell","shellID":"sh_1","command":"ls","status":"exited","output":{"output":"a.txt","cursor":5,"size":5,"truncated":false}},
 {"id":"msg_7","type":"compaction","status":"completed","reason":"auto","summary":"a summary"},
 {"id":"msg_8","type":"idle","outcome":"succeeded"}]}`
	conv, err := readOpenCodeExport([]byte(export))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, turn := range conv.turns {
		got = append(got, turn.role+": "+turn.text)
	}
	text := strings.Join(got, "\n")
	wantAll(t, "the conversation", text, "user: build it", `tool: shell {"command":"make"}`+"\nresult: exit 2",
		`tool: read {"path":"a"}`+"\nresult: one\ntwo", "assistant: it failed", `tool: shell {"command":"ls"}`+"\nresult: a.txt")
	for _, left := range []string{"injected", "system words", "thinking", "a summary"} {
		if strings.Contains(text, left) {
			t.Errorf("the conversation carries %q:\n%s", left, text)
		}
	}
}

// OpenCode 2 exports an attached image as bare base64. It is dropped as it is read, so a
// conversation with many images is not refused as too long; any other field is kept.
func TestCollectStdoutDropsTheImagesOfAnOpenCode2Export(t *testing.T) {
	lines := []string{`{ "files": [ {`, `  "data": "iVBORw0KGgo` + strings.Repeat("A", 4096) + `",`, `  "mime": "image/png" } ],`, `  "data": "not an image",`, `  "text": "look" }`}
	p := &fakeProc{out: make(chan OutputFrame, len(lines)), stopped: make(chan struct{})}
	for _, line := range lines {
		p.out <- OutputFrame{Stream: streamStdout, Data: []byte(line)}
	}
	p.finish(0)
	got, err := collectStdout(t.Context(), p, 1024)
	want := strings.Join([]string{lines[0], `"data": "",`, lines[2], lines[3], lines[4]}, "\n") + "\n"
	if err != nil || string(got) != want {
		t.Fatalf("collectStdout = %q, %v; want %q", got, err, want)
	}
}

// modelListRunner reads, while the child would run, what a model list launch hands OpenCode 2.
type modelListRunner struct {
	specs  []LaunchSpec
	policy string // the engine's configuration, at launch
}

func (r *modelListRunner) Launch(_ context.Context, spec LaunchSpec) (Process, error) {
	r.specs = append(r.specs, spec)
	dir, _ := envValue(spec, "OPENCODE_CONFIG_DIR")
	raw, err := os.ReadFile(filepath.Join(dir, "opencode.json"))
	if err != nil {
		return nil, err
	}
	r.policy = string(raw)
	p := &fakeProc{out: make(chan OutputFrame, 2), stopped: make(chan struct{})}
	p.out <- OutputFrame{Stream: streamStdout, Data: []byte("dbl/m1")}
	p.out <- OutputFrame{Stream: streamStdout, Data: []byte("opencode/big-pickle")}
	p.finish(0)
	return p, nil
}

// Issue 401: OpenCode 2 has no --pure and leaves a service running without --standalone. Its
// model list is read with the account's own configuration, under a configuration of the
// engine's that lets no plugin load and no MCP server start, which is removed afterwards.
func TestOpenCode2CatalogRunsNoPluginOfTheAccount(t *testing.T) {
	runner := &modelListRunner{}
	program := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(WithRunner(runner), WithProviderDriver(NewOpenCodeDriver()), WithDriverProgram(providerDriverOpenCode, program),
		WithConfinement([]string{t.TempDir()}, false))
	probesAs(m, openCode2VersionLine)
	m.UseToolLoginsRoot(t.TempDir())
	tenant := model.TenantID(model.NewID())
	_, configHome, _ := m.OwnToolLoginHomes(tenant, providerDriverOpenCode)
	if err := os.MkdirAll(configHome, 0o700); err != nil {
		t.Fatal(err)
	}
	read := func(wantConfig string) {
		t.Helper()
		ids, err := m.ReadOwnToolLoginModels(t.Context(), tenant, providerDriverOpenCode)
		if err != nil || !slices.Equal(ids, []string{"dbl/m1", "opencode/big-pickle"}) {
			t.Fatalf("models = %v %v", ids, err)
		}
		spec := runner.specs[len(runner.specs)-1]
		if !slices.Equal(spec.Args, []string{"models", "--standalone"}) {
			t.Fatalf("model list arguments = %v", spec.Args)
		}
		dir, _ := envValue(spec, "OPENCODE_CONFIG_DIR")
		if dir == configHome || !slices.Contains(spec.Confinement.ReadOnly, dir) {
			t.Fatalf("configuration folder %q is the account's or is not readable by the child: %+v", dir, spec.Confinement)
		}
		if got, _ := envValue(spec, "OPENCODE_CONFIG"); got != wantConfig {
			t.Fatalf("the account's configuration = %q, want %q", got, wantConfig)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("the engine's configuration folder stayed: %v", err)
		}
	}
	read("")
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		if err := os.WriteFile(filepath.Join(configHome, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		read(filepath.Join(configHome, name))
	}
	var policy struct {
		Policies []struct{ Action, Resource, Effect string } `json:"policies"`
	}
	if err := json.Unmarshal([]byte(runner.policy), &policy); err != nil || len(policy.Policies) != 4 {
		t.Fatalf("the engine's configuration = %s (%v)", runner.policy, err)
	}
	for _, p := range policy.Policies {
		if p.Effect != "deny" {
			t.Fatalf("the engine's configuration = %s", runner.policy)
		}
	}
}
