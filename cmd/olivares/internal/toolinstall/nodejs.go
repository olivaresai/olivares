// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// NodeFolder holds, under the tools root, the Node.js the ACP Registry's npm agents run on
// (GitHub Copilot, Qwen Code, Kimi Code, GLM Agent). Without it, installing one of them
// from the console failed on a host with no Node.js ("requires Node.js on this host;
// install Node.js and try again"), a step only a terminal could take. Installing an npm
// agent places this one; the agent's launcher and its install probe run it, and a host's
// own Node.js is used only on a platform with no pin. The tools list does not report it:
// it is no tool of its own.
const NodeFolder = ".nodejs"

// nodePins maps GOARCH to the official Node.js release archive (nodejs.org, the active LTS
// line 24, whose 24.23.0 is inside every npm agent's declared range: GLM Agent's
// ^20.19.0 || ^22.13.0 || >=24, Kimi Code's >=22.19.0, Qwen Code's >=22.0.0), bound by the
// archive's sha256 in the release's SHASUMS256.txt (its OpenPGP signature verified with
// the Node.js release team's keys) and by its bin/node's own sha256. glibc builds: on a
// musl host (Alpine) the launcher runs the host's Node.js, which its package depends on.
// A variable so tests can serve a fixture.
var nodePins = map[string]helperPin{
	"amd64": {Version: "24.23.0", Platform: "linux-x64",
		URL:  "https://nodejs.org/dist/v24.23.0/node-v24.23.0-linux-x64.tar.gz",
		Size: 58497812, SHA256: "87245483164e626bcc267117435d5642609c53df37a26cc51d9545cc9956b49a",
		Member: "node-v24.23.0-linux-x64/bin/node", ProgramSize: 126911176,
		ProgramSHA256: "20cde0b1c49e2e26eb1807a4db216f18b015dd4c94e7a04fcab6b1bbaed35ec7"},
	"arm64": {Version: "24.23.0", Platform: "linux-arm64",
		URL:  "https://nodejs.org/dist/v24.23.0/node-v24.23.0-linux-arm64.tar.gz",
		Size: 58175392, SHA256: "bf65da170e4379961830989f2ae8e56cc537797ff836568da955ea66a267a7fd",
		Member: "node-v24.23.0-linux-arm64/bin/node", ProgramSize: 123451560,
		ProgramSHA256: "ebaf02f4cae1bc12b64920702fb2eb6691d96345438f4732505d6c0105c52580"},
}

// nodejs is the helper the ACP Registry's npm agents run on.
var nodejs = helper{
	Name: "Node.js", Folder: NodeFolder, Program: "node", For: "the ACP Registry's npm agents",
	Origins: []string{"https://nodejs.org"},
	Pins:    func() map[string]helperPin { return nodePins },
}

// nodePinned reports whether the official Node.js builds run on platform: Linux with glibc.
// A platform that names no libc is this host's: the ACP Registry's platform words carry none,
// so an npm agent's plan has Libc "", and on Alpine that is musl, where they cannot run.
func nodePinned(p PlatformV2) bool {
	libc := p.Libc
	if libc == "" {
		libc = hostLibc()
	}
	return p.OS == "linux" && libc == "glibc"
}

// nodeProgram is the pinned node under root an npm agent of platform runs, when it is in
// place (ensureNode placed it before the agent); "" otherwise, and the agent runs the host's
// Node.js. What is on disk when the agent is placed decides its launcher, so an engine that
// places no helpers writes the launcher it always wrote.
func nodeProgram(root string, p PlatformV2) string {
	if !nodePinned(p) {
		return ""
	}
	dir := nodejs.dir(root, p.Arch)
	if dir == "" {
		return ""
	}
	node := filepath.Join(dir, nodejs.Program)
	if fi, err := os.Stat(node); err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
		return ""
	}
	return node
}

// hostPlatformV2 is HostPlatform in the v2 plan's form.
func hostPlatformV2() PlatformV2 {
	return PlatformV2(HostPlatform())
}

// ensureNode places the pinned Node.js for the platform under destRoot (helper.ensure);
// on a platform with none it places nothing and the agent runs the host's Node.js.
func ensureNode(ctx context.Context, fetch fetcher, destRoot string, p PlatformV2, progress io.Writer) error {
	if !nodePinned(p) {
		return nil
	}
	return nodejs.ensure(ctx, fetch, destRoot, p.Arch, progress)
}

// placedNodes is every node placed under root's Node.js folder, this build's pin or an
// earlier one: an npm agent installed beside an earlier pin names that node in its
// launcher, and the folder stays in place, so a later pin does not make the agent damage.
func placedNodes(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, NodeFolder))
	if err != nil {
		return nil
	}
	var nodes []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		node := filepath.Join(root, NodeFolder, e.Name(), nodejs.Program)
		if fi, err := os.Lstat(node); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			nodes = append(nodes, node)
		}
	}
	return nodes
}
