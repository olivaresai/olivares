// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// An agent the ACP Registry distributes as an npm package (its npx form) is installed from
// the locked tree this build's snapshot records (driverfacts RegistryNPM): every package
// npm would install on this platform, each from the tarball the npm registry states and
// refused unless its bytes match the recorded sha512 integrity and length. No install
// script runs, as with `npm install --ignore-scripts`; nothing is read from npm at install
// time. The packages are placed under lib/<program>/node_modules as npm places them, and
// bin/<program> is a fixed launcher that runs the package's program with the Node.js
// installed with it (nodejs.go), or, on a platform with none pinned, with the host's
// Node.js, refusing one outside the range the package declares (as Gemini CLI's launcher
// does).
//
// The fetched object is one plain tar stream of the verified tarballs, in the snapshot's
// order, named by their position: its length is exact (fixed headers), and its digest is
// not one number the registry states, because every member is bound by its own integrity,
// checked while it is fetched and again before it is placed.
const (
	PackagePolicyRegistryNPMV1 = "acp-registry-npm-v1"
	VerificationRegistryNPMSRI = "acp-registry-npm-sha512"

	registryNPMTarHeader        = int64(512)
	registryNPMTarTrailer       = int64(1024)
	registryNPMMemberNameFormat = "%05d.tgz"
	// registryNPMStagedMember holds one package's tarball while its integrity is checked,
	// beside the staged tree and removed before the tree is inventoried.
	registryNPMStagedMember = ".npm-package.tgz"
)

// registryNPMOrigin is the one origin npm tarballs are fetched from (tests serve a local one).
var registryNPMOrigin = "https://registry.npmjs.org"

// registryNPMPackages are the packages of an npm agent this platform installs, or false
// for a driver that is not one.
func registryNPMPackages(driver, vendor string) (*driverfacts.RegistryNPM, []driverfacts.RegistryNPMPackage, bool) {
	_, entry, ok := registryRow(driver)
	if !ok || entry.NPM == nil {
		return nil, nil, false
	}
	pkgs, err := entry.NPM.For(vendor)
	if err != nil {
		return nil, nil, false
	}
	return entry.NPM, pkgs, true
}

// registryNPMDriver reports whether driver is a registry agent of the npm form.
func registryNPMDriver(driver string) bool {
	_, entry, ok := registryRow(driver)
	return ok && entry.NPM != nil
}

// registryNPMStreamSize is the exact length of the fetched tar stream of pkgs.
func registryNPMStreamSize(pkgs []driverfacts.RegistryNPMPackage) int64 {
	n := registryNPMTarTrailer
	for _, p := range pkgs {
		n += registryNPMTarHeader + (p.Size+511)/512*512
	}
	return n
}

// registryNPMSum checks an npm integrity string (sha512-<base64>) against a digest.
func registryNPMSum(integrity string, sum []byte) bool {
	want, ok := strings.CutPrefix(integrity, "sha512-")
	return ok && want == base64.StdEncoding.EncodeToString(sum)
}

// registryNPMNodePrelude defines, for a node -e expression, v (the running Node.js version
// as numbers) and ge(a,b,c) (v is a.b.c or newer).
const registryNPMNodePrelude = "const v=process.versions.node.split('.').map(Number);" +
	"const ge=(a,b,c)=>v[0]!==a?v[0]>a:v[1]!==b?v[1]>b:v[2]>=c;"

// registryNPMNodeCondition is the package's declared range as one expression over v and ge;
// "" when it declares none.
func registryNPMNodeCondition(alts []driverfacts.NodeAlternative) string {
	var terms []string
	for _, a := range alts {
		term := fmt.Sprintf("ge(%d,%d,%d)", a.Min[0], a.Min[1], a.Min[2])
		if a.BelowMajor != 0 {
			term += fmt.Sprintf("&&v[0]<%d", a.BelowMajor)
		}
		terms = append(terms, "("+term+")")
	}
	return strings.Join(terms, "||")
}

// registryNPMNodeCheck is the launcher's test of the host's Node.js against the package's
// declared range, as one node -e expression that exits 1 outside it.
func registryNPMNodeCheck(alts []driverfacts.NodeAlternative) string {
	cond := registryNPMNodeCondition(alts)
	if cond == "" {
		return ""
	}
	return registryNPMNodePrelude + "process.exit(" + cond + "?0:1)"
}

