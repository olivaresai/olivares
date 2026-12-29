// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/hostcmd"
)

// cmd_upgrade_timer.go generates an OPT-IN systemd timer + service for `olivares
// upgrade --install-timer`. Auto-update is never on by default — a control
// plane does not change under an operator without a maintenance window — so this
// only EMITS the units (to stdout, or to --timer-dir); enabling them is a deliberate
// `systemctl enable` the operator runs. The generated service runs
// `upgrade --if-eligible` so a partial (staged) rollout is honored: a node upgrades
// only when it is in the manifest's cohort, in the window, never mid-day by surprise.

// Actions `upgrade --install-timer` reports: the same two units either WRITTEN to
// --timer-dir or printed for the operator to save. Both exit 0 having installed
// nothing, so this is the only field that tells a script which happened.
const (
	upgradeTimerActionWrote   = "wrote-timer-units"
	upgradeTimerActionPrinted = "printed-timer-units"
)

// connectedTimerDefaultSchedule is the OnCalendar of an --enterprise --connect unit generated without
// --timer-schedule: daily, in the same 03:00 window as the weekly default of every other unit.
const connectedTimerDefaultSchedule = "*-*-* 03:00:00"

// upgradeTimerResult is the -o json pane of `upgrade --install-timer`.
//
// This leaf has its OWN document rather than sharing upgradeResult, because it
// shares no fact with it: it returns at the top of runUpgrade, before an OTA key,
// a source or a manifest exists, so there is no channel state, no plan and no
// installed version to report. Forcing one shape over both would mean a document
// that is two thirds empty on whichever call the operator made.
//
// IT CARRIES THE UNIT TEXT, not only the paths, and that is the whole point on the
// print path. Those two blocks are the command's PRODUCT — the reason
// progressstream.go leaves them on stdout — and prose framed by `# ---- …` headers
// is exactly what a config-management tool cannot consume. As `service_unit` /
// `timer_unit` the same bytes are installable without a screen-scrape, and they are
// present on BOTH paths so the document has one shape: with --timer-dir the two
// paths fill in as well, and without it they are "".
type upgradeTimerResult struct {
	Action   string `json:"action"`
	Channel  string `json:"channel"`
	Schedule string `json:"schedule"`
	// DownloadProtocol is the gated download protocol the scheduled enterprise run is pinned to
	// (release-v1 | legacy). Omitted for a community unit, where the flag has no meaning and the
	// existing timer JSON key set must stay byte-stable (TestL4UpgradeInstallTimerBothPanes).
	DownloadProtocol string `json:"download_protocol,omitempty"`
	ExecStart        string `json:"exec_start"`
	ServicePath      string `json:"service_path"`
	TimerPath        string `json:"timer_path"`
	ServiceUnit      string `json:"service_unit"`
	TimerUnit        string `json:"timer_unit"`
}

