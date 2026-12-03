// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// pathToolsHome is a home of the engine's user with a person's toolchains outside the system
// directories, as an agent's shell finds them on its PATH, and the secrets beside them:
//   - Node from nvm (~/.nvm/versions/node/<v>/bin), npm a link into its lib/node_modules;
//   - a tool unpacked under ~/opt/<tool>/bin (/home/<user>/opt on a build host);
//   - ~/.local/bin with a plain program and a pipx tool, a link into its own Python environment;
//   - ~/.cargo/bin with rustup's proxies (hard links to rustup), the toolchains in ~/.rustup;
//   - ~/.ssh, the keyrings in ~/.local/share, Cargo's registry token, a file in the home.
//
// Each tool prints «<name>-ran» and reads what it needs from its own toolchain.
func pathToolsHome(t *testing.T) (home string, path []string) {
	t.Helper()
	home = t.TempDir()
	write := func(rel, body string, mode os.FileMode) string {
		t.Helper()
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(target, rel string) {
		t.Helper()
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	node := ".nvm/versions/node/v24.0.0"
	// node runs a script it is given (npm's CLI, read from lib/node_modules) as sh would.
	write(node+"/bin/node", "#!/bin/sh\nif [ -n \"${1:-}\" ]; then exec /bin/sh \"$1\"; fi\necho node-ran\n", 0o755)
	write(node+"/lib/node_modules/npm/bin/npm-cli.js", "#!/usr/bin/env node\necho npm-ran\n", 0o755)
	link("../lib/node_modules/npm/bin/npm-cli.js", node+"/bin/npm")
	write("opt/tool-1.0/bin/tool", "#!/bin/sh\necho tool-ran\n", 0o755)
	write(".local/bin/uvlike", "#!/bin/sh\necho uvlike-ran\n", 0o755)
	venv := filepath.Join(home, ".local/share/pipx/venvs/pipxtool")
	write(".local/share/pipx/venvs/pipxtool/pyvenv.cfg", "home = /usr/bin\n", 0o644)
	write(".local/share/pipx/venvs/pipxtool/lib/python3.12/site-packages/pipxtool.txt", "pipxtool-ran\n", 0o644)
	write(".local/share/pipx/venvs/pipxtool/bin/python", "#!/bin/sh\ncat \"$(dirname \"$0\")/../lib/python3.12/site-packages/pipxtool.txt\"\n", 0o755)
	write(".local/share/pipx/venvs/pipxtool/bin/pipxtool", "#!"+venv+"/bin/python\n", 0o755)
	link(venv+"/bin/pipxtool", ".local/bin/pipxtool")
	rustup := write(".cargo/bin/rustup", `#!/bin/sh
home="${RUSTUP_HOME:-$HOME/.rustup}"
toolchain=$(sed -n 's/^default_toolchain = "\(.*\)"$/\1/p' "$home/settings.toml")
exec "$home/toolchains/$toolchain/bin/$(basename "$0")" "$@"
`, 0o755)
	for _, proxy := range []string{"cargo", "rustc"} {
		if err := os.Link(rustup, filepath.Join(home, ".cargo/bin", proxy)); err != nil {
			t.Fatal(err)
		}
	}
	write(".rustup/settings.toml", "default_toolchain = \"stable-x86_64-unknown-linux-gnu\"\n", 0o644)
	write(".rustup/toolchains/stable-x86_64-unknown-linux-gnu/bin/cargo", "#!/bin/sh\necho cargo-ran\n", 0o755)
	write(".rustup/toolchains/stable-x86_64-unknown-linux-gnu/bin/rustc", "#!/bin/sh\necho rustc-ran\n", 0o755)
	write(".ssh/id_ed25519", "PRIVATE KEY\n", 0o600)
	write(".local/share/keyrings/login.keyring", "KEYRING\n", 0o600)
	write(".cargo/credentials.toml", "[registry]\ntoken = \"secret\"\n", 0o600)
	write("notes.txt", "the person's notes\n", 0o600)
	path = []string{
		filepath.Join(home, node, "bin"), filepath.Join(home, "opt/tool-1.0/bin"),
		filepath.Join(home, ".local/bin"), filepath.Join(home, ".cargo/bin"),
	}
	return home, path
}

// runWithPath runs script under sh, confined to a folder of its own, with PATH and the engine's
// home set as given, and returns its output and confinement.
func runWithPath(t *testing.T, home string, path []string, script string, args ...string) (string, confine.State) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("RUSTUP_HOME", "")
	folder := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: "/bin/sh", Args: append([]string{"-c", script, "sh"}, args...), Dir: folder, WaitDelay: 2 * time.Second,
		Env:         []EnvVar{{Name: "PATH", Value: strings.Join(append(path, "/usr/bin", "/bin"), ":")}},
		Confinement: &confine.Policy{ReadWrite: []string{folder}},
	})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	if exit, _ := proc.Wait(); exit != 0 {
		t.Fatalf("exit %d:\n%s", exit, out.String())
	}
	state, _ := confinementOf(proc)
	return out.String(), state
}

