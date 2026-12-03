// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// acp_registry.json is what the official ACP Registry
// (https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json) states for each
// agent a row names in Registry, trimmed to the Linux builds this server installs. It is
// written by scripts/acp-registry-snapshot.sh, never by hand, and is the only source of an
// agent's archive, digest and launch command: nothing reads the registry at run time.
//
//go:embed acp_registry.json
var registrySnapshot []byte

// RegistryBuild is one platform's build of an agent: the archive, its SHA-256 and the
// length its origin announced when the snapshot was taken, and the command the archive
// starts with its arguments and environment, as the registry states them.
//
// For an agent the registry distributes as an npm package, the build is derived from its
// RegistryNPM (Registry fills it): no archive, the command is the package's program
// under node_modules, and Program is the program's own name.
type RegistryBuild struct {
	Archive string            `json:"archive"`
	SHA256  string            `json:"sha256"`
	Size    int64             `json:"size"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Program string            `json:"-"`
}

// CmdPath is the command's path inside the archive, without the registry's "./".
func (b RegistryBuild) CmdPath() string { return strings.TrimPrefix(b.Cmd, "./") }

// RegistryNPM is an agent the registry distributes as an npm package (its npx form): the
// package at the registry's exact version, the program its package.json names (Bin, the
// file BinPath inside the package), the registry's arguments and environment, the Node.js
// versions the package declares (engines.node, "" when it declares none), and every
// package of its locked dependency tree as npm resolves it, each with the tarball and the
// integrity (sha512) the npm registry states. An install fetches exactly these tarballs,
// refuses one whose bytes do not match, and runs no install script.
type RegistryNPM struct {
	Package  string               `json:"package"`
	Bin      string               `json:"bin"`
	BinPath  string               `json:"bin_path"`
	Args     []string             `json:"args"`
	Env      map[string]string    `json:"env"`
	Node     string               `json:"node"`
	Packages []RegistryNPMPackage `json:"packages"`
}

// RegistryNPMPackage is one locked package: where npm places it (node_modules/...), its
// tarball, integrity and length, and the platforms it is for (npm's os, cpu and libc
// fields; empty means any). An optional package for another platform is not installed.
type RegistryNPMPackage struct {
	Path      string   `json:"path"`
	Tarball   string   `json:"tarball"`
	Integrity string   `json:"integrity"`
	Size      int64    `json:"size"`
	OS        []string `json:"os,omitempty"`
	CPU       []string `json:"cpu,omitempty"`
	Libc      []string `json:"libc,omitempty"`
	Optional  bool     `json:"optional,omitempty"`
}

// npmArch is npm's cpu word for a registry platform.
var npmArch = map[string]string{"linux-x86_64": "x64", "linux-aarch64": "arm64"}

// npmMatches applies one of npm's platform lists: empty is any; a "!word" excludes word;
// otherwise the value must be listed.
func npmMatches(list []string, value string) bool {
	if len(list) == 0 {
		return true
	}
	allowed, positive := false, false
	for _, w := range list {
		if neg, ok := strings.CutPrefix(w, "!"); ok {
			if neg == value {
				return false
			}
			continue
		}
		positive = true
		allowed = allowed || w == value
	}
	return allowed || !positive
}

// For returns the packages a glibc Linux host of the registry platform installs, in the
// snapshot's order. A package for another platform is left out when it is optional; a
// required one is an error, because npm would refuse that install too.
func (n RegistryNPM) For(platform string) ([]RegistryNPMPackage, error) {
	arch, ok := npmArch[platform]
	if !ok {
		return nil, fmt.Errorf("no npm cpu for %q", platform)
	}
	var out []RegistryNPMPackage
	for _, p := range n.Packages {
		if npmMatches(p.OS, "linux") && npmMatches(p.CPU, arch) && npmMatches(p.Libc, "glibc") {
			out = append(out, p)
			continue
		}
		if !p.Optional {
			return nil, fmt.Errorf("%s is required and not for %s", p.Path, platform)
		}
	}
	return out, nil
}

// NPMPackagePath is where a package of Name is placed under node_modules.
func NPMPackagePath(name string) string { return "node_modules/" + name }

// build is the launch an npm agent has on every platform: node_modules/<package>/<bin_path>
// with the registry's arguments and environment.
func (n RegistryNPM) build() RegistryBuild {
	return RegistryBuild{Cmd: "./" + NPMPackagePath(n.Package) + "/" + n.BinPath, Args: slices.Clone(n.Args), Env: maps.Clone(n.Env), Program: n.Bin}
}

// RegistryEntry is one agent as the snapshot records it. Linux is keyed by the
// registry's platform words (linux-x86_64, linux-aarch64); an npm agent has NPM instead,
// and Registry gives it a derived build for both platforms. Read is the day (YYYY-MM-DD)
// its facts were read from the registry: an agent measured on one version keeps it until
// it is read again, so entries of one snapshot may be of different days.
type RegistryEntry struct {
	Name    string                   `json:"name"`
	Version string                   `json:"version"`
	License string                   `json:"license"`
	Icon    string                   `json:"icon"`
	Read    string                   `json:"read"`
	Linux   map[string]RegistryBuild `json:"linux,omitempty"`
	NPM     *RegistryNPM             `json:"npm,omitempty"`
}

type registryFile struct {
	Source string                   `json:"source"`
	Agents map[string]RegistryEntry `json:"agents"`
}

var (
	registryPlatforms = []string{"linux-x86_64", "linux-aarch64"}
	registryHex64     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	registryVersion   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]{1,64})?$`)
	// A command is a relative path of plain names inside the archive.
	registryCmd = regexp.MustCompile(`^\./([A-Za-z0-9._+-]+/)*[A-Za-z0-9._+-]+$`)
	registryEnv = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	registryDay = regexp.MustCompile(`^20[0-9]{2}-[01][0-9]-[0-3][0-9]$`)
	// npm's names: an optional @scope/ and a lower-case name.
	npmNamePart = `(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*`
	npmName     = regexp.MustCompile(`^` + npmNamePart + `$`)
	npmPath     = regexp.MustCompile(`^node_modules/(` + npmNamePart + `/node_modules/)*` + npmNamePart + `$`)
	npmBin      = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	npmBinPath  = regexp.MustCompile(`^([A-Za-z0-9._+-]+/)*[A-Za-z0-9._+-]+$`)
	npmSRI      = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)
	npmEngines  = regexp.MustCompile(`^[0-9xX.^~<>=| -]{0,80}$`)
)

