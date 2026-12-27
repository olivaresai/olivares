// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
)

// openCodeProgramTool is OpenCode 2's tool that runs a program the agent wrote, from which it
// calls every MCP tool (2.6.6). Its request has kind other and the program as input.code: that
// is what the person who decides reads. It stays another tool to the live policy and the
// preset, never a shell command.
const openCodeProgramTool = "execute"

// UnmarshalJSON reads only native command/path facts, never titles, descriptions,
// file contents, patches or output. Unsupported metadata leaves the projection
// incomplete; it must not change the existing permission request's validity.
func (call *acpToolCall) UnmarshalJSON(raw []byte) error {
	type identity acpToolCall
	var decoded identity
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	*call = acpToolCall(decoded)
	var input struct {
		Title    string                     `json:"title"`
		Meta     map[string]json.RawMessage `json:"_meta"`
		RawInput struct {
			Command          *string `json:"command"`
			CommandLine      *string `json:"CommandLine"`
			CommandLineSnake *string `json:"command_line"`
			CommandLineCamel *string `json:"commandLine"`
			Cmd              *string `json:"cmd"`
			Code             *string `json:"code"`
			FilePath         string  `json:"filePath"`
			Filepath         string  `json:"filepath"`
			FilePathSnake    string  `json:"file_path"`
			TargetFile       string  `json:"TargetFile"`
			TargetFileSnake  string  `json:"target_file"`
			Path             string  `json:"path"`
			PathPascal       string  `json:"Path"`
			ParentDir        string  `json:"parentDir"`
			WorkingDirectory string  `json:"WorkingDirectory"`
			WorkingDirSnake  string  `json:"working_dir"`
			WorkingDirCamel  string  `json:"workingDirectory"`
			CwdPascal        string  `json:"Cwd"`
			Cwd              string  `json:"cwd"`
			Question         string  `json:"question"`
			Questions        []struct {
				Question string `json:"question"`
			} `json:"questions"`
			Directories []string `json:"directories"`
			Files       []struct {
				FilePath string `json:"filePath"`
				MovePath string `json:"movePath"`
			} `json:"files"`
		} `json:"rawInput"`
		Locations []struct {
			Path string `json:"path"`
		} `json:"locations"`
	}
	complete := json.Unmarshal(raw, &input) == nil
	// encoding/json gives a field the last key that matches it in any case; the tools
	// read their input in JavaScript, Python or Rust, which take the exact key. An input
	// with "command" and "Command" would show the policy one command and run the other.
	if jsonKeysRepeat(raw) {
		call.keysRepeat = true
		complete = false
	}
	call.searchesSessionFolder = complete && call.Kind == "search" && len(input.Locations) == 0 && openCodeFolderSearch(raw)
	call.securityWarning = extractAGYSecurityWarning(input.Meta)
	call.questionPrompt = cleanACPDisplayText(input.RawInput.Question, 1000)
	if call.questionPrompt == "" && len(input.RawInput.Questions) > 0 {
		call.questionPrompt = cleanACPDisplayText(input.RawInput.Questions[0].Question, 1000)
	}
	call.fallbackTitle = cleanACPDisplayText(input.Title, 500)
	call.title = strings.TrimSpace(input.Title)
	var metaToolName string
	if raw, ok := input.Meta["toolName"]; ok && json.Unmarshal(raw, &metaToolName) == nil {
		call.metaToolName = metaToolName
	}
	var vibeToolName, vibeEffectKind string
	if raw, ok := input.Meta["tool_name"]; ok && json.Unmarshal(raw, &vibeToolName) == nil {
		call.vibeToolName = vibeToolName
	}
	if raw, ok := input.Meta["effect_kind"]; ok && json.Unmarshal(raw, &vibeEffectKind) == nil {
		call.vibeEffectKind = vibeEffectKind
	}
	facts := codexApprovalFacts{}
	var chosenCmd *string
	for _, cmd := range []*string{
		input.RawInput.Command,
		input.RawInput.CommandLine,
		input.RawInput.CommandLineSnake,
		input.RawInput.CommandLineCamel,
		input.RawInput.Cmd,
	} {
		if cmd == nil {
			continue
		}
		if chosenCmd == nil {
			chosenCmd = cmd
		} else if *cmd != *chosenCmd {
			// Two keys naming two different commands: OpenCode runs command (measured), so it is
			// read; for any other driver, which one runs is unknown (acpRefusesWithoutFacts).
			call.commandsDisagree = true
		}
	}
	if chosenCmd == nil && call.Kind == "other" && call.title == openCodeProgramTool {
		chosenCmd = input.RawInput.Code
	}
	if chosenCmd != nil {
		facts.CommandLine = *chosenCmd
	}
	addPath := func(path string) {
		if path != "" && strings.TrimSpace(path) == "" {
			complete = false
			return
		}
		if path != "" && len(facts.FilePaths) <= maxProviderApprovalPaths && !slices.Contains(facts.FilePaths, path) {
			facts.FilePaths = append(facts.FilePaths, path)
		}
	}
	for _, location := range input.Locations {
		if strings.TrimSpace(location.Path) == "" {
			complete = false
		}
		addPath(location.Path)
	}
	for _, path := range []string{
		input.RawInput.FilePath,
		input.RawInput.Filepath,
		input.RawInput.FilePathSnake,
		input.RawInput.TargetFile,
		input.RawInput.TargetFileSnake,
		input.RawInput.Path,
		input.RawInput.PathPascal,
		input.RawInput.ParentDir,
	} {
		addPath(path)
	}
	if call.Kind == "execute" {
		for _, wd := range []string{
			input.RawInput.WorkingDirectory,
			input.RawInput.WorkingDirSnake,
			input.RawInput.WorkingDirCamel,
			input.RawInput.CwdPascal,
			input.RawInput.Cwd,
		} {
			addPath(wd)
		}
	}
	for _, path := range input.RawInput.Directories {
		if strings.TrimSpace(path) == "" {
			complete = false
		}
		addPath(path)
	}
	for _, file := range input.RawInput.Files {
		if strings.TrimSpace(file.FilePath) == "" {
			complete = false
		}
		addPath(file.FilePath)
		addPath(file.MovePath)
	}
	// A tool that runs a command and names none has no fact worth reviewing, whatever
	// paths it also lists.
	runsAnUnnamedCommand := call.Kind == "execute" && strings.TrimSpace(facts.CommandLine) == ""
	facts.Complete = complete && !runsAnUnnamedCommand && (strings.TrimSpace(facts.CommandLine) != "" || len(facts.FilePaths) > 0)
	call.facts = cleanApprovalFacts(facts)
	return nil
}

