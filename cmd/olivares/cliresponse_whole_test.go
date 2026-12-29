// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// An answer larger than the command reads is an error, and nothing of it reaches the output.
func TestCommandsRefuseAnAnswerTheyCannotReadWhole(t *testing.T) {
	size := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.CopyN(w, zeros{}, int64(size))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "client.yaml"))
	common := []string{"--server", srv.URL, "--token", "synthetic-token", "--tenant", "t-1"}

	size = maxCLIArchive
	out, _, err := execRoot(t, append([]string{"agent", "workspace", "archive", "ws-1", "a"}, common...)...)
	if err != nil || len(out) != size {
		t.Fatalf("an archive of the limit: %d bytes, %v", len(out), err)
	}
	size++
	out, _, err = execRoot(t, append([]string{"agent", "workspace", "archive", "ws-1", "a"}, common...)...)
	if err == nil || !strings.Contains(err.Error(), "larger than 80 MiB") || exitcode.From(err) != exitcode.Server || out != "" {
		t.Fatalf("an archive over the limit: %d bytes, %v", len(out), err)
	}
	size = 8<<20 + 1
	if _, _, err = execRoot(t, append([]string{"agent", "workspace", "ls"}, common...)...); err == nil || !strings.Contains(err.Error(), "larger than 8 MiB") {
		t.Fatalf("a list over the limit: %v", err)
	}
	if _, _, err = execRoot(t, "status", "--server", srv.URL); err == nil || !strings.Contains(err.Error(), "larger than 1 MiB") {
		t.Fatalf("a status over the limit: %v", err)
	}
}

// A policy piped in over the limit is refused, not published without its end.
func TestPolicyInputOverTheLimitIsRefused(t *testing.T) {
	policy := strings.Repeat("/", 1<<20)
	if got, err := readHookPEPValue(strings.NewReader(policy), "", "-", "policy"); err != nil || got != policy {
		t.Fatalf("a policy of the limit: %d bytes, %v", len(got), err)
	}
	if got, err := readHookPEPValue(strings.NewReader(policy+"\nforbid(principal, action, resource);"), "", "-", "policy"); err == nil || got != "" {
		t.Fatalf("a policy over the limit: %d bytes, %v", len(got), err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
