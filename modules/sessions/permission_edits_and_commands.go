// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"slices"
	"strings"
)

// «Edit files and run commands», the New session default (DefaultPermission), is part of
// starting a session in every edition (owner decision 2026-11-16 08:15Z, item 3). Its rules
// are the engine's own and live here, not in a session template: a launch that names it
// gets them without reading the template catalog, which is Engineer. The catalog
// still seeds a built-in template with the same rules (templates.go) for the sessions that
// named it before, and for whoever picks it there.

// permModeDontAsk is the only permission mode in which the DENIAL of a tool that matches
// no allow rule is DOCUMENTED rather than inferred, which is why an allowlist pins it
// rather than merely coexisting with it. templateapply.go says why the other modes do not
// confine an allowlist.
const permModeDontAsk = "dontAsk"

// EditsAndCommandsTemplate is the name of the template catalog's copy of these rules
// (templates.go seedBuiltins). Sessions started before EditsAndCommandsRef name that
// copy by its id, and the console still words them by this name.
const EditsAndCommandsTemplate = "Edits and commands"

// EditsAndCommandsRef is what a launch names in template_id for «Edit files and run
// commands» (the permission's own name). It is never the id of a stored template: the
// launch applies the rules below directly, and a resume and an access change read them
// from here again.
const EditsAndCommandsRef = DefaultPermission

// editsAndCommandsDescription says what the rules do, in the words the catalog shows.
const editsAndCommandsDescription = "Reads, edits files and runs commands in the session folder without asking; other tools are refused."

// The New session dialog's "Edit files and run commands" for Claude Code: an
// allowlist under dontAsk, the only mode under which an allowlist confines. The
// named tools run without a prompt (a --print child has nobody to ask) and every
// other tool is refused. Because the allowlist is the engine's own, the launch gate
// does not class it as privileged (cmd/olivares/sessiongov.go isCriticalLaunch).
// It is the dialog's default. Hook enforcement, kill switch and audit apply.
var builtinEditsAndCommandsTools = []string{"Bash", "Edit", "Glob", "Grep", "LS", "MultiEdit", "NotebookEdit", "Read", "TodoWrite", "Write"}

// SessionConnectionToolNames names the tools of the session MCP server that work on the
// connections granted to a session (connections_list, connection_check and the tool of
// each kind). «Edit files and run commands» runs them without asking, as it runs a command
// in the session folder: a connection grant is the administrators' policy for whose
// sessions may use it, and the session tool edge checks that grant, applies the live
// policy and records every use before it acts. The Business build sets it once, at init,
// from its broker's table of tools; Community offers no connection tool and leaves it nil,
// so its rules name none.
var SessionConnectionToolNames func() []string

// sessionConnectionTools is that list, each name once, with only the names a tool of the
// session MCP server can have (sessionToolName): nothing else becomes a rule.
func sessionConnectionTools() []string {
	if SessionConnectionToolNames == nil {
		return nil
	}
	var names []string
	for _, name := range SessionConnectionToolNames() {
		if name = strings.TrimSpace(name); sessionToolName(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// IsSessionConnectionTool reports whether name is one of the session MCP server's
// connection tools in this edition.
func IsSessionConnectionTool(name string) bool {
	return name != "" && slices.Contains(sessionConnectionTools(), name)
}

// claudeSessionToolRule is the permission rule Claude Code knows a tool of the session
// MCP server by: mcp__<server>__<tool>. The launch starts that server alone
// (--strict-mcp-config, ConfigureSessionMCP), so no other server can hold the name.
func claudeSessionToolRule(tool string) string {
	return "mcp__" + sessionMCPServerName + "__" + tool
}

// editsAndCommandsAllowedTools is the built-in allowlist, a copy for each caller: the
// tools that read, edit and run commands, and the session's connection tools.
func editsAndCommandsAllowedTools() []string {
	tools := slices.Clone(builtinEditsAndCommandsTools)
	for _, name := range sessionConnectionTools() {
		tools = append(tools, claudeSessionToolRule(name))
	}
	return tools
}

// applyEditsAndCommands imposes the rules on a launch that names EditsAndCommandsRef, as
// the built-in template imposed them: dontAsk with the allowlist, marked as the engine's
// own. A narrower mode named beside it is refused rather than widened, and a wider one is
// narrowed to it, as a template with an allowlist does (templateapply.go applyTo).
func applyEditsAndCommands(p *CreateRunParams) error {
	if named := strings.TrimSpace(p.PermissionMode); !p.resuming && named != "" &&
		permissionRank(named) < permissionRank(permModeDontAsk) {
		return forbiddenErr("edits and commands runs its allowed tools without asking, which is more than the permission you chose; choose edits and commands, or another permission without it")
	}
	p.TemplateID = EditsAndCommandsRef
	p.PermissionMode = permModeDontAsk
	p.AllowedTools = editsAndCommandsAllowedTools()
	p.TemplateBuiltin = true
	p.TemplateVersion = 0
	return nil
}
