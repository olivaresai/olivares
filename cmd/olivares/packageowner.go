// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// packageowner.go answers one question for `license install`, `license status`, the console's
// Updates page, `olivares upgrade` and `--install-timer`: does a system package own this binary?
// The package manager is asked. The path is never taken for the answer: the tutorial's archive
// install puts the binary at /usr/bin/olivares too, and nobody owns it there.

// pkgOwnership is what the host's package managers said about one file.
type pkgOwnership struct {
	// Manager is the package manager that owns the file (dpkg, rpm, apk, pacman), "" when none does.
	Manager string
	// Package is the owning package's name, "" when no package owns the file.
	Package string
	// Unknown says why a package manager present on this host could not be asked; "" when every
	// one present answered. A file whose ownership is unknown is neither package-owned nor an
	// archive install: the callers say so instead of guessing.
	Unknown string
}

// Owned reports that a package owns the file.
func (o pkgOwnership) Owned() bool { return o.Package != "" }

// packageManagerQuery is how one package manager is asked who owns a path.
type packageManagerQuery struct {
	manager string
	prog    string
	args    func(path string) []string
	// owner reads a finished query: the owning package, or "" with notOwned true when the
	// manager answered that no package owns the path. Anything else is an error.
	owner func(path, stdout string, exit int) (pkg string, notOwned bool)
}

// packageManagerQueries are the managers whose packages install Olivares AI: dpkg (deb), rpm,
// apk and pacman (AUR). Each present on the host is asked; the first that names an owner wins.
var packageManagerQueries = []packageManagerQuery{
	{manager: "dpkg", prog: "dpkg-query", args: func(p string) []string { return []string{"-S", "--", p} }, owner: dpkgOwner},
	{manager: "rpm", prog: "rpm", args: func(p string) []string { return []string{"-qf", "--queryformat", "%{NAME}\n", "--", p} }, owner: rpmOwner},
	{manager: "apk", prog: "apk", args: func(p string) []string { return []string{"info", "--who-owns", p} }, owner: apkOwner},
	{manager: "pacman", prog: "pacman", args: func(p string) []string { return []string{"-Qqo", "--", p} }, owner: pacmanOwner},
}

// dpkgOwner reads `dpkg-query -S -- <path>`: «pkg[, pkg…]: <path>» per owner (and «diversion by
// …» lines, which name no owner); exit 1 when no package owns the path.
func dpkgOwner(path, stdout string, exit int) (string, bool) {
	if exit == 1 {
		return "", true
	}
	if exit != 0 {
		return "", false
	}
	for _, line := range strings.Split(stdout, "\n") {
		pkgs, file, ok := strings.Cut(line, ": ")
		if !ok || file != path || strings.HasPrefix(pkgs, "diversion by ") {
			continue
		}
		pkg, _, _ := strings.Cut(pkgs, ",")
		return strings.TrimSpace(pkg), false
	}
	return "", false
}

// rpmOwner reads `rpm -qf --queryformat '%{NAME}\n' -- <path>`: the owner's name; exit 1 with
// «… is not owned by any package» when none owns it.
func rpmOwner(_, stdout string, exit int) (string, bool) {
	if exit != 0 {
		return "", exit == 1 && strings.Contains(stdout, "not owned by any package")
	}
	name, _, _ := strings.Cut(strings.TrimSpace(stdout), "\n")
	return strings.TrimSpace(name), false
}

// apkOwned is apk's name for an installed package: <name>-<version>, and -r<n> after it only where
// the package has a release number. The packages of Olivares AI have none.
var apkOwned = regexp.MustCompile(`^(.+)-[0-9][^-]*(?:-r[0-9]+)?$`)

// apkOwner reads `apk info --who-owns <path>`: «<path> is owned by <name>-<version>[-r<n>]»; an
// answer in another form is not taken for a name. When no package owns the path it exits non-zero.
func apkOwner(_, stdout string, exit int) (string, bool) {
	if exit != 0 {
		return "", strings.Contains(stdout, "Could not find owner package")
	}
	_, owner, ok := strings.Cut(stdout, " is owned by ")
	if !ok {
		return "", false
	}
	m := apkOwned.FindStringSubmatch(strings.TrimSpace(strings.SplitN(owner, "\n", 2)[0]))
	if m == nil {
		return "", false
	}
	return m[1], false
}

