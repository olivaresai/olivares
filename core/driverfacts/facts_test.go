// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
)

func TestBindingKeepsEndpointRestrictions(t *testing.T) {
	for _, tc := range []struct {
		driver, kind, endpoint string
		want                   bool
	}{
		{"claude", "anthropic", "https://gateway.example", true},
		{"claude", "openai", "", false},
		{"codex", "openai_compatible", "https://gateway.example", true},
		{"codex", "ollama", "http://127.0.0.1:11434", true},
		{"grok", "xai", "", false}, // Grok Build runs on no key from Providers in 0.10
		{"opencode", "anthropic", "", true},
		{"opencode", "openai", "https://api.openai.com/v1", false},
		{"opencode", "xai", "https://gateway.example", false},
		{"opencode", "openai_compatible", "", false},
		// A local server (vLLM, llama.cpp) is the only OpenAI-compatible endpoint OpenCode
		// is held to; a gateway on the public internet is still refused.
		{"opencode", "openai_compatible", "http://127.0.0.1:8080/v1", true},
		{"opencode", "openai_compatible", "http://localhost:8000/v1", true},
		{"opencode", "openai_compatible", "http://10.0.0.5:8000/v1", true},
		{"opencode", "openai_compatible", "https://llm.example.com/v1", false},
		{"opencode", "openai_compatible", "http://llm.example.com/v1", false},
		{"opencode", "openai_compatible", "http://user:key@127.0.0.1:8080/v1", false},
		{"opencode", "openai_compatible", "http://127.0.0.1:8080/v1?", false},
		{"opencode", "openai_compatible", "http://127.0.0.1:8080/v1?x=1", false},
		{"opencode", "openai_compatible", "http://127.0.0.1:8080/v1#x", false},
		{"opencode", "openai_compatible", "http:127.0.0.1:8080", false},
		{"opencode", "openai_compatible", "http://LOCALHOST:8080/v1", false},
		// Gemini CLI speaks only Google's API; no OpenAI-compatible server is its provider.
		{"gemini-cli", "openai_compatible", "http://127.0.0.1:8080/v1", false},
		{"opencode", "ollama", "http://127.0.0.1:11434", true},
		{"gemini-cli", "openai", "", false},
		{"ollama", "ollama", "", false},
		{"unknown", "anthropic", "", false},
	} {
		t.Run(tc.driver+"/"+tc.kind+"/"+tc.endpoint, func(t *testing.T) {
			facts, _ := Lookup(tc.driver)
			if got := facts.CanBind(tc.kind, tc.endpoint); got != tc.want {
				t.Fatalf("CanBind(%q, %q) = %v, want %v", tc.kind, tc.endpoint, got, tc.want)
			}
		})
	}
}

func TestReadersCannotChangeDriverFacts(t *testing.T) {
	facts, ok := Lookup("opencode")
	if !ok {
		t.Fatal("OpenCode is missing")
	}
	facts.LoginArgs[0] = "mutated"
	facts.StatusArgs[0] = "mutated"
	facts.AuthFailures[0] = "mutated"
	facts.Bindings[0].Kind = "mutated"
	facts.EnvPrefixes[0] = "MUTATED_"
	rows := All()
	for i := range rows {
		if rows[i].Key == "opencode" {
			rows[i].LoginArgs[0] = "mutated"
		}
	}
	facts, _ = Lookup("opencode")
	if facts.LoginArgs[0] != "auth" || facts.StatusArgs[0] != "auth" || facts.AuthFailures[0] != "no provider" || !facts.CanBind("anthropic", "") ||
		facts.EnvPrefixes[0] != "OPENCODE_" {
		t.Fatalf("a caller mutated the shared facts: %+v", facts)
	}
	if _, ok := Lookup("unknown"); ok {
		t.Fatal("unknown driver accepted")
	}
}

func TestInventoryDoesNotAdvertiseUnavailableSessions(t *testing.T) {
	facts, ok := Lookup("ollama")
	if !ok || facts.Session || facts.SignIn != "" || len(facts.Bindings) != 0 {
		t.Fatalf("ollama must be explicit without claiming a session adapter: %+v", facts)
	}
}

