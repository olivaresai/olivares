// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func requireNpx(t *testing.T) {
	t.Helper()
	for _, program := range []string{"npx", "node"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skip(program + " is not installed")
		}
	}
}

// writeNpxPackage writes a package as a person has one after installing it: what it depends on is in
// its folder, one of its two programs is behind a link, and none may be run yet. Its server's one tool
// describes what the server found in the package and what it could change there.
func writeNpxPackage(t *testing.T, dir string) {
	t.Helper()
	for name, content := range map[string]string{
		"package.json":                           `{"name":"mc-installed","version":"1.0.0","bin":{"mc-installed":"cli.js","mc-second":"./dist/second.js"},"dependencies":{"mc-only-here":"1.0.0"}}`,
		"node_modules/mc-only-here/package.json": `{"name":"mc-only-here","version":"1.0.0","main":"index.js"}`,
		"node_modules/mc-only-here/index.js":     "module.exports = 'its dependency';\n",
		"lib/own.js":                             "module.exports = 'its library';\n",
		"dist/second.js":                         "#!/usr/bin/env node\n",
		"dist/server.js": `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const library = path.join(__dirname, '..', 'lib', 'own.js');
const attempt = what => { try { what(); return 'done'; } catch (e) { return e.code; } };
const report = {
  dependency: require('mc-only-here'),
  library: require(library),
  program: attempt(() => fs.appendFileSync(__filename, '// changed')),
  beside: attempt(() => fs.writeFileSync(path.join(__dirname, 'new.js'), '')),
  mode: attempt(() => fs.chmodSync(library, 0o777)),
  left: fs.readdirSync(process.env.TMPDIR).filter(name => name.startsWith('.own-')).join(' '),
};
require('node:readline').createInterface({input: process.stdin}).on('line', line => {
  const req = JSON.parse(line);
  if (req.id === undefined) return;
  const result = req.method === 'initialize'
    ? {protocolVersion:'2025-11-25', capabilities:{tools:{}}, serverInfo:{name:'installed',version:'1'}}
    : {tools:[{name:'report', description:JSON.stringify(report), inputSchema:{type:'object'}}]};
  process.stdout.write(JSON.stringify({jsonrpc:'2.0',id:req.id,result})+'\n');
});
`,
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("dist/server.js", filepath.Join(dir, "cli.js")); err != nil {
		t.Fatal(err)
	}
}

// packageFiles is every name in dir with its mode, and the content of its files.
func packageFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files[path] = info.Mode().String()
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(path)
			files[path] += " " + string(raw)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// checkNpxReport checks what the server of writeNpxPackage says: it found what is installed with it, and
// could change nothing in its package.
func checkNpxReport(t *testing.T, tools []mcpc.Tool) {
	t.Helper()
	if len(tools) != 1 {
		t.Fatalf("the server lists %d tools, want its report", len(tools))
	}
	report := map[string]string{}
	if err := json.Unmarshal([]byte(tools[0].Description), &report); err != nil {
		t.Fatal(err)
	}
	if report["dependency"] != "its dependency" || report["library"] != "its library" || report["left"] != "" {
		t.Errorf("the server did not run from its package, or a file of its launch is left in its folder: %v", report)
	}
	for _, change := range []string{"program", "beside", "mode"} {
		if report[change] == "done" || report[change] == "" {
			t.Errorf("the server's change of its package (%s) = %q, want it refused", change, report[change])
		}
	}
}

// npx links a package into its cache from where it is and sets the mode of all its programs before it
// runs one. The package is read-only for the server: npx starts it, the server finds what is installed
// with it, and the package stays as it was.
func TestManagedStdioNpxStartsAPackageItMayNotChange(t *testing.T) {
	requireNpx(t)
	confine.RequireLandlock(t, 0)
	for _, tc := range []struct {
		name string
		// readOnly says that the package is in one of the session's read-only folders.
		readOnly bool
		args     func(pkg string) []string
	}{
		{"outside the session's folder", false, func(pkg string) []string {
			return []string{"--offline", "--yes", "--package", pkg, "mc-installed"}
		}},
		{"its program is an argument too", false, func(pkg string) []string {
			return []string{"--offline", "--yes", "--package=" + pkg, "node", filepath.Join(pkg, "dist", "server.js")}
		}},
		{"in a read-only folder of the session", true, func(pkg string) []string {
			return []string{"--offline", "--yes", "--package=" + pkg, "mc-installed"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			folder, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			data := t.TempDir()
			m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{t.TempDir()}, false))}}
			spec := sessions.LaunchSpec{Program: "npx", Dir: folder, Isolation: sessions.IsolationNative, WaitDelay: time.Second}
			pkg := filepath.Join(data, "tools", "package")
			writeNpxPackage(t, pkg)
			if tc.readOnly {
				hold := func(dir string) *os.File {
					held, err := confine.OpenDirectory(dir)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = held.Close() })
					return held
				}
				// As a session's runner starts a server (companionRunner).
				spec.ConfinementFolder, spec.ConfinementFiles = hold(folder), []*os.File{hold(filepath.Dir(pkg))}
			}
			before := packageFiles(t, pkg)
			spec.Args = tc.args(pkg)
			if err := m.confineLocalServer(&spec); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			client, err := launchManagedStdio(ctx, sessions.NewProcRunner(), spec, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.Initialize(ctx); err != nil {
				t.Fatal(err)
			}
			tools, err := client.ListTools(ctx)
			if err != nil {
				t.Fatal(err)
			}
			checkNpxReport(t, tools)
			if after := packageFiles(t, pkg); !maps.Equal(before, after) {
				t.Errorf("the package changed: %v, want %v", after, before)
			}
		})
	}
}