// generateUpgradeTimer renders the .service and .timer units and either writes them
// to --timer-dir or prints them with install instructions. It performs no network.
func generateUpgradeTimer(cmd *cobra.Command, o *upgradeOptions) error {
	// The binary the timer invokes: an explicit --target, else the running exe.
	bin, err := resolveTargetBinary(o.target)
	if err != nil {
		return err
	}
	// The package manager owns the installed binary. A unit that upgrades it in place would
	// replace a file dpkg, rpm or apk tracks, or fail every night, so no unit is written.
	// A container swaps its data volume, not the image's file: the upgrade's guard exempts it too.
	if !inContainer() && isInstalledPackageBinary(bin) {
		msg := fmt.Sprintf("%s is installed by a system package: %s; --install-timer writes no unit for it", bin, packageManagerRoute)
		if o.enterprise && o.connect {
			// A connected unit is also the credential's upkeep. No unit is written, so say what keeps it:
			// the refresh command, run by the operator (it runs only when it is run).
			msg += "; the connected credential is not refreshed by a timer here: run `olivares license connect refresh` yourself, on your own schedule"
		}
		return exitcode.New(exitcode.Usage, errors.New(msg))
	}

	// Build the upgrade invocation. --if-eligible + --yes make it unattended and
	// rollout-aware; --channel selects the stream. The enterprise token is NEVER
	// inlined — it is read from an EnvironmentFile so the unit file carries no secret.
	args := []string{"upgrade", "--channel", o.channel, "--if-eligible", "--yes"}
	if o.endpoint != "" {
		args = append(args, "--endpoint", shellQuote(o.endpoint))
	}
	// Pin the data dir into the unattended invocation so the license CRL the run
	// observes is recorded where the engine's seat policy reads it. Without
	// it the timer would default the dir per-run and the observation store could
	// land somewhere the engine never looks. Resolve it the same way the engine does.
	crlDir := o.dataDir
	if crlDir == "" {
		resolved, err := defaultDataDir()
		if err != nil {
			return err
		}
		crlDir = resolved
	}
	// systemd reads a unit line by line, so a line break in a value would write directives of its own.
	for _, v := range []string{bin, crlDir, o.channel, o.endpoint, o.license, o.pubkey, o.timerSchedule} {
		if strings.ContainsFunc(v, unicode.IsControl) {
			return exitcode.New(exitcode.Usage, fmt.Errorf("%q holds a line break or another control character, which a systemd unit cannot hold; --install-timer writes no unit", v))
		}
	}
	args = append(args, "--data-dir", shellQuote(crlDir))
	envFileHint := ""
	protocol := ""
	if o.enterprise {
		// The token is NOT inlined as `--token ${OLIVARES_UPGRADE_TOKEN}`: systemd would expand it
		// into ExecStart, and a download token in a unit's argv is readable in
		// `/proc/<pid>/cmdline` by any local user for the life of the run. `upgrade --enterprise`
		// reads OLIVARES_UPGRADE_TOKEN from the environment (buildUpdateSource), which the
		// EnvironmentFile provides, so the bearer travels in the process environment and the
		// Authorization header, never the command line.
		//
		// The gated download protocol IS pinned. An operator who generates the unit with
		// `--download-protocol legacy` chose it for the gateway the unit will talk to; a unit that
		// dropped it would default the scheduled run to release-v1 against that gateway and fail
		// every night (R7 of the 2026-09-05 review). runUpgrade validated the value before this
		// generator ran, so what is written here is what was accepted.
		protocol = o.downloadProtocol
		if protocol == "" {
			protocol = downloadProtocolReleaseV1
		}
		args = append(args, "--enterprise", "--download-protocol", protocol)
		if o.connect {
			// The connected unit carries NO secret and needs no EnvironmentFile: each run proves
			// possession of the key under --data-dir and receives a fresh bearer in memory.
			args = append(args, "--connect")
		} else {
			envFileHint = "EnvironmentFile=-/etc/olivares/upgrade.env\n"
		}
	}
	// Trust and license selection are pinned too, so the scheduled run verifies what the operator's
	// run verified. Both are paths or public keys, never secrets.
	if o.license != "" {
		args = append(args, "--license", shellQuote(o.license))
	}
	if o.pubkey != "" {
		args = append(args, "--pubkey", shellQuote(o.pubkey))
	}
	// systemd expands a % in a unit, inside quotes too (%h is a home), so one in a path is written %%.
	execStart := strings.ReplaceAll(shellQuote(bin)+" "+strings.Join(args, " "), "%", "%%")

	service := fmt.Sprintf(`# olivares-upgrade.service — opt-in automatic update check.
# Runs a rollout-aware, verified in-place upgrade in a maintenance window. It is
# SAFE to interrupt: the swap is atomic with automatic rollback, and --if-eligible
# skips nodes outside the staged-rollout cohort. The service needs write access to
# the installed binary (%s) and its directory.
#
# ONE AGENT PER BINARY, NOT ONE PER CHANNEL. Install ONE timer. Do not copy these
# units under a second name to follow a second channel: `+"`upgrade`"+` takes an
# exclusive lock on the target for the whole prepare-download-swap sequence, so the
# second run exits 5 (Conflict) without installing anything. That refusal is the
# safe outcome, not the intended workflow — before the lock existed, two runs
# landing in the same second overwrote each other's rollback backup, and the loser's
# automatic rollback restored the winner's binary and reported success. Change
# channel by changing --channel on this one unit.
[Unit]
Description=Olivares AI — verified in-place upgrade (channel %s)
Documentation=https://olivares.ai/docs (docs/UPGRADE-AND-ROLLBACK.md)
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
%sExecStart=%s
# Do not fail the timer if there is simply nothing to do / not yet in the cohort.
SuccessExitStatus=0
Nice=10
`, bin, o.channel, envFileHint, execStart)

	connectedNote := ""
	schedule := o.timerSchedule
	if o.enterprise && o.connect {
		// A connected unit is also the credential's upkeep, so its default is daily. An explicitly
		// given --timer-schedule is kept exactly as typed; no calendar expression is interpreted here.
		if f := cmd.Flags().Lookup("timer-schedule"); f == nil || !f.Changed {
			schedule = connectedTimerDefaultSchedule
		}
		connectedNote = `# CONNECTED UNIT. Each run first refreshes the connected credential by proof of possession, and
# it refreshes ONLY when this timer fires: nothing schedules a refresh from the credential's refresh
# planning boundary (` + "`olivares license connect status`" + `, last.effective_until). Without
# --timer-schedule a connected unit runs daily. A provisional line's lease lasts 72 hours, and its
# refresh is meant to happen 12 hours before it ends; a daily run leaves room for that only while
# this host and service actually run. This is a fixed cadence, not a deadline. A slower explicit
# --timer-schedule can let such a line lapse between runs: then run
# ` + "`olivares license connect refresh`" + ` on its own shorter schedule. Upgrading the binary does not
# rewrite this unit; regenerate it with ` + "`olivares upgrade --install-timer --enterprise --connect`" + `.
`
	}
	timer := fmt.Sprintf(`# olivares-upgrade.timer — opt-in schedule for the verified upgrade.
# Enable with:  systemctl enable --now olivares-upgrade.timer
%s[Unit]
Description=Olivares AI — scheduled verified upgrade check (channel %s)

[Timer]
OnCalendar=%s
# Spread the fleet across the window so a channel host is never thundered.
RandomizedDelaySec=30m
# Catch up a missed run (host was down) at next boot, but not immediately.
Persistent=true

[Install]
WantedBy=timers.target
`, connectedNote, o.channel, schedule)

	res := upgradeTimerResult{
		Channel:          o.channel,
		Schedule:         schedule,
		DownloadProtocol: protocol,
		ExecStart:        execStart,
		ServiceUnit:      service,
		TimerUnit:        timer,
	}

	if o.timerDir != "" {
		if err := os.MkdirAll(o.timerDir, 0o755); err != nil {
			return err
		}
		sp := filepath.Join(o.timerDir, "olivares-upgrade.service")
		tp := filepath.Join(o.timerDir, "olivares-upgrade.timer")
		if err := os.WriteFile(sp, []byte(service), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(tp, []byte(timer), 0o644); err != nil {
			return err
		}
		res.Action = upgradeTimerActionWrote
		res.ServicePath = sp
		res.TimerPath = tp
		return renderOut(cmd, func(w io.Writer) error {
			fmt.Fprintf(w, "wrote %s\nwrote %s\n\n", sp, tp)
			if _, werr := fmt.Fprintf(w, "enable with:\n  sudo cp %s /etc/systemd/system/\n  sudo systemctl daemon-reload\n  sudo systemctl enable --now olivares-upgrade.timer\n", hostcmd.Words(sp, tp)); werr != nil {
				return werr
			}
			if o.enterprise && !o.connect {
				_, werr := fmt.Fprintln(w, "\nOlivares AI Business: put your download token in /etc/olivares/upgrade.env (0600):\n  OLIVARES_UPGRADE_TOKEN=<token-from-your-license-email>")
				return werr
			}
			return nil
		}, res)
	}

	res.Action = upgradeTimerActionPrinted
	return renderOut(cmd, func(w io.Writer) error {
		fmt.Fprintln(w, "# ---- /etc/systemd/system/olivares-upgrade.service ----")
		fmt.Fprint(w, service)
		fmt.Fprintln(w, "\n# ---- /etc/systemd/system/olivares-upgrade.timer ----")
		fmt.Fprint(w, timer)
		fmt.Fprintln(w, "\n# Install: save the two blocks above, then:")
		fmt.Fprintln(w, "#   sudo systemctl daemon-reload && sudo systemctl enable --now olivares-upgrade.timer")
		if o.enterprise && !o.connect {
			fmt.Fprintln(w, "# Olivares AI Business: OLIVARES_UPGRADE_TOKEN=<token> in /etc/olivares/upgrade.env (chmod 0600).")
		}
		_, werr := fmt.Fprintln(w, "# (Or write the files directly with:  olivares upgrade --install-timer --timer-dir <dir>)")
		return werr
	}, res)
}

// isInstalledPackageBinary reports whether a system package owns bin, as the package manager
// answers (packageowner.go). A symlink to a package's file is followed, so a link named
// elsewhere is refused the same way; where the file sits decides nothing.
func isInstalledPackageBinary(bin string) bool {
	return packageOwnerOf(bin).Owned()
}

// shellQuote is s as one word of a printed command, for the shell the administrator pastes it in (hostcmd.Word) and
// for a systemd ExecStart, where the caller also doubles each %.
func shellQuote(s string) string { return hostcmd.Word(s) }
