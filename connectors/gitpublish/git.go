// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/sdk/gitlayout"
)

var (
	// ErrRepositoryConfig: the server repository's config is not the managed
	// config. Nothing was dispatched.
	ErrRepositoryConfig = errors.New("gitpublish: server repository config is not the managed config")
	// ErrDestination: the push destination, scheme or ref is not the admitted
	// one. Nothing was dispatched.
	ErrDestination = errors.New("gitpublish: push destination not admitted")
	// ErrContent: the commit is not in the server repository.
	ErrContent = errors.New("gitpublish: commit not in the server repository")
	// ErrSource: the session folder is not a local repository the server
	// repository may fetch from. Nothing was fetched.
	ErrSource = errors.New("gitpublish: session folder is not an admitted local repository")
	// ErrTransportStart: the transport could not even start (for ssh, no
	// client or no key file). Nothing was dispatched; this is a refusal, not
	// an ambiguous outcome.
	ErrTransportStart = errors.New("gitpublish: the transport did not start")
)

// managedKeys is the complete allowlist of the server repository's local
// config. Any other key (url.*, credential.*, core.hooksPath, include.*,
// http.*, remote.*, …) refuses the push before git runs it.
var managedKeys = map[string]bool{
	"core.repositoryformatversion": true,
	"core.filemode":                true,
	"core.bare":                    true,
	"core.ignorecase":              true,
	"core.precomposeunicode":       true,
	"core.logallrefupdates":        true,
	"gc.auto":                      true,
	"maintenance.auto":             true,
	"extensions.objectformat":      true,
}

var (
	shaRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	refRe = regexp.MustCompile(`^refs/heads/[A-Za-z0-9._/-]+$`)
)

// Executor runs git for one push in a closed environment: a pinned absolute
// git, an environment built from nothing, no system or global config, a
// managed local config, no hooks, no credential helper, no askpass, no
// redirects and only the admitted protocol.
type Executor struct {
	git     string
	home    string
	start   func(*exec.Cmd) error // nil: exec.Cmd.Start
	objects string                // where git writes objects; "": the repository
	most    int                   // the bytes git may print before it is stopped; 0: any number
}

// StartWith sets how the executor starts git. The composition root uses it to run git in its own SELinux domain on the
// Olivares Server; nil keeps exec.Cmd.Start.
func (x *Executor) StartWith(start func(*exec.Cmd) error) { x.start = start }

// NewExecutor pins the git executable and an empty engine-owned home.
func NewExecutor(gitPath, emptyHome string) (*Executor, error) {
	if !filepath.IsAbs(gitPath) || !filepath.IsAbs(emptyHome) {
		return nil, errors.New("gitpublish: git and home must be absolute paths")
	}
	if st, err := os.Stat(gitPath); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return nil, errors.New("gitpublish: git is not an executable file")
	}
	if st, err := os.Stat(emptyHome); err != nil || !st.IsDir() {
		return nil, errors.New("gitpublish: home is not a directory")
	}
	// A run killed between writing and removing an ssh key file leaves it
	// behind; no invocation of this executor may outlive it.
	entries, _ := os.ReadDir(emptyHome)
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "key-") {
			_ = os.Remove(filepath.Join(emptyHome, e.Name()))
		}
	}
	return &Executor{git: gitPath, home: emptyHome}, nil
}

// PushRequest is one admitted push. Every field comes from the module's
// admitted intent and bindings, never from a request.
type PushRequest struct {
	RepoPath    string // the server repository binding (bare, managed)
	URL         string // the admitted push URL
	Scheme      string // the admitted scheme ("https" or "ssh"; tests use "file")
	Header      Secret // https: the git authorization header line, or zero
	Key         Secret // ssh: the private key, or zero
	Ref         string // refs/heads/...
	ExpectedOld string // "" = the ref must not exist
	Commit      string
}

// RemoteRef is one admitted remote read (ls-remote) with its transport
// credential: an HTTPS authorization header line, or the SSH private key.
type RemoteRef struct {
	URL    string
	Scheme string // "https" or "ssh" (tests use "file")
	Header Secret
	Key    Secret
}

// closedEnv is the complete child environment. Nothing is inherited. When
// repo is set, git is pinned to it (GIT_DIR, no discovery above it) and
// replace refs are disabled, so every read sees the object that is pushed.
func (x *Executor) closedEnv(header Secret, repo string) []string {
	env := []string{
		"PATH=" + filepath.Dir(x.git),
		"HOME=" + x.home,
		"XDG_CONFIG_HOME=" + x.home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_PROTOCOL_FROM_USER=0",
		"GIT_NO_REPLACE_OBJECTS=1",
		"LC_ALL=C",
	}
	if repo != "" {
		env = append(env, "GIT_DIR="+repo, "GIT_CEILING_DIRECTORIES="+filepath.Dir(repo))
	}
	if x.objects != "" {
		env = append(env, "GIT_OBJECT_DIRECTORY="+x.objects)
	}
	if !header.IsZero() {
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0="+header.Reveal())
	}
	return env
}

