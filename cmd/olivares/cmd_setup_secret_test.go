// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// olivares setup asks for secrets: the role passwords it writes into 0600 DSN files and
// the superuser DSN that provisions the roles. A person at a terminal types them with
// echo off, or names them with the file:/env: references db init accepts. Without a
// terminal (a pipe, a file of answers) there is no echo to turn off: a secret is taken
// as plain text as it always was, or resolved when it is a reference.

// setupRun is one run of the real setup command on scripted answers. terminal says
// whether standard input counts as a terminal; hidden collects every answer read with
// echo off.
type setupRun struct {
	out     string
	err     error
	hidden  []string
	secrets string
}

func runSetupScripted(t *testing.T, terminal bool, answers ...string) setupRun {
	t.Helper()
	var run setupRun
	prevTTY, prevHidden := interactiveStdin, readHiddenInput
	t.Cleanup(func() { interactiveStdin, readHiddenInput = prevTTY, prevHidden })
	interactiveStdin = func(io.Reader) bool { return terminal }
	readHiddenInput = func(_ io.Reader, r *bufio.Reader) (string, error) {
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		run.hidden = append(run.hidden, line)
		return line, nil
	}
	dir := t.TempDir()
	run.secrets = filepath.Join(dir, "secrets")
	var out bytes.Buffer
	cmd := newSetupCmd()
	cmd.SetIn(strings.NewReader(strings.Join(answers, "\n") + "\n"))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--out", filepath.Join(dir, "olivares.env"), "--secrets-dir", run.secrets})
	run.err = cmd.ExecuteContext(t.Context())
	run.out = out.String()
	return run
}

