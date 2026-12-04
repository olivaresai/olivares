// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The session's network helper lives in the session's process namespace for the whole session,
// and any process there reads its command line in /proc. It carries no argument of the
// filesystem helper: not the server's protected paths, not the folders the tool may use
// (race-full 47192760209 on GitHub's runner read them there, as the session's own process).
func TestTheNetworkHelpersCommandLineHoldsNoConfinementArguments(t *testing.T) {
	dir := t.TempDir()
	protected := filepath.Join(t.TempDir(), "server-protected")
	if err := os.Mkdir(protected, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	script := `for p in /proc/[0-9]*; do tr '\0' ' ' < "$p/cmdline" 2>/dev/null; echo; done`
	cmd, _, err := confine.Command(ctx, confine.Policy{ReadWrite: []string{dir}, Protect: []string{protected}}, "/bin/sh", "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir, cmd.Env = dir, []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	ready, release, _, err := Wrap(ctx, cmd, Policy{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ready(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("the session's tool: %v: %s", err, output.String())
		}
	case <-time.After(testHangBound):
		_ = cmd.Process.Kill()
		t.Fatal("the session's tool did not end")
	}
	var helper string
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, namespaceArg) {
			helper = line
		}
	}
	if helper == "" {
		t.Fatalf("the session saw no network helper, so this measures nothing:\n%s", output.String())
	}
	if strings.Contains(output.String(), protected) || strings.Contains(helper, "--protect") || strings.Contains(helper, dir) {
		t.Fatalf("the session read the filesystem helper's arguments in its network helper's command line: %q", helper)
	}
}
