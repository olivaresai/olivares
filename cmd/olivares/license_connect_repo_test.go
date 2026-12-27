// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

// license_connect_repo_test.go drives `license connect apt-refresh|dnf-refresh` without --cycle, the purchaser's run
// as root on a plain host, through the real command tree. The host is a temporary root and the run as the service's
// user is a fake that publishes the handoff the way the product does (aptrefresh.Publish, dnfrefresh.Publish); the
// exchange itself is license_connect_apt_test.go's and license_connect_dnf_test.go's.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license/aptrefresh"
	"github.com/olivaresai/olivares/core/license/dnfrefresh"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

const (
	repoTestOrigin     = "https://licenses.example.test"
	repoTestContext    = "fedcba9876543210fedcba9876543210"
	repoTestCredential = "oad1." + "eyJhIjoxfQ" + "." + "c2lnbmF0dXJl" // synthetic, split so the secrets sweep does not read one literal
)

var repoTestCycle = regexp.MustCompile(`^[0-9a-f]{32}$`)

// repoCase is one format: its verb, the variable its handoff directory is, its key and the files it writes.
type repoCase struct {
	verb       string
	handoffDir *string
	key        string
	files      map[string]os.FileMode
	publish    func(dir, cycle string, outcome string) error
}

func repoCases() []repoCase {
	return []repoCase{
		{"apt-refresh", &aptHandoffDir, entitledrepo.APTKey,
			map[string]os.FileMode{entitledrepo.APTAuth: 0o600, entitledrepo.APTSources: 0o644},
			func(dir, cycle, outcome string) error {
				inv := cycle
				d := aptrefresh.NotIssued(cycle, &inv, aptrefresh.Outcome(outcome), "license_expired", time.Now())
				if outcome == string(aptrefresh.OutcomeIssued) {
					d = aptrefresh.Issued(cycle, &inv, aptrefresh.Answer{Class: "current", Set: "biz",
						Suites: []string{"entitled-security", "entitled-stable"}, Context: repoTestContext,
						Credential: repoTestCredential, Exp: time.Now().Add(24 * time.Hour).Unix()}, time.Now())
				}
				return aptrefresh.Publish(dir, d)
			}},
		{"dnf-refresh", &dnfHandoffDir, entitledrepo.DNFKey,
			map[string]os.FileMode{entitledrepo.DNFRepo: 0o600},
			func(dir, cycle, outcome string) error {
				inv := cycle
				d := dnfrefresh.NotIssued(cycle, &inv, dnfrefresh.Outcome(outcome), "license_expired", time.Now())
				if outcome == string(dnfrefresh.OutcomeIssued) {
					d = dnfrefresh.Issued(cycle, &inv, dnfrefresh.Answer{Class: "current", Set: "biz",
						Suites: []string{"entitled-security", "entitled-stable"}, Context: repoTestContext,
						Credential: repoTestCredential, Exp: time.Now().Add(24 * time.Hour).Unix()}, time.Now())
				}
				return dnfrefresh.Publish(dir, d)
			}},
	}
}

// repoTestHost is a temporary host: a root with the package repository key installed (unless noKey), a handoff
// directory that does not exist yet, a data directory of this user, and euid as the running user.
type repoTestHost struct {
	root, handoff, data string
	runs                [][]string // the argv of every run as the service's user
	environs            [][]string // the environment of every run as the service's user
	owners              []int      // the uids whose account entry was looked up
	accountErr          error      // what the account lookup answers, when set
	outcome             string     // what the fake run publishes
}

