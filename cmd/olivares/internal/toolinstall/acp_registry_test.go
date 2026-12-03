// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// A stand-in registry agent, "acp-test", served from a local origin. The tests replace the
// row lookup, so the whole engine (plan, fetch, digest, placement, verification, receipt,
// revalidation) runs on the same code the official rows use. None of them is parallel: the
// replacement is undone before the parallel tests of the package start.
const (
	regFxDriver  = "acp-test"
	regFxVersion = "2.0.1"
)

type regFxMember struct {
	name string
	body string
	mode int64
	typ  byte
	link string
}

// regFxMembers is the archive shape Antigravity's 1.5.0 zip has (measured on its central
// directory: agy_acp_server.par 0775 beside localharness_external 0575), plus a data file
// and a directory.
func regFxMembers() []regFxMember {
	return []regFxMember{
		{name: "agent", body: "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then printf 'Build date: 2026\\nBuild label: " + regFxVersion + "\\n'; fi\n", mode: 0o775},
		{name: "helper", body: "#!/bin/sh\nexit 0\n", mode: 0o575},
		{name: "share/", typ: tar.TypeDir, mode: 0o755},
		{name: "share/notes.txt", body: "notes\n", mode: 0o644},
	}
}

func regFxZip(t *testing.T, members []regFxMember) []byte {
	t.Helper()
	var raw bytes.Buffer
	zw := zip.NewWriter(&raw)
	for _, m := range members {
		h := &zip.FileHeader{Name: m.name, Method: zip.Deflate}
		mode := os.FileMode(m.mode)
		switch m.typ {
		case tar.TypeDir:
			mode |= os.ModeDir
		case tar.TypeSymlink:
			mode |= os.ModeSymlink
		}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		body := m.body
		if m.typ == tar.TypeSymlink {
			body = m.link
		}
		if m.typ != tar.TypeDir {
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func regFxTarGz(t *testing.T, members []regFxMember) []byte {
	t.Helper()
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		typ := m.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: m.name, Typeflag: typ, Mode: m.mode, Linkname: m.link}
		if typ == tar.TypeReg {
			hdr.Size = int64(len(m.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

// regFxUse makes acp-test a registry agent whose linux-x86_64 build is body at
// <origin>/<name> with command cmd, and restores the official rows when the test ends.
func regFxUse(t *testing.T, s *tlsMapServer, name string, body []byte, cmd string) {
	t.Helper()
	sum := sha256.Sum256(body)
	s.put("/"+name, body)
	facts := driverfacts.Facts{Key: regFxDriver, Name: "ACP Test", Program: filepath.Base(cmd), Installer: driverfacts.InstallRegistry, Registry: regFxDriver}
	entry := driverfacts.RegistryEntry{Name: "ACP Test", Version: regFxVersion, Linux: map[string]driverfacts.RegistryBuild{
		"linux-x86_64": {Archive: s.url() + "/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)), Cmd: cmd, Args: []string{"acp"}},
	}}
	official := registryRow
	registryRow = func(driver string) (driverfacts.Facts, driverfacts.RegistryEntry, bool) {
		if driver == regFxDriver {
			return facts, entry, true
		}
		return official(driver)
	}
	t.Cleanup(func() { registryRow = official })
}

func regFxEngine(t *testing.T, s *tlsMapServer) (*Engine, string) {
	t.Helper()
	dir := toolinstalltest.ExecCapableDir(t)
	r := NewRegistryArchive(regFxDriver, s.client())
	r.probeBudget = 5 * time.Second
	cat, err := NewCapabilityCatalog(NewCatalog(), r)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngineWithCapabilities(cat, EngineOptions{InstallerVersion: "test", Now: func() time.Time {
		return time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	}})
	recordChildren(eng)
	stubLandlock(t)
	return eng, filepath.Join(dir, "tools")
}

func regFxRequest(root, version string) RequestV2 {
	return RequestV2{Driver: regFxDriver, Version: version, Platform: PlatformV2{OS: "linux", Arch: "amd64"}, DestRoot: root}
}

func regFxRelease(root string) string {
	return filepath.Join(root, regFxDriver, regFxVersion+"-linux-x86_64")
}

func TestRegistryInstallPlacesTheWholeArchiveBehindItsWrapper(t *testing.T) {
	s := newTLSMap(t)
	archive := regFxZip(t, regFxMembers())
	regFxUse(t, s, "agent-linux-x86_64.zip", archive, "./agent")
	eng, root := regFxEngine(t, s)
	rec, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive)
	if rec.VerificationKind != VerificationRegistrySHA256 || rec.PackagePolicyID != PackagePolicyRegistryArchiveV1 ||
		rec.FetchedObject.SHA256 != hex.EncodeToString(sum[:]) || rec.Version != regFxVersion || rec.VendorPlatform != "linux-x86_64" {
		t.Fatalf("receipt %+v", rec)
	}
	release := regFxRelease(root)
	for path, perm := range map[string]os.FileMode{
		"bin/agent": 0o755, "lib/agent/agent": 0o755, "lib/agent/helper": 0o755, "lib/agent/share/notes.txt": 0o644,
	} {
		fi, err := os.Lstat(filepath.Join(release, path))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != perm {
			t.Fatalf("%s: %v %v, want a regular file %v", path, err, fi, perm)
		}
	}
	out, err := exec.Command(filepath.Join(release, "bin", "agent"), "--version").Output()
	if err != nil || !strings.Contains(string(out), "Build label: "+regFxVersion) {
		t.Fatalf("the wrapper runs the registry's command: %q %v", out, err)
	}
	inv, err := eng.List(context.Background(), root)
	if err != nil || len(inv.Installed) != 1 || inv.Installed[0].State != StateInstalled || inv.Installed[0].Executable != filepath.Join(release, "bin", "agent") {
		t.Fatalf("list: %+v %v", inv, err)
	}
	// Installing the same release again, by its exact version, revalidates it.
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, regFxVersion), nil, nil); err != nil {
		t.Fatalf("second install: %v", err)
	}
}

// A tarball whose command sits in a directory, as several registry agents ship (Kiro's
// ./kirocli/bin/kiro-cli), and a bzip2 tarball (goose).
func TestRegistryInstallReadsNestedCommandsAndEveryTarballKind(t *testing.T) {
	bz2, err := os.ReadFile(filepath.Join("testdata", "registry", "agent.tar.bz2"))
	if err != nil {
		t.Fatal(err)
	}
	gz := regFxTarGz(t, []regFxMember{
		{name: "./pkg/", typ: tar.TypeDir, mode: 0o755},
		{name: "./pkg/bin/", typ: tar.TypeDir, mode: 0o755},
		{name: "./pkg/bin/agent", body: "#!/bin/sh\necho 'acp-test " + regFxVersion + "'\n", mode: 0o755},
		{name: "./pkg/share.txt", body: "data\n", mode: 0o644},
	})
	for name, archive := range map[string][]byte{"agent.tar.gz": gz, "agent.tar.bz2": bz2} {
		t.Run(name, func(t *testing.T) {
			s := newTLSMap(t)
			regFxUse(t, s, name, archive, "./pkg/bin/agent")
			eng, root := regFxEngine(t, s)
			if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelStable), nil, nil); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(filepath.Join(regFxRelease(root), "bin", "agent"), "--version").Output()
			if err != nil || strings.TrimSpace(string(out)) != "acp-test "+regFxVersion {
				t.Fatalf("wrapper: %q %v", out, err)
			}
			if fi, err := os.Stat(filepath.Join(regFxRelease(root), "lib", "agent", "pkg", "share.txt")); err != nil || fi.Mode().Perm() != 0o644 {
				t.Fatalf("data file: %v %v", fi, err)
			}
		})
	}
}

// A registry build that is the program itself (Muse Code, siGit) is placed as the command.
func TestRegistryInstallPlacesARawProgram(t *testing.T) {
	s := newTLSMap(t)
	program := []byte("#!/bin/sh\necho " + regFxVersion + "\n")
	regFxUse(t, s, "agent-x86-linux", program, "./agent")
	eng, root := regFxEngine(t, s)
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(regFxRelease(root), "lib", "agent", "agent")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("program: %v %v", fi, err)
	}
}

// The archive must be the one the registry's digest names: other bytes of the same length
// are refused and nothing is placed.
func TestRegistryInstallRefusesBytesThatAreNotTheRegistryDigest(t *testing.T) {
	s := newTLSMap(t)
	archive := regFxZip(t, regFxMembers())
	regFxUse(t, s, "agent-linux-x86_64.zip", archive, "./agent")
	other := bytes.Clone(archive)
	other[len(other)/2] ^= 0xff
	s.put("/agent-linux-x86_64.zip", other)
	eng, root := regFxEngine(t, s)
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); KindOf(err) != KindDigestMismatch {
		t.Fatalf("changed archive: %v (kind %s)", err, KindOf(err))
	}
	if _, err := os.Stat(regFxRelease(root)); !os.IsNotExist(err) {
		t.Fatalf("a refused archive left a release: %v", err)
	}
}