// maxRegistryArchive is the largest archive a registry build may announce, the installer's
// cap for one fetched object (1 GiB): anything larger is refused before a byte is asked for.
const maxRegistryArchive = int64(1 << 30)

var registry = mustParseRegistry(registrySnapshot)

func mustParseRegistry(body []byte) map[string]RegistryEntry {
	agents, err := parseRegistry(body)
	if err != nil {
		// A malformed snapshot is a build defect; TestRegistrySnapshot fails first.
		panic("driverfacts: " + err.Error())
	}
	return agents
}

// parseRegistry reads a snapshot and refuses an entry an install could not rely on: a
// version that is not one, an entry without the day it was read, a build without an https
// archive, a SHA-256 or a size, a command outside the archive, an argument that is not text
// or an environment name that is not a plain variable name.
func parseRegistry(body []byte) (map[string]RegistryEntry, error) {
	var file registryFile
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("acp_registry.json: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("acp_registry.json: more than one JSON value")
	}
	for id, e := range file.Agents {
		if !registryVersion.MatchString(e.Version) || strings.TrimSpace(e.Name) == "" || (len(e.Linux) == 0) == (e.NPM == nil) {
			return nil, fmt.Errorf("acp_registry.json: %s has no name, version, or exactly one of a Linux build and an npm package", id)
		}
		if !registryDay.MatchString(e.Read) {
			return nil, fmt.Errorf("acp_registry.json: %s does not say the day it was read from the registry", id)
		}
		for platform, b := range e.Linux {
			switch {
			case !slices.Contains(registryPlatforms, platform):
				return nil, fmt.Errorf("acp_registry.json: %s names the platform %q", id, platform)
			case !strings.HasPrefix(b.Archive, "https://") || strings.ContainsAny(b.Archive, " \t\r\n"):
				return nil, fmt.Errorf("acp_registry.json: %s %s archive is not an https address", id, platform)
			case !registryHex64.MatchString(b.SHA256):
				return nil, fmt.Errorf("acp_registry.json: %s %s has no SHA-256", id, platform)
			case b.Size <= 0 || b.Size > maxRegistryArchive:
				return nil, fmt.Errorf("acp_registry.json: %s %s size %d is outside 1..%d", id, platform, b.Size, maxRegistryArchive)
			case !registryCmd.MatchString(b.Cmd) || slices.Contains(strings.Split(b.CmdPath(), "/"), ".."):
				return nil, fmt.Errorf("acp_registry.json: %s %s command %q is not a path inside the archive", id, platform, b.Cmd)
			}
			if err := checkLaunch(id+" "+platform, b.Args, b.Env); err != nil {
				return nil, err
			}
		}
		if e.NPM != nil {
			if err := checkNPM(id, e.NPM); err != nil {
				return nil, err
			}
		}
	}
	return file.Agents, nil
}

// checkLaunch refuses an argument that is not text or an environment name that is not a
// plain variable name.
func checkLaunch(where string, args []string, env map[string]string) error {
	for _, a := range args {
		if strings.ContainsAny(a, "\x00\r\n") {
			return fmt.Errorf("acp_registry.json: %s has an argument with a control character", where)
		}
	}
	for name := range env {
		if !registryEnv.MatchString(name) {
			return fmt.Errorf("acp_registry.json: %s environment name %q is not a plain variable", where, name)
		}
	}
	return nil
}

