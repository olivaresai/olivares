// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// nodeFxNode is a stand-in node for the npm agent's probe: given -e <script> <manifest>, it
// prints the manifest's version, as the real probe script does.
const nodeFxNode = "#!/bin/sh\n[ \"$1\" = -e ] || exit 9\nsed -n 's/.*\"version\":\"\\([^\"]*\\)\".*/\\1/p' \"$3\"\n"

// nodeFxServe serves a Node.js release archive holding nodeFxNode (and a file beside it that
// is never placed) and pins it, for the duration of the test.
func nodeFxServe(t *testing.T, s *tlsMapServer) helperPin {
	t.Helper()
	program := []byte(nodeFxNode)
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	for _, m := range []struct {
		name string
		body []byte
	}{{"node-v24.23.0-fx/README.md", []byte("readme")}, {"node-v24.23.0-fx/bin/node", program}} {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o755, Size: int64(len(m.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(m.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := raw.Bytes()
	s.put("/dist/node-fx.tar.gz", archive)
	pin := helperPin{Version: "24.23.0", Platform: "linux-fx", URL: s.url() + "/dist/node-fx.tar.gz",
		Size: int64(len(archive)), SHA256: sha256Hex(archive), Member: "node-v24.23.0-fx/bin/node",
		ProgramSHA256: sha256Hex(program), ProgramSize: int64(len(program))}
	pins, origins := nodePins, nodejs.Origins
	nodePins = map[string]helperPin{"amd64": pin}
	nodejs.Origins = []string{s.url()}
	t.Cleanup(func() { nodePins, nodejs.Origins = pins, origins })
	return pin
}

// setPackage serves body as the fixture's package at path, with the integrity and length
// the snapshot then records for it.
func (fx *npmFx) setPackage(t *testing.T, path string, body []byte) {
	t.Helper()
	for i, p := range fx.entry.NPM.Packages {
		if p.Path != path {
			continue
		}
		p.Integrity, p.Size = npmFxSRI(body), int64(len(body))
		fx.entry.NPM.Packages[i] = p
		fx.s.put(strings.TrimPrefix(p.Tarball, fx.s.url()), body)
		fx.tarball[path] = body
		return
	}
	t.Fatalf("the fixture has no package %s", path)
}

// nodeFxEngine is the registry fixture's engine, placing helpers as the product's does.
func nodeFxEngine(t *testing.T, fx *npmFx) (*Engine, string) {
	t.Helper()
	dir := toolinstalltest.ExecCapableDir(t)
	r := NewRegistryArchive(regFxDriver, fx.s.client())
	r.probeBudget = 5 * time.Second
	cat, err := NewCapabilityCatalog(NewCatalog(), r)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngineWithCapabilities(cat, EngineOptions{InstallerVersion: "test", PlaceHelpers: true, Now: func() time.Time {
		return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	}})
	recordChildren(eng)
	stubLandlock(t)
	return eng, filepath.Join(dir, "tools")
}

// An npm agent installs on a host with no Node.js of its own: the install places the pinned
// Node.js first, the agent's launcher and its install probe run that one, a second install
// revalidates without downloading it again, and the tools list does not report its folder.
func TestNPMAgentInstallPlacesAndRunsThePinnedNode(t *testing.T) {
	fx := npmFxUse(t)
	pin := nodeFxServe(t, fx.s)
	dirs := registryNPMNodeDirs
	t.Cleanup(func() { registryNPMNodeDirs = dirs })
	registryNPMNodeDirs = []string{filepath.Join(t.TempDir(), "no-host-node")}
	agent := npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent","version":"` + regFxVersion + `"}`, "dist/cli.js": "console.log('2.0.1')\n"})
	fx.setPackage(t, "node_modules/@t/agent", agent)
	eng, root := nodeFxEngine(t, fx)
	children := recordChildren(eng)

	var progress strings.Builder
	rec, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, &progress)
	if err != nil {
		t.Fatalf("install with no host Node.js: %v\n%s", err, progress.String())
	}
	node := filepath.Join(root, NodeFolder, pin.Version+"-"+pin.Platform, "node")
	if got, err := os.ReadFile(node); err != nil || string(got) != nodeFxNode {
		t.Fatalf("pinned node = %q %v", got, err)
	}
	// The probe runs node, confined: it may read the agent's lib/<program> tree (its
	// package.json) and write its scratch, nothing else of the tools directory.
	if len(*children) != 1 {
		t.Fatalf("children built through the ChildCommand: %+v, want the one probe", *children)
	}
	probe := (*children)[0]
	if probe.program != node || len(probe.ro) != 1 || filepath.Base(probe.ro[0]) != "agent" || filepath.Base(filepath.Dir(probe.ro[0])) != "lib" {
		t.Fatalf("npm probe = %+v, want the pinned node reading only the agent's lib/agent", probe)
	}
	// The launcher is a script of the pinned node, not of a shell: under SELinux the tool's
	// domain may not map /bin/sh as an interpreter.
	launcher, err := os.ReadFile(filepath.Join(rec.Destination.ReleaseDir, "bin", "agent"))
	if err != nil || !strings.HasPrefix(string(launcher), "#!"+node+"\n") ||
		!strings.Contains(string(launcher), `process.argv[1] = require('node:path').join(__dirname, '..', "lib/agent/node_modules/@t/agent/dist/cli.js");`) ||
		!strings.HasSuffix(string(launcher), "require('node:module').runMain();\n") {
		t.Fatalf("launcher is not a script of the pinned node: %v\n%s", err, launcher)
	}
	if strings.Contains(string(launcher), "/bin/sh") || strings.Contains(string(launcher), "command -v node") {
		t.Fatalf("launcher still runs a shell or looks for the host's node:\n%s", launcher)
	}
	// A confined child that runs the agent (its session, its terminal, its sign-in) is
	// granted the folder of the node this launcher names: the kernel runs the interpreter in
	// the child's Landlock domain, so without it the exec is refused (EACCES).
	if got := confine.PinnedNodeDir(filepath.Join(rec.Destination.ReleaseDir, "bin", "agent")); got != filepath.Dir(node) {
		t.Fatalf("confine.PinnedNodeDir of the written launcher = %q, want %q", got, filepath.Dir(node))
	}
	// Bytes that are not the pin's: a second download would refuse the install.
	fx.s.put("/dist/node-fx.tar.gz", []byte("not the pinned archive"))
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, io.Discard); err != nil {
		t.Fatalf("second install does not revalidate the pinned launcher, or downloaded Node.js again: %v", err)
	}
	inv, err := eng.List(context.Background(), root)
	if err != nil || len(inv.Unexpected) != 0 || len(inv.Leftovers) != 0 || len(inv.Installed) != 1 || inv.Installed[0].State != StateInstalled {
		t.Fatalf("tools list after the install = %+v %v", inv, err)
	}
}

// The launcher of the pinned node runs the package's command as `node <command> <args>`
// does, for a CommonJS command (require.main is the command) and an ES module (its
// import.meta.main), with the arguments, the fixed PATH and the exit code. It needs a real
// node: the one on this host stands in for the pinned one.
func TestNPMNodeLauncherRunsTheCommandAsNodeDoes(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on this host")
	}
	if node, err = filepath.Abs(node); err != nil || !nodeInterpreter(node) {
		t.Skipf("node at %q cannot be an interpreter line", node)
	}
	for _, c := range []struct{ kind, pkg, cli, want string }{
		{"cjs", `{"name":"@t/agent"}`,
			"console.log('main=' + (require.main === module) + ' argv=' + JSON.stringify(process.argv.slice(2)) + ' path=' + process.env.PATH); process.exitCode = 3\n",
			`main=true argv=["--flag","two words"] path=/usr/local/bin:/usr/bin:/bin`},
		{"esm", `{"name":"@t/agent","type":"module"}`,
			"console.log('main=' + import.meta.main + ' argv=' + JSON.stringify(process.argv.slice(2)) + ' path=' + process.env.PATH); process.exitCode = 3\n",
			`main=true argv=["--flag","two words"] path=/usr/local/bin:/usr/bin:/bin`},
	} {
		t.Run(c.kind, func(t *testing.T) {
			rel := toolinstalltest.ExecCapableDir(t)
			b := driverfacts.RegistryBuild{Cmd: "node_modules/@t/agent/dist/cli.js"}
			pkg := filepath.Join(rel, "lib", "agent", "node_modules", "@t", "agent")
			for name, body := range map[string]string{"package.json": c.pkg, "dist/cli.js": c.cli} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(pkg, name)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(pkg, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			launcher := filepath.Join(rel, "bin", "agent")
			if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(launcher, []byte(registryNPMLauncher("agent", &driverfacts.RegistryNPM{Package: "@t/agent"}, b, node)), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(launcher, "--flag", "two words")
			cmd.Env = []string{"PATH=/nonexistent"}
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 || strings.TrimSpace(string(out)) != c.want {
				t.Fatalf("launcher ran %q (%v), want %q and exit code 3", out, err, c.want)
			}
		})
	}
}

// A tools root whose path cannot be named on a script's first line (a blank in it, or longer
// than Linux reads) keeps the shell launcher of the pinned node.
func TestNPMLauncherOfAnUnnamablePinnedNodeIsTheShell(t *testing.T) {
	b := driverfacts.RegistryBuild{Cmd: "node_modules/@t/agent/dist/cli.js"}
	for _, node := range []string{"/srv/my tools/.nodejs/24.23.0-linux-x64/node", "/" + strings.Repeat("d", 250) + "/node"} {
		got := registryNPMLauncher("agent", &driverfacts.RegistryNPM{Package: "@t/agent"}, b, node)
		if !strings.HasPrefix(got, "#!/bin/sh\n") || !strings.Contains(got, "NODE="+shellQuote(node)+"\n") {
			t.Errorf("launcher for %q:\n%s", node, got)
		}
	}
	if got := registryNPMLauncher("agent", &driverfacts.RegistryNPM{Package: "@t/agent"}, b, "/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node"); !strings.HasPrefix(got, "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n") {
		t.Errorf("launcher of the default tools root:\n%s", got)
	}
}

// A later build pins a newer Node.js (a security release): an agent installed beside the
// earlier pin keeps its launcher, which names the earlier node, still in place; installing
// it again places the new pin and does not treat the agent as damage.
func TestNPMAgentOfAnEarlierNodePinStillRevalidates(t *testing.T) {
	fx := npmFxUse(t)
	pin := nodeFxServe(t, fx.s)
	dirs := registryNPMNodeDirs
	t.Cleanup(func() { registryNPMNodeDirs = dirs })
	registryNPMNodeDirs = []string{filepath.Join(t.TempDir(), "no-host-node")}
	agent := npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent","version":"` + regFxVersion + `"}`, "dist/cli.js": "console.log('2.0.1')\n"})
	fx.setPackage(t, "node_modules/@t/agent", agent)
	eng, root := nodeFxEngine(t, fx)
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	later := pin
	later.Version = "24.24.0"
	nodePins = map[string]helperPin{"amd64": later}
	var progress strings.Builder
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, &progress); err != nil {
		t.Fatalf("install after a newer Node.js pin: %v\n%s", err, progress.String())
	}
	if strings.Contains(progress.String(), "replacing it with a verified copy") {
		t.Fatalf("the agent of the earlier pin was treated as damage:\n%s", progress.String())
	}
	for _, v := range []string{pin.Version, later.Version} {
		if _, err := os.Stat(filepath.Join(root, NodeFolder, v+"-"+pin.Platform, "node")); err != nil {
			t.Fatalf("node %s: %v", v, err)
		}
	}
}

// An install refused before anything is placed (here a plan approved for another selection)
// downloads no Node.js and makes no folder for it.
func TestRefusedNPMAgentInstallFetchesNoNode(t *testing.T) {
	fx := npmFxUse(t)
	nodeFxServe(t, fx.s)
	agent := npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent","version":"` + regFxVersion + `"}`, "dist/cli.js": "console.log('2.0.1')\n"})
	fx.setPackage(t, "node_modules/@t/agent", agent)
	eng, root := nodeFxEngine(t, fx)
	_, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), &PlanV2{Digest: "sha256:another-selection"}, io.Discard)
	if KindOf(err) != KindPlanChanged {
		t.Fatalf("install with a stale approved plan = %v, want %s", err, KindPlanChanged)
	}
	if _, err := os.Stat(filepath.Join(root, NodeFolder)); !os.IsNotExist(err) {
		t.Fatalf("a refused install placed the Node.js folder: %v", err)
	}
}