// sshPath resolves the ssh client once. A host without ssh leaves ssh remotes
// unusable (reported as a refused destination, never a broken engine).
var sshPath = sync.OnceValues(func() (string, error) {
	p, err := exec.LookPath("ssh")
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
})

// sshEnv materializes one SSH private key for ONE invocation: a 0600 file
// under the engine-owned home, removed when the invocation ends, plus the
// pinned ssh command line that uses it — batch mode, the public key only (no
// agent, no password), and host keys recorded on first use and refused on
// change afterwards (OpenSSH accept-new).
func (x *Executor) sshEnv(key Secret) ([]string, func(), error) {
	ssh, err := sshPath()
	if err != nil {
		return nil, nil, ErrDestination
	}
	f, err := os.CreateTemp(x.home, "key-")
	if err != nil {
		return nil, nil, err
	}
	name := f.Name()
	cleanup := func() { _ = os.Remove(name) }
	// `secrets set --value-file` trims the trailing newline and OpenSSH rejects
	// a private key without one, so write the key in its one accepted form.
	if _, err := f.WriteString(strings.TrimRight(key.Reveal(), "\r\n") + "\n"); err != nil {
		f.Close()
		cleanup()
		return nil, nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return nil, nil, err
	}
	known := filepath.Join(x.home, "known_hosts")
	// git runs this line through sh -c, and ssh then reads each -o value
	// itself: single-quote for sh, double-quote and %-escape for ssh. (-i is
	// not used: ssh checks its raw name, then expands it, so a % cannot pass;
	// a ${VAR} in the home still fails closed as an unreadable remote.)
	// A remote that accepts and then stalls must not hold a push: 30 s to connect, and the
	// session ends after 4 unanswered keep-alives 15 s apart.
	line := fmt.Sprintf("%s -F /dev/null -o %s -o IdentitiesOnly=yes -o BatchMode=yes -o PreferredAuthentications=publickey -o PasswordAuthentication=no -o StrictHostKeyChecking=accept-new -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 -o %s", shellQuote(ssh), shellQuote(sshPathOption("IdentityFile", name)), shellQuote(sshPathOption("UserKnownHostsFile", known)))
	return []string{"GIT_SSH_COMMAND=" + line}, cleanup, nil
}

// shellQuote single-quotes s for sh: nothing inside is expanded.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sshPathOption is one `-o` path option for ssh's own parser: the value is
// double-quoted, with backslash and double quote escaped, and a percent sign
// doubled so ssh does not read it as a token.
func sshPathOption(keyword, p string) string {
	return keyword + `="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(p) + `"`
}

// guard is the command-scope policy passed on every invocation.
func guard(scheme string) []string {
	g := []string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "credential.helper=",
		"-c", "core.askPass=",
		"-c", "http.followRedirects=false",
		"-c", "protocol.allow=never",
	}
	switch scheme {
	case "https":
		g = append(g, "-c", "protocol.https.allow=always")
	case "ssh":
		g = append(g, "-c", "protocol.ssh.allow=always")
	case "file":
		g = append(g, "-c", "protocol.file.allow=always")
	}
	return g
}

// run runs git pinned to the managed repository repo.
func (x *Executor) run(ctx context.Context, repo string, header Secret, scheme string, args ...string) (string, int, error) {
	return x.exec(ctx, repo, repo, header, Secret{}, scheme, args...)
}

func (x *Executor) exec(ctx context.Context, dir, repo string, header, key Secret, scheme string, args ...string) (string, int, error) {
	out, code, _, err := x.execTail(ctx, false, dir, repo, header, key, scheme, args...)
	return out, code, err
}

// execTail is exec, plus, when cause is set, the first line git printed on stderr: only a
// read (LsRemote) asks for it, to name why it failed. Every other call keeps stderr
// discarded: a pipe would make Wait outlast a killed git while a hook it started still
// holds stderr, and a dispatch must end at its deadline.
func (x *Executor) execTail(ctx context.Context, cause bool, dir, repo string, header, key Secret, scheme string, args ...string) (string, int, string, error) {
	return x.execWith(ctx, cause, nil, dir, repo, header, key, scheme, args...)
}

// execWith is execTail for a git that inherits files: each is the descriptor 3, 4, ... of
// git and of the commands git starts.
func (x *Executor) execWith(ctx context.Context, cause bool, files []*os.File, dir, repo string, header, key Secret, scheme string, args ...string) (string, int, string, error) {
	// Private callers supply literal verbs/flags and validated operands: absolute
	// paths, SHA-prefixed revisions, branch refs and SSH/HTTPS/file URLs. guard keeps
	// all other transports disabled; in particular, ext cannot run commands.
	// #nosec G204 -- NewExecutor pins an absolute executable; private callers validate operands; no shell.
	cmd := exec.CommandContext(ctx, x.git, append(guard(scheme), args...)...)
	cmd.Dir = dir
	cmd.Env = x.closedEnv(header, repo)
	cmd.ExtraFiles = files
	if !key.IsZero() {
		if scheme != "ssh" {
			return "", 0, "", ErrDestination
		}
		env, cleanup, err := x.sshEnv(key)
		if err != nil {
			// Nothing was started: a refusal, never an ambiguous dispatch.
			return "", 0, "", ErrTransportStart
		}
		cmd.Env = append(cmd.Env, env...)
		defer cleanup()
	}
	cmd.WaitDelay = 5 * time.Second
	// Only stdout is read (porcelain status, config names, object ids). stderr is never
	// parsed; a read's first stderr line only names why it failed.
	out := printed{most: x.most}
	var tail stderrHead
	cmd.Stdout = &out
	if cause {
		cmd.Stderr = &tail
	}
	err := x.run1(cmd)
	if cerr := ctx.Err(); cerr != nil {
		// Killed by the deadline or cancellation: whatever git printed is
		// not a status.
		return "", 0, "", cerr
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code, err = ee.ExitCode(), nil
	}
	return out.kept.String(), code, tail.line(header, key), err
}

