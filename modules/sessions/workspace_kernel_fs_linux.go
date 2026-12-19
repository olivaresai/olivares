// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// kernelFSPaths are the Linux mount prefixes for kernel virtual and device filesystems
// that must never be registered or used as a workspace folder.
var kernelFSPaths = []string{"/proc", "/sys", "/dev"}

// staticRuntimeAndCredentialDirs are system runtime and credential directories that must
// never be registered or used as a workspace folder (kept out of ConfinementPolicy.Protect
// so a session's own network helper can still reach its runtime socket).
func staticRuntimeAndCredentialDirs() []string {
	return []string{"/run/olivares", "/run/credentials", "/run/secrets"}
}

// Package-level hooks overridden only by tests.
var (
	mountinfoPath = "/proc/self/mountinfo"
	fstatfsFD     = unix.Fstatfs
	fstatFD       = unix.Fstat
	probeKernelFS = pathKernelVirtualFS
)

// Linux kernel filesystem magic numbers (uapi/linux/magic.h and net/sunrpc/rpc_pipe.c)
// for kernel virtual and device filesystems. Ordinary filesystems (ext4, xfs, btrfs,
// zfs, overlay, tmpfs, FUSE, NFS, SMB, 9p, virtiofs) are deliberately NOT listed here.
const (
	fsMagicProc       = 0x9fa0
	fsMagicSysfs      = 0x62656572
	fsMagicTmpfs      = 0x01021994
	fsMagicDevpts     = 0x1cd1
	fsMagicDebugfs    = 0x64626720
	fsMagicTracefs    = 0x74726163
	fsMagicSecurityfs = 0x73636673
	fsMagicCgroup     = 0x27e0eb
	fsMagicCgroup2    = 0x63677270
	fsMagicConfigfs   = 0x62656570
	fsMagicBPF        = 0xcafe4a11
	fsMagicEfivarfs   = 0xde5e81e4
	fsMagicMqueue     = 0x19800202
	fsMagicHugetlbfs  = 0x958458f6
	fsMagicPstore     = 0x6165676c
	fsMagicSelinux    = 0xf97cff8c
	fsMagicBinfmtMisc = 0x42494e4d
	fsMagicFusectl    = 0x65735543
	fsMagicNsfs       = 0x6e736673
	fsMagicRPCPipefs  = 0x67596969
)

// kernelVirtualFSNames lists the mountinfo filesystem type strings corresponding to
// kernelVirtualFSType plus devtmpfs (which shares TMPFS_MAGIC in statfs).
var kernelVirtualFSNames = map[string]bool{
	"proc":        true,
	"sysfs":       true,
	"devtmpfs":    true,
	"devpts":      true,
	"debugfs":     true,
	"tracefs":     true,
	"securityfs":  true,
	"cgroup":      true,
	"cgroup2":     true,
	"configfs":    true,
	"bpf":         true,
	"efivarfs":    true,
	"mqueue":      true,
	"hugetlbfs":   true,
	"pstore":      true,
	"selinuxfs":   true,
	"binfmt_misc": true,
	"fusectl":     true,
	"nsfs":        true,
	"rpc_pipefs":  true,
}

// kernelVirtualFSType reports whether fsType (from statfs/fstatfs f_type) identifies a
// kernel virtual or device filesystem that cannot be registered or read as a folder.
// devtmpfs shares TMPFS_MAGIC on Linux and is distinguished separately via mountinfo so
// ordinary tmpfs directories continue to work.
func kernelVirtualFSType(fsType int64) (string, bool) {
	switch uint64(fsType) & 0xffffffff {
	case fsMagicProc:
		return "procfs", true
	case fsMagicSysfs:
		return "sysfs", true
	case fsMagicDevpts:
		return "devpts", true
	case fsMagicDebugfs:
		return "debugfs", true
	case fsMagicTracefs:
		return "tracefs", true
	case fsMagicSecurityfs:
		return "securityfs", true
	case fsMagicCgroup:
		return "cgroup", true
	case fsMagicCgroup2:
		return "cgroup2", true
	case fsMagicConfigfs:
		return "configfs", true
	case fsMagicBPF:
		return "bpf", true
	case fsMagicEfivarfs:
		return "efivarfs", true
	case fsMagicMqueue:
		return "mqueue", true
	case fsMagicHugetlbfs:
		return "hugetlbfs", true
	case fsMagicPstore:
		return "pstore", true
	case fsMagicSelinux:
		return "selinuxfs", true
	case fsMagicBinfmtMisc:
		return "binfmt_misc", true
	case fsMagicFusectl:
		return "fusectl", true
	case fsMagicNsfs:
		return "nsfs", true
	case fsMagicRPCPipefs:
		return "rpc_pipefs", true
	default:
		return "", false
	}
}