// An install from before the pinned Node.js (its launcher runs the host's) is still this
// installer's: an upgrade does not turn it into damage.
func TestNPMAgentLauncherOfTheHostNodeStillRevalidates(t *testing.T) {
	fx := npmFxUse(t)
	nodeFxServe(t, fx.s)
	host := filepath.Join(toolinstalltest.ExecCapableDir(t), "bin")
	if err := os.MkdirAll(host, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "node"), []byte(nodeFxNode), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := registryNPMNodeDirs
	t.Cleanup(func() { registryNPMNodeDirs = dirs })
	registryNPMNodeDirs = []string{host}
	agent := npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent","version":"` + regFxVersion + `"}`, "dist/cli.js": "console.log('2.0.1')\n"})
	fx.setPackage(t, "node_modules/@t/agent", agent)
	eng, root := nodeFxEngine(t, fx)
	eng.placeHelpers = false // the engine of the earlier release placed no Node.js
	rec, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	launcher, _ := os.ReadFile(filepath.Join(rec.Destination.ReleaseDir, "bin", "agent"))
	if !strings.Contains(string(launcher), "command -v node") {
		t.Fatalf("an install with no pinned Node.js should run the host's:\n%s", launcher)
	}
	eng.placeHelpers = true // this release's engine
	var progress strings.Builder
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, &progress); err != nil {
		t.Fatalf("the earlier launcher is refused after the upgrade: %v", err)
	}
	if strings.Contains(progress.String(), "replacing it with a verified copy") {
		t.Fatalf("the earlier install was treated as damage: %s", progress.String())
	}
}