// printed keeps what git prints. Past most bytes it takes no more, which ends git, and the
// command fails.
type printed struct {
	kept bytes.Buffer
	most int
}

func (p *printed) Write(b []byte) (int, error) {
	if p.most > 0 && p.kept.Len()+len(b) > p.most {
		return 0, ErrContent
	}
	return p.kept.Write(b)
}

// run1 runs one git through the executor's start.
func (x *Executor) run1(cmd *exec.Cmd) error {
	if x.start == nil {
		return cmd.Run()
	}
	if err := x.start(cmd); err != nil {
		return fmt.Errorf("%w: %v", ErrTransportStart, err) // git never ran
	}
	return cmd.Wait()
}

// admittedRemote checks one remote URL against its scheme's admitted shape:
// https keeps today's rules (no userinfo, a host), file stays a test
// transport (no userinfo, an absolute path), and ssh names its user
// explicitly, takes no password in the URL and allows any port. Every scheme
// refuses a query, a fragment and dot segments.
func admittedRemote(scheme, raw string) error {
	if scheme != "https" && scheme != "ssh" && scheme != "file" {
		return ErrDestination
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || !strings.HasPrefix(raw, scheme+"://") || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" {
		return ErrDestination
	}
	switch scheme {
	case "ssh":
		var password string
		if u.User != nil {
			password, _ = u.User.Password()
		}
		if u.User == nil || !admittedSSHUser(u.User.Username()) || password != "" || !strings.HasPrefix(u.Path, "/") {
			return ErrDestination
		}
		// A name or an IP literal, never an ssh option: this boundary does
		// not rely on the adapter having parsed the remote first.
		if host := strings.ToLower(u.Hostname()); net.ParseIP(host) == nil && !isDNSName(host) {
			return ErrDestination
		}
		if p := u.Port(); p != "" {
			if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
				return ErrDestination
			}
		}
	case "https":
		if u.User != nil || u.Hostname() == "" {
			return ErrDestination
		}
	case "file":
		if u.User != nil || !strings.HasPrefix(u.Path, "/") {
			return ErrDestination
		}
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." || seg == "." {
			return ErrDestination
		}
	}
	return nil
}

// sshUserRe is the charset a remote ssh user may carry; a leading dash is
// refused separately, so the destination can never be read as an ssh option.
var sshUserRe = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// admittedSSHUser reports whether user is a plain ssh username.
func admittedSSHUser(user string) bool {
	return user != "" && !strings.HasPrefix(user, "-") && sshUserRe.MatchString(user)
}

// LsRemote runs `git ls-remote` against one admitted remote in the closed
// environment and returns its raw stdout ("<sha>\t<ref>" lines, with a
// "ref: <ref>\tHEAD" symref line first when symref is set). It only reads the
// remote; nothing is written. A failed read returns ErrHostUnavailable; an
// unadmitted destination returns ErrDestination before git runs.
func (x *Executor) LsRemote(ctx context.Context, r RemoteRef, symref bool, patterns ...string) (string, error) {
	var options []string
	if symref {
		options = append(options, "--symref")
	}
	return x.lsRemote(ctx, r, options, patterns...)
}

func (x *Executor) lsRemote(ctx context.Context, r RemoteRef, options []string, patterns ...string) (string, error) {
	if err := admittedRemote(r.Scheme, r.URL); err != nil {
		return "", err
	}
	key := r.Key
	if r.Scheme != "ssh" {
		key = Secret{}
	}
	if r.Scheme == "ssh" && key.IsZero() {
		return "", ErrDestination
	}
	args := append([]string{"ls-remote"}, options...)
	args = append(args, r.URL)
	args = append(args, patterns...)
	out, code, tail, err := x.execTail(ctx, true, x.home, "", r.Header, key, r.Scheme, args...)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrHostUnavailable, err)
	}
	if code != 0 {
		return "", fmt.Errorf("%w: git exit %d: %s", ErrHostUnavailable, code, tail)
	}
	return out, nil
}

// stderrHead keeps the start of what git prints on stderr (4 KiB at most): the cause is
// its first line ("Permission denied (publickey).", "Host key verification failed.",
// "does not appear to be a git repository"); the lines after it are git's boilerplate.
type stderrHead struct{ b []byte }

