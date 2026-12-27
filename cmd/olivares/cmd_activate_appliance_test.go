// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// olivares-edition.service succeeds when its step only waits for the next run (exit 75), so `olivares activate` on
// Olivares AI Server says the licensed edition is active only when its package is installed.
func TestActivateOnServerSaysWhichEditionIsInstalled(t *testing.T) {
	const active = "Olivares AI Business is active on this Olivares AI Server.\n"
	const still = "The license for Olivares AI Business is installed, but this Olivares AI Server still runs Olivares AI Community.\n"
	const notOffered = "the channel does not offer olivares-business yet; the product is left as it is; nothing was changed, and the next run of the unit asks again"

	for name, tc := range map[string]struct {
		installed bool
		recorded  *entitledrepo.ChannelState
		badRecord bool
		journal   string
		want      string
	}{
		"the package is installed": {installed: true, want: active},
		"the channel cannot be read": {
			recorded: &entitledrepo.ChannelState{State: entitledrepo.ChannelUnreadable, Action: entitledrepo.ChannelActionRetry, Reason: "dnf: Status code: 503"},
			want:     still + "Reason: dnf: Status code: 503\n" + entitledrepo.RetryThen + "\nNext step: " + entitledrepo.RetryCommand + "\n",
		},
		"the channel refuses the license": {
			recorded: &entitledrepo.ChannelState{State: entitledrepo.ChannelUnreadable, Action: entitledrepo.ChannelActionWayBack, Reason: "dnf: Status code: 403"},
			want:     still + "Reason: dnf: Status code: 403\n" + entitledrepo.WayBackThen + "\nNext step: " + entitledrepo.WayBackCommand + "\n",
		},
		"the channel does not offer the package yet": {
			journal: "Starting olivares-edition.service...\nolivares-entitled-repo: edition: license file true: swap olivares for olivares-business\n" +
				"olivares-entitled-repo: " + notOffered + "\nFinished olivares-edition.service.\n",
			want: still + "Reason: " + notOffered + "\n" + entitledrepo.RetryThen + "\nNext step: " + entitledrepo.RetryCommand + "\n",
		},
		"nothing recorded and no journal": {
			want: still + "Reason: the edition step gave none here; see `sudo " + entitledrepo.InspectCommand + "`\n" + entitledrepo.RetryThen + "\nNext step: " + entitledrepo.RetryCommand + "\n",
		},
		"the record cannot be read": {badRecord: true, want: "\nNext step: " + entitledrepo.InspectCommand + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			public := filepath.Join(dir, activation.PublicSubdir)
			if err := os.MkdirAll(public, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.badRecord {
				if err := os.WriteFile(filepath.Join(public, entitledrepo.ChannelStateFile), []byte("{"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			keepApplianceHost(t)
			var started []string
			startApplianceUnit = func(_ context.Context, unit string) error {
				started = append(started, unit)
				if unit == "olivares-edition.service" && tc.recorded != nil {
					if _, err := entitledrepo.RecordChannelState(dir, *tc.recorded, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			appliancePaidPackageInstalled = func(context.Context) bool { return tc.installed }
			applianceUnitJournal = func(context.Context, string, time.Time) string { return tc.journal }

			var stdout bytes.Buffer
			cmd := &cobra.Command{Use: "activate"}
			cmd.SetContext(context.Background())
			cmd.SetOut(&stdout)
			cmd.SetErr(&bytes.Buffer{})
			if err := switchToLicensedBuild(cmd, installAppliance, dir, license.EditionBusiness, nil); err != nil {
				t.Fatalf("activate on the server: %v", err)
			}
			if want := []string{"olivares-entitled-repo.service", "olivares-edition.service"}; !slices.Equal(started, want) {
				t.Fatalf("started %q, want %q", started, want)
			}
			got := stdout.String()
			if tc.badRecord {
				if !strings.HasPrefix(got, still) || !strings.HasSuffix(got, tc.want) {
					t.Fatalf("stdout = %q, want the Community sentence and %q", got, tc.want)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("stdout = %q\nwant %q", got, tc.want)
			}
		})
	}
}

// keepApplianceHost puts the server's systemd, package database and journal back after the test.
func keepApplianceHost(t *testing.T) {
	t.Helper()
	prevStart, prevInstalled, prevJournal := startApplianceUnit, appliancePaidPackageInstalled, applianceUnitJournal
	t.Cleanup(func() {
		startApplianceUnit, appliancePaidPackageInstalled, applianceUnitJournal = prevStart, prevInstalled, prevJournal
	})
}

// A unit that fails is no bare exit status: `olivares activate` on Olivares AI Server says which edition the server has,
// why the unit failed and the next command, and ends with the exit code it always had. A systemctl that was interrupted
// says nothing about the unit, which goes on.
func TestActivateOnServerSaysWhyAUnitFailed(t *testing.T) {
	const refresh, edition = "olivares-entitled-repo.service", "olivares-edition.service"
	const diskFull = "prepare the edition swap: the data volume is 96% full"
	const swapJournal = "Starting olivares-edition.service...\nolivares-entitled-repo: edition: license file true: swap olivares for olivares-business\n" +
		"olivares-entitled-repo: " + diskFull + "\nolivares-edition.service: Main process exited, code=exited, status=1/FAILURE\n"
	still := func(unit string) string {
		return "The license for Olivares AI Business is installed, but " + unit + " failed, and this Olivares AI Server still runs Olivares AI Community.\n"
	}
	const again = "See `sudo journalctl -u olivares-edition.service`. When the cause is fixed, the command finishes the switch; it needs no key.\nNext step: sudo olivares activate"
	notRenewed := &entitledrepo.ChannelState{State: entitledrepo.ChannelNotRenewed, Action: entitledrepo.ChannelActionRetry, Reason: "the package credential is not valid"}
	killed := exec.Command("sh", "-c", "kill -KILL $$").Run()
	if killed == nil {
		t.Fatal("sh ended well: want it killed")
	}

	for name, tc := range map[string]struct {
		fails     string // the unit that fails
		cause     error
		installed bool
		recorded  *entitledrepo.ChannelState
		ago       time.Duration // how long before this run it was recorded
		journal   string
		want      string
	}{
		"the refresh cannot use the channel": {
			fails: refresh, recorded: notRenewed, journal: "olivares-entitled-repo: the same, with its command\n",
			want: still(refresh) + "Reason: the package credential is not valid\n" + entitledrepo.RetryThen + "\nNext step: " + entitledrepo.RetryCommand,
		},
		"the edition step fails": {
			fails: edition, journal: swapJournal, want: still(edition) + "Reason: " + diskFull + "\n" + again,
		},
		"the channel state is of an earlier run": {
			fails: edition, recorded: notRenewed, ago: 6 * time.Hour, journal: swapJournal, want: still(edition) + "Reason: " + diskFull + "\n" + again,
		},
		"the unit wrote no line": {
			fails: edition, cause: errors.New("exit status 1: Unit olivares-edition.service is masked."),
			want: still(edition) + "Reason: exit status 1: Unit olivares-edition.service is masked.\n" + again,
		},
		"the step fails after its swap": {
			fails: edition, installed: true, journal: "olivares-entitled-repo: start olivares.service: exit status 1\n",
			want: "Olivares AI Business is installed on this Olivares AI Server, but olivares-edition.service failed.\nReason: start olivares.service: exit status 1\n" +
				"See `sudo journalctl -u olivares-edition.service`. When the cause is fixed, run the command.\nNext step: sudo systemctl start olivares-edition.service",
		},
		"systemctl was interrupted": {
			fails: edition, cause: killed, journal: swapJournal, want: "start olivares-edition.service: signal: killed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, activation.PublicSubdir), 0o755); err != nil {
				t.Fatal(err)
			}
			record := func(at time.Time) {
				if _, err := entitledrepo.RecordChannelState(dir, *tc.recorded, at); err != nil {
					t.Fatal(err)
				}
			}
			if tc.recorded != nil && tc.ago > 0 {
				record(time.Now().Add(-tc.ago))
			}
			keepApplianceHost(t)
			var started []string
			startApplianceUnit = func(_ context.Context, unit string) error {
				started = append(started, unit)
				if unit != tc.fails {
					return nil
				}
				if tc.recorded != nil && tc.ago == 0 {
					record(time.Now())
				}
				if tc.cause != nil {
					return tc.cause
				}
				return errors.New("exit status 1")
			}
			appliancePaidPackageInstalled = func(context.Context) bool { return tc.installed }
			applianceUnitJournal = func(_ context.Context, unit string, _ time.Time) string {
				if unit != tc.fails {
					t.Errorf("read the journal of %s, want %s", unit, tc.fails)
				}
				return tc.journal
			}

			var stdout bytes.Buffer
			cmd := &cobra.Command{Use: "activate"}
			cmd.SetContext(context.Background())
			cmd.SetOut(&stdout)
			cmd.SetErr(&bytes.Buffer{})
			err := switchToLicensedBuild(cmd, installAppliance, dir, license.EditionBusiness, nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("activate on the server = %v\nwant %s", err, tc.want)
			}
			if code := exitcode.From(err); code != exitcode.Err {
				t.Errorf("exit code %d, want %d", code, exitcode.Err)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q beside the error", stdout.String())
			}
			if want := []string{refresh, edition}[:slices.Index([]string{refresh, edition}, tc.fails)+1]; !slices.Equal(started, want) {
				t.Errorf("started %q, want %q", started, want)
			}
		})
	}
}

// A unit that systemd refuses to start writes no line of its own: what systemctl said is the reason.
func TestStartApplianceUnitKeepsWhatSystemctlSaid(t *testing.T) {
	bin := t.TempDir()
	writePort(t, filepath.Join(bin, "systemctl"), "#!/bin/sh\necho \"Failed to $1 $2: Unit $2 is masked.\" >&2\nexit 1\n")
	t.Setenv("PATH", bin)
	const want = "exit status 1: Failed to start olivares-edition.service: Unit olivares-edition.service is masked."
	if err := startApplianceUnit(context.Background(), applianceEditionUnit); err == nil || err.Error() != want {
		t.Fatalf("startApplianceUnit = %v, want %s", err, want)
	}
	writePort(t, filepath.Join(bin, "systemctl"), "#!/bin/sh\necho 'Warning: the unit file changed on disk.' >&2\n")
	if err := startApplianceUnit(context.Background(), applianceEditionUnit); err != nil {
		t.Fatalf("a unit that started well = %v", err)
	}
}
