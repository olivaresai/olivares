// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestKernelVirtualFilesystemsRefusedAtRegistration(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "kernel-fs-reg")

	pid := os.Getpid()
	cases := []struct {
		name string
		path string
	}{
		{"proc", "/proc"},
		{"proc-pid", fmt.Sprintf("/proc/%d", pid)},
		{"proc-self", "/proc/self"},
		{"sys", "/sys"},
		{"sys-kernel", "/sys/kernel"},
		{"dev", "/dev"},
		{"dev-shm", "/dev/shm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := os.Stat(tc.path); err != nil {
				t.Skipf("%s unavailable: %v", tc.path, err)
			}
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": tc.path, "name": tc.name, "mount_mode": mountRO},
				tenantHdr(tenant))
			if r.code != http.StatusBadRequest {
				t.Fatalf("POST /workspaces (%s, ro) = %d %s, want 400", tc.path, r.code, r.raw)
			}
			if !strings.Contains(r.raw, "kernel") {
				t.Fatalf("refusal for %s should explain kernel virtual/device filesystem: %s", tc.path, r.raw)
			}
			if tc.path == "/dev/shm" && !strings.Contains(r.raw, "tmpfs") {
				t.Fatalf("refusal for /dev/shm should note it is tmpfs under /dev: %s", r.raw)
			}
		})
	}

	// Read-only companion folders must refuse /proc, /sys, and /dev as well.
	ord, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/proc", "/sys", "/dev"} {
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
			map[string]any{"root_path": ord, "name": "ord-with-ro", "read_only_folders": []string{path}},
			tenantHdr(tenant))
		if r.code != http.StatusBadRequest {
			t.Fatalf("POST /workspaces with read_only_folders=[%s] = %d %s, want 400", path, r.code, r.raw)
		}
	}
}

func TestKernelVirtualFilesystemRegisteredBeforeUpgradeRefusedAtUse(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "kernel-fs-use")

	// Register an ordinary folder first, then rewrite its stored root to /proc
	// to simulate a folder registered before this upgrade.
	ord, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": ord, "name": "legacy-proc", "mount_mode": mountRO},
		tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("seed workspace = %d %s, want 201", created.code, created.raw)
	}
	ref, _ := created.body["workspace_ref"].(string)

	if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := findWorkspaceRec(t.Context(), repo, ref)
		if err != nil {
			return err
		}
		rec[colWsRootPath] = "/proc"
		_, err = repo.Update(t.Context(), rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Force folder index reload after direct store mutation.
	_, _ = m.registeredFolders(tenant, true)

	readResp := h.do(http.MethodGet, fmt.Sprintf("/v1/m/sessions/workspaces/%s/files/raw?path=version", ref), admin, tenantHdr(tenant))
	if readResp.code != http.StatusConflict {
		t.Fatalf("GET files/raw on pre-upgrade /proc workspace = %d (len=%d), want 409", readResp.code, len(readResp.raw))
	}
	if !strings.Contains(readResp.raw, "removes the registration") || !strings.Contains(readResp.raw, "kernel") {
		t.Fatalf("409 message should explain kernel filesystem and removal remedy: %s", readResp.raw)
	}

	listResp := h.do(http.MethodGet, fmt.Sprintf("/v1/m/sessions/workspaces/%s/files", ref), admin, tenantHdr(tenant))
	if listResp.code != http.StatusConflict {
		t.Fatalf("GET files on pre-upgrade /proc workspace = %d %s, want 409", listResp.code, listResp.raw)
	}

	// Registration is kept as-is until an administrator removes it.
	getResp := h.do(http.MethodGet, fmt.Sprintf("/v1/m/sessions/workspaces/%s", ref), admin, tenantHdr(tenant))
	if getResp.code != http.StatusOK {
		t.Fatalf("GET workspace record after 409 = %d %s, want 200 (kept)", getResp.code, getResp.raw)
	}
}

func TestKernelVirtualFilesystemNotInConfinementProtect(t *testing.T) {
	data := t.TempDir()
	m := New(WithConfinement([]string{"/etc/olivares", data}, true))
	p := m.ConfinementPolicy([]string{t.TempDir()}, nil)
	for _, forbidden := range []string{"/proc", "/sys", "/dev"} {
		if slices.Contains(p.Protect, forbidden) {
			t.Errorf("%s must not be in ConfinementPolicy.Protect (sessions need it): %v", forbidden, p.Protect)
		}
	}
}

