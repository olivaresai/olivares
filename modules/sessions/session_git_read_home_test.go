// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// No secret of a run is left on disk (CS-03): a tool home keeps no copy
// of the run's GitHub read token.

// TestGitTokenIsNotKeptByTheToolHome: a tool home whose git configuration stores
// credentials (credential.helper=store, common on a developer's machine) is given the
// read token by git after a clone unless the session's helper is the only one for that
// repository. After a real clone and fetch, no file of the home holds the token.
func TestGitTokenIsNotKeptByTheToolHome(t *testing.T) {
	t.Parallel()
	git := requireGit(t)
	ctx := context.Background()
	root, work := t.TempDir(), t.TempDir()
	base := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid"}
	bare := filepath.Join(root, "acme", "widgets.git")
	for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", bare}, {"init", "-q", "-b", "main", work}} {
		if out, err := runGit(t, base, root, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "README"), []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README"}, {"commit", "-q", "-m", "first"}, {"push", "-q", bare, "main"}} {
		if out, err := runGit(t, base, work, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	var src *fakeGitRead
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "HOME=" + t.TempDir()}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "x-access-token" || !src.valid(pass) {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	m, tenant, fr, fake, _, dataDir := gitReadHarness(t, srv.URL+"/acme/widgets.git")
	src = fake
	dto, err := createProfiledTestRun(t, m, ctx, tenant, gitReadParams(true))
	if err != nil {
		t.Fatalf("launch with git_read: %v", err)
	}
	// The tool's home is the HOME the session is started with: the profile's user home.
	spec := fr.lastSpec()
	home, ok := specEnvValue(spec, envUserHome)
	if real, _ := os.UserHomeDir(); !ok || !filepath.IsAbs(home) || filepath.Clean(home) == filepath.Clean(real) {
		t.Fatalf("the session names no HOME of its own (%q): this test writes a git configuration there", home)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\n\thelper = store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := childEnv(spec, home, "GIT_SSL_NO_VERIFY=true")
	clone := filepath.Join(root, "clone")
	for _, url := range []string{srv.URL + "/acme/widgets", srv.URL + "/acme/widgets.git"} {
		_ = os.RemoveAll(clone)
		if out, err := runGit(t, env, root, "clone", "-q", url, clone); err != nil {
			t.Fatalf("session clone of %s: %v\n%s", url, err, out)
		}
		if out, err := runGit(t, env, clone, "fetch", "-q", "origin"); err != nil {
			t.Fatalf("session fetch: %v\n%s", err, out)
		}
	}
	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(raw), gitReadCanary) {
			rel, _ := filepath.Rel(home, path)
			t.Errorf("the tool home keeps the read token in %s", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	searchForTheReadToken(t, home, dataDir, gitReadCanary+"-1", func() {
		if _, err := m.stopRun(ctx, tenant, dto.RunRef, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		src.awaitRelease(t)
		waitFor(t, "the credential file removed", func() bool {
			files, _ := filepath.Glob(filepath.Join(dataDir, "run", dto.RunRef, "git-credential-*"))
			return len(files) == 0
		})
	})
}

// searchForTheReadToken is GUARDRAILS check 7 for the read token, when OLIVARES_SECRET_SEARCH
// names the verifier's secret search (scripts/secret-search; the remote evidence run builds it).
// While the run is live the token is found in its git-credential file under the data directory
// and nowhere else (the tool home and the caller's processes are searched too); once stop has
// run, nowhere. Without the variable it is a note in the test's output.
func searchForTheReadToken(t *testing.T, home, dataDir, token string, stop func()) {
	t.Helper()
	search := os.Getenv("OLIVARES_SECRET_SEARCH")
	if search == "" {
		t.Log("OLIVARES_SECRET_SEARCH is unset: the secret search of the read token (GUARDRAILS check 7) did not run")
		return
	}
	values := filepath.Join(t.TempDir(), "values")
	if err := os.WriteFile(values, []byte("GIT_READ_TOKEN="+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	run := func() (int, string) {
		cmd := exec.Command(search, "-values", values, "-processes", "-processes-user", me.Username, home, dataDir)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatalf("secret search: %v", err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
	code, live := run()
	var found []string
	for _, line := range strings.Split(live, "\n") {
		if strings.HasPrefix(line, "FOUND ") {
			found = append(found, line)
		}
		if strings.HasPrefix(line, "FOUND ") || strings.HasPrefix(line, "RESULT ") || strings.HasPrefix(line, "SCANNED ") {
			t.Logf("search while the run is live: %s", line)
		}
	}
	if code != 1 || len(found) != 1 || !strings.Contains(found[0], "FOUND GIT_READ_TOKEN plain "+filepath.Join(dataDir, "run")) || !strings.Contains(found[0], "git-credential-") {
		t.Fatalf("search while the run is live: exit %d, findings %v; want the token once, in the run's git-credential file", code, found)
	}
	stop()
	code, after := run()
	for _, line := range strings.Split(after, "\n") {
		if strings.HasPrefix(line, "FOUND ") || strings.HasPrefix(line, "RESULT ") || strings.HasPrefix(line, "SCANNED ") || strings.HasPrefix(line, "UNREADABLE ") {
			t.Logf("search after the stop: %s", line)
		}
	}
	if !strings.Contains(after, "RESULT findings=0 ") || code == 1 {
		t.Fatalf("search after the stop: exit %d, want no finding:\n%s", code, after)
	}
}
