// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/license/aptrefresh"
	"github.com/olivaresai/olivares/core/license/dnfrefresh"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// license_connect_repo.go is `license connect apt-refresh|dnf-refresh` without --cycle: the purchaser's run on a
// plain Debian or Fedora host, as root. It does what the Fedora appliance's olivares-entitled-repo does for its
// image, so the purchaser writes no file by hand:
//
//  1. it takes the service's user from the account entry of the data directory's owner, both ids, and refuses root
//     and a data directory its group or others can write;
//  2. it makes the handoff directory, mode 0700, owned by that user;
//  3. it runs the same command with a fresh --cycle as that user, with no supplementary group and the appliance's
//     environment only (entitledrepo.ProductEnv), so the binding, the connected state and the handoff stay the
//     service user's and root never writes into the data directory;
//  4. it reads the handoff under the appliance's custody rules, then writes the repository files of
//     core/license/entitledrepo as root, each atomically and through no symbolic link, and removes the handoff and
//     the handoff directory when it created it.
//
// The credential is in no argument, environment variable, output or error: it goes from the handoff file to the
// root-only repository file. Running it again replaces the same files with the current credential.

// repoHost is the host the purchaser's run acts on; tests replace it.
type repoHost struct {
	root             string // the file system root the repository files are written under
	euid             func() int
	fileUID, fileGID int // the owner of the repository files
	now              func() time.Time
	// account is the uid and gid of the account entry of the given owner, refused when it is root.
	account func(owner int) (uid, gid int, err error)
	// run starts this binary with args as uid:gid, in environ, and returns what it printed on standard output.
	run func(ctx context.Context, uid, gid int, args, environ []string, stderr io.Writer) ([]byte, error)
}

var liveRepoHost = func() repoHost {
	return repoHost{root: "/", euid: os.Geteuid, fileUID: 0, fileGID: 0, now: time.Now,
		account: entitledrepo.LookupServiceAccount, run: runSelfAs}
}

// repoChildTimeout bounds the exchange the service user's run makes; that run has its own 60 s bound.
const repoChildTimeout = 120 * time.Second

// repoReportLimit bounds the report the service user's run prints.
const repoReportLimit = 64 << 10

// repoFormat is what differs between apt and dnf.
type repoFormat struct {
	verb, handoffDir, key string
	files                 func(dir, cycle, origin string, uid int, now time.Time) ([]entitledrepo.File, string, error)
}

func aptRepoFormat() repoFormat {
	return repoFormat{verb: "apt-refresh", handoffDir: aptHandoffDir, key: entitledrepo.APTKey,
		files: func(dir, cycle, origin string, uid int, now time.Time) ([]entitledrepo.File, string, error) {
			d, err := entitledrepo.ReadAPTHandoff(dir, cycle, cycle, uid)
			if err != nil {
				return nil, "", err
			}
			if d.Outcome != aptrefresh.OutcomeIssued {
				return nil, handoffOutcome(string(d.Outcome), d.Code), nil
			}
			files, err := entitledrepo.APT(origin, d, now)
			return files, "", err
		}}
}

func dnfRepoFormat() repoFormat {
	return repoFormat{verb: "dnf-refresh", handoffDir: dnfHandoffDir, key: entitledrepo.DNFKey,
		files: func(dir, cycle, origin string, uid int, now time.Time) ([]entitledrepo.File, string, error) {
			d, err := entitledrepo.ReadDNFHandoff(dir, cycle, cycle, uid)
			if err != nil {
				return nil, "", err
			}
			if d.Outcome != dnfrefresh.OutcomeIssued {
				return nil, handoffOutcome(string(d.Outcome), d.Code), nil
			}
			files, err := entitledrepo.DNF(origin, d, now)
			return files, "", err
		}}
}

func handoffOutcome(outcome string, code *string) string {
	if code != nil {
		return outcome + " (" + *code + ")"
	}
	return outcome
}

