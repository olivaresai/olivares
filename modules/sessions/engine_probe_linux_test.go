// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func init() {
	moreEngineProbes = func(pid string, errnoName func(error) string) {
		list := func(name, path string) {
			d, err := os.Open(path)
			if err != nil {
				fmt.Println(name, errnoName(err))
				return
			}
			defer d.Close()
			if _, err := d.Readdirnames(-1); err != nil {
				fmt.Println(name, errnoName(err))
				return
			}
			fmt.Println(name, "ok")
		}
		read := func(name, path string) {
			if _, err := os.ReadFile(path); err != nil {
				fmt.Println(name, errnoName(err))
				return
			}
			fmt.Println(name, "ok")
		}
		link := func(name, path string) {
			if _, err := os.Readlink(path); err != nil {
				fmt.Println(name, errnoName(err))
				return
			}
			fmt.Println(name, "ok")
		}
		list("fd", "/proc/"+pid+"/fd")
		link("fd-0", "/proc/"+pid+"/fd/0")
		list("fdinfo", "/proc/"+pid+"/fdinfo")
		read("fdinfo-0", "/proc/"+pid+"/fdinfo/0")
		read("cmdline", "/proc/"+pid+"/cmdline")
		link("root", "/proc/"+pid+"/root")
		link("cwd", "/proc/"+pid+"/cwd")
		var target int
		if _, err := fmt.Sscan(pid, &target); err != nil {
			fmt.Println("ptrace", "OTHER:pid")
			return
		}
		if err := unix.PtraceAttach(target); err != nil {
			fmt.Println("ptrace", errnoName(err))
			return
		}
		var status unix.WaitStatus
		_, _ = unix.Wait4(target, &status, unix.WALL, nil)
		_ = unix.PtraceDetach(target)
		fmt.Println("ptrace", "ok")
	}
}