// registryNPMLauncher is the one file this installer writes for an npm agent. node is the
// Node.js installed with it (nodeProgram): the launcher runs that one, which is inside every
// agent's declared range. With none (a platform with no pinned Node.js) it runs the host's,
// refusing one outside the package's declared range.
func registryNPMLauncher(program string, n *driverfacts.RegistryNPM, b driverfacts.RegistryBuild, node string) string {
	if node != "" && nodeInterpreter(node) {
		return registryNPMNodeLauncher(program, b, node)
	}
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\nPATH=/usr/local/bin:/usr/bin:/bin\nexport PATH\n")
	if node != "" {
		fmt.Fprintf(&sb, "NODE=%s\n", shellQuote(node))
		sb.WriteString("if [ ! -x \"$NODE\" ]; then\n")
		fmt.Fprintf(&sb, "  echo '%s runs on the Node.js installed with it, which is missing. Install it again.' >&2\n  exit 1\nfi\n", program)
		fmt.Fprintf(&sb, "exec \"$NODE\" \"$(dirname \"$0\")/../%s\" \"$@\"\n", registryLauncher(program, b))
		return sb.String()
	}
	alts, _ := driverfacts.NodeRange(n.Node)
	need := "Node.js"
	if n.Node != "" {
		need = "Node.js " + n.Node
	}
	sb.WriteString("if ! command -v node >/dev/null 2>&1; then\n")
	fmt.Fprintf(&sb, "  echo '%s requires %s. Install Node.js and try again.' >&2\n  exit 1\nfi\n", program, need)
	if check := registryNPMNodeCheck(alts); check != "" {
		fmt.Fprintf(&sb, "node -e \"%s\" || {\n", check)
		fmt.Fprintf(&sb, "  echo '%s requires %s. Install a Node.js in that range and try again.' >&2\n  exit 1\n}\n", program, need)
	}
	fmt.Fprintf(&sb, "exec node \"$(dirname \"$0\")/../%s\" \"$@\"\n", registryLauncher(program, b))
	return sb.String()
}

// registryNPMNodeLauncher is the launcher of an npm agent that runs on the Node.js installed
// with it: a script whose interpreter is that node, so no shell runs. Under SELinux a tool's
// program runs in olivares_tool_t, where the host's shell may not be an interpreter: with a
// /bin/sh launcher the sign-in of GitHub Copilot and Kimi Code ended with SIGSEGV (map on
// shell_exec_t refused, measured on AlmaLinux 10.2 enforcing, 2026-12-06), while the pinned
// node, placed under the tools root like the agent, may be one. The script runs the
// package's command as `node <command> <args>` does: argv[1] becomes the command and
// Module.runMain loads it as the main module (require.main, or import.meta.main for an ES
// module), with the exit code and signals of that one process.
func registryNPMNodeLauncher(program string, b driverfacts.RegistryBuild, node string) string {
	cmd, _ := json.Marshal(registryLauncher(program, b))
	return "#!" + node + "\n" +
		"'use strict';\n" +
		"// " + program + " on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', " + string(cmd) + ");\n" +
		"require('node:module').runMain();\n"
}

// nodeInterpreter reports whether node can be named on a script's first line: Linux reads
// "#!" and the interpreter's path within 255 bytes, up to the first blank. A tools root
// whose path cannot be keeps the shell launcher.
func nodeInterpreter(node string) bool {
	return len("#!"+node) < 256 && !strings.ContainsAny(node, " \t\n")
}

// shellQuote is s as one single-quoted POSIX shell word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fetchRegistryNPM writes the tar stream of the platform's packages to w, each member the
// tarball of one package, refused unless its length and sha512 are the snapshot's.
func (r *RegistryArchive) fetchRegistryNPM(ctx context.Context, plan *PlanV2, w io.Writer) (FetchedObjectObserved, error) {
	_, pkgs, ok := registryNPMPackages(r.driver, plan.Selection.VendorPlatform)
	if !ok {
		return FetchedObjectObserved{}, refuse(KindInvalidRequest, "%s has no npm packages for %s", r.driver, plan.Selection.VendorPlatform)
	}
	counted := &countingSHA256{w: w}
	tw := tar.NewWriter(counted)
	f := r.fetch.confine(plan.Selection.Source.Redirects, plan.Selection.Source.AllowedOrigins)
	for i, p := range pkgs {
		if err := ctx.Err(); err != nil {
			return FetchedObjectObserved{}, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: fmt.Sprintf(registryNPMMemberNameFormat, i), Mode: 0o600, Size: p.Size, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			return FetchedObjectObserved{}, err
		}
		sum := sha512.New()
		got, err := f.bounded(ctx, p.Tarball, p.Size, io.MultiWriter(tw, sum))
		if err != nil {
			return FetchedObjectObserved{}, err
		}
		if got.Size != p.Size {
			return FetchedObjectObserved{}, refuse(KindSizeMismatch, "%s delivered %d bytes; the snapshot binds %d", p.Tarball, got.Size, p.Size)
		}
		if !registryNPMSum(p.Integrity, sum.Sum(nil)) {
			return FetchedObjectObserved{}, refuse(KindDigestMismatch, "%s does not match the npm integrity of %s", p.Tarball, p.Path)
		}
	}
	if err := tw.Close(); err != nil {
		return FetchedObjectObserved{}, err
	}
	return counted.observed(), nil
}

