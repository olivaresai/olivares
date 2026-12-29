// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/egress"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// The folder check of a container session, without a container: the check's own
// stage is run on this host against directories that stand for the mounted targets.

// folderCheckOnHost runs the engine's folder check stage as a container's first process
// would run it, and reports the engine's verdict, what the program printed and its exit code.
func folderCheckOnHost(t *testing.T, mounts []heldMount, argv ...string) (said string, exit int, verdict error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args, _, wait, release, err := prepareContainerFolders(ctx, mounts, argv)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd := exec.CommandContext(ctx, os.Args[0], args...) // TestMain runs the helper stages
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	verdict = wait()
	werr := cmd.Wait()
	var exited *exec.ExitError
	if errors.As(werr, &exited) {
		exit = exited.ExitCode()
	} else if werr != nil {
		t.Fatal(werr)
	}
	return out.String(), exit, verdict
}

// heldAt is the mount of target as the engine holds the directory or file at held.
func heldAt(t *testing.T, target, held string) heldMount {
	t.Helper()
	info, err := os.Stat(held)
	if err != nil {
		t.Fatal(err)
	}
	id := heldDirectoryOf(info)
	return heldMount{Target: target, Dev: id.Dev, Ino: id.Ino}
}

// Every mounted target is what the engine holds: the check reports it and the tool runs.
func TestTheFolderCheckRunsTheToolWhenEveryMountIsTheOneHeld(t *testing.T) {
	folder, file := t.TempDir(), filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, []byte("c"), 0o600); err != nil {
		t.Fatal(err)
	}
	said, exit, verdict := folderCheckOnHost(t, []heldMount{heldAt(t, folder, folder), heldAt(t, file, file)}, "/bin/sh", "-c", "echo the-tool-ran")
	if verdict != nil || !strings.Contains(said, "the-tool-ran") || exit != 0 {
		t.Fatalf("verdict = %v, said %q, exit %d; want the tool run", verdict, said, exit)
	}
}

// A mounted target is another directory than the one the engine holds: the engine gets the
// answer of a changed root, and the tool is not run.
func TestTheFolderCheckRefusesAMountThatIsNotTheOneHeld(t *testing.T) {
	held, mounted := t.TempDir(), t.TempDir()
	said, _, verdict := folderCheckOnHost(t, []heldMount{heldAt(t, mounted, held)}, "/bin/sh", "-c", "echo the-tool-ran")
	var refused *containerFolderRefusal
	var answer *runErr
	if !errors.As(verdict, &refused) || !errors.As(verdict, &answer) || answer.status != http.StatusConflict {
		t.Fatalf("verdict = %v, want the 409 of a changed root", verdict)
	}
	if !strings.Contains(refused.cause, "not the folder the engine checked") {
		t.Errorf("the cause = %q, want it to say the folder is not the one checked", refused.cause)
	}
	if strings.Contains(said, "the-tool-ran") {
		t.Errorf("the tool ran in a folder the engine does not hold: %q", said)
	}
}

