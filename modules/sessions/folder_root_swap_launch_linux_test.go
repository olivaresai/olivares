// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The two other launches in a registered folder, a session's tool and the SFTP server, with
// the folder's root swapped for a link to another person's home once the launch was
// resolved: neither may be granted, or started in, what the name leads to now.

// swapForAnasHome resolves folder b for a launch and then swaps its root for a link to
// Ana's home.
func swapForAnasHome(t *testing.T) (*Module, *resolvedWorkspace, string) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	m, tenant, folder, realB, anaHome := terminalSwapNode(t)
	ws, err := m.resolveLaunchWorkspace(context.Background(), tenant, folder.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	if err := os.Rename(realB, realB+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(anaHome, realB); err != nil {
		t.Fatal(err)
	}
	return m, ws, anaHome
}

func TestASessionInAFolderSwappedAfterItsLaunchWasResolvedIsNotWhereItsToolRuns(t *testing.T) {
	m, ws, anaHome := swapForAnasHome(t)
	spec := m.childSpec(CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, childDecision{ws: ws})
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `cat note 2>/dev/null && echo READ-ANA; echo x > planted 2>/dev/null && echo WROTE-ANA; true`}
	spec.NetworkPolicy = nil // the folder is what is asked here, not the tool's network
	proc, err := NewProcRunner().Launch(context.Background(), spec)
	if err != nil {
		t.Logf("launch refused: %v", err)
	} else {
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		_, _ = proc.Wait()
		t.Logf("the tool said:\n%s", out.String())
		if strings.Contains(out.String(), "READ-ANA") || strings.Contains(out.String(), "ana-private") {
			t.Errorf("the session's tool in folder b, its root swapped after the launch was resolved, read Ana's note:\n%s", out.String())
		}
		if strings.Contains(out.String(), "WROTE-ANA") {
			t.Errorf("the session's tool in folder b, its root swapped after the launch was resolved, wrote into Ana's home:\n%s", out.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(anaHome, "planted")); err == nil {
		t.Error("a file was planted in Ana's home")
	}
}

// sftpAsk sends one SFTP request and returns the type and body of the answer.
func sftpAsk(child *sftpChild, kind byte, body []byte) (byte, []byte, error) {
	packet := binary.BigEndian.AppendUint32(nil, uint32(1+len(body)))
	packet = append(append(packet, kind), body...)
	if _, err := child.stdin.Write(packet); err != nil {
		return 0, nil, err
	}
	var size [4]byte
	if _, err := io.ReadFull(child.stdout, size[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > 1<<20 {
		return 0, nil, fmt.Errorf("an answer of %d bytes", n)
	}
	answer := make([]byte, n)
	if _, err := io.ReadFull(child.stdout, answer); err != nil {
		return 0, nil, err
	}
	return answer[0], answer[1:], nil
}

// sftpText is s as the protocol writes a string.
func sftpText(s string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...)
}

func TestAnSFTPServerOfAFolderSwappedAfterItsLaunchWasResolvedServesNothingOfTheLink(t *testing.T) {
	useTestSFTPServer(t)
	program, err := findSFTPServer()
	if err != nil {
		t.Fatal(err)
	}
	m, ws, anaHome := swapForAnasHome(t)
	child, err := m.startSFTPChild(context.Background(), ws, program, false)
	if err != nil {
		t.Logf("the SFTP server was refused: %v", err)
		return
	}
	stop := time.AfterFunc(20*time.Second, child.cancel) // a server that never answers ends the reads below
	t.Cleanup(func() {
		stop.Stop()
		child.cancel()
		_ = child.stdin.Close()
		_ = child.stdout.Close()
		_ = child.cmd.Wait()
		child.release()
	})
	const (
		fxInit, fxOpen, fxRead, fxHandle, fxData = 1, 3, 5, 102, 103
		readFlag, writeCreateFlags               = 0x01, 0x02 | 0x08
	)
	if _, _, err := sftpAsk(child, fxInit, binary.BigEndian.AppendUint32(nil, 3)); err != nil {
		t.Logf("the SFTP server did not start: %v", err)
		return
	}
	open := func(id uint32, name string, flags uint32) (byte, []byte, error) {
		body := append(binary.BigEndian.AppendUint32(nil, id), sftpText(name)...)
		body = binary.BigEndian.AppendUint32(body, flags)
		return sftpAsk(child, fxOpen, binary.BigEndian.AppendUint32(body, 0))
	}
	// The names are relative: the server's own start directory, as a client first sees it.
	if kind, answer, err := open(1, "note", readFlag); err == nil && kind == fxHandle && len(answer) > 4 {
		body := append(binary.BigEndian.AppendUint32(nil, 2), answer[4:]...) // the handle, as it was answered
		body = binary.BigEndian.AppendUint64(body, 0)
		kind, data, err := sftpAsk(child, fxRead, binary.BigEndian.AppendUint32(body, 4096))
		t.Logf("read of note = type %d %q %v", kind, data, err)
		if err == nil && kind == fxData && strings.Contains(string(data), "ana-private") {
			t.Errorf("the SFTP server of folder b, its root swapped after the launch was resolved, served Ana's note: %q", data)
		}
	} else {
		t.Logf("open of note = type %d %v", kind, err)
	}
	kind, _, err := open(3, "planted", writeCreateFlags)
	t.Logf("open of a new file for writing = type %d %v", kind, err)
	if _, err := os.Lstat(filepath.Join(anaHome, "planted")); err == nil {
		t.Error("the SFTP server of folder b, its root swapped after the launch was resolved, planted a file in Ana's home")
	}
}