// placeRegistryNPM reads the fetched stream, checks each member against its package's
// integrity before a byte of it is placed, and extracts each npm tarball (its "package/"
// directory) to lib/<program>/<path>.
func placeRegistryNPM(ctx context.Context, root *os.Root, prefix string, f *os.File, program string, n *driverfacts.RegistryNPM, pkgs []driverfacts.RegistryNPMPackage, b driverfacts.RegistryBuild, layout ExpectedLayout, node string) (*ObservedPayloadInventory, error) {
	lib := filepath.Join(prefix, filepath.FromSlash(registryLibDir(program)))
	p := &registryPlacer{ctx: ctx, root: root, lib: lib, limits: layout.Limits, command: b.CmdPath(), seen: map[string]bool{}, modes: map[string]os.FileMode{}}
	if err := ensureDirAll(root, lib, 0o755); err != nil {
		return nil, err
	}
	tr := tar.NewReader(archiveContextReader{ctx: ctx, reader: f})
	for i, pkg := range pkgs {
		hdr, err := tr.Next()
		if err != nil || hdr.Name != fmt.Sprintf(registryNPMMemberNameFormat, i) || hdr.Typeflag != tar.TypeReg || hdr.Size != pkg.Size {
			return nil, refuse(KindManifestInvalid, "the fetched packages of %s are not the snapshot's, in its order", program)
		}
		staged := filepath.Join(prefix, registryNPMStagedMember)
		member, err := root.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, refuse(KindDestinationNotWritable, "stage npm package: %v", err)
		}
		sum := sha512.New()
		_, copyErr := io.Copy(io.MultiWriter(member, sum), io.LimitReader(tr, pkg.Size))
		if copyErr == nil && !registryNPMSum(pkg.Integrity, sum.Sum(nil)) {
			copyErr = refuse(KindDigestMismatch, "%s does not match its npm integrity", pkg.Path)
		}
		if copyErr == nil {
			_, copyErr = member.Seek(0, io.SeekStart)
		}
		if copyErr == nil {
			copyErr = p.npmPackage(member, pkg.Path)
		}
		member.Close()
		if err := root.Remove(staged); copyErr == nil && err != nil {
			copyErr = refuse(KindDestinationNotWritable, "remove staged npm package: %v", err)
		}
		if copyErr != nil {
			return nil, copyErr
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		return nil, refuse(KindManifestInvalid, "the fetched packages of %s hold more than the snapshot's", program)
	}
	if !p.seen[b.CmdPath()] {
		return nil, refuse(KindManifestInvalid, "the packages have no %s, the package's program", b.CmdPath())
	}
	wrapper := filepath.Join(prefix, "bin", program)
	if err := ensureDirAll(root, filepath.Dir(wrapper), 0o755); err != nil {
		return nil, err
	}
	if err := writeFileExcl(root, wrapper, []byte(registryNPMLauncher(program, n, b, node)), 0o755); err != nil {
		return nil, err
	}
	p.modes[wrapper] = 0o755
	for relative, mode := range p.modes {
		if err := root.Chmod(relative, mode); err != nil {
			return nil, err
		}
	}
	inv, err := inventoryReleaseArchive(ctx, root, prefix, layout.Variant, layout.Limits)
	if err != nil {
		return nil, err
	}
	return requireArchiveMembers(inv, layout)
}

// npmPackage extracts one npm tarball: its members live under one top directory (npm
// writes "package/"; a few publishers use another name), which becomes dest. A link or
// special file refuses the whole install, as for an archive.
func (p *registryPlacer) npmPackage(tgz io.Reader, dest string) error {
	gz, err := gzip.NewReader(tgz)
	if err != nil {
		return refuse(KindManifestInvalid, "%s is not a gzip tarball: %v", dest, err)
	}
	defer gz.Close()
	decoded := &io.LimitedReader{R: gz, N: p.limits.MaxExpandedBytes + 1}
	tr := tar.NewReader(archiveContextReader{ctx: p.ctx, reader: decoded})
	top := ""
	for {
		hdr, err := tr.Next()
		if decoded.N == 0 {
			return refuse(KindResponseTooLarge, "decoded package exceeds policy")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return refuse(KindManifestInvalid, "read %s: %v", dest, err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := releaseArchivePath(hdr.Name)
		if err != nil || name == "" {
			return refuse(KindManifestInvalid, "unsafe member %q in %s", hdr.Name, dest)
		}
		first, rest, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		}
		if first != top {
			return refuse(KindManifestInvalid, "%s has members outside its one top directory", dest)
		}
		if rest == "" {
			continue
		}
		target := path.Join(dest, rest)
		if hdr.Typeflag == tar.TypeDir && p.seen[target] {
			continue // a directory an earlier member's path already made
		}
		if err := p.parents(target); err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = p.dir(target)
		case tar.TypeReg: // tar.Reader.Next reports a legacy TypeRegA member as TypeReg (TypeDir with a trailing slash)
			err = p.file(target, hdr.Size, hdr.Mode&0o111 != 0, tr)
		default:
			return refuse(KindManifestInvalid, "member %q of %s is a link or special file", name, dest)
		}
		if err != nil {
			return err
		}
	}
}