// A confined agent's shell runs the tools on its PATH that a person installed outside the
// system directories, from each form of PATH a person has: nvm's Node and npm, a tool under
// ~/opt, ~/.local/bin (a program and a pipx tool), and rustup's proxies in ~/.cargo/bin.
func TestAConfinedShellRunsTheToolsOnItsPathOutsideTheSystemDirectories(t *testing.T) {
	confine.RequireLandlock(t, 0)
	home, path := pathToolsHome(t)
	out, _ := runWithPath(t, home, path, `for tool in node npm tool uvlike pipxtool cargo rustc; do
  if got=$("$tool" 2>&1); then echo "ran $tool: $got"; else echo "failed $tool: $got"; fi
done`)
	for _, tool := range []string{"node", "npm", "tool", "uvlike", "pipxtool", "cargo", "rustc"} {
		if !strings.Contains(out, "ran "+tool+": "+tool+"-ran") {
			t.Errorf("%s did not run in the confined shell:\n%s", tool, out)
		}
	}
}

// The grant is the toolchains and nothing else of the home: the keys in ~/.ssh, the keyrings
// beside ~/.local/bin, Cargo's token beside ~/.cargo/bin and the person's files stay
// unreadable, the home cannot be listed, and nothing granted for a tool can be written.
func TestTheToolsOnAConfinedPathLeaveTheHomesSecretsUnreadableAndNothingWritable(t *testing.T) {
	confine.RequireLandlock(t, 0)
	home, path := pathToolsHome(t)
	out, _ := runWithPath(t, home, path, `H="$1"
for f in .ssh/id_ed25519 .local/share/keyrings/login.keyring .cargo/credentials.toml notes.txt; do
  if cat "$H/$f" >/dev/null 2>&1; then echo "read $f"; fi
done
for d in "$H" "$H/.local" "$H/.cargo" "$H/.ssh"; do
  if ls "$d" >/dev/null 2>&1; then echo "listed $d"; fi
done
for d in .nvm/versions/node/v24.0.0/bin .nvm/versions/node/v24.0.0/lib/node_modules opt/tool-1.0/bin .local/bin \
  .local/share/pipx/venvs/pipxtool .cargo/bin .rustup/toolchains/stable-x86_64-unknown-linux-gnu/bin; do
  if touch "$H/$d/written" 2>/dev/null; then echo "wrote $d"; fi
done
if echo x >> "$H/.rustup/settings.toml" 2>/dev/null; then echo "wrote .rustup/settings.toml"; fi
if npm >/dev/null 2>&1; then echo "npm ran"; fi
echo checked`, home)
	if !strings.Contains(out, "npm ran") || !strings.Contains(out, "checked") {
		t.Fatalf("the shell did not run its tools or did not finish:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "read ") || strings.HasPrefix(line, "listed ") || strings.HasPrefix(line, "wrote ") {
			t.Errorf("a confined shell with the person's tools on its PATH %s", line)
		}
	}
}

// A folder on the PATH that is the home, or above it, is never granted, nor the folder a tool
// in ~/.local/bin leads to when that is the home: the launch names each in its confinement and
// the home stays unreadable. The other tools on the PATH still run.
func TestAPathFolderThatIsTheHomeOrAboveItIsRefusedAndNamed(t *testing.T) {
	confine.RequireLandlock(t, 0)
	home, path := pathToolsHome(t)
	if err := os.WriteFile(filepath.Join(home, "home-tool.sh"), []byte("#!/bin/sh\necho home-tool-ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "home-tool.sh"), filepath.Join(home, ".local/bin/home-tool")); err != nil {
		t.Fatal(err)
	}
	above := filepath.Dir(home)
	out, state := runWithPath(t, home, append([]string{home, above}, path...), `H="$1"
if cat "$H/notes.txt" >/dev/null 2>&1; then echo "read notes"; fi
if ls "$H" >/dev/null 2>&1; then echo "listed home"; fi
if ls "$(dirname "$H")" >/dev/null 2>&1; then echo "listed above"; fi
if home-tool >/dev/null 2>&1; then echo "home-tool ran"; fi
if got=$(uvlike 2>&1); then echo "ran uvlike: $got"; fi`, home)
	for _, leak := range []string{"read notes", "listed home", "listed above", "home-tool ran"} {
		if strings.Contains(out, leak) {
			t.Errorf("a PATH that names the home or a folder above it: %s\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "ran uvlike: uvlike-ran") {
		t.Errorf("the other tools on the PATH did not run:\n%s", out)
	}
	for _, want := range []string{home + " (for " + home + ") is the home folder", above + " (for " + above + ") holds the home folder " + home} {
		if !strings.Contains(state.Reason, want) {
			t.Errorf("the confinement does not name the refused folder %q:\n%s", want, state.Reason)
		}
	}
	if !strings.Contains(state.Reason, home+" (for "+filepath.Join(home, ".local/bin/home-tool")+") is the home folder") {
		t.Errorf("the confinement does not name the home a tool in ~/.local/bin leads to:\n%s", state.Reason)
	}
}
