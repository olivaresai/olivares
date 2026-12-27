// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The census of the writers of a key activation's files (activation-refresh.json, license.key,
// channel-credential.tok). Every one goes through this package's single writer (Update, and Accept
// and InstallDue built on it), which reads, changes and writes under the activation's lock across
// processes, and holds the request lock (Serialize) from before it asks the license service, or
// before it writes when it asks nothing, until what it decided is stored; inside this package only
// the Tx methods reach the file writes. cmd/olivares writes license.key for `license install` and
// `uninstall`, the console's upload and removal and `license connect` through changeInstalledLicense
// (or holdLicenseChange, then writeInstalledLicense), built on both. After an activation attempt, the renewal that
// confirms the token (confirmToken, Refresher.Confirm) runs under the activation's request lock.
// No file writes, removes or renames license.key by itself.
// A new writer fails this test until it is listed here, and then it is one of these calls.
func TestTheActivationFilesHaveOneWriter(t *testing.T) {
	want := map[string][]string{
		"cmd/olivares/cmd_activate.go":           {"activation.InstallDue", "activation.Serialize", "activation.Update", "confirmToken"},
		"cmd/olivares/license_key_activation.go": {"Refresher.Confirm", "activation.Accept", "activation.Serialize", "confirmToken"},
		"cmd/olivares/license_source.go":         {"activation.Serialize", "activation.Update", "holdLicenseChange", "writeInstalledLicense"},
		"cmd/olivares/cmd_license.go":            {"changeInstalledLicense"},
		"cmd/olivares/license_service.go":        {"holdLicenseChange", "writeInstalledLicense"},
		"cmd/olivares/license_connect.go":        {"changeInstalledLicense"},
		"core/license/activation/refresher.go":   {"Accept", "InstallDue", "Serialize", "Update"},
		"core/license/activation/accept.go":      {"Update"},
		"core/license/activation/state.go":       {"Update"},
		"core/license/editionswitch/switcher.go": {"activation.ReadLocked"},
		"appliance/layer/entitled/snapshot.go":   {"activation.Serialize", "activation.Update"},
		// Read only, never write: checked below for any write of license.key.
		"cmd/olivares/activation_ota.go":               nil, // reads the channel credential
		"cmd/olivares/activation_refresh.go":           nil, // looks whether a license is there
		"cmd/olivares/boot.go":                         nil, // evidence of an installation
		"cmd/olivares/cmd_airgap.go":                   nil, // help text names license.key; writes none
		"cmd/olivares/cmd_doctor.go":                   nil, // inspects ownership of license and lock files
		"cmd/olivares/cmd_repair_license_owner.go":     nil, // fd-safe pre-start ownership repair; writes no content
		"cmd/olivares/cmd_serve.go":                    nil, // the --license flag, never license.key
		"cmd/olivares/cmd_upgrade.go":                  nil, // help text names license.key; writes none
		"cmd/olivares/dr_license.go":                   nil, // reads license custody during backup; writes only during offline DR restore when no engine runs
		"cmd/olivares/package_datadir.go":              nil, // names licenses left elsewhere
		"cmd/olivares/edition_switch_wait.go":          nil, // looks whether a channel credential is there
		"core/dr/license.go":                           nil, // license custody manifest metadata and names; writes no files
		"core/license/entitledrepo/channelstate.go":    nil, // names license.key in Server way-back guidance; writes none
		"modules/sessions/server_data_entries.go":      nil, // names the files, writes none
		"appliance/cmd/olivares-entitled-repo/main.go": nil, // reads whether a license is there
		"appliance/layer/base/identity.go":             nil, // a template holds none
	}
	writers := map[string]bool{"Update": true, "Accept": true, "InstallDue": true, "WriteRefreshState": true, "ReadLocked": true, "Serialize": true}
	low := map[string]bool{"writeRefreshState": true, "writeChannelCredential": true}
	// The calls that write, remove or rename a file, given license.key's path.
	raw := map[string]bool{"os.WriteFile": true, "os.Remove": true, "os.RemoveAll": true, "os.Rename": true, "os.Create": true,
		"os.OpenFile": true, "os.Truncate": true, "os.Symlink": true, "os.Link": true, "writeKeyFile": true, "atomicWriteFile": true}
	names := []string{"core/license/activation", "licenseDataDirPath", "licenseFileName", "license.key", "LicenseFile", "RefreshStateFile", "ChannelCredentialFile"}
	root := filepath.Join("..", "..", "..")
	roots := []struct {
		base   string
		prefix string
	}{{base: root, prefix: ""}}
	// When this repository is checked out inside a composed tree that carries sibling overlay
	// directories, walk those packages too so an unserialized writer there fails the census.
	for _, entSub := range []string{"cmd-overlay", "enterprise"} {
		cand := filepath.Join(root, "..", entSub)
		if info, serr := os.Stat(cand); serr == nil && info.IsDir() {
			roots = append(roots, struct {
				base   string
				prefix string
			}{base: cand, prefix: "enterprise/" + entSub + "/"})
		}
	}
	got := map[string][]string{}
	fset := token.NewFileSet()
	for _, r := range roots {
		checkActivationCensusRoot(t, fset, r.base, r.prefix, writers, low, raw, names, want, got)
	}
	for file, calls := range got {
		if strings.Join(calls, ",") != strings.Join(want[file], ",") {
			t.Errorf("%s calls %v; the census lists %v", file, calls, want[file])
		}
		holds, writes := classifyActivationCalls(calls)
		if writes && !holds && file != "core/license/activation/accept.go" && file != "core/license/activation/state.go" {
			t.Errorf("%s writes the activation's files without the request lock (activation.Serialize)", file)
		}
	}
	for file, calls := range want {
		if calls != nil && got[file] == nil {
			if _, serr := os.Stat(filepath.Join(root, filepath.FromSlash(file))); os.IsNotExist(serr) {
				// Exported Community trees withhold appliance/ files; only require files present in this tree.
				continue
			}
			t.Errorf("the census lists %s (%v), which no longer calls the writer", file, calls)
		}
	}
}