// parents makes the directories above name that the package's tarball does not list (npm
// tarballs usually list files only).
func (p *registryPlacer) parents(name string) error {
	var missing []string
	for dir := path.Dir(name); dir != "." && dir != "/" && !p.seen[dir]; dir = path.Dir(dir) {
		missing = append(missing, dir)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := p.dir(missing[i]); err != nil {
			return err
		}
	}
	return nil
}

// countingSHA256 passes writes through and observes their length and SHA-256: what the
// engine records of the fetched stream.
type countingSHA256 struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (c *countingSHA256) Write(b []byte) (int, error) {
	if c.h == nil {
		c.h = sha256.New()
	}
	n, err := c.w.Write(b)
	c.h.Write(b[:n])
	c.n += int64(n)
	return n, err
}

func (c *countingSHA256) observed() FetchedObjectObserved {
	if c.h == nil {
		c.h = sha256.New()
	}
	return FetchedObjectObserved{SHA256: hex.EncodeToString(c.h.Sum(nil)), Size: c.n}
}

// registryNPMNodeDirs are where the launcher finds node, in its order.
var registryNPMNodeDirs = []string{"/usr/local/bin", "/usr/bin", "/bin"}

// probeNPM checks an installed npm agent without starting it (an ACP agent may not answer
// --version: GLM Agent 1.17.1 prints nothing): the host's node, the one the launcher runs,
// confined, tests itself against the package's declared range and prints the version of the
// installed package as its own package.json states it.
func (r *RegistryArchive) probeNPM(ctx context.Context, exe, scratch, want string) (ProbeReport, error) {
	n := r.entry.NPM
	if n == nil {
		return ProbeReport{}, refuse(KindProbeFailed, "%s is not an npm agent of this build", r.driver)
	}
	// The Node.js installed with the agent, when this host has one pinned: exe is
	// <tools root>/<driver>/<release or staging>/bin/<program>.
	node := nodeProgram(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(exe)))), hostPlatformV2())
	for _, dir := range registryNPMNodeDirs {
		if node != "" {
			break
		}
		if fi, err := os.Stat(filepath.Join(dir, "node")); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			node = filepath.Join(dir, "node")
			break
		}
	}
	if node == "" {
		return ProbeReport{}, refuse(KindProbeFailed, "%s requires Node.js on this host (%s); install Node.js and try again", r.driver, strings.Join(registryNPMNodeDirs, ", "))
	}
	manifest := filepath.Join(filepath.Dir(filepath.Dir(exe)), filepath.FromSlash(registryLibDir(r.program)), filepath.FromSlash(driverfacts.NPMPackagePath(n.Package)), "package.json")
	alts, _ := driverfacts.NodeRange(n.Node)
	script := "const fs=require('fs');"
	if cond := registryNPMNodeCondition(alts); cond != "" {
		script += registryNPMNodePrelude + "if(!(" + cond + ")){console.error('Node.js '+process.versions.node+' is outside the range the package declares');process.exit(1)}"
	}
	script += "console.log(JSON.parse(fs.readFileSync(process.argv[1],'utf8')).version)"
	home := filepath.Join(scratch, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return ProbeReport{}, refuse(KindProbeFailed, "prepare probe home: %v", err)
	}
	// node is the probe's program, so the shared policy grants node's folder only: the agent's
	// lib/<program> tree, where its package.json is, is named as the one other readable path.
	lib := filepath.Join(filepath.Dir(filepath.Dir(exe)), filepath.FromSlash(registryLibDir(r.program)))
	report, err := runProbe(ctx, probeSpec{Exe: node, Args: []string{"-e", script, manifest}, Dir: home, Write: []string{scratch}, Read: []string{lib}, Budget: r.probeBudget, Grace: 3 * time.Second,
		Env: []string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "TERM=dumb", "LANG=C.UTF-8"}})
	if err != nil {
		return report, err
	}
	if got := firstVersionToken(report.Output); got == "" || (want != "" && got != want) {
		return report, refuse(KindProbeMismatch, "%s package.json does not state the selected %s release", manifest, r.driver)
	}
	return report, nil
}
