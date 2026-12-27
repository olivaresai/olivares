// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package secure

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/airgap"
)

// startDNS01Helper starts the engine's binary as the DNS-01 helper with exactly env, hands it the
// socket pair's end and one /dev/null placeholder per memory file, and sends it the files'
// content once it reports itself non-dumpable. The engine's own descriptors are close-on-exec:
// a session or any other child started meanwhile inherits none of them.
func startDNS01Helper(env []string, files [][]byte) (*dns01HelperProvider, error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	// Non-blocking, so the engine's end takes deadlines; the helper's end stays blocking.
	if err := unix.SetNonblock(pair[0], true); err != nil {
		_, _ = unix.Close(pair[0]), unix.Close(pair[1])
		return nil, err
	}
	conn := os.NewFile(uintptr(pair[0]), "acme-dns01")
	extra := []*os.File{os.NewFile(uintptr(pair[1]), "acme-dns01-helper")}
	closeExtra := func() {
		for _, f := range extra {
			_ = f.Close()
		}
		extra = nil
	}
	defer closeExtra()
	for range files {
		// Reserves the helper's descriptor number for a memory file; nothing is written to it.
		null, err := os.Open(os.DevNull)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		extra = append(extra, null)
	}
	cmd := exec.Command(dns01HelperExecutable, DNS01HelperArg)
	cmd.Env = env // never nil: a nil Env would inherit the engine's
	cmd.Dir = "/"
	cmd.ExtraFiles = extra
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	closeExtra()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	p := &dns01HelperProvider{conn: conn, lines: &lineReader{r: conn}, wait: func(grace time.Duration) {
		select {
		case <-done:
		case <-time.After(grace):
			_ = cmd.Process.Kill()
			<-done
		}
	}}
	if err := conn.SetDeadline(time.Now().Add(dns01OpTimeout)); err != nil {
		_ = p.Close()
		return nil, errDNS01Helper
	}
	if ready, err := p.lines.reply(); err != nil || !ready.Ready {
		_ = p.Close()
		return nil, errDNS01Helper
	}
	reply, err := p.exchange(dns01Request{Op: dns01CodeConfigure, Files: files})
	if err != nil || !reply.OK {
		_ = p.Close()
		return nil, errDNS01Configure
	}
	p.timeout, p.interval = reply.Timeout, reply.Interval
	return p, nil
}

// RunDNS01Helper is the DNS-01 helper: the engine's binary started by startDNS01Helper. It builds
// one provider of acmeHelperCatalog from its environment and the memory files it fills, then
// presents and cleans up challenge records on request until the engine closes the socket. It
// answers fixed codes only and writes nothing to its standard streams.
func RunDNS01Helper() int {
	// First of all: not dumpable, so its /proc entries (descriptors, environment, memory) are
	// root's, and no other process of the same user opens a memory file through them.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return 70
	}
	log.SetOutput(io.Discard)
	airgap.FenceDefaultTransport() // the engine's guard is not in this process
	def, ok := acmeHelperCatalog[os.Getenv(dns01HelperProviderEnv)]
	n, err := strconv.Atoi(os.Getenv(dns01HelperFilesEnv))
	if !ok || err != nil || n != len(def.files) || !dns01HelperDescriptors(n) {
		return 64
	}
	conn := os.NewFile(dns01ControlFD, "acme-dns01")
	lines := &lineReader{r: conn}
	send := func(r dns01Reply) bool {
		raw, err := json.Marshal(r)
		if err != nil {
			return false
		}
		_, err = conn.Write(append(raw, '\n'))
		return err == nil
	}
	if !send(dns01Reply{Ready: true}) {
		return 0
	}
	req, ok := readDNS01Request(lines)
	if !ok || req.Op != dns01CodeConfigure || len(req.Files) != n {
		send(dns01Reply{Code: dns01CodeProtocol})
		return 0
	}
	provider, err := configureDNS01Helper(def, req.Files)
	if err != nil {
		send(dns01Reply{Code: dns01CodeConfigure})
		return 0
	}
	ready := dns01Reply{OK: true}
	if pt, ok := provider.(challenge.ProviderTimeout); ok {
		ready.Timeout, ready.Interval = pt.Timeout()
	}
	if !send(ready) {
		return 0
	}
	for {
		req, ok := readDNS01Request(lines)
		if !ok {
			return 0 // the engine closed its end, or spoke out of turn
		}
		var err error
		switch req.Op {
		case dns01CodePresent:
			err = provider.Present(req.Domain, req.Token, req.KeyAuth)
		case dns01CodeCleanUp:
			err = provider.CleanUp(req.Domain, req.Token, req.KeyAuth)
		default:
			send(dns01Reply{Code: dns01CodeProtocol})
			return 0
		}
		reply := dns01Reply{OK: err == nil}
		if err != nil {
			reply.Code = req.Op
		}
		if !send(reply) {
			return 0
		}
	}
}