func TestKernelVirtualFilesystemRefusedForProfileHomeAndGRPC(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "kernel-fs-profile-grpc")
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", admin)

	userHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin,
		map[string]any{"driver": "claude", "config_home": "/proc", "user_home": userHome, "display_name": "Proc Home"},
		tenantHdr(tenant))
	if r.code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /provider-profiles with config_home=/proc = %d %s, want 422", r.code, r.raw)
	}
	if !strings.Contains(r.raw, "/proc, /sys or /dev") {
		t.Fatalf("provider-profile refusal for /proc must name /proc, /sys or /dev: %s", r.raw)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	cl := apiv1.NewControlPlaneClient(conn)
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+admin)
	_, err = cl.RegisterFolder(ctx, &apiv1.RegisterFolderRequest{
		Tenant:    tenant.String(),
		RootPath:  "/proc",
		Name:      "grpc-proc",
		MountMode: mountRO,
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("gRPC RegisterFolder(/proc) = %v, want InvalidArgument", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "kernel") {
		t.Fatalf("gRPC RegisterFolder(/proc) refusal must name kernel filesystem: %v", err)
	}
}

func TestRuntimeAndCredentialDirectoriesRefusedAsFolders(t *testing.T) {
	rtDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rtSub := filepath.Join(rtDir, "olivares")
	if err := os.MkdirAll(rtSub, 0o755); err != nil {
		t.Fatal(err)
	}
	credDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RUNTIME_DIRECTORY", rtSub)
	t.Setenv("CREDENTIALS_DIRECTORY", credDir)

	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "runtime-cred-dirs")

	for name, dir := range map[string]string{
		"runtime-dir":     rtSub,
		"credentials-dir": credDir,
	} {
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
			map[string]any{"root_path": dir, "name": name, "mount_mode": mountRO},
			tenantHdr(tenant))
		if r.code != http.StatusBadRequest {
			t.Fatalf("POST /workspaces (%s=%s) = %d %s, want 400", name, dir, r.code, r.raw)
		}
	}

	// Verify static paths via serverDataTouched (may not exist on every test host).
	for _, staticDir := range []string{"/run/olivares", "/run/credentials", "/run/secrets", "/run/olivares/sub", "/run/secrets/sub"} {
		t.Run(staticDir, func(t *testing.T) {
			if !m.serverDataTouched(tenant, staticDir, false).touches() {
				t.Errorf("serverDataTouched(%q) = false, want true", staticDir)
			}
		})
	}

	// Runtime and credential directories must stay out of ConfinementPolicy.Protect.
	p := m.ConfinementPolicy([]string{t.TempDir()}, nil)
	for _, notProtected := range []string{rtSub, credDir, "/run/olivares", "/run/credentials", "/run/secrets"} {
		if slices.Contains(p.Protect, notProtected) {
			t.Errorf("%s must not be in ConfinementPolicy.Protect: %v", notProtected, p.Protect)
		}
	}
}

func TestBindMountedProcfsRefusedAtOrdinaryPathRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to bind-mount procfs")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(base, "ordinary-name")
	if err := os.MkdirAll(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("/proc", mnt, "", unix.MS_BIND, ""); err != nil {
		t.Fatalf("bind-mount /proc failed as root: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount(mnt, unix.MNT_DETACH) })

	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bind-proc")

	r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": mnt, "name": "bind-proc", "mount_mode": mountRO},
		tenantHdr(tenant))
	if r.code != http.StatusBadRequest {
		t.Fatalf("POST /workspaces (bind-mounted procfs at %s) = %d %s, want 400", mnt, r.code, r.raw)
	}

	// An ordinary path name bypasses path-prefix checks, so provider-profile creation
	// must refuse a bind-mounted procfs on both config_home and user_home via fstatfs.
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", admin)
	ordinary, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		configHome string
		userHome   string
	}{
		{"config_home", mnt, ordinary},
		{"user_home", ordinary, mnt},
	} {
		pr := h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin,
			map[string]any{"driver": "claude", "config_home": tc.configHome, "user_home": tc.userHome, "display_name": "Bind Proc " + tc.name},
			tenantHdr(tenant))
		t.Logf("POST /provider-profiles (%s=%s) = %d %s", tc.name, mnt, pr.code, pr.raw)
		if pr.code != http.StatusUnprocessableEntity {
			t.Fatalf("POST /provider-profiles (%s bind-mounted procfs at %s) = %d %s, want 422", tc.name, mnt, pr.code, pr.raw)
		}
		if !strings.Contains(strings.ToLower(pr.raw), "kernel") {
			t.Fatalf("provider-profile refusal for %s bind-mounted procfs must name kernel filesystem: %s", tc.name, pr.raw)
		}
	}
}