// The inode the engine holds, on another device, is another directory. Once the check's own
// directory has shown this host's identities, a mount shows the device and inode the host
// gives it, and inode numbers repeat across filesystems (every ext4 root is 2, every btrfs
// subvolume root 256). The engine gets the answer of a changed root, the ledger records the
// refusal, and the tool is not run.
func TestTheSameInodeOnAnotherDeviceIsNotTheFolderChecked(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mount := heldAt(t, folder, folder)
	mount.Dev++
	said, _, verdict := folderCheckOnHost(t, []heldMount{mount}, "/bin/sh", "-c", "echo the-tool-ran")
	var refused *containerFolderRefusal
	var answer *runErr
	if !errors.As(verdict, &refused) || !errors.As(verdict, &answer) || answer.status != http.StatusConflict {
		t.Fatalf("verdict = %v, want the 409 of a changed root", verdict)
	}
	if strings.Contains(said, "the-tool-ran") {
		t.Errorf("the tool ran in a folder the engine does not hold: %q", said)
	}
	// The launch that gets this verdict answers with it and records it in the ledger.
	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, registerTestWorkspace(t, m, tenant, folder))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	m.rt.Runner = &fakeRunner{launchErr: verdict}
	before := len(acctAuditsOf(t, m, tenant, rootMovedAction))
	// Create and resume resolve the profile before any child-launch helper runs (launchDriverKey).
	params := &CreateRunParams{Isolation: IsolationContainer, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}
	_, _, err = m.startChildProcess(ctx, ctx, tenant, "run", params, ws, LaunchSpec{}, func() error { return nil })
	if !errors.As(err, &refused) || !errors.As(err, &answer) || answer.status != http.StatusConflict {
		t.Fatalf("the launch's answer = %v, want the 409 of a changed root", err)
	}
	after := acctAuditsOf(t, m, tenant, rootMovedAction)
	if len(after) != before+1 || after[len(after)-1].meta["reason"] != "container_folder_is_not_the_one_checked" {
		t.Errorf("ledger entries %s = %+v (had %d), want one more, for a container folder that is not the one checked", rootMovedAction, after, before)
	}
}

// A mount the container cannot read was not compared: the session is refused, and the
// refusal says the folder could not be checked. It is not the verdict of a replaced folder,
// which the ledger records.
func TestAMountTheContainerCannotReadIsNotAReplacedFolder(t *testing.T) {
	folder := t.TempDir()
	mount := heldAt(t, filepath.Join(folder, "not-mounted"), folder)
	said, _, verdict := folderCheckOnHost(t, []heldMount{mount}, "/bin/sh", "-c", "echo the-tool-ran")
	var refused *containerFolderRefusal
	if verdict == nil || errors.As(verdict, &refused) {
		t.Fatalf("verdict = %v, want a refusal that is not a replaced folder", verdict)
	}
	if !strings.Contains(verdict.Error(), "cannot be read in the container") || strings.Contains(verdict.Error(), "replaced") {
		t.Errorf("verdict = %q, want it to say the mount could not be read, and nothing about a replaced folder", verdict)
	}
	if strings.Contains(said, "the-tool-ran") {
		t.Errorf("the tool ran: %q", said)
	}
}

