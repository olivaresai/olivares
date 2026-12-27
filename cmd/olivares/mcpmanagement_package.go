// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// packageRunners are the package managers that run a package from its own folder: they link the
// folder into their cache, set the mode of the package's programs, and then run one. npm does so,
// and pnpm 9 and 10; pnpm 12 leaves the mode alone.
var packageRunners = []string{"npm", "npx", "pnpm", "pnpx"}

// packageOptions are their options, besides --package, whose value may be the next argument.
var packageOptions = []string{"--cache", "--call", "--loglevel", "--node-options", "--prefix", "--registry", "--script-shell", "--userconfig", "--workspace"}

// packageProgramsLimit is how many programs one server sees as copies of its own.
const packageProgramsLimit = 100

// ownPackagePrograms lets a package manager run a server from the packages in folders, which are
// read-only for it: it sees their programs as copies of its own (confine.OwnCopy), whose mode it may
// set. A program that is no file of its package's folder gets no copy.
func ownPackagePrograms(spec *sessions.LaunchSpec, folders []string) {
	own := spec.ConfinementMounts.Own
	for _, dir := range folders {
		folder, err := confine.OpenDirectory(dir)
		if err != nil {
			continue
		}
		for _, name := range packagePrograms(folder) {
			if len(own) == packageProgramsLimit {
				break
			}
			file, info, err := confine.FindInFolder(folder, name)
			if err != nil || !info.Mode().IsRegular() || !mcpPathWithin(dir, file) || file == spec.Program ||
				slices.ContainsFunc(own, func(c confine.OwnCopy) bool { return c.File.Path == file }) {
				continue
			}
			own = append(own, confine.OwnCopy{File: confine.ReadFileOf(file, info)})
			// An argument may name the program too. The folder's grant covers it, and its copy is
			// not the file that argument was pinned to.
			spec.ConfinementReadFiles = slices.DeleteFunc(slices.Clone(spec.ConfinementReadFiles), func(f confine.ReadFile) bool { return f.Path == file })
		}
		_ = folder.Close()
	}
	spec.ConfinementMounts.Own = own
}

// packageArguments are the places in args that name a package for a package manager to run, as npx
// reads them: the values of --package (-p) or, without one, the first argument that is no option and
// no option's value. What follows is the server's own: a folder there is its data, and it sees that
// folder's files as they are, also when the folder is a package. The manager is command, program,
// which command leads to, or the first of args that names one (env A=1 npx ...).
func packageArguments(command, program string, args []string) []int {
	manager, next := cmp.Or(packageRunner(command), packageRunner(program)), 0
	for ; manager == "" && next < len(args); next++ {
		manager = packageRunner(args[next])
	}
	if manager == "" {
		return nil
	}
	var places []int
	subcommand := manager == "npm" || manager == "pnpm" // npm exec, pnpm dlx
	for i := next; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--package" || arg == "-p":
			if i++; i < len(args) {
				places = append(places, i)
			}
		case strings.HasPrefix(arg, "--package=") || strings.HasPrefix(arg, "-p="):
			places = append(places, i)
		case slices.Contains(packageOptions, arg):
			i++
		case strings.HasPrefix(arg, "-"):
		case subcommand:
			subcommand = false
			if arg != "exec" && arg != "x" && arg != "dlx" {
				return nil // npm start, npm run: they run no package by its folder
			}
		default:
			if len(places) == 0 {
				places = append(places, i)
			}
			return places
		}
	}
	return places
}

// packageRunner is the package manager that word names, npx or the npx-cli.js that name leads to, and
// empty for any other word.
func packageRunner(word string) string {
	name, _, _ := strings.Cut(filepath.Base(word), ".")
	if name = strings.TrimSuffix(name, "-cli"); slices.Contains(packageRunners, name) {
		return name
	}
	return ""
}

// packagePrograms names the programs of the package in folder, as its package.json does: its bin,
// which is one path, a list of them or one for each command, or the files of its directories.bin.
// Each is a path in the folder, as npm reads it: neither ".." nor a leading "/" leads out of it.
func packagePrograms(folder *os.File) []string {
	root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", folder.Fd()))
	if err != nil {
		return nil
	}
	defer root.Close()
	// O_NONBLOCK: a pipe with one of these names must not hold the launch.
	file, err := root.OpenFile("package.json", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil
	}
	var manifest struct {
		Bin         any            `json:"bin"`
		Directories map[string]any `json:"directories"`
	}
	// A field of another kind stays empty, and so does everything in a file that is no JSON.
	_ = json.Unmarshal(bytes.TrimPrefix(raw, []byte("\ufeff")), &manifest)
	var names []string
	add := func(name any) {
		if name, ok := name.(string); ok {
			names = append(names, inPackage(name))
		}
	}
	switch bin := manifest.Bin.(type) {
	case string:
		add(bin)
	case []any:
		for _, name := range bin {
			add(name)
		}
	case map[string]any:
		for _, name := range bin {
			add(name)
		}
	case nil:
		dir, ok := manifest.Directories["bin"].(string)
		if !ok {
			return nil
		}
		dir = inPackage(dir)
		list, err := root.OpenFile(cmp.Or(dir, "."), os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil
		}
		defer list.Close()
		entries, _ := list.ReadDir(packageProgramsLimit)
		for _, entry := range entries {
			add(path.Join(dir, entry.Name()))
		}
	}
	slices.Sort(names)
	return names
}

// inPackage is name, a path in a package.json, as a path in the package's folder.
func inPackage(name string) string {
	return strings.TrimPrefix(path.Join("/", strings.ReplaceAll(name, "\\", "/")), "/")
}
