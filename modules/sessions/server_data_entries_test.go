// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Every entry of serverDataEntries refuses a folder already registered at it or inside it, in any
// case, and the folder home is not one of them.
func TestEveryServerDataEntryRefusesAFolderAlreadyRegisteredAtOrInsideIt(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	if isServerDataEntry("workspaces") {
		t.Fatal("the folder home is a server data entry: no folder could be kept there")
	}
	for _, entry := range serverDataEntries {
		name := strings.ReplaceAll(entry, "*", "x")
		at := filepath.Join(n.data, name)
		if info, err := os.Lstat(at); err == nil && !info.IsDir() {
			continue
		}
		for _, root := range []string{filepath.Join(at, "inside"), filepath.Join(n.data, strings.ToUpper(name), "inside")} {
			ref := n.storedFolder(t, root)
			if _, err := n.h.m.resolveWorkspace(t.Context(), n.tenant, ref); err == nil || !strings.Contains(err.Error(), "register the new path") {
				t.Errorf("a folder already registered at %s (entry %q) = %v, want refused with the step", root, entry, err)
			}
		}
	}
}

// dataDirectoryJoinsOfAnotherName are the joins to a data directory whose name the source does
// not spell: each with where its names come from. A new one fails the census until it is here.
var dataDirectoryJoinsOfAnotherName = map[string]string{
	"cmd/olivares/cmd_dr.go: name":                                 "the store's file, the erasure files and the key files a DR bundle restores: entries already",
	"cmd/olivares/cmd_keys_reset_sealer.go: spec.file":             "a sealer key file (sealerKeySpecs, *.key)",
	"cmd/olivares/doctor_sealer_keys.go: spec.file":                "a sealer key file (sealerKeySpecs, *.key)",
	"cmd/olivares/sealerkeys.go: spec.file":                        "a sealer key file (sealerKeySpecs, *.key)",
	"core/dr/custody.go: name":                                     "a marker a restore leaves for the next start (erasure-replay.pending, restored-sessions.pending): entries already",
	"core/dr/custody.go: k.Name":                                   "a sealer key file (SealerKeyFiles, *.key)",
	"cmd/olivares/cmd_dr.go: k.Name":                               "a sealer key file a backup looks for before it prunes (SealerKeyFiles, *.key)",
	"cmd/olivares/dr_files.go: name":                               "a folder of the data directory a backup names among what it leaves out: read from the data directory's own listing, never written",
	"cmd/olivares/dr_entries.go: name":                             "an entry the census declares a store in, which a restore names when the bundle does not carry it: the edition's own entry already (OutsidePresence.SQLiteEntry), never written",
	"cmd/olivares/dr_license.go: name":                             "the license custody files a DR backup seals and a restore writes (dr.LicenseCustodyNames): entries already",
	"cmd/olivares/dr_license.go: filepath.FromSlash(name)":         "a file of the server's connection to the license service a DR restore writes under dr.LicenseConnectDir (connect): entry already",
	"cmd/olivares/dr_restore_undo.go: e.Name()":                    "entries of the data directory read before a restore or undone after a failed restore (*.pre-restore-* or entries written by the restore): entries already",
	"cmd/olivares/dr_restore_undo.go: orig":                        "an entry of the data directory put back from its *.pre-restore-<ts> copy after a failed restore: read from the data directory's own listing",
	"cmd/olivares/dr_restore_undo.go: name":                        "a top-level regular file of the data directory read before a restore and put back after a failed restore: read from the data directory's own listing",
	"cmd/olivares/dr_restore_undo.go: k.Name":                      "a key file a DR bundle restores: a base name of the source's own key file (*.key)",
	"core/dr/trees.go: t.Name":                                     "a data tree a DR bundle restores: the trees a backup carries, each an entry",
	"core/dr/custody.go: kr.Name":                                  "a key file a DR bundle names: a base name of the source's own key file (*.key)",
	"core/api/dr_restore.go: kr.Name":                              "a key file the console restore promotes: a base name of the source's own key file (*.key)",
	"core/api/dr_restore.go: name":                                 "a key file the console restore promotes or preserves: a base name of the source's own key file (*.key)",
	"core/api/dr_restore_journal.go: name":                         "a key file a rolled-back console restore removes or puts back: a restored key name (*.key)",
	"core/api/dr_restore_journal.go: \".\" + name + \".rollback\"": "the copy of a key file a rolled-back console restore puts back, under a hidden name: entries already (.*)",
	"modules/sessions/workspace_server_data.go: first":             "the first name below the data directory of the folder being judged: compared with the entries, never kept",
	"cmd/olivares/erasurecensus.go: place":                         "where a declared outside store lives: store.OutsideStoreDir, an entry already, or the edition's own entry, which the composition root refuses unless the edition keeps it (OutsidePresence.SQLiteEntry)",
	"cmd/olivares/cmd_doctor.go: name":                             "the license and activation files whose ownership olivares doctor checks: entries already",
	"core/license/activation/lock_unix.go: name":                   "the activation files whose ownership ensureOwner checks: entries already",
}