// pacmanOwner reads `pacman -Qqo -- <path>`: the owner's name; exit 1 with «No package owns» when
// none owns it.
func pacmanOwner(_, stdout string, exit int) (string, bool) {
	if exit != 0 {
		return "", exit == 1 && strings.Contains(stdout, "No package owns")
	}
	name, _, _ := strings.Cut(strings.TrimSpace(stdout), "\n")
	return strings.TrimSpace(name), false
}

// packageManagerDirs are where a package manager's program is looked for. The caller's PATH is
// not used: an answer about the installation must not come from a program the caller placed.
var packageManagerDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// packageQueryWaitDelay bounds how long a query is waited for after its program ended or was killed: a
// child that it leaves behind with its output open does not hold the caller.
const packageQueryWaitDelay = time.Second

// runPackageQuery runs one query with a bounded time and a fixed environment (the C locale and UTC,
// so an answer reads the same on every host). It returns the
// combined output, the exit code, and an error only when the program did not run to an exit.
// Tests replace it.
var runPackageQuery = func(prog string, args []string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog, args...) // #nosec G204 -- prog is resolved from fixed root-owned system directories (/usr/bin, /bin, /usr/sbin, /sbin) for the four known package managers and the read-only questions of automatic_updates.go, never caller PATH
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = packageQueryWaitDelay
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return out.String(), 0, nil
	case errors.As(err, &exitErr) && exitErr.Exited():
		return out.String(), exitErr.ExitCode(), nil
	case ctx.Err() != nil:
		return out.String(), -1, fmt.Errorf("no answer in 10s")
	}
	return out.String(), -1, err
}

// findPackageManager returns the program's path in packageManagerDirs, "" when absent. Tests
// replace it.
var findPackageManager = func(prog string) string {
	for _, dir := range packageManagerDirs {
		p := filepath.Join(dir, prog)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// confinedDomain names the SELinux domain this process runs confined in, when that domain may
// not run a package manager: the engine's own olivares_t has no right to execute rpm_exec_t, so
// asking would only be denied (and audited). Tests replace it.
var confinedDomain = func() string {
	b, err := os.ReadFile("/proc/self/attr/current")
	if err != nil {
		return ""
	}
	ctx := strings.TrimRight(string(b), "\x00\n")
	if fields := strings.Split(ctx, ":"); len(fields) >= 3 && fields[2] == "olivares_t" {
		return fields[2]
	}
	return ""
}

// askPackageManagers asks every package manager present who owns path.
func askPackageManagers(path string) pkgOwnership {
	var unknown []string
	for _, q := range packageManagerQueries {
		prog := findPackageManager(q.prog)
		if prog == "" {
			continue
		}
		if d := confinedDomain(); d != "" {
			unknown = append(unknown, fmt.Sprintf("this process runs confined in SELinux %s, which may not run %s", d, q.prog))
			continue
		}
		out, exit, err := runPackageQuery(prog, q.args(path))
		if err != nil {
			unknown = append(unknown, fmt.Sprintf("%s did not answer: %v", q.prog, err))
			continue
		}
		pkg, notOwned := q.owner(path, out, exit)
		switch {
		case pkg != "":
			return pkgOwnership{Manager: q.manager, Package: pkg}
		case !notOwned:
			unknown = append(unknown, fmt.Sprintf("%s answered exit %d: %s", q.prog, exit, firstLine(out)))
		}
	}
	return pkgOwnership{Unknown: strings.Join(unknown, "; ")}
}

var packageOwnerCache sync.Map // cleaned path -> pkgOwnership

// packageOwnerOf is the answer for one binary: its symlinks followed (a link to a package's
// file is that file), asked once per process. A package swap replaces the file and restarts
// the engine, so a running process keeps one answer. Tests replace it.
var packageOwnerOf = func(path string) pkgOwnership {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	path = filepath.Clean(path)
	if v, ok := packageOwnerCache.Load(path); ok {
		return v.(pkgOwnership)
	}
	own := askPackageManagers(path)
	packageOwnerCache.Store(path, own)
	return own
}

// runningBinaryOwnership is packageOwnerOf for this process's own binary. A package upgrade
// replaces the file under a running engine, which Linux then names "<path> (deleted)".
func runningBinaryOwnership() pkgOwnership {
	exe, err := os.Executable()
	if err != nil {
		return pkgOwnership{Unknown: "this process cannot read its own path: " + err.Error()}
	}
	return packageOwnerOf(strings.TrimSuffix(exe, " (deleted)"))
}