func TestKernelVirtualFSMagicClassification(t *testing.T) {
	// Raw Linux uapi/linux/magic.h (and net/sunrpc/rpc_pipe.c) hex literals so the test
	// does not compare package constants against themselves.
	refused := map[string]int64{
		"procfs":      0x9fa0,
		"sysfs":       0x62656572,
		"devpts":      0x1cd1,
		"debugfs":     0x64626720,
		"tracefs":     0x74726163,
		"securityfs":  0x73636673,
		"cgroup":      0x27e0eb,
		"cgroup2":     0x63677270,
		"configfs":    0x62656570,
		"bpf":         0xcafe4a11,
		"efivarfs":    0xde5e81e4,
		"mqueue":      0x19800202,
		"hugetlbfs":   0x958458f6,
		"pstore":      0x6165676c,
		"selinuxfs":   0xf97cff8c,
		"binfmt_misc": 0x42494e4d,
		"fusectl":     0x65735543,
		"nsfs":        0x6e736673,
		"rpc_pipefs":  0x67596969,
	}
	for wantName, magic := range refused {
		if name, ok := kernelVirtualFSType(magic); !ok || name != wantName {
			t.Errorf("kernelVirtualFSType(0x%x) = (%q, %v), want (%q, true)", uint64(magic), name, ok, wantName)
		}
	}
	allowed := map[string]int64{
		"tmpfs":    0x01021994,
		"ext4":     0xef53,
		"xfs":      0x58465342,
		"btrfs":    0x9123683e,
		"overlay":  0x794c7630,
		"fuse":     0x65735546,
		"nfs":      0x6969,
		"smb2":     0xfe534d42,
		"9p":       0x01021997,
		"virtiofs": 0x65735546,
	}
	for name, magic := range allowed {
		if got, ok := kernelVirtualFSType(magic); ok {
			t.Errorf("kernelVirtualFSType(%s=0x%x) = (%q, true), want allowed", name, uint64(magic), got)
		}
	}
}

func TestACPReadAndCheckpointRefuseKernelFS(t *testing.T) {
	procInfo, err := os.Stat("/proc")
	if err != nil {
		t.Skipf("/proc unavailable: %v", err)
	}
	scope := &readScope{root: "/proc", judged: procInfo, queue: make(chan struct{}, 1)}
	if _, err := scope.readFile("/proc/version", nil, nil, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "kernel") {
		t.Fatalf("readScope.readFile(/proc/version) err = %v, want kernel filesystem refusal", err)
	}

	root, err := os.OpenRoot("/proc")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	vInfo, err := root.Lstat("version")
	if err != nil {
		t.Skipf("/proc/version unavailable: %v", err)
	}
	var buf bytes.Buffer
	bw := bufio.NewWriter(&buf)
	snap := &folderSnapshot{root: root}
	if _, err := snap.blob(context.Background(), bw, "version", false, fileChangeStamp(vInfo), 1); !errors.Is(err, errNotAFile) {
		t.Fatalf("folderSnapshot.blob(/proc/version) err = %v, want errNotAFile", err)
	}
	_ = bw.Flush()
	if buf.Len() != 0 {
		t.Fatalf("folderSnapshot.blob wrote %d bytes for /proc/version, want 0", buf.Len())
	}
}

