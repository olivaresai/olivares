// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// bigCopy is a copy whose text is larger than Linux takes in one argument (MAX_ARG_STRLEN,
// 128 KiB), as a host with that much in /etc/ssh/ssh_config.d gives every confined child.
func bigCopy(t *testing.T, folder string) (DirCopy, []byte) {
	t.Helper()
	dir := filepath.Join(folder, "ssh_config.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	for i := 0; text.Len() < 200<<10; i++ {
		text.WriteString("Host big-" + strconv.Itoa(i) + "\n  Port 2204\n")
	}
	text.WriteString("# end-of-the-big-copy\n")
	return DirCopy{Path: dir, Files: []FileCopy{{Name: "93-big.conf", Content: text.Bytes()}}}, text.Bytes()
}

// The mount layer travels on a descriptor, never on the command line: no argument of the launch
// holds a byte of what is copied (every account on the host reads a stage's arguments in
// /proc/<pid>/cmdline), and a layer above the kernel's 128 KiB per argument still starts the
// child, which reads the copy whole and does not inherit the layer's descriptor. (On the command
// line the launch failed with E2BIG and every argument carried the copy's text.)
func TestTheMountLayerTravelsOnADescriptorNotTheCommandLine(t *testing.T) {
	folder := t.TempDir()
	c, text := bigCopy(t, folder)
	requireLandlock(t)
	cmd := exec.Command("/bin/sh", "-c", `
echo "bytes=$(wc -c < ssh_config.d/93-big.conf)"
echo "tail=$(tail -n 1 ssh_config.d/93-big.conf)"
n=0; for fd in /proc/$$/fd/*; do case "$(readlink "$fd")" in *olivares-mounts*) n=$((n+1));; esac; done; echo "layerfds=$n"
`)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if _, err := Wrap(cmd, Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := WrapMounts(cmd, Mounts{Copies: []DirCopy{c}}); errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	for _, arg := range cmd.Args {
		if len(arg) > 64<<10 || strings.Contains(arg, "end-of-the-big-copy") || strings.Contains(arg, "Port 2204") {
			t.Fatalf("an argument of the launch carries the mount layer (%d bytes)", len(arg))
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the launch with a %d-byte copy: %v\n%s", len(text), err, out)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		name, value, _ := strings.Cut(line, "=")
		got[name] = strings.TrimSpace(value)
	}
	if got["bytes"] != strconv.Itoa(len(text)) || got["tail"] != "# end-of-the-big-copy" || got["layerfds"] != "0" {
		t.Fatalf("the child saw %v; want the whole %d-byte copy and no descriptor of the layer", got, len(text))
	}
}

// A second WrapMounts joins the layer the first put in front, on the same descriptor slot (the
// engine hides the user bus, then adds the ssh copies, then a launch's own mounts), and the
// child gets both.
func TestASecondMountLayerJoinsTheFirstOnItsDescriptor(t *testing.T) {
	folder := t.TempDir()
	guarded := filepath.Join(folder, "guarded")
	if err := os.Mkdir(guarded, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(folder, "ssh_config.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	requireLandlock(t)
	cmd := exec.Command("/bin/sh", "-c", `
echo "copy=$(cat ssh_config.d/20-first.conf)"
if sh -c 'echo x > guarded/new' 2>/dev/null; then echo "guarded=writable"; else echo "guarded=read-only"; fi
`)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if _, err := Wrap(cmd, Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := WrapMounts(cmd, Mounts{Copies: []DirCopy{{Path: dir, Files: []FileCopy{{Name: "20-first.conf", Content: []byte("Host first\n")}}}}}); errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	files, args := len(cmd.ExtraFiles), len(cmd.Args)
	if err := WrapMounts(cmd, Mounts{ReadOnly: []string{guarded}}); err != nil {
		t.Fatal(err)
	}
	if len(cmd.ExtraFiles) != files || len(cmd.Args) != args {
		t.Fatalf("the second layer took a slot (%d files, %d args) of its own; want the first's (%d, %d)", len(cmd.ExtraFiles), len(cmd.Args), files, args)
	}
	if m, ok := CommandMounts(cmd); !ok || len(m.Copies) != 1 || len(m.ReadOnly) != 1 {
		t.Fatalf("the joined layer = %+v, %v", m, ok)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("launch: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "copy=Host first") || !strings.Contains(string(out), "guarded=read-only") {
		t.Fatalf("the child did not get both layers:\n%s", out)
	}
}

// The helper takes the layer only from a sealed memfd: a descriptor anything could still write is
// refused, and so is one that names no valid descriptor.
func TestTheHelperTakesTheLayerOnlyFromASealedFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "layer")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"ReadOnly":["/"]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := readMountsLayer(f); err == nil {
		t.Fatal("an unsealed file was taken as the mount layer")
	}
	sealed, err := sealedFile("test-layer", []byte(`{"Hide":["/run/x"]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer sealed.Close()
	if m, err := readMountsLayer(sealed); err != nil || len(m.Hide) != 1 {
		t.Fatalf("the sealed layer read as %+v, %v", m, err)
	}
	if _, err := unix.Write(int(sealed.Fd()), []byte("x")); !errors.Is(err, unix.EPERM) {
		t.Fatalf("a write to the sealed layer gave %v; want EPERM", err)
	}
	for _, args := range [][]string{{mountsArg}, {mountsArg, "x"}, {mountsArg, "2"}, {mountsArg, "99999"}} {
		if _, err := ConsumeMounts(args); err == nil {
			t.Fatalf("ConsumeMounts(%q) took no valid descriptor", args)
		}
	}
}

// fsizeStage is the test binary's stage that lowers its file size limit (RLIMIT_FSIZE) and then
// executes the rest of its arguments: the helper under a limit it inherits, as from the engine.
const fsizeStage = "__owned_fsize_stage"

// A copy the helper cannot write whole refuses the launch instead of reaching the child cut. A
// write(2) under an inherited file size limit writes up to the limit and says how much; the next
// one fails with EFBIG (the Go runtime ignores SIGXFSZ). (A single write used to take the short
// count as success: the child started with the first 16 KiB of a 64 KiB drop-in.)
func TestACopyCutByTheFileSizeLimitRefusesTheLaunch(t *testing.T) {
	folder := t.TempDir()
	dir := filepath.Join(folder, "ssh_config.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := bytes.Repeat([]byte("Host cut\n  ProxyJump bastion\n"), (64<<10)/30+1)
	requireLandlock(t)
	cmd := exec.Command("/bin/sh", "-c", `echo "ran bytes=$(wc -c < ssh_config.d/30-cut.conf)"`)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if _, err := Wrap(cmd, Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := WrapMounts(cmd, Mounts{Copies: []DirCopy{{Path: dir, Files: []FileCopy{{Name: "30-cut.conf", Content: text}}}}}); errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	// The helper runs under a 16 KiB file size limit: the stage in front sets it and executes
	// the helper in the same namespaces, with the layer's descriptor at its number.
	cmd.Args = append([]string{cmd.Args[0], fsizeStage, strconv.Itoa(16 << 10), cmd.Path}, cmd.Args...)
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "ran ") {
		t.Fatalf("the program ran with a cut copy (%v):\n%s", err, out)
	}
	if err == nil || !strings.Contains(string(out), "file too large") {
		t.Fatalf("the launch was not refused for the copy it could not write (%v):\n%s", err, out)
	}
}

// runFsizeStage is fsizeStage: args are the limit in bytes, the program and its argv.
func runFsizeStage(args []string) int {
	limit, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil || len(args) < 3 {
		return 2
	}
	if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: limit, Max: limit}); err != nil {
		return 2
	}
	_ = unix.Exec(args[1], args[2:], os.Environ())
	return 2
}