func extractAGYSecurityWarning(metas ...map[string]json.RawMessage) string {
	for _, meta := range metas {
		raw, ok := meta["agy.security.warning"]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var text string
		if json.Unmarshal(raw, &text) == nil {
			if cleaned := cleanACPDisplayText(text, 1000); cleaned != "" {
				return cleaned
			}
			continue
		}
		var obj struct {
			Message string `json:"message"`
			Summary string `json:"summary"`
			Text    string `json:"text"`
			Warning string `json:"warning"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			for _, v := range []string{obj.Message, obj.Summary, obj.Text, obj.Warning} {
				if cleaned := cleanACPDisplayText(v, 1000); cleaned != "" {
					return cleaned
				}
			}
		}
	}
	return ""
}

func cleanACPDisplayText(s string, maxBytes int) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			continue
		default:
			if b.Len()+len(string(r)) > maxBytes {
				return strings.TrimSpace(b.String())
			}
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// openCodeFolderSearch reports a glob or grep that names no folder, which OpenCode runs
// in the session folder (1.19.4). OpenCode asks for them with their own input only
// (pattern, path, include) and titles them with the pattern; an MCP tool it also gives
// kind search (context, context7_*) asks with empty metadata, so it is not one.
// The title only recognizes the tool here: it is never a fact.
func openCodeFolderSearch(raw []byte) bool {
	var shape struct {
		Title    string         `json:"title"`
		RawInput map[string]any `json:"rawInput"`
	}
	if json.Unmarshal(raw, &shape) != nil {
		return false
	}
	pattern, _ := shape.RawInput["pattern"].(string)
	if strings.TrimSpace(pattern) == "" || shape.Title != pattern {
		return false
	}
	for key, value := range shape.RawInput {
		text, isText := value.(string)
		switch {
		case key == "pattern":
		case key == "include" && isText:
		case key == "path" && isText && text == "":
		default:
			return false
		}
	}
	return true
}

// jsonKeysRepeat reports whether an object anywhere in raw gives a key twice, or two keys
// equal under the case folding encoding/json matches field names with (bytes.EqualFold).
// Unreadable JSON is not judged here: its own decoding fails.
func jsonKeysRepeat(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func() (bool, error)
	walk = func() (bool, error) {
		tok, err := dec.Token()
		if err != nil {
			return false, err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return false, nil
		}
		seen := map[string]bool{}
		for dec.More() {
			if delim == '{' {
				key, err := dec.Token()
				if err != nil {
					return false, err
				}
				name, _ := key.(string)
				folded := foldJSONKey(name)
				if seen[folded] {
					return true, nil
				}
				seen[folded] = true
			}
			if repeat, err := walk(); repeat || err != nil {
				return repeat, err
			}
		}
		_, err = dec.Token()
		return false, err
	}
	repeat, _ := walk()
	return repeat
}

// foldJSONKey maps every rune of s to the smallest rune of its simple case-folding orbit,
// so two keys fold to the same string exactly when bytes.EqualFold holds for them.
func foldJSONKey(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}
