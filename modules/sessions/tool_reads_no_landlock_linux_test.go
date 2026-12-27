// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// toolReadsNoLandlockEnv marks the re-executed test process whose Landlock is taken away.
const toolReadsNoLandlockEnv = "OLIVARES_TEST_TOOL_READS_NO_LANDLOCK"

// toolReadsTool is a vendor tool that answers the three reads and records each run in its
// account home: what a read made it do, and whether it ran at all.
const toolReadsTool = `#!/bin/sh
echo "$*" >> "$HOME/olivares-tool-runs"
case "$1 $2" in
"models --pure") echo "opencode/glm-5.3-flash-free" ;;
"--pure export") echo '{"info":{},"messages":[]}' ;;
"auth status") echo '{"loggedIn":true}' ;;
esac
`

type toolRead struct {
	run  func() error
	home string // the account home the tool writes its record to
	args string // what the read asks the tool
}

// toolReads builds a module whose children run through the real process runner, with
// confinement required as the engine composes it, and the three reads the engine makes with a
// vendor tool's own binary in a person's account home.
func toolReads(t *testing.T) map[string]toolRead {
	t.Helper()
	bin, data := t.TempDir(), t.TempDir()
	tool := filepath.Join(bin, "tool")
	if err := os.WriteFile(tool, []byte(toolReadsTool), 0o700); err != nil {
		t.Fatal(err)
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(NewProcRunner()), WithConfinement([]string{data}, true),
		WithDriverProgram(providerDriverOpenCode, tool), WithDriverProgram(providerDriverClaude, tool))
	stopModuleAtCleanup(t, m)
	openCode := ProviderHomeSnapshot{Driver: providerDriverOpenCode, UserHome: t.TempDir(), ConfigHome: t.TempDir()}
	claude := ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: t.TempDir(), ConfigHome: t.TempDir()}
	stored := ProviderHomeSnapshot{Driver: providerDriverOpenCode, UserHome: t.TempDir(), ConfigHome: t.TempDir()}
	ctx := context.Background()
	return map[string]toolRead{
		"the catalog read": {home: openCode.UserHome, args: "models --pure", run: func() error {
			_, err := m.readToolModelCatalog(ctx, openCode)
			return err
		}},
		"the sign-in status read": {home: claude.UserHome, args: "auth status --json", run: func() error {
			return m.requireClaudeCatalogLogin(ctx, claude, tool)
		}},
		"the stored-conversation reader": {home: stored.UserHome, args: "--pure export ses_fixture", run: func() error {
			return m.withStoredReader(ctx, tenant, model.Record{}, stored, func(release string) []string { return openCodeExportArgs(release, "ses_fixture") }, 10*time.Second,
				func(_ context.Context, proc Process) error {
					for range proc.Output() {
					}
					_, err := proc.Wait()
					return err
				})
		}},
	}
}

func (r toolRead) ran() bool {
	runs, _ := os.ReadFile(filepath.Join(r.home, "olivares-tool-runs"))
	return strings.Contains(string(runs), r.args)
}

// On a host that cannot confine a vendor tool (Landlock absent), the reads the engine makes
// with its binary are refused as a session is: 502, naming Landlock and olivares doctor, and
// the tool never runs. On a host that confines it, each still runs.
func TestToolReadsRefuseWithoutLandlockAndRunWhenConfined(t *testing.T) {
	if os.Getenv(toolReadsNoLandlockEnv) != "" {
		withoutLandlock(t)
		for name, read := range toolReads(t) {
			err := read.run()
			var refused *runErr
			if !errors.As(err, &refused) || refused.status != http.StatusBadGateway ||
				!strings.Contains(refused.msg, "Landlock") || !strings.Contains(refused.msg, "olivares doctor") {
				t.Errorf("%s on a host without Landlock = %v, want 502 naming Landlock and olivares doctor", name, err)
			}
			if read.ran() {
				t.Errorf("%s ran the tool on a host that cannot confine it", name)
			}
		}
		return
	}
	requireIsolationHost(t)
	t.Run("confined", func(t *testing.T) {
		for name, read := range toolReads(t) {
			if err := read.run(); err != nil {
				t.Errorf("%s on a host that confines it: %v", name, err)
			}
			if !read.ran() {
				t.Errorf("%s did not run the tool on a host that confines it", name)
			}
		}
	})
	t.Run("no Landlock", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestToolReadsRefuseWithoutLandlockAndRunWhenConfined$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), toolReadsNoLandlockEnv+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the host without Landlock: %v\n%s", err, out)
		}
	})
}