// stderrHeadMax is how much of git's stderr the head keeps.
const stderrHeadMax = 4096

func (t *stderrHead) Write(p []byte) (int, error) {
	if room := stderrHeadMax - len(t.b); room > 0 {
		t.b = append(t.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// causeMax bounds a cause; a longer one keeps its first causeFront bytes and its end.
const causeMax, causeFront = 200, 64

// gitMessageMax is the longest line git prints for one message (vreportf's buffer less
// its NUL). A line that long may be cut by git, or by the 4 KiB head, mid-word.
const gitMessageMax = 4095

// line is the first non-empty line, printable ASCII only, at most 200 bytes, never a dump.
// A remote can echo a credential, so its fields are redacted first, before anything
// shortens the line: in the printable text, so a byte the filter drops cannot join a
// credential back together, and at the end of a line cut mid-word, where a credential
// may stand half written. Every field's occurrences and, at a cut end, the longest field
// prefix that ends it (over all fields) are found on the same text and redacted together,
// so a field inside another cannot break the other's match, whole or cut. Git puts the path before the reason ("fatal: '<path>' does
// not appear to be a git repository"), so a longer line keeps its start and its end and
// elides the middle: the path is shortened, never the reason.
func (t *stderrHead) line(secrets ...Secret) string {
	// The line is cut when git cut it, or when it runs to the end of a full head.
	first, _, ended := strings.Cut(strings.TrimLeft(string(t.b), " \t\r\n"), "\n")
	cut := len(first) >= gitMessageMax || (!ended && len(t.b) >= stderrHeadMax)
	first = printable(first)
	var fields []string
	for _, secret := range secrets {
		for _, field := range strings.Fields(secret.Reveal()) {
			if field = printable(field); field != "" {
				fields = append(fields, field)
			}
		}
	}
	// Every range is found on the line as git wrote it, then the ranges are redacted
	// together: replacing one field first could rewrite a piece of another (Bearer
	// inside a cut token) so that it no longer matches.
	mask := make([]bool, len(first))
	for _, field := range fields {
		for at := 0; at <= len(first)-len(field); {
			i := strings.Index(first[at:], field)
			if i < 0 {
				break
			}
			for k := at + i; k < at+i+len(field); k++ {
				mask[k] = true
			}
			at += i + 1
		}
	}
	if cut {
		longest := 0
		for _, field := range fields {
			for k := len(field) - 1; k > longest; k-- {
				if strings.HasSuffix(first, field[:k]) {
					longest = k
					break
				}
			}
		}
		for k := len(first) - longest; k < len(first); k++ {
			mask[k] = true
		}
	}
	var out strings.Builder
	for i := 0; i < len(first); i++ {
		if !mask[i] {
			out.WriteByte(first[i])
			continue
		}
		out.WriteString(redacted)
		for i+1 < len(first) && mask[i+1] {
			i++
		}
	}
	first = out.String()
	first = strings.TrimSpace(first)
	if len(first) > causeMax {
		first = first[:causeFront] + "..." + first[len(first)-(causeMax-causeFront-3):]
	}
	return first
}

// printable keeps the printable ASCII of s.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return -1
		}
		return r
	}, s)
}

// InitManaged creates a bare server repository with only the managed config.
func (x *Executor) InitManaged(ctx context.Context, path string) error {
	if !filepath.IsAbs(path) {
		return ErrDestination
	}
	if _, code, err := x.exec(ctx, filepath.Dir(path), "", Secret{}, Secret{}, "", "init", "-q", "--bare", "--template=", path); err != nil || code != 0 {
		return fmt.Errorf("gitpublish: init server repository failed (exit %d)", code)
	}
	if _, code, err := x.run(ctx, path, Secret{}, "", "config", "gc.auto", "0"); err != nil || code != 0 {
		return fmt.Errorf("gitpublish: configure server repository failed (exit %d)", code)
	}
	return nil
}

// redirections are repository entries that make git read another
// repository, other objects or substituted history.
var redirections = []string{
	".git", "config.worktree", "commondir", "gitdir",
	"objects/info/alternates", "objects/info/http-alternates", "info/grafts",
}

// checkRepoState refuses a managed repository that is not a plain bare
// directory, or that holds any redirection: a .git file or directory,
// commondir/gitdir, alternates, grafts or replace refs (loose or packed).
// Reads (CommitTree, WorkflowsChanged) tolerate replace refs because
// GIT_NO_REPLACE_OBJECTS makes them read the real object; a push refuses
// them.
func checkRepoState(repo string) error {
	if err := checkObjectState(repo); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(repo, "refs", "replace")); err == nil {
		return ErrRepositoryConfig
	}
	if b, err := os.ReadFile(filepath.Join(repo, "packed-refs")); err == nil && bytes.Contains(b, []byte("refs/replace/")) {
		return ErrRepositoryConfig
	}
	return nil
}

