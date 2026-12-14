// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// PersonHomeRetireHelperArg is the first argument that runs the engine binary as the
// person-home retirement helper in olivares_dr_t (coreconfine.StartInDomain). main
// dispatches it before the CLI so the engine's own domain (olivares_t) never lists,
// reads, writes or unlinks inside any person's home.
const PersonHomeRetireHelperArg = "--person-home-retire-v1"

const (
	personHomeRetireMaxRequestBytes = 1 << 20
	personHomeRetireTimeout         = 30 * time.Second
)

type personHomeRetireRequest struct {
	AccountsRoot string   `json:"accounts_root"`
	Dirs         []string `json:"dirs"`
}

// personHomeRetireChild resolves the executable and clean environment used to spawn the
// person-home retirement child. Setting HOME=/nonexistent avoids inheriting engine
// environment variables while preventing Go dependency init paths (such as go-homedir)
// from falling back to reading /etc/passwd inside olivares_dr_t (N-DR-PASSWD).
// Tests may replace it.
var personHomeRetireChild = func() (string, []string, error) {
	exe, err := coreconfine.SelfImage()
	return exe, []string{"HOME=/nonexistent"}, err
}

// startPersonHomeRetire starts cmd inside the SELinux domain that owns accounts-tree
// maintenance (olivares_dr_t). Tests may replace it to observe the requested domain.
var startPersonHomeRetire = func(cmd *exec.Cmd) error {
	return coreconfine.StartInDomain(cmd, coreconfine.DRTreeDomain)
}

func validPersonRetireDir(dir string) bool {
	if dir == "" || strings.ContainsAny(dir, "\\\x00") || path.Clean(dir) != dir {
		return false
	}
	parts := strings.Split(dir, "/")
	// A deleted session's own homes on its provider profile, inside the session's entry
	// (.persons/<tenant>/.session-<digest>/profile-homes): the one thing retired below an entry.
	if len(parts) == 4 {
		return parts[0] == accounthome.PersonsDir && parts[3] == accounthome.ProfileHomesDir &&
			accounthome.IsSessionEntry(parts[2]) && validPersonRetireDir(strings.Join(parts[:3], "/"))
	}
	if len(parts) != 3 || (parts[0] != accounthome.PersonsDir && parts[0] != accounthome.GitTrustRootDir) {
		return false
	}
	if parts[1] == "" || parts[1] == "." || parts[1] == ".." || strings.HasPrefix(parts[1], ".") {
		return false
	}
	if parts[2] == "" || parts[2] == "." || parts[2] == ".." {
		return false
	}
	if parts[0] == accounthome.GitTrustRootDir && strings.HasPrefix(parts[2], ".") {
		return false
	}
	return true
}

func removePersonDirsDirect(accountsRoot string, dirs []string) error {
	if accountsRoot == "" || len(dirs) == 0 {
		return nil
	}
	for _, dir := range dirs {
		if !validPersonRetireDir(dir) {
			return fmt.Errorf("sessions: invalid person-home retirement path %q", dir)
		}
	}
	root, err := os.OpenRoot(accountsRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sessions: open the accounts root: %w", err)
	}
	defer root.Close()
	var errs []error
	synced := map[string]bool{}
	for _, dir := range dirs {
		if err := root.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("sessions: remove a home of the removed person: %w", err))
		}
		parent := path.Dir(dir)
		if !synced[parent] {
			synced[parent] = true
			if err := syncAccountDir(root, parent); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("sessions: record the removal of the removed person's homes: %w", err))
			}
		}
	}
	return errors.Join(errs...)
}

// RunPersonHomeRetireHelper executes one person-home retirement request read as JSON from
// stdin, removing only validated .persons/<tenant>/<entry> or .git-trust/<tenant>/<person>
// directories, or a session entry's profile-homes directory, beneath the accounts root. It
// returns 0 on success and 1 on failure (with the error written to stderr).
func RunPersonHomeRetireHelper(in io.Reader, stderr io.Writer) int {
	raw, err := io.ReadAll(io.LimitReader(in, personHomeRetireMaxRequestBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "sessions: read person-home retirement request: %v\n", err)
		return 1
	}
	if len(raw) > personHomeRetireMaxRequestBytes {
		fmt.Fprintln(stderr, "sessions: person-home retirement request too large")
		return 1
	}
	var req personHomeRetireRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		fmt.Fprintf(stderr, "sessions: decode person-home retirement request: %v\n", err)
		return 1
	}
	if req.AccountsRoot == "" || !filepath.IsAbs(req.AccountsRoot) || len(req.Dirs) == 0 {
		fmt.Fprintln(stderr, "sessions: invalid person-home retirement request")
		return 1
	}
	if err := removePersonDirsDirect(req.AccountsRoot, req.Dirs); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// retirePersonHomesInDomain spawns this binary as PersonHomeRetireHelperArg inside
// olivares_dr_t so olivares_t never lists, reads, writes or unlinks inside any person's
// home. Where SELinux or the Olivares policy is absent, StartInDomain starts the child
// directly so the same path runs everywhere.
func retirePersonHomesInDomain(accountsRoot string, dirs []string) error {
	if accountsRoot == "" || len(dirs) == 0 {
		return nil
	}
	if _, err := os.Stat(accountsRoot); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, dir := range dirs {
		if !validPersonRetireDir(dir) {
			return fmt.Errorf("sessions: invalid person-home retirement path %q", dir)
		}
	}
	exe, env, err := personHomeRetireChild()
	if err != nil {
		return fmt.Errorf("sessions: locate engine executable for person-home retirement: %w", err)
	}
	payload, err := json.Marshal(personHomeRetireRequest{
		AccountsRoot: accountsRoot,
		Dirs:         dirs,
	})
	if err != nil {
		return fmt.Errorf("sessions: encode person-home retirement request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), personHomeRetireTimeout)
	defer cancel()
	// #nosec G204 -- exe is os.Executable() with one fixed internal helper flag; paths travel on stdin JSON and are re-validated via os.OpenRoot.
	cmd := exec.CommandContext(ctx, exe, PersonHomeRetireHelperArg)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := startPersonHomeRetire(cmd); err != nil {
		return fmt.Errorf("sessions: start person-home retirement helper: %w", err)
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("sessions: person-home retirement helper failed: %s (%w)", msg, err)
		}
		return fmt.Errorf("sessions: person-home retirement helper failed: %w", err)
	}
	return nil
}
