// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// toolChildData is a data directory with two people's own-key profile homes.

// toolChildWhat names the tests' children in a refusal.
const toolChildWhat = "a tool's probe"

func toolChildData(t *testing.T) string {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"ppf_ana", "ppf_bruno"} {
		if err := os.MkdirAll(filepath.Join(data, ProfileHomesDirName, ref), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return data
}

// withHostThatCannotConfine stands for a host without Landlock for the rest of the test: the tool
// child's command comes back unconfined.
func withHostThatCannotConfine(t *testing.T) {
	t.Helper()
	saved := toolChildCommand
	toolChildCommand = func(ctx context.Context, _ confine.Policy, _, program string, args ...string) (*exec.Cmd, confine.State, error) {
		return exec.CommandContext(ctx, program, args...), confine.State{Mode: confine.ModeNone, Reason: "Landlock is not enabled in this kernel"}, nil
	}
	t.Cleanup(func() { toolChildCommand = saved })
}

// withHostWithoutMountNamespaces stands for a host with Landlock and without unprivileged user and
// mount namespaces for the rest of the test.
func withHostWithoutMountNamespaces(t *testing.T) {
	t.Helper()
	savedCommand, savedWrap := toolChildCommand, wrapMounts
	toolChildCommand = func(ctx context.Context, _ confine.Policy, _, program string, args ...string) (*exec.Cmd, confine.State, error) {
		return exec.CommandContext(ctx, program, args...), confine.State{Mode: confine.ModeLandlock, ABI: 4}, nil
	}
	wrapMounts = func(_ *exec.Cmd, m confine.Mounts) error {
		if len(m.Isolate) == 0 {
			return nil
		}
		return fmt.Errorf("%w: fork/exec /proc/self/exe: operation not permitted", confine.ErrMountsUnavailable)
	}
	t.Cleanup(func() { toolChildCommand, wrapMounts = savedCommand, savedWrap })
}

// serverOfPeople makes the server one of n active people for the rest of the test, as the
// composition root names it (UseServerPeople) and, when m is given, as that module asks it.
// The count is the process's: a test that sets it does not run in parallel.
func serverOfPeople(t *testing.T, m *Module, n int) {
	t.Helper()
	count := func(context.Context, int) (int, bool, error) { return n, n > 1, nil }
	if m != nil {
		m.ActiveUserCount = count
	}
	saved := serverPeople.Load()
	UseServerPeople(count)
	t.Cleanup(func() { serverPeople.Store(saved) })
}

// On a server of two or more people, a tool's login, sign-in check, probe or version check that
// this host cannot confine, or cannot keep from the other people's homes, is not started: the
// refusal names the cause and the remedy. A server of one person runs it as before and says
// what is missing; so does a command an administrator runs on the host itself.
func TestAToolChildIsRefusedBesideOtherPeoplesHomesWhenTheHostCannotWallIt(t *testing.T) {
	savedDeployment := deploymentOfEngine
	t.Cleanup(func() { deploymentOfEngine = savedDeployment })
	deploymentOfEngine = func() string { return DeploymentContainer }
	for name, host := range map[string]struct {
		setup  func(*testing.T)
		remedy string
	}{
		"no Landlock":                  {withHostThatCannotConfine, "enable Landlock on the engine host and run olivares doctor"},
		"no user and mount namespaces": {withHostWithoutMountNamespaces, "--security-opt seccomp=olivares-sessions.json"},
	} {
		t.Run(name, func(t *testing.T) {
			host.setup(t)
			data := toolChildData(t)
			policy := confine.Policy{ReadWrite: []string{filepath.Join(data, ProfileHomesDirName, "ppf_ana")}}

			serverOfPeople(t, nil, 2)
			_, _, _, err := ConfinedToolCommand(context.Background(), ServerToolChild, toolChildWhat, data, policy, "true")
			if !errors.Is(err, ErrToolChildNotWalled) || !strings.Contains(err.Error(), host.remedy) {
				t.Fatalf("two people: err = %v, want the refusal with %q", err, host.remedy)
			}
			cmd, _, releaseAdmin, err := ConfinedToolCommand(context.Background(), HostAdministratorToolChild, toolChildWhat, data, policy, "true")
			if err != nil || cmd == nil {
				t.Fatalf("an administrator's own command: %v, want it built as before", err)
			}
			releaseAdmin()

			serverOfPeople(t, nil, 1)
			cmd, state, releaseOne, err := ConfinedToolCommand(context.Background(), ServerToolChild, toolChildWhat, data, policy, "true")
			if err != nil || cmd == nil {
				t.Fatalf("one person: %v, want it built as before", err)
			}
			releaseOne()
			if state.Reason == "" {
				t.Fatalf("one person: the state says nothing of what this host cannot give")
			}
		})
	}
}

// A server that has not named its people (UseServerPeople) counts as more than one.
func TestAToolChildCountsAnUnnamedServerAsSeveralPeople(t *testing.T) {
	withHostThatCannotConfine(t)
	saved := serverPeople.Load()
	serverPeople.Store(nil)
	t.Cleanup(func() { serverPeople.Store(saved) })
	_, _, _, err := ConfinedToolCommand(context.Background(), ServerToolChild, toolChildWhat, toolChildData(t), confine.Policy{}, "true")
	if !errors.Is(err, ErrToolChildNotWalled) {
		t.Fatalf("err = %v, want the refusal", err)
	}
}

// A tool child given two people's own-key homes is refused like a session child.
func TestAToolChildGivenTwoProfileHomesIsRefused(t *testing.T) {
	requireLandlockOrSkip(t)
	data := toolChildData(t)
	homes := filepath.Join(data, ProfileHomesDirName)
	_, _, _, err := ConfinedToolCommand(context.Background(), ServerToolChild, toolChildWhat, data,
		confine.Policy{ReadWrite: []string{filepath.Join(homes, "ppf_ana"), filepath.Join(homes, "ppf_bruno")}}, "true")
	var re *runErr
	if !errors.As(err, &re) || !strings.Contains(re.Error(), "than one home in it") {
		t.Fatalf("err = %v, want the refusal of more than one home", err)
	}
}

// requireLandlockOrSkip skips a test that needs the confined command's real construction on a
// host without Landlock (or fails under OLIVARES_TEST_REQUIRE_CONFINEMENT=1).
func requireLandlockOrSkip(t *testing.T) {
	t.Helper()
	confine.RequireLandlock(t, 0)
}

// EVERY CONFINED CHILD OF THE PRODUCT GOES THROUGH THE COVER, OR SAYS WHY NOT.
//
// This reads every non-test Go file of the product (cmd, modules, core, connectors) for a use of
// a confined command's constructor of the confinement packages. Each must sit in a function that
// applies the cover of the folders of people's homes (personsCover), or carry its written reason
// here. A new launch path fails this test, named by file and function, until it does one or the
// other.
func TestEveryConfinedChildGoesThroughTheCover(t *testing.T) {
	constructors := map[string]bool{
		"Command": true, "CommandWithTruncateProtection": true, "CommandWithJudgedDirs": true, "CommandWithExecDomain": true,
		"CommandWithNoDelete": true, "CommandInFolder": true, "EngineCommandInFolder": true, "Wrap": true,
	}
	// file (from the repository root) and function → why that use is walled.
	allowed := map[string]string{
		"modules/sessions/procrunner_confine.go:var confineCommand": "the sessions runner's constructor, used by procRunner.command, which covers (personsCover)",
		"modules/sessions/procrunner_confine.go:procRunner.command": "the sessions runner: it applies personsCover to every child (TestEveryLaunchNamesThePersonsFolder holds its callers)",
		"modules/sessions/tool_child_cover.go:var toolChildCommand": "ConfinedToolCommand's constructor: it applies coverPeoplesHomes",
		"modules/sessions/run_folder_git.go:folderGit.start":        "the server's git in a held folder: it applies coverPeoplesHomes",
		"core/runtime/documents/convert.go:MarkdownWithOCR":         "the packaged document converter (MarkItDown), fixed code run offline on the bytes of one upload with nothing granted but system directories; no person's program, and core cannot name the folders of people's homes (it never imports modules): Landlock denies it listing and reading the data directory, and the converter's only output is the text of that one document",
		"core/runtime/sandboxrt/confined.go:guestCommand":           "the red team's probe, this same binary and no person's program, run offline with nothing writable; Landlock lets it read its own program and the certificate authorities, not the data directory with the people's homes; core cannot name those folders",
		"core/runtime/plugjail/plugjail_linux.go:applyOS":           "a server plugin an administrator installed, no person's program: run under another user than the engine's when the engine is root (the people's homes are 0700 to the engine's user), confined by Landlock to its own roots; core cannot name the folders of people's homes",
	}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var offenders []string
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
				return nil // the constructors themselves
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			confineNames := map[string]bool{}
			for _, imp := range file.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				if strings.HasSuffix(p, "/modules/sessions/confine") || strings.HasSuffix(p, "/core/runtime/confine") {
					name := "confine"
					if imp.Name != nil {
						name = imp.Name.Name
					}
					confineNames[name] = true
				}
			}
			if len(confineNames) == 0 {
				return nil
			}
			check := func(where string, node ast.Node) {
				ast.Inspect(node, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if !ok || !confineNames[pkg.Name] || !constructors[sel.Sel.Name] {
						return true
					}
					if key := rel + ":" + where; allowed[key] == "" {
						offenders = append(offenders, fset.Position(sel.Pos()).String()+" in "+key)
					}
					return true
				})
			}
			for _, decl := range file.Decls {
				switch decl := decl.(type) {
				case *ast.FuncDecl:
					if decl.Body != nil {
						check(funcKey(decl), decl.Body)
					}
				case *ast.GenDecl:
					for _, spec := range decl.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok {
							for _, name := range vs.Names {
								check("var "+name.Name, vs)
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
	if len(offenders) > 0 {
		t.Fatalf("these build a confined child that does not go through the cover of people's homes; use sessions.ConfinedToolCommand (a tool outside a session) or the sessions runner, or write the reason it is walled in this test:\n%s",
			strings.Join(offenders, "\n"))
	}
}

// A child a caller starts in a named SELinux domain (a person's shell: confine.TerminalDomain)
// gets the same cover and names that domain to the helper for its exec; a child that names none
// names none, as ConfinedToolCommand.
func TestAToolChildNamesTheExecDomainItsCallerNames(t *testing.T) {
	confine.RequireLandlock(t, 0)
	data := toolChildData(t)
	for domain, named := range map[string]bool{confine.TerminalDomain: true, "": false} {
		cmd, state, release, err := ConfinedToolCommandInDomain(t.Context(), HostAdministratorToolChild, toolChildWhat, data,
			confine.Policy{ReadWrite: []string{t.TempDir()}}, domain, "/bin/true")
		if err != nil || cmd == nil || state.Mode != confine.ModeLandlock {
			t.Fatalf("domain %q: %v, %+v, %v", domain, cmd, state, err)
		}
		release()
		payload := strings.Join(cmd.Args, " ")
		if strings.Contains(payload, confine.TerminalDomain) != named {
			t.Fatalf("domain %q: the helper's payload names the terminal domain: %v, want %v: %s", domain, !named, named, payload)
		}
	}
}