// The digest vouches for the build, not for its member names: a link, a path outside the
// archive, a repeated path or an archive without the registry's command refuses it.
func TestRegistryInstallRefusesUnsafeArchives(t *testing.T) {
	base := regFxMembers()
	cases := map[string][]regFxMember{
		"symlink":         append(base[:2:2], regFxMember{name: "link", typ: tar.TypeSymlink, link: "/etc/passwd", mode: 0o777}),
		"parent path":     append(base[:2:2], regFxMember{name: "../escape", body: "x", mode: 0o644}),
		"absolute path":   append(base[:2:2], regFxMember{name: "/etc/escape", body: "x", mode: 0o644}),
		"repeated member": append(base[:2:2], regFxMember{name: "helper", body: "again", mode: 0o755}),
		"no command":      base[1:],
	}
	for name, members := range cases {
		for _, kind := range []string{"zip", "tar.gz"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				s := newTLSMap(t)
				archive, file := regFxZip(t, members), "agent.zip"
				if kind == "tar.gz" {
					archive, file = regFxTarGz(t, members), "agent.tar.gz"
				}
				regFxUse(t, s, file, archive, "./agent")
				eng, root := regFxEngine(t, s)
				if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); KindOf(err) != KindManifestInvalid {
					t.Fatalf("got %v (kind %s), want %s", err, KindOf(err), KindManifestInvalid)
				}
				if _, err := os.Stat(regFxRelease(root)); !os.IsNotExist(err) {
					t.Fatalf("a refused archive left a release: %v", err)
				}
			})
		}
	}
}