func newRepoTestHost(t *testing.T, c repoCase, euid int, noKey bool) *repoTestHost {
	t.Helper()
	h := &repoTestHost{root: t.TempDir(), handoff: filepath.Join(t.TempDir(), "handoff"), data: t.TempDir(), outcome: "issued"}
	// The packaged data directory's mode, whatever the umask: under umask 0002 t.TempDir is group-writable, which
	// the purchaser's run refuses.
	if err := os.Chmod(h.data, 0o750); err != nil {
		t.Fatal(err)
	}
	if !noKey {
		key := filepath.Join(h.root, c.key)
		if err := os.MkdirAll(filepath.Dir(key), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(key, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	saved := *c.handoffDir
	*c.handoffDir = h.handoff
	savedHost := liveRepoHost
	liveRepoHost = func() repoHost {
		return repoHost{root: h.root, euid: func() int { return euid }, fileUID: os.Getuid(), fileGID: os.Getgid(), now: time.Now,
			// The account entry of the data directory's owner: this user's ids, which the tests can run as.
			account: func(owner int) (int, int, error) {
				h.owners = append(h.owners, owner)
				if h.accountErr != nil {
					return 0, 0, h.accountErr
				}
				return os.Getuid(), os.Getgid(), nil
			},
			run: func(_ context.Context, uid, gid int, args, environ []string, _ io.Writer) ([]byte, error) {
				h.runs = append(h.runs, args)
				h.environs = append(h.environs, environ)
				if uid != os.Getuid() || gid != os.Getgid() {
					t.Errorf("the run as the service's user is uid %d gid %d, want the account entry's %d:%d", uid, gid, os.Getuid(), os.Getgid())
				}
				n := len(args)
				if n != 7 || !slices.Equal(args[:n-1], []string{"license", "connect", c.verb, "--data-dir", h.data, "--cycle"}) || !repoTestCycle.MatchString(args[n-1]) {
					t.Fatalf("the run as the service's user is %q", args)
				}
				cycle := args[n-1]
				if !slices.Contains(environ, "INVOCATION_ID="+cycle) {
					t.Errorf("the run's environment does not name its cycle as INVOCATION_ID")
				}
				if strings.Contains(strings.Join(append(args, environ...), " "), "oad1.") {
					t.Errorf("a credential is in the run's argv or environment")
				}
				info, err := os.Lstat(h.handoff)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
					t.Fatalf("the handoff directory is %v %v, want a directory of mode 0700", info, err)
				}
				if err := c.publish(h.handoff, cycle, h.outcome); err != nil {
					t.Fatal(err)
				}
				report, _ := json.Marshal(map[string]any{"status": h.outcome, "endpoint": repoTestOrigin})
				if h.outcome != "issued" {
					return report, errors.New("exit status 1")
				}
				return report, nil
			}}
	}
	t.Cleanup(func() { *c.handoffDir = saved; liveRepoHost = savedHost })
	return h
}

func (h *repoTestHost) refresh(t *testing.T, c repoCase) (int, string, error) {
	t.Helper()
	return h.refreshWith(t, c, h.data)
}

// refreshWith is refresh with dataDir as the --data-dir argument.
func (h *repoTestHost) refreshWith(t *testing.T, c repoCase, dataDir string) (int, string, error) {
	t.Helper()
	code, stdout, stderr, err := runCLIExit(t, "license", "connect", c.verb, "--data-dir", dataDir)
	if strings.Contains(stdout+stderr, repoTestCredential) || (err != nil && strings.Contains(err.Error(), repoTestCredential)) {
		t.Fatalf("%s printed the credential", c.verb)
	}
	return code, stdout, err
}

func TestRefreshWithoutCycleRefusesWhenNotRootBeforeAnyEffect(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 1000, false)
		code, _, err := h.refresh(t, c)
		if code != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "must run as root") {
			t.Errorf("%s as uid 1000 = %d %v, want exit 2 saying it must run as root", c.verb, code, err)
		}
		if len(h.runs) != 0 {
			t.Errorf("%s as uid 1000 ran the exchange", c.verb)
		}
		if _, err := os.Lstat(h.handoff); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s as uid 1000 created the handoff directory", c.verb)
		}
		for path := range c.files {
			if _, err := os.Lstat(filepath.Join(h.root, path)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s as uid 1000 wrote %s", c.verb, path)
			}
		}
	}
}

// A server whose public channel carries its key inside its own source file has no key file: the run
// installs the one this build embeds, and a key the administrator put there stays as it is.
func TestRefreshWithoutCycleInstallsTheRepositoryKeyWhenThereIsNone(t *testing.T) {
	for _, c := range repoCases() {
		for _, own := range []bool{false, true} {
			h := newRepoTestHost(t, c, 0, !own)
			key := filepath.Join(h.root, c.key)
			want := string(entitledrepo.PackageRepositoryKey())
			if own {
				raw, err := os.ReadFile(key)
				if err != nil {
					t.Fatal(err)
				}
				want = string(raw)
			}
			if code, _, err := h.refresh(t, c); code != exitcode.OK || err != nil {
				t.Fatalf("%s, own key %v = %d %v", c.verb, own, code, err)
			}
			got, err := os.ReadFile(key)
			if err != nil || string(got) != want {
				t.Errorf("%s, own key %v: the key file is not the one expected (%v)", c.verb, own, err)
			}
			if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o644 {
				t.Errorf("%s, own key %v: %v %v, want mode 0644", c.verb, own, info, err)
			}
		}
	}
}