func TestMountinfoDevtmpfsHandling(t *testing.T) {
	prev := mountinfoPath
	t.Cleanup(func() { mountinfoPath = prev })

	// Unreadable mountinfo returns not found with error (caller treats as undecided and allows).
	mountinfoPath = filepath.Join(t.TempDir(), "does-not-exist")
	if fsType, found, err := mountinfoFSType(unix.Mkdev(0, 5)); found || err == nil || fsType != "" {
		t.Fatalf("unreadable mountinfo = (%q, %v, %v), want (\"\", false, err)", fsType, found, err)
	}

	// Readable mountinfo with matching devtmpfs and tmpfs.
	mi := filepath.Join(t.TempDir(), "mountinfo")
	content := "10 1 0:5 / /dev rw - devtmpfs udev rw\n11 1 0:6 / /tmp rw - tmpfs tmpfs rw\n12 1 0:7 / /mnt/nfs rw - nfs4 server:/exp rw\n"
	if err := os.WriteFile(mi, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	mountinfoPath = mi
	if fsType, found, err := mountinfoFSType(unix.Mkdev(0, 5)); !found || err != nil || fsType != "devtmpfs" {
		t.Fatalf("devtmpfs device = (%q, %v, %v), want (devtmpfs, true, nil)", fsType, found, err)
	}
	if fsType, found, err := mountinfoFSType(unix.Mkdev(0, 6)); !found || err != nil || fsType != "tmpfs" {
		t.Fatalf("tmpfs device = (%q, %v, %v), want (tmpfs, true, nil)", fsType, found, err)
	}
	if fsType, found, err := mountinfoFSType(unix.Mkdev(0, 7)); !found || err != nil || fsType != "nfs4" {
		t.Fatalf("nfs4 device = (%q, %v, %v), want (nfs4, true, nil)", fsType, found, err)
	}
	// Missing device in readable mountinfo -> not found, nil error.
	if _, found, err := mountinfoFSType(unix.Mkdev(0, 99)); found || err != nil {
		t.Fatalf("missing device = (found=%v, err=%v), want (false, nil)", found, err)
	}

	// Oversized line (> 1 MiB) -> scanner error (treated as undecided by callers).
	huge := filepath.Join(t.TempDir(), "huge")
	if err := os.WriteFile(huge, []byte(strings.Repeat("x", 1024*1024+16)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mountinfoPath = huge
	if _, found, err := mountinfoFSType(unix.Mkdev(0, 5)); found || err == nil {
		t.Fatalf("oversized mountinfo = (found=%v, err=%v), want (false, err)", found, err)
	}
}

func TestFstatfsFailureFallsBackToMountinfoAndAllowsUndecided(t *testing.T) {
	prevStatfs, prevStat, prevMI := fstatfsFD, fstatFD, mountinfoPath
	t.Cleanup(func() {
		fstatfsFD, fstatFD, mountinfoPath = prevStatfs, prevStat, prevMI
	})

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	mi := filepath.Join(dir, "mountinfo")
	content := "20 1 0:42 / /mnt/p rw - proc proc rw\n21 1 0:43 / /mnt/n rw - nfs4 srv:/e rw\n22 1 0:44 / /mnt/f rw - fuse.sshfs u@h:/ rw\n"
	if err := os.WriteFile(mi, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	mountinfoPath = mi

	setFake := func(statfsErr error, minor uint32) {
		fstatfsFD = func(int, *unix.Statfs_t) error { return statfsErr }
		fstatFD = func(_ int, st *unix.Stat_t) error {
			st.Dev = unix.Mkdev(0, minor)
			return nil
		}
	}

	// fstatfs ENOSYS + mountinfo proc -> refused.
	setFake(unix.ENOSYS, 42)
	if name, isKernel, err := fileKernelVirtualFS(f); !isKernel || err != nil || name != "proc" {
		t.Fatalf("ENOSYS+proc = (%q, %v, %v), want (proc, true, nil)", name, isKernel, err)
	}
	// fstatfs EACCES + mountinfo nfs4 -> allowed.
	setFake(unix.EACCES, 43)
	if _, isKernel, err := fileKernelVirtualFS(f); isKernel || err != nil {
		t.Fatalf("EACCES+nfs4 = (isKernel=%v, err=%v), want (false, nil)", isKernel, err)
	}
	// fstatfs ENOSYS + mountinfo fuse.sshfs -> allowed.
	setFake(unix.ENOSYS, 44)
	if _, isKernel, err := fileKernelVirtualFS(f); isKernel || err != nil {
		t.Fatalf("ENOSYS+fuse = (isKernel=%v, err=%v), want (false, nil)", isKernel, err)
	}
	// fstatfs ENOSYS + missing from mountinfo -> undecided (isKernel=false, err!=nil), backup packs it.
	setFake(unix.ENOSYS, 99)
	if _, isKernel, err := fileKernelVirtualFS(f); isKernel || err == nil {
		t.Fatalf("ENOSYS+missing = (isKernel=%v, err=%v), want (false, err)", isKernel, err)
	}
	if reason := BackupFolderRefusal(dir); reason != "" {
		t.Fatalf("BackupFolderRefusal(undecided) = %q, want empty (pack folder)", reason)
	}

	// EINTR is retried.
	calls := 0
	fstatfsFD = func(_ int, st *unix.Statfs_t) error {
		calls++
		if calls == 1 {
			return unix.EINTR
		}
		st.Type = 0xef53 // ext4
		return nil
	}
	if _, isKernel, err := fileKernelVirtualFS(f); isKernel || err != nil || calls != 2 {
		t.Fatalf("EINTR retry = (isKernel=%v, err=%v, calls=%d), want (false, nil, 2)", isKernel, err, calls)
	}
}

type kernelFSSyncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *kernelFSSyncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *kernelFSSyncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRefusedFoldersAndStartDoNotBlockOnDeadFolder(t *testing.T) {
	prevProbe, prevTimeout := probeKernelFS, rootProbeTimeout
	t.Cleanup(func() {
		probeKernelFS, rootProbeTimeout = prevProbe, prevTimeout
	})

	block := make(chan struct{})
	entered := make(chan struct{}, 4)
	done := make(chan struct{}, 4)
	probeKernelFS = func(string) (string, bool, error) {
		entered <- struct{}{}
		defer func() { done <- struct{}{} }()
		<-block
		return "", false, nil
	}
	rootProbeTimeout = 100 * time.Millisecond

	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	var logs kernelFSSyncBuf
	m.log = slog.New(slog.NewTextHandler(&logs, nil))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dead-nfs")

	ord, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": ord, "name": "dead-share", "mount_mode": mountRO},
		tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("seed workspace = %d %s, want 201", created.code, created.raw)
	}

	start := time.Now()
	if _, err := m.RefusedFolders(context.Background(), []model.TenantID{tenant}); err != nil {
		t.Fatalf("RefusedFolders: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("RefusedFolders blocked for %v, want ~100ms timeout", elapsed)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first probe never entered")
	}
	if !strings.Contains(logs.String(), "not checked") {
		t.Fatalf("expected 'not checked' warning for dead folder in logs: %s", logs.String())
	}

	// Module.Start runs nameRefusedFolders asynchronously so even a longer timeout never blocks it.
	rootProbeTimeout = 5 * time.Second
	m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		return []model.TenantID{tenant}, nil
	}
	t0 := time.Now()
	startCtx, cancel := context.WithCancel(context.Background())
	if err := m.Start(startCtx); err != nil {
		cancel()
		close(block)
		<-done
		t.Fatalf("Module.Start: %v", err)
	}
	if elapsed := time.Since(t0); elapsed > 1*time.Second {
		cancel()
		close(block)
		t.Fatalf("Module.Start blocked for %v on dead folder", elapsed)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		cancel()
		close(block)
		t.Fatal("background start probe never entered")
	}
	cancel()
	close(block)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("probe goroutine %d did not exit before cleanup", i)
		}
	}
}

