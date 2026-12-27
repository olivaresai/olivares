// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The engine reads two things with OpenCode's own program: a stored conversation (a handoff
// and the console's view of a session that is not running) and the list of models. Neither
// read may run the plugins or start the MCP servers the account's configuration names.
//
// OpenCode 1 has --pure for that. OpenCode 2 refuses --pure on every command, moved `export`
// to `session export`, and runs each command against a background service it leaves running
// unless it is given --standalone (driverfacts.OpenCode2). Measured on 2.2.0, 2.4.5, 2.6.6 and
// 2.6.7: `session export` loads no plugin and starts no MCP server; `models` does both.

// openCodeExportArgs exports the session sid on the release whose --version line is release.
func openCodeExportArgs(release, sid string) []string {
	if openCode2(release) {
		return []string{"session", "export", "--standalone", sid}
	}
	return []string{"--pure", "export", sid}
}

// openCodeExportAttempts is how often a conversation OpenCode 2 does not find is asked for.
// After an update from OpenCode 1 its server converts the earlier conversations while it runs,
// and an export that runs before its own is converted says "Session not found": six sessions
// took four exports of 2.6.7.
const openCodeExportAttempts = 5

// exportOpenCode is OpenCode's own export of its session sid, read offline under the home's
// profile (withStoredReader).
func (m *Module) exportOpenCode(ctx context.Context, tenant model.TenantID, rec model.Record, home ProviderHomeSnapshot, sid string) (export []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, openCodeExportTimeout)
	defer cancel()
	for attempt := 1; ; attempt++ {
		converts := false
		err = m.withStoredReader(ctx, tenant, rec, home, func(release string) []string {
			converts = openCode2(release)
			return openCodeExportArgs(release, sid)
		}, openCodeExportTimeout, func(ctx context.Context, proc Process) (err error) {
			export, err = collectStdout(ctx, proc, openCodeExportMax)
			return err
		})
		if !converts || attempt == openCodeExportAttempts || !errors.Is(err, errOpenCodeNotFound) {
			return export, err
		}
	}
}

// openCodeExport is the part of an OpenCode export a handoff and the session view
// (openCodeHistory) read.
type openCodeExport struct {
	Messages []openCodeMessage `json:"messages"`
}

// openCodeMessage is one message as OpenCode 1 exports it: who wrote it, and its parts.
type openCodeMessage struct {
	Info struct {
		ID   string          `json:"id"`
		Role string          `json:"role"`
		Time openCodeCreated `json:"time"`
	} `json:"info"`
	Parts []openCodePart `json:"parts"`
}

// openCodeCreated is when a message was made, in milliseconds since 1970.
type openCodeCreated struct {
	Created int64 `json:"created"`
}

type openCodePart struct {
	Type      string            `json:"type"`
	Text      string            `json:"text"`
	Synthetic bool              `json:"synthetic"`
	Ignored   bool              `json:"ignored"`
	Tool      string            `json:"tool"`
	CallID    string            `json:"callID"`
	State     openCodePartState `json:"state"`
}

type openCodePartState struct {
	Status string          `json:"status"`
	Title  string          `json:"title"`
	Input  json.RawMessage `json:"input"`
	Output string          `json:"output"`
	Error  string          `json:"error"`
}

// openCode2Message is one message as OpenCode 2 exports it: its type says what it is, a
// person's text is in the message itself and an answer's texts and tool calls are its content.
type openCode2Message struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Time    openCodeCreated `json:"time"`
	Text    string          `json:"text"`
	Content []struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		State struct {
			Status  string          `json:"status"`
			Input   json.RawMessage `json:"input"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"state"`
	} `json:"content"`
	// A command the person ran in the session's own shell.
	ShellID string `json:"shellID"`
	Command string `json:"command"`
	Status  string `json:"status"`
	Output  struct {
		Output string `json:"output"`
	} `json:"output"`
}

// UnmarshalJSON reads a message of either form into the first one. Only OpenCode 2 gives a
// message a type of its own.
func (msg *openCodeMessage) UnmarshalJSON(raw []byte) error {
	var form struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &form); err != nil {
		return err
	}
	if form.Type == "" {
		type plain openCodeMessage // without this method
		return json.Unmarshal(raw, (*plain)(msg))
	}
	var second openCode2Message
	if err := json.Unmarshal(raw, &second); err != nil {
		return err
	}
	*msg = second.first()
	return nil
}

