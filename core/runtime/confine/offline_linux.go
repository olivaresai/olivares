// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux VFS/inode-mutating ioctl request codes (identical on 64-bit amd64 and arm64
// because _IOW encodes sizeof(long)=8, sizeof(int)=4, sizeof(struct fsxattr)=28,
// sizeof(struct fscrypt_policy_v1)=12, sizeof(struct fsverity_enable_arg)=128).
// Verified against <linux/fs.h>, <linux/fscrypt.h>, and <linux/fsverity.h>.
const (
	fsIocSetFlags            uint32 = 0x40086602 // FS_IOC_SETFLAGS
	fsIoc32SetFlags          uint32 = 0x40046602 // FS_IOC32_SETFLAGS
	fsIocFsSetXattr          uint32 = 0x401c5820 // FS_IOC_FSSETXATTR
	fsIocSetVersion          uint32 = 0x40087602 // FS_IOC_SETVERSION
	fsIoc32SetVersion        uint32 = 0x40047602 // FS_IOC32_SETVERSION
	fsIocSetEncryptionPolicy uint32 = 0x800c6613 // FS_IOC_SET_ENCRYPTION_POLICY
	fsIocEnableVerity        uint32 = 0x40806685 // FS_IOC_ENABLE_VERITY
	fiClone                  uint32 = 0x40049409 // FICLONE
	fiCloneRange             uint32 = 0x4020940d // FICLONERANGE
	fiDedupeRange            uint32 = 0xc0189436 // FIDEDUPERANGE
)

// installSeccompFilter attaches filter to every thread in the calling process via
// seccomp(SECCOMP_SET_MODE_FILTER, SECCOMP_FILTER_FLAG_TSYNC, ...) so no helper
// thread (including Go runtime threads) can survive without the filter. If an outer
// container or custom systemd unit blocks seccomp(2) itself (ENOSYS/EPERM) while
// admitting prctl(PR_SET_SECCOMP), fall back to prctl on the locked OS thread (execve
// terminates all other helper threads before the target program starts); if prctl
// also fails (for example when no_new_privs is absent), the refusal propagates.
func installSeccompFilter(filter []unix.SockFilter) error {
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	r, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	if errno == 0 {
		if r != 0 {
			return fmt.Errorf("seccomp TSYNC failed on thread %d", r)
		}
		return nil
	}
	if errno == unix.ENOSYS || errno == unix.EPERM {
		return unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0)
	}
	return errno
}