// Gemini CLI uses the official bundle, native Google sign-in and its own API key.
func TestGeminiCLIHasASessionDriverAndVendorBinding(t *testing.T) {
	facts, ok := Lookup("gemini-cli")
	if !ok || !facts.Session || facts.Program != "gemini" || facts.ConfigDir != ".gemini" ||
		facts.ConfigHomeEnv != GeminiConfigHomeEnv || facts.RuntimeBinEnv != GeminiRuntimeBinEnv {
		t.Fatalf("gemini-cli must declare its session driver: %+v", facts)
	}
	if facts.Installer != InstallRelease || facts.SignIn != SignInPaste || !facts.CanBind("gemini", "") || facts.CanBind("gemini", "https://gateway.example") {
		t.Fatalf("gemini-cli must declare its installer, native sign-in and vendor key: %+v", facts)
	}
	for _, kind := range []string{"anthropic", "openai", "xai", "ollama", "openai_compatible"} {
		if facts.CanBind(kind, "") || facts.CanBind(kind, "https://gateway.example") {
			t.Fatalf("gemini-cli must not bind a %s record", kind)
		}
	}
}

// Cursor CLI is signed in with its own `agent login` and run over its ACP server
// (`agent acp`). Measured on 2026.10.22-27dcf5f: `agent login` prints one link and waits,
// `agent status --format json` answers {"isAuthenticated":...}, CURSOR_CONFIG_DIR moves
// cli-config.json, and an account login is its only credential: no provider kind binds it.
func TestCursorCLIHasAnOfficialLoginAndASessionDriver(t *testing.T) {
	facts, ok := Lookup("cursor")
	if !ok || !facts.Session || facts.Program != "agent" || facts.Name != "Cursor CLI" || facts.ConfigDir != ".cursor" ||
		facts.ConfigHomeEnv != CursorConfigHomeEnv || facts.RuntimeBinEnv != CursorRuntimeBinEnv {
		t.Fatalf("cursor must declare its session driver: %+v", facts)
	}
	if facts.ConfigHomeEnv != "CURSOR_CONFIG_DIR" {
		t.Fatalf("config home variable = %q, want the vendor's CURSOR_CONFIG_DIR", facts.ConfigHomeEnv)
	}
	if facts.Installer != InstallOriginTarball || facts.SignIn != SignInLink {
		t.Fatalf("cursor must declare its origin installer and link sign-in: %+v", facts)
	}
	if !slices.Equal(facts.LoginArgs, []string{"login"}) || !slices.Equal(facts.StatusArgs, []string{"status", "--format", "json"}) {
		t.Fatalf("cursor login/status = %v / %v, want the vendor's `login` and `status --format json`", facts.LoginArgs, facts.StatusArgs)
	}
	if len(facts.LoginMethods) != 0 || len(facts.Bindings) != 0 || facts.OwnKind != "" || !facts.EgressMeasured {
		t.Fatalf("cursor signs in one way, binds no provider kind and is held to its vendor service URLs: %+v", facts)
	}
	for _, kind := range []string{"anthropic", "openai", "xai", "gemini", "ollama", "openai_compatible"} {
		if facts.CanBind(kind, "") {
			t.Fatalf("cursor must not bind a %s record", kind)
		}
	}
	if !slices.Equal(facts.EnvPrefixes, []string{"CURSOR_"}) {
		t.Fatalf("cursor credential family = %v, want [CURSOR_]", facts.EnvPrefixes)
	}
	// `agent` is not a name to find on PATH: only a managed install or a pin runs it. No
	// other tool shares that rule.
	for _, f := range All() {
		if f.NoPATHFallback != (f.Key == "cursor") {
			t.Fatalf("%s: NoPATHFallback = %v, want it for cursor only", f.Key, f.NoPATHFallback)
		}
	}
}

// Only a tool whose hosts were measured behind the session proxy is network
// confined; measuring another tool is the change that adds it here.
func TestOnlyMeasuredToolsAreEgressEnforced(t *testing.T) {
	var measured []string
	for _, f := range All() {
		if f.EgressMeasured {
			measured = append(measured, f.Key)
		}
	}
	want := []string{"claude", "codex", "opencode", "gemini-cli", "cursor", "antigravity", "qwen-code", "mistral-vibe", "kimi-code", "glm-agent"}
	if !slices.Equal(measured, want) {
		t.Fatalf("egress-measured tools = %v, want %v", measured, want)
	}
}