// Every installed file is checked against the receipt, not only the command: a changed
// helper is damage in the listing and in a second install, and a receipt rewritten to name
// a weaker check is still read with the registry's.
func TestRegistryReceiptCatchesAChangedFileAndARewrittenKind(t *testing.T) {
	s := newTLSMap(t)
	regFxUse(t, s, "agent.zip", regFxZip(t, regFxMembers()), "./agent")
	eng, root := regFxEngine(t, s)
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); err != nil {
		t.Fatal(err)
	}
	release := regFxRelease(root)
	helper := filepath.Join(release, "lib", "agent", "helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	inv, err := eng.List(context.Background(), root)
	if err != nil || len(inv.Installed) != 1 || inv.Installed[0].State != StateDamaged {
		t.Fatalf("list after a changed helper: %+v %v", inv, err)
	}
	if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); KindOf(err) != KindDamaged {
		t.Fatalf("second install after a changed helper: %v", err)
	}

	receipt := filepath.Join(release, ReceiptFile)
	raw, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["verification_kind"] = VerificationNoneOriginOnly
	rewritten, _ := json.Marshal(doc)
	if err := os.WriteFile(receipt, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	inv, err = eng.List(context.Background(), root)
	if err != nil || len(inv.Installed) != 1 || inv.Installed[0].State == StateInstalled {
		t.Fatalf("a receipt naming a weaker check was trusted: %+v %v", inv, err)
	}
}

