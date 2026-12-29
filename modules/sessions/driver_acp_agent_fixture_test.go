// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The AGENT STAND-IN of the generic ACP driver: a real program, like the Codex, Grok and
// OpenCode peers, that stands for any agent of the ACP Registry. It answers initialize and
// session/new with the frames that agent answered when it was measured
// (testdata/acp-registry-agents-2026-11-24.json, and the Antigravity and Mistral Vibe
// frames of their driver tests), and runs a whole turn as an agent does: it asks its model,
// says which file it would write, asks for permission, writes the file only when the answer
// grants it, hands the result back to the model and says what the model answered.
//
// The model is a deterministic double (acpModelAnswer). An agent on a key from Providers
// calls it over HTTP, at the address and with the credential its launch gave it in the
// variables that agent reads; one on its own sign-in has no address in the server, so its
// model answers inside this program.
//
// It is selected by acpFixtureAgentEnv, not by argv: some registry agents take no argument,
// and two take the argument the OpenCode peer takes.

// acpFixtureAgentEnv names the registry agent a child of the test binary stands for.
const acpFixtureAgentEnv = "FIXTURE_ACP_AGENT"

const (
	// acpFixtureRecordFile is what the stand-in saw, in the folder its session works in.
	acpFixtureRecordFile = "acp-agent-record.json"
	acpFixtureFile       = "hello.txt"
	acpFixtureText       = "written after the approval"
	acpFixtureSaid       = "MODEL-DOUBLE: "
)

//go:embed testdata/acp-registry-agents-2026-11-24.json
var acpFixtureMeasured []byte

type acpFixtureRecord struct {
	Argv    []string `json:"argv"`
	Environ []string `json:"environ"`
	Cwd     string   `json:"cwd"`
	Methods []string `json:"methods"`
	Auth    []string `json:"auth"`
	// Settings are the modes and options the client set, in order, as id=value.
	Settings []string `json:"settings"`
	// Outcome is the option the client selected, or the outcome when it selected none.
	Outcome string `json:"outcome"`
	// Failure is why the turn failed, when it did.
	Failure string `json:"failure"`
}

// The part of the OpenAI chat completions protocol the stand-in and its model speak.
type acpChatCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type acpChatMessage struct {
	Role      string        `json:"role"`
	Content   string        `json:"content"`
	ToolCalls []acpChatCall `json:"tool_calls,omitempty"`
}

type acpChatRequest struct {
	Model    string           `json:"model"`
	Messages []acpChatMessage `json:"messages"`
}

type acpChatChoice struct {
	Message acpChatMessage `json:"message"`
}

type acpChatResponse struct {
	Choices []acpChatChoice `json:"choices"`
}

// acpModelAnswer is the model: a prompt gets one call that writes a file, and that call's
// result gets the closing sentence, which repeats it.
func acpModelAnswer(messages []acpChatMessage) acpChatMessage {
	answer := acpChatMessage{Role: "assistant"}
	if n := len(messages); n > 0 && messages[n-1].Role == "tool" {
		answer.Content = acpFixtureSaid + messages[n-1].Content
		return answer
	}
	call := acpChatCall{ID: "call-1", Type: "function"}
	call.Function.Name = "write_file"
	call.Function.Arguments = `{"path":"` + acpFixtureFile + `","content":"` + acpFixtureText + `"}`
	answer.ToolCalls = []acpChatCall{call}
	return answer
}

// acpFixtureEndpoint is the model endpoint, the credential and the model that agent key
// reads from its environment (appendDriverCredentialAliases); no endpoint on its own sign-in.
func acpFixtureEndpoint(key string) (base, token, model string) {
	switch key {
	case providerDriverQwen:
		return os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_MODEL")
	case providerDriverKimi:
		return os.Getenv("KIMI_MODEL_BASE_URL"), os.Getenv("KIMI_MODEL_API_KEY"), os.Getenv("KIMI_MODEL_NAME")
	case "glm-agent":
		return os.Getenv("ACP_GLM_BASE_URL"), os.Getenv("Z_AI_API_KEY"), os.Getenv("ACP_GLM_MODEL")
	case providerDriverVibe:
		var providers []struct {
			Base string `json:"api_base"`
			Key  string `json:"api_key_env_var"`
		}
		if json.Unmarshal([]byte(os.Getenv("VIBE_PROVIDERS")), &providers) == nil && len(providers) == 1 {
			return providers[0].Base, os.Getenv(providers[0].Key), os.Getenv("VIBE_ACTIVE_MODEL")
		}
	}
	return "", "", ""
}