// checkObjectState refuses what would make object reads leave the repository.
func checkObjectState(repo string) error {
	if !filepath.IsAbs(repo) {
		return ErrRepositoryConfig
	}
	for _, p := range []string{"", "config", "objects", "refs", "HEAD"} {
		st, err := os.Lstat(filepath.Join(repo, p))
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			return ErrRepositoryConfig
		}
	}
	for _, r := range redirections {
		if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(r))); err == nil {
			return ErrRepositoryConfig
		}
	}
	return nil
}

// CheckManagedConfig refuses a server repository whose state redirects git
// (checkRepoState), whose config is not a regular file, or whose config holds
// any key outside the managed allowlist.
func (x *Executor) CheckManagedConfig(ctx context.Context, repo string) error {
	if err := checkRepoState(repo); err != nil {
		return err
	}
	cfg := filepath.Join(repo, "config")
	st, err := os.Lstat(cfg)
	if err != nil || !st.Mode().IsRegular() {
		return ErrRepositoryConfig
	}
	out, code, err := x.run(ctx, repo, Secret{}, "", "config", "--file", cfg, "--no-includes", "--list", "--name-only")
	if err != nil || code != 0 {
		return ErrRepositoryConfig
	}
	for _, k := range strings.Fields(out) {
		if !managedKeys[strings.ToLower(k)] {
			return ErrRepositoryConfig
		}
	}
	return nil
}

// CommitTree returns the tree of commit in repo, or ErrContent.
func (x *Executor) CommitTree(ctx context.Context, repo, commit string) (string, error) {
	if !shaRe.MatchString(commit) {
		return "", ErrContent
	}
	if err := checkObjectState(repo); err != nil {
		return "", err
	}
	out, code, err := x.run(ctx, repo, Secret{}, "", "rev-parse", "--verify", "--quiet", commit+"^{tree}")
	if err != nil || code != 0 {
		return "", ErrContent
	}
	return strings.TrimSpace(out), nil
}

// WorkflowsChanged reports whether .github/workflows differs between from and
// to. Both commits must be in the server repository.
func (x *Executor) WorkflowsChanged(ctx context.Context, repo, from, to string) (bool, error) {
	return x.PathsChanged(ctx, repo, from, to, []string{".github/workflows"})
}

// PathsChanged reports whether any of paths (a file or a directory) differs
// between from and to: CI configuration such as .github/workflows on GitHub
// or .gitlab-ci.yml on GitLab. Both commits must be in the server repository.
func (x *Executor) PathsChanged(ctx context.Context, repo, from, to string, paths []string) (bool, error) {
	for _, p := range paths {
		a, err := x.object(ctx, repo, from, p)
		if err != nil {
			return false, err
		}
		b, err := x.object(ctx, repo, to, p)
		if err != nil {
			return false, err
		}
		if a != b {
			return true, nil
		}
	}
	return false, nil
}

// maxChangedPaths bounds the paths a change is answered with. One past it is
// refused, never truncated: a cut list could hide the path that matters.
const maxChangedPaths = 20000

// maxCompared bounds the bytes git may print of one comparison. They are held in memory, and the
// history is the session's: a small one prints without end when a tree names one folder over and
// over, or when commit after commit changes the same files.
const maxCompared = 32 << 20

// ChangedPaths lists, sorted and without duplicates, every path the commit to
// changes. With sinceMergeBase it is what merging to into from brings: what to
// adds since it left the history of from (the diff against their merge base, or
// against from when the two share no history), and whatever else the merge
// changes in from. That diff alone misses some of it once from has moved on: a
// change to a file from renamed lands in the new name, and a merge weighs every
// merge base where a diff is against one. Without sinceMergeBase it is
// everything that differs between the trees of from and to, as when a branch is
// moved from one commit to another and what only from had goes away. A rename
// names both its old and its new path. Both commits must be in the server
// repository, and nothing is written to it.
func (x *Executor) ChangedPaths(ctx context.Context, repo, from, to string, sinceMergeBase bool) ([]string, error) {
	for _, c := range []string{from, to} {
		if _, err := x.CommitTree(ctx, repo, c); err != nil {
			return nil, err
		}
	}
	bases := []string{from}
	if sinceMergeBase {
		shared, err := x.mergeBases(ctx, repo, from, to)
		if err != nil {
			return nil, err
		}
		if len(shared) > 0 { // with no common history everything differs
			bases = shared
		}
	}
	own, err := x.treeDiff(ctx, repo, bases[0], to)
	if err != nil {
		return nil, err
	}
	paths, err := eachPath(pathsOf(own)) // too many of its own are refused before any merge is made
	if err != nil {
		return nil, err
	}
	if bases[0] != from && bases[0] != to {
		landed, made, err := x.mergedPaths(ctx, repo, from, to)
		if err == nil && !made {
			landed, err = x.mergedPathsAtMost(ctx, repo, from, to, bases)
		}
		if err != nil {
			return nil, err
		}
		paths = append(paths, landed...)
	}
	return eachPath(paths)
}

