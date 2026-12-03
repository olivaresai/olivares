// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"encoding/base64"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitFixture is a server repository (the managed, bare push source), a
// target remote and an attacker remote, all local bare repositories.
type gitFixture struct {
	t                    *testing.T
	x                    *Executor
	server, target, evil string
	commit, tree, base   string
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x",
		"GIT_AUTHOR_DATE=2026-09-27T10:00:00Z", "GIT_COMMITTER_DATE=2026-09-27T10:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	abs, _ := filepath.Abs(p)
	return abs
}

func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	dir := t.TempDir()
	f := &gitFixture{t: t, server: filepath.Join(dir, "server.git"), target: filepath.Join(dir, "target.git"), evil: filepath.Join(dir, "evil.git")}
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	x, err := NewExecutor(gitPath(t), home)
	if err != nil {
		t.Fatal(err)
	}
	f.x = x
	ctx := context.Background()
	for _, r := range []string{f.server, f.target, f.evil} {
		if err := x.InitManaged(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	work := filepath.Join(dir, "work")
	run(t, dir, "init", "-q", "-b", "main", work)
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".github", "workflows", "ci.yml"), []byte("on: push\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, "add", "-A")
	run(t, work, "commit", "-q", "-m", "base")
	f.base = run(t, work, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, "commit", "-q", "-am", "change")
	f.commit = run(t, work, "rev-parse", "HEAD")
	f.tree = run(t, work, "rev-parse", "HEAD^{tree}")
	// The server repository receives the content; the target starts at base.
	run(t, work, "push", "-q", f.server, "HEAD:refs/heads/work", f.base+":refs/heads/main")
	run(t, work, "push", "-q", f.target, f.base+":refs/heads/main")
	return f
}

func (f *gitFixture) req(ref, old string) PushRequest {
	return PushRequest{RepoPath: f.server, URL: "file://" + f.target, Scheme: "file", Ref: ref, ExpectedOld: old, Commit: f.commit}
}

func (f *gitFixture) refAt(repo, ref string) string {
	cmd := exec.Command("git", "--git-dir", repo, "rev-parse", "--verify", "--quiet", ref)
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func TestPushWithLeaseLandsExactCommit(t *testing.T) {
	f := newGitFixture(t)
	tree, err := f.x.CommitTree(context.Background(), f.server, f.commit)
	if err != nil || tree != f.tree {
		t.Fatalf("tree = %q %v, want %q", tree, err, f.tree)
	}
	res, err := f.x.Push(context.Background(), f.req("refs/heads/main", f.base))
	if err != nil || res.Class != Applied {
		t.Fatalf("push = %+v %v", res, err)
	}
	if got := f.refAt(f.target, "refs/heads/main"); got != f.commit {
		t.Fatalf("target main = %s, want %s", got, f.commit)
	}
}

func TestPushStaleLeaseRejected(t *testing.T) {
	f := newGitFixture(t)
	res, err := f.x.Push(context.Background(), f.req("refs/heads/main", f.commit)) // wrong expected old
	if err != nil || res.Class != Rejected || res.Reason != "stale_lease" {
		t.Fatalf("push = %+v %v, want rejected stale_lease", res, err)
	}
	if got := f.refAt(f.target, "refs/heads/main"); got != f.base {
		t.Fatalf("target moved to %s", got)
	}
}

func TestPushNewRefRequiresAbsence(t *testing.T) {
	f := newGitFixture(t)
	res, err := f.x.Push(context.Background(), f.req("refs/heads/main", ""))
	if err != nil || res.Class != Rejected || res.Reason != "stale_lease" {
		t.Fatalf("push onto an existing ref with an empty lease = %+v %v", res, err)
	}
	res, err = f.x.Push(context.Background(), f.req("refs/heads/olivares/new", ""))
	if err != nil || res.Class != Applied {
		t.Fatalf("new ref = %+v %v", res, err)
	}
}

func TestRepoLocalPushInsteadOfRefused(t *testing.T) {
	f := newGitFixture(t)
	run(t, f.server, "config", "url.file://"+f.evil+".pushInsteadOf", "file://"+f.target)
	_, err := f.x.Push(context.Background(), f.req("refs/heads/main", f.base))
	if !errors.Is(err, ErrRepositoryConfig) {
		t.Fatalf("err = %v, want ErrRepositoryConfig", err)
	}
	if f.refAt(f.evil, "refs/heads/main") != "" || f.refAt(f.target, "refs/heads/main") != f.base {
		t.Fatal("a refused push reached a remote")
	}
	for _, kv := range [][2]string{{"credential.helper", "store"}, {"include.path", "/etc/passwd"}, {"core.hooksPath", "/x"}, {"http.extraHeader", "X: y"}} {
		f2 := newGitFixture(t)
		run(t, f2.server, "config", kv[0], kv[1])
		if _, err := f2.x.Push(context.Background(), f2.req("refs/heads/main", f2.base)); !errors.Is(err, ErrRepositoryConfig) {
			t.Fatalf("%s: err = %v", kv[0], err)
		}
	}
}

func TestLocalPrePushHookNeverRuns(t *testing.T) {
	f := newGitFixture(t)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(f.server, "hooks", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nenv > "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := f.x.Push(context.Background(), f.req("refs/heads/main", f.base))
	if err != nil || res.Class != Applied {
		t.Fatalf("push = %+v %v", res, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the repository's pre-push hook ran")
	}
}

func TestInheritedConfigAndTransportIgnored(t *testing.T) {
	f := newGitFixture(t)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'url.file://"+f.evil+".insteadof'='file://"+f.target+"'")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+f.evil+".pushInsteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "file://"+f.target)
	t.Setenv("GIT_DIR", f.evil)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	res, err := f.x.Push(context.Background(), f.req("refs/heads/main", f.base))
	if err != nil || res.Class != Applied {
		t.Fatalf("push = %+v %v", res, err)
	}
	if f.refAt(f.evil, "refs/heads/main") != "" {
		t.Fatal("inherited configuration redirected the push")
	}
	if f.refAt(f.target, "refs/heads/main") != f.commit {
		t.Fatal("the admitted target did not receive the commit")
	}
}

func TestPushCredentialOnlyInCommandScopeEnv(t *testing.T) {
	f := newGitFixture(t)
	dir := t.TempDir()
	logf := filepath.Join(dir, "log")
	shim := filepath.Join(dir, "git")
	script := "#!/bin/sh\n{ echo ARGV \"$@\"; /usr/bin/env | /usr/bin/sed 's/^/ENV /'; } >> " + logf + "\nexec " + gitPath(t) + " \"$@\"\n"
	if err := os.WriteFile(shim, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := NewExecutor(shim, f.x.home)
	if err != nil {
		t.Fatal(err)
	}
	r := f.req("refs/heads/main", f.base)
	r.Header = NewSecret("Authorization: Basic U0VOVElORUw=")
	if _, err := x.Push(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(logf)
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "ARGV") && strings.Contains(line, "U0VOVElORUw") {
			t.Fatalf("credential in argv: %s", line)
		}
		if strings.HasPrefix(line, "ENV ") {
			kv := strings.TrimPrefix(line, "ENV ")
			if strings.Contains(kv, "U0VOVElORUw") && !strings.HasPrefix(kv, "GIT_CONFIG_VALUE_") {
				t.Fatalf("credential outside command-scope config: %s", kv)
			}
			if strings.HasPrefix(kv, "GIT_DIR=") && kv != "GIT_DIR="+f.server {
				t.Fatalf("git is not pinned to the managed repository: %s", kv)
			}
			for _, bad := range []string{"GIT_CONFIG_PARAMETERS=", "HTTPS_PROXY=", "GIT_ASKPASS=/", "SSH_ASKPASS=/"} {
				if strings.HasPrefix(kv, bad) {
					t.Fatalf("inherited or unsafe variable reached git: %s", kv)
				}
			}
		}
	}
	if !strings.Contains(string(b), "ENV GIT_CONFIG_VALUE_0=Authorization: Basic U0VOVElORUw=") {
		t.Fatal("the credential header was not passed as command-scope config")
	}
}

func TestPushSchemeMustBeAdmitted(t *testing.T) {
	f := newGitFixture(t)
	r := f.req("refs/heads/main", f.base)
	r.Scheme = "https"
	if _, err := f.x.Push(context.Background(), r); !errors.Is(err, ErrDestination) {
		t.Fatalf("err = %v, want ErrDestination", err)
	}
	r = f.req("refs/tags/v1", f.base)
	if _, err := f.x.Push(context.Background(), r); !errors.Is(err, ErrDestination) {
		t.Fatalf("tag push err = %v, want ErrDestination", err)
	}
}

func TestPushRejectsUnsupportedTransportBeforeGit(t *testing.T) {
	f := newGitFixture(t)
	shim := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nprintf invoked > \"$HOME/git-invoked\"\nexit 97\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := NewExecutor(shim, f.x.home)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, scheme, url string
	}{
		{"external command", "ext", "ext::/usr/bin/true"},
		{"custom helper", "custom", "custom://example.test/repo"},
		{"unencrypted HTTP", "http", "http://example.test/repo"},
		{"SSH", "ssh", "ssh://example.test/repo"},
		{"HTTPS helper syntax", "https", "https::example.test/repo"},
		{"file helper syntax", "file", "file::/tmp/repo"},
		{"file SCP syntax", "file", "file:/tmp/repo"},
		{"HTTPS without host", "https", "https:///repo"},
		{"file without absolute path", "file", "file://repo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.req("refs/heads/main", f.base)
			r.Scheme, r.URL = tc.scheme, tc.url
			if _, err := x.Push(context.Background(), r); !errors.Is(err, ErrDestination) {
				t.Fatalf("err = %v, want ErrDestination", err)
			}
			if _, err := os.Stat(filepath.Join(f.x.home, "git-invoked")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("git invocation marker: %v, want no subprocess", err)
			}
		})
	}
	// A supported HTTPS URL reaches Git's managed-config check. The sentinel
	// exits there, so this positive validation control makes no network call.
	r := f.req("refs/heads/main", f.base)
	r.Scheme, r.URL = "https", "https://example.test/repo.git"
	if _, err := x.Push(context.Background(), r); !errors.Is(err, ErrRepositoryConfig) {
		t.Fatalf("supported HTTPS: err = %v, want sentinel config failure", err)
	}
	if _, err := os.Stat(filepath.Join(f.x.home, "git-invoked")); err != nil {
		t.Fatalf("supported HTTPS did not invoke git: %v", err)
	}
}

func TestWorkflowFileChangeDetected(t *testing.T) {
	f := newGitFixture(t)
	changed, err := f.x.WorkflowsChanged(context.Background(), f.server, f.base, f.commit)
	if err != nil || changed {
		t.Fatalf("a commit that leaves .github/workflows alone: %v %v", changed, err)
	}
	dir := t.TempDir()
	work := filepath.Join(dir, "w")
	run(t, dir, "clone", "-q", f.server, work)
	run(t, work, "checkout", "-q", f.commit)
	if err := os.WriteFile(filepath.Join(work, ".github", "workflows", "ci.yml"), []byte("on: [push, pull_request]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, "commit", "-q", "-am", "ci")
	wf := run(t, work, "rev-parse", "HEAD")
	run(t, work, "push", "-q", f.server, "HEAD:refs/heads/wf")
	changed, err = f.x.WorkflowsChanged(context.Background(), f.server, f.commit, wf)
	if err != nil || !changed {
		t.Fatalf("workflow change not detected: %v %v", changed, err)
	}
}

func TestPorcelainClassification(t *testing.T) {
	ref := "refs/heads/main"
	cases := []struct {
		out    string
		class  Class
		reason string
	}{
		{"To x\n \trefs/heads/w:refs/heads/main\ta..b\nDone\n", Applied, ""},
		{"To x\n*\tc:refs/heads/main\t[new branch]\nDone\n", Applied, ""},
		{"To x\n=\tc:refs/heads/main\t[up to date]\nDone\n", Applied, "up_to_date"},
		{"To x\n!\tc:refs/heads/main\t[rejected] (stale info)\nDone\n", Rejected, "stale_lease"},
		{"To x\n!\tc:refs/heads/main\t[remote rejected] (refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission)\n", Rejected, "workflow_permission_required"},
		{"To x\n!\tc:refs/heads/main\t[remote rejected] (protected branch hook declined)\n", Rejected, "remote_rejected"},
		{"To x\n!\tc:refs/heads/main\t[remote failure] (remote failed to report status)\n", Ambiguous, "remote_failure"},
		{"", Ambiguous, "no_status"},
	}
	for _, c := range cases {
		r := classifyPorcelain(c.out, ref)
		if r.Class != c.class || r.Reason != c.reason {
			t.Fatalf("%q => %+v, want %v %s", c.out, r, c.class, c.reason)
		}
	}
}

// N5: a push killed by its deadline is a transport ambiguity, not no_status.
func TestPushKilledByDeadlineIsTransport(t *testing.T) {
	f := newGitFixture(t)
	dir := t.TempDir()
	shim := filepath.Join(dir, "git")
	script := "#!/bin/sh\ncase \" $* \" in *\" push \"*) exec /bin/sleep 5;; esac\nexec " + gitPath(t) + " \"$@\"\n"
	if err := os.WriteFile(shim, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := NewExecutor(shim, f.x.home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	res, err := x.Push(ctx, f.req("refs/heads/main", f.base))
	if err != nil || res.Class != Ambiguous || res.Reason != "transport" {
		t.Fatalf("killed push = %+v %v, want ambiguous transport", res, err)
	}
}

// A failed ls-remote says why (git's exit code and the first line it printed),
// still as ErrHostUnavailable, so the refusal the caller answers stays the same.
//
// Git puts the remote's path before its reason, so the path is shortened, never the
// reason. The path is built long inside the test, so the result does not depend on the
// length of the runner's TMPDIR.
func TestLsRemoteFailureNamesItsCause(t *testing.T) {
	f := newGitFixture(t)
	for name, missing := range map[string]string{
		"a short path": filepath.Join(t.TempDir(), "missing.git"),
		"a long path":  longRemotePath(t, "missing.git"),
	} {
		_, err := f.x.LsRemote(context.Background(), RemoteRef{URL: "file://" + missing, Scheme: "file"}, true, "HEAD")
		if !errors.Is(err, ErrHostUnavailable) {
			t.Fatalf("%s: err = %v, want ErrHostUnavailable", name, err)
		}
		if msg := err.Error(); !strings.Contains(msg, "exit 128") || !strings.Contains(msg, "does not appear to be a git repository") {
			t.Fatalf("%s: err = %q: it must name git's exit code and its reason", name, msg)
		}
	}
}

// longRemotePath is a missing repository under a path several times longer than the
// cause's 200 bytes: three folders of 204 bytes under the test's own temporary folder,
// each under the 255-byte limit of a file name.
func longRemotePath(t *testing.T, name string) string {
	t.Helper()
	parts := []string{t.TempDir()}
	for i := 0; i < 3; i++ {
		parts = append(parts, strings.Repeat("long-remote-path-", 12))
	}
	return filepath.Join(append(parts, name)...)
}

func TestLsRemoteFailureDoesNotLogTheCredential(t *testing.T) {
	f := newGitFixture(t)
	const credential = "fixture-lookup-credential"
	// Git includes the remote's path in this real failure. A remote may echo a
	// credential in its diagnostics; the operator's cause must redact it.
	missing := longRemotePath(t, credential+".git")
	_, err := f.x.LsRemote(context.Background(), RemoteRef{
		URL: "file://" + missing, Scheme: "file",
		Header: NewSecret("Authorization: Bearer " + credential),
	}, true, "HEAD")
	if !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("err = %v, want ErrHostUnavailable", err)
	}
	if strings.Contains(err.Error(), credential) {
		t.Fatal("lookup failure exposed the credential")
	}
	if !strings.Contains(err.Error(), "git exit 128") || !strings.Contains(err.Error(), redacted) ||
		!strings.Contains(err.Error(), "does not appear to be a git repository") {
		t.Fatalf("lookup failure lost its diagnostic: %v", err)
	}
}

// The cause is redacted before anything shortens it, so no cut, ours or git's, leaves a
// piece of the credential: not the 200-byte cap, wherever it falls, not git's own cut of
// its message at 4095 bytes, and not the removal of a byte that is not printable.
func TestStderrCauseRedactsBeforeItShortens(t *testing.T) {
	const credential = "fixture-lookup-credential"
	const reason = "' does not appear to be a git repository\n"
	secret := NewSecret("Authorization: Bearer " + credential)
	for name, c := range map[string]struct {
		stderr     string
		keepReason bool
	}{
		"across the front of the cut": {"fatal: '" + strings.Repeat("p", 50) + credential + strings.Repeat("q", 600) + reason, true},
		"across the back of the cut":  {"fatal: '" + strings.Repeat("q", 600) + credential + strings.Repeat("p", 80) + reason, true},
		"split by a control byte":     {"fatal: 'fixture-lookup\x01-credential.git" + reason, true},
		"cut by git at 4095 bytes":    {"fatal: '" + strings.Repeat("q", 4095-8-10) + credential[:10] + "\n", false},
	} {
		var h stderrHead
		if _, err := h.Write([]byte(c.stderr + "fatal: Could not read from remote repository.\n")); err != nil {
			t.Fatal(err)
		}
		got := h.line(secret)
		for i := 0; i+6 <= len(credential); i++ {
			if strings.Contains(got, credential[i:i+6]) {
				t.Errorf("%s: the cause %q holds %q, a piece of the credential", name, got, credential[i:i+6])
			}
		}
		if len(got) > 200 {
			t.Errorf("%s: the cause is %d bytes, want at most 200", name, len(got))
		}
		if c.keepReason && !strings.HasSuffix(got, "does not appear to be a git repository") {
			t.Errorf("%s: the cause %q lost git's reason", name, got)
		}
	}
}

func TestLsRemoteUsesTheConfiguredStart(t *testing.T) {
	f := newGitFixture(t)
	f.x.StartWith(func(*exec.Cmd) error { return errors.New("domain transition refused") })
	_, err := f.x.LsRemote(context.Background(), RemoteRef{URL: "file://" + f.target, Scheme: "file"}, true, "HEAD")
	if !errors.Is(err, ErrHostUnavailable) || !strings.Contains(err.Error(), "domain transition refused") {
		t.Fatalf("lookup ignored its configured start or dropped the cause: %v", err)
	}
}

// the regression review: a remote that accepts the connection and then stalls must not hold a push
// forever. The ssh line bounds the connection and the silence (the engine's deadline is the
// last resort, and on the Server it needs a kill the policy grants).
func TestSSHCommandBoundsAStalledRemote(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh client on this host")
	}
	f := newGitFixture(t)
	env, cleanup, err := f.x.sshEnv(NewSecret("fixture-key\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	line := strings.Join(env, "\n")
	for _, option := range []string{"-o ConnectTimeout=", "-o ServerAliveInterval=", "-o ServerAliveCountMax="} {
		if !strings.Contains(line, option) {
			t.Errorf("GIT_SSH_COMMAND lacks %s: %s", option, line)
		}
	}
}

// credentialPiece is the first 6-byte piece of credential that cause holds, or "".
func credentialPiece(cause, credential string) string {
	for i := 0; i+6 <= len(credential); i++ {
		if strings.Contains(cause, credential[i:i+6]) {
			return credential[i : i+6]
		}
	}
	return ""
}

// cutByGit is the cause of a line git cut at its 4095 bytes, as a remote that echoes
// the Authorization header leaves it, cut after the first cut bytes of the credential.
func cutByGit(header, credential string, cut int) string {
	line := "fatal: remote error: "
	line += strings.Repeat("q", gitMessageMax-len(line)-len(header)-cut) + header + credential[:cut]
	var h stderrHead
	_, _ = h.Write([]byte(line + "\nfatal: Could not read from remote repository.\n"))
	return h.line(NewSecret(header + credential))
}

// Every git remote authenticates with "Authorization: Basic <base64>". When git cuts a
// line that echoes it, the half credential may end in a byte that starts an earlier
// field: the A of Authorization:, the B of Basic or Bearer. The longest match over all
// fields is the one redacted, so no 6-byte piece of the credential survives, wherever
// git cuts and whatever the credential.
func TestStderrCauseRedactsTheLongestCutCredential(t *testing.T) {
	// Encoded here, as git encodes it: the source holds no literal of a credential's shape.
	credential := base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_iK2ZWeqhFWCEPxAbcd@ZC@1c"))
	for _, c := range []struct{ header, end string }{
		{"Authorization: Basic ", "B"}, {"Authorization: Basic ", "A"},
		{"Authorization: Basic ", "Ba"}, {"Authorization: Bearer ", "B"},
	} {
		at := strings.Index(credential[6:], c.end)
		if at < 0 {
			t.Fatalf("the credential has no %q past its first 6 bytes", c.end)
		}
		cut := 6 + at + len(c.end)
		if got := cutByGit(c.header, credential, cut); credentialPiece(got, credential) != "" {
			t.Errorf("%scut after %q: the cause %q holds %q", c.header, credential[:cut], got, credentialPiece(got, credential))
		}
	}
	r := rand.New(rand.NewSource(6402))
	for n := 0; n < 200; n++ {
		raw := make([]byte, 30)
		_, _ = r.Read(raw)
		token := base64.StdEncoding.EncodeToString(append([]byte("x-access-token:ghp_"), raw...))
		for cut := 1; cut < len(token); cut++ {
			if got := cutByGit("Authorization: Basic ", token, cut); credentialPiece(got, token) != "" {
				t.Fatalf("token %d cut after %d bytes: the cause %q holds %q", n, cut, got, credentialPiece(got, token))
			}
		}
	}
}

// A field inside a longer one (Bearer inside the token) must not break the longer
// field's match: the longest fields are replaced first.
func TestStderrCauseRedactsAFieldInsideAnother(t *testing.T) {
	const credential = "tokenBearerTail-0987654321"
	var h stderrHead
	_, _ = h.Write([]byte("fatal: remote error: Authorization: Bearer " + credential + "\n"))
	if got := h.line(NewSecret("Authorization: Bearer " + credential)); credentialPiece(got, credential) != "" {
		t.Fatalf("the cause %q holds %q", got, credentialPiece(got, credential))
	}
}

// A field inside another, at a cut: git cut the line inside the credential, after a
// piece that holds a shorter field (Bearer). Redacting the whole fields first would turn
// the cut piece into "fixture[redacted]Ta", which no field prefix ends any more, and
// "fixture" would stay. Every range is found on the line as git wrote it, then redacted.
func TestStderrCauseRedactsAFieldInsideAnotherAtACut(t *testing.T) {
	// Built at run time, so no line of the source pairs a credential's name with its text.
	const echoed = "fixtureBearerTa"
	whole := echoed + "il-0987654321"
	line := "fatal: " + strings.Repeat("q", gitMessageMax-len("fatal: ")-len(echoed)) + echoed
	if len(line) != gitMessageMax {
		t.Fatalf("the line is %d bytes, want %d", len(line), gitMessageMax)
	}
	var h stderrHead
	_, _ = h.Write([]byte(line + "\nfatal: Could not read from remote repository.\n"))
	got := h.line(NewSecret("Authorization: Bearer " + whole))
	if p := credentialPiece(got, whole); p != "" || strings.Contains(got, "fixture") {
		t.Fatalf("the cause %q holds a piece of the credential (%q)", got, p)
	}
	if !strings.HasSuffix(got, redacted) {
		t.Fatalf("the cause %q does not end in %q", got, redacted)
	}
}

// The 4 KiB head also cuts a line, and stderr that starts with blank lines leaves that
// line under git's 4095 bytes: it still counts as cut when the head is full and no
// newline ends it, so a half credential at its end is redacted.
func TestStderrCauseFindsTheHeadsCutAfterBlankLines(t *testing.T) {
	const credential = "fixture-lookup-credential"
	line := "fatal: '" + strings.Repeat("q", 4096-2-8-12) + credential + "' does not appear to be a git repository\n"
	var h stderrHead
	_, _ = h.Write([]byte("\n\n" + line))
	if got := h.line(NewSecret("Authorization: Bearer " + credential)); credentialPiece(got, credential) != "" {
		t.Fatalf("the cause %q holds %q", got, credentialPiece(got, credential))
	}
}