// acpFixtureFrames are agent key's initialize and session/new results. Kimi Code's
// session/new was never measured with a sign-in, so its session names only its id.
func acpFixtureFrames(key string) (initialize, session map[string]any, err error) {
	id := "ses-" + key
	switch key {
	case providerDriverAntigravity:
		return antigravityInitializeResult(), antigravitySessionResultFor(id, "gemini-4-neon", false), nil
	case providerDriverVibe:
		return vibeInitializeResult(true), vibeSessionResult(id), nil
	}
	var measured map[string]registryAgentFrames
	if err := json.Unmarshal(acpFixtureMeasured, &measured); err != nil {
		return nil, nil, err
	}
	m, ok := measured[key]
	if !ok {
		return nil, nil, errors.New("no measured frames of " + key)
	}
	if m.SessionNew == nil {
		m.SessionNew = map[string]any{}
	}
	m.SessionNew["sessionId"] = id
	return m.Initialize, m.SessionNew, nil
}

type acpFixtureAgent struct {
	key                 string
	initialize, session map[string]any
	in                  *bufio.Scanner
	out                 *json.Encoder
	rec                 acpFixtureRecord
	recordPath          string
}

type acpFixtureFrame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

// runACPFixtureAgent is the stand-in's main. It takes only the arguments the registry
// gives that agent.
func runACPFixtureAgent(key string, args []string) int {
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, "acp agent stand-in:", err)
		return 2
	}
	d, err := NewACPDriver(key)
	if err != nil {
		return fail(err)
	}
	if want := d.LaunchArgs(DriverLaunch{}); !slices.Equal(args, want) && len(args)+len(want) > 0 {
		return fail(fmt.Errorf("%s was started with %q, want the registry's %q", key, args, want))
	}
	initialize, session, err := acpFixtureFrames(key)
	if err != nil {
		return fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	a := &acpFixtureAgent{key: key, initialize: initialize, session: session, in: bufio.NewScanner(os.Stdin), out: json.NewEncoder(os.Stdout),
		rec: acpFixtureRecord{Argv: args, Environ: os.Environ(), Cwd: cwd}, recordPath: filepath.Join(cwd, acpFixtureRecordFile)}
	a.in.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	if err := a.flush(); err != nil {
		return fail(err)
	}
	for {
		frame, ok := a.next()
		if !ok {
			return 0
		}
		if len(frame.ID) == 0 || frame.Method == "" {
			continue
		}
		result, err := a.handle(frame)
		if err != nil {
			a.rec.Failure = err.Error()
		}
		if ferr := a.flush(); ferr != nil {
			return fail(ferr)
		}
		if err != nil {
			a.send(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "error": map[string]any{"code": -32603, "message": err.Error()}})
			continue
		}
		a.send(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "result": result})
	}
}

// next is the next frame of the client; false at the end of its input.
func (a *acpFixtureAgent) next() (acpFixtureFrame, bool) {
	for a.in.Scan() {
		var frame acpFixtureFrame
		if json.Unmarshal(a.in.Bytes(), &frame) != nil {
			continue
		}
		if frame.Method != "" {
			a.rec.Methods = append(a.rec.Methods, frame.Method)
		}
		return frame, true
	}
	return acpFixtureFrame{}, false
}

func (a *acpFixtureAgent) send(v any) { _ = a.out.Encode(v) }

// flush replaces the record whole, so its reader never sees half of it.
func (a *acpFixtureAgent) flush() error {
	raw, err := json.Marshal(a.rec)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.recordPath+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(a.recordPath+".new", a.recordPath)
}