// installEntitledRepository is the purchaser's run of f on h.
func installEntitledRepository(cmd *cobra.Command, f repoFormat, dataDir string, h repoHost) error {
	if h.euid() != 0 {
		return exitcode.New(exitcode.Usage, fmt.Errorf("%s without --cycle writes the system's package repository files and must run as root: "+
			"sudo olivares license connect %s --data-dir /var/lib/olivares (the appliance helper gives --cycle and runs it as the service's user)", f.verb, f.verb))
	}
	if strings.TrimSpace(dataDir) == "" {
		// The installed service's, as the other license commands find it (SRV-INSTALL-DATADIR); never
		// root's own directory, whose owner is not the service's user.
		if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
			dataDir = d
		} else if d, found, _ := serviceDataDir(); found {
			dataDir = d
		}
	}
	if strings.TrimSpace(dataDir) == "" {
		return exitcode.New(exitcode.Usage, fmt.Errorf("%s without --cycle needs --data-dir: the data directory of the installed service, /var/lib/olivares on a package install", f.verb))
	}
	// The service user's run starts in /: a relative path would name another directory there.
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--data-dir: %w", err))
	}
	info, err := os.Lstat(dataDir)
	if err != nil || !info.IsDir() {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--data-dir %s is not a directory: give the data directory of the installed service", dataDir))
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("the owner of %s cannot be read", dataDir)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--data-dir %s is writable by its group or others (mode %04o): "+
			"the service's data directory is its user's alone, 0750 on a package install", dataDir, info.Mode().Perm()))
	}
	uid, gid, err := h.account(int(st.Uid))
	if err != nil {
		return exitcode.New(exitcode.Usage, fmt.Errorf("the owner of --data-dir %s is not the service's user: %w", dataDir, err))
	}
	// The repository file names the package repository's OpenPGP public key. A server that has none at that
	// path (the public channel's source file carries its key inside) gets the one this build embeds and
	// verifies the channel with; a key already there is the administrator's and stays.
	var repoKey []entitledrepo.File
	switch ki, err := os.Stat(filepath.Join(h.root, f.key)); {
	case err == nil && ki.Mode().IsRegular():
	case errors.Is(err, fs.ErrNotExist):
		repoKey = []entitledrepo.File{{Path: f.key, Mode: 0o644, Content: entitledrepo.PackageRepositoryKey()}}
	default:
		return exitcode.New(exitcode.Usage, fmt.Errorf("%s is not a readable regular file: it must hold the Olivares package repository's OpenPGP public key, "+
			"which https://packages.olivares.ai/olivares-packages.asc publishes; remove it and run this command again to install that key", f.key))
	}
	created, err := prepareHandoffDir(f.handoffDir, uid, gid)
	if created { // runs after the handoff's own removal below, and removes an empty directory only
		defer func() { _ = os.Remove(f.handoffDir) }()
	}
	if err != nil {
		return err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	cycle := hex.EncodeToString(raw[:])
	defer func() { _ = os.Remove(filepath.Join(f.handoffDir, cycle+".json")) }()

	ctx, cancel := context.WithTimeout(cmd.Context(), repoChildTimeout)
	defer cancel()
	out, runErr := h.run(ctx, uid, gid, []string{"license", "connect", f.verb, "--data-dir", dataDir, "--cycle", cycle},
		entitledrepo.ProductEnv(dataDir, cycle), cmd.ErrOrStderr())
	rep := connectReport{}
	if json.Unmarshal(out, &rep) != nil || rep == nil { // a run that printed no report names no origin, which entitledrepo refuses
		rep = connectReport{}
	}
	origin, _ := rep["endpoint"].(string)
	files, notIssued, err := f.files(f.handoffDir, cycle, origin, uid, h.now())
	switch {
	case err != nil && runErr != nil:
		return exitcode.Or(exitcode.Err, fmt.Errorf("%s handed over nothing usable (%v): %w", f.verb, runErr, err))
	case err != nil:
		return fmt.Errorf("%s: %w", f.verb, err)
	case notIssued != "":
		return exitcode.Or(childExit(runErr), fmt.Errorf("%s obtained no download credential: outcome %s; the repository files are as they were", f.verb, notIssued))
	}
	files = append(repoKey, files...) // the key before the file that names it
	if err := entitledrepo.Write(h.root, files, h.fileUID, h.fileGID); err != nil {
		return err
	}
	written := make([]string, 0, len(files))
	for _, file := range files {
		written = append(written, file.Path)
	}
	rep["repository_files"] = written
	return renderConnect(cmd, rep)
}

