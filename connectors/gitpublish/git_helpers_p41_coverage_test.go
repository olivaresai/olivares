// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestShellQuoteAndSSHPathOptionP41(t *testing.T) {
	if got := shellQuote(""); got != "''" {
		t.Errorf("shellQuote empty = %q, want ''", got)
	}
	if got := shellQuote("/usr/bin/ssh"); got != "'/usr/bin/ssh'" {
		t.Errorf("shellQuote plain = %q", got)
	}
	if got := shellQuote("a'b'c"); got != `'a'\''b'\''c'` {
		t.Errorf("shellQuote quotes = %q", got)
	}
	if got := shellQuote("$(rm -rf /)"); got != "'$(rm -rf /)'" {
		t.Errorf("shellQuote metachars = %q", got)
	}

	gotOpt := sshPathOption("IdentityFile", `/tmp/a\b"c%d/key-1`)
	wantOpt := `IdentityFile="/tmp/a\\b\"c%%d/key-1"`
	if gotOpt != wantOpt {
		t.Errorf("sshPathOption = %q, want %q", gotOpt, wantOpt)
	}
}

func TestAdmittedRemoteAndSSHUserP41(t *testing.T) {
	for _, good := range []string{"git", "deploy-bot", "user.name+1_a"} {
		if !admittedSSHUser(good) {
			t.Errorf("admittedSSHUser(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "-oProxyCommand=x", "user name", "a@b", "a/b"} {
		if admittedSSHUser(bad) {
			t.Errorf("admittedSSHUser(%q) = true, want false", bad)
		}
	}

	valid := []struct {
		scheme string
		raw    string
	}{
		{"https", "https://github.com/org/repo.git"},
		{"ssh", "ssh://git@github.com/org/repo.git"},
		{"ssh", "ssh://git@127.0.0.1:2222/org/repo.git"},
		{"file", "file:///srv/repos/app.git"},
	}
	for _, tc := range valid {
		if err := admittedRemote(tc.scheme, tc.raw); err != nil {
			t.Errorf("admittedRemote(%q, %q) = %v, want nil", tc.scheme, tc.raw, err)
		}
	}

	invalid := []struct {
		scheme string
		raw    string
	}{
		{"http", "http://github.com/org/repo.git"},
		{"https", "https://user@github.com/org/repo.git"},
		{"https", "https:///org/repo.git"},
		{"https", "https://github.com/org/repo.git?x=1"},
		{"https", "https://github.com/org/repo.git#frag"},
		{"https", "https://github.com/org/../repo.git"},
		{"https", "https://github.com/org/./repo.git"},
		{"ssh", "ssh://github.com/org/repo.git"},
		{"ssh", "ssh://git:secret@github.com/org/repo.git"},
		{"ssh", "ssh://-opt@github.com/org/repo.git"},
		{"ssh", "ssh://git@github.com:99999/org/repo.git"},
		{"ssh", "ssh://git@-host/org/repo.git"},
		{"file", "file://user@localhost/srv/repo.git"},
		{"file", "file://localhost"},
	}
	for _, tc := range invalid {
		if err := admittedRemote(tc.scheme, tc.raw); !errors.Is(err, ErrDestination) {
			t.Errorf("admittedRemote(%q, %q) = %v, want ErrDestination", tc.scheme, tc.raw, err)
		}
	}
}

func TestGuardAndClosedEnvP41(t *testing.T) {
	for _, tc := range []struct {
		scheme string
		want   string
	}{
		{"https", "protocol.https.allow=always"},
		{"ssh", "protocol.ssh.allow=always"},
		{"file", "protocol.file.allow=always"},
	} {
		g := guard(tc.scheme)
		if !slices.Contains(g, "protocol.allow=never") || !slices.Contains(g, tc.want) {
			t.Errorf("guard(%q) = %v, missing %q", tc.scheme, g, tc.want)
		}
	}
	gNone := guard("")
	for _, v := range gNone {
		if strings.HasSuffix(v, ".allow=always") {
			t.Errorf("guard('') unexpectedly allowed a protocol: %q", v)
		}
	}

	x := &Executor{git: "/usr/bin/git", home: "/tmp/empty-home"}
	env := x.closedEnv(Secret{}, "")
	if !slices.Contains(env, "GIT_CONFIG_NOSYSTEM=1") || !slices.Contains(env, "GIT_NO_REPLACE_OBJECTS=1") {
		t.Errorf("closedEnv missing required isolation vars: %v", env)
	}
	for _, e := range env {
		if strings.HasPrefix(e, "GIT_DIR=") || strings.HasPrefix(e, "GIT_CONFIG_COUNT=") {
			t.Errorf("closedEnv unexpectedly included %q", e)
		}
	}

	hdr := NewSecret("Authorization: Bearer tok-xyz")
	envFull := x.closedEnv(hdr, "/srv/repos/r1.git")
	if !slices.Contains(envFull, "GIT_DIR=/srv/repos/r1.git") ||
		!slices.Contains(envFull, "GIT_CEILING_DIRECTORIES=/srv/repos") ||
		!slices.Contains(envFull, "GIT_CONFIG_COUNT=1") ||
		!slices.Contains(envFull, "GIT_CONFIG_VALUE_0=Authorization: Bearer tok-xyz") {
		t.Errorf("closedEnv with repo+header missing expected entries: %v", envFull)
	}
}

func TestStderrHeadRedactionAndTruncationP41(t *testing.T) {
	if got := printable("ok\x00\x1f\t!\x7e\x7f"); got != "ok!~" {
		t.Errorf("printable = %q, want %q", got, "ok!~")
	}

	// Full secret redaction across first non-empty line only.
	var h stderrHead
	_, _ = h.Write([]byte("\n  fatal: auth failed for Bearer supersecret123\nsecond line ignored"))
	sec := NewSecret("Authorization: Bearer supersecret123")
	got := h.line(sec)
	if strings.Contains(got, "supersecret123") || strings.Contains(got, "Bearer") {
		t.Errorf("secret leaked in stderrHead.line: %q", got)
	}
	if !strings.Contains(got, redacted) || strings.Contains(got, "second line") {
		t.Errorf("unexpected redacted line: %q", got)
	}

	// Cut mid-word prefix redaction when stderr fills stderrHeadMax without newline.
	var hCut stderrHead
	prefix := strings.Repeat("x", stderrHeadMax-10)
	_, _ = hCut.Write([]byte(prefix + "supersecre"))
	_, _ = hCut.Write([]byte("t123 trailing"))
	if len(hCut.b) != stderrHeadMax {
		t.Fatalf("stderrHead len = %d, want %d", len(hCut.b), stderrHeadMax)
	}
	cutLine := hCut.line(NewSecret("supersecret123"))
	if len(cutLine) > causeMax {
		t.Errorf("cutLine length %d exceeds causeMax %d", len(cutLine), causeMax)
	}
	if strings.Contains(cutLine, "supersecre") || !strings.HasSuffix(cutLine, redacted) {
		t.Errorf("cut prefix was not redacted: %q", cutLine)
	}
	if !strings.Contains(cutLine, "...") {
		t.Errorf("overlong line should elide middle with '...': %q", cutLine)
	}
}