// checkNPM refuses an npm entry an install could not rely on: a name, program or path that
// is not one, a Node.js range that is not plain, a package without an https tarball, an
// sha512 integrity or a length, a package placed twice, a tree without the agent's own
// package, or a tree that a Linux host of either platform could not install.
func checkNPM(id string, n *RegistryNPM) error {
	switch {
	case !npmName.MatchString(n.Package) || !npmBin.MatchString(n.Bin):
		return fmt.Errorf("acp_registry.json: %s npm package %q or program %q is not a name", id, n.Package, n.Bin)
	case !npmBinPath.MatchString(n.BinPath) || slices.Contains(strings.Split(n.BinPath, "/"), ".."):
		return fmt.Errorf("acp_registry.json: %s program file %q is not a path inside the package", id, n.BinPath)
	case !npmEngines.MatchString(n.Node):
		return fmt.Errorf("acp_registry.json: %s Node.js range %q is not a plain range", id, n.Node)
	}
	if _, err := NodeRange(n.Node); err != nil {
		return fmt.Errorf("acp_registry.json: %s: %w", id, err)
	}
	if err := checkLaunch(id, n.Args, n.Env); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, p := range n.Packages {
		switch {
		case !npmPath.MatchString(p.Path) || seen[p.Path]:
			return fmt.Errorf("acp_registry.json: %s npm path %q is not a node_modules path, or is placed twice", id, p.Path)
		case !strings.HasPrefix(p.Tarball, "https://") || strings.ContainsAny(p.Tarball, " \t\r\n"):
			return fmt.Errorf("acp_registry.json: %s %s tarball is not an https address", id, p.Path)
		case !npmSRI.MatchString(p.Integrity):
			return fmt.Errorf("acp_registry.json: %s %s has no sha512 integrity", id, p.Path)
		case p.Size <= 0 || p.Size > maxRegistryArchive:
			return fmt.Errorf("acp_registry.json: %s %s size %d is outside 1..%d", id, p.Path, p.Size, maxRegistryArchive)
		}
		seen[p.Path] = true
	}
	if !seen[NPMPackagePath(n.Package)] {
		return fmt.Errorf("acp_registry.json: %s locks no %s", id, NPMPackagePath(n.Package))
	}
	for _, platform := range registryPlatforms {
		if _, err := n.For(platform); err != nil {
			return fmt.Errorf("acp_registry.json: %s: %w", id, err)
		}
	}
	return nil
}

// Registry returns the snapshot's entry for an ACP Registry id, as an independent copy.
func Registry(id string) (RegistryEntry, bool) {
	e, ok := registry[id]
	if !ok {
		return RegistryEntry{}, false
	}
	if e.NPM != nil {
		n := *e.NPM
		n.Args, n.Env = slices.Clone(n.Args), maps.Clone(n.Env)
		n.Packages = slices.Clone(n.Packages)
		for i := range n.Packages {
			p := &n.Packages[i]
			p.OS, p.CPU, p.Libc = slices.Clone(p.OS), slices.Clone(p.CPU), slices.Clone(p.Libc)
		}
		e.NPM = &n
		e.Linux = map[string]RegistryBuild{}
		for _, p := range registryPlatforms {
			e.Linux[p] = n.build()
		}
		return e, true
	}
	e.Linux = maps.Clone(e.Linux)
	for p, b := range e.Linux {
		b.Args = slices.Clone(b.Args)
		b.Env = maps.Clone(b.Env)
		e.Linux[p] = b
	}
	return e, true
}

// RegistryProgram is the file name a registry agent's command has: the name its managed
// install gives the program (bin/<name>) and the one host detection looks for on PATH. An
// npm agent's is the program name its package.json gives.
func RegistryProgram(b RegistryBuild) string {
	if b.Program != "" {
		return b.Program
	}
	return path.Base(b.CmdPath())
}

// NodeAlternative is one alternative of a package's engines.node range: from Min
// (major, minor, patch) inclusive, below the major BelowMajor when it is not 0.
type NodeAlternative struct {
	Min        [3]int
	BelowMajor int
}

var nodeBound = regexp.MustCompile(`^(>=|\^)?v?([0-9]+)(?:\.([0-9]+))?(?:\.([0-9]+))?$`)

// NodeRange reads the engines.node forms the registry's npm agents use: alternatives
// joined by "||", each ">=X.Y.Z" or "^X.Y.Z". "" (no declared range) is any Node.js
// version, which is an empty list. Any other form is refused, so a new form is read before
// it is trusted.
func NodeRange(engines string) ([]NodeAlternative, error) {
	if strings.TrimSpace(engines) == "" {
		return nil, nil
	}
	var out []NodeAlternative
	for _, alt := range strings.Split(engines, "||") {
		m := nodeBound.FindStringSubmatch(strings.TrimSpace(alt))
		if m == nil {
			return nil, fmt.Errorf("the Node.js range %q has a form this build does not read", engines)
		}
		var a NodeAlternative
		for i := range 3 {
			if m[2+i] != "" {
				a.Min[i], _ = strconv.Atoi(m[2+i])
			}
		}
		switch m[1] {
		case "^":
			a.BelowMajor = a.Min[0] + 1
		case "":
			return nil, fmt.Errorf("the Node.js range %q pins a version; this build reads only >= and ^ bounds", engines)
		}
		out = append(out, a)
	}
	return out, nil
}