// first is the message in OpenCode 1's form. What OpenCode adds for the model or keeps as its
// own record (synthetic, system, skill, compaction, a change of model or agent, idle) has no
// parts there, as a synthetic text has no place in what a person reads.
func (second openCode2Message) first() (msg openCodeMessage) {
	msg.Info.ID, msg.Info.Time = second.ID, second.Time
	switch second.Type {
	case "user":
		msg.Info.Role = "user"
		msg.Parts = []openCodePart{{Type: "text", Text: second.Text}}
	case "assistant":
		msg.Info.Role = "assistant"
		for _, c := range second.Content {
			part := openCodePart{Type: c.Type, Text: c.Text}
			if c.Type == "tool" {
				var output []string
				for _, o := range c.State.Content {
					if o.Type == "text" {
						output = append(output, o.Text)
					}
				}
				part.Tool, part.CallID = c.Name, c.ID
				part.State = openCodePartState{Status: c.State.Status, Input: c.State.Input,
					Output: strings.Join(output, "\n"), Error: c.State.Error.Message}
				if part.State.Status == "streaming" { // the call's input was still being written
					part.State.Status = "pending"
				}
			}
			msg.Parts = append(msg.Parts, part)
		}
	case "shell":
		msg.Info.Role = "assistant"
		input, _ := json.Marshal(map[string]string{"command": second.Command})
		state := openCodePartState{Status: "completed", Input: input, Output: second.Output.Output}
		if second.Status == "running" {
			state.Status = "running"
		}
		msg.Parts = []openCodePart{{Type: "tool", Tool: "shell", CallID: second.ShellID, State: state}}
	}
	return msg
}

// openCodeImageData are the first base64 characters of the images OpenCode takes: PNG, JPEG,
// GIF and WebP.
var openCodeImageData = [][]byte{[]byte("iVBORw0KGgo"), []byte("/9j/"), []byte("R0lGOD"), []byte("UklGR")}

// withoutOpenCodeImage is a line of the export without the image it holds. OpenCode 2 exports
// an attached image as bare base64 in a field of its own line, which LaunchSpec.StripImageData
// does not know (it drops data URLs, OpenCode 1's form); neither reader shows an image.
func withoutOpenCodeImage(line []byte) []byte {
	data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte(`"data": "`))
	if !ok {
		return line
	}
	for _, head := range openCodeImageData {
		if bytes.HasPrefix(data, head) {
			if bytes.HasSuffix(data, []byte(",")) {
				return []byte(`"data": "",`)
			}
			return []byte(`"data": ""`)
		}
	}
	return line
}

// openCodeNoPlugins is a configuration that lets OpenCode 2 load no plugin and start no MCP
// server. 2.4.5 and later have an action for each; 2.2.0 has integration.use for both.
const openCodeNoPlugins = `{"policies":[` +
	`{"action":"plugin.use","resource":"*","effect":"deny"},{"action":"mcp.use","resource":"*","effect":"deny"},` +
	`{"action":"integration.use","resource":"plugin:*","effect":"deny"},{"action":"integration.use","resource":"mcp:*","effect":"deny"}]}`

// readOpenCodeWithoutPlugins makes spec, a command of OpenCode 2 that reads the configuration in
// configHome, load no plugin and start no MCP server of it, and returns what removes the folder
// made for it once the child is gone. OpenCode 2 applies the policies of its configuration
// folder over those of every other file, so the engine's stand there and the account's own file
// is read beside them (OPENCODE_CONFIG): a policy the account wrote cannot allow a plugin again.
// OpenCode takes one such file; where the account has both names, it is opencode.jsonc, whose
// values win over opencode.json's.
func (m *Module) readOpenCodeWithoutPlugins(spec *LaunchSpec, configHome string) (remove func(), err error) {
	dir, err := confine.ChildTempDir()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(openCodeNoPlugins), 0o600); err != nil {
		confine.RemoveChildTemp(dir)
		return nil, err
	}
	setLaunchEnv(spec, m.configHomeEnvForDriver(providerDriverOpenCode), dir)
	for _, name := range []string{"opencode.jsonc", "opencode.json"} {
		if _, err := os.Stat(filepath.Join(configHome, name)); err == nil {
			setLaunchEnv(spec, envOpenCodeConfig, filepath.Join(configHome, name))
			break
		}
	}
	spec.AllowRead(dir)
	return func() { confine.RemoveChildTemp(dir) }, nil
}