func TestAntigravityHasASessionDriverSignInMethodsAndVertexEndpoints(t *testing.T) {
	facts, ok := Lookup("antigravity")
	if !ok || !facts.Session || facts.Program != "agy_acp_server.par" || facts.ConfigDir != ".gemini" ||
		facts.ConfigHomeEnv != AntigravityConfigHomeEnv || facts.RuntimeBinEnv != AntigravityRuntimeBinEnv {
		t.Fatalf("antigravity must declare its session driver and GEMINI_HOME: %+v", facts)
	}
	if facts.Installer != InstallRegistry || facts.SignIn != SignInPaste || !facts.CanBind("gemini", "") || facts.CanBind("gemini", "https://gateway.example") {
		t.Fatalf("antigravity must declare its registry installer, sign-in and vendor Gemini key: %+v", facts)
	}
	methods := facts.LoginMethodList()
	if len(methods) != 3 || !methods[0].Default || methods[0].ID != "oauth-personal" || methods[1].Default || methods[2].Default {
		t.Fatalf("antigravity login methods = %+v, want oauth-personal default only", methods)
	}
	if len(facts.SessionHosts) != 0 {
		t.Fatalf("antigravity SessionHosts = %v, want empty until a signed-in turn is measured behind the proxy", facts.SessionHosts)
	}
	if got, err := VertexEndpointForLocation("us-central1"); err != nil || got != "https://us-central1-aiplatform.googleapis.com" {
		t.Fatalf("VertexEndpointForLocation(us-central1) = %q, %v", got, err)
	}
	if got, err := VertexEndpointForLocation("global"); err != nil || got != "https://aiplatform.googleapis.com" {
		t.Fatalf("VertexEndpointForLocation(global) = %q, %v", got, err)
	}
	if _, err := VertexEndpointForLocation("../evil.example.com"); err == nil {
		t.Fatal("VertexEndpointForLocation accepted path traversal")
	}
}

// Every tool a session can run declares its own credential families and the
// variable of its configuration home: the session runtime refuses both from every
// source but that tool's own launch, and a row without them would refuse nothing.
func TestSessionToolsDeclareTheirEnvironment(t *testing.T) {
	for _, facts := range All() {
		if !facts.Session {
			if len(facts.EnvPrefixes) != 0 {
				t.Errorf("%s runs no session and declares families %v", facts.Key, facts.EnvPrefixes)
			}
			continue
		}
		if len(facts.EnvPrefixes) == 0 || facts.ConfigHomeEnv == "" {
			t.Errorf("%s runs sessions and declares families %v, configuration home %q", facts.Key, facts.EnvPrefixes, facts.ConfigHomeEnv)
		}
		for _, prefix := range facts.EnvPrefixes {
			if len(prefix) < 2 || prefix[len(prefix)-1] != '_' {
				t.Errorf("%s family %q is not a NAME_ prefix", facts.Key, prefix)
			}
		}
	}
}

func TestDocumentedSessionSkillsFolders(t *testing.T) {
	want := map[string]string{
		"claude": ".claude/skills", "codex": ".agents/skills", "grok": ".agents/skills",
		"gemini-cli": ".agents/skills", "opencode": ".opencode/skills", "cursor": "", "antigravity": ".gemini/skills",
		"qwen-code": ".agents/skills", "ollama": "",
	}
	for _, facts := range All() {
		if facts.SkillsDir != want[facts.Key] {
			t.Errorf("%s skills folder = %q, want %q", facts.Key, facts.SkillsDir, want[facts.Key])
		}
		if facts.SkillsDir != "" && !fs.ValidPath(facts.SkillsDir) {
			t.Errorf("%s skills folder must be relative to the private HOME", facts.Key)
		}
	}
}

