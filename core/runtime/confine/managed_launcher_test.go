// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func managedRelease(t *testing.T, toolsRoot, driver, release string) string {
	t.Helper()
	dir := filepath.Join(toolsRoot, driver, release)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func stubCursorProbe(t *testing.T, accept func(flags []string) bool) {
	t.Helper()
	prev := probeCursorNodeFlags
	probeCursorNodeFlags = func(_ int, _ string, flags, _ []string) bool {
		return accept(flags)
	}
	t.Cleanup(func() { probeCursorNodeFlags = prev })
}

func stubNonGlibc(t *testing.T, nonGlibc bool) {
	t.Helper()
	prev := hostNonGlibcLinux
	hostNonGlibcLinux = func() bool { return nonGlibc }
	t.Cleanup(func() { hostNonGlibcLinux = prev })
}

func TestResolveManagedLauncherUnwrapsNativeBinaryWrapperAndStaging(t *testing.T) {
	for _, release := range []string{"3.1.1-linux-x64", ".staging.3.1.1-linux-x64.abcd1234"} {
		t.Run(release, func(t *testing.T) {
			toolsRoot := t.TempDir()
			relDir := managedRelease(t, toolsRoot, "mistral-vibe", release)
			binPath := filepath.Join(relDir, "bin", "vibe-acp")
			target := filepath.Join(relDir, "lib", "vibe-acp", "vibe-acp")
			if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/vibe-acp/vibe-acp\" \"$@\"\n"
			if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("\x7fELFbinary"), 0o755); err != nil {
				t.Fatal(err)
			}
			env := []string{"HOME=/tmp/h"}
			res, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, env, ManagedLauncherOptions{
				ManagedToolsRoot: toolsRoot,
				RefuseOnMismatch: true,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer res.Close()
			if res.Program != target {
				t.Fatalf("program = %q, want %q", res.Program, target)
			}
			if res.ExecFD < 0 {
				t.Fatalf("ExecFD = %d, want held descriptor >= 0", res.ExecFD)
			}
			if !slices.Equal(res.Argv, []string{target, "--version"}) {
				t.Fatalf("argv = %q, want [%q --version]", res.Argv, target)
			}
			if !slices.Equal(res.Env, env) {
				t.Fatalf("env = %q, want %q", res.Env, env)
			}
			if res.Mismatch != nil {
				t.Fatalf("unexpected mismatch: %+v", res.Mismatch)
			}
		})
	}
}

// Antigravity's ACP server starts a second program for every session and looks for it beside
// its own name, which is /dev/fd/<n> when it is started through a descriptor. It is told
// where that program is, in the release it was itself judged in.
func TestResolveManagedLauncherNamesAntigravitysSecondProgram(t *testing.T) {
	const name = "agy_acp_server.par"
	for _, tc := range []struct {
		label  string
		place  func(t *testing.T, harness string)
		env    []string
		wantIn bool
	}{
		{"beside the server", func(t *testing.T, harness string) {
			if err := os.WriteFile(harness, []byte("\x7fELFharness"), 0o575); err != nil {
				t.Fatal(err)
			}
		}, nil, true},
		{"never another one", func(t *testing.T, harness string) {
			if err := os.WriteFile(harness, []byte("\x7fELFharness"), 0o575); err != nil {
				t.Fatal(err)
			}
		}, []string{"ANTIGRAVITY_HARNESS_PATH=/tmp/other"}, true},
		{"absent", func(*testing.T, string) {}, nil, false},
		{"a link", func(t *testing.T, harness string) {
			if err := os.Symlink("/bin/sh", harness); err != nil {
				t.Fatal(err)
			}
		}, nil, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			toolsRoot := t.TempDir()
			relDir := managedRelease(t, toolsRoot, "antigravity", "1.5.0-linux-x86_64")
			binPath := filepath.Join(relDir, "bin", name)
			libDir := filepath.Join(relDir, "lib", name)
			for _, dir := range []string{filepath.Dir(binPath), libDir} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/" + name + "/" + name + "\" \"$@\"\n"
			if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(libDir, name), []byte("\x7fELFserver"), 0o755); err != nil {
				t.Fatal(err)
			}
			harness := filepath.Join(libDir, "localharness_external")
			tc.place(t, harness)
			res, err := ResolveManagedLauncher(binPath, []string{binPath, "--uid="}, append([]string{"HOME=/tmp/h"}, tc.env...), ManagedLauncherOptions{
				ManagedToolsRoot: toolsRoot,
				RefuseOnMismatch: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer res.Close()
			if res.ExecFD < 0 {
				t.Fatalf("ExecFD = %d, want the server started through its descriptor", res.ExecFD)
			}
			want := ""
			if tc.wantIn {
				want = harness
			}
			if got := envValue(res.Env, "ANTIGRAVITY_HARNESS_PATH"); got != want {
				t.Fatalf("ANTIGRAVITY_HARNESS_PATH = %q, want %q", got, want)
			}
		})
	}
}