// ReplayedPaths lists, sorted and without duplicates, every path a rebase of the
// commit to onto from can change in from. It writes each commit that to has and
// from lacks again, merge commits left out, so what one of them changed and
// another put back is written too: where from made the first change itself, the
// second takes it out of from, and nothing ChangedPaths compares shows it.
func (x *Executor) ReplayedPaths(ctx context.Context, repo, from, to string) ([]string, error) {
	for _, c := range []string{from, to} {
		if _, err := x.CommitTree(ctx, repo, c); err != nil {
			return nil, err
		}
	}
	written := []string{"--no-merges", to, "^" + from}
	changes, err := x.treeChanges(ctx, repo, "log", append([]string{"--format="}, written...)...)
	if err != nil {
		return nil, err
	}
	// Where those commits left the history of from, which a branch merged into to
	// may have done before the merge base.
	out, code, err := x.run(ctx, repo, Secret{}, "", append([]string{"rev-list", "--boundary"}, written...)...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, ErrContent
	}
	var bases []string
	for line := range strings.Lines(out) {
		if base, ok := strings.CutPrefix(strings.TrimSpace(line), "-"); ok {
			bases = append(bases, base)
		}
	}
	paths, err := x.landing(ctx, repo, from, bases, changes)
	if err != nil {
		return nil, err
	}
	return eachPath(paths)
}

// eachPath is paths sorted and without duplicates, within the bound.
func eachPath(paths []string) ([]string, error) {
	slices.Sort(paths)
	if paths = slices.Compact(paths); len(paths) > maxChangedPaths {
		return nil, ErrContent
	}
	return paths, nil
}

// mergeBases lists the merge bases of a and b, none when they share no history.
// The first is the one git compares with when it takes only one.
func (x *Executor) mergeBases(ctx context.Context, repo, a, b string) ([]string, error) {
	out, code, err := x.run(ctx, repo, Secret{}, "", "merge-base", "--all", a, b)
	if err != nil {
		return nil, err
	}
	bases := strings.Fields(out)
	for _, base := range bases {
		if !shaRe.MatchString(base) {
			return nil, ErrContent
		}
	}
	if (code != 0 && code != 1) || (code == 0) != (len(bases) > 0) {
		return nil, ErrContent
	}
	return bases, nil
}

// treeChange is one path that differs between two trees, with what git calls the
// difference: A (added), D (deleted), M (modified) or T (another type of file).
type treeChange struct{ status, path string }

func pathsOf(changes map[treeChange]bool) []string {
	paths := make([]string, 0, len(changes))
	for c := range changes {
		paths = append(paths, c.path)
	}
	return paths
}

// treeDiff lists what differs between the trees of a and b. A renamed file is
// its old path deleted and its new one added, however alike the two are.
func (x *Executor) treeDiff(ctx context.Context, repo, a, b string) (map[treeChange]bool, error) {
	return x.treeChanges(ctx, repo, "diff-tree", "-r", a, b)
}

// treeChanges reads what a git command that compares trees prints of them, each change once.
func (x *Executor) treeChanges(ctx context.Context, repo, command string, args ...string) (map[treeChange]bool, error) {
	bounded := *x
	bounded.most = maxCompared
	out, code, err := bounded.run(ctx, repo, Secret{}, "", append([]string{command, "-z", "--no-renames", "--name-status"}, args...)...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, ErrContent
	}
	changes := map[treeChange]bool{}
	for out != "" { // -z: a status, NUL, its path, NUL
		status, rest, _ := strings.Cut(out, "\x00")
		path, next, ended := strings.Cut(rest, "\x00")
		if status == "" || path == "" || !ended {
			return nil, ErrContent
		}
		if !changes[treeChange{status, path}] { // cloned: a change kept keeps nothing else git printed
			changes[treeChange{strings.Clone(status), strings.Clone(path)}] = true
		}
		out = next
	}
	return changes, nil
}