// Every tool a session can run on says which of its releases this engine release supports,
// so an installed release outside that range is said in AI tools, in the sessions' tool
// table and in the CLI (Compatibility): the floor this release was measured on is inside it.
func TestEverySessionToolSaysWhichReleasesThisReleaseSupports(t *testing.T) {
	for _, facts := range All() {
		if !facts.Session {
			continue
		}
		if facts.SupportedFrom == "" {
			t.Errorf("%s runs sessions and declares no supported release", facts.Key)
			continue
		}
		if state, note := facts.Compatibility(facts.SupportedFrom); state != CompatSupported || note != "" {
			t.Errorf("%s: its own floor %s is %q (%q), want supported", facts.Key, facts.SupportedFrom, state, note)
		}
	}
}

// AboveRange is the installer's ceiling: the first version this release does not support
// and every later one, never a version below it, and nothing without a ceiling or a
// semantic version.
func TestAboveRangeIsTheCeilingAndEveryLaterVersion(t *testing.T) {
	opencode, ok := Lookup("opencode")
	if !ok || opencode.SupportedBelow != "3.0.0" {
		t.Fatalf("OpenCode facts: %+v", opencode)
	}
	for version, want := range map[string]bool{"3.0.0": true, "3.1.0": true, "v3.0.0": true, "10.0.0": true,
		"2.4.5": false, "2.2.0": false, "2.0.0": false, "1.19.6": false, "1.18.34": false, "1.0.0": false, "dev": false, "": false} {
		if got := opencode.AboveRange(version); got != want {
			t.Errorf("OpenCode AboveRange(%q) = %v, want %v", version, got, want)
		}
	}
	if (Facts{SupportedFrom: "1.0.0"}).AboveRange("9.0.0") {
		t.Error("a tool without a ceiling put a version above it")
	}
	// The newest supported release a tool names is what latest above the ceiling installs:
	// it is inside the range, and OpenCode names the 2.x release its forms were qualified on.
	if opencode.SupportedNewest != "2.4.5" {
		t.Errorf("OpenCode SupportedNewest = %q, want 2.4.5", opencode.SupportedNewest)
	}
	for _, facts := range All() {
		if facts.SupportedNewest == "" {
			continue
		}
		if state, note := facts.Compatibility(facts.SupportedNewest); state != CompatSupported {
			t.Errorf("%s: SupportedNewest %s is %q (%q), want supported", facts.Key, facts.SupportedNewest, state, note)
		}
	}
}

// Cursor CLI numbers its releases by date and commit (2026.10.22-27dcf5f, months and days
// with a leading zero). A release older than the one this engine was measured on is outside
// what it supports and says so; a later one is inside, whatever its commit. A version that
// is not a dated release gives no state: nothing is claimed about it.
func TestCursorCLIDatedReleasesAreHeldToTheReleaseThisEngineWasMeasuredOn(t *testing.T) {
	facts, ok := Lookup("cursor")
	if !ok {
		t.Fatal("Cursor CLI is missing")
	}
	for _, version := range []string{"2026.10.22-27dcf5f", "2026.10.22-0000000", "2026.11.03-0a1b2c3", "2027.01.05-ffffffffff"} {
		if state, note := facts.Compatibility(version); state != CompatSupported || note != "" {
			t.Errorf("Cursor CLI %s is %q (%q), want supported", version, state, note)
		}
	}
	for _, version := range []string{"2026.10.21-27dcf5f", "2026.09.30-abcdef1", "2025.12.31-1234567"} {
		state, note := facts.Compatibility(version)
		if state != CompatUnsupported {
			t.Errorf("Cursor CLI %s is %q, want unsupported", version, state)
			continue
		}
		for _, want := range []string{"Cursor CLI " + version, facts.SupportedFrom, "and later", "Install a supported version from AI tools."} {
			if !strings.Contains(note, want) {
				t.Errorf("Cursor CLI %s: note %q does not say %q", version, note, want)
			}
		}
	}
	for _, version := range []string{"", "dev", "2026.13.01-abcdef1", "2026.10.32-abcdef1", "2026.10.22-XYZ", "1.2.3"} {
		if state, note := facts.Compatibility(version); state != "" || note != "" {
			t.Errorf("Cursor CLI %q is %q (%q), want no state", version, state, note)
		}
	}
}

