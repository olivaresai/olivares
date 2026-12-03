// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A container session's folder is bound by its host path, and the runtime resolves that
// path when it makes the container. The folder is judged and held for the launch;
// the container holds the folder that was judged, or the session does not start.
//
// These tests need a real runtime: OLIVARES_TEST_CONTAINER_RUNTIME (podman or docker) and
// OLIVARES_TEST_CONTAINER_IMAGE (an image that can run this test binary, the tool stand-in).
// With OLIVARES_TEST_REQUIRE_CONTAINER_RUNTIME=1 a missing runtime fails, it never skips.
// The enforcing appliance image runs them as its engine would (appliance/test/nocloud-probe.sh):
// OLIVARES_TEST_CONTAINER_FOLDERS names where the folders are made, so they carry the
// workspace's label, and OLIVARES_TEST_CONTAINER_TOOL a copy of this binary labeled as an
// installed tool; on a host that enforces SELinux the runtime is told so, as the engine's is.

// containerTestRunDir is a run's own directory for a container test's keys under the engine's
// data directory OLIVARES_TEST_CONTAINER_DATA names, made for the test and removed after it, as
// the engine keeps them (run_origin.go): on the appliance it is olivares_run_t, which the
// container's relay domain reads. Empty when none is named: the keys stay beside their sockets.
func containerTestRunDir(t *testing.T) string {
	t.Helper()
	data := os.Getenv("OLIVARES_TEST_CONTAINER_DATA")
	if data == "" {
		return ""
	}
	dir := filepath.Join(data, "run", fmt.Sprintf("olivares-test-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// realContainerRuntime is the runtime the environment names.
func realContainerRuntime(t *testing.T) ContainerRuntime {
	t.Helper()
	runtime, image := os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME"), os.Getenv("OLIVARES_TEST_CONTAINER_IMAGE")
	if runtime == "" || image == "" {
		if os.Getenv("OLIVARES_TEST_REQUIRE_CONTAINER_RUNTIME") == "1" {
			t.Fatal("a real container runtime is required here: set OLIVARES_TEST_CONTAINER_RUNTIME and OLIVARES_TEST_CONTAINER_IMAGE")
		}
		t.Skip("SKIPPED, not passed: set OLIVARES_TEST_CONTAINER_RUNTIME and OLIVARES_TEST_CONTAINER_IMAGE to ask a real runtime")
	}
	path, err := exec.LookPath(runtime)
	if err != nil {
		t.Fatal(err)
	}
	return ContainerRuntime{Path: path, Image: image, SELinux: selinuxEnforcingAt(selinuxEnforcePath)}
}

// containerFolderProbe starts the product's container launch for a registered folder and
// reports what the tool stand-in finds in its working directory: which folder's marker,
// and the device and inode the container sees for it. held is the device and inode of the
// directory the engine holds. swap puts a link to another folder where the folder's name
// is, after the launch was resolved. launchErr is the launch's error when the session did not start.
func containerFolderProbe(t *testing.T, rt ContainerRuntime, swap bool) (said, held string, launchErr error) {
	t.Helper()
	parent := t.TempDir()
	if root := os.Getenv("OLIVARES_TEST_CONTAINER_FOLDERS"); root != "" {
		dir, err := os.MkdirTemp(root, "probe-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		parent = dir
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	// The runtime, not this process, reads the folders: it must be able to search the path.
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	folder, other := filepath.Join(parent, "b"), filepath.Join(parent, "other")
	for dir, marker := range map[string]string{folder: "marker-held", other: "marker-other"} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, marker), []byte("m\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, _, tenant, _ := newRuntimeHarness(t)
	ref := registerTestWorkspace(t, m, tenant, folder)
	ctx := context.Background()
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	info, err := ws.root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	held = fmt.Sprintf("%d:%d", st.Dev, st.Ino)

	// The launch as the product builds it for a container: the folder's canonical host path,
	// and this test binary as the tool, which runs containerFolderFixture. The enforcing image's probe names its
	// standard-library twin (testdata/containerfoldertool) instead: this binary links rs/xid, whose init reads DMI.
	program := os.Getenv("OLIVARES_TEST_CONTAINER_TOOL")
	if program == "" {
		if program, err = os.Executable(); err != nil {
			t.Fatal(err)
		}
	}
	spec := LaunchSpec{Program: program, Args: []string{"fixture-container-folder"}, Isolation: IsolationContainer, WaitDelay: time.Second,
		KeyDir: containerTestRunDir(t)}
	spec.Dir, spec.Workspace = launchWorkspaceTarget(CreateRunParams{Isolation: IsolationContainer}, ws)
	if swap {
		swapFolder(t, parent, folder, other)
		defer func() {
			_ = os.Remove(folder)
			_ = os.Rename(folder+".real", folder)
		}()
	}
	launchCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	process, err := NewContainerRunner(rt).Launch(launchCtx, spec)
	if err != nil {
		t.Logf("the session did not start: %v", err)
		return "", held, err
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 20*time.Second)
		defer end()
		_ = process.Stop(stop)
	}()
	var out strings.Builder
	timer := time.NewTimer(120 * time.Second)
	defer timer.Stop()
read:
	for {
		select {
		case frame, ok := <-process.Output():
			if !ok {
				break read
			}
			out.Write(frame.Data)
			out.WriteByte('\n')
			if strings.Contains(out.String(), "done") {
				break read
			}
		case <-timer.C:
			t.Fatalf("the container said nothing in time: %q", out.String())
		}
	}
	t.Logf("the engine holds %s; the container said:\n%s", held, out.String())
	return out.String(), held, nil
}

// swapFolder puts a link to other where folder's name is, the folder itself moved aside to folder.real. It is the
// attacker's step, so it is made by an actor that can make it in real life. On a development host that is this
// process. On the enforcing image the engine's domain may not make a link in a workspace (avc: denied { create }
// scontext=olivares_t tcontext=olivares_workspace_t tclass=lnk_file), and neither may a tool's, so the swap is the
// host's root: with OLIVARES_TEST_CONTAINER_SWAP=request the test writes .swap-request in parent and waits for
// .swap-done, which lib/container-folders-guest.sh, the probe's root shell, writes once it made the swap.
func swapFolder(t *testing.T, parent, folder, other string) {
	t.Helper()
	if os.Getenv("OLIVARES_TEST_CONTAINER_SWAP") != "request" {
		if err := os.Rename(folder, folder+".real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, folder); err != nil {
			t.Fatal(err)
		}
		return
	}
	request := filepath.Join(parent, ".swap-request")
	if err := os.WriteFile(request, []byte(folder+"\n"+other+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(parent, ".swap-done")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nobody made the swap asked in %s within 30s", request)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Not read back here: following or reading the link is not the engine's to do either. The guest script prints the
	// link it made, and the container's own answer (where=other, or the refusal) is what the test judges.
}

// The folder's name is swapped for a link to another folder after the launch was resolved:
// the container holds the folder that was judged, or the session does not start, refused as
// a folder that is not the one checked (the ledger's verdict), never for another reason.
func TestAContainerSessionGetsTheHeldFolderOrDoesNotStart(t *testing.T) {
	said, _, err := containerFolderProbe(t, realContainerRuntime(t), true)
	var refused *containerFolderRefusal
	switch {
	case err == nil && strings.Contains(said, "where=other"):
		t.Errorf("the container holds the folder the name led to when the runtime made it, not the folder that was judged")
	case err != nil && !errors.As(err, &refused):
		t.Errorf("the session did not start, but not as a folder that is not the one checked: %v", err)
	}
}

// With nothing swapped the session starts in its folder, and the container sees for it the
// device and inode of the directory the engine holds: what the check inside compares.
func TestAContainerSeesTheDeviceAndInodeOfTheFolderTheEngineHolds(t *testing.T) {
	said, held, err := containerFolderProbe(t, realContainerRuntime(t), false)
	if err != nil || !strings.Contains(said, "where=held") {
		t.Fatalf("a container session of a folder at rest did not run in it: err=%v %q", err, said)
	}
	if !strings.Contains(said, "inside="+held+"\n") {
		t.Errorf("the container sees another device or inode for its folder than the engine holds (%s): %q", held, said)
	}
}
