// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// engineProbe is the probe a session child runs (TestMain «fixture-engine-probe <engine pid>
// <marker address> <marker length>»): it tries each read itself and prints one line per probe,
// «<name> ok [hex]» or «<name> <ERRNO>», then «probe-done». A probe that did not run prints
// nothing, so the test tells «the tool did not run» from «the read was refused».
func engineProbe(args []string) int {
	if len(args) != 3 {
		fmt.Println("probe-usage")
		return 2
	}
	pid := args[0]
	addr, err1 := strconv.ParseUint(args[1], 16, 64)
	size, err2 := strconv.Atoi(args[2])
	if err1 != nil || err2 != nil || size <= 0 {
		fmt.Println("probe-usage")
		return 2
	}
	errnoName := func(err error) string {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return unix.ErrnoName(errno)
		}
		return "OTHER:" + strings.ReplaceAll(err.Error(), " ", "_")
	}
	read := func(name, path string) {
		if _, err := os.ReadFile(path); err != nil {
			fmt.Println(name, errnoName(err))
			return
		}
		fmt.Println(name, "ok")
	}
	read("self-environ", "/proc/self/environ")
	read("environ", "/proc/"+pid+"/environ")
	read("maps", "/proc/"+pid+"/maps")
	f, err := os.Open("/proc/" + pid + "/mem")
	if err != nil {
		fmt.Println("mem-open", errnoName(err))
	} else {
		fmt.Println("mem-open ok")
		buf := make([]byte, size)
		n, err := unix.Pread(int(f.Fd()), buf, int64(addr))
		switch {
		case err != nil:
			fmt.Println("mem-read", errnoName(err))
		case n == 0:
			fmt.Println("mem-read EMPTY")
		default:
			fmt.Println("mem-read ok", hex.EncodeToString(buf[:n]))
		}
		_ = f.Close()
	}
	if moreEngineProbes != nil {
		moreEngineProbes(pid, errnoName)
	}
	fmt.Println("probe-done")
	return 0
}

// moreEngineProbes asks what only Linux can ask of the engine's process (its fd and fdinfo,
// cmdline, root and cwd links, ptrace); set by engine_probe_linux_test.go.
var moreEngineProbes func(pid string, errnoName func(error) string)
