// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestEveryLauncherKeepsTheRestReadOnly enumerates every non-test call site of a constructor of a
// confined command and checks that each constructor of modules/sessions/confine reaches
// core/runtime/confine.Wrap or KeepRestReadOnly: a launcher that does neither starts a child that
// is confined by less than the others.
func TestEveryLauncherKeepsTheRestReadOnly(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()

	// 1. Verify every exported command constructor in modules/sessions/confine routes
	//    through core/runtime/confine.Wrap or core/runtime/confine.KeepRestReadOnly
	//    (directly or via another verified constructor in the same package).
	confineDir := filepath.Join(root, "modules", "sessions", "confine")
	directCalls := map[string][]string{}
	exportedConstructors := []string{
		"Command",
		"CommandInFolder",
		"CommandWithExecDomain",
		"CommandWithHandles",
		"CommandWithJudgedDirs",
		"CommandWithNoDelete",
		"CommandWithReadFiles",
		"CommandWithTruncateProtection",
		"EngineCommand",
		"EngineCommandInFolder",
	}
	confineEntries, err := os.ReadDir(confineDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range confineEntries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(confineDir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		coreAlias := map[string]bool{}
		for _, imp := range file.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasSuffix(p, "/core/runtime/confine") {
				alias := "confine"
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				coreAlias[alias] = true
			}
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Recv != nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fn := call.Fun.(type) {
				case *ast.Ident:
					directCalls[fd.Name.Name] = append(directCalls[fd.Name.Name], fn.Name)
				case *ast.SelectorExpr:
					if x, ok := fn.X.(*ast.Ident); ok && coreAlias[x.Name] {
						directCalls[fd.Name.Name] = append(directCalls[fd.Name.Name], "coreconfine."+fn.Sel.Name)
					}
				}
				return true
			})
		}
	}
	reaches := func(start string) bool {
		seen := map[string]bool{}
		queue := []string{start}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			for _, callee := range directCalls[cur] {
				if callee == "coreconfine.KeepRestReadOnly" || callee == "coreconfine.Wrap" {
					return true
				}
				if !seen[callee] {
					queue = append(queue, callee)
				}
			}
		}
		return false
	}
	for _, fn := range exportedConstructors {
		if _, ok := directCalls[fn]; !ok {
			t.Errorf("modules/sessions/confine.%s not found in AST", fn)
			continue
		}
		if !reaches(fn) {
			t.Errorf("modules/sessions/confine.%s does not route through core/runtime/confine.KeepRestReadOnly or Wrap", fn)
		}
	}

	// 2. Every call site of a constructor in the product, and what starts there.
	constructors := map[string]bool{
		"Command":                       true,
		"CommandInFolder":               true,
		"CommandWithExecDomain":         true,
		"CommandWithHandles":            true,
		"CommandWithJudgedDirs":         true,
		"CommandWithNoDelete":           true,
		"CommandWithReadFiles":          true,
		"CommandWithTruncateProtection": true,
		"EngineCommand":                 true,
		"EngineCommandInFolder":         true,
		"Wrap":                          true,
	}
	expectedSites := map[string]string{
		"cmd/olivares/gitpublishcustody.go:startNetworkGit":             "confine.EngineCommand -> coreconfine.Wrap (git that publishes, git of the skills import)",
		"modules/sessions/approval_workspace_drift_state.go:driftGitTo": "confine.EngineCommand -> coreconfine.Wrap (git that reads a folder's state)",
		"modules/sessions/git_trust.go:Module.gitTrustInspect":          "confine.EngineCommand -> coreconfine.Wrap (git that reads a repository's configuration)",
		"modules/sessions/runtime_worktree.go:confineUnheldGit":         "confine.EngineCommand -> coreconfine.Wrap (git of worktrees, checkpoints and the repository source)",
		"core/runtime/documents/convert.go:MarkdownWithOCR":             "coreconfine.Wrap: offline with nothing writable, its seccomp filter refuses every change (Policy.changesNothing)",
		"core/runtime/plugjail/plugjail_linux.go:applyOS":               "coreconfine.Wrap: a server plugin, the one child without the read-only mounts (Policy.WithoutRestReadOnly)",
		"core/runtime/sandboxrt/confined.go:guestCommand":               "coreconfine.Wrap: the red team's probe, offline with nothing writable, its seccomp filter refuses every change (Policy.changesNothing)",
		"modules/sessions/procrunner_confine.go:procRunner.command":     "confine.CommandWithJudgedDirs -> coreconfine.Wrap (terminal, agent runs, SFTP, companions, local stdio MCP, Codex probe, worktrees)",
		"modules/sessions/procrunner_confine.go:var confineCommand":     "confine.CommandWithTruncateProtection -> coreconfine.KeepRestReadOnly (fallback constructor for procRunner.command)",
		"modules/sessions/run_folder_git.go:folderGit.start":            "confine.EngineCommandInFolder -> coreconfine.Wrap (server git in held folder)",
		"modules/sessions/tool_child_cover.go:var toolChildCommand":     "confine.CommandWithExecDomain -> coreconfine.KeepRestReadOnly (ConfinedToolCommand: tool login/status/probes, local Ollama, cockpit terminal)",
	}

	foundSites := map[string][]string{}
	for _, top := range []string{"cmd", "modules", "core", "connectors"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "testdata", "node_modules", "vendor":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "modules/sessions/confine/") || strings.HasPrefix(rel, "core/runtime/confine/") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			confineNames := map[string]bool{}
			for _, imp := range file.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				if strings.HasSuffix(p, "/modules/sessions/confine") || strings.HasSuffix(p, "/core/runtime/confine") {
					alias := "confine"
					if imp.Name != nil {
						alias = imp.Name.Name
					}
					confineNames[alias] = true
				}
			}
			if len(confineNames) == 0 {
				return nil
			}
			inspect := func(where string, node ast.Node) {
				ast.Inspect(node, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if !ok || !confineNames[pkg.Name] || !constructors[sel.Sel.Name] {
						return true
					}
					key := rel + ":" + where
					if !slices.Contains(foundSites[key], sel.Sel.Name) {
						foundSites[key] = append(foundSites[key], sel.Sel.Name)
					}
					return true
				})
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Body != nil {
						inspect(funcKey(d), d.Body)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok {
							for _, name := range vs.Names {
								inspect("var "+name.Name, vs)
							}
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	var unexpected, missing []string
	for site, ctors := range foundSites {
		if expectedSites[site] == "" {
			sort.Strings(ctors)
			unexpected = append(unexpected, site+" ("+strings.Join(ctors, ", ")+")")
		}
	}
	for site := range expectedSites {
		if len(foundSites[site]) == 0 {
			missing = append(missing, site)
		}
	}
	sort.Strings(unexpected)
	sort.Strings(missing)
	if len(unexpected) > 0 {
		t.Errorf("new confinement launcher(s) outside the audited census — name what starts there in expectedSites:\n%s", strings.Join(unexpected, "\n"))
	}
	if len(missing) > 0 {
		t.Errorf("stale census entries no longer present in AST:\n%s", strings.Join(missing, "\n"))
	}
}

// Only the server plugin's launcher leaves the read-only mounts out, and the engine's own git on a
// host that refuses them, where it ran before and no session starts (confine.EngineCommand).
func TestOnlyTheServerPluginLeavesOutTheReadOnlyMounts(t *testing.T) {
	root := filepath.Join("..", "..")
	var found []string
	for _, top := range []string{"cmd", "modules", "core", "connectors"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			text, err := os.ReadFile(path)
			if err == nil && strings.Contains(string(text), "WithoutRestReadOnly") {
				rel, _ := filepath.Rel(root, path)
				found = append(found, filepath.ToSlash(rel))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(found)
	if want := []string{"core/runtime/confine/confine.go", "core/runtime/plugjail/plugjail_linux.go", "modules/sessions/confine/engine_command.go"}; !slices.Equal(found, want) {
		t.Fatalf("files that name WithoutRestReadOnly = %v, want %v", found, want)
	}
}
