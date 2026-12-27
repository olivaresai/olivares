// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && amd64

#include "textflag.h"

// func rawInt80Getpid() int64
// Executes an i386 int 0x80 getpid syscall (eax = 20) directly to verify that
// the offline seccomp arch check kills foreign-ABI syscalls on amd64.
TEXT ·rawInt80Getpid(SB), NOSPLIT, $0-8
	MOVL $20, AX
	INT  $0x80
	MOVQ AX, ret+0(FP)
	RET
