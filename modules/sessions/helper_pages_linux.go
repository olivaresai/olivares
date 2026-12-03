// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"runtime/debug"
	"strconv"

	"golang.org/x/sys/unix"
)

// releaseStartupPages gives back the memory a session helper (the session guard and the process
// init, each the whole engine binary re-executed) used to start and no longer needs. Go's runtime
// start and the init of every package linked into the engine touch tens of megabytes of the
// binary's text and read-only data and leave a heap of temporaries behind; the helper then waits
// in wait4 for the whole session. Measured on a CI host with idle guards: of the 89856 kB one
// held resident, 59916 kB were those clean file pages, and Row 7b of the speed rows counts every
// helper's private heap in each session's proportional size.
//
// The file pages: only private, read-only mappings of the executable itself are released, and
// only those whose smaps show no anonymous (copy-on-write) page, so every page is the file's own
// content: MADV_DONTNEED only drops it from this process, and the kernel reads it back from the
// page cache the next time the helper touches it. Writable mappings (data, bss, heap, stacks) are
// never touched. The heap: a collection returns the pages its free spans hold to the system
// (debug.FreeOSMemory); what is still in use stays. Both are best effort: what cannot be read or
// released stays resident, as it was before.
func releaseStartupPages() {
	if exe, err := os.Readlink("/proc/self/exe"); err == nil {
		if f, err := os.Open("/proc/self/smaps"); err == nil {
			spans := releasableSpans(f, exe)
			_ = f.Close()
			for _, s := range spans {
				_, _, _ = unix.Syscall(unix.SYS_MADVISE, s.start, s.end-s.start, unix.MADV_DONTNEED)
			}
		}
	}
	debug.FreeOSMemory()
}

// span is one mapping's address range, [start, end).
type span struct{ start, end uintptr }

// releasableSpans reads smaps (as /proc/self/smaps prints it) line by line, without holding the
// file, and returns the mappings releaseStartupPages may drop: mapped from exe (the target of
// /proc/self/exe, " (deleted)" included when the binary was replaced, as the kernel prints both),
// private, not writable, and with an "Anonymous: 0 kB" line: a mapping whose fields were not read
// is not known clean and stays.
func releasableSpans(smaps io.Reader, exe string) []span {
	var out []span
	var cur span
	candidate, clean := false, false // clean: its "Anonymous: 0 kB" line was read
	flush := func() {
		if candidate && clean {
			out = append(out, cur)
		}
		candidate, clean = false, false
	}
	sc := bufio.NewScanner(smaps)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if key, value, ok := bytes.Cut(line, []byte(":")); ok && bytes.IndexByte(key, ' ') < 0 && bytes.IndexByte(key, '-') < 0 {
			// A field of the current mapping, as "Anonymous:      4 kB".
			if candidate && string(key) == "Anonymous" {
				f := bytes.Fields(value)
				clean = len(f) > 0 && string(f[0]) == "0"
				candidate = clean
			}
			continue
		}
		flush()
		// A mapping's header: "start-end perms offset dev inode [path]".
		f := bytes.Fields(line)
		if len(f) < 6 {
			continue
		}
		perms := f[1]
		if len(perms) != 4 || perms[0] != 'r' || perms[1] != '-' || perms[3] != 'p' {
			continue
		}
		if string(bytes.Join(f[5:], []byte(" "))) != exe {
			continue
		}
		lo, hi, ok := bytes.Cut(f[0], []byte("-"))
		if !ok {
			continue
		}
		start, err1 := strconv.ParseUint(string(lo), 16, 64)
		end, err2 := strconv.ParseUint(string(hi), 16, 64)
		if err1 != nil || err2 != nil || end <= start {
			continue
		}
		cur = span{start: uintptr(start), end: uintptr(end)}
		candidate = true
	}
	flush()
	if sc.Err() != nil {
		return nil // a cut read could have hidden an Anonymous line: release nothing
	}
	return out
}