func TestRefreshWithoutCycleRefusesWithoutAUsableKeyOrTheDataDirectory(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, true)
		if err := os.MkdirAll(filepath.Join(h.root, c.key), 0o755); err != nil {
			t.Fatal(err)
		}
		if code, _, err := h.refresh(t, c); code != exitcode.Usage || err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s with a directory for its key = %d %v, want exit 2 naming %s", c.verb, code, err, c.key)
		}
		code, _, _, err := runCLIExit(t, "license", "connect", c.verb)
		if code != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "--data-dir") {
			t.Errorf("%s with no --data-dir = %d %v, want exit 2 asking for it", c.verb, code, err)
		}
		if len(h.runs) != 0 {
			t.Errorf("%s ran the exchange before its refusals", c.verb)
		}
	}
}

func TestRefreshWithoutCycleWritesTheRepositoryAndRunningItAgainKeepsIt(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		var first map[string]string
		for run := 0; run < 2; run++ {
			code, stdout, err := h.refresh(t, c)
			if code != exitcode.OK || err != nil {
				t.Fatalf("%s run %d = %d %v", c.verb, run, code, err)
			}
			var rep map[string]any
			if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
				t.Fatalf("%s printed no report: %q", c.verb, stdout)
			}
			listed, _ := rep["repository_files"].([]any)
			if len(listed) != len(c.files) {
				t.Errorf("%s reports %v, want the %d files it wrote", c.verb, rep["repository_files"], len(c.files))
			}
			got := map[string]string{}
			for path, mode := range c.files {
				info, err := os.Lstat(filepath.Join(h.root, path))
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode {
					t.Fatalf("%s: %s = %v %v, want a regular file of mode %04o", c.verb, path, info, err, mode)
				}
				data, _ := os.ReadFile(filepath.Join(h.root, path))
				got[path] = string(data)
				if mode == 0o644 && strings.Contains(got[path], repoTestCredential) {
					t.Errorf("%s: the world-readable %s carries the credential", c.verb, path)
				}
			}
			if !strings.Contains(strings.Join(slices.Collect(maps.Values(got)), ""), repoTestCredential) {
				t.Errorf("%s wrote no credential", c.verb)
			}
			if first == nil {
				first = got
			} else if !maps.Equal(first, got) {
				t.Errorf("%s: a second run changed the files:\n%v\n%v", c.verb, first, got)
			}
			if entries, _ := os.ReadDir(h.handoff); len(entries) != 0 {
				t.Errorf("%s left the handoff behind: %v", c.verb, entries)
			}
		}
		if len(h.runs) != 2 || h.runs[0][6] == h.runs[1][6] {
			t.Errorf("%s: runs %q, want two with a fresh cycle each", c.verb, h.runs)
		}
	}
}

func TestRefreshWithoutCycleLeavesTheFilesAsTheyWereWhenNothingIsIssued(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		if code, _, err := h.refresh(t, c); code != exitcode.OK {
			t.Fatalf("%s = %d %v", c.verb, code, err)
		}
		before := map[string]string{}
		for path := range c.files {
			data, _ := os.ReadFile(filepath.Join(h.root, path))
			before[path] = string(data)
		}
		h.outcome = "refused"
		code, _, err := h.refresh(t, c)
		if code == exitcode.OK || err == nil || !strings.Contains(err.Error(), "refused (license_expired)") {
			t.Errorf("%s with a refused refresh = %d %v, want a failure naming the outcome", c.verb, code, err)
		}
		for path, want := range before {
			if data, _ := os.ReadFile(filepath.Join(h.root, path)); string(data) != want {
				t.Errorf("%s with a refused refresh changed %s", c.verb, path)
			}
		}
	}
}

