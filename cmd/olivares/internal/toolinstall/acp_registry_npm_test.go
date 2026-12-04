// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// npmFx is a stand-in npm registry agent ("acp-test", package @t/agent) served from a
// local origin: its own package, one dependency, and an optional package for another
// platform that is never on the origin, so fetching it would fail.
type npmFx struct {
	s       *tlsMapServer
	entry   driverfacts.RegistryEntry
	tarball map[string][]byte
}

func npmFxPackage(t *testing.T, top string, files map[string]string) []byte {
	t.Helper()
	members := make([]regFxMember, 0, len(files))
	for name, body := range files {
		mode := int64(0o644)
		if strings.HasSuffix(name, ".js") {
			mode = 0o755
		}
		members = append(members, regFxMember{name: top + "/" + name, body: body, mode: mode})
	}
	return regFxTarGz(t, members)
}

func npmFxSRI(b []byte) string {
	sum := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

func npmFxUse(t *testing.T) *npmFx {
	t.Helper()
	s := newTLSMap(t)
	fx := &npmFx{s: s, tarball: map[string][]byte{
		"node_modules/@t/agent":   npmFxPackage(t, "package", map[string]string{"package.json": `{"name":"@t/agent"}`, "dist/cli.js": "console.log('2.0.1')\n"}),
		"node_modules/dep":        npmFxPackage(t, "dep", map[string]string{"index.js": "module.exports = 1\n", "lib/a.json": "{}"}),
		"node_modules/@t/agent-x": nil,
	}}
	var pkgs []driverfacts.RegistryNPMPackage
	for _, path := range []string{"node_modules/@t/agent", "node_modules/@t/agent-x", "node_modules/dep"} {
		body := fx.tarball[path]
		p := driverfacts.RegistryNPMPackage{Path: path, Tarball: s.url() + "/" + strings.ReplaceAll(path, "/", "_") + ".tgz", Integrity: npmFxSRI(body), Size: int64(len(body))}
		if body == nil {
			p.Integrity, p.Size, p.OS, p.Optional = npmFxSRI([]byte("x")), 1, []string{"darwin"}, true
		} else {
			s.put(strings.TrimPrefix(p.Tarball, s.url()), body)
		}
		pkgs = append(pkgs, p)
	}
	n := &driverfacts.RegistryNPM{Package: "@t/agent", Bin: "agent", BinPath: "dist/cli.js", Args: []string{"--acp"}, Env: map[string]string{}, Node: ">=22.0.0", Packages: pkgs}
	b := driverfacts.RegistryBuild{Cmd: "./node_modules/@t/agent/dist/cli.js", Args: []string{"--acp"}, Program: "agent"}
	fx.entry = driverfacts.RegistryEntry{Name: "ACP Test", Version: regFxVersion, NPM: n, Linux: map[string]driverfacts.RegistryBuild{"linux-x86_64": b, "linux-aarch64": b}}
	facts := driverfacts.Facts{Key: regFxDriver, Name: "ACP Test", Program: "agent", Installer: driverfacts.InstallRegistry, Registry: regFxDriver}
	official, origin := registryRow, registryNPMOrigin
	registryNPMOrigin = s.url()
	registryRow = func(driver string) (driverfacts.Facts, driverfacts.RegistryEntry, bool) {
		if driver == regFxDriver {
			return facts, fx.entry, true
		}
		return official(driver)
	}
	t.Cleanup(func() { registryRow, registryNPMOrigin = official, origin })
	return fx
}

// npmFxInstall runs the provider's plan, fetch and placement into a fresh staging root.
func npmFxInstall(t *testing.T, fx *npmFx) (*PlanV2, string, error) {
	t.Helper()
	r := NewRegistryArchive(regFxDriver, fx.s.client())
	plan, _, err := r.ResolveV2(context.Background(), RequestV2{Driver: regFxDriver, Version: ChannelLatest, Platform: PlatformV2{OS: "linux", Arch: "amd64"}, DestRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if err := os.Mkdir(filepath.Join(dir, "staging"), 0o700); err != nil {
		t.Fatal(err)
	}
	var stream bytes.Buffer
	got, err := r.FetchV2(context.Background(), plan, &stream)
	if err != nil {
		return plan, dir, err
	}
	if got.Size != plan.Selection.FetchedObject.Size || int64(stream.Len()) != got.Size {
		t.Fatalf("fetched %d bytes (observed %d), the plan binds %d", stream.Len(), got.Size, plan.Selection.FetchedObject.Size)
	}
	if err := os.WriteFile(filepath.Join(dir, "fetched"), stream.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = r.PlaceV2(context.Background(), plan, root, "staging", "fetched")
	return plan, dir, err
}

func TestRegistryNPMInstallPlacesTheLockedTreeBehindItsLauncher(t *testing.T) {
	fx := npmFxUse(t)
	plan, dir, err := npmFxInstall(t, fx)
	if err != nil {
		t.Fatal(err)
	}
	sel := plan.Selection
	if sel.PackagePolicyID != PackagePolicyRegistryNPMV1 || sel.Verification.Kind != VerificationRegistryNPMSRI ||
		sel.FetchedObject.DigestState != DigestStateUnknown || sel.FetchedObject.SizeState != SizeStateExact ||
		sel.Source.Package.URL != fx.entry.NPM.Packages[0].Tarball || len(sel.Source.AllowedOrigins) != 1 || sel.Source.AllowedOrigins[0] != fx.s.url() {
		t.Fatalf("plan selection %+v", sel)
	}
	staging := filepath.Join(dir, "staging")
	for path, perm := range map[string]os.FileMode{
		"bin/agent": 0o755, "lib/agent/node_modules/@t/agent/dist/cli.js": 0o755, "lib/agent/node_modules/@t/agent/package.json": 0o644,
		"lib/agent/node_modules/dep/index.js": 0o755, "lib/agent/node_modules/dep/lib/a.json": 0o644,
	} {
		fi, err := os.Lstat(filepath.Join(staging, path))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != perm {
			t.Errorf("%s: %v %v, want a regular file %v", path, err, fi, perm)
		}
	}
	if _, err := os.Stat(filepath.Join(staging, "lib/agent/node_modules/@t/agent-x")); !os.IsNotExist(err) {
		t.Errorf("another platform's optional package was placed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staging, registryNPMStagedMember)); !os.IsNotExist(err) {
		t.Errorf("the staged tarball was left: %v", err)
	}
	launcher, _ := os.ReadFile(filepath.Join(staging, "bin", "agent"))
	if !strings.Contains(string(launcher), `exec node "$(dirname "$0")/../lib/agent/node_modules/@t/agent/dist/cli.js" "$@"`) ||
		!strings.Contains(string(launcher), "ge(22,0,0)") || !strings.Contains(string(launcher), "requires Node.js >=22.0.0") {
		t.Errorf("launcher:\n%s", launcher)
	}
}

// Bytes that are not the package's integrity are refused while they are fetched, and a
// stream that is not the snapshot's packages in its order is refused before placement.
func TestRegistryNPMInstallRefusesBytesThatAreNotTheIntegrity(t *testing.T) {
	fx := npmFxUse(t)
	dep := fx.entry.NPM.Packages[2]
	other := bytes.Clone(fx.tarball["node_modules/dep"])
	other[len(other)/2] ^= 0xff
	fx.s.put(strings.TrimPrefix(dep.Tarball, fx.s.url()), other)
	if _, _, err := npmFxInstall(t, fx); KindOf(err) != KindDigestMismatch {
		t.Fatalf("changed dependency: %v (kind %s)", err, KindOf(err))
	}

	fx = npmFxUse(t)
	plan, dir, err := npmFxInstall(t, fx)
	if err != nil {
		t.Fatal(err)
	}
	var swapped bytes.Buffer
	tw := tar.NewWriter(&swapped)
	for i, path := range []string{"node_modules/dep", "node_modules/@t/agent"} {
		body := fx.tarball[path]
		if err := tw.WriteHeader(&tar.Header{Name: "0000" + string(rune('0'+i)) + ".tgz", Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		tw.Write(body)
	}
	tw.Close()
	if err := os.WriteFile(filepath.Join(dir, "swapped"), swapped.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "staging")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(dir, "staging"), 0o700)
	root, _ := os.OpenRoot(dir)
	defer root.Close()
	// The same packages, so the same length: only the order differs.
	r := NewRegistryArchive(regFxDriver, fx.s.client())
	if _, err := r.PlaceV2(context.Background(), plan, root, "staging", "swapped"); err == nil {
		t.Fatal("a stream of the packages in another order was placed")
	}
}

// A package whose tarball holds a link, or members outside its one top directory, refuses
// the install, as an archive does.
func TestRegistryNPMInstallRefusesUnsafePackages(t *testing.T) {
	for name, members := range map[string][]regFxMember{
		"link":        {{name: "package/cli.js", body: "x", mode: 0o755}, {name: "package/l", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"two tops":    {{name: "package/cli.js", body: "x", mode: 0o755}, {name: "other/x", body: "x", mode: 0o644}},
		"parent path": {{name: "package/../../x", body: "x", mode: 0o644}},
	} {
		t.Run(name, func(t *testing.T) {
			fx := npmFxUse(t)
			body := regFxTarGz(t, members)
			dep := &fx.entry.NPM.Packages[2]
			dep.Integrity, dep.Size = npmFxSRI(body), int64(len(body))
			fx.s.put(strings.TrimPrefix(dep.Tarball, fx.s.url()), body)
			if _, _, err := npmFxInstall(t, fx); err == nil {
				t.Fatal("placed")
			}
		})
	}
}

func TestRegistryNPMNodeCheckIsTheDeclaredRange(t *testing.T) {
	alts, err := driverfacts.NodeRange("^20.19.0 || ^22.13.0 || >=24")
	if err != nil {
		t.Fatal(err)
	}
	if got := registryNPMNodeCheck(alts); !strings.Contains(got, "(ge(20,19,0)&&v[0]<21)||(ge(22,13,0)&&v[0]<23)||(ge(24,0,0))") {
		t.Errorf("check = %s", got)
	}
	if registryNPMNodeCheck(nil) != "" {
		t.Error("a package with no declared range gets a check")
	}
}

// An npm agent is probed through the host's node, not by starting it: the version is the one
// the installed package.json states, read from where the launcher's package lies, and a
// missing node is said plainly.
func TestRegistryNPMProbeReadsTheInstalledPackageVersion(t *testing.T) {
	fx := npmFxUse(t)
	dir := toolinstalltest.ExecCapableDir(t)
	release := filepath.Join(dir, "release")
	manifest := filepath.Join(release, "lib", "agent", "node_modules", "@t", "agent", "package.json")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"name":"@t/agent","version":"`+regFxVersion+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A stand-in node: it is given -e <script> <manifest> and prints the manifest's version.
	node := "#!/bin/sh\n[ \"$1\" = -e ] || exit 9\ncase \"$2\" in *ge\\(22,0,0\\)*) ;; *) exit 8;; esac\n" +
		"sed -n 's/.*\"version\":\"\\([^\"]*\\)\".*/\\1/p' \"$3\"\n"
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte(node), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := registryNPMNodeDirs
	t.Cleanup(func() { registryNPMNodeDirs = dirs })
	registryNPMNodeDirs = []string{filepath.Join(dir, "none"), bin}
	stubLandlock(t)
	r := NewRegistryArchive(regFxDriver, fx.s.client())
	r.probeBudget = 5 * time.Second
	exe := filepath.Join(release, "bin", "agent")
	scratch := filepath.Join(dir, "scratch")
	if _, err := r.Probe(context.Background(), exe, scratch, regFxVersion); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := r.Probe(context.Background(), exe, scratch, "9.9.9"); KindOf(err) != KindProbeMismatch {
		t.Fatalf("another release: %v", err)
	}
	registryNPMNodeDirs = []string{filepath.Join(dir, "none")}
	if _, err := r.Probe(context.Background(), exe, scratch, regFxVersion); KindOf(err) != KindProbeFailed || !strings.Contains(err.Error(), "requires Node.js") {
		t.Fatalf("no node: %v", err)
	}
}
