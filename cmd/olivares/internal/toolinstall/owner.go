// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The installers that can own an agent tool's executable. OwnerUnknown is an executable
// whose installer its path does not prove: nothing here updates it.
const (
	OwnerUnknown  = ""
	OwnerOlivares = "olivares"
	OwnerNPM      = "npm"
	OwnerHomebrew = "homebrew"
	OwnerVendor   = "vendor"
)

// maxPackageJSON bounds the one npm manifest an owner check reads.
const maxPackageJSON = 1 << 20

// npmPackageName is a package name as the npm registry takes one, with its scope: never an
// option, a URL, a path or another package behind an alias, which npm install would follow.
var npmPackageName = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._~-]*/)?[a-z0-9][a-z0-9._~-]*$`)

// brewRelease is the version in the path of a Homebrew keg or cask, without a keg's revision
// (Cellar/codex/0.170.0_1).
var brewRelease = regexp.MustCompile(`/(?:Cellar|Caskroom)/[^/]+/([^/_]+)`)

// Owner is the installer that put one executable where it is, proven from the
// executable's real path, and the one command that installer updates it with.
type Owner struct {
	Kind string
	// Path is the executable as it was named; Resolved, the file it is after every link.
	Path, Resolved string
	// Version is the release a verified receipt names; the other owners' tools are asked.
	Version string
	// Package is the npm package, or the Homebrew formula or cask.
	Package string
	// Command updates the tool in place: an absolute program and its arguments. It is empty
	// for a release Olivares AI installed, which its own verified installer updates. For an
	// executable whose owner is unknown it is a command for a person to judge, never run here.
	Command []string
	// Refused says in one sentence why this server does not run Command; "" when it does.
	Refused string
	// Pinned: the owner itself holds the tool at its version (brew pin).
	Pinned bool
	// Writable are the directories Command changes and Readable the ones it also needs.
	Writable, Readable []string
	// Home is the home a vendor's own updater works in; "" gives the command an empty one.
	Home string
	// Env are the owner's own settings for an unattended run.
	Env []string
	// EmptyConfigHome names the tool's configuration-home variable when the update must not
	// use the engine user's own configuration.
	EmptyConfigHome string
}

// OwnerOf proves which installer owns program, driver's executable, from its real path:
// a release under root with a receipt that verifies, a package in an npm prefix, a keg or
// cask in a Homebrew prefix, or the vendor's own installation directory. home is the engine
// user's. It reads names and small manifests and runs nothing.
func (e *Engine) OwnerOf(ctx context.Context, root, driver, program, home string) (Owner, error) {
	path, err := exec.LookPath(program)
	if err != nil {
		return Owner{}, refuse(KindInvalidRequest, "%s is not an executable on this server", program)
	}
	if path, err = filepath.Abs(path); err != nil {
		return Owner{}, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Owner{}, refuse(KindInvalidRequest, "%s: %v", path, err)
	}
	base := Owner{Path: path, Resolved: resolved}
	if root != "" {
		realRoot := root
		if r, err := filepath.EvalSymlinks(root); err == nil {
			realRoot = r
		}
		if within(resolved, realRoot) || within(resolved, root) {
			return e.managedOwner(ctx, root, driver, base)
		}
	}
	for _, prove := range []func(string, Owner) (Owner, bool){homebrewOwner, npmOwner} {
		if o, ok := prove(driver, base); ok {
			return admitCommand(o), nil
		}
	}
	if o, ok := vendorOwner(driver, home, base); ok {
		return admitCommand(o), nil
	}
	base.Refused = "Olivares AI cannot prove which installer put it there. Update it with the installer that did."
	if facts, ok := driverfacts.Lookup(driver); ok && len(facts.VendorInstall.UpdateArgs) > 0 {
		base.Command = append([]string{path}, facts.VendorInstall.UpdateArgs...)
	}
	return base, nil
}

// managedOwner answers for an executable under the managed root: Olivares AI owns it when a
// release whose receipt verifies names that very file.
func (e *Engine) managedOwner(ctx context.Context, root, driver string, o Owner) (Owner, error) {
	inv, err := e.list(ctx, root, driver)
	if err != nil {
		return Owner{}, err
	}
	for _, in := range inv.Installed {
		if in.Driver != driver || in.State != StateInstalled {
			continue
		}
		if exe, err := filepath.EvalSymlinks(in.Executable); err == nil && exe == o.Resolved {
			o.Kind, o.Version = OwnerOlivares, in.Version
			return o, nil
		}
	}
	o.Refused = "It is in the managed tools directory, but no verified receipt names it. Install the tool again."
	return o, nil
}

// homebrewOwner recognizes <prefix>/Cellar/<formula>/<version>/… with the keg's receipt, and
// <prefix>/Caskroom/<cask>/<version>/… with the cask's metadata, where the prefix has its own
// brew. A package npm installed into a keg of Node.js is npm's, not the formula's.
func homebrewOwner(_ string, o Owner) (Owner, bool) {
	for _, form := range []struct{ dir, flag string }{{"Cellar", "--formula"}, {"Caskroom", "--cask"}} {
		prefix, rest, ok := strings.Cut(o.Resolved, "/"+form.dir+"/")
		if !ok || prefix == "" {
			continue
		}
		parts := strings.SplitN(rest, "/", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || strings.HasPrefix(parts[0], "-") {
			continue
		}
		name := parts[0]
		proof := filepath.Join(prefix, form.dir, name, parts[1], "INSTALL_RECEIPT.json")
		if form.dir == "Cellar" {
			if strings.HasPrefix(parts[2], "lib/node_modules/") {
				continue
			}
		} else {
			proof = filepath.Join(prefix, form.dir, name, ".metadata")
		}
		brew := filepath.Join(prefix, "bin", "brew")
		if !exists(proof) || !executable(brew) {
			continue
		}
		o.Kind, o.Package = OwnerHomebrew, name
		o.Command = []string{brew, "upgrade", form.flag, name}
		o.Writable = []string{prefix}
		o.Env = []string{"HOMEBREW_NO_ANALYTICS=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1"}
		o.Pinned = exists(filepath.Join(prefix, "var", "homebrew", "pinned", name))
		return o, true
	}
	return o, false
}

// npmOwner recognizes <prefix>/lib/node_modules/<package>/… whose manifest names that
// package and whose prefix links the tool's program to it, which is what npm install -g
// leaves. /usr is not proof: a system package manager writes the same tree there.
func npmOwner(driver string, o Owner) (Owner, bool) {
	prefix, rest, ok := strings.Cut(o.Resolved, "/lib/node_modules/")
	if !ok || prefix == "" || prefix == "/usr" {
		return o, false
	}
	name, _, ok := npmPackage(filepath.Join(prefix, "lib", "node_modules"), rest)
	if !ok {
		return o, false
	}
	dir := filepath.Join(prefix, "lib", "node_modules", filepath.FromSlash(name))
	linked, err := filepath.EvalSymlinks(filepath.Join(prefix, "bin", PathProgram(driver)))
	if err != nil || !within(linked, dir) {
		return o, false
	}
	o.Kind, o.Package = OwnerNPM, name
	npm := filepath.Join(prefix, "bin", "npm")
	if !executable(npm) {
		if npm, err = exec.LookPath("npm"); err != nil || !filepath.IsAbs(npm) {
			npm = ""
		}
	}
	shown := npm
	if shown == "" {
		shown = "npm"
		o.Refused = "npm installed it, and npm is not on this server's PATH."
	}
	o.Command = []string{shown, "install", "-g", "--prefix", prefix, "--no-fund", "--no-audit", name + "@latest"}
	o.Writable = []string{filepath.Join(prefix, "lib", "node_modules"), filepath.Join(prefix, "bin")}
	if man := filepath.Join(prefix, "share", "man"); exists(man) {
		o.Writable = append(o.Writable, man)
	}
	o.Env = []string{"NPM_CONFIG_UPDATE_NOTIFIER=false"}
	if npm != "" {
		// npm is a program of its own package, run by the Node.js beside its link.
		o.Readable = append(o.Readable, filepath.Dir(npm))
		if script, err := filepath.EvalSymlinks(npm); err == nil {
			if npmPrefix, _, ok := strings.Cut(script, "/lib/node_modules/"); ok && npmPrefix != "" {
				o.Readable = append(o.Readable, filepath.Join(npmPrefix, "lib", "node_modules", "npm"))
			}
		}
	}
	return o, true
}

// npmPackage is the package of the node_modules directory modules that holds the file rest,
// and the version its package.json declares; false when that manifest names another package.
func npmPackage(modules, rest string) (name, version string, ok bool) {
	parts := strings.SplitN(rest, "/", 3)
	name = parts[0]
	if strings.HasPrefix(name, "@") {
		if len(parts) != 3 {
			return "", "", false
		}
		name += "/" + parts[1]
	} else if len(parts) < 2 {
		return "", "", false
	}
	if !npmPackageName.MatchString(name) {
		return "", "", false
	}
	f, err := os.Open(filepath.Join(modules, filepath.FromSlash(name), "package.json"))
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() ||
		json.NewDecoder(io.LimitReader(f, maxPackageJSON)).Decode(&manifest) != nil || manifest.Name != name {
		return "", "", false
	}
	return name, manifest.Version, true
}

// ReleaseOnDisk is the release that the installation of program, driver's executable, names
// for itself: its npm package's version, or its directory in a Homebrew prefix or among the
// vendor's versions. It is "" when the installation names none. It reads names and one small
// manifest, runs nothing, and proves no owner (OwnerOf does).
func ReleaseOnDisk(driver, program string) string {
	path, err := filepath.EvalSymlinks(program)
	if err != nil {
		return ""
	}
	version := ""
	if prefix, rest, ok := strings.Cut(path, "/node_modules/"); ok {
		_, version, _ = npmPackage(prefix+"/node_modules", rest)
	} else if brew := brewRelease.FindStringSubmatch(path); brew != nil {
		version = brew[1]
	} else if facts, ok := driverfacts.Lookup(driver); ok && facts.VendorInstall.Root != "" {
		_, rest, _ := strings.Cut(path, "/"+facts.VendorInstall.Root+"/")
		version, _, _ = strings.Cut(rest, "/")
	}
	if !ValidVersion(version) {
		return ""
	}
	return version
}

// vendorOwner recognizes the directory the vendor's own installer creates in a home
// (driverfacts VendorInstall). Only the engine user's own home is updated from here.
func vendorOwner(driver, home string, o Owner) (Owner, bool) {
	facts, ok := driverfacts.Lookup(driver)
	if !ok || facts.VendorInstall.Root == "" {
		return o, false
	}
	v := facts.VendorInstall
	owner, _, ok := strings.Cut(o.Resolved, "/"+v.Root+"/")
	if !ok || owner == "" {
		return o, false
	}
	o.Kind, o.Home = OwnerVendor, owner
	o.Command = append([]string{o.Path}, v.UpdateArgs...)
	for _, dir := range v.Writes {
		o.Writable = append(o.Writable, filepath.Join(owner, dir))
	}
	if v.EmptyConfigHome {
		o.EmptyConfigHome = facts.ConfigHomeEnv
	}
	if own, err := filepath.EvalSymlinks(home); err != nil || own != owner {
		o.Refused = "Its vendor's installer put it in another account's home. Update it as that account."
	}
	return o, true
}

// admitCommand refuses a proven owner's command that this process could not finish, or
// whose program another account could have replaced. The tool itself is held to the same: it
// is asked for its version before and after the update.
func admitCommand(o Owner) Owner {
	if o.Refused != "" {
		return o
	}
	program, err := filepath.EvalSymlinks(o.Command[0])
	if err == nil {
		err = probeSafety(program)
	}
	if err != nil {
		o.Refused = "Its updater is not safe to run from here: " + err.Error() + "."
		return o
	}
	if err := probeSafety(o.Resolved); err != nil {
		o.Refused = "The installed program is not safe to run from here: " + err.Error() + "."
		return o
	}
	for _, dir := range o.Writable {
		if exists(dir) && !writableDir(dir) {
			o.Refused = "The server's account cannot write " + dir + ". Run the command as the account that installed it."
			return o
		}
	}
	return o
}

// ReportedVersion is the version in what driver's program prints for --version, "" when
// the output names none.
func ReportedVersion(driver, output string) string {
	if v := probeVersion(driver, output); ValidVersion(v) {
		return v
	}
	return ""
}

func within(path, dir string) bool {
	return strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
