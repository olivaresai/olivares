// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NodeFolder is the folder under the tools directory that holds the pinned Node.js the
// ACP Registry's npm agents run on (toolinstall.NodeFolder, which this package cannot
// import): <tools>/.nodejs/<version>-<platform>/node.
const NodeFolder = ".nodejs"

// IsSystemReadOnly reports whether path lies inside an immutable OS binary or
// library root (immutableSystemReadOnly: /usr, /bin, /sbin, /lib*). Paths under
// /opt, /etc, /proc, /sys, /snap, /nix, or test-added systemReadOnly roots
// return false so callers never skip (Dev, Ino) pinning for writable workspaces
// or Protect-carved subtrees.
func IsSystemReadOnly(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	clean := filepath.Clean(path)
	return slices.ContainsFunc(immutableSystemReadOnly, func(dir string) bool { return contains(dir, clean) })
}

// ProgramReadDirs are the directories a confined child is granted, read and execute only,
// so that it can run program: the directory that holds it, the directory its links lead to,
// the node_modules tree it belongs to and its release's lib/<program>. A session's helper
// grants them for the session's tool (sessionPolicy), and a person's terminal for each
// managed tool it offers: one list, so the two never differ. For a managed
// release (<tools>/<driver>/<version>/bin/<program>) that is its bin and its lib/<program>,
// never the release's receipt or anything else under the tools directory. A managed npm
// agent's launcher also runs the Node.js installed with it: that one folder is granted too.
func ProgramReadDirs(program string) []string {
	resolved := realPath(program)
	dirs := []string{filepath.Dir(program), filepath.Dir(resolved)}
	if tree := packageTree(resolved); tree != "" {
		dirs = append(dirs, tree)
	}
	if lib := programLibrary(resolved); lib != "" {
		dirs = append(dirs, lib)
		if node := PinnedNodeDir(resolved); node != "" {
			dirs = append(dirs, node)
		}
	}
	return dirs
}

// PinnedNodeDir is the folder of the Node.js a managed npm agent's launcher runs, or "":
// the launcher <tools>/<driver>/<release>/bin/<program> the installer writes names it as
// its interpreter, #!<tools>/.nodejs/<version>/node on its first line, or, as a shell
// script (a tools root whose path cannot be an interpreter line), on one line
// NODE='<tools>/.nodejs/<version>/node'. The kernel runs a script's interpreter under the
// same Landlock domain, so either form needs the folder granted. Only a real directory
// directly under <tools>/.nodejs, reached without a link, is answered, so a launcher
// cannot name anything else to be granted.
func PinnedNodeDir(launcher string) string {
	if !filepath.IsAbs(launcher) || filepath.Base(filepath.Dir(launcher)) != "bin" {
		return ""
	}
	tools := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(launcher))))
	f, err := os.Open(launcher)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(io.LimitReader(f, 4096))
	for first := true; scanner.Scan(); first = false {
		line := scanner.Text()
		if first {
			if interpreter, ok := strings.CutPrefix(line, "#!"); ok && interpreter != "/bin/sh" {
				return pinnedNodeDir(tools, interpreter)
			}
			continue
		}
		quoted, ok := strings.CutPrefix(line, "NODE='")
		if !ok {
			continue
		}
		node, ok := strings.CutSuffix(quoted, "'")
		if !ok || strings.Contains(node, "'") {
			return ""
		}
		return pinnedNodeDir(tools, node)
	}
	return ""
}

// pinnedNodeDir is the folder of node when node is <tools>/.nodejs/<version>/node, a real
// directory reached without a link, or "".
func pinnedNodeDir(tools, node string) string {
	if filepath.Base(node) != "node" || filepath.Clean(node) != node {
		return ""
	}
	dir := filepath.Dir(node)
	if filepath.Dir(dir) != filepath.Join(tools, NodeFolder) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err != nil || resolved != dir {
		return ""
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// programLibrary is the lib/<program> directory beside the bin that holds path,
// or "". A managed release (<tools>/<driver>/<version>/bin/<program>) loads its
// runtime from there: Gemini's bundle, Ollama's libraries. Only a real directory
// reached without a link is granted: the helper resolves a link when it grants,
// so a lib or lib/<program> link would grant its target.
func programLibrary(path string) string {
	if !filepath.IsAbs(path) || filepath.Base(filepath.Dir(path)) != "bin" {
		return ""
	}
	lib := filepath.Join(filepath.Dir(filepath.Dir(path)), "lib", filepath.Base(path))
	if resolved, err := filepath.EvalSymlinks(lib); err != nil || resolved != lib {
		return ""
	}
	if fi, err := os.Stat(lib); err != nil || !fi.IsDir() {
		return ""
	}
	return lib
}

// packageTree is the outermost node_modules directory that holds path, or "".
// A tool installed by npm, pnpm or yarn is the whole tree: Codex's launcher
// runs its native binary from a sibling package, and Node resolves a package
// from any node_modules above it.
func packageTree(path string) string {
	if i := strings.Index(path, "/node_modules/"); i >= 0 {
		return path[:i+len("/node_modules")]
	}
	return ""
}
