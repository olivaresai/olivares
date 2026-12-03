// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// launchPTY attaches a local Unix PTY as the child's stdin/stdout in raw mode.
// stderr stays a pipe so the two streams remain distinct on the bridge.
// Closing stdin on Stop does not close the master: that would also tear down
// the stdout pump before SIGTERM has a chance to flush.
func (pr *procRunner) launchPTY(cmd *exec.Cmd, waitDelay time.Duration, stripImages bool, release func(), killTreeOnExit bool, scope func(*exec.Cmd) bool) (*procProcess, error) {
	master, slave, err := openLocalPTY()
	if err != nil {
		return nil, fmt.Errorf("sessions: local PTY: %w", err)
	}
	cmd.Stdin = slave
	cmd.Stdout = slave
	stderr, stderrWrite, err := os.Pipe()
	if err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, fmt.Errorf("sessions: stderr pipe: %w", err)
	}
	defer stderrWrite.Close()
	cmd.Stderr = stderrWrite
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0 // stdin is the slave, so the child's fd 0 is the tty
	cmd.Cancel = func() error { return procGroupKill(cmd) }
	program := specProgram(cmd) // the guard replaces cmd.Path
	engine, err := watchEngine(cmd, killTreeOnExit)
	if err != nil {
		_ = stderr.Close()
		_ = master.Close()
		_ = slave.Close()
		return nil, fmt.Errorf("sessions: start %q: %w", program, err)
	}
	if engine != nil {
		cmd.Cancel = func() error { engine.endLifetime(); return nil }
	}
	scoped := scope != nil && scope(cmd)
	if err := startSession(cmd, scoped); err != nil {
		engine.close()
		_ = stderr.Close()
		_ = master.Close()
		_ = slave.Close()
		return nil, fmt.Errorf("sessions: start %q: %w", program, err)
	}
	engine.started()
	cmd.Env = nil
	_ = slave.Close()
	stdin := ptyWriter{f: master}
	return pr.watch(cmd, stdin, stripImagesFrom(master, stripImages), stderr, waitDelay, release, engine), nil
}

func openLocalPTY() (master, slave *os.File, err error) {
	master, slave, err = openPTYPair()
	if err != nil {
		return nil, nil, err
	}
	if err := setRaw(int(slave.Fd())); err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// openPTYPair opens a pty in the kernel's default (cooked) mode at 80x24: the line
// discipline a login shell expects. An agent tool wants it raw (openLocalPTY).
func openPTYPair() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	_ = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	return master, slave, nil
}

func setRaw(fd int) error {
	tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	tio.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	tio.Oflag &^= unix.OPOST
	tio.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	tio.Cflag &^= unix.CSIZE | unix.PARENB
	tio.Cflag |= unix.CS8
	tio.Cc[unix.VMIN] = 1
	tio.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(fd, unix.TCSETS, tio)
}

// ptyWriter writes to the PTY master. Close is a no-op so Stop can SIGTERM
// without cutting the stdout pump. The master is closed as stdout on the last
// teardown rung.
type ptyWriter struct{ f *os.File }

func (w ptyWriter) Write(p []byte) (int, error) { return w.f.Write(p) }
func (ptyWriter) Close() error                  { return nil }
func (w ptyWriter) SetWriteDeadline(t time.Time) error {
	return w.f.SetWriteDeadline(t)
}