// On a musl host (Alpine) an npm agent's install fetches no Node.js: the official builds are
// glibc's, so its launcher runs the host's Node.js, the one its package depends on, as its
// install probe does.
func TestNPMAgentInstallOnAMuslHostRunsTheHostNode(t *testing.T) {
	fx := npmFxUse(t)
	nodeFxServe(t, fx.s)
	fx.s.put("/dist/node-fx.tar.gz", []byte("a musl host must not fetch this"))
	pinLoaders(t, false, true)
	host := filepath.Join(toolinstalltest.ExecCapableDir(t), "bin")
	if err := os.MkdirAll(host, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "node"), []byte(nodeFxNode), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := registryNPMNodeDirs
	t.Cleanup(func() { registryNPMNodeDirs = dirs })
	registryNPMNodeDirs = []string{host}
	agent := npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent","version":"` + regFxVersion + `"}`, "dist/cli.js": "console.log('2.0.1')\n"})
	fx.setPackage(t, "node_modules/@t/agent", agent)
	eng, root := nodeFxEngine(t, fx)
	rec, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, io.Discard)
	if err != nil {
		t.Fatalf("install on a musl host: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, NodeFolder)); !os.IsNotExist(err) {
		t.Fatalf("a musl host got the glibc Node.js folder: %v", err)
	}
	launcher, _ := os.ReadFile(filepath.Join(rec.Destination.ReleaseDir, "bin", "agent"))
	if !strings.Contains(string(launcher), "command -v node") || strings.Contains(string(launcher), NodeFolder) {
		t.Fatalf("the launcher on a musl host does not run the host's Node.js:\n%s", launcher)
	}
}

