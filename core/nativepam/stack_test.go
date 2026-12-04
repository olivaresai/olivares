// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && cgo && olivares_pam && pamstack

package nativepam

// The worker's conversation against a real PAM stack. appliance/test/native-pam-stack.sh runs these cases as root
// in a disposable EL10 container (the appliance-selinux workflow's native-pam job): they create accounts and
// rewrite /etc/pam.d/sshd, so TestMain refuses to run anywhere that script did not mark.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	fixtureAccount = "nativepam-fixture"
	fixtureLocked  = "nativepam-locked"
	fixtureExpired = "nativepam-expired"
	sshdPolicy     = "/etc/pam.d/sshd"
)

func TestMain(m *testing.M) {
	if os.Getenv("NATIVEPAM_STACK_CONTAINER") != "1" || os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "these cases create accounts and rewrite /etc/pam.d/sshd: run them through appliance/test/native-pam-stack.sh, as root in a disposable EL10 container")
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func run(t *testing.T, stdin string, name string, args ...string) {
	t.Helper()
	command := exec.Command(name, args...)
	command.Stdin = strings.NewReader(stdin)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("control: %s %v: %v\n%s", name, args, err, out)
	}
}

// fixture gives the three accounts one fresh credential on chpasswd's standard input (never in an argument, a file
// name, the environment or a log), then locks one and expires another.
func fixture(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	credential := hex.EncodeToString(raw)
	var lines strings.Builder
	for _, account := range []string{fixtureAccount, fixtureLocked, fixtureExpired} {
		if _, err := LocalAccount(account); err != nil {
			run(t, "", "useradd", "--no-create-home", account)
		}
		lines.WriteString(account + ":" + credential + "\n")
	}
	run(t, lines.String(), "chpasswd")
	run(t, "", "usermod", "--lock", fixtureLocked)
	run(t, "", "chage", "--expiredate", "0", fixtureExpired)
	return credential
}

// replacePolicy puts policy in /etc/pam.d/sshd for one case and puts the distribution's file back after it.
func replacePolicy(t *testing.T, policy string) {
	t.Helper()
	original, err := os.ReadFile(sshdPolicy)
	if err != nil {
		t.Fatalf("control: the distribution's sshd policy: %v", err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(sshdPolicy, original, 0o644); err != nil {
			t.Errorf("restore %s: %v", sshdPolicy, err)
		}
	})
	if err := os.WriteFile(sshdPolicy, []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNativePAMStack_TheDistributionSSHDStackChecksTheCredentialAndTheAccount(t *testing.T) {
	if !nativeBuilt {
		t.Fatal("the adapter under test is the refusing stub")
	}
	credential := fixture(t)
	for _, c := range []struct {
		name, login, password  string
		authenticated, allowed bool
	}{
		{"the right credential", fixtureAccount, credential, true, true},
		{"a wrong credential", fixtureAccount, credential + "x", false, false},
		{"a prefix of the credential", fixtureAccount, credential[:len(credential)-1], false, false},
		{"a locked account", fixtureLocked, credential, false, false},
		{"an expired account", fixtureExpired, credential, true, false},
		{"the right credential again", fixtureAccount, credential, true, true},
	} {
		result, err := authenticate(AccountService, c.login, []byte(c.password))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if result.Authenticated != c.authenticated || result.AccountAllowed != c.allowed {
			t.Errorf("%s: authenticated %v account %v, want %v %v", c.name, result.Authenticated, result.AccountAllowed, c.authenticated, c.allowed)
		}
	}
	if _, err := authenticate("login", fixtureAccount, []byte(credential)); !errors.Is(err, ErrRefused) {
		t.Fatalf("a service other than sshd: %v, want refused", err)
	}
	if _, err := authenticate(AccountService, fixtureAccount, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("an empty credential: %v, want refused", err)
	}
}

// An sshd stack with a module that reads the answer as a line (pam_exec expose_authtok into a shell read): an answer
// ended early by CR or by LF (^V^J on a terminal) is refused before PAM starts, so the module sees nothing of it and
// nothing of it is left for the next request, which the module sees whole and alone.
func TestNativePAMStack_AnAnswerEndedEarlyIsRefusedAndNothingIsQueuedAfter(t *testing.T) {
	credential := fixture(t)
	dir := t.TempDir()
	seen, expected, check := filepath.Join(dir, "seen"), filepath.Join(dir, "expected"), filepath.Join(dir, "check.sh")
	if err := os.WriteFile(expected, []byte(credential), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "IFS= read -r answer || true\nprintf '%s\\n' \"$answer\" >> " + seen + "\n[ \"$answer\" = \"$(cat " + expected + ")\" ]\n"
	if err := os.WriteFile(check, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	replacePolicy(t, "auth required pam_exec.so expose_authtok quiet /bin/sh "+check+"\naccount required pam_permit.so\n")
	lines := func() []string {
		data, err := os.ReadFile(seen)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
	for _, early := range []string{credential + "\n", credential + "\njunk", credential + "\r", credential + "\rjunk", credential + "\r\njunk"} {
		result, err := authenticate(AccountService, fixtureAccount, []byte(early))
		if !errors.Is(err, ErrRefused) || result.Authenticated || result.AccountAllowed {
			t.Errorf("an answer ended early (%q after the credential): authenticated %v account %v err %v, want refused",
				strings.TrimPrefix(early, credential), result.Authenticated, result.AccountAllowed, err)
		}
		if got := lines(); len(got) != 0 {
			t.Fatalf("an answer ended early reached the stack: the module read %d line(s)", len(got))
		}
	}
	result, err := authenticate(AccountService, fixtureAccount, []byte(credential))
	if err != nil || !result.Authenticated || !result.AccountAllowed {
		t.Fatalf("the whole answer after them: authenticated %v account %v err %v", result.Authenticated, result.AccountAllowed, err)
	}
	if got := lines(); len(got) != 1 || got[0] != credential {
		t.Fatalf("the module read %d line(s) for one whole answer, want exactly that answer", len(got))
	}
}