// denyNetwork is installed only in the re-exec helper, on its locked OS thread (and
// synchronized to every thread of the helper process with SECCOMP_FILTER_FLAG_TSYNC).
// The converter inherits pipes, not sockets. Deny creation and use of sockets,
// alternate paths for obtaining another process's descriptors, and cross-process
// signaling.
//
// Foreign ABIs (checked before any syscall number so numbering cannot be walked around):
//   - amd64: seccomp_data.arch != AUDIT_ARCH_X86_64 -> SECCOMP_RET_KILL_PROCESS (kills i386 int 0x80 / compat);
//     seccomp_data.nr & 0x40000000 (__X32_SYSCALL_BIT) -> SECCOMP_RET_KILL_PROCESS (kills x32).
//   - arm64: seccomp_data.arch != AUDIT_ARCH_AARCH64 -> SECCOMP_RET_KILL_PROCESS (kills AArch32 compat).
//
// Complete Linux 6.1 through 6.19 enumeration (amd64 and arm64; golang.org/x/sys v0.50.0,
// syscalls up to 471):
//
//  1. Cross-process same-UID signaling (always active for Policy.Offline, closing the gap
//     below Landlock ABI 6 where LANDLOCK_SCOPE_SIGNAL does not exist; fork/vfork/clone3
//     and non-CLONE_THREAD clone are denied so os.Getpid() is the sole tgid of the child
//     and all its worker threads):
//     - kill(2) (amd64 62, arm64 129): args[0] low 32 bits (pid_t) must equal own tgid, else EPERM
//     (blocks sibling/engine pid, 0, -1, and -pgid).
//     - tgkill(2) (amd64 234, arm64 131): args[0] low 32 bits (tgid) must equal own tgid, else EPERM
//     (allows raise(), abort(), and pthread_kill() within own thread group).
//     - tkill(2) (amd64 200, arm64 130): deprecated; denied with EPERM.
//     - pidfd_send_signal(2) (amd64 424, arm64 424): denied with EPERM.
//     - rt_sigqueueinfo(2) (amd64 129, arm64 138): denied with EPERM.
//     - rt_tgsigqueueinfo(2) (amd64 297, arm64 240): denied with EPERM.
//     - process_madvise(2) (amd64 440, arm64 440) and process_mrelease(2) (amd64 448, arm64 448):
//     cross-process pidfd memory operations; denied with EPERM.
//
//  2. When readOnly is true (Policy.Offline with no writable filesystem grant: ReadWrite,
//     NoDelete, KeepWritable, and OwnTemp are all empty — writable devices such as /dev/null
//     do NOT disable this filter), the filter also closes every file-content truncation and
//     attribute mutation path on every Landlock ABI (ABI 3+ stays active as
//     the second lock where the kernel has it):
//
//     2a. File-content mutation / truncation without a write-opened descriptor:
//     - truncate(2) (amd64 76, arm64 45): path-based truncation via security_path_truncate, which
//     Landlock ABI 1-2 does not hook -> denied with EPERM.
//     - ftruncate(2) (amd64 77, arm64 46): requires a writable descriptor (cannot exist on regular
//     files, below), also denied with EPERM for defense in depth.
//     - fallocate(2) (amd64 285, arm64 47): hole-punch/collapse/zero/extend -> denied with EPERM.
//     - creat(2) (amd64 85; absent on arm64): equivalent to open(..., O_CREAT|O_WRONLY|O_TRUNC) -> EPERM.
//     - open(2) (amd64 2; absent on arm64): args[1] (offset 24, low 32 bits) & O_TRUNC != 0 -> EPERM.
//     - openat(2) (amd64 257, arm64 56): args[2] (offset 32, low 32 bits) & O_TRUNC != 0 -> EPERM.
//     - openat2(2) (amd64 437, arm64 437): struct open_how* cannot be dereferenced by BPF ->
//     returns ENOSYS so libc/Python fall back to openat.
//     - open_by_handle_at(2) (amd64 304, arm64 265): bypasses path lookup if CAP_DAC_READ_SEARCH
//     were held -> denied with EPERM for defense in depth.
//     - io_uring_setup/enter/register (amd64 & arm64 425/426/427): async bypass -> denied with EPERM.
//     - write/pwrite64/writev/pwritev/pwritev2/copy_file_range/sendfile/splice/vmsplice/tee/
//     mmap(PROT_WRITE|MAP_SHARED): require an open writable descriptor on a target regular file.
//     No writable regular-file descriptor can exist: Landlock ABI 1+ has zero writable filesystem
//     grants; CloseExtraFDsOnExec() closes every fd >= 3 before execve; the child inherits only
//     stdin/stdout/stderr pipes; and socket/pidfd_getfd/ptrace/process_vm_writev are denied.
//     - truncate64/ftruncate64: 32-bit ABIs only, killed by the foreign-ABI check above.
//
//     2b. The other calls that change a file; the converter needs none of them:
//     - chmod(2) (amd64 90; absent on arm64), fchmod(2) (amd64 91, arm64 52),
//     fchmodat(2) (amd64 268, arm64 53), fchmodat2(2) (amd64 452, arm64 452, Linux 6.6) -> EPERM.
//     - chown(2) (amd64 92; absent on arm64), fchown(2) (amd64 93, arm64 55),
//     lchown(2) (amd64 94; absent on arm64), fchownat(2) (amd64 260, arm64 54) -> EPERM.
//     - utime(2) (amd64 132; absent on arm64), utimes(2) (amd64 235; absent on arm64),
//     futimesat(2) (amd64 261; absent on arm64), utimensat(2) (amd64 280, arm64 88) -> EPERM.
//     - setxattr(2) (amd64 188, arm64 5), lsetxattr(2) (amd64 189, arm64 6),
//     fsetxattr(2) (amd64 190, arm64 7), setxattrat(2) (amd64 463, arm64 463, Linux 6.13) -> EPERM.
//     - removexattr(2) (amd64 197, arm64 14), lremovexattr(2) (amd64 198, arm64 15),
//     fremovexattr(2) (amd64 199, arm64 16), removexattrat(2) (amd64 466, arm64 466, Linux 6.13) -> EPERM.
//     - file_setattr(2) (amd64 469, arm64 469, Linux 6.17) -> EPERM.
//     - mount_setattr(2) (amd64 442, arm64 442) and open_tree_attr(2) (amd64 467, arm64 467, Linux 6.15):
//     capability-gated (CAP_SYS_ADMIN already dropped), also denied with EPERM for defense in depth.
//     - chmod32/chown32/fchown32/lchown32/utimensat_time64: 32-bit ABIs only, killed by arch check.
//
//     2c. Inode-mutating ioctl(2) commands (amd64 16, arm64 29; args[1] low 32 bits at offset 24;
//     FS_IOC_SETFLAGS/FS_IOC_FSSETXATTR/FS_IOC_ENABLE_VERITY work on O_RDONLY descriptors):
//     - FS_IOC_SETFLAGS (0x40086602), FS_IOC32_SETFLAGS (0x40046602), FS_IOC_FSSETXATTR (0x401c5820),
//     FS_IOC_SETVERSION (0x40087602), FS_IOC32_SETVERSION (0x40047602),
//     FS_IOC_SET_ENCRYPTION_POLICY (0x800c6613), FS_IOC_ENABLE_VERITY (0x40806685),
//     FICLONE (0x40049409), FICLONERANGE (0x4020940d), FIDEDUPERANGE (0xc0189436) -> EPERM.
//
// Covered by Landlock ABI 1-2 directly (no seccomp needed):
//   - Write opens (O_WRONLY, O_RDWR), file/dir/node creation (O_CREAT, O_TMPFILE, mkdir, mknod, symlink),
//     deletion (unlink, unlinkat, rmdir), and rename/hard-link (rename, renameat, renameat2, link, linkat).
func denyNetwork(readOnly bool) error {
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		return errors.New("offline confinement requires Linux amd64 or arm64")
	}
	myPid := uint32(os.Getpid())
	deny := uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EPERM)
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: arch, Jt: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
	}
	if runtime.GOARCH == "amd64" {
		// Kill x32 ABI syscalls (__X32_SYSCALL_BIT) just like i386 int 0x80 above.
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		)
	}
	for _, nr := range []uint32{
		unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT, unix.SYS_SENDTO, unix.SYS_SENDMSG, unix.SYS_SENDMMSG,
		unix.SYS_SETNS, unix.SYS_UNSHARE, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_GETFD,
		unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
		unix.SYS_PIDFD_SEND_SIGNAL, unix.SYS_TKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO,
		unix.SYS_PROCESS_MADVISE, unix.SYS_PROCESS_MRELEASE,
	} {
		filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr, Jf: 1}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny})
	}
	// Scope kill(pid, sig) and tgkill(tgid, tid, sig) to this process's own tgid.
	// args[0] low 32 bits (offset 16) is the kernel's 32-bit pid_t target; any other
	// value (another process, 0, -1, or -pgid) returns EPERM.
	filter = append(filter,
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_KILL, Jt: 1},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_TGKILL, Jf: 4},
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: myPid, Jt: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	)
	if readOnly {
		roDeny := []uint32{
			unix.SYS_TRUNCATE,
			unix.SYS_FTRUNCATE,
			unix.SYS_FALLOCATE,
			unix.SYS_OPEN_BY_HANDLE_AT,
			unix.SYS_FCHMOD,
			unix.SYS_FCHMODAT,
			unix.SYS_FCHMODAT2,
			unix.SYS_FCHOWN,
			unix.SYS_FCHOWNAT,
			unix.SYS_UTIMENSAT,
			unix.SYS_SETXATTR,
			unix.SYS_LSETXATTR,
			unix.SYS_FSETXATTR,
			unix.SYS_SETXATTRAT,
			unix.SYS_REMOVEXATTR,
			unix.SYS_LREMOVEXATTR,
			unix.SYS_FREMOVEXATTR,
			unix.SYS_REMOVEXATTRAT,
			unix.SYS_FILE_SETATTR,
			unix.SYS_MOUNT_SETATTR,
			unix.SYS_OPEN_TREE_ATTR,
		}
		if runtime.GOARCH == "amd64" {
			const (
				amd64SysCreat     = 85
				amd64SysChmod     = 90
				amd64SysChown     = 92
				amd64SysLchown    = 94
				amd64SysUtime     = 132
				amd64SysUtimes    = 235
				amd64SysFutimesat = 261
			)
			roDeny = append(roDeny,
				amd64SysCreat,
				amd64SysChmod,
				amd64SysChown,
				amd64SysLchown,
				amd64SysUtime,
				amd64SysUtimes,
				amd64SysFutimesat,
			)
		}
		for _, nr := range roDeny {
			filter = append(filter,
				unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr, Jf: 1},
				unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
			)
		}
		// openat2 takes struct open_how* in memory; return ENOSYS so callers fall back to openat.
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_OPENAT2, Jf: 1},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		)
	}
	// Python's format detector uses worker threads. Allow threads, never a
	// new process or a namespace; clone3 falls back to the inspectable clone ABI.
	filter = append(filter,
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_CLONE3, Jf: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_CLONE, Jf: 6},
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: unix.CLONE_NEWUSER | unix.CLONE_NEWNET | unix.CLONE_NEWNS | unix.CLONE_NEWPID | unix.CLONE_NEWIPC | unix.CLONE_NEWUTS | unix.CLONE_NEWCGROUP, Jf: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: unix.CLONE_THREAD, Jt: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	)
	// fork and vfork exist only on amd64; arm64 uses clone, denied above.
	if runtime.GOARCH == "amd64" {
		for _, nr := range []uint32{57, 58} {
			filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr, Jf: 1}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny})
		}
	}
	if readOnly {
		// openat(dirfd, pathname, flags, mode): flags is args[2] (low 32 bits at offset 32).
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_OPENAT, Jf: 4},
			unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 32},
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: uint32(unix.O_TRUNC), Jf: 1},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		)
		// open(pathname, flags, mode) exists only on amd64: flags is args[1] (low 32 bits at offset 24).
		if runtime.GOARCH == "amd64" {
			const amd64SysOpen = 2
			filter = append(filter,
				unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: amd64SysOpen, Jf: 4},
				unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 24},
				unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: uint32(unix.O_TRUNC), Jf: 1},
				unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
				unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
			)
		}
		// ioctl(fd, cmd, arg): cmd is 32-bit unsigned int in args[1] (low 32 bits at offset 24).
		// Block inode-flag, fsxattr, version, fscrypt, fsverity, and clone/dedupe mutating ioctls.
		ioctlDeny := []uint32{
			fsIocSetFlags,
			fsIoc32SetFlags,
			fsIocFsSetXattr,
			fsIocSetVersion,
			fsIoc32SetVersion,
			fsIocSetEncryptionPolicy,
			fsIocEnableVerity,
			fiClone,
			fiCloneRange,
			fiDedupeRange,
		}
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_IOCTL, Jf: uint8(1 + 2*len(ioctlDeny) + 1)},
			unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 24},
		)
		for _, cmd := range ioctlDeny {
			filter = append(filter,
				unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: cmd, Jf: 1},
				unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
			)
		}
		filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	return installSeccompFilter(filter)
}

