// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/modules/gitpublish"
)

// codeThatNamesSecrets is everyday source: it says where a secret comes from and gives none.
const codeThatNamesSecrets = "password = get_password_from_user()\napi_key = os.environ[\"API_KEY\"]\ndsn = \"postgres://app:${DB_PASS}@db/app\"\n"

// What a session writes to shared work is refused for a credential it gives, not for code that
// names one.
func TestWorkContentGuardRefusesTheCredentialAndNotTheCode(t *testing.T) {
	for text, allowed := range map[string]bool{
		codeThatNamesSecrets:                      true,
		"API_KEY=" + "Zk4Tq9Wm2Xv7Rb1Np6Ys":       false,
		"key " + "AK" + "IA" + "QX7RZT2MLKPV4WNB": false,
	} {
		got, err := workContentGuard{}.Inspect(t.Context(), "", "", "", []byte(text))
		if err != nil || got.Allowed != allowed {
			t.Errorf("Inspect(%q) = %+v %v, want allowed %v", text, got, err, allowed)
		}
	}
}

// The scan of a publication reads real commits: code that names secrets is published, and a
// credential is found with its file and the commit that adds it, also when a later one removes it.
func TestPublicationScanFindsTheCredentialAndNotTheCode(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	home, server, work := filepath.Join(dir, "home"), filepath.Join(dir, "server.git"), filepath.Join(dir, "work")
	for _, d := range []string{home, work} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	x, err := gp.NewExecutor(git, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.InitManaged(t.Context(), server); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name, text string) string {
		t.Helper()
		file := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		run("add", "-A")
		run("commit", "-q", "-m", name)
		return run("rev-parse", "HEAD")
	}
	run("init", "-q", "-b", "main")
	code := commit("app.py", codeThatNamesSecrets)
	leak := commit("app.env", "API_KEY="+"Zk4Tq9Wm2Xv7Rb1Np6Ys"+"\n")
	last := commit("app.env", "API_KEY=${APP_KEY}\n")
	// A name after a key is a variable in code, and the key itself in a configuration file.
	named := "api_key: " + "Dragonharbor" + "4821" + "\n"
	source := commit("client.ts", "const options = {\n  "+named+"}\n")
	settings := commit("deploy/values.yaml", named)
	if err := x.Fetch(t.Context(), server, work, settings); err != nil {
		t.Fatal(err)
	}
	scan := publicationSecretScanner(x)
	for name, tc := range map[string]struct {
		commit    string
		published []string
		want      []gitpublish.FoundSecret
	}{
		"code":                          {code, []string{}, nil},
		"a credential removed later":    {last, []string{}, []gitpublish.FoundSecret{{Path: "app.env", Commit: leak}}},
		"a credential the remote has":   {last, []string{leak}, nil},
		"a pull request's commit alone": {last, nil, nil},
		"a name in code":                {source, nil, nil},
		"a name in a configuration":     {settings, nil, []gitpublish.FoundSecret{{Path: "deploy/values.yaml", Commit: settings}}},
	} {
		if got, err := scan(t.Context(), server, tc.commit, tc.published); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: found %+v %v, want %+v", name, got, err, tc.want)
		}
	}
}