// mergedPaths lists what merging to changes in from: git makes the merge, as the
// host will, and every path it leaves different or in conflict counts. made is
// false when git made none: it does so without a working tree since 2.38.
func (x *Executor) mergedPaths(ctx context.Context, repo, from, to string) (paths []string, made bool, err error) {
	// A merge driver is a command, and only a config that is not the managed one names one.
	if x.CheckManagedConfig(ctx, repo) != nil {
		return nil, false, ctx.Err()
	}
	// What the merge writes goes to a directory of its own, beside the server repository.
	objects, err := os.MkdirTemp(filepath.Dir(repo), ".merge-")
	if err != nil {
		return nil, false, nil
	}
	defer os.RemoveAll(objects)
	if os.Mkdir(filepath.Join(objects, "info"), 0o700) != nil ||
		os.WriteFile(filepath.Join(objects, "info", "alternates"), []byte(filepath.Join(repo, "objects")+"\n"), 0o600) != nil {
		return nil, false, nil
	}
	merge := *x
	merge.objects = objects
	// It prints the merged tree, then the paths in conflict, and exits 1 when there are any.
	out, code, err := merge.run(ctx, repo, Secret{}, "", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", from, to)
	if err != nil {
		return nil, false, err
	}
	tree, conflicts, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\x00")
	if (code != 0 && code != 1) || !shaRe.MatchString(tree) {
		return nil, false, nil
	}
	changed, err := merge.treeDiff(ctx, repo, from, tree)
	if err != nil {
		return nil, false, err
	}
	paths = pathsOf(changed)
	if conflicts != "" {
		paths = append(paths, strings.Split(conflicts, "\x00")...)
	}
	return paths, true, nil
}

// mergedPathsAtMost lists, without making the merge, every path merging to can
// change in from: a clean merge changes a file only where to differs from a merge
// base, and under the name the file has in from.
func (x *Executor) mergedPathsAtMost(ctx context.Context, repo, from, to string, bases []string) ([]string, error) {
	mine := map[treeChange]bool{}
	for _, base := range bases {
		changes, err := x.treeDiff(ctx, repo, base, to)
		if err != nil {
			return nil, err
		}
		maps.Copy(mine, changes)
	}
	return x.landing(ctx, repo, from, bases, mine)
}

// landing lists the paths that changes, made since bases, can have once they are
// written on from. Which file of from one it no longer has became is a guess of
// git's, so once such a file was changed, every file from gained since counts.
func (x *Executor) landing(ctx context.Context, repo, from string, bases []string, changes map[treeChange]bool) ([]string, error) {
	paths := pathsOf(changes)
	edited := map[string]bool{}
	for c := range changes {
		edited[c.path] = edited[c.path] || c.status != "D"
	}
	gained := map[string]bool{}
	renamed := false
	for _, base := range bases {
		theirs, err := x.treeDiff(ctx, repo, base, from)
		if err != nil {
			return nil, err
		}
		for c := range theirs {
			switch c.status {
			case "A":
				gained[c.path] = true
			case "D":
				renamed = renamed || edited[c.path]
			}
		}
	}
	if renamed {
		paths = slices.AppendSeq(paths, maps.Keys(gained))
	}
	return paths, nil
}

// object returns the object id of path in commit, or "" when it is absent.
func (x *Executor) object(ctx context.Context, repo, commit, path string) (string, error) {
	if _, err := x.CommitTree(ctx, repo, commit); err != nil {
		return "", err
	}
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return "", ErrContent
	}
	out, code, err := x.run(ctx, repo, Secret{}, "", "rev-parse", "--verify", "--quiet", commit+":"+path)
	if err != nil {
		return "", ErrContent
	}
	if code != 0 {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

// Fetch feeds commit from a session folder into the server repository repo, so
// a commit made in a session can be pushed. source is the absolute, clean path
// of a worktree root: a repository or a linked worktree. A commit already in
// repo is not fetched again; the managed config is checked before and after.
//
// No git reads the session's config to serve the fetch: the session writes
// that config, and on a git that serves a repository's own settings (lazy
// fetch from a promisor remote, for one) it would run commands as the engine.
// Instead an engine-made bare repository with the managed config has the
// session's object directory, held open, as its own object directory, and the
// server repository fetches from it over the file protocol, writing objects
// and no ref or FETCH_HEAD. What the fetch takes from the session is objects, and object
// ids are content hashes: a session that redirects its object directory after
// the checks (see heldObjects) reaches only objects whose ids it knows.
func (x *Executor) Fetch(ctx context.Context, repo, source, commit string) error {
	if !shaRe.MatchString(commit) {
		return ErrContent
	}
	if !filepath.IsAbs(source) || filepath.Clean(source) != source {
		return ErrSource
	}
	if err := x.CheckManagedConfig(ctx, repo); err != nil {
		return err
	}
	if _, err := x.CommitTree(ctx, repo, commit); err == nil {
		return nil
	}
	// The layout is git's own (gitlayout.Read: the repository itself, or a linked worktree
	// whose entry sits in its common directory's worktrees/ and links back), so neither a
	// rewritten .git file nor an entry forged inside the session folder can point the engine
	// at another repository it can read. The common directory is held from here: what is
	// checked below is what the fetch reads.
	layout, ok := gitlayout.Read(source)
	if !ok || strings.ContainsAny(layout.CommonDir, "\r\n") {
		return ErrSource
	}
	return x.fetchCommonPath(ctx, repo, layout.CommonDir, commit)
}

// FetchHeld is Fetch for a session repository the caller holds: common is the repository's
// Git directory (its common directory), held since the session's folder was judged. No
// name of the session's folder is resolved: the object store is checked and read through
// that handle, so a folder whose name leads to another repository by now feeds nothing of
// that repository.
func (x *Executor) FetchHeld(ctx context.Context, repo string, common *os.Root, commit string) error {
	if !shaRe.MatchString(commit) {
		return ErrContent
	}
	if common == nil {
		return ErrSource
	}
	if err := x.CheckManagedConfig(ctx, repo); err != nil {
		return err
	}
	if _, err := x.CommitTree(ctx, repo, commit); err == nil {
		return nil
	}
	return x.fetchHeld(ctx, repo, common, commit)
}

// heldObjectsName is how git names a directory it inherited as descriptor 3.
func heldObjectsName() string {
	if runtime.GOOS == "linux" {
		return "/proc/self/fd/3"
	}
	return "/dev/fd/3"
}

// fetchHeld feeds commit from the held session repository into repo. The engine-made
// repository the server repository fetches from has, as its object directory, the held
// object directory itself: a descriptor git and the commands it starts inherit, named
// through their own descriptor table, never a path of the session's.
func (x *Executor) fetchHeld(ctx context.Context, repo string, common *os.Root, commit string) error {
	objects, err := heldObjects(ctx, common)
	if err != nil {
		return err
	}
	defer objects.Close()
	return x.fetchFromObjects(ctx, repo, objects, commit)
}

func (x *Executor) fetchFromObjects(ctx context.Context, repo string, objects *os.File, commit string) error {
	stage, err := os.MkdirTemp(filepath.Dir(repo), ".fetch-")
	if err != nil {
		return fmt.Errorf("gitpublish: stage the session objects: %w", err)
	}
	defer os.RemoveAll(stage)
	if err := x.InitManaged(ctx, stage); err != nil {
		return err
	}
	staged := filepath.Join(stage, "objects")
	if err := os.RemoveAll(staged); err != nil {
		return fmt.Errorf("gitpublish: stage the session objects: %w", err)
	}
	if err := os.Symlink(heldObjectsName(), staged); err != nil {
		return fmt.Errorf("gitpublish: stage the session objects: %w", err)
	}
	_, code, _, err := x.execWith(ctx, false, []*os.File{objects}, repo, repo, Secret{}, Secret{}, "file",
		"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc",
		stage, commit)
	if err != nil {
		return fmt.Errorf("gitpublish: fetch the session commit: %w", err)
	}
	if code != 0 {
		return ErrContent
	}
	return x.CheckManagedConfig(ctx, repo)
}

// Push checks the managed config, the admitted destination and the content,
// then runs one leased push. A returned error means NOTHING was dispatched;
// otherwise the Result classifies what the host said.
func (x *Executor) Push(ctx context.Context, r PushRequest) (Result, error) {
	if err := admittedRemote(r.Scheme, r.URL); err != nil {
		return Result{}, err
	}
	key := r.Key
	if r.Scheme != "ssh" {
		key = Secret{}
	}
	if r.Scheme == "ssh" && key.IsZero() {
		return Result{}, ErrDestination
	}
	if !refRe.MatchString(r.Ref) || strings.Contains(r.Ref, "..") || (r.ExpectedOld != "" && !shaRe.MatchString(r.ExpectedOld)) {
		return Result{}, ErrDestination
	}
	if err := x.CheckManagedConfig(ctx, r.RepoPath); err != nil {
		return Result{}, err
	}
	// The destination as git will resolve it AFTER loading every config.
	got, code, err := x.run(ctx, r.RepoPath, Secret{}, r.Scheme, "ls-remote", "--get-url", r.URL)
	if err != nil || code != 0 || strings.TrimSpace(got) != r.URL {
		return Result{}, ErrDestination
	}
	if _, err := x.CommitTree(ctx, r.RepoPath, r.Commit); err != nil {
		return Result{}, err
	}
	out, _, err := x.exec(ctx, r.RepoPath, r.RepoPath, r.Header, key, r.Scheme,
		"push", "--porcelain", "--atomic", "--no-verify",
		"--force-with-lease="+r.Ref+":"+r.ExpectedOld,
		r.URL, r.Commit+":"+r.Ref)
	if err != nil {
		if errors.Is(err, ErrTransportStart) {
			// The transport never started, so nothing was dispatched.
			return Result{}, err
		}
		// Killed, timed out or could not wait: the request may have been sent.
		return Result{Class: Ambiguous, Reason: "transport"}, nil
	}
	return classifyPorcelain(out, r.Ref), nil
}

// classifyPorcelain reads the status line of ref from `git push --porcelain`.
// `!` with [rejected] or [remote rejected] is a definite refusal; [remote
// failure] or no status line is ambiguous.
func classifyPorcelain(out, ref string) Result {
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || len(parts[0]) != 1 || !strings.HasSuffix(parts[1], ":"+ref) {
			continue
		}
		flag, summary := parts[0], parts[2]
		switch flag {
		case " ", "+", "*":
			return Result{Class: Applied}
		case "=":
			return Result{Class: Applied, Reason: "up_to_date"}
		case "!":
			switch {
			case strings.HasPrefix(summary, "[rejected]") && strings.Contains(summary, "stale info"):
				return Result{Class: Rejected, Reason: "stale_lease"}
			case strings.HasPrefix(summary, "[rejected]"):
				return Result{Class: Rejected, Reason: "rejected"}
			case strings.HasPrefix(summary, "[remote rejected]") && strings.Contains(summary, "workflow"):
				return Result{Class: Rejected, Reason: "workflow_permission_required"}
			case strings.HasPrefix(summary, "[remote rejected]"):
				return Result{Class: Rejected, Reason: "remote_rejected"}
			case strings.HasPrefix(summary, "[remote failure]"):
				return Result{Class: Ambiguous, Reason: "remote_failure"}
			}
			return Result{Class: Ambiguous, Reason: "unrecognized_status"}
		}
	}
	return Result{Class: Ambiguous, Reason: "no_status"}
}
