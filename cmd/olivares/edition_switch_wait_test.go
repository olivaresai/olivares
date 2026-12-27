// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// withEditionSwitchUnit makes dir the watched data directory, with the path unit enabled and in
// the given failed state, and short waits.
func withEditionSwitchUnit(t *testing.T, dir string, pathFailed bool) {
	t.Helper()
	prevDir, prevEnabled, prevFailed := editionSwitchDataDir, isEditionSwitchPathEnabled, isEditionSwitchPathFailed
	prevStart, prevDone, prevPoll := editionSwitchStartWait, editionSwitchDoneWait, editionSwitchPoll
	t.Cleanup(func() {
		editionSwitchDataDir, isEditionSwitchPathEnabled, isEditionSwitchPathFailed = prevDir, prevEnabled, prevFailed
		editionSwitchStartWait, editionSwitchDoneWait, editionSwitchPoll = prevStart, prevDone, prevPoll
	})
	editionSwitchDataDir = dir
	isEditionSwitchPathEnabled = func() bool { return true }
	isEditionSwitchPathFailed = func() bool { return pathFailed }
	editionSwitchStartWait, editionSwitchDoneWait, editionSwitchPoll = 300*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond
}

func TestEditionSwitchReport(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pathFailed bool
		activated  bool                             // this server is activated with its key
		statuses   []activation.EditionSwitchStatus // written after the ring, in order
		before     bool                             // a status from before the ring only
		want       string                           // "" means silent
	}{
		{name: "the switch did not start", want: "The edition switch did not start within 300ms of this license change, so the package channel of the license was not written, updated or removed. Run: sudo systemctl start olivares-edition-switch.service"},
		{name: "only an older status", before: true, want: "did not start within"},
		{name: "the path unit failed", pathFailed: true, want: "olivares-edition-switch.path has failed and no longer sees license changes, so the package channel of the license was not written, updated or removed. Run: sudo systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path && sudo systemctl start olivares-edition-switch.path olivares-edition-switch.service"},
		{name: "the switch ran", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseChecking}, {Phase: activation.SwitchPhaseDone, Edition: "business"}}},
		{name: "the switch removed the channel", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseIdle}}},
		{name: "the switch failed", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseFailed, ErrorCode: "network", Message: "the package channel did not answer."}},
			want: "The edition switch failed (network): the package channel did not answer.\nSee: sudo journalctl -u olivares-edition-switch.service. When the cause is fixed, run: sudo systemctl start olivares-edition-switch.service"},
		{name: "the switch is still running", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseInstalling}}, want: "The edition switch is still running."},
		// A license file comes without a package channel credential, so the switch had nothing to do. A key activation comes
		// with one: there a missing credential is a failure, as a license that cannot be read is on any server.
		{name: "a license file", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseFailed, ErrorCode: activation.SwitchErrChannelCredentialInvalid}}},
		{name: "an activated server without its channel credential", activated: true, statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseFailed, ErrorCode: activation.SwitchErrChannelCredentialInvalid}},
			want: "The edition switch failed (" + activation.SwitchErrChannelCredentialInvalid + ")"},
		{name: "a license that cannot be read", statuses: []activation.EditionSwitchStatus{{Phase: activation.SwitchPhaseFailed, ErrorCode: activation.SwitchErrLicenseMissingOrExpired}},
			want: "The edition switch failed (" + activation.SwitchErrLicenseMissingOrExpired + ")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, activation.PublicSubdir), 0o755); err != nil {
				t.Fatal(err)
			}
			withEditionSwitchUnit(t, dir, tc.pathFailed)
			if tc.activated {
				if err := activation.WriteRefreshState(dir, &activation.RefreshState{State: activation.StateActive, InstanceID: "inst_0123456789abcdef01234567"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.before {
				if err := activation.WriteEditionSwitchStatus(dir, activation.EditionSwitchStatus{Phase: activation.SwitchPhaseDone, UpdatedAt: time.Now().Add(-time.Minute)}); err != nil {
					t.Fatal(err)
				}
			}
			rang := time.Now()
			for _, st := range tc.statuses {
				st.UpdatedAt = time.Now()
				if err := activation.WriteEditionSwitchStatus(dir, st); err != nil {
					t.Fatal(err)
				}
			}
			var out strings.Builder
			reportEditionSwitch(context.Background(), &out, dir, rang)
			got := strings.TrimSpace(out.String())
			if tc.want == "" {
				if got != "" {
					t.Fatalf("a switch that ran must be silent, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("report %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// Nothing is waited for or said where olivares-edition-switch.path does not watch: another data
// directory, or a host whose path unit is not enabled (a container, Olivares AI Server, no systemd).
func TestEditionSwitchReportOnlyWhereThePathUnitWatches(t *testing.T) {
	dir := t.TempDir()
	withEditionSwitchUnit(t, dir, false)
	var out strings.Builder
	start := time.Now()
	reportEditionSwitch(context.Background(), &out, t.TempDir(), start)
	isEditionSwitchPathEnabled = func() bool { return false }
	reportEditionSwitch(context.Background(), &out, dir, start)
	if out.Len() != 0 || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("reported %q after %s where the path unit does not watch", out.String(), time.Since(start))
	}
}

// `olivares license install` on a package install says when the switch did not start, and keeps
// its exit code: the license itself was installed.
func TestLicenseInstallSaysWhenTheEditionSwitchDidNotStart(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	svc, _, _ := newTestLicenseService(t)
	withEditionSwitchUnit(t, svc.dataDir, false)
	blob := signTestLicence(t, "Switch report", time.Now().Add(24*time.Hour))
	out, err := installLicence(t, blob, "--data-dir", svc.dataDir)
	if err != nil {
		t.Fatalf("the install must still succeed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "The edition switch did not start within") || !strings.Contains(out, editionSwitchStartCommand) {
		t.Fatalf("no switch report in:\n%s", out)
	}
}

// A license command that worked does not say that the edition switch failed when the change left the switch nothing to
// do: `olivares license uninstall` on the Community package, and `olivares license install` of a license that came
// without a package channel credential or whose term has ended. The real switcher writes the status here, as the path
// unit would start it.
func TestLicenseCommandsAreSilentWhenThereIsNothingToSwitch(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	svc, _, _ := newTestLicenseService(t)
	dir, root := svc.dataDir, t.TempDir()
	withEditionSwitchUnit(t, dir, false)
	editionSwitchStartWait, editionSwitchDoneWait = 10*time.Second, 10*time.Second
	switcher := func(wantCode string) (stop func()) {
		done := make(chan string, 1)
		changed := filepath.Join(dir, activation.PublicSubdir, activation.LicenseChangedFile)
		before, _ := os.Stat(changed)
		go func() {
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				now, err := os.Stat(changed)
				if err != nil || (before != nil && now.ModTime().Equal(before.ModTime())) {
					continue
				}
				res, _ := editionswitch.Run(context.Background(), editionswitch.Config{
					DataDir: dir, RootFS: root, LockPath: filepath.Join(root, "switch.lock"),
					EtcTrustPath: filepath.Join(root, "trust.json"), ServiceEnvPath: filepath.Join(root, "service.env"),
					EUID:            func() int { return 0 },
					DetectManager:   func() string { return pkgManagerApt },
					IsPaidInstalled: func(context.Context, string) (bool, error) { return false, nil },
				})
				done <- res.Status.ErrorCode
				return
			}
			done <- "the license change was not signaled"
		}()
		return func() {
			t.Helper()
			if code := <-done; code != wantCode {
				t.Fatalf("switch error code %q, want %q: the premise of this case is gone", code, wantCode)
			}
		}
	}
	switched := switcher("")
	out, err := installLicence(t, signTestLicence(t, "No package channel", time.Now().Add(24*time.Hour)), "--data-dir", dir)
	if err != nil || strings.Contains(out, "edition switch") {
		t.Fatalf("install: %v\n%s", err, out)
	}
	switched()
	switched = switcher("")
	out, err = installLicence(t, signTestLicence(t, "Term ended", time.Now().Add(-48*time.Hour)), "--data-dir", dir)
	if err != nil || strings.Contains(out, "edition switch") {
		t.Fatalf("install of a license whose term has ended: %v\n%s", err, out)
	}
	switched()
	switched = switcher("")
	stdout, stderr, err := execRoot(t, "license", "uninstall", "--data-dir", dir, "--yes")
	if err != nil || strings.Contains(stdout+stderr, "edition switch") {
		t.Fatalf("uninstall: %v\n%s%s", err, stdout, stderr)
	}
	switched()
}