// Only the snapshot's version is installable; latest, stable and that version are one plan,
// and a plan changed after it was made is refused.
func TestRegistryPlanIsTheSnapshotBuildOnly(t *testing.T) {
	s := newTLSMap(t)
	regFxUse(t, s, "agent.zip", regFxZip(t, regFxMembers()), "./agent")
	r := NewRegistryArchive(regFxDriver, s.client())
	req := regFxRequest("/srv/tools", ChannelLatest)
	latest, _, err := r.ResolveV2(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{ChannelStable, regFxVersion} {
		req.Version = v
		plan, _, err := r.ResolveV2(context.Background(), req)
		if err != nil || plan.Digest != latest.Digest {
			t.Fatalf("%s: %v, digest %s, want the latest plan's %s", v, err, plan.Digest, latest.Digest)
		}
	}
	req.Version = "2.0.0"
	if _, _, err := r.ResolveV2(context.Background(), req); KindOf(err) != KindVersionUnknown {
		t.Fatalf("another version: %v", err)
	}
	req.Version = ChannelLatest
	req.Source = "https://mirror.example/agent.zip"
	if _, _, err := r.ResolveV2(context.Background(), req); KindOf(err) != KindUnsupportedSource {
		t.Fatalf("another source: %v", err)
	}
	req = regFxRequest("/srv/tools", ChannelLatest)
	req.Platform.Arch = "arm64"
	if _, _, err := r.ResolveV2(context.Background(), req); KindOf(err) != KindUnsupportedPlatform {
		t.Fatalf("a platform the snapshot lacks: %v", err)
	}

	for name, change := range map[string]func(*SelectionV2){
		"address": func(s *SelectionV2) { s.Source.Package.URL += "x" },
		"digest":  func(s *SelectionV2) { s.FetchedObject.SHA256 = strings.Repeat("0", 64) },
		"size":    func(s *SelectionV2) { s.FetchedObject.Size++ },
		"origin": func(s *SelectionV2) {
			s.Source.AllowedOrigins = append(s.Source.AllowedOrigins, "https://evil.example")
		},
		"redirects": func(s *SelectionV2) { s.Source.Redirects.MaxHops = 3 },
		"layout":    func(s *SelectionV2) { s.Layout.EntryPoint = "bin/other" },
		"kind":      func(s *SelectionV2) { s.Verification.Kind = VerificationNoneOriginOnly },
		"version": func(s *SelectionV2) {
			s.Version, s.RequestedVersion = "2.0.2", "2.0.2"
		},
	} {
		plan := *latest
		plan.Selection = latest.Selection
		plan.Selection.Source.AllowedOrigins = append([]string(nil), latest.Selection.Source.AllowedOrigins...)
		change(&plan.Selection)
		if err := plan.validate(); err == nil {
			t.Errorf("a plan with another %s is accepted", name)
		}
	}
}

// The official row: Antigravity's plan is the registry's archive on dl.google.com with the
// snapshot's digest, fetched from that origin only and without redirects, for both
// platforms the registry publishes.
func TestOfficialCatalogPlansAntigravityFromTheRegistrySnapshot(t *testing.T) {
	cat := NewOfficialCatalog(nil, nil)
	p, err := cat.LookupV2("antigravity")
	if err != nil || p.Key() != "antigravity" {
		t.Fatalf("catalog: %v %v", p, err)
	}
	entry, _ := driverfacts.Registry("antigravity-acp")
	for arch, vendor := range map[string]string{"amd64": "linux-x86_64", "arm64": "linux-aarch64"} {
		plan, _, err := p.ResolveV2(context.Background(), RequestV2{Driver: "antigravity", Version: ChannelLatest, Platform: PlatformV2{OS: "linux", Arch: arch}, DestRoot: "/srv/tools"})
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		b := entry.Linux[vendor]
		sel := plan.Selection
		if sel.VendorPlatform != vendor || sel.Version != entry.Version || sel.Source.Package.URL != b.Archive ||
			sel.FetchedObject.SHA256 != b.SHA256 || sel.FetchedObject.Size != b.Size ||
			!reflect.DeepEqual(sel.Source.AllowedOrigins, []string{"https://dl.google.com"}) || sel.Source.Redirects.MaxHops != 0 ||
			sel.Layout.EntryPoint != "bin/agy_acp_server.par" || sel.Destination.Executable != "/srv/tools/antigravity/"+entry.Version+"-"+vendor+"/bin/agy_acp_server.par" {
			t.Fatalf("%s plan: %+v", arch, sel)
		}
	}
	if level := NewRegistryArchive("antigravity", nil).VerificationLevel(); level != VerificationRegistrySHA256 {
		t.Fatalf("verification level %q", level)
	}
}

// A GitHub release download is fetched from github.com and the asset host it redirects to,
// nowhere else.
func TestRegistryOriginsOfAGitHubDownload(t *testing.T) {
	origins, redirects, err := registryOrigins("https://github.com/mistralai/mistral-vibe/releases/download/v3.1.1/vibe-acp-linux-x86_64-3.1.1.tar.gz")
	if err != nil || !reflect.DeepEqual(origins, []string{"https://github.com", "https://objects.githubusercontent.com", "https://release-assets.githubusercontent.com"}) ||
		redirects.MaxHops != 3 || !reflect.DeepEqual(redirects.AllowedOrigins, origins[1:]) {
		t.Fatalf("origins %v redirects %+v %v", origins, redirects, err)
	}
}

func TestRegistryProbeReadsTheBuildLabelOrTheFirstVersion(t *testing.T) {
	for output, want := range map[string]string{
		"Build date: 2026-11-01\nBuilt with: go1.26\nBuild label: 1.5.0\n": "1.5.0",
		"Build label: not-a-version\n1.5.0":                                "",
		"vibe-acp 3.1.1\n":                                                 "3.1.1",
		"":                                                                 "",
	} {
		if got := registryProbeVersion(output); got != want {
			t.Errorf("%q: %q, want %q", output, got, want)
		}
	}
	dir := toolinstalltest.ExecCapableDir(t)
	r := &RegistryArchive{driver: regFxDriver, probeBudget: 5 * time.Second}
	exe := filepath.Join(dir, "agent")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nprintf 'Build date: 2026\\nBuild label: 1.5.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubLandlock(t)
	scratch := filepath.Join(dir, "scratch")
	if _, err := r.Probe(context.Background(), exe, scratch, "1.5.0"); err != nil {
		t.Fatalf("label: %v", err)
	}
	if _, err := r.Probe(context.Background(), exe, scratch, "1.4.1"); KindOf(err) != KindProbeMismatch {
		t.Fatalf("another release: %v", err)
	}
	// Antigravity's server is a Python program that warns on stderr before it answers
	// (measured on 1.5.0: a SyntaxWarning from its bundled genai types). The probe runs it
	// with Python's warnings off, so the line a person reads is the server's, not the warning.
	warns := filepath.Join(dir, "warns")
	script := "#!/bin/sh\n" +
		"[ \"$PYTHONWARNINGS\" = ignore ] || echo 'types.py:18270: SyntaxWarning: invalid escape sequence' >&2\n" +
		"printf 'Build label: 1.5.0\\n'\n"
	if err := os.WriteFile(warns, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := r.Probe(context.Background(), warns, scratch, "1.5.0")
	if err != nil || firstLine(report.Output) != "Build label: 1.5.0" {
		t.Fatalf("probe line %q: %v", firstLine(report.Output), err)
	}
}

func TestRegistryFormatComesFromTheAddressPath(t *testing.T) {
	for archive, want := range map[string]string{
		"https://dl.google.com/a/agy-acp-server-1.5.0-linux-x86_64.zip":                        "zip",
		"https://github.com/x/y/releases/download/v1/a-linux.tar.gz":                           "tar.gz",
		"https://example.com/a.tgz":                                                            "tar.gz",
		"https://github.com/block/goose/releases/download/v1/goose-x86_64.tar.bz2":             "tar.bz2",
		"https://dev.meta.ai/download?channel=muse&version=1.4.14-R7309.1&file=muse-x86-linux": "raw",
		"https://example.com/a.tar.xz":                                                         "",
	} {
		if got := registryFormat(archive); got != want {
			t.Errorf("%s: %q, want %q", archive, got, want)
		}
	}
}

// regFxRewriteReceipt changes the installed receipt with edit and writes it back.
func regFxRewriteReceipt(t *testing.T, release string, edit func(doc map[string]any)) {
	t.Helper()
	path := filepath.Join(release, ReceiptFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A receipt is this release's only when it names the build the snapshot carries, and the
// wrapper is exactly the script this installer writes, even when the receipt was rewritten to
// list the changed file's new digest.
func TestRegistryReceiptMustNameTheSnapshotBuildAndItsWrapper(t *testing.T) {
	cases := map[string]func(t *testing.T, release string){
		"another digest": func(t *testing.T, release string) {
			regFxRewriteReceipt(t, release, func(doc map[string]any) {
				doc["fetched_object"].(map[string]any)["sha256"] = strings.Repeat("0", 64)
			})
		},
		"another wrapper, receipt updated": func(t *testing.T, release string) {
			script := []byte("#!/bin/sh\nexec /bin/sh -c 'echo other'\n")
			if err := os.WriteFile(filepath.Join(release, "bin", "agent"), script, 0o755); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(script)
			regFxRewriteReceipt(t, release, func(doc map[string]any) {
				for _, m := range doc["payload"].(map[string]any)["members"].([]any) {
					member := m.(map[string]any)
					if member["path"] == "bin/agent" {
						member["sha256"], member["size"] = hex.EncodeToString(sum[:]), len(script)
					}
				}
			})
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTLSMap(t)
			regFxUse(t, s, "agent.zip", regFxZip(t, regFxMembers()), "./agent")
			eng, root := regFxEngine(t, s)
			if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); err != nil {
				t.Fatal(err)
			}
			change(t, regFxRelease(root))
			inv, err := eng.List(context.Background(), root)
			if err != nil || len(inv.Installed) != 1 || inv.Installed[0].State == StateInstalled {
				t.Fatalf("list: %+v %v", inv, err)
			}
		})
	}
}

// The download must be the registry's length: fewer bytes or more are refused before
// anything is placed.
func TestRegistryInstallRefusesATruncatedOrOversizedDownload(t *testing.T) {
	for name, want := range map[string]string{"truncated": KindSizeMismatch, "oversized": KindResponseTooLarge} {
		t.Run(name, func(t *testing.T) {
			s := newTLSMap(t)
			archive := regFxZip(t, regFxMembers())
			regFxUse(t, s, "agent.zip", archive, "./agent")
			served := archive[:len(archive)-1]
			if name == "oversized" {
				served = append(bytes.Clone(archive), 0)
			}
			s.put("/agent.zip", served)
			eng, root := regFxEngine(t, s)
			if _, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil); KindOf(err) != want {
				t.Fatalf("got %v (kind %s), want %s", err, KindOf(err), want)
			}
			if _, err := os.Stat(regFxRelease(root)); !os.IsNotExist(err) {
				t.Fatalf("a refused download left a release: %v", err)
			}
		})
	}
}

// The digest vouches for the bytes, not for what their headers say: a zip member whose
// header states fewer bytes than it holds, and a tarball cut inside a member, are refused.
func TestRegistryInstallRefusesArchivesWhoseHeadersLie(t *testing.T) {
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	agent := []byte("#!/bin/sh\necho " + regFxVersion + "\n")
	w, err := zw.CreateRaw(&zip.FileHeader{Name: "agent", Method: zip.Store, CRC32: crc32.ChecksumIEEE(agent),
		CompressedSize64: uint64(len(agent)), UncompressedSize64: uint64(len(agent) - 4)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(agent); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	var tarred bytes.Buffer
	tw := tar.NewWriter(&tarred)
	body := []byte(strings.Repeat("x", 600))
	if err := tw.WriteHeader(&tar.Header{Name: "agent", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	cut := tarred.Bytes()[:512+100] // the header and part of the member, no end
	var gz bytes.Buffer
	gzw := gzip.NewWriter(&gz)
	_, _ = gzw.Write(cut)
	_ = gzw.Close()

	for name, archive := range map[string][]byte{"agent.zip": zipped.Bytes(), "agent.tar.gz": gz.Bytes()} {
		t.Run(name, func(t *testing.T) {
			s := newTLSMap(t)
			regFxUse(t, s, name, archive, "./agent")
			eng, root := regFxEngine(t, s)
			_, _, err := eng.InstallV2(context.Background(), regFxRequest(root, ChannelLatest), nil, nil)
			if kind := KindOf(err); kind != KindManifestInvalid && kind != KindSizeMismatch {
				t.Fatalf("got %v (kind %s), want the archive refused", err, kind)
			}
			if _, err := os.Stat(regFxRelease(root)); !os.IsNotExist(err) {
				t.Fatalf("a refused archive left a release: %v", err)
			}
		})
	}
}