// RV10 on dev, item 1. The run as the service's user takes its uid and gid from the account entry of the data
// directory's owner, as the appliance's olivares-entitled-repo takes them from the product user's entry, never the
// directory's group: a data directory of group adm would otherwise run the exchange in adm.
func TestRefreshWithoutCycleRunsAsTheDataOwnersAccountEntryNotTheDirectoryGroup(t *testing.T) {
	groups, _ := os.Getgroups()
	other := -1
	for _, g := range groups {
		if g != os.Getgid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("this user is in no group but its own, so the data directory cannot carry another one")
	}
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		if err := os.Lchown(h.data, -1, other); err != nil {
			t.Fatal(err)
		}
		// The fake run fails the test when it runs as gid other instead of the account entry's gid.
		if code, _, err := h.refresh(t, c); code != exitcode.OK {
			t.Fatalf("%s = %d %v", c.verb, code, err)
		}
		if !slices.Equal(h.owners, []int{os.Getuid()}) {
			t.Errorf("%s looked up the account entries of %v, want the data directory's owner %d once", c.verb, h.owners, os.Getuid())
		}
	}
}

// RV10 item 1. An owner with no ordinary account (root, or no numeric ids) is refused before any effect: the
// exchange would otherwise run as root and write the binding into the data directory as root.
func TestRefreshWithoutCycleRefusesAnOwnerWithoutAnOrdinaryAccountBeforeAnyEffect(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		h.accountErr = errors.New("entitledrepo: uid 0 is root")
		code, _, err := h.refresh(t, c)
		if code != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "uid 0 is root") || !strings.Contains(err.Error(), h.data) {
			t.Errorf("%s with a root-owned data directory = %d %v, want exit 2 naming the directory and the reason", c.verb, code, err)
		}
		if len(h.runs) != 0 {
			t.Errorf("%s ran the exchange for an owner with no ordinary account", c.verb)
		}
		if _, err := os.Lstat(h.handoff); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s created the handoff directory for an owner with no ordinary account", c.verb)
		}
	}
}

// RV10 item 1. A data directory that its group or others can write is refused before any effect: whoever can write
// there can replace what the service's user reads and writes during the exchange.
func TestRefreshWithoutCycleRefusesADataDirectoryWritableByOthersBeforeAnyEffect(t *testing.T) {
	for _, c := range repoCases() {
		for _, mode := range []os.FileMode{0o770, 0o757, 0o777} {
			h := newRepoTestHost(t, c, 0, false)
			if err := os.Chmod(h.data, mode); err != nil {
				t.Fatal(err)
			}
			code, _, err := h.refresh(t, c)
			if code != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "writable") {
				t.Errorf("%s with a data directory of mode %04o = %d %v, want exit 2 saying it is writable", c.verb, mode, code, err)
			}
			if len(h.runs) != 0 {
				t.Errorf("%s ran the exchange in a data directory of mode %04o", c.verb, mode)
			}
			if _, err := os.Lstat(h.handoff); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s created the handoff directory for a data directory of mode %04o", c.verb, mode)
			}
		}
	}
}

// RV10 item 2. The run as the service's user gets the appliance's environment and nothing of root's: a variable
// such as LD_PRELOAD, or the license root's shell exports, must not reach a process of another user.
func TestRefreshWithoutCyclePassesOnlyTheAppliancesEnvironment(t *testing.T) {
	t.Setenv("LD_PRELOAD", "/nonexistent/preload.so")
	t.Setenv("OLIVARES_LICENSE", "root's license")
	t.Setenv("HOME", t.TempDir()) // root's home, which the service's user does not get
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		if code, _, err := h.refresh(t, c); code != exitcode.OK {
			t.Fatalf("%s = %d %v", c.verb, code, err)
		}
		if len(h.runs) != 1 {
			t.Fatalf("%s ran %d times", c.verb, len(h.runs))
		}
		cycle := h.runs[0][6]
		want := []string{"HOME=" + h.data, "INVOCATION_ID=" + cycle, "LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
		if got := slices.Sorted(slices.Values(h.environs[0])); !slices.Equal(got, want) {
			t.Errorf("%s ran the service's user with the environment %q, want only %q", c.verb, got, want)
		}
	}
}