// The engine that stops ends the check of its folders: a dead read-only folder does not hold it for the
// probe's own bound, and a check that was ended names no folder as refused.
func TestAFolderCheckEndsWithItsContext(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ended-check")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mainDir, roDir := filepath.Join(base, "main"), filepath.Join(base, "tools")
	for _, dir := range []string{mainDir, roDir} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": mainDir, "name": "dead-tools", "read_only_folders": []string{roDir}},
		tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("seed workspace = %d %s, want 201", r.code, r.raw)
	}

	prevProbe, prevTimeout := probeKernelFS, rootProbeTimeout
	t.Cleanup(func() { probeKernelFS, rootProbeTimeout = prevProbe, prevTimeout })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	block, done := make(chan struct{}), make(chan struct{}, 1)
	probeKernelFS = func(path string) (string, bool, error) {
		if path != roDir {
			return prevProbe(path)
		}
		defer func() { done <- struct{}{} }()
		cancel() // the engine stops while the probe hangs
		<-block
		return "", false, nil
	}
	rootProbeTimeout = 20 * time.Second
	start := time.Now()
	refused, err := m.RefusedFolders(ctx, []model.TenantID{tenant})
	elapsed := time.Since(start)
	close(block)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the read-only folder was never probed")
	}
	if err == nil || len(refused) != 0 {
		t.Errorf("RefusedFolders = %v, %v; want an error and no folder named", refused, err)
	}
	if elapsed > 10*time.Second {
		t.Errorf("the check went on for %s after its context ended", elapsed)
	}
}

