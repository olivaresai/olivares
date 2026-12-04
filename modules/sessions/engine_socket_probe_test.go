// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// engineSocketProbe is the probe a session child runs (TestMain «fixture-engine-socket-probe
// <socket path>»): whether its /proc/net/unix names the engine's socket path («listed yes|no»,
// or «listed <ERRNO>» when the file cannot be read) and what a connect to that path answers
// («connect ok|<ERRNO>»), then «probe-done».
func engineSocketProbe(args []string) int {
	if len(args) != 1 {
		fmt.Println("probe-usage")
		return 2
	}
	path := args[0]
	errnoName := func(err error) string {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return unix.ErrnoName(errno)
		}
		return "OTHER:" + strings.ReplaceAll(err.Error(), " ", "_")
	}
	if table, err := os.ReadFile("/proc/net/unix"); err != nil {
		fmt.Println("listed", errnoName(err))
	} else if strings.Contains(string(table), path) {
		fmt.Println("listed yes")
	} else {
		fmt.Println("listed no")
	}
	if conn, err := net.DialTimeout("unix", path, 2*time.Second); err != nil {
		fmt.Println("connect", errnoName(err))
	} else {
		_ = conn.Close()
		fmt.Println("connect ok")
	}
	fmt.Println("probe-done")
	return 0
}
