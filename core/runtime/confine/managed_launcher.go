// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

const (
	managedLauncherMaxBytes = 4096
	cursorScriptMaxBytes    = 16384
	copilotNPMPath          = "/usr/local/bin:/usr/bin:/bin"
)

// ManagedLauncherOptions controls managed-tool launcher unwrapping.
type ManagedLauncherOptions struct {
	// ManagedToolsRoot is the configured root directory that owns Olivares-managed tool
	// installations. Only programs laid out as <root>/<driver>/<release-or-staging>/bin/<prog>
	// under this directory (reached without symlinks) are unwrapped. Empty disables unwrapping.
	ManagedToolsRoot string
	// RefuseOnMismatch refuses launch with *ManagedLauncherMismatchError when an exact
	// Olivares launcher under ManagedToolsRoot points to an unrecognized vendor script
	// (used on SELinux enforcing hosts where falling back to a shell or Node trampoline is
	// known to fail). When false, the original launcher is returned unchanged alongside
	// ManagedLauncherResult.Mismatch so the caller can log one warning and run it as before.
	RefuseOnMismatch bool
	// InspectOnly skips probing the bundled binary (for example Cursor's node --version
	// check) when the engine only wants to detect drift or emit a pre-flight warning.
	InspectOnly bool
}

// ManagedLauncherMismatchError reports that an Olivares-written managed launcher points to
// a vendor script whose format changed and cannot be safely unwrapped.
type ManagedLauncherMismatchError struct {
	Tool   string
	Script string
	Reason string
}

// Error returns a concise, actionable message safe for CLI output and API responses.
func (e *ManagedLauncherMismatchError) Error() string {
	tool := e.Tool
	if tool == "" {
		tool = "this tool"
	}
	script := e.Script
	if script == "" {
		script = "vendor launcher"
	}
	return fmt.Sprintf("Olivares AI could not start %s because its launcher script (%s) changed format and cannot run under enforcing SELinux. Update Olivares AI or reinstall the tool.", tool, script)
}

// ManagedLauncherResult is the resolved executable, argv, environment, and (on Linux)
// the held O_RDONLY|O_NOFOLLOW|O_CLOEXEC descriptor of the verified binary to execute via
// execveat(AT_EMPTY_PATH). ExecFD is -1 when Program should be executed by path.
type ManagedLauncherResult struct {
	Program  string
	Argv     []string
	Env      []string
	ExecFD   int
	Mismatch *ManagedLauncherMismatchError
}

// InspectManagedLauncher checks a managed launcher for drift without leaving any
// descriptor open. Callers in the engine process use it to refuse launch on enforcing
// SELinux or log a single warning on non-SELinux before falling back to the vendor script.
func InspectManagedLauncher(program string, argv, env []string, opts ManagedLauncherOptions) (ManagedLauncherResult, error) {
	opts.InspectOnly = true
	res, err := ResolveManagedLauncher(program, argv, env, opts)
	res.Close()
	return res, err
}

// parseManagedToolsProgram checks whether program lies under managedToolsRoot with the
// exact 4-component managed release or staging layout:
//
//	<managedToolsRoot>/<driver>/<release-or-staging>/bin/<program>
//
// Staging directories (<driver>/.staging.<ver>-<plat>.<rand>/bin/<program>) are accepted
// because install probes run from them before atomic placement. Dot-prefixed drivers
// (such as .nodejs or .ripgrep) and any non-canonical or traversing path are rejected.
func parseManagedToolsProgram(managedToolsRoot, program string) (driver, release, base string, ok bool) {
	if managedToolsRoot == "" || program == "" {
		return "", "", "", false
	}
	if !filepath.IsAbs(managedToolsRoot) || filepath.Clean(managedToolsRoot) != managedToolsRoot || strings.ContainsRune(managedToolsRoot, 0) {
		return "", "", "", false
	}
	if !filepath.IsAbs(program) || filepath.Clean(program) != program || strings.ContainsRune(program, 0) {
		return "", "", "", false
	}
	rel, err := filepath.Rel(managedToolsRoot, program)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 4 || parts[2] != "bin" {
		return "", "", "", false
	}
	driver, release, base = parts[0], parts[1], parts[3]
	if driver == "" || driver == "." || driver == ".." || strings.HasPrefix(driver, ".") {
		return "", "", "", false
	}
	if release == "" || release == "." || release == ".." {
		return "", "", "", false
	}
	if base == "" || base == "." || base == ".." || strings.HasPrefix(base, ".") {
		return "", "", "", false
	}
	return driver, release, base, true
}

