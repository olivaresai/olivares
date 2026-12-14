// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The course's third tier on the generic ACP driver, held to what each agent's registry
// build answered on 2026-11-24 (testdata/acp-registry-agents-2026-11-24.json): initialize with
// an empty home and no account, and session/new, which every one but GLM Agent refuses with
// -32000 until it is signed in. Where a session needed a sign-in the lab has no account for,
// its session/new is a LAB DOUBLE of the agent's own key method, said in the file's source.

type registryAgentFrames struct {
	Source       string         `json:"source"`
	Initialize   map[string]any `json:"initialize"`
	SessionNew   map[string]any `json:"session_new"`
	SessionError map[string]any `json:"session_new_error"`
	// Qwen Code's session/new without a login, beside its lab-double session.
	WithoutLogin map[string]any `json:"session_new_without_login_error"`
}

func registryAgentsMeasured(t *testing.T) map[string]registryAgentFrames {
	t.Helper()
	raw, err := os.ReadFile("testdata/acp-registry-agents-2026-11-24.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]registryAgentFrames
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func newRegistryAgentPeer(t *testing.T, key string, opts ...func(*DriverSessionConfig)) *openCodePeer {
	t.Helper()
	d, err := NewACPDriver(key)
	if err != nil {
		t.Fatal(err)
	}
	p := &openCodePeer{t: t, frames: make(chan map[string]any, 64)}
	cfg := DriverSessionConfig{
		Send: p.send, Warn: func(string, ...any) {}, ClientName: "olivares", ClientVersion: "test",
		WorkDir: "/workspace/fixture", AuthSource: AuthSourceAccountHome, Preset: PresetAsk,
		CallTimeout: 2 * time.Second, ApprovalDeadline: 2 * time.Second, RunRef: "run-test", ProfileRef: "ppf_test",
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	p.session = d.OpenSession(cfg)
	return p
}

// Each agent is the registry's command: its program, its arguments and environment, its
// home variable, and the session MCP server in its session setup.
func TestACPDriverRunsTheCourseRegistryAgents(t *testing.T) {
	t.Parallel()
	want := map[string]struct {
		program, home string
		args          []string
		env           []EnvVar
	}{
		"muse-code": {"muse", "XDG_DATA_HOME", []string{"acp"}, []EnvVar{{Name: "MUSE_EXPERIMENTAL_ACP", Value: "on"}}},
		// Qwen Code runs in the process the engine started: its relaunch re-executes Node.js,
		// which the operating system's confinement refuses a tool in its own domain.
		"qwen-code":      {"qwen", "QWEN_HOME", []string{"--acp", "--experimental-skills"}, []EnvVar{{Name: "QWEN_CODE_NO_RELAUNCH", Value: "true"}}},
		"kimi-code":      {"kimi", "KIMI_CODE_HOME", []string{"acp"}, nil},
		"glm-agent":      {"glm-acp-agent", "XDG_CONFIG_HOME", nil, nil},
		"github-copilot": {"copilot", "COPILOT_HOME", []string{"--acp"}, nil},
	}
	measured := registryAgentsMeasured(t)
	for key, w := range want {
		d, err := NewACPDriver(key)
		if err != nil {
			t.Errorf("%s: %v", key, err)
			continue
		}
		if d.DefaultProgram() != w.program || d.ConfigHomeEnv() != w.home {
			t.Errorf("%s: program %q home %q", key, d.DefaultProgram(), d.ConfigHomeEnv())
		}
		if got := d.LaunchArgs(DriverLaunch{WorkDir: "/w"}); !slices.Equal(got, w.args) && (len(got) != 0 || len(w.args) != 0) {
			t.Errorf("%s: argv %q, want the registry's %q", key, got, w.args)
		}
		if got := d.(ProviderDriverLaunchEnv).LaunchEnv(DriverLaunch{}); !slices.Equal(got, w.env) && (len(got) != 0 || len(w.env) != 0) {
			t.Errorf("%s: env %v, want the registry's %v", key, got, w.env)
		}
		// Every one answered mcpCapabilities.http: the session MCP server travels in setup.
		caps, _ := measured[key].Initialize["agentCapabilities"].(map[string]any)
		mcp, _ := caps["mcpCapabilities"].(map[string]any)
		if mcp["http"] != true || !SessionMCPDriver(key) {
			t.Errorf("%s: measured http MCP %v, session MCP driver %v", key, mcp["http"], SessionMCPDriver(key))
		}
	}
}

// Without a sign-in, each agent's own -32000 makes readiness required, and nothing else is
// tried: no authenticate, no mode.
func TestACPDriverRegistryAgentsWithoutALoginAreAuthRequired(t *testing.T) {
	t.Parallel()
	for key, m := range registryAgentsMeasured(t) {
		refusal := m.SessionError
		if refusal == nil {
			refusal = m.WithoutLogin
		}
		if refusal == nil {
			continue // GLM Agent opens a session without a key
		}
		peer := newRegistryAgentPeer(t, key)
		code, _ := refusal["code"].(float64)
		msg, _ := refusal["message"].(string)
		_, asked, err := peer.answerGemini(m.Initialize, nil, map[string]func(int64){
			acpMethodSessionNew: func(id int64) { peer.replyError(id, int(code), msg) },
		})
		if err == nil || peer.session.AuthState() != AuthStateRequired {
			t.Errorf("%s: err %v, auth state %q, want auth required", key, err, peer.session.AuthState())
		}
		if got := geminiMethods(asked); !slices.Equal(got, []string{acpMethodInitialize, acpMethodSessionNew}) {
			t.Errorf("%s: requests %q", key, got)
		}
	}
}

// Where a session opened (GLM Agent with no key; Qwen Code, Muse Code and GitHub Copilot on
// lab doubles), every launch
// selects the row's ask mode, the read-only preset its read-only mode where it has one, and the
// conversation is the agent's own session id: what the record names.
func TestACPDriverRegistryAgentsSelectTheirAskMode(t *testing.T) {
	t.Parallel()
	measured := registryAgentsMeasured(t)
	for _, key := range []string{"glm-agent", "qwen-code", "muse-code", "github-copilot"} {
		m := measured[key]
		facts, _ := driverfacts.Lookup(key)
		for _, preset := range []string{PresetAsk, PresetReadOnly, PresetEditsOnly} {
			peer := newRegistryAgentPeer(t, key, func(cfg *DriverSessionConfig) { cfg.Preset = preset })
			hs, asked, err := peer.answerGemini(m.Initialize, m.SessionNew, map[string]func(int64){
				acpMethodSetConfigOption: func(id int64) { peer.reply(id, map[string]any{}) },
			})
			if err != nil {
				t.Fatalf("%s %s: %v", key, preset, err)
			}
			if hs.ConversationID != m.SessionNew["sessionId"] || hs.AuthState != AuthStateUnknown {
				t.Errorf("%s %s: handshake %+v", key, preset, hs)
			}
			wantMode := acpModeFor(facts.ACP, preset)
			var modes []string
			for _, r := range asked {
				if r.method == "session/set_mode" {
					modes = append(modes, r.params["modeId"].(string))
				}
			}
			if !slices.Equal(modes, []string{wantMode}) {
				t.Errorf("%s %s: modes selected %q, want %q", key, preset, modes, wantMode)
			}
		}
	}
	// Their own defaults approve more than they ask (Qwen Code's auto: a model classifier;
	// Muse Code's onRequest): the launch never keeps them.
	for key, own := range map[string]string{"qwen-code": "auto", "muse-code": "onRequest"} {
		if cur := measured[key].SessionNew["modes"].(map[string]any)["currentModeId"]; cur != own {
			t.Fatalf("%s measured current mode %v", key, cur)
		}
	}
}

// GitHub Copilot's allow_all would approve every tool whatever the mode, and its own settings
// can turn it on: every launch sets it off after selecting the agent mode.
func TestACPDriverSwitchesCopilotAllowAllOff(t *testing.T) {
	t.Parallel()
	m := registryAgentsMeasured(t)["github-copilot"]
	session := maps.Clone(m.SessionNew)
	var opts []any
	for _, raw := range session["configOptions"].([]any) {
		o := maps.Clone(raw.(map[string]any))
		if o["id"] == "allow_all" {
			o["currentValue"] = "on" // as the person's own settings may leave it
		}
		opts = append(opts, o)
	}
	session["configOptions"] = opts
	peer := newRegistryAgentPeer(t, "github-copilot")
	_, asked, err := peer.answerGemini(m.Initialize, session, map[string]func(int64){
		acpMethodSetConfigOption: func(id int64) { peer.reply(id, map[string]any{}) },
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range asked {
		switch r.method {
		case "session/set_mode":
			got = append(got, "mode="+r.params["modeId"].(string))
		case acpMethodSetConfigOption:
			got = append(got, r.params["configId"].(string)+"="+r.params["value"].(string))
		}
	}
	if !slices.Equal(got, []string{"mode=https://agentclientprotocol.com/protocol/session-modes#agent", "allow_all=off"}) {
		t.Fatalf("settings sent %q", got)
	}
}