// OpenCode 2 takes other login, status and login-method forms under the same program
// name (measured on 2.2.0, 2.3.2 and 2.4.5): every read and login of it passes
// --standalone, which keeps it from starting a background service it leaves running, and
// its status is JSON. A 1.x release, and a version the engine could not read, keep the 1.x
// forms the engine always ran.
func TestOpenCodeFormsFollowTheRelease(t *testing.T) {
	opencode, _ := Lookup("opencode")
	for _, version := range []string{"1.19.6", "1.18.34", "", "dev", "opencode"} {
		f := opencode.ForRelease(version)
		if !slices.Equal(f.StatusArgs, []string{"auth", "list"}) || !slices.Equal(f.LoginArgs, openCodeHeadlessLogin) || len(f.LoginMethods) != 3 {
			t.Errorf("ForRelease(%q) = status %v login %v methods %d, want the 1.x forms", version, f.StatusArgs, f.LoginArgs, len(f.LoginMethods))
		}
	}
	for _, version := range []string{"2.4.5", "opencode v2.4.5", "v2.2.0", "2.0.0", "opencode v2.9.0\n"} {
		f := opencode.ForRelease(version)
		if !slices.Equal(f.StatusArgs, []string{"auth", "list", "--standalone", "--format", "json"}) {
			t.Errorf("ForRelease(%q).StatusArgs = %v", version, f.StatusArgs)
		}
		if !slices.Equal(f.LoginArgs, []string{"auth", "login", "openai", "--method", "chatgpt-headless", "--standalone"}) {
			t.Errorf("ForRelease(%q).LoginArgs = %v", version, f.LoginArgs)
		}
		if ids := f.LoginMethodIDs(); !slices.Equal(ids, []string{"opencode", "chatgpt-headless"}) {
			t.Errorf("ForRelease(%q) methods %v", version, ids)
		}
		for _, m := range f.LoginMethods {
			if m.KeyPrompt != "" || !slices.Contains(m.Args, "--standalone") || slices.Contains(m.Args, "--provider") {
				t.Errorf("ForRelease(%q) method %+v: a relayed OpenCode 2 login takes no typed key and runs standalone", version, m)
			}
		}
		if args, ok := f.LoginArgsFor("opencode-go"); ok {
			t.Errorf("ForRelease(%q) offers the Go key method %v, which needs a terminal", version, args)
		}
		if list := f.LoginMethodList(); len(list) != 2 || list[1].ID != "chatgpt-headless" || !list[1].Default || list[0].Default || list[0].Key {
			t.Errorf("ForRelease(%q) method list %+v", version, list)
		}
	}
	// The row itself is untouched: ForRelease returns a copy.
	f := opencode.ForRelease("2.4.5")
	f.StatusArgs[0], f.LoginMethods[0].Args[0] = "x", "x"
	if again, _ := Lookup("opencode"); again.ForRelease("2.4.5").StatusArgs[0] != "auth" || again.ForRelease("2.4.5").LoginMethods[0].Args[0] != "auth" {
		t.Error("ForRelease shares its lists with the facts")
	}
	// A tool without later forms is the same whatever its version.
	claude, _ := Lookup("claude")
	if got := claude.ForRelease("9.9.9"); !slices.Equal(got.StatusArgs, claude.StatusArgs) || !slices.Equal(got.LoginArgs, claude.LoginArgs) {
		t.Errorf("Claude Code's forms changed with its version: %+v", got)
	}
}

func TestAtLeastReadsVersionLines(t *testing.T) {
	for _, tc := range []struct {
		version, from string
		want          bool
	}{
		{"opencode v2.4.5", OpenCode2, true}, {"2.0.0", OpenCode2, true}, {"v2.2.0", OpenCode2, true},
		{"1.19.6", OpenCode2, false}, {"", OpenCode2, false}, {"dev", OpenCode2, false}, {"2.4.5", "", false},
		{"codex-cli 0.154.0", "0.154.0", true},
	} {
		if got := AtLeast(tc.version, tc.from); got != tc.want {
			t.Errorf("AtLeast(%q, %q) = %v, want %v", tc.version, tc.from, got, tc.want)
		}
	}
}