// The official Node.js builds are glibc's: a musl host has no pin and runs its own.
func TestNodeIsPinnedForGlibcLinuxOnly(t *testing.T) {
	for _, c := range []struct {
		p    PlatformV2
		want bool
	}{
		{PlatformV2{OS: "linux", Arch: "amd64", Libc: "glibc"}, true},
		{PlatformV2{OS: "linux", Arch: "arm64", Libc: "glibc"}, true},
		{PlatformV2{OS: "linux", Arch: "amd64", Libc: "musl"}, false},
		{PlatformV2{OS: "darwin", Arch: "arm64"}, false},
	} {
		if got := nodePinned(c.p); got != c.want {
			t.Errorf("nodePinned(%+v) = %v, want %v", c.p, got, c.want)
		}
	}
	// An npm agent's plan names no libc (the ACP Registry's platform words carry none): it is
	// the host's, so Alpine gets no glibc Node.js.
	for _, h := range []struct {
		glibc, musl, want bool
	}{{true, false, true}, {false, true, false}} {
		pinLoaders(t, h.glibc, h.musl)
		if got := nodePinned(PlatformV2{OS: "linux", Arch: "amd64"}); got != h.want {
			t.Errorf("nodePinned(no libc) with glibc loader %v, musl loader %v = %v, want %v", h.glibc, h.musl, got, h.want)
		}
	}
	if nodeProgram(t.TempDir(), PlatformV2{OS: "linux", Arch: "amd64", Libc: "glibc"}) != "" {
		t.Error("nodeProgram answered a node that is not in place")
	}
	for arch, pin := range nodePins {
		if !strings.HasPrefix(pin.URL, "https://nodejs.org/dist/v"+pin.Version+"/") || !strings.HasSuffix(pin.Member, "/bin/node") ||
			len(pin.SHA256) != 64 || len(pin.ProgramSHA256) != 64 || pin.Size <= 0 || pin.ProgramSize <= 0 {
			t.Errorf("%s pin %+v is not an official Node.js release archive bound by its digests", arch, pin)
		}
	}
}