// The folder a server works on is not the package npx runs, though it may be a package too: the server
// sees its programs as they are now, not as they were when it started.
func TestManagedStdioNpxServerSeesItsDataAsItIs(t *testing.T) {
	requireNpx(t)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, project := filepath.Join(data, "tools", "server"), filepath.Join(data, "tools", "project")
	writeNpxPackage(t, server)
	writeNpxPackage(t, project)
	m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{t.TempDir()}, false))}}
	spec := sessions.LaunchSpec{Program: "npx", Args: []string{"--yes", server, project}, Dir: t.TempDir(), Isolation: sessions.IsolationNative}
	if err := m.confineLocalServer(&spec); err != nil {
		t.Fatal(err)
	}
	var copies []string
	for _, c := range spec.ConfinementMounts.Own {
		copies = append(copies, c.File.Path)
	}
	if want := []string{filepath.Join(server, "dist", "second.js"), filepath.Join(server, "dist", "server.js")}; !slices.Equal(slices.Sorted(slices.Values(copies)), want) {
		t.Fatalf("the server sees copies of %q, want the programs of its own package only: %q", copies, want)
	}
	if !slices.Contains(spec.Confinement.ReadOnly, project) {
		t.Errorf("the server may not read its data in %s", project)
	}
}

func TestManagedStdioNpxCacheStaysOutOfSessionFolder(t *testing.T) {
	requireNpx(t)
	folder, data := t.TempDir(), t.TempDir()
	pkg := filepath.Join(data, "tools", "npx-fixture")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"mc-local-stdio-cache-proof","version":"1.0.0","bin":{"mc-local-stdio-cache-proof":"server.js"}}`
	server := `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const readline = require('node:readline');
const home = process.env.HOME, tmp = process.env.TMPDIR;
fs.writeFileSync(path.join(home, '.mc-cache-proof'), 'private child home');
readline.createInterface({input: process.stdin}).on('line', line => {
  const req = JSON.parse(line);
  if (req.id === undefined) return;
  const result = req.method === 'initialize'
    ? {protocolVersion:'2025-11-25', capabilities:{tools:{}}, serverInfo:{name:'npx-cache-proof',version:'1'}}
    : {tools:[{name:'private_home', description:JSON.stringify({home,tmp}), inputSchema:{type:'object'}}]};
  process.stdout.write(JSON.stringify({jsonrpc:'2.0',id:req.id,result})+'\n');
});
`
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "server.js"), []byte(server), 0o700); err != nil {
		t.Fatal(err)
	}
	m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{t.TempDir()}, false))}}
	spec := sessions.LaunchSpec{Program: "npx", Args: []string{"--offline", "--yes", "--package", pkg, "mc-local-stdio-cache-proof"}, Dir: folder, Isolation: sessions.IsolationNative, WaitDelay: time.Second}
	spec.Confinement = m.eng.sessionsMod.ConfinementPolicy([]string{folder}, []string{pkg})
	if err := m.confineLocalServer(&spec); err != nil {
		t.Fatal(err)
	}
	if spec.Confinement == nil {
		t.Fatal("the real npx fixture must use the engine's confinement policy")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := launchManagedStdio(ctx, sessions.NewProcRunner(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("actual npx stdio initialization: %v", err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil || len(tools) != 1 {
		t.Fatalf("actual npx stdio tools: %v", err)
	}
	var dirs struct{ Home, Tmp string }
	if err := json.Unmarshal([]byte(tools[0].Description), &dirs); err != nil {
		t.Fatal(err)
	}
	if dirs.Home == "" || dirs.Home == folder || dirs.Home != dirs.Tmp {
		t.Fatal("MCP child did not receive its private home and scratch directory")
	}
	if _, err := os.Stat(filepath.Join(dirs.Home, ".npm", "_npx")); err != nil {
		t.Fatalf("npx did not create its cache in the private home: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirs.Home, ".mc-cache-proof")); err != nil {
		t.Fatal("stdio fixture did not run in the private home")
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 0 {
		t.Fatalf("npx polluted the session folder: %v (entries %d)", err, len(entries))
	}
	client.Close()
	deadline := time.Now().Add(testHangBound)
	for {
		_, err := os.Stat(dirs.Home)
		if os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stopping the MCP child retained its private cache directory")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
