// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// How long a license command waits for olivares-edition-switch.service after it rang
// license.changed: first for the switch to start (its first status write), then for it to finish.
// Tests shorten them.
var (
	editionSwitchStartWait = 15 * time.Second
	editionSwitchDoneWait  = 15 * time.Second
	editionSwitchPoll      = 250 * time.Millisecond
	// The data directory olivares-edition-switch.path watches.
	editionSwitchDataDir      = editionswitch.DefaultDataDir
	isEditionSwitchPathFailed = func() bool {
		return exec.Command("systemctl", "is-failed", "--quiet", "olivares-edition-switch.path").Run() == nil
	}
)

const (
	editionSwitchStartCommand = "sudo systemctl start olivares-edition-switch.service"
	editionSwitchResetCommand = "sudo systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path && " +
		"sudo systemctl start olivares-edition-switch.path olivares-edition-switch.service"
)

// reportEditionSwitch follows the edition switch a license change rang at rang, on a package install
// whose olivares-edition-switch.path is enabled, and writes one plain paragraph to w when the switch
// did not run, failed or is still running: what happened and the command that does it by hand. A
// switch that ran, or had nothing to do, is silent. It changes no exit code: the license change itself succeeded, and the
// switch is the root unit's work; it only stops the command from looking done when it is not.
func reportEditionSwitch(ctx context.Context, w io.Writer, dataDir string, rang time.Time) {
	// The path unit watches the package's data directory only.
	if filepath.Clean(dataDir) != editionSwitchDataDir || !isEditionSwitchPathEnabled() {
		return
	}
	if isEditionSwitchPathFailed() {
		fmt.Fprintf(w, "The edition switch did not run: olivares-edition-switch.path has failed and no longer sees license changes, "+
			"so the package channel of the license was not written, updated or removed. Run: %s\n", editionSwitchResetCommand)
		return
	}
	st := waitEditionSwitch(ctx, dataDir, rang, editionSwitchStartWait, func(*activation.EditionSwitchStatus) bool { return true })
	if st == nil {
		fmt.Fprintf(w, "The edition switch did not start within %s of this license change, so the package channel of the license "+
			"was not written, updated or removed. Run: %s\n", editionSwitchStartWait, editionSwitchStartCommand)
		return
	}
	st = waitEditionSwitch(ctx, dataDir, rang, editionSwitchDoneWait, func(s *activation.EditionSwitchStatus) bool {
		return s.Phase == activation.SwitchPhaseDone || s.Phase == activation.SwitchPhaseIdle || s.Phase == activation.SwitchPhaseFailed
	})
	switch {
	case st == nil:
		fmt.Fprintln(w, "The edition switch is still running. Follow it with: sudo journalctl -fu olivares-edition-switch.service")
	case nothingToSwitch(dataDir, st):
	case st.Phase == activation.SwitchPhaseFailed:
		fmt.Fprintf(w, "The edition switch failed (%s): %s\nSee: sudo journalctl -u olivares-edition-switch.service. When the cause is fixed, run: %s\n",
			st.ErrorCode, st.Message, editionSwitchStartCommand)
	}
}

// nothingToSwitch reports whether the switch, which writes this as failed, only had nothing to do: a license file comes
// without a package channel credential. The switch itself says so with an idle status, except where a key activation
// that ended left its state. A key activation comes with a credential, so on a server activated with its key a missing
// one is a failure that the person has to see.
func nothingToSwitch(dataDir string, st *activation.EditionSwitchStatus) bool {
	if st.ErrorCode != activation.SwitchErrChannelCredentialInvalid || keyActivatedHere(dataDir) {
		return false
	}
	_, err := os.Lstat(filepath.Join(dataDir, activation.ChannelCredentialFile))
	return os.IsNotExist(err)
}

// waitEditionSwitch polls public/edition-switch.status until a status written at or after rang
// satisfies ok, or wait passes; it returns that status or nil.
func waitEditionSwitch(ctx context.Context, dataDir string, rang time.Time, wait time.Duration, ok func(*activation.EditionSwitchStatus) bool) *activation.EditionSwitchStatus {
	deadline := time.Now().Add(wait)
	for {
		if st := activation.ReadEditionSwitchStatus(dataDir); st != nil && !st.UpdatedAt.Before(rang) && ok(st) {
			return st
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(editionSwitchPoll):
		}
	}
}