// fileKernelVirtualFS inspects the held descriptor f with fstatfs(2) (retrying EINTR).
// When fstatfs returns TMPFS_MAGIC (shared by tmpfs and devtmpfs) or fails (for example
// ENOSYS on a FUSE filesystem or EACCES under SELinux), it falls back to looking up the
// descriptor's st_dev in /proc/self/mountinfo.
//
// Return semantics:
//   - isKernel == true: definitely a kernel virtual or device filesystem (refuse).
//   - isKernel == false, err == nil: definitely an ordinary filesystem (allow).
//   - isKernel == false, err != nil: undecided (callers warn and allow, never silently drop
//     from backup).
func fileKernelVirtualFS(f *os.File) (string, bool, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return "", false, err
	}
	var st unix.Statfs_t
	var stat unix.Stat_t
	var statfsErr, fstatErr error
	var needMountinfo bool
	if cerr := raw.Control(func(fd uintptr) {
		for {
			statfsErr = fstatfsFD(int(fd), &st)
			if !errors.Is(statfsErr, unix.EINTR) {
				break
			}
		}
		if statfsErr != nil || uint64(st.Type)&0xffffffff == fsMagicTmpfs {
			needMountinfo = true
			fstatErr = fstatFD(int(fd), &stat)
		}
	}); cerr != nil {
		return "", false, cerr
	}
	if !needMountinfo {
		name, ok := kernelVirtualFSType(int64(st.Type))
		return name, ok, nil
	}
	if fstatErr != nil {
		if statfsErr != nil {
			return "", false, fmt.Errorf("fstatfs: %w; fstat: %v", statfsErr, fstatErr)
		}
		return "", false, fmt.Errorf("fstat: %w", fstatErr)
	}
	fsType, found, miErr := mountinfoFSType(stat.Dev)
	if found {
		if kernelVirtualFSNames[fsType] {
			return fsType, true, nil
		}
		return "", false, nil
	}
	if miErr == nil {
		miErr = fmt.Errorf("device %d:%d not found in %s", unix.Major(stat.Dev), unix.Minor(stat.Dev), mountinfoPath)
	}
	if statfsErr != nil {
		return "", false, fmt.Errorf("fstatfs: %w; mountinfo: %v", statfsErr, miErr)
	}
	return "", false, miErr
}

// mountinfoFSType returns the filesystem type string for st_dev (major:minor) in
// mountinfoPath. If multiple entries share a device number, any kernel filesystem type
// takes precedence.
func mountinfoFSType(dev uint64) (string, bool, error) {
	want := fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev))
	f, err := os.Open(mountinfoPath)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var ordinary string
	for sc.Scan() {
		line := sc.Text()
		pre, post, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		fields := strings.Fields(pre)
		if len(fields) < 3 || fields[2] != want {
			continue
		}
		postFields := strings.Fields(post)
		if len(postFields) < 1 {
			continue
		}
		fsType := postFields[0]
		if kernelVirtualFSNames[fsType] {
			return fsType, true, nil
		}
		if ordinary == "" {
			ordinary = fsType
		}
	}
	if err := sc.Err(); err != nil {
		return "", false, fmt.Errorf("read %s: %w", mountinfoPath, err)
	}
	if ordinary != "" {
		return ordinary, true, nil
	}
	return "", false, nil
}

// rootKernelVirtualFS checks the directory held by root using fstatfs(2).
func rootKernelVirtualFS(root *os.Root) (string, bool, error) {
	dir, err := root.Open(".")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = dir.Close() }()
	return fileKernelVirtualFS(dir)
}

// pathKernelVirtualFS opens path as a root and checks the held descriptor with fstatfs(2).
func pathKernelVirtualFS(path string) (string, bool, error) {
	root, err := openRoot(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			var st unix.Stat_t
			if unix.Lstat(path, &st) == nil {
				if fsType, found, _ := mountinfoFSType(st.Dev); found && kernelVirtualFSNames[fsType] {
					return fsType, true, nil
				}
			}
		}
		return "", false, err
	}
	defer func() { _ = root.Close() }()
	return rootKernelVirtualFS(root)
}

// pathKernelVirtualFSWithTimeout runs probeKernelFS(path) bounded by rootProbeTimeout
// and ctx cancellation so a dead hard NFS mount cannot block engine start or upgrade.
func pathKernelVirtualFSWithTimeout(ctx context.Context, path string) (string, bool, error) {
	type res struct {
		name     string
		isKernel bool
		err      error
	}
	probe := probeKernelFS
	ch := make(chan res, 1)
	go func() {
		name, isKernel, err := probe(path)
		ch <- res{name, isKernel, err}
	}()
	timer := time.NewTimer(rootProbeTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.name, r.isKernel, r.err
	case <-timer.C:
		return "", false, errRootNotResponding
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
}