func TestReadOnlyFolderMode0711AcceptedAsNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires non-root user")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mainDir := filepath.Join(base, "main")
	roDir := filepath.Join(base, "ro-0711")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(roDir, 0o711); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ro-0711")
	r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": mainDir, "name": "with-ro-0311", "read_only_folders": []string{roDir}},
		tenantHdr(tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("POST /workspaces with mode-0311 read_only_folders = %d %s, want 201", r.code, r.raw)
	}
}

func TestFolderGrantAndMCPDiscoveryRefuseUnresponsiveFolder(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "r2-stalled")

	ord, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": ord, "name": "stalled-share", "mount_mode": mountRO},
		tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("seed workspace = %d %s, want 201", created.code, created.raw)
	}
	resID, _ := created.body["resource_id"].(string)
	if resID == "" {
		t.Fatalf("missing resource_id in %s", created.raw)
	}

	prevProbe, prevTimeout := probeKernelFS, rootProbeTimeout
	t.Cleanup(func() { probeKernelFS, rootProbeTimeout = prevProbe, prevTimeout })
	block := make(chan struct{})
	entered := make(chan struct{}, 4)
	done := make(chan struct{}, 4)
	probeKernelFS = func(string) (string, bool, error) {
		entered <- struct{}{}
		defer func() { done <- struct{}{} }()
		<-block
		return "", false, nil
	}
	rootProbeTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		close(block)
		for len(entered) > 0 {
			<-entered
			<-done
		}
	})

	reason, err := m.FolderGrantRefusal(context.Background(), tenant, resID)
	if err != nil {
		t.Fatalf("FolderGrantRefusal error: %v", err)
	}
	if !strings.Contains(reason, "not responding") {
		t.Fatalf("FolderGrantRefusal = %q, want refusal mentioning 'not responding'", reason)
	}

	policy, err := m.MCPProbePolicy(context.Background(), tenant, t.TempDir(), t.TempDir(), []string{ord})
	if err != nil {
		t.Fatalf("MCPProbePolicy error: %v", err)
	}
	if slices.Contains(policy.ReadOnly, ord) {
		t.Fatalf("MCPProbePolicy granted read-only access to unresponsive folder %s", ord)
	}
}

func TestUndecidedFilesystemWarningLoggedOncePerFolder(t *testing.T) {
	m := New(WithConfinement([]string{"/etc/olivares", t.TempDir()}, true))
	var logs bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&logs, nil))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "r6-warn-once")

	ord, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
		map[string]any{"root_path": ord, "name": "undecided-share", "mount_mode": mountRO},
		tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("seed workspace = %d %s, want 201", created.code, created.raw)
	}
	resID, _ := created.body["resource_id"].(string)
	var rec model.Record
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		id, err := model.ParseID(resID)
		if err != nil {
			return err
		}
		rec, err = repo.Get(context.Background(), id)
		return err
	}); err != nil {
		t.Fatalf("load workspace record: %v", err)
	}

	prevFstatfs, prevMountinfo := fstatfsFD, mountinfoPath
	t.Cleanup(func() { fstatfsFD, mountinfoPath = prevFstatfs, prevMountinfo })
	fstatfsFD = func(int, *unix.Statfs_t) error { return unix.ENOSYS }
	mountinfoPath = filepath.Join(t.TempDir(), "missing-mountinfo")

	logs.Reset()
	for i := 0; i < 3; i++ {
		if refusal := m.folderUseRefusal(tenant, rec, ord); refusal != nil {
			t.Fatalf("call %d: folderUseRefusal = %v, want nil for undecided fs", i, refusal)
		}
	}
	const needle = "could not verify folder filesystem type; allowing use"
	if got := strings.Count(logs.String(), needle); got != 1 {
		t.Fatalf("undecided warning logged %d times across 3 uses, want 1:\n%s", got, logs.String())
	}
}
