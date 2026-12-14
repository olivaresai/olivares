// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"io"
	"runtime"
)

// RipgrepFolder holds, under the tools root, the ripgrep OpenCode's glob and grep
// run. OpenCode runs the rg on its PATH, else one it downloads from
// github.com at first use, which a confined session cannot reach; installing
// OpenCode places this one, and an OpenCode launch puts its folder first on PATH.
// The tools list does not report it: it is no tool of its own.
const RipgrepFolder = ".ripgrep"

// ripgrepPins maps GOARCH to the ripgrep release archive OpenCode 1.19.4 would download
// for the platform, bound by the archive's and its program's sha256 (GitHub's asset digest
// and the release's own .sha256 file agree). A variable so tests can serve a fixture.
var ripgrepPins = map[string]helperPin{
	"amd64": {Version: "15.1.0", Platform: "x86_64-unknown-linux-musl",
		URL:  "https://github.com/BurntSushi/ripgrep/releases/download/15.1.0/ripgrep-15.1.0-x86_64-unknown-linux-musl.tar.gz",
		Size: 2263077, SHA256: "1c9297be4a084eea7ecaedf93eb03d058d6faae29bbc57ecdaf5063921491599",
		Member: "ripgrep-15.1.0-x86_64-unknown-linux-musl/rg", ProgramSize: 5445512,
		ProgramSHA256: "ebeaf56f8a25e102e9419933423738b3a2a613a444fd749d695e15eba53f71f2"},
	"arm64": {Version: "15.1.0", Platform: "aarch64-unknown-linux-gnu",
		URL:  "https://github.com/BurntSushi/ripgrep/releases/download/15.1.0/ripgrep-15.1.0-aarch64-unknown-linux-gnu.tar.gz",
		Size: 1869959, SHA256: "2b661c6ef508e902f388e9098d9c4c5aca72c87b55922d94abdba830b4dc885e",
		Member: "ripgrep-15.1.0-aarch64-unknown-linux-gnu/rg", ProgramSize: 4543848,
		ProgramSHA256: "968cabe8efed72fd8fd482cb76b6084fcb695fc5293af7fb62296b02f487fb69"},
}

// searchesWithRipgrep reports whether installing driver places the pinned ripgrep: OpenCode's
// glob and grep run it, and a Qwen Code session where SELinux enforces searches with it instead
// of the rg its package bundles, which the policy refuses (modules/sessions prepareQwenSearch).
func searchesWithRipgrep(driver string) bool {
	return driver == DriverOpenCode || driver == "qwen-code"
}

// ripgrep is the helper OpenCode's glob and grep run.
var ripgrep = helper{
	Name: "ripgrep", Folder: RipgrepFolder, Program: "rg", For: "OpenCode's glob and grep",
	Origins: []string{"https://github.com", "https://release-assets.githubusercontent.com"},
	Pins:    func() map[string]helperPin { return ripgrepPins },
}

// Ripgrep is the folder of this host's pinned ripgrep under the tools root and
// the sha256 of its rg; "" when ripgrep is not pinned for this platform.
func Ripgrep(root string) (dir, programSHA256 string) {
	if dir = ripgrepDir(root, runtime.GOARCH); dir == "" {
		return "", ""
	}
	return dir, ripgrepPins[runtime.GOARCH].ProgramSHA256
}

func ripgrepDir(root, arch string) string { return ripgrep.dir(root, arch) }

// ensureRipgrep places the pinned ripgrep for arch under destRoot (helper.ensure).
func ensureRipgrep(ctx context.Context, fetch fetcher, destRoot, arch string, progress io.Writer) error {
	return ripgrep.ensure(ctx, fetch, destRoot, arch, progress)
}