// childExit is the exit code the service user's run returned, or 1.
func childExit(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() > 0 {
		return ee.ExitCode()
	}
	return exitcode.Err
}

// prepareHandoffDir makes dir, or takes the one there, as a directory of uid:gid with mode 0700, and reports whether
// it made it. It is opened without following a symbolic link, and its owner and mode are set on that descriptor.
func prepareHandoffDir(dir string, uid, gid int) (bool, error) {
	err := os.Mkdir(dir, 0o700)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("create the handoff directory %s: %w", dir, err)
	}
	created := err == nil
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return created, fmt.Errorf("the handoff directory %s is not a directory: %w", dir, err)
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Fchown(fd, uid, gid); err != nil {
		return created, fmt.Errorf("hand the handoff directory %s to uid %d: %w", dir, uid, err)
	}
	if err := unix.Fchmod(fd, 0o700); err != nil {
		return created, fmt.Errorf("set the mode of the handoff directory %s: %w", dir, err)
	}
	return created, nil
}

// runSelfAs runs this binary as uid:gid with no supplementary group, with the purchaser's run's argv only
// (checkRepoChildArgs).
func runSelfAs(ctx context.Context, uid, gid int, args, environ []string, stderr io.Writer) ([]byte, error) {
	if err := checkRepoChildArgs(args); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find this binary: %w", err)
	}
	// #nosec G204 -- self is os.Executable(), this same binary, and args passed checkRepoChildArgs above: the fixed
	// words of `license connect apt-refresh|dnf-refresh`, the absolute clean --data-dir the purchaser named as root,
	// and the --cycle this run drew from crypto/rand. exec hands them over as an argument vector, never to a shell.
	c := exec.CommandContext(ctx, self, args...)
	c.Env = environ
	c.Dir = "/"
	c.WaitDelay = 5 * time.Second
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	var out limitedBuffer
	c.Stdout = &out
	c.Stderr = stderr
	err = c.Run()
	return out.Bytes(), err
}

// checkRepoChildArgs refuses any argv but the one installEntitledRepository gives the run as the service's user:
// `license connect apt-refresh|dnf-refresh --data-dir DIR --cycle ID`, DIR absolute and clean, ID the 32 lowercase
// hexadecimal characters of a cycle. Nothing else is started as that user.
func checkRepoChildArgs(args []string) error {
	if len(args) != 7 || args[0] != "license" || args[1] != "connect" || args[3] != "--data-dir" || args[5] != "--cycle" {
		return fmt.Errorf("the run as the service's user is `license connect apt-refresh|dnf-refresh --data-dir DIR --cycle ID`, not %q", args)
	}
	check := aptrefresh.CheckCycle
	switch args[2] {
	case "apt-refresh":
	case "dnf-refresh":
		check = dnfrefresh.CheckCycle
	default:
		return fmt.Errorf("the run as the service's user is apt-refresh or dnf-refresh, not %q", args[2])
	}
	if dir := args[4]; !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return fmt.Errorf("the run as the service's user takes an absolute, clean --data-dir, not %q", dir)
	}
	if err := check(args[6]); err != nil {
		return fmt.Errorf("the run as the service's user: %w", err)
	}
	return nil
}

// limitedBuffer keeps at most repoReportLimit bytes and fails the write after that.
type limitedBuffer struct{ bytes.Buffer }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.Len()+len(p) > repoReportLimit {
		return 0, errors.New("the report is larger than expected")
	}
	return l.Buffer.Write(p)
}