// postgresProdRoleAnswers is the postgres-prod flow with the three role passwords and the
// provisioning answer given; superDSN, when provision is "y", follows it. The key files
// are real ones (setupKeyFixtures), since setup checks each the way the engine reads it.
func postgresProdRoleAnswers(t *testing.T, appPw, ownerPw, adminPw, provision string, superDSN ...string) []string {
	t.Helper()
	keys := setupKeyFixtures(t)
	a := []string{"3", "127.0.0.1", "1", "", "disable", "", appPw, "", ownerPw, "", adminPw, provision}
	a = append(a, superDSN...)
	return append(a, "", "", "", keys.cert, keys.key, keys.ca, keys.audit, "")
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte(content+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readSecretFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// At a terminal every role password is read with echo off.
func TestSetupReadsEveryRolePasswordWithEchoOff(t *testing.T) {
	run := runSetupScripted(t, true, postgresProdRoleAnswers(t, "app-fixture-pw", "owner-fixture-pw", "admin-fixture-pw", "")...)
	if run.err != nil {
		t.Fatalf("setup at a terminal failed: %v\n%s", run.err, run.out)
	}
	if strings.Contains(run.out, "visible as you type") {
		t.Fatalf("setup still says a secret is visible as it is typed:\n%s", run.out)
	}
	if want := []string{"app-fixture-pw", "owner-fixture-pw", "admin-fixture-pw"}; strings.Join(run.hidden, "\n") != strings.Join(want, "\n") {
		t.Fatalf("answers read with echo off = %q, want the three role passwords %q", run.hidden, want)
	}
	if got := readSecretFile(t, filepath.Join(run.secrets, "app.dsn")); !strings.Contains(got, "app-fixture-pw") {
		t.Fatalf("the application DSN file does not carry the password typed with echo off: %q", got)
	}
}

// At a terminal a reference that does not resolve is asked again, never taken as the
// secret itself.
func TestSetupAsksAgainForAReferenceThatDoesNotResolve(t *testing.T) {
	absent := "file:" + filepath.Join(t.TempDir(), "absent")
	answers := postgresProdRoleAnswers(t, absent, "owner-fixture-pw", "admin-fixture-pw", "")
	answers = append(answers[:7], append([]string{"app-fixture-pw"}, answers[7:]...)...)
	run := runSetupScripted(t, true, answers...)
	if run.err != nil {
		t.Fatalf("setup at a terminal failed: %v\n%s", run.err, run.out)
	}
	if !strings.Contains(run.out, "read secret file") {
		t.Fatalf("setup did not say why the reference was asked again:\n%s", run.out)
	}
	got := readSecretFile(t, filepath.Join(run.secrets, "app.dsn"))
	if !strings.Contains(got, "app-fixture-pw") || strings.Contains(got, "absent") {
		t.Fatalf("the application DSN file = %q, want the second answer's password", got)
	}
}

// Without a terminal too, a role password or the superuser DSN that is a reference: a file:
// or env: reference is resolved as db init resolves its DSN flags.
func TestSetupResolvesSecretReferencesWithoutATerminal(t *testing.T) {
	app := "file:" + secretFile(t, "app-from-file")
	t.Setenv("OLIVARES_TEST_SETUP_OWNER_PW", "owner-from-env")
	owner := "env:OLIVARES_TEST_SETUP_OWNER_PW"
	admin := "file:" + secretFile(t, "admin-from-file")

	t.Run("the role passwords", func(t *testing.T) {
		run := runSetupScripted(t, false, postgresProdRoleAnswers(t, app, owner, admin, "")...)
		if run.err != nil {
			t.Fatalf("setup with referenced passwords failed: %v\n%s", run.err, run.out)
		}
		for file, want := range map[string]string{"app.dsn": "app-from-file", "owner.dsn": "owner-from-env", "admin.dsn": "admin-from-file"} {
			got := readSecretFile(t, filepath.Join(run.secrets, file))
			if !strings.Contains(got, want) || strings.Contains(got, "file:") || strings.Contains(got, "env:") {
				t.Fatalf("%s = %q, want the referenced password %q in it, not the reference", file, got, want)
			}
		}
	})

	t.Run("the superuser DSN", func(t *testing.T) {
		// A server that refuses the connection: the error must come from connecting
		// with the resolved DSN, not from parsing the reference as a DSN.
		super := "file:" + secretFile(t, "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable")
		run := runSetupScripted(t, false, postgresProdRoleAnswers(t, app, owner, admin, "y", super)...)
		if run.err == nil {
			t.Fatalf("provisioning against a closed port succeeded:\n%s", run.out)
		}
		msg := run.err.Error()
		if strings.Contains(msg, "parse --superuser-dsn") || !strings.Contains(msg, "connect with --superuser-dsn") || !strings.Contains(msg, "127.0.0.1:1") {
			t.Fatalf("setup did not connect with the DSN the reference names: %v", run.err)
		}
	})
}

// Without a terminal (a pipe, a file of answers) a secret given as plain text is taken
// as it always was: scripted setup keeps working. The role passwords reach their 0600
// files, and the superuser DSN, as text, is the one provisioning connects with.
func TestSetupPipedPlainTextStillProvisions(t *testing.T) {
	t.Run("the role passwords", func(t *testing.T) {
		run := runSetupScripted(t, false, postgresProdRoleAnswers(t, "app-literal-pw", "owner-literal-pw", "admin-literal-pw", "")...)
		if run.err != nil {
			t.Fatalf("setup with piped plain-text passwords failed: %v\n%s", run.err, run.out)
		}
		for file, want := range map[string]string{"app.dsn": "app-literal-pw", "owner.dsn": "owner-literal-pw", "admin.dsn": "admin-literal-pw"} {
			if got := readSecretFile(t, filepath.Join(run.secrets, file)); !strings.Contains(got, want) {
				t.Fatalf("%s = %q, want the piped password %q in it", file, got, want)
			}
		}
		if len(run.hidden) != 0 {
			t.Fatalf("a non-terminal read %d answers with echo off, want none", len(run.hidden))
		}
	})

	t.Run("the superuser DSN", func(t *testing.T) {
		// A server that refuses the connection: the error must come from connecting
		// with the DSN given as text.
		super := "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable"
		run := runSetupScripted(t, false, postgresProdRoleAnswers(t, "app-literal-pw", "owner-literal-pw", "admin-literal-pw", "y", super)...)
		if run.err == nil {
			t.Fatalf("provisioning against a closed port succeeded:\n%s", run.out)
		}
		if msg := run.err.Error(); !strings.Contains(msg, "connect with --superuser-dsn") || !strings.Contains(msg, "127.0.0.1:1") {
			t.Fatalf("setup did not connect with the DSN given as text: %v", run.err)
		}
	})
}

// The scripted postgres-prod flow with every password a file: reference, as an
// extra case beside the plain-text one in cmd_setup_test.go.
func TestSetupInteractivePostgresWithFileReferences(t *testing.T) {
	answers := postgresProdRoleAnswers(t, "file:"+secretFile(t, "apppw"), "file:"+secretFile(t, "ownerpw"), "file:"+secretFile(t, "adminpw"), "")
	p, _ := scriptedPrompter(answers)
	plan, err := buildPlanInteractive(dummyCmd(), p, "/tmp/olivares-secrets")
	if err != nil || p.err != nil {
		t.Fatalf("buildPlanInteractive: %v / %v", err, p.err)
	}
	var sawApp bool
	for _, sec := range plan.Secrets {
		if strings.Contains(sec.Content, "apppw") {
			sawApp = true
		}
		if strings.Contains(sec.Content, "file:") {
			t.Fatalf("a secret file carries the reference, not the password: %q", sec.Content)
		}
	}
	if !sawApp {
		t.Error("the app password did not reach a secret file")
	}
	if strings.Contains(plan.renderEnvFile(), "apppw") {
		t.Error("the env file leaked a password")
	}
}