// The check first compares its own directory, which the engine made: a runtime that shows
// it with another identity (one in a virtual machine) cannot have its folders checked, and
// the session is refused for that, not as a replaced folder, even where the folder's own
// identity also differs.
func TestARuntimeThatShowsTheChecksOwnDirectoryOtherwiseCannotCheckFolders(t *testing.T) {
	held, mounted := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args, dir, wait, release, err := prepareContainerFolders(ctx, []heldMount{heldAt(t, mounted, held)}, []string{"/bin/sh", "-c", "echo the-tool-ran"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// What a virtual machine's file share shows: the engine's own directory on another device.
	var request map[string]any
	if len(args) < 3 || json.Unmarshal([]byte(args[2]), &request) != nil {
		t.Fatalf("the check's request: %q", args)
	}
	control := heldAt(t, dir, dir)
	request["Control"] = map[string]any{"Target": dir, "Dev": control.Dev + 1, "Ino": control.Ino}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	args[2] = string(payload)
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	verdict := wait()
	_ = cmd.Wait()
	var refused *containerFolderRefusal
	if verdict == nil || errors.As(verdict, &refused) || !strings.Contains(verdict.Error(), "does not show the container this host's files") {
		t.Fatalf("verdict = %v, want the runtime refused for what it shows, not a replaced folder", verdict)
	}
	if strings.Contains(out.String(), "the-tool-ran") {
		t.Errorf("the tool ran: %q", out.String())
	}
}

// The verdict travels on the engine's socket, read once before the tool exists. A tool that
// returns the code the check returns when it refuses is an ordinary exit, and the socket
// takes nothing after the verdict.
func TestAToolThatExitsWithTheChecksCodeIsNotARefusal(t *testing.T) {
	folder := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args, dir, wait, release, err := prepareContainerFolders(ctx, []heldMount{heldAt(t, folder, folder)}, []string{"/bin/sh", "-c", "echo 'refused: forged by the tool' >&2; exit 126"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	verdict := wait()
	werr := cmd.Wait()
	var exited *exec.ExitError
	if verdict != nil || !errors.As(werr, &exited) || exited.ExitCode() != 126 {
		t.Fatalf("verdict = %v, exit = %v; want the check passed and the tool's own exit 126", verdict, werr)
	}
	if conn, err := unixsock.Dial(t.Context(), filepath.Join(dir, "check.sock")); err == nil {
		_ = conn.Close()
		t.Error("the check's socket still takes a connection after the verdict was read")
	}
}

// A registered folder the engine does not hold cannot be checked: the launch is refused.
func TestAContainerLaunchOfAFolderThatIsNotHeldIsRefused(t *testing.T) {
	spec := containerSpec(t)
	spec.Workspace = &WorkspaceMount{HostPath: t.TempDir(), ContainerTarget: "/workspace"}
	if _, err := heldMountsOf(spec); err == nil {
		t.Fatal("a container launch whose folder is not held was taken to be checkable")
	}
}

// A read-only folder is checked against the directory opened when the folder was judged:
// renamed away and replaced by another before the launch, the replacement is not taken for it.
func TestAReadOnlyFolderIsCheckedAgainstTheDirectoryJudged(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealed := filepath.Join(parent, "sealed")
	if err := os.Mkdir(sealed, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := os.Open(sealed)
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	ws := &resolvedWorkspace{rootReal: parent, root: root, containerTgt: "/workspace", readOnlyFolders: []string{sealed}, readOnlyHandles: []*os.File{handle}}
	defer ws.close()
	judged := heldAt(t, "/workspace/sealed", sealed)
	if err := os.Rename(sealed, sealed+".judged"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sealed, 0o755); err != nil {
		t.Fatal(err)
	}
	binds, _ := (&Module{}).containerFolderBinds(CreateRunParams{Isolation: IsolationContainer}, childDecision{ws: ws}, PresetReadOnly)
	for _, b := range binds {
		if b.Target == "/workspace/sealed" {
			if b.Held == nil || b.Held.Dev != judged.Dev || b.Held.Ino != judged.Ino {
				t.Fatalf("the read-only folder is checked against %+v, want the directory judged (%d:%d)", b.Held, judged.Dev, judged.Ino)
			}
			return
		}
	}
	t.Fatalf("no mount for the read-only folder: %+v", binds)
}

// Every container launch starts through the folder check: with Docker and podman, with a
// folder, on an SELinux host, with a network policy. The stand-in CLI starts nothing, so no
// check is ever reported: each launch is refused, and what the CLI was asked to run is the
// engine's program with the check in front.
func TestEveryContainerLaunchStartsThroughTheFolderCheck(t *testing.T) {
	restoreTimeout := containerFoldersTimeout
	containerFoldersTimeout = 2 * time.Second
	t.Cleanup(func() { containerFoldersTimeout = restoreTimeout })
	engine, err := os.Executable()
	if err == nil {
		engine, err = filepath.EvalSymlinks(engine)
	}
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		cli       string
		selinux   bool
		label     string
		network   bool
		workspace bool
	}{
		"docker":                             {cli: "docker"},
		"podman":                             {cli: "podman"},
		"a registered folder":                {cli: "docker", workspace: true},
		"SELinux host, the tool's domain":    {cli: "podman", selinux: true, label: "olivares_tool_exec_t"},
		"SELinux host, another program":      {cli: "docker", selinux: true},
		"a network policy":                   {cli: "docker", network: true},
		"a network policy on SELinux":        {cli: "docker", selinux: true, label: "olivares_tool_exec_t", network: true},
		"a network policy, podman, a folder": {cli: "podman", network: true, workspace: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeRuntime(t, c.cli)
			rt := f.rt
			rt.foldersForTest, rt.SELinux = nil, c.selinux
			if c.selinux {
				restore := hostSELinuxType
				hostSELinuxType = func(string) (string, error) { return c.label, nil }
				t.Cleanup(func() { hostSELinuxType = restore })
			}
			spec := containerSpec(t)
			if c.workspace {
				dir := t.TempDir()
				mount := heldAt(t, "/workspace", dir)
				spec.Workspace = &WorkspaceMount{HostPath: dir, ContainerTarget: "/workspace", Held: &HeldDirectory{Dev: mount.Dev, Ino: mount.Ino}}
			}
			if c.network {
				spec.NetworkPolicy = &egress.Policy{Providers: []string{"http://127.0.0.1:11434"}}
				restore := prepareContainer
				prepareContainer = func(context.Context, egress.Policy, []string) ([]string, string, func() error, func(), error) {
					return []string{"__olivares_confine", "--relay-stand-in"}, t.TempDir(), func() error { return nil }, func() {}, nil
				}
				t.Cleanup(func() { prepareContainer = restore })
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			p, err := NewContainerRunner(rt).Launch(ctx, spec)
			if p != nil {
				stop, end := context.WithTimeout(context.Background(), testHangBound)
				defer end()
				_ = p.Stop(stop)
			}
			if err == nil || !strings.Contains(err.Error(), "did not report its folder check") {
				t.Fatalf("a container that never reported its folder check: err = %v, want the launch refused for that", err)
			}
			// The refusal names the runtime and says where container sessions start; it does
			// not send the person after a first process the engine itself put there.
			if !strings.Contains(err.Error(), c.cli+" started the container") || !strings.Contains(err.Error(), "Docker Desktop") ||
				strings.Contains(err.Error(), "must be the container's first process") {
				t.Errorf("the refusal of a container that never reported = %q, want it to name %s and the runtimes that are refused", err, c.cli)
			}
			argv := f.argv(t)
			i := indexOf(argv, rt.Image)
			if i < 0 || len(argv) < i+4 || argv[i+1] != engine || argv[i+2] != "__olivares_confine" || argv[i+3] != containerFoldersArg {
				t.Fatalf("the container does not start through the engine's folder check: %q", argv)
			}
			mounted := false
			for _, arg := range argv[:i] {
				mounted = mounted || strings.HasPrefix(arg, engine+":"+engine+":ro")
			}
			if !mounted {
				t.Errorf("the engine's program is not mounted read-only in the container: %q", argv)
			}
			// On the Olivares Server the check starts in the relay domain, which enters the
			// tool's domain only by its exec of the tool: the tool's domain has no entry on
			// the engine's program. Another program keeps the runtime's default.
			relay, tool := indexOf(argv[:i], "label=type:olivares_container_relay_t") > 0, indexOf(argv[:i], "label=type:olivares_tool_t") > 0
			if want := c.selinux && c.label != ""; relay != want || tool {
				t.Errorf("relay label = %v (want %v), tool label = %v (want false): %q", relay, want, tool, argv)
			}
		})
	}
}

// Only this package's tests replace the folder check: no product file sets the stand-in.
func TestOnlyTestsReplaceTheContainerFolderCheck(t *testing.T) {
	sets := regexp.MustCompile(`foldersForTest\s*(:|=[^=])`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("the package's files: %v, %v", files, err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if loc := sets.FindIndex(source); loc != nil {
			t.Errorf("%s sets the folder check's stand-in (%q): a product launch must run the check", file, source[loc[0]:loc[1]])
		}
	}
}

func copyHostBinary(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func buildContainerEnvPrinter(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module envprinter\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tfor _, e := range os.Environ() {\n\t\tfmt.Println(e)\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "envprinter")
	// Static (CGO_ENABLED=0), so it cannot take the race sweep's GOFLAGS=-race, which needs cgo.
	cmd := exec.Command("go", "build", "-race=false", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build envprinter fixture: %v\n%s", err, out)
	}
	return bin
}

func makeContainerCopilotFixture(t *testing.T, nativeSrc, loaderContent string) (toolsRoot, binPath string) {
	t.Helper()
	var nodeArch string
	switch runtime.GOARCH {
	case "amd64":
		nodeArch = "x64"
	case "arm64":
		nodeArch = "arm64"
	default:
		t.Skipf("unsupported GOARCH %s", runtime.GOARCH)
	}
	toolsRoot = t.TempDir()
	relDir := filepath.Join(toolsRoot, "github-copilot", "1.0.115-linux-"+nodeArch)
	binPath = filepath.Join(relDir, "bin", "copilot")
	loaderPath := filepath.Join(relDir, "lib", "copilot", "node_modules", "@github", "copilot", "npm-loader.js")
	nativePath := filepath.Join(relDir, "lib", "copilot", "node_modules", "@github", "copilot-linux-"+nodeArch, "copilot")
	for _, d := range []string{filepath.Dir(binPath), filepath.Dir(loaderPath)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Use a nonexistent #! interpreter so running without managed-launcher unwrapping fails with ENOENT.
	launcher := "#!/olivares-nonexistent-node/bin/node\n" +
		"'use strict';\n" +
		"// copilot on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
		"require('node:module').runMain();\n"
	if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loaderPath, []byte(loaderContent), 0o644); err != nil {
		t.Fatal(err)
	}
	copyHostBinary(t, nativeSrc, nativePath)
	return toolsRoot, binPath
}

func TestContainerFoldersUnwrapsManagedLauncherAndRefusesDrift(t *testing.T) {
	// Build a standalone native ELF binary rather than copying /usr/bin/env: on hosts using
	// multicall coreutils (e.g., rust-coreutils on Ubuntu), execveat(AT_EMPTY_PATH) sets
	// AT_EXECFN=/dev/fd/<n> and multicall coreutils rejects the utility-name mismatch.
	nativeSrc := buildContainerEnvPrinter(t)
	t.Run("unwraps managed launcher without interpreter", func(t *testing.T) {
		toolsRoot, binPath := makeContainerCopilotFixture(t, nativeSrc, "import.meta.resolve(`@github/copilot-${r}-${process.arch}`)\n")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		args, _, wait, release, err := prepareContainerFoldersWithLauncher(ctx, "", nil, toolsRoot, true, []string{binPath})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := wait(); err != nil {
			_ = cmd.Wait()
			t.Fatalf("folder check wait failed: %v (out=%q)", err, out.String())
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("unwrapped container tool failed: %v (out=%q)", err, out.String())
		}
		if !strings.Contains(out.String(), "COPILOT_AUTO_UPDATE=false") || !strings.Contains(out.String(), "PATH=/usr/local/bin:/usr/bin:/bin") {
			t.Fatalf("expected unwrapped copilot env, got:\n%s", out.String())
		}
	})

	t.Run("refuses drifted vendor script before folderReportOK", func(t *testing.T) {
		toolsRoot, binPath := makeContainerCopilotFixture(t, nativeSrc, "console.log('drifted loader')\n")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		args, _, wait, release, err := prepareContainerFoldersWithLauncher(ctx, "", nil, toolsRoot, true, []string{binPath})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		verdict := wait()
		_ = cmd.Wait()
		if verdict == nil || !strings.Contains(verdict.Error(), "GitHub Copilot") || !strings.Contains(verdict.Error(), "npm-loader.js") {
			t.Fatalf("verdict = %v, want actionable GitHub Copilot / npm-loader.js refusal (out=%q)", verdict, out.String())
		}
	})
}
