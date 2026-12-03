// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"os"
	"path/filepath"
	"strings"
)

// ProgramReadDirs are the directories a confined child is granted, read and execute only,
// so that it can run program: the directory that holds it, the directory its links lead to,
// the node_modules tree it belongs to and its release's lib/<program>. A session's helper
// grants them for the session's tool (sessionPolicy), and a person's terminal for each
// managed tool it offers: one list, so the two never differ. For a managed
// release (<tools>/<driver>/<version>/bin/<program>) that is its bin and its lib/<program>,
// never the release's receipt or anything else under the tools directory.
func ProgramReadDirs(program string) []string {
	resolved := realPath(program)
	dirs := []string{filepath.Dir(program), filepath.Dir(resolved)}
	if tree := packageTree(resolved); tree != "" {
		dirs = append(dirs, tree)
	}
	if lib := programLibrary(resolved); lib != "" {
		dirs = append(dirs, lib)
	}
	return dirs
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