func (a *acpFixtureAgent) handle(frame acpFixtureFrame) (any, error) {
	var params struct {
		MethodID string `json:"methodId"`
		ModeID   string `json:"modeId"`
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
		Cwd      string `json:"cwd"`
		Prompt   []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if len(frame.Params) > 0 {
		if err := json.Unmarshal(frame.Params, &params); err != nil {
			return nil, err
		}
	}
	switch frame.Method {
	case acpMethodInitialize:
		return a.initialize, nil
	case "authenticate":
		a.rec.Auth = append(a.rec.Auth, params.MethodID)
		return map[string]any{}, nil
	case acpMethodSessionNew:
		a.rec.Cwd = params.Cwd
		return a.session, nil
	case acpMethodSetMode:
		a.rec.Settings = append(a.rec.Settings, "mode="+params.ModeID)
		return map[string]any{}, nil
	case acpMethodSetConfigOption:
		a.rec.Settings = append(a.rec.Settings, params.ConfigID+"="+params.Value)
		return map[string]any{}, nil
	case acpMethodSessionClose:
		return map[string]any{}, nil
	case acpMethodSessionPrompt:
		text := ""
		if len(params.Prompt) > 0 {
			text = params.Prompt[0].Text
		}
		if err := a.turn(text); err != nil {
			return nil, err
		}
		return map[string]any{"stopReason": "end_turn"}, nil
	}
	return nil, errors.New("the stand-in does not implement " + frame.Method)
}

// turn is one whole turn: the model, the permission, the file, the model again.
func (a *acpFixtureAgent) turn(prompt string) error {
	messages := []acpChatMessage{{Role: "user", Content: prompt}}
	answer, err := a.model(messages)
	if err != nil {
		return err
	}
	if len(answer.ToolCalls) != 1 {
		return fmt.Errorf("the model asked for %d calls, want 1", len(answer.ToolCalls))
	}
	var file struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(answer.ToolCalls[0].Function.Arguments), &file); err != nil {
		return err
	}
	path := filepath.Join(a.rec.Cwd, file.Path)
	granted, err := a.permission(path, file.Content)
	if err != nil {
		return err
	}
	result := "the write was refused"
	if granted {
		if err := os.WriteFile(path, []byte(file.Content), 0o600); err != nil {
			return err
		}
		result = "wrote " + file.Path
	}
	closing, err := a.model(append(messages, answer, acpChatMessage{Role: "tool", Content: result}))
	if err != nil {
		return err
	}
	a.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": closing.Content}})
	return nil
}

func (a *acpFixtureAgent) update(update map[string]any) {
	a.send(map[string]any{"jsonrpc": "2.0", "method": acpNotifySessionUpdate,
		"params": map[string]any{"sessionId": a.session["sessionId"], "update": update}})
}

// permission announces the write and asks for it, and reports whether the answer grants it.
// Mistral Vibe's request names only its call (measured); the others carry the call's facts.
func (a *acpFixtureAgent) permission(path, content string) (bool, error) {
	const callID, requestID = "effect-1", "ask-1"
	call := func() map[string]any {
		return map[string]any{"toolCallId": callID, "title": "Write " + acpFixtureFile, "kind": "edit",
			"locations": []any{map[string]any{"path": path}}, "rawInput": map[string]any{"file_path": path, "content": content}}
	}
	announced := call()
	announced["sessionUpdate"], announced["status"] = "tool_call", "pending"
	a.update(announced)
	session, _ := a.session["sessionId"].(string)
	request := vibePermission(session, callID)
	if a.key != providerDriverVibe {
		request["toolCall"] = call()
	}
	a.send(map[string]any{"jsonrpc": "2.0", "id": requestID, "method": acpReqRequestPermission, "params": request})
	for {
		frame, ok := a.next()
		if !ok {
			return false, errors.New("the client left the permission request unanswered")
		}
		if frame.Method != "" || string(frame.ID) != `"`+requestID+`"` {
			continue // a cancel, for one: the request's own answer follows it
		}
		var reply acpRequestPermissionResponse
		if err := json.Unmarshal(frame.Result, &reply); err != nil {
			return false, fmt.Errorf("the permission's answer could not be read: %w", err)
		}
		a.rec.Outcome = reply.Outcome.OptionID
		if reply.Outcome.Outcome != acpOutcomeSelected {
			a.rec.Outcome = reply.Outcome.Outcome
		}
		return reply.Outcome.Outcome == acpOutcomeSelected && reply.Outcome.OptionID == acpPermissionAllowOnce, nil
	}
}

func (a *acpFixtureAgent) model(messages []acpChatMessage) (acpChatMessage, error) {
	base, token, model := acpFixtureEndpoint(a.key)
	if base == "" {
		return acpModelAnswer(messages), nil
	}
	body, err := json.Marshal(acpChatRequest{Model: model, Messages: messages})
	if err != nil {
		return acpChatMessage{}, err
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return acpChatMessage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return acpChatMessage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return acpChatMessage{}, fmt.Errorf("the model endpoint answered %d", resp.StatusCode)
	}
	var answer acpChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		return acpChatMessage{}, err
	}
	if len(answer.Choices) != 1 {
		return acpChatMessage{}, fmt.Errorf("the model endpoint answered %d choices, want 1", len(answer.Choices))
	}
	return answer.Choices[0].Message, nil
}