// The census of the data directory: every name the source joins to a data directory (a
// filepath.Join or path.Join whose first argument is spelled like one, with a string or a
// named constant after it), and every name the packages, the appliance, the deployments and
// the images keep under /var/lib/olivares, is a server data entry or the folder home. So an
// entry a later change adds fails here until a folder registered before the upgrade is
// refused in it.
func TestEveryNameTheEngineKeepsInTheDataDirectoryIsAServerDataEntry(t *testing.T) {
	for _, entry := range serverDataEntries {
		if _, err := filepath.Match(entry, ""); err != nil || entry != strings.ToLower(entry) {
			t.Errorf("serverDataEntries has %q, want a lowercase filepath.Match pattern", entry)
		}
	}
	const folderHome = "workspaces"
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	type join struct{ file, arg string }
	var joins []join
	consts := map[string]ast.Expr{} // "<dir>.<Name>" and "<package>.<Name>"
	for _, top := range []string{"cmd", "core", "modules"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if onlyInTheEnterpriseBuild(filepath.Base(path), src) {
				return nil // the Business overlay names its own entries (editionPorts.serverDataEntries)
			}
			if !strings.Contains(strings.ToLower(string(src)), "datadir") && !strings.Contains(string(src), "const") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			dir := filepath.ToSlash(filepath.Dir(rel))
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.GenDecl:
					if n.Tok != token.CONST && n.Tok != token.VAR {
						return true
					}
					for _, spec := range n.Specs {
						vs := spec.(*ast.ValueSpec)
						for i, ident := range vs.Names {
							if i < len(vs.Values) {
								consts[dir+"."+ident.Name] = vs.Values[i]
								consts[f.Name.Name+"."+ident.Name] = vs.Values[i]
							}
						}
					}
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Join" || len(n.Args) < 2 {
						return true
					}
					if pkg, ok := sel.X.(*ast.Ident); !ok || (pkg.Name != "filepath" && pkg.Name != "path") {
						return true
					}
					if !strings.Contains(strings.ToLower(types.ExprString(n.Args[0])), "datadir") {
						return true
					}
					joins = append(joins, join{file: rel, arg: dir + "|" + types.ExprString(n.Args[1])})
					consts["\x00"+rel+"|"+types.ExprString(n.Args[1])] = n.Args[1]
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// resolve gives the string a name expression stands for, if the source spells it.
	var resolve func(dir string, e ast.Expr, depth int) (string, bool)
	resolve = func(dir string, e ast.Expr, depth int) (string, bool) {
		if depth > 8 {
			return "", false
		}
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind != token.STRING {
				return "", false
			}
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		case *ast.Ident:
			if v, ok := consts[dir+"."+e.Name]; ok {
				return resolve(dir, v, depth+1)
			}
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok {
				if v, ok := consts[x.Name+"."+e.Sel.Name]; ok {
					return resolve(dir, v, depth+1)
				}
			}
		case *ast.CallExpr:
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok && len(e.Args) == 1 {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "filepath" && sel.Sel.Name == "FromSlash" {
					return resolve(dir, e.Args[0], depth+1)
				}
			}
		}
		return "", false
	}
	if len(joins) < 40 {
		t.Fatalf("the census found %d joins to a data directory, want the source's (at least 40): it no longer reads the source", len(joins))
	}
	seen := map[string]bool{}
	for _, j := range joins {
		dir, expr, _ := strings.Cut(j.arg, "|")
		name, ok := resolve(dir, consts["\x00"+j.file+"|"+expr], 0)
		if !ok {
			key := j.file + ": " + expr
			seen[key] = true
			if _, named := dataDirectoryJoinsOfAnotherName[key]; !named {
				t.Errorf("%s joins %s to the data directory, a name the source does not spell: protect what it names in serverDataEntries and name the join in dataDirectoryJoinsOfAnotherName", j.file, expr)
			}
			continue
		}
		first, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		if first == "" || first == "." || first == folderHome {
			continue
		}
		if !isServerDataEntry(first) {
			t.Errorf("%s keeps %q in the data directory, and serverDataEntries does not protect it: add it", j.file, first)
		}
	}
	for key := range dataDirectoryJoinsOfAnotherName {
		if !seen[key] {
			t.Errorf("dataDirectoryJoinsOfAnotherName names %q, which the source no longer has: remove it", key)
		}
	}

	// What the packages, the appliance, the deployments and the images keep under the data
	// directory they install (/var/lib/olivares). A test's own paths are not the product's.
	under := regexp.MustCompile(`/var/lib/olivares/((?:[A-Za-z0-9_@+-]|\\?\.)+)`)
	shipped, _ := filepath.Glob(filepath.Join(root, "Dockerfile*"))
	// The connectors' guides tell the operator where the engine reads a source's export.
	tops := []string{"packaging", "deploy", "connectors"}
	// The Community engine export has its own placement projection. Its appliance
	// recipe ships separately. The development census includes that recipe.
	if _, err := os.Stat(filepath.Join(root, ".github", "ci", "edition-docs-paths.tsv")); os.IsNotExist(err) {
		tops = append(tops, "appliance")
	} else if err != nil {
		t.Fatal(err)
	} else if _, err := os.Lstat(filepath.Join(root, "appliance")); !os.IsNotExist(err) {
		t.Fatalf("Community engine tree contains an appliance recipe or cannot inspect its path: %v", err)
	}
	for _, top := range tops {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if name == "test" || name == "tests" || name == "testdata" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasPrefix(name, "test_") && !strings.Contains(name, "_test.") {
				shipped = append(shipped, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	found := 0
	for _, path := range shipped {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range under.FindAllStringSubmatch(string(src), -1) {
			// A path that ends a sentence of a changelog has its full stop behind it.
			name := strings.TrimRight(strings.ReplaceAll(m[1], `\`, ""), ".")
			found++
			if name != folderHome && name != "" && !isServerDataEntry(name) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s keeps %q in the data directory, and serverDataEntries does not protect it: add it", rel, name)
			}
		}
	}
	if found < 20 {
		t.Fatalf("the census found %d names under /var/lib/olivares outside the Go source, want the packages' (at least 20): it no longer reads them", found)
	}
}

// The edition adds the names it keeps in the data directory (WithServerDataEntries, which the
// composition root fills from the Business overlay): a folder at or inside one, in any case,
// is refused at registration and at use like any entry, and unknown entries are still protected by the data directory.
func TestANameTheEditionAddsIsAServerDataEntry(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{filepath.Join("overlay-state", "inside"), filepath.Join("OVERLAY-STATE", "x"), "ledger.ovl"} {
		if err := os.MkdirAll(filepath.Join(data, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	register := func(m *Module, root string) resp {
		h := newHarness(t, m)
		admin := h.adminLogin()
		return h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(h.createOrg(admin, "edition-entries")))
	}
	node := func(entries ...string) *Module {
		return New(WithConfinement([]string{data}, false), WithCredentialDataDir(data), WithFolderHome(filepath.Join(data, "workspaces")), WithServerDataEntries(entries...))
	}
	for root, entry := range map[string]string{
		filepath.Join(data, "overlay-state", "inside"): filepath.Join(data, "overlay-state"),
		filepath.Join(data, "OVERLAY-STATE", "x"):      filepath.Join(data, "OVERLAY-STATE"),
		filepath.Join(data, "ledger.ovl"):              filepath.Join(data, "ledger.ovl"),
	} {
		if r := register(node("Overlay-State", "*.ovl"), root); r.code != http.StatusBadRequest || !strings.Contains(r.raw, entry) {
			t.Errorf("registering %s with the edition's names = %d %s, want 400 naming %s", root, r.code, r.raw, entry)
		}
		if r := register(node(), root); r.code != http.StatusBadRequest || !strings.Contains(r.raw, "where this server keeps its own data") {
			t.Errorf("registering %s without them = %d %s, want the server data refusal", root, r.code, r.raw)
		}
	}
}

// onlyInTheEnterpriseBuild reports whether a Go file is compiled only into the Business build:
// its name ends in _enterprise.go, or its //go:build line holds with the enterprise tag and not
// without it (every other tag counted as set, so a "!linux" file is still Community's). In an
// assembled Business tree cmd/ and modules/ also hold overlay files; the names they keep in the
// data directory are the overlay's list (editionPorts.serverDataEntries), with its own census.
func onlyInTheEnterpriseBuild(name string, src []byte) bool {
	if strings.HasSuffix(name, "_enterprise.go") {
		return true
	}
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return false
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return false
		}
		with := expr.Eval(func(string) bool { return true })
		without := expr.Eval(func(tag string) bool { return tag != "enterprise" })
		return with && !without
	}
	return false
}

func TestOnlyInTheEnterpriseBuildSkipsOverlayFilesAndKeepsCommunityOnes(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      bool
	}{
		{"node_commands_enterprise.go", "package main\n", true},
		{"store.go", "//go:build enterprise\n\npackage store\n", true},
		{"store.go", "//go:build enterprise && linux\n\npackage store\n", true},
		{"store.go", "//go:build !enterprise\n\npackage store\n", false},
		{"store.go", "//go:build !linux\n\npackage store\n", false},
		{"store.go", "// SPDX-License-Identifier: AGPL-3.0-only\n\npackage store\n", false},
	} {
		if got := onlyInTheEnterpriseBuild(tc.name, []byte(tc.src)); got != tc.want {
			t.Errorf("onlyInTheEnterpriseBuild(%q, %q) = %v, want %v", tc.name, tc.src, got, tc.want)
		}
	}
}

func TestPrivateLinkTargetStaysReservedWhenEditionNamesChange(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	root := filepath.Join(n.data, "workspaces", "project")
	ref := n.storedFolder(t, root)
	entry := filepath.Join(n.data, "module-state")
	if err := os.Symlink(root, entry); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		r := n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": root}, tenantHdr(n.tenant))
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, entry) {
			t.Fatalf("registration = %d %s", r.code, r.raw)
		}
		r = n.use(http.MethodGet, ref, "/files")
		if r.code != http.StatusConflict || !strings.Contains(r.raw, entry) {
			t.Fatalf("stored folder use = %d %s", r.code, r.raw)
		}
	}
	WithServerDataEntries("module-state")(n.h.m)
	check()
	WithServerDataEntries()(n.h.m)
	check()
}