func classifyActivationCalls(calls []string) (holds, writes bool) {
	for _, c := range calls {
		if c == "activation.Serialize" || c == "Serialize" || c == "changeInstalledLicense" || c == "holdLicenseChange" {
			holds = true
		}
		if strings.HasSuffix(c, "Update") || strings.HasSuffix(c, "Accept") || strings.HasSuffix(c, "InstallDue") ||
			strings.HasSuffix(c, "Confirm") || c == "writeInstalledLicense" || c == "confirmToken" {
			writes = true
		}
	}
	return holds, writes
}

func checkActivationCensusRoot(t *testing.T, fset *token.FileSet, base, prefix string, writers, low, raw map[string]bool, names []string, want, got map[string][]string) {
	t.Helper()
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != base && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "commercial" || name == "web" || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(src)
		inDir := prefix == "" && strings.HasSuffix(filepath.Dir(path), filepath.Join("license", "activation"))
		named := inDir
		for _, n := range names {
			named = named || strings.Contains(text, n)
		}
		// N9: also catch whole-data-directory restore/wipe writers that name no activation file
		// (such as snapshot restore calling os.RemoveAll + /usr/bin/cp against DataDir).
		wholeDirWriter := strings.Contains(text, "DataDir") &&
			strings.Contains(text, "os.RemoveAll") &&
			strings.Contains(text, "/usr/bin/cp")
		if !named && !wholeDirWriter {
			return nil
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(base, path)
		rel = prefix + filepath.ToSlash(rel)
		inPkg := f.Name.Name == "activation"
		seen := map[string]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if x, ok := fn.X.(*ast.Ident); ok && x.Name == "activation" && writers[fn.Sel.Name] {
					seen["activation."+fn.Sel.Name] = true
				}
				if !inPkg && fn.Sel.Name == "Confirm" {
					// Refresher.Confirm writes like a renewal and takes no lock: its caller holds it.
					seen["Refresher.Confirm"] = true
				}
			case *ast.Ident:
				if inPkg && writers[fn.Name] {
					seen[fn.Name] = true
				}
				if !inPkg && (fn.Name == "changeInstalledLicense" || fn.Name == "holdLicenseChange" || fn.Name == "writeInstalledLicense" || fn.Name == "confirmToken") {
					seen[fn.Name] = true
				}
				if inPkg && low[fn.Name] && rel != "core/license/activation/state.go" {
					t.Errorf("%s writes an activation file below the single writer (%s)", rel, fn.Name)
				}
			}
			return true
		})
		if !inPkg {
			for _, w := range rawLicenseWrites(f, raw) {
				t.Errorf("%s:%d writes license.key by itself (%s): write it only through changeInstalledLicense or activation.Update", rel, fset.Position(w.Pos()).Line, callName(w))
			}
		}
		var calls []string
		for k := range seen {
			calls = append(calls, k)
		}
		sort.Strings(calls)
		if prefix != "" || isAssembledOverlayFile(rel, text) {
			// Overlay files (either in sibling overlay roots or assembled into the tree): never
			// require private filenames to appear in the public allowlist, so read-only checks and
			// CLI help text pass cleanly. Still enforce every AST write invariant: rawLicenseWrites
			// (above), serialized activation writes, and whole-data-directory restore writers
			// holding Serialize.
			holds, writes := classifyActivationCalls(calls)
			if writes && !holds {
				t.Errorf("%s writes the activation's files without the request lock (activation.Serialize)", rel)
			}
			if wholeDirWriter && !holds {
				t.Errorf("%s restores or wipes a data directory without holding activation.Serialize", rel)
			}
			return nil
		}
		if len(calls) > 0 {
			got[rel] = calls
		}
		namesFiles := false
		for _, n := range names[1:] {
			namesFiles = namesFiles || strings.Contains(text, n)
		}
		if !inPkg && (namesFiles || wholeDirWriter) {
			if _, listed := want[rel]; !listed && got[rel] == nil {
				t.Errorf("%s touches the activation's files or data directory outside the census: list it, and serialize through activation.Serialize / activation.Update", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestOverlayCensusAllowsReadOnlyAndCatchesUnserializedWrites verifies B3: sibling overlay roots
// permit read-only license-path comparisons and CLI help-text mentions without allowlisting private
// filenames, while still catching raw license.key writes, unserialized activation writes, and
// unserialized whole-data-dir restore writers.
func TestOverlayCensusAllowsReadOnlyAndCatchesUnserializedWrites(t *testing.T) {
	writers := map[string]bool{"Update": true, "Accept": true, "InstallDue": true, "WriteRefreshState": true, "ReadLocked": true, "Serialize": true}
	low := map[string]bool{"writeRefreshState": true, "writeChannelCredential": true}
	raw := map[string]bool{"os.WriteFile": true, "os.Remove": true, "os.RemoveAll": true, "os.Rename": true, "os.Create": true,
		"os.OpenFile": true, "os.Truncate": true, "os.Symlink": true, "os.Link": true, "writeKeyFile": true, "atomicWriteFile": true}
	names := []string{"core/license/activation", "licenseDataDirPath", "licenseFileName", "license.key", "LicenseFile", "RefreshStateFile", "ChannelCredentialFile"}

	okDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(okDir, "help_and_read.go"), []byte(`package main
const example = "olivares run --license /etc/olivares/license.key"
func checkPath(p, dir string) bool { return p == licenseDataDirPath(dir) }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	checkActivationCensusRoot(t, token.NewFileSet(), okDir, "overlay/", writers, low, raw, names, map[string][]string{}, map[string][]string{})

	// Assembled overlay files land under prefix == "" (e.g. cmd/olivares/*_enterprise.go) with
	// a commercial SPDX header and a //go:build enterprise constraint: read-only checks and CLI
	// help text must pass without listing private filenames in want.
	assembledDir := t.TempDir()
	assembledBody := strings.Join([]string{
		"// SPDX-License-Identifier: LicenseRef-Olivares-Commercial",
		"",
		"//" + "go:build enterprise",
		"",
		"package main",
		`const example = "olivares run --license /etc/olivares/license.key"`,
		`func checkPath(p, dir string) bool { return p == licenseDataDirPath(dir) }`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(assembledDir, "overlay_read_enterprise.go"), []byte(assembledBody), 0o600); err != nil {
		t.Fatal(err)
	}
	checkActivationCensusRoot(t, token.NewFileSet(), assembledDir, "", writers, low, raw, names, map[string][]string{}, map[string][]string{})
	if isAssembledOverlayFile("cmd/olivares/community.go", "// SPDX-License-Identifier: LicenseRef-Olivares-Commercial\n\n//"+"go:build !enterprise\n\npackage main\n") {
		t.Fatal("negated !enterprise build constraint must not be classified as an enterprise overlay file")
	}

	badCases := map[string]string{
		"raw_write.go": `package main
import "os"
func bad(dir string) { _ = os.WriteFile(licenseDataDirPath(dir), nil, 0o600) }
`,
		"unserialized_update.go": `package main
import "github.com/olivaresai/olivares/core/license/activation"
func bad(dir string) { _ = activation.Update(dir, nil) }
`,
		"unserialized_restore.go": `package main
import "os"
type v struct{ DataDir string }
func (x v) bad() { _ = os.RemoveAll(x.DataDir); _ = "/usr/bin/cp" }
`,
	}
	for filename, body := range badCases {
		t.Run(filename, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, filename), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			// Run against a sub-T that expects an error via direct AST/helper inspection.
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, filepath.Join(dir, filename), body, 0)
			if err != nil {
				t.Fatal(err)
			}
			caught := len(rawLicenseWrites(f, raw)) > 0
			seen := map[string]bool{}
			ast.Inspect(f, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						if x, ok := sel.X.(*ast.Ident); ok && x.Name == "activation" && writers[sel.Sel.Name] {
							seen["activation."+sel.Sel.Name] = true
						}
					}
				}
				return true
			})
			var calls []string
			for k := range seen {
				calls = append(calls, k)
			}
			holds, writes := classifyActivationCalls(calls)
			wholeDir := strings.Contains(body, "DataDir") && strings.Contains(body, "os.RemoveAll") && strings.Contains(body, "/usr/bin/cp")
			if (writes && !holds) || (wholeDir && !holds) {
				caught = true
			}
			if !caught {
				t.Fatalf("overlay census did not catch %s", filename)
			}
		})
	}
}

// rawLicenseWrites are the calls of f, among raw, given license.key's path: directly
// (licenseDataDirPath(dir), filepath.Join(dir, licenseFileName)) or through a name the same
// function gave it.
func rawLicenseWrites(f *ast.File, raw map[string]bool) []*ast.CallExpr {
	isPath := func(e ast.Expr) bool {
		found := false
		ast.Inspect(e, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "licenseDataDirPath" {
					found = true
				}
			case *ast.Ident:
				if x.Name == "licenseFileName" || x.Name == "LicenseFile" || x.Name == "licenseFile" {
					found = true
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING && strings.Trim(x.Value, "`\"") == "license.key" {
					found = true
				}
			}
			return !found
		})
		return found
	}
	var out []*ast.CallExpr
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		paths := map[string]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && i < len(x.Rhs) && isPath(x.Rhs[i]) {
						paths[id.Name] = true
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					if i < len(x.Values) && isPath(x.Values[i]) {
						paths[id.Name] = true
					}
				}
			}
			return true
		})
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !raw[callName(call)] {
				return true
			}
			for _, a := range call.Args {
				if id, ok := a.(*ast.Ident); (ok && paths[id.Name]) || isPath(a) {
					out = append(out, call)
					break
				}
			}
			return true
		})
	}
	return out
}

// callName is pkg.Name or Name of the function call calls.
func callName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		if x, ok := fn.X.(*ast.Ident); ok {
			return x.Name + "." + fn.Sel.Name
		}
	case *ast.Ident:
		return fn.Name
	}
	return ""
}

// isAssembledOverlayFile reports whether rel is a commercial enterprise overlay file
// materialized into the root tree during enterprise assembly (either under enterprise/
// or carrying both the commercial SPDX header and a //go:build constraint naming the
// positive enterprise tag before the package clause).
func isAssembledOverlayFile(rel, text string) bool {
	if strings.HasPrefix(rel, "enterprise/") {
		return true
	}
	if !strings.Contains(text, "SPDX-License-Identifier: LicenseRef-Olivares-Commercial") {
		return false
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "package ") {
			break
		}
		if rest, ok := strings.CutPrefix(trimmed, "//go:build "); ok {
			for _, tok := range strings.FieldsFunc(rest, func(r rune) bool {
				return r == ' ' || r == '\t' || r == '&' || r == '|' || r == '(' || r == ')'
			}) {
				if tok == "enterprise" {
					return true
				}
			}
		}
	}
	return false
}