// RV10 item 3. The run as the service's user starts in /, so a relative --data-dir must reach it as the absolute
// path it names here, or it names another directory there.
func TestRefreshWithoutCycleHandsARelativeDataDirectoryOverAbsolute(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		// runCLIExit runs the command in a fresh t.TempDir, a sibling of h.data: from there ../<name> is h.data.
		// The fake run fails the test unless --data-dir is h.data, which is absolute.
		if code, _, err := h.refreshWith(t, c, filepath.Join("..", filepath.Base(h.data))); code != exitcode.OK {
			t.Fatalf("%s with a relative --data-dir = %d %v", c.verb, code, err)
		}
		if len(h.environs) != 1 || !slices.Contains(h.environs[0], "HOME="+h.data) {
			t.Errorf("%s with a relative --data-dir did not give HOME as %s", c.verb, h.data)
		}
	}
}

// RV10 item 5. The run leaves no empty handoff directory behind, issued or not; a directory it did not create
// (the appliance unit's RuntimeDirectory is the same path for dnf) is left in place.
func TestRefreshWithoutCycleRemovesTheHandoffDirectoryItCreated(t *testing.T) {
	for _, c := range repoCases() {
		h := newRepoTestHost(t, c, 0, false)
		for _, outcome := range []string{"issued", "refused"} {
			h.outcome = outcome
			_, _, _ = h.refresh(t, c)
			if _, err := os.Lstat(h.handoff); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s (%s) left the handoff directory %s behind: %v", c.verb, outcome, h.handoff, err)
			}
		}
		if len(h.runs) != 2 {
			t.Fatalf("%s ran %d times, want 2", c.verb, len(h.runs))
		}

		h = newRepoTestHost(t, c, 0, false)
		if err := os.Mkdir(h.handoff, 0o700); err != nil {
			t.Fatal(err)
		}
		if code, _, err := h.refresh(t, c); code != exitcode.OK {
			t.Fatalf("%s = %d %v", c.verb, code, err)
		}
		if info, err := os.Lstat(h.handoff); err != nil || !info.IsDir() {
			t.Errorf("%s removed a handoff directory it did not create: %v", c.verb, err)
		}
	}
}

// The run as the service's user starts this binary with the purchaser's run's argv only: `license connect`, one of
// the two verbs, an absolute clean --data-dir and a fresh --cycle. Anything else is refused before anything starts;
// the context here is already done, so an argv that passes the check ends at the start with the context's error.
func TestRunSelfAsStartsThisBinaryWithThePurchasersArgvOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const cycle = "0123456789abcdef0123456789abcdef"
	for _, verb := range []string{"apt-refresh", "dnf-refresh"} {
		args := []string{"license", "connect", verb, "--data-dir", "/var/lib/olivares", "--cycle", cycle}
		if _, err := runSelfAs(ctx, os.Getuid(), os.Getgid(), args, nil, io.Discard); !errors.Is(err, context.Canceled) {
			t.Errorf("runSelfAs(%q) = %v, want the start to end with the context's error", args, err)
		}
	}
	for _, args := range [][]string{
		nil,
		{"license", "connect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle"},
		{"license", "connect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle", cycle, "--force"},
		{"license", "connect", "cosign", "--data-dir", "/var/lib/olivares", "--cycle", cycle},
		{"license", "disconnect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle", cycle},
		{"serve", "connect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle", cycle},
		{"license", "connect", "apt-refresh", "--data-dir=/var/lib/olivares", "--cycle", cycle, ""},
		{"license", "connect", "apt-refresh", "--data-dir", "var/lib/olivares", "--cycle", cycle},
		{"license", "connect", "apt-refresh", "--data-dir", "/var/lib/../../etc", "--cycle", cycle},
		{"license", "connect", "apt-refresh", "--data-dir", "", "--cycle", cycle},
		{"license", "connect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle", "0123456789ABCDEF0123456789ABCDEF"},
		{"license", "connect", "apt-refresh", "--data-dir", "/var/lib/olivares", "--cycle", "--help"},
		{"license", "connect", "apt-refresh", "--cycle", cycle, "--data-dir", "/var/lib/olivares"},
	} {
		if _, err := runSelfAs(ctx, os.Getuid(), os.Getgid(), args, nil, io.Discard); err == nil || errors.Is(err, context.Canceled) {
			t.Errorf("runSelfAs(%q) = %v, want the argv refused before anything starts", args, err)
		}
	}
}
