// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/secure"
)

// The engine's side of a seedless appliance's host administrator. It holds no privilege: it
// writes one request into the spool directory olivares.service's appliance drop-in gives it, and
// measures the outcome from the host's own files. The appliance's one-shot root helper
// (olivares-host-admin.service, in its own SELinux domain) does the work and checks the gate again.

// hostAdminTimeout bounds the wait for the helper: the path unit starts it at once, and useradd and
// chpasswd take well under a second.
const hostAdminTimeout = 60 * time.Second

// applianceHostAdminSeam is the seam on an AlmaLinux appliance image and nil everywhere else, so
// the route answers 501 and setup keeps its single-use token.
func applianceHostAdminSeam() api.HostAdmin {
	const image = "/etc/olivares-appliance/image"
	data, err := os.ReadFile(image)
	if err != nil || !strings.HasPrefix(string(data), "almalinux10-") || !readApplianceImage(image) {
		return nil
	}
	return &hostAdminSpool{poll: 200 * time.Millisecond, timeout: hostAdminTimeout}
}

type hostAdminSpool struct {
	root    string // "" on a host; a test's directory otherwise
	poll    time.Duration
	timeout time.Duration
}

func (h *hostAdminSpool) path(p string) string { return filepath.Join(h.root, p) }

// State measures the path: the closing marker first (closed for good, whatever wheel holds now),
// then wheel, then whether the spool directory the drop-in makes is there.
func (h *hostAdminSpool) State(context.Context) (api.HostAdminState, error) {
	if _, err := os.Lstat(h.path(secure.HostAdminClosedMarker)); err == nil {
		return api.HostAdminClosed, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	members, err := wheelMembers(h.path("/etc/group"), h.path("/etc/passwd"))
	if err != nil {
		return "", err
	}
	if len(members) > 0 {
		return api.HostAdminExists, nil
	}
	info, err := os.Lstat(h.path(secure.HostAdminSpoolDir))
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return api.HostAdminUnavailable, nil
	} else if err != nil {
		return "", err
	}
	return api.HostAdminOpen, nil
}

// Create writes the request (the account, the hash and the presented token; never a password),
// waits for the helper to finish with it (the helper removes it last, after the marker), and then
// measures: the path closed and the account in wheel.
func (h *hostAdminSpool) Create(ctx context.Context, req api.HostAdminRequest) error {
	dir := h.path(secure.HostAdminSpoolDir)
	final := filepath.Join(dir, secure.HostAdminRequestFile)
	if _, err := os.Lstat(final); err == nil {
		return api.ErrHostAdminBusy
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	staged := final + ".new"
	f, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("stage the host administrator request: %w", err)
	}
	_, werr := f.Write(data)
	if serr := f.Sync(); werr == nil {
		werr = serr
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(staged, final)
	}
	if werr != nil {
		_ = os.Remove(staged)
		return fmt.Errorf("hand the host administrator request over: %w", werr)
	}

	deadline := time.NewTimer(h.timeout)
	defer deadline.Stop()
	tick := time.NewTicker(h.poll)
	defer tick.Stop()
	for {
		if _, err := os.Lstat(final); errors.Is(err, os.ErrNotExist) {
			break
		}
		select {
		case <-ctx.Done():
			_ = os.Remove(final)
			return ctx.Err()
		case <-deadline.C:
			// Taken back, so a helper that starts late finds nothing to do.
			_ = os.Remove(final)
			return errors.New("the host administrator helper did not take the request in time")
		case <-tick.C:
		}
	}

	if _, err := os.Lstat(h.path(secure.HostAdminClosedMarker)); err != nil {
		return fmt.Errorf("the host administrator helper refused or failed: %w", err)
	}
	members, err := wheelMembers(h.path("/etc/group"), h.path("/etc/passwd"))
	if err != nil {
		return err
	}
	for _, m := range members {
		if m == req.Account {
			return nil
		}
	}
	return errors.New("the host administrator helper closed the path, but the account is not in wheel")
}

// wheelMembers lists the accounts in wheel: those its /etc/group entry names, and those whose primary
// group is wheel's gid in /etc/passwd. Both files must be readable.
func wheelMembers(group, passwd string) ([]string, error) {
	var gid string
	var members []string
	if err := scanColonFile(group, func(fields []string) bool {
		if len(fields) != 4 || fields[0] != "wheel" {
			return false
		}
		gid = fields[2]
		for _, m := range strings.Split(fields[3], ",") {
			if m = strings.TrimSpace(m); m != "" {
				members = append(members, m)
			}
		}
		return true
	}); err != nil {
		return nil, err
	}
	err := scanColonFile(passwd, func(fields []string) bool {
		if gid != "" && len(fields) == 7 && fields[3] == gid && fields[0] != "" {
			members = append(members, fields[0])
		}
		return false
	})
	return members, err
}

// scanColonFile calls line for each line of a colon-separated file (at most 1 MiB) until it returns true.
func scanColonFile(path string, line func([]string) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for scanner.Scan() {
		if line(strings.Split(scanner.Text(), ":")) {
			return nil
		}
	}
	return scanner.Err()
}