// parseManagedExecWrapper matches the exact Olivares wrapper script written by
// the ACP Registry and Cursor installers and returns the relative path under
// lib/<program>/.
func parseManagedExecWrapper(programName, content string) (string, bool) {
	prefix := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/" + programName + "/"
	const suffix = "\" \"$@\"\n"
	if !strings.HasPrefix(content, prefix) || !strings.HasSuffix(content, suffix) {
		return "", false
	}
	rel := content[len(prefix) : len(content)-len(suffix)]
	if rel == "" || strings.ContainsAny(rel, "\"'\\$`\n\r\x00") {
		return "", false
	}
	if strings.HasPrefix(rel, "/") || path.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// parseManagedNPMLauncher matches the exact Olivares Node.js launcher written
// for ACP Registry npm agents and returns the relative path under lib/<program>/.
func parseManagedNPMLauncher(programName, content string) (string, bool) {
	if !strings.HasPrefix(content, "#!") {
		return "", false
	}
	_, rest, ok := strings.Cut(content, "\n")
	if !ok {
		return "", false
	}
	prefix := "'use strict';\n" +
		"// " + programName + " on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/" + programName + "/"
	const suffix = "\");\nrequire('node:module').runMain();\n"
	if !strings.HasPrefix(rest, prefix) || !strings.HasSuffix(rest, suffix) {
		return "", false
	}
	rel := rest[len(prefix) : len(rest)-len(suffix)]
	if rel == "" || strings.ContainsAny(rel, "\"'\\$`\n\r\x00") {
		return "", false
	}
	if strings.HasPrefix(rel, "/") || path.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// copilotPackageCandidates returns the platform package directories in the exact
// order @github/copilot's npm-loader.js resolves them on Linux:
// ["copilot-linuxmusl-<arch>", "copilot-linux-<arch>"] on musl Linux, and
// ["copilot-linux-<arch>"] on glibc Linux.
func copilotPackageCandidates(nonGlibc bool, goarch string) ([]string, bool) {
	var nodeArch string
	switch goarch {
	case "amd64":
		nodeArch = "x64"
	case "arm64":
		nodeArch = "arm64"
	default:
		return nil, false
	}
	if nonGlibc {
		return []string{"copilot-linuxmusl-" + nodeArch, "copilot-linux-" + nodeArch}, true
	}
	return []string{"copilot-linux-" + nodeArch}, true
}

// cursorDesiredFlags mirrors Cursor CLI's cursor-agent script flag selection:
// primary holds the full set of requested flags (--disable-sigusr1 and/or
// --use-system-ca), and fallback holds ["--use-system-ca"] when both were
// requested so an older Node rejecting --disable-sigusr1 still gets system CAs.
func cursorDesiredFlags(script []byte, env []string) (primary, fallback []string) {
	wantDisableSigusr1 := false
	if bytes.Contains(script, []byte("--disable-sigusr1")) {
		allowInspect := envValue(env, "CURSOR_AGENT_ALLOW_PROCESS_INSPECTION")
		if allowInspect != "1" && allowInspect != "true" {
			wantDisableSigusr1 = true
			primary = append(primary, "--disable-sigusr1")
		}
	}
	wantSystemCA := false
	if bytes.Contains(script, []byte("--use-system-ca")) {
		if envValue(env, "AGENT_CLI_CREDENTIAL_STORE") != "file" {
			wantSystemCA = true
			primary = append(primary, "--use-system-ca")
		}
	}
	if wantDisableSigusr1 && wantSystemCA {
		fallback = []string{"--use-system-ca"}
	}
	return primary, fallback
}

func managedToolDisplayName(driver, base string) string {
	switch driver {
	case "cursor":
		return "Cursor CLI"
	case "github-copilot":
		return "GitHub Copilot"
	case "antigravity":
		return "Antigravity"
	case "mistral-vibe":
		return "Mistral Vibe"
	case "muse-code":
		return "Muse Code"
	case "qwen-code":
		return "Qwen Code"
	case "gemini-cli":
		return "Gemini CLI"
	}
	if driver != "" {
		return driver
	}
	return base
}

func safeEnvPath(val string) (string, bool) {
	if val == "" || strings.ContainsAny(val, "\n\r\x00") {
		return "", false
	}
	return filepath.Clean(val), true
}

func envValue(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			val = entry[len(prefix):]
		}
	}
	return val
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}