// dns01HelperDescriptors checks what the engine handed over and marks it close-on-exec: the
// socket at dns01ControlFD and n /dev/null placeholders after it.
func dns01HelperDescriptors(n int) bool {
	var st unix.Stat_t
	if unix.Fstat(dns01ControlFD, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return false
	}
	var null unix.Stat_t
	if unix.Stat(os.DevNull, &null) != nil {
		return false
	}
	for i := range n {
		if unix.Fstat(dns01FirstFileFD+i, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR || st.Rdev != null.Rdev {
			return false
		}
	}
	for fd := dns01ControlFD; fd < dns01FirstFileFD+n; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
			return false
		}
	}
	return true
}

// readDNS01Request reads one request and wipes the line it came in.
func readDNS01Request(lines *lineReader) (dns01Request, bool) {
	raw, err := lines.line()
	if err != nil {
		return dns01Request{}, false
	}
	defer clear(raw)
	var req dns01Request
	if json.Unmarshal(raw, &req) != nil {
		return dns01Request{}, false
	}
	return req, true
}

// configureDNS01Helper writes each file into a sealed memory file at its reserved descriptor,
// builds the provider, and drops every memory file before it returns, built or not: the
// providers read their files while they are built.
func configureDNS01Helper(def acmeHelperDefinition, files [][]byte) (challenge.Provider, error) {
	defer dropDNS01Memfds()
	defer func() {
		for _, data := range files {
			clear(data) // every file, also those after one that failed
		}
	}()
	for i, data := range files {
		err := fillDNS01Memfd(dns01FirstFileFD+i, data)
		if err != nil {
			return nil, err
		}
	}
	return def.start()
}

func fillDNS01Memfd(target int, data []byte) error {
	fd, err := unix.MemfdCreate(dns01MemfdName, unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	for rest := data; len(rest) > 0; {
		n, err := unix.Write(fd, rest)
		if err != nil {
			return err
		}
		rest = rest[n:]
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_WRITE|unix.F_SEAL_SEAL); err != nil {
		return err
	}
	return unix.Dup3(fd, target, unix.O_CLOEXEC)
}

// dropDNS01Memfds puts /dev/null in place of every descriptor of this process that refers to one
// of its memory files: the reserved ones and any a provider opened through /proc/self/fd and
// kept. The numbers stay taken, so a file object a library leaked never closes a descriptor
// opened later under the same number.
func dropDNS01Memfds() {
	null, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(null)
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return
	}
	for _, e := range entries {
		fd, err := strconv.Atoi(e.Name())
		if err != nil || fd == null {
			continue
		}
		if target, err := os.Readlink("/proc/self/fd/" + e.Name()); err == nil && strings.HasPrefix(target, "/memfd:"+dns01MemfdName) {
			_ = unix.Dup3(null, fd, unix.O_CLOEXEC)
		}
	}
}