func TestResolveManagedLauncherRequiresConfiguredManagedToolsRoot(t *testing.T) {
	stubCursorProbe(t, func([]string) bool { return true })

	makeTree := func(t *testing.T, base string) string {
		t.Helper()
		binPath := filepath.Join(base, "bin", "vibe-acp")
		target := filepath.Join(base, "lib", "vibe-acp", "vibe-acp")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/vibe-acp/vibe-acp\" \"$@\"\n"
		if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("\x7fELFbinary"), 0o755); err != nil {
			t.Fatal(err)
		}
		return binPath
	}

	toolsRoot := t.TempDir()
	outsideWritable := t.TempDir()

	cases := []struct {
		name      string
		toolsRoot string
		binPath   string
	}{
		{
			name:      "empty managed tools root disables unwrapping",
			toolsRoot: "",
			binPath:   makeTree(t, filepath.Join(toolsRoot, "mistral-vibe", "1.0.0")),
		},
		{
			name:      "look-alike tree outside managed tools root is never unwrapped",
			toolsRoot: toolsRoot,
			binPath:   makeTree(t, filepath.Join(outsideWritable, "mistral-vibe", "1.0.0")),
		},
		{
			name:      "dot-prefixed driver under managed tools root is rejected",
			toolsRoot: toolsRoot,
			binPath:   makeTree(t, filepath.Join(toolsRoot, ".hidden", "1.0.0")),
		},
		{
			name:      "wrong depth directly under managed tools root is rejected",
			toolsRoot: toolsRoot,
			binPath:   makeTree(t, toolsRoot),
		},
		{
			name:      "extra nesting under managed tools root is rejected",
			toolsRoot: toolsRoot,
			binPath:   makeTree(t, filepath.Join(toolsRoot, "mistral-vibe", "1.0.0", "nested")),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argv := []string{tc.binPath, "--version"}
			env := []string{"HOME=/tmp/h"}
			res, err := ResolveManagedLauncher(tc.binPath, argv, env, ManagedLauncherOptions{
				ManagedToolsRoot: tc.toolsRoot,
				RefuseOnMismatch: true,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer res.Close()
			if res.Program != tc.binPath || res.ExecFD != -1 || !slices.Equal(res.Argv, argv) || !slices.Equal(res.Env, env) {
				t.Fatalf("expected unchanged launch, got prog=%q fd=%d argv=%q env=%q", res.Program, res.ExecFD, res.Argv, res.Env)
			}
		})
	}
}