// denyUnixSockets is installed only in the re-exec helper, on its locked OS thread (and
// synchronized with SECCOMP_FILTER_FLAG_TSYNC), for a child that needs no unix socket
// (Policy.NoUnixSockets): socket(2) and socketpair(2) for AF_UNIX are refused, and so are
// the ways to a unix socket without them: io_uring makes sockets of its own, and pidfd_getfd
// takes another process's descriptor. Every other call, IP sockets included, is left as it
// was. The domain is the low word of the first argument, the only thing a filter can judge:
// it sees a call's registers, never memory they point to, so a connect(2) cannot be judged
// by the path it names.
func denyUnixSockets() error {
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		return errors.New("a child without unix sockets requires Linux amd64 or arm64")
	}
	deny := uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EPERM)
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: arch, Jt: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
	}
	// x32 shares the x86_64 audit arch but has a separate syscall table.
	if runtime.GOARCH == "amd64" {
		filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny})
	}
	for _, nr := range []uint32{unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER, unix.SYS_PIDFD_GETFD} {
		filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr, Jf: 1}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny})
	}
	filter = append(filter,
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_SOCKET, Jt: 1},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_SOCKETPAIR, Jf: 3},
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.AF_UNIX, Jf: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: deny},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	)
	return installSeccompFilter(filter)
}
