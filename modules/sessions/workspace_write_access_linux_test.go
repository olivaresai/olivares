// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func findReadOnlyOrdinaryDir(m *Module) string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 6 {
			continue
		}
		mnt := fields[4]
		if !filepath.IsAbs(mnt) || strings.Contains(mnt, "\\") {
			continue
		}
		info, err := os.Stat(mnt)
		if err != nil || !info.IsDir() {
			continue
		}
		var stat unix.Statfs_t
		if err := unix.Statfs(mnt, &stat); err != nil || stat.Flags&unix.ST_RDONLY == 0 {
			continue
		}
		if m.serverDataTouched("", mnt, false).touches() {
			continue
		}
		if _, isKernel, kerr := pathKernelVirtualFS(mnt); kerr != nil || isKernel {
			continue
		}
		return mnt
	}
	return ""
}

func TestWorkspaceRegistrationReadOnlyFilesystem(t *testing.T) {
	m := New()
	roDir := findReadOnlyOrdinaryDir(m)
	if roDir == "" && os.Geteuid() == 0 {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount(dir, dir, "", unix.MS_BIND, ""); err != nil {
			t.Fatalf("bind-mount temp dir for read-only test failed as root: %v", err)
		}
		t.Cleanup(func() { _ = unix.Unmount(dir, unix.MNT_DETACH) })
		if err := unix.Mount("", dir, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
			t.Fatalf("remount read-only failed as root: %v", err)
		}
		roDir = dir
	}
	if roDir == "" {
		t.Skip("requires root or a read-only non-kernel mount")
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "readonly-filesystem")
	r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": roDir, "mount_mode": mountRW}, tenantHdr(tenant))
	if r.code != http.StatusBadRequest {
		t.Fatalf("read-only filesystem registration = %d %s, want 400", r.code, r.raw)
	}
	body, _ := r.body["error"].(map[string]any)
	message, _ := body["message"].(string)
	if !strings.Contains(message, roDir) || !strings.Contains(message, "filesystem") || strings.Contains(message, "Grant") {
		t.Fatalf("read-only filesystem refusal must name the folder and filesystem remedy: %q", message)
	}
	_, err := h.m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{RootPath: roDir, MountMode: mountRW})
	if !errors.Is(err, unix.EROFS) {
		t.Fatalf("read-only filesystem refusal discarded the OS error: %v", err)
	}
}