func TestResolveManagedLauncherUnwrapsCursorWrapperAndProbesNodeFlags(t *testing.T) {
	toolsRoot := t.TempDir()
	relDir := managedRelease(t, toolsRoot, "cursor", "2026.12.04-3564be9")
	binPath := filepath.Join(relDir, "bin", "agent")
	libDir := filepath.Join(relDir, "lib", "agent")
	scriptPath := filepath.Join(libDir, "cursor-agent")
	nodePath := filepath.Join(libDir, "node")
	indexPath := filepath.Join(libDir, "index.js")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vendorScript := "#!/usr/bin/env bash\nNODE_BIN=\"$SCRIPT_DIR/node\"\nNODE_FLAGS=\"--disable-sigusr1 --use-system-ca\"\nexec -a \"$0\" \"$NODE_BIN\" $NODE_FLAGS \"$SCRIPT_DIR/index.js\" \"$@\"\n"
	if err := os.WriteFile(scriptPath, []byte(vendorScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nodePath, []byte("\x7fELFnode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, []byte("console.log('ok')\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		env       []string
		accept    func([]string) bool
		wantFlags []string
		wantCache string
	}{
		{
			name:      "default flags and home cache",
			env:       []string{"HOME=/home/tester"},
			accept:    func([]string) bool { return true },
			wantFlags: []string{"--disable-sigusr1", "--use-system-ca"},
			wantCache: "/home/tester/.cache/cursor-compile-cache",
		},
		{
			name:      "xdg cache home",
			env:       []string{"HOME=/home/tester", "XDG_CACHE_HOME=/xdg"},
			accept:    func([]string) bool { return true },
			wantFlags: []string{"--disable-sigusr1", "--use-system-ca"},
			wantCache: "/xdg/cursor-compile-cache",
		},
		{
			name:      "existing compile cache preserved",
			env:       []string{"HOME=/home/tester", "NODE_COMPILE_CACHE=/custom"},
			accept:    func([]string) bool { return true },
			wantFlags: []string{"--disable-sigusr1", "--use-system-ca"},
			wantCache: "/custom",
		},
		{
			name:      "allow process inspection omits disable-sigusr1",
			env:       []string{"HOME=/home/tester", "CURSOR_AGENT_ALLOW_PROCESS_INSPECTION=1"},
			accept:    func([]string) bool { return true },
			wantFlags: []string{"--use-system-ca"},
			wantCache: "/home/tester/.cache/cursor-compile-cache",
		},
		{
			name:      "file credential store omits use-system-ca",
			env:       []string{"HOME=/home/tester", "AGENT_CLI_CREDENTIAL_STORE=file"},
			accept:    func([]string) bool { return true },
			wantFlags: []string{"--disable-sigusr1"},
			wantCache: "/home/tester/.cache/cursor-compile-cache",
		},
		{
			name: "node rejecting disable-sigusr1 falls back to use-system-ca",
			env:  []string{"HOME=/home/tester"},
			accept: func(flags []string) bool {
				return !slices.Contains(flags, "--disable-sigusr1")
			},
			wantFlags: []string{"--use-system-ca"},
			wantCache: "/home/tester/.cache/cursor-compile-cache",
		},
		{
			name:      "node rejecting all flags runs bare index.js",
			env:       []string{"HOME=/home/tester"},
			accept:    func([]string) bool { return false },
			wantFlags: nil,
			wantCache: "/home/tester/.cache/cursor-compile-cache",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubCursorProbe(t, tc.accept)
			res, err := ResolveManagedLauncher(binPath, []string{binPath, "login"}, tc.env, ManagedLauncherOptions{
				ManagedToolsRoot: toolsRoot,
				RefuseOnMismatch: true,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer res.Close()
			if res.Program != nodePath || res.ExecFD < 0 {
				t.Fatalf("program = %q fd = %d, want %q and fd >= 0", res.Program, res.ExecFD, nodePath)
			}
			wantArgv := append([]string{scriptPath}, tc.wantFlags...)
			wantArgv = append(wantArgv, indexPath, "login")
			if !slices.Equal(res.Argv, wantArgv) {
				t.Fatalf("argv = %q, want %q", res.Argv, wantArgv)
			}
			if got := envValue(res.Env, "CURSOR_INVOKED_AS"); got != "cursor-agent" {
				t.Fatalf("CURSOR_INVOKED_AS = %q, want cursor-agent", got)
			}
			if got := envValue(res.Env, "NODE_COMPILE_CACHE"); got != tc.wantCache {
				t.Fatalf("NODE_COMPILE_CACHE = %q, want %q", got, tc.wantCache)
			}
		})
	}
}

func TestResolveManagedLauncherRefusesSymlinksTraversalAndArbitraryScripts(t *testing.T) {
	stubCursorProbe(t, func([]string) bool { return true })
	stubNonGlibc(t, false)

	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside")
	if err := os.WriteFile(outside, []byte("\x7fELFoutside"), 0o755); err != nil {
		t.Fatal(err)
	}

	checkUnchanged := func(t *testing.T, toolsRoot, program string) {
		t.Helper()
		argv := []string{program, "--version"}
		env := []string{"HOME=/tmp/h"}
		res, err := ResolveManagedLauncher(program, argv, env, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: true,
		})
		if err != nil {
			t.Fatalf("expected unchanged refusal without mismatch error, got err=%v", err)
		}
		defer res.Close()
		if res.Program != program || res.ExecFD != -1 || !slices.Equal(res.Argv, argv) || !slices.Equal(res.Env, env) {
			t.Fatalf("expected unchanged launch, got prog=%q fd=%d argv=%q env=%q", res.Program, res.ExecFD, res.Argv, res.Env)
		}
	}

	t.Run("parent traversal in wrapper with real outside sibling", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(relDir, "lib", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Place a real executable at lib/other so only the wrapper path guard rejects ../other.
		if err := os.WriteFile(filepath.Join(relDir, "lib", "other"), []byte("\x7fELFother"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/../other\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("in-tree non-canonical relative path sub/../tool is rejected", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(relDir, "lib", "tool", "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(relDir, "lib", "tool", "tool"), []byte("\x7fELFtool"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/sub/../tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("leading slash in wrapper is rejected", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(relDir, "lib", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(relDir, "lib", "tool", "tool"), []byte("\x7fELFtool"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool//tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked bin program pointing to another valid tree is rejected", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		outsideRel := filepath.Join(t.TempDir(), "other")
		outsideBin := filepath.Join(outsideRel, "bin", "tool")
		outsideTarget := filepath.Join(outsideRel, "lib", "tool", "tool")
		for _, d := range []string{filepath.Dir(outsideBin), filepath.Dir(outsideTarget), filepath.Join(relDir, "bin"), filepath.Join(relDir, "lib", "tool")} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/tool\" \"$@\"\n"
		if err := os.WriteFile(outsideBin, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outsideTarget, []byte("\x7fELFoutside"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(relDir, "lib", "tool", "tool"), []byte("\x7fELFinside"), 0o755); err != nil {
			t.Fatal(err)
		}
		binPath := filepath.Join(relDir, "bin", "tool")
		if err := os.Symlink(outsideBin, binPath); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked lib directory is rejected for native wrapper", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		targetDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(targetDir, "tool"), []byte("\x7fELF"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(relDir, "lib"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(targetDir, filepath.Join(relDir, "lib", "tool")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked lib directory is rejected for qwen launcher", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "qwen-code", "0.28.4")
		binPath := filepath.Join(relDir, "bin", "qwen")
		targetDir := t.TempDir()
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(relDir, "lib"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(targetDir, filepath.Join(relDir, "lib", "qwen")); err != nil {
			t.Fatal(err)
		}
		launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
			"'use strict';\n" +
			"// qwen on the Node.js installed with it (Olivares AI).\n" +
			"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
			"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/qwen/node_modules/@qwen-code/qwen-code/cli-entry.js\");\n" +
			"require('node:module').runMain();\n"
		if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked intermediate directory under lib is rejected", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		libDir := filepath.Join(relDir, "lib", "tool")
		escapedDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(escapedDir, "tool"), []byte("\x7fELFescaped"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(escapedDir, filepath.Join(libDir, "sub")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/sub/tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked intermediate directory in copilot node_modules is rejected", func(t *testing.T) {
		var nodeArch string
		switch runtime.GOARCH {
		case "amd64":
			nodeArch = "x64"
		case "arm64":
			nodeArch = "arm64"
		default:
			t.Skipf("unsupported GOARCH %s", runtime.GOARCH)
		}
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "github-copilot", "1.0.115")
		binPath := filepath.Join(relDir, "bin", "copilot")
		libDir := filepath.Join(relDir, "lib", "copilot")
		escapedScope := t.TempDir()
		escapedLoader := filepath.Join(escapedScope, "copilot", "npm-loader.js")
		escapedNative := filepath.Join(escapedScope, "copilot-linux-"+nodeArch, "copilot")
		for _, d := range []string{filepath.Dir(binPath), filepath.Join(libDir, "node_modules"), filepath.Dir(escapedLoader), filepath.Dir(escapedNative)} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(escapedScope, filepath.Join(libDir, "node_modules", "@github")); err != nil {
			t.Fatal(err)
		}
		launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
			"'use strict';\n" +
			"// copilot on the Node.js installed with it (Olivares AI).\n" +
			"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
			"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
			"require('node:module').runMain();\n"
		if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(escapedLoader, []byte("import.meta.resolve(`@github/copilot-${r}-${process.arch}`)\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(escapedNative, []byte("\x7fELFcopilot"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("symlinked target binary", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		libDir := filepath.Join(relDir, "lib", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(libDir, "tool")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("arbitrary shell script", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		libDir := filepath.Join(relDir, "lib", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "tool"), []byte("\x7fELF"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho hi\nexec \"$(dirname \"$0\")/../lib/tool/tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("non-executable target", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "tool", "1.0.0")
		binPath := filepath.Join(relDir, "bin", "tool")
		libDir := filepath.Join(relDir, "lib", "tool")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "tool"), []byte("\x7fELF"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/tool\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})

	t.Run("cursor with symlinked node binary", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "cursor", "2026.12.04")
		binPath := filepath.Join(relDir, "bin", "agent")
		libDir := filepath.Join(relDir, "lib", "agent")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "cursor-agent"), []byte("#!/usr/bin/env bash\nexec -a \"$0\" \"$NODE_BIN\" \"$SCRIPT_DIR/index.js\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(libDir, "node")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "index.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		checkUnchanged(t, toolsRoot, binPath)
	})
}

func TestResolveManagedLauncherVendorDriftWarnsOrRefuses(t *testing.T) {
	stubCursorProbe(t, func([]string) bool { return true })
	stubNonGlibc(t, false)

	t.Run("drifted cursor-agent script", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "cursor", "2026.12.04-3564be9")
		binPath := filepath.Join(relDir, "bin", "agent")
		libDir := filepath.Join(relDir, "lib", "agent")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "cursor-agent"), []byte("#!/usr/bin/env bash\necho drifted-launcher\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "node"), []byte("\x7fELFnode"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "index.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Enforcing SELinux: must refuse with actionable ManagedLauncherMismatchError.
		res, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: true,
		})
		var mismatch *ManagedLauncherMismatchError
		if !errors.As(err, &mismatch) {
			res.Close()
			t.Fatalf("enforcing error = %v, want *ManagedLauncherMismatchError", err)
		}
		defer res.Close()
		if mismatch.Tool != "Cursor CLI" || mismatch.Script != "cursor-agent" {
			t.Fatalf("mismatch = %+v, want Cursor CLI / cursor-agent", mismatch)
		}
		msg := mismatch.Error()
		if !strings.Contains(msg, "Cursor CLI") || !strings.Contains(msg, "cursor-agent") || !strings.Contains(msg, "Update Olivares AI or reinstall the tool") {
			t.Fatalf("mismatch error not actionable: %q", msg)
		}
		if len(msg) > 240 || strings.Contains(msg, toolsRoot) {
			t.Fatalf("mismatch error leaks raw path or exceeds 240 bytes (%d): %q", len(msg), msg)
		}

		// Non-SELinux: falls back to vendor launcher AND reports Mismatch so engine logs one warning.
		fallback, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: false,
		})
		if err != nil {
			t.Fatalf("non-SELinux error = %v, want nil fallback", err)
		}
		defer fallback.Close()
		if fallback.Program != binPath || fallback.ExecFD != -1 {
			t.Fatalf("fallback = (%q, fd=%d), want (%q, fd=-1)", fallback.Program, fallback.ExecFD, binPath)
		}
		if fallback.Mismatch == nil || fallback.Mismatch.Tool != "Cursor CLI" || fallback.Mismatch.Script != "cursor-agent" {
			t.Fatalf("fallback.Mismatch = %+v, want Cursor CLI / cursor-agent", fallback.Mismatch)
		}
	})

	t.Run("drifted copilot npm-loader.js", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "github-copilot", "1.0.115")
		binPath := filepath.Join(relDir, "bin", "copilot")
		loaderPath := filepath.Join(relDir, "lib", "copilot", "node_modules", "@github", "copilot", "npm-loader.js")
		for _, d := range []string{filepath.Dir(binPath), filepath.Dir(loaderPath)} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
			"'use strict';\n" +
			"// copilot on the Node.js installed with it (Olivares AI).\n" +
			"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
			"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
			"require('node:module').runMain();\n"
		if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(loaderPath, []byte("console.log('changed loader format')\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res, err := ResolveManagedLauncher(binPath, []string{binPath, "login"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: true,
		})
		var mismatch *ManagedLauncherMismatchError
		if !errors.As(err, &mismatch) {
			res.Close()
			t.Fatalf("enforcing error = %v, want *ManagedLauncherMismatchError", err)
		}
		defer res.Close()
		if mismatch.Tool != "GitHub Copilot" || mismatch.Script != "npm-loader.js" {
			t.Fatalf("mismatch = %+v, want GitHub Copilot / npm-loader.js", mismatch)
		}

		fallback, err := ResolveManagedLauncher(binPath, []string{binPath, "login"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: false,
		})
		if err != nil {
			t.Fatalf("non-SELinux error = %v, want nil", err)
		}
		defer fallback.Close()
		if fallback.Program != binPath || fallback.ExecFD != -1 {
			t.Fatalf("fallback = (%q, fd=%d), want unchanged", fallback.Program, fallback.ExecFD)
		}
		if fallback.Mismatch == nil || fallback.Mismatch.Tool != "GitHub Copilot" || fallback.Mismatch.Script != "npm-loader.js" {
			t.Fatalf("fallback.Mismatch = %+v, want GitHub Copilot / npm-loader.js", fallback.Mismatch)
		}
	})
}

func TestResolveManagedLauncherUnwrapsCopilotNPMLoaderWithParity(t *testing.T) {
	var nodeArch string
	switch runtime.GOARCH {
	case "amd64":
		nodeArch = "x64"
	case "arm64":
		nodeArch = "arm64"
	default:
		t.Skipf("unsupported GOARCH %s", runtime.GOARCH)
	}
	stubNonGlibc(t, false)

	toolsRoot := t.TempDir()
	relDir := managedRelease(t, toolsRoot, "github-copilot", "1.0.115")
	binPath := filepath.Join(relDir, "bin", "copilot")
	libDir := filepath.Join(relDir, "lib", "copilot")
	loaderPath := filepath.Join(libDir, "node_modules", "@github", "copilot", "npm-loader.js")
	glibcNative := filepath.Join(libDir, "node_modules", "@github", "copilot-linux-"+nodeArch, "copilot")
	muslNative := filepath.Join(libDir, "node_modules", "@github", "copilot-linuxmusl-"+nodeArch, "copilot")
	for _, dir := range []string{filepath.Dir(binPath), filepath.Dir(loaderPath), filepath.Dir(glibcNative), filepath.Dir(muslNative)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0/bin/node\n" +
		"'use strict';\n" +
		"// copilot on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
		"require('node:module').runMain();\n"
	if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loaderPath, []byte("import.meta.resolve(`@github/copilot-${r}-${process.arch}`)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(glibcNative, []byte("\x7fELFcopilot-glibc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(muslNative, []byte("\x7fELFcopilot-musl"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name           string
		nonGlibc       bool
		env            []string
		wantNative     string
		wantPkgCache   string
		wantAutoUpdate string
	}{
		{
			name:           "glibc host selects linux package and normalizes PATH",
			nonGlibc:       false,
			env:            []string{"HOME=/tmp/h", "TMPDIR=/tmp/s-123", "PATH=/custom/bin:/usr/bin:/bin"},
			wantNative:     glibcNative,
			wantPkgCache:   "/tmp/s-123/copilot-cache",
			wantAutoUpdate: "false",
		},
		{
			name:           "musl host prefers linuxmusl package",
			nonGlibc:       true,
			env:            []string{"HOME=/tmp/h", "TMPDIR=/tmp/s-123", "PATH=/custom/bin"},
			wantNative:     muslNative,
			wantPkgCache:   "/tmp/s-123/copilot-cache",
			wantAutoUpdate: "false",
		},
		{
			name:           "preserves explicit cache and auto-update settings",
			nonGlibc:       false,
			env:            []string{"HOME=/tmp/h", "TMPDIR=/tmp/s-123", "COPILOT_PKG_CACHE_HOME=/custom/cache", "COPILOT_AUTO_UPDATE=true"},
			wantNative:     glibcNative,
			wantPkgCache:   "/custom/cache",
			wantAutoUpdate: "true",
		},
		{
			name:           "without TMPDIR leaves cache unset and disables auto-update",
			nonGlibc:       false,
			env:            []string{"HOME=/tmp/h"},
			wantNative:     glibcNative,
			wantPkgCache:   "",
			wantAutoUpdate: "false",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubNonGlibc(t, tc.nonGlibc)
			res, err := ResolveManagedLauncher(binPath, []string{binPath, "login", "--device-code"}, tc.env, ManagedLauncherOptions{
				ManagedToolsRoot: toolsRoot,
				RefuseOnMismatch: true,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer res.Close()
			if res.Program != tc.wantNative || res.ExecFD < 0 {
				t.Fatalf("program = %q fd = %d, want %q and fd >= 0", res.Program, res.ExecFD, tc.wantNative)
			}
			if !slices.Equal(res.Argv, []string{tc.wantNative, "login", "--device-code"}) {
				t.Fatalf("argv = %q, want [%q login --device-code]", res.Argv, tc.wantNative)
			}
			if got := envValue(res.Env, "PATH"); got != copilotNPMPath {
				t.Fatalf("PATH = %q, want %q", got, copilotNPMPath)
			}
			if got := envValue(res.Env, "COPILOT_PKG_CACHE_HOME"); got != tc.wantPkgCache {
				t.Fatalf("COPILOT_PKG_CACHE_HOME = %q, want %q", got, tc.wantPkgCache)
			}
			if got := envValue(res.Env, "COPILOT_AUTO_UPDATE"); got != tc.wantAutoUpdate {
				t.Fatalf("COPILOT_AUTO_UPDATE = %q, want %q", got, tc.wantAutoUpdate)
			}
		})
	}

	// Verify glibc host does NOT fall back to linuxmusl when linux package is absent (matches npm-loader.js).
	if err := os.Remove(glibcNative); err != nil {
		t.Fatal(err)
	}
	stubNonGlibc(t, false)
	res, err := ResolveManagedLauncher(binPath, []string{binPath, "login"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
		ManagedToolsRoot: toolsRoot,
		RefuseOnMismatch: true,
	})
	var mismatch *ManagedLauncherMismatchError
	if !errors.As(err, &mismatch) {
		res.Close()
		t.Fatalf("glibc host without linux binary: err = %v, prog = %q; want mismatch refusal", err, res.Program)
	}
	defer res.Close()
}

func TestResolveManagedLauncherDisablesQwenCodeRelaunch(t *testing.T) {
	toolsRoot := t.TempDir()
	relDir := managedRelease(t, toolsRoot, "qwen-code", "0.28.4")
	binPath := filepath.Join(relDir, "bin", "qwen")
	libDir := filepath.Join(relDir, "lib", "qwen")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
		"'use strict';\n" +
		"// qwen on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/qwen/node_modules/@qwen-code/qwen-code/cli-entry.js\");\n" +
		"require('node:module').runMain();\n"
	if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := ResolveManagedLauncher(binPath, []string{binPath, "--acp"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
		ManagedToolsRoot: toolsRoot,
		RefuseOnMismatch: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer res.Close()
	if res.Program != binPath || res.ExecFD != -1 || !slices.Equal(res.Argv, []string{binPath, "--acp"}) {
		t.Fatalf("resolved = (%q, fd=%d, %q), want (%q, fd=-1, [%q --acp])", res.Program, res.ExecFD, res.Argv, binPath, binPath)
	}
	if got := envValue(res.Env, "QWEN_CODE_NO_RELAUNCH"); got != "true" {
		t.Fatalf("QWEN_CODE_NO_RELAUNCH = %q, want true", got)
	}

	resExplicit, err := ResolveManagedLauncher(binPath, []string{binPath, "--acp"}, []string{"HOME=/tmp/h", "QWEN_CODE_NO_RELAUNCH=false"}, ManagedLauncherOptions{
		ManagedToolsRoot: toolsRoot,
		RefuseOnMismatch: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resExplicit.Close()
	if got := envValue(resExplicit.Env, "QWEN_CODE_NO_RELAUNCH"); got != "false" {
		t.Fatalf("explicit QWEN_CODE_NO_RELAUNCH = %q, want false", got)
	}
}

func TestParseManagedWrappersRejectTraversalAndNonCanonicalPaths(t *testing.T) {
	badRel := []string{
		"",
		".",
		"..",
		"../other",
		"sub/../tool",
		"/tool",
		"//tool",
		"sub/./tool",
		"tool/",
	}
	for _, rel := range badRel {
		execScript := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/tool/" + rel + "\" \"$@\"\n"
		if got, ok := parseManagedExecWrapper("tool", execScript); ok {
			t.Errorf("parseManagedExecWrapper accepted %q as %q", rel, got)
		}
		npmScript := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
			"'use strict';\n" +
			"// copilot on the Node.js installed with it (Olivares AI).\n" +
			"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
			"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/" + rel + "\");\n" +
			"require('node:module').runMain();\n"
		if got, ok := parseManagedNPMLauncher("copilot", npmScript); ok {
			t.Errorf("parseManagedNPMLauncher accepted %q as %q", rel, got)
		}
	}
}

// Each guard of a vendor launcher's format is the only check for the input it names: a
// cursor-agent whose body still runs the bundled node but whose interpreter changed, and a
// Copilot npm-loader.js that changed while its native binary is still in place. Both refuse
// where SELinux enforces, with the reason of that guard.
func TestResolveManagedLauncherVendorDriftEachGuardAlone(t *testing.T) {
	stubCursorProbe(t, func([]string) bool { return true })
	stubNonGlibc(t, false)

	t.Run("cursor-agent interpreter changed, body intact", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "cursor", "2026.12.10-bbb5732")
		binPath := filepath.Join(relDir, "bin", "agent")
		libDir := filepath.Join(relDir, "lib", "agent")
		for _, d := range []string{filepath.Dir(binPath), libDir} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		files := map[string]string{
			binPath:                               "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n",
			filepath.Join(libDir, "cursor-agent"): "#!/bin/bash\nexec -a \"$0\" \"$NODE_BIN\" \"$SCRIPT_DIR/index.js\" \"$@\"\n",
			filepath.Join(libDir, "node"):         "\x7fELFnode",
		}
		for p, body := range files {
			if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(libDir, "index.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: true,
		})
		var mismatch *ManagedLauncherMismatchError
		if !errors.As(err, &mismatch) || mismatch.Script != "cursor-agent" || !strings.Contains(mismatch.Reason, "shebang") {
			res.Close()
			t.Fatalf("err = %v, want a cursor-agent mismatch for its changed interpreter", err)
		}
		defer res.Close()
	})

	t.Run("copilot npm-loader.js changed, native binary present", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := managedRelease(t, toolsRoot, "github-copilot", "1.0.115")
		binPath := filepath.Join(relDir, "bin", "copilot")
		libDir := filepath.Join(relDir, "lib", "copilot")
		loaderPath := filepath.Join(libDir, "node_modules", "@github", "copilot", "npm-loader.js")
		candidates, ok := copilotPackageCandidates(false, runtime.GOARCH)
		if !ok {
			t.Skipf("no Copilot native package for %s", runtime.GOARCH)
		}
		native := filepath.Join(libDir, "node_modules", "@github", candidates[0], "copilot")
		for _, d := range []string{filepath.Dir(binPath), filepath.Dir(loaderPath), filepath.Dir(native)} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		launcher := "#!/var/lib/olivares/tools/.nodejs/24.23.0-linux-x64/node\n" +
			"'use strict';\n" +
			"// copilot on the Node.js installed with it (Olivares AI).\n" +
			"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
			"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
			"require('node:module').runMain();\n"
		if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(loaderPath, []byte("import('./index.js')\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(native, []byte("\x7fELFcopilot"), 0o755); err != nil {
			t.Fatal(err)
		}
		res, err := ResolveManagedLauncher(binPath, []string{binPath, "login"}, []string{"HOME=/tmp/h"}, ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
			RefuseOnMismatch: true,
		})
		var mismatch *ManagedLauncherMismatchError
		if !errors.As(err, &mismatch) || mismatch.Script != "npm-loader.js" || !strings.Contains(mismatch.Reason, "platform loader") {
			res.Close()
			t.Fatalf("err = %v, want an npm-loader.js mismatch for its changed loader", err)
		}
		defer res.Close()
	})
}
