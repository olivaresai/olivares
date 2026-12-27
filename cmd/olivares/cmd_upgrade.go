// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/secure"
)

// cmd_upgrade.go is the OTA in-place upgrade for `olivares upgrade`: it
// GENERALISES the enterprise-only path into ONE framework that upgrades a
// community OR an enterprise binary to a newer signed release, verified OFFLINE and
// swapped atomically with automatic rollback. It reuses the primitives
// (atomicSwap / execProbe / downloadGated / resolveReleaseKey / requireValidLicense)
// and adds the layers a professional updater needs: a signed per-CHANNEL manifest
// (core/release, TUF-lite), ANTI-ROLLBACK (never silently downgrade — an explicit
// audited --force-rollback), staged ROLLOUT cohorts, AIR-GAP bundles (--bundle),
// and an opt-in systemd TIMER (--install-timer).
//
// Trust boundary (unchanged): the OFFLINE signature, not the transport.
// The per-channel manifest.json is verified against the embedded (or --pubkey)
// dedicated Ed25519 OTA key BEFORE any decision; the downloaded artifact is bound to the
// manifest's signed SHA-256 before it is ever executed; the candidate exec-probes
// OK before the swap and auto-rolls-back if the installed binary does not run. A
// build with no key and no --pubkey fails closed — there is no unverified upgrade.
//
// HONESTY: a Go binary is not live-patched. "OTA" here is a verified binary swap
// plus a zero-downtime service handover (SO_REUSEPORT drain, or rolling HA) — never
// "hot patching" of the running process (docs/UPGRADE-AND-ROLLBACK.md).

// maxArtifactBytes bounds a download, and each file unpacked from it, so a hostile endpoint cannot
// exhaust disk. The upgrade streams to disk and never holds an artifact in memory, so this is a disk
// bound only: 2 GiB, four times the 1.0.0 Business binary (518,504,574 bytes), which the former
// 512 MiB had left a few percent of room.
const maxArtifactBytes int64 = 2 << 30

// Default manifest/artifact hosts. Community pulls from the PUBLIC REPOSITORY'S GITHUB
// RELEASES; enterprise from the licensed download worker (gate contract).
//
// ⛔ THE COMMUNITY DEFAULT MOVED ON 2026-08-27, AND IT MOVED BECAUSE THE OLD ONE WAS A
// 404 THAT NOBODY WAS GOING TO SERVE. It was `https://olivares.ai/updates`, and measured
// on that date `https://olivares.ai/updates`, `/updates/stable/manifest.json` and its
// `.sig` all answered 404 — no workflow in .github/ produced anything under that path and
// no server served it, which is why scripts/check-emitted-urls.sh carried the URL with the
// owner `release-blocker-no-producer-no-server`. Every community binary shipped with that
// pin would have had `olivares upgrade` fail on its first run.
//
// The destination is not a preference: the community update channel is served
// from the GitHub Releases of the public repository, with an independent R2
// mirror kept only as a fallback that is not built by default. This replaces
// an earlier plan that put the channel on the web repository, a plan the
// backlog still described and which was corrected in the same change as this line.
//
// The release is published in two phases: `olivaresai/olivares` does not carry a release
// until the first one is published, so this pin resolves to a 404 until then —
// the same
// honest state the README already documents ("not published yet; build from source"),
// but pointed at the place the release WILL be instead of a path nobody owns. Until
// then, and for a rehearsal, `--endpoint` selects any other repository or a static
// mirror; the two layouts it accepts are resolved by release.ResolveChannel.
const (
	defaultCommunityEndpoint  = "https://github.com/olivaresai/olivares"
	defaultEnterpriseEndpoint = "https://licenses.olivares.ai"
	// binaryName is the executable inside a community .tar.gz archive.
	binaryName = "olivares"
)

type upgradeOptions struct {
	enterprise       bool
	edition          string
	token            string
	endpoint         string
	channel          string
	pubkey           string
	dataDir          string
	license          string
	goos             string
	goarch           string
	target           string
	currentVersion   string
	bundle           string
	downloadProtocol string
	check            bool
	assumeYes        bool
	forceRollback    bool
	ifEligible       bool
	installTimer     bool
	connect          bool
	timerDir         string
	timerSchedule    string
	timeout          time.Duration
}

func newUpgradeCmd() *cobra.Command {
	o := &upgradeOptions{}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "upgrade",
		Short:       "Upgrade this binary in place to a newer signed release (verified, atomic, reversible)",
		Long: "upgrade replaces THIS installed binary with a newer signed release of the SAME edition,\n" +
			"verified OFFLINE and swapped atomically with a kept backup for rollback. It follows a\n" +
			"release CHANNEL (stable | security): it downloads that channel's signed manifest,\n" +
			"verifies it against the embedded OTA key, refuses a downgrade unless you pass\n" +
			"--force-rollback (audited), binds the artifact to the manifest's signed SHA-256, and only\n" +
			"then swaps — the running process is untouched until you restart it.\n\n" +
			"  olivares upgrade                     # community: upgrade to the latest stable release\n" +
			"  olivares upgrade --channel security  # take only security releases\n" +
			"  olivares upgrade --check             # show the plan (current -> available, CVEs) — no swap\n" +
			"  olivares upgrade --bundle f.tar.gz --check   # verify offline; installation requires Olivares AI Enterprise\n" +
			"  olivares upgrade --edition business # install or update the licensed Olivares AI Business build (needs a live license)\n" +
			"  olivares upgrade --install-timer     # print an opt-in systemd auto-check timer\n\n" +
			"An Olivares AI Business build reads `upgrade` as `upgrade --enterprise`: it never installs from the public\n" +
			"channel, so it needs a live license and a download token (or --connect).\n" +
			"A build with no embedded OTA key requires --pubkey (air-gapped / self-signed mirror).\n" +
			"--install-timer refuses a package-owned /usr/bin/olivares (deb, rpm, apk, AUR): the package manager upgrades it.\n" +
			"NOTE: a Go binary is not hot-patched; zero downtime is a drain + handover, see\n" +
			"docs/UPGRADE-AND-ROLLBACK.md.",
		Example: `  # Preview the latest stable upgrade without swapping
  olivares upgrade --check

  # Verify a local bundle without installing it (offline installation requires Olivares AI Enterprise)
  olivares upgrade --bundle ./olivares-release.tar.gz --check`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE:         func(cmd *cobra.Command, _ []string) error { return runUpgrade(cmd, o) },
	}
	f := cmd.Flags()
	f.BoolVar(&o.enterprise, "enterprise", false, "upgrade the licensed Olivares AI Business edition (gated download; needs a live license)")
	f.StringVar(&o.edition, "edition", "", "install or update the licensed build of this edition: engineer or business (or its alias enterprise), one build; the same route as --enterprise, and the one a Community build with an Olivares AI Engineer or Olivares AI Business license takes")
	f.StringVar(&o.token, "token", "", "Olivares AI Business download token from your license/fulfillment email")
	f.StringVar(&o.endpoint, "endpoint", "", "update channel source: a GitHub repository (https://github.com/<owner>/<repo>), one of its releases (…/releases/tag/<tag>), or a static mirror base (<base>/<channel>/manifest.json). Default: the public repository's releases; the license worker with --enterprise (the origin in "+imageLicensingEndpointFile+" when the image has one)")
	// `lts` is still a value release.ValidChannel accepts, so hiding it would document a
	// narrower validator than the one that runs. What it must NOT do is read as an offer:
	// no lts line is produced (PRICING-CANON.md:665-670 — general_backports: false), so a
	// build that follows it would ask for a manifest nobody publishes.
	f.StringVar(&o.channel, "channel", release.ChannelStable, "release channel: nightly | stable | security (default stable; lts is accepted by the validator, but no lts line is published)")
	f.StringVar(&o.pubkey, "pubkey", "", "base64 or @file Ed25519 OTA key to verify against (default: the key embedded in this build)")
	f.StringVar(&o.dataDir, "data-dir", "", "data directory (license + install-id) (default $OLIVARES_DATA_DIR, an existing ./olivares-data, else $XDG_DATA_HOME/olivares or ~/.local/share/olivares)")
	f.StringVar(&o.license, "license", "", "explicit license file path (Olivares AI Business; highest precedence)")
	f.StringVar(&o.goos, "os", runtime.GOOS, "target OS to download for")
	f.StringVar(&o.goarch, "arch", runtime.GOARCH, "target architecture to download for")
	f.StringVar(&o.target, "target", "", "binary path to replace (default: the running executable)")
	f.StringVar(&o.currentVersion, "current-version", "", "declare the version installed at --target when it cannot be probed (cross-arch staging, a noexec mount, or a build from source); keeps anti-rollback and min_version armed instead of guessing")
	f.StringVar(&o.bundle, "bundle", "", "verify a local bundle with --check; offline installation requires Olivares AI Enterprise")
	f.StringVar(&o.downloadProtocol, "download-protocol", downloadProtocolReleaseV1, "gated download protocol for --enterprise: release-v1 (default; resolves one consistent {version,set,manifest,signature} tuple) or legacy (the existing per-request /download route, for a custom or older gateway). A 404 from the new route is a compatibility diagnostic, not an automatic downgrade")
	f.BoolVar(&o.check, "check", false, "show the upgrade plan (current -> available, channel, CVEs) without swapping")
	f.BoolVarP(&o.assumeYes, "yes", "y", false, "do not prompt for confirmation before swapping")
	f.BoolVar(&o.forceRollback, "force-rollback", false, "allow installing an OLDER version than the running one (records an audit entry)")
	f.BoolVar(&o.ifEligible, "if-eligible", false, "only proceed if this node is in the manifest's staged-rollout cohort (used by the timer)")
	f.BoolVar(&o.installTimer, "install-timer", false, "emit an opt-in systemd timer+service that runs 'upgrade --if-eligible' in a maintenance window; refused for the package-owned /usr/bin/olivares, which the package manager upgrades")
	f.BoolVar(&o.connect, "connect", false, "with --enterprise: refresh this data directory's connected credential and download token by proof of possession ('license connect') instead of a pasted token; works when the installed credential has expired. It refreshes only when upgrade runs: a timer runs it on --timer-schedule, not at the credential's refresh planning boundary")
	f.StringVar(&o.timerDir, "timer-dir", "", "write the systemd units to this directory instead of printing them")
	f.StringVar(&o.timerSchedule, "timer-schedule", "Sun *-*-* 03:00:00", "systemd OnCalendar expression for the auto-check timer; when omitted, an --enterprise --connect timer runs daily (*-*-* 03:00:00)")
	f.DurationVar(&o.timeout, "timeout", upgradeStallDefault, "give up on a transfer that delivers no data for this long; a download that keeps arriving is never cut")
	cmd.AddCommand(newUpgradeRollbackCmd())
	return cmd
}

// applianceRollbackUnit is the Olivares appliance's rollback of its last product update: only a host with that unit
// has the data snapshot and the kept packages to return to. A variable so a test can stand a fake path in.
var applianceRollbackUnit = "/usr/lib/systemd/system/olivares-appliance-rollback.service"

// startUnit starts a unit and waits for its job, as systemctl start does for a oneshot unit; the tool's own
// messages go to standard error.
var startUnit = func(ctx context.Context, unit string) error {
	cmd := exec.CommandContext(ctx, "systemctl", "start", unit) // #nosec G204 -- fixed executable; sole production caller supplies the built-in rollback unit basename, never user input.
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

func newUpgradeRollbackCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rollback",
		Short:       "On Olivares AI Server: return the product to its data and packages before the last update",
		Long: "rollback starts the appliance's olivares-appliance-rollback.service and waits for it: it restores the\n" +
			"read-only snapshot of /var/lib/olivares that the last product update took, reinstalls the packages that\n" +
			"update replaced, and starts the product. Data written since the update is lost, except this server's\n" +
			"current license activation (refresh token, license.key, channel credential and instance fingerprint),\n" +
			"which is kept so a newer activation is never replaced by an older token from the snapshot (those files\n" +
			"are restored from the snapshot only when this server holds none). It refuses, before it stops anything,\n" +
			"when the last package transaction took no snapshot or kept no packages. Run it as root. Only Olivares AI\n" +
			"Server keeps these restore points (docs/UPGRADE-AND-ROLLBACK.md).",
		Example:      "  sudo olivares upgrade rollback",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			unit := filepath.Base(applianceRollbackUnit)
			if _, err := os.Stat(applianceRollbackUnit); err != nil {
				return exitcode.New(exitcode.Usage, fmt.Errorf("upgrade rollback returns Olivares AI Server to the data snapshot of its last product update, and this host has no %s", unit))
			}
			if err := startUnit(cmd.Context(), unit); err != nil {
				return fmt.Errorf("the rollback did not complete (%v); journalctl -u %s says why", err, unit)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "The product runs with its data and packages from before the last update; this server's current license activation was kept.")
			return nil
		},
	}
}

// Actions `upgrade` reports — what the run DID, as distinct from what it FOUND.
// A script needs both: three of these four exit 0 having installed nothing, and
// `status` alone cannot tell "in the cohort and installed" from "in the cohort,
// asked to check only" from "eligible but out of cohort". Same reason `egress
// actuate` carries an `action` beside its mode.
const (
	upgradeActionInstalled  = "installed"
	upgradeActionUpToDate   = "up-to-date"
	upgradeActionChecked    = "checked"
	upgradeActionNotInCohor = "not-in-cohort"
)

// Ordering verdicts, i.e. the `status:` line of the plan, as stable tokens. The
// prose spells them for a human ("DOWNGRADE (blocked unless --force-rollback)");
// these are what a consumer branches on.
//
// upgradeStatusUnknown is NOT reachable in an emitted document today, and saying
// so is more useful than leaving a consumer to write a branch for it: an unknown
// installed version is REFUSED at runUpgrade's `if !current.Known` arm, which
// returns an error before any renderer runs (the ordering guards are
// claims ABOUT the installed version, so an unknown one is refused rather than
// compared). The arm exists anyway because it mirrors printPlan's, and the two
// must not drift: if that refusal is ever relaxed or moved, the document gains
// the state at the same moment the prose does, instead of silently reporting
// "upgrade-available" for a version nobody could read.
const (
	upgradeStatusUpToDate  = "up-to-date"
	upgradeStatusAvailable = "upgrade-available"
	upgradeStatusDowngrade = "downgrade"
	upgradeStatusUnknown   = "unknown"
)

// upgradeResult is the -o json pane of `olivares upgrade`: ONE document for every
// desenlace that reaches a verdict about an upgrade, whether or not it installed.
//
// Its fields are the lines the text pane prints, one for one — the OTA key and
// source header, every field of printPlan, the CRL notes, and the terminal
// sentence — because the point of the pane is to make those lines readable
// without a parser, not to publish a second, richer view that then drifts.
//
// `installed` and `backup` are "" on the three desenlaces that install nothing.
// They are PRESENT and empty rather than absent so a consumer reads one shape:
// `action` says what happened, and the swap fields are how it happened.
//
// TWO THINGS THIS DOCUMENT DELIBERATELY DOES NOT COVER:
//
//   - A FAILED upgrade. Every refusal in this command is an error with its own
//     exit code and its own sentence on stderr — an expired manifest, a
//     wrong-channel answer, an unknown installed version, min_version, the
//     anti-rollback gate. Handing any of those back as a well-formed document is
//     how a pipeline comes to treat a refusal as a result, and the refusal
//     messages here are the ones that carry the way out.
//   - `--install-timer`. It returns at the top of runUpgrade, before a key, a
//     source or a manifest exists, so it shares no field with this document; it
//     has its own (upgradeTimerResult) for the same reason `superadmin status`
//     and `superadmin enable` do not share one.
type upgradeResult struct {
	Action string `json:"action"`
	Status string `json:"status"`
	// OTAKey is resolveReleaseKey's label for the anchor the manifest was verified
	// against, with its fingerprint: the difference between a run that trusted this
	// build's embedded key and one that trusted a key the caller supplied.
	OTAKey            string `json:"ota_key"`
	OTAKeyFingerprint string `json:"ota_key_fingerprint"`
	// Source is the sanitized transport label (public channel, licensed worker,
	// air-gap bundle): scheme://host and a bounded tag, never a token, userinfo,
	// path, query, fragment, or raw tag. describe() is the same value the prose prints.
	Source  string `json:"source"`
	Channel string `json:"channel"`
	// Current is the version installed AT TARGET, and CurrentDeclared says whether
	// it was measured or ASSERTED with --current-version. Collapsing those two into
	// one string is the substitution removed from the text pane; a document
	// that could not tell a reading of the box from an operator's claim would
	// re-open it on the machine side.
	Current         string `json:"current"`
	CurrentDeclared bool   `json:"current_declared"`
	Available       string `json:"available"`
	// ManifestVerified is set only after VerifyManifest succeeds for this check.
	ManifestVerified bool     `json:"manifest_verified"`
	ReleasedAt       string   `json:"released_at"`
	Security         bool     `json:"security"`
	Advisories       []string `json:"advisories"`
	MinVersion       string   `json:"min_version"`
	// EditionCurrent and EditionAvailable are the edition installed at the target
	// ("community", "enterprise", or "unknown" when the target did not say) and the edition
	// the licensed route delivers ("enterprise"). Business X.Y is cut from the same version
	// as Community X.Y, so current == available does not mean nothing to do when these
	// differ. Both are "" when the route is not the licensed one.
	EditionCurrent   string `json:"edition_current"`
	EditionAvailable string `json:"edition_available"`
	// Eligible is the staged-rollout cohort answer. The text pane prints a line
	// only when it is FALSE; the document always carries it, because "absent"
	// reading as "eligible" is the kind of default a rollout must not have.
	Eligible bool   `json:"eligible"`
	EOLAt    string `json:"eol_at"`
	Notes    string `json:"notes"`
	// CRLRecorded is the path the channel's license CRL was written to, "" when the
	// manifest carried no revocations. Warnings collects every WARNING: line the
	// run printed, in order, so a document consumer sees what a reader saw.
	//
	// "EVERY" IS LOAD-BEARING, and it cost a line to keep true: the last WARNING a
	// run can print — "rollback done but audit record failed" — is emitted AFTER
	// this document is built, so it has to be appended at that point rather than
	// collected here. Leaving it out would have made `warnings == []` the answer
	// for the one run where a forced downgrade went through with NO audit record,
	// which is precisely the run a fleet consumer must not read as clean. It stays
	// on stderr on both panes as well; the document repeats it, it does not move it.
	CRLRecorded string   `json:"crl_recorded"`
	Warnings    []string `json:"warnings"`
	Target      string   `json:"target"`
	Installed   string   `json:"installed"`
	Backup      string   `json:"backup"`
}

// upgradeStatusToken maps the plan to the token `status` carries, from the SAME
// three predicates printPlan branches on — so the pane and the prose cannot
// disagree about whether an unknown current version yields an ordering claim
// (it does not: that is the fail-open, and it is one arm here too).
func upgradeStatusToken(plan release.UpgradePlan) string {
	switch {
	case !plan.CurrentKnown:
		return upgradeStatusUnknown
	case plan.IsUpToDate():
		return upgradeStatusUpToDate
	case plan.IsRollback():
		return upgradeStatusDowngrade
	default:
		return upgradeStatusAvailable
	}
}

func runUpgrade(cmd *cobra.Command, o *upgradeOptions) (err error) {
	// The two selectors every path PINS — the channel and the gated download protocol — are
	// validated before anything is generated or fetched. They used to be checked after the
	// timer branch, so `--install-timer` wrote a unit for whatever was typed (R7 of the
	// 2026-09-05 review): a value the generator carries into a scheduled command is a value
	// that must have been validated first.
	if !release.ValidChannel(o.channel) {
		return fmt.Errorf("unknown --channel %q (want one of %s)", o.channel, strings.Join(release.Channels, " | "))
	}
	if !validDownloadProtocol(o.downloadProtocol) {
		return fmt.Errorf("unknown --download-protocol %q (want %s | %s)", o.downloadProtocol, downloadProtocolReleaseV1, downloadProtocolLegacy)
	}
	// The edition picks the route before anything reads o.enterprise, so --connect, the timer
	// generator and the source selection all see the same answer.
	if err := applyEditionFlag(cmd, o); err != nil {
		return err
	}
	if err := defaultToLicensedChannel(o); err != nil {
		return err
	}
	// --connect is the connected licensed route, so it is validated with the other selectors: a
	// timer unit must never pin a combination the run would refuse.
	if o.connect {
		switch {
		case !o.enterprise:
			return exitcode.New(exitcode.Usage, errors.New("--connect applies to --enterprise: the public channel needs no credential"))
		case o.bundle != "":
			return exitcode.New(exitcode.Usage, errors.New("--connect contacts the licensing service; --bundle stays offline and checks only the installed license"))
		case strings.TrimSpace(o.token) != "":
			return exitcode.New(exitcode.Usage, errors.New("--connect obtains the download token by proof of possession; do not pass --token"))
		}
	}
	if err := requireBundleInstallEdition(o); err != nil {
		return err
	}

	// --install-timer is a local, network-free generator: emit the opt-in units and stop (it refuses a package-owned binary).
	// It runs BEFORE the progress stream is chosen because it shares none of the
	// narration below — it prints unit files, which are an artifact, not commentary.
	if o.installTimer {
		return generateUpgradeTimer(cmd, o)
	}

	// Everything from the OTA key line to the artifact digest is PROGRESS: printed
	// as the run advances, ahead of steps (a download, an exec-probe, a swap) that
	// can still refuse, and over a window that is minutes long on a real release.
	// Under -o json it moves to stderr so stdout is one document; without -o json
	// this is cmd.OutOrStdout() and not a byte moves. See progressstream.go.
	out := progressStream(cmd)
	warnings := []string{}

	// No total deadline: each request is bounded by --timeout of silence (newUpgradeClient), so a
	// release that keeps arriving on a slow link installs.
	ctx := cmd.Context()

	// Resolve the data dir ONCE, the same way serve does (defaultDataDir reads
	// OLIVARES_DATA_DIR), so the install-id, license lookup and the CRL
	// observation store all land where the engine reads them. An unresolved ""
	// would silently make the CRL store a no-op on the default and timer paths (H1).
	if strings.TrimSpace(o.dataDir) == "" {
		resolved, derr := defaultDataDir()
		if derr != nil {
			return derr
		}
		o.dataDir = resolved
	}
	// Root runs the upgrade (and its timer's unit runs as root): the install-id, the
	// CRL observation and its lock, the audit log and what its boots write are given
	// to the account that owns the data directory, whose engine reads them.
	handover, err := dataowner.Begin(o.dataDir, cmd.CommandPath()+" …")
	if err != nil {
		return err
	}
	defer func() { err = handover.Finish(func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) }, err) }()
	preferConnectedToken(o)

	// 1) Offline verification key (explicit --pubkey else channel-bound embedded key). Fail-closed.
	pub, keySrc, err := resolveReleaseKeyForChannel(o.pubkey, o.channel)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "OTA key: %s (fingerprint %s)\n", keySrc, release.Fingerprint(pub))

	// 2) Resolve the target so we can (a) report/anti-rollback against what is
	//    ACTUALLY installed there and (b) swap it later.
	//    Trim ONCE, here, and hand the same value to both readers. They used to disagree
	//    on a whitespace-only --target: resolveTargetBinary tested the raw string (so
	//    "  " was an explicit path) while targetIsSelf trimmed it (so the same "  " was
	//    the running executable). That gap re-opened the exact substitution this session
	//    removed — main.version reported as the version of a file nobody read.
	//    A flag that was TYPED but is blank is an error, not an absence: silently
	//    re-reading `--target "  "` as "no target given" would answer about this
	//    executable a question the operator asked about somewhere else.
	if o.target != "" && strings.TrimSpace(o.target) == "" {
		return fmt.Errorf("--target was given but is blank; omit it to upgrade the running executable, or pass a path")
	}
	o.target = strings.TrimSpace(o.target)
	targetIsSelf := o.target == ""
	target, err := resolveTargetBinary(o.target)
	if err != nil {
		return err
	}
	// In a container the image is immutable and the data volume is not. With no --target the
	// upgrade installs into the volume, where the next start of the image binary finds it
	// (appliedbinary.go), and its ordering guards are decided about the newer of the two files.
	image, applied := target, ""
	var held *os.File // the applied binary as it was proved: what the probes run
	if targetIsSelf && upgradesTheVolume(o.dataDir) {
		applied = appliedBinaryPath(o.dataDir)
		if strings.TrimSpace(o.pubkey) != "" {
			target, held = appliedProbeTarget(o.dataDir, pub, image)
		} else {
			target, held = appliedProbeTargetWithKeys(o.dataDir, release.EmbeddedKey(), release.EmbeddedNightlyKey(), image)
		}
		if held != nil {
			defer func() { _ = held.Close() }()
		}
		targetIsSelf = target == image
	}
	// THE PACKAGE MANAGER OWNS THIS FILE. On a package install (deb,
	// rpm, apk, AUR) run as root the binary is writable, so the swap below would succeed and
	// leave the package database describing a file it no longer has (`rpm -V`
	// fails; the next package upgrade silently overwrites the swapped binary).
	// Refuse BEFORE any download, with the route that keeps the database true.
	// Ownership is the package manager's answer (packageowner.go), never the path: the
	// archive install puts the binary at /usr/bin/olivares too, and nobody owns it there.
	// An explicit --target a package owns is refused the same way: the swapped file is the
	// package's, and the next routine package update (unattended-upgrades, dnf upgrade) puts
	// that package's build back over it, so a paid build swapped in would silently become
	// Community again. On a package host the edition switch is a package switch.
	// Two runs stay out: --check swaps nothing and must still show the plan; a container
	// (or a pod whose volume holds a licensed build) swaps the data volume, never the image's file.
	if !upgradesTheVolume(o.dataDir) && !o.check {
		if err := refuseReplacingPackageFile(target, o, targetIsSelf); err != nil {
			return err
		}
	}
	current := currentInstalledVersion(ctx, target, held, o.currentVersion, targetIsSelf)
	// Fingerprint the bytes the guards are about to be decided against, HERE and not at
	// lock time, so the window the fingerprint covers is exactly the window the verdict
	// covers. Re-checked immediately before the swap (C03-23).
	before := fingerprintTarget(target)
	// The edition is read after the fingerprint: it is part of the verdict, so a target
	// replaced while it is asked is refused by the same re-check.
	if deliversLicensedBuild(o) && current.Known {
		current.Edition = installedEdition(ctx, target, held, targetIsSelf)
	}
	// The public channel carries Community only and is signed by the same key as the licensed
	// one, so a Community build must not swap it over a Business target. This asks the
	// target before any source is built or any byte is fetched.
	if err := refuseBusinessTargetOnPublicRoute(ctx, o, target, held, targetIsSelf); err != nil {
		return err
	}
	// Every registered folder the folder rule refuses is named here, before the update source
	// is contacted and before anything changes (upgrade_folder_precheck.go).
	upgradeFolderPrecheck(ctx, out, o.dataDir, &warnings)

	// 3) Build the update source (air-gap bundle | licensed worker | public channel). The
	//    gated source receives the verification key because a bounded fresh resolution after a
	//    same-version conflict re-verifies the re-resolved manifest against the SAME anchor.
	// 3a) Connected route: refresh by proof of possession FIRST. It needs no live local license —
	//     the service re-authorizes the purchase — and it installs the returned credential only
	//     after it verifies and confers a current right, so the unchanged license gate below
	//     then passes on that credential. The bearer stays in memory for this run. A refusal,
	//     timeout or unverifiable answer returns here with the license, token and binary untouched.
	if o.connect {
		token, endpoint, cerr := connectRefreshForUpgrade(ctx, o, out)
		if cerr != nil {
			return cerr
		}
		o.token = token
		if strings.TrimSpace(o.endpoint) == "" {
			o.endpoint = endpoint
		}
	}
	src, cleanup, err := buildUpdateSource(o, pub)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}
	fmt.Fprintf(out, "source: %s\n", src.describe())

	// 4) Fetch + VERIFY the signed manifest before any decision touches it.
	mb, sig, err := src.fetchManifest(ctx)
	if err != nil {
		return err
	}
	m, err := release.VerifyManifest(mb, sig, pub)
	if err != nil {
		return fmt.Errorf("REFUSING to upgrade: %w", err)
	}
	if err := requireBundleLicense(o, m); err != nil {
		return err
	}
	want := strings.TrimSpace(o.channel)
	if want == "" {
		want = release.ChannelStable
	}
	installID := resolveInstallID(o.dataDir)
	// ONE base document for every terminal desenlace below. Identity fields are
	// fixed for the run; bindVerifiedRelease fills the plan from the verified
	// manifest so a same-version retry cannot keep a stale plan or omit a field.
	res := upgradeResult{
		ManifestVerified:  true,
		OTAKey:            keySrc,
		OTAKeyFingerprint: release.Fingerprint(pub),
		Source:            src.describe(),
		Current:           current.Version.Raw,
		CurrentDeclared:   current.Declared,
		Target:            target,
		Advisories:        []string{},
	}
	plan, err := bindVerifiedRelease(out, o, src, m, want, current, installID, &warnings, &res)
	if err != nil {
		return err
	}

	// 6) Decide. The ordering guards come first, and they cannot run at all without a
	// current version: anti-rollback and min_version are both claims ABOUT the
	// installed version, so an unknown one is refused here rather than compared. This
	// is the fail-closed. Before it, a failed probe silently became main.version
	// ("dev" -> the zero version), which made every older signed release look like a
	// forward step: a downgrade to a vulnerable release installed with exit 0 and an
	// EMPTY audit log, because IsRollback() was false and --force-rollback was never
	// required. One refusal serves both ways of not knowing (see installedVersion).
	proceed, err := concludeVerifiedPlan(cmd, o, m, plan, current, target, &res)
	if err != nil || !proceed {
		return err
	}

	// 7) Prepare the swap. From here to the swap there is exactly ONE agent per target:
	// the lock is taken BEFORE the download precisely because the download is the long
	// part, and it is taken AFTER --check returns so a read-only plan never blocks an
	// install (C03-23). --install-timer returned at the top and never reaches here.
	seedSlot := applied != "" && target != applied
	if applied != "" {
		if err := ensureAppliedDir(filepath.Dir(applied)); err != nil {
			return err
		}
		target, res.Target = applied, applied
	}
	if err := checkWritable(target); err != nil {
		return err
	}
	unlock, previous, err := lockUpgradeTargetNoting(target)
	if err != nil {
		return err
	}
	defer unlock()
	// A run that died (killed for memory, a power loss) released the lock with its process; say so
	// once, and remove the download and candidate it left beside the target.
	if left := removeStageLeftovers(target); previous != "" || left > 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), staleUpgradeNote(target, previous, left))
	}
	if !o.assumeYes {
		verb := "Upgrade"
		if plan.IsRollback() {
			verb = "DOWNGRADE"
		}
		from, to := current.Version.Raw, m.Version
		if plan.EditionMove() {
			fromEdition, toEdition := planEditionNames(o, plan)
			from, to = from+" "+fromEdition, to+" "+toEdition
		}
		if !confirm(cmd, fmt.Sprintf("%s %s (%s -> %s)?", verb, target, from, to)) {
			return fmt.Errorf("aborted by operator")
		}
	}

	// 8) Download, bind to the signed digest, extract, swap. The artifact goes to a file beside the
	// target, hashed as it arrives, and the binary is unpacked from that file entry by entry into
	// the candidate: memory stays bounded whatever the size of the release (the 495 MiB Business
	// binary, held whole three times over, was killed on a 3 GiB host).
	stage := newUpgradeStage(target)
	defer stage.discard()
	fetch := func(w io.Writer) error { return src.fetchArtifact(ctx, m, plan.Artifact, w) }
	fmt.Fprintf(out, "downloading %s %s/%s ...\n", m.Version, o.goos, o.goarch)
	err = stage.download(fetch)
	if errors.Is(err, errFreshVerifiedManifest) {
		fresh, ok := takeRefreshedVerifiedManifest(src)
		if !ok {
			return fmt.Errorf("release-v1 retry produced a freshly verified manifest, but the source did not store it")
		}
		fmt.Fprintf(out, "the release-v1 tuple was re-resolved at the same version; re-evaluating the freshly signed policy before install\n")
		m = fresh
		plan, err = bindVerifiedRelease(out, o, src, m, want, current, installID, &warnings, &res)
		if err != nil {
			return err
		}
		proceed, err = concludeVerifiedPlan(cmd, o, m, plan, current, target, &res)
		if err != nil || !proceed {
			return err
		}
		fmt.Fprintf(out, "downloading %s %s/%s ...\n", m.Version, o.goos, o.goarch)
		err = stage.download(fetch)
	}
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	if err := release.VerifySHA256Hex(stage.artifactSHA, plan.Artifact.SHA256); err != nil {
		return fmt.Errorf("REFUSING to upgrade: %w", err)
	}
	fmt.Fprintf(out, "artifact: %s verified (sha256 %s…)\n", plan.Artifact.Filename, stage.artifactSHA[:12])

	binSHA, err := stage.extract(binaryName, plan.Artifact.SHA256)
	if err != nil {
		return fmt.Errorf("extract binary: %w", err)
	}
	// RE-READ THE TARGET IMMEDIATELY BEFORE THE SWAP (C03-23).
	//
	// Every ordering guard above — up-to-date, min_version, anti-rollback — was decided
	// against `current`, read at step 2, before a manifest fetch and an artifact download
	// that can take minutes. The lock stops another olivares upgrade from moving the binary
	// inside that window, but it cannot stop a package manager, an image rollout or an
	// operator with `cp`, and none of those take our lock. If the target changed, the
	// verdict "this is a forward step" was computed about a file that is no longer there.
	if seedSlot {
		// A copy of the image the guards were decided about, taken only now that the download
		// is in hand, so a download that fails leaves no stray copy in the volume. A failure from
		// here on (the candidate's self-check, a move of the target) leaves the copy: a start
		// ignores it and the next upgrade overwrites it.
		if err := seedAppliedSlot(image, applied); err != nil {
			return err
		}
	}
	if err := refuseIfTargetMoved(target, before); err != nil {
		return err
	}
	backup, newVer, err := atomicSwapStaged(target, stage.takeBinary(), binSHA, o.dataDir)
	if err != nil {
		return err
	}
	var evidenceErr error
	if applied != "" {
		if evidenceErr = recordAppliedArtifactAs(o.dataDir, mb, sig, stage, binSHA, appliedEditionOf(o)); evidenceErr == nil {
			// What the next start reads must verify now: "kept" below promises it.
			_, _, evidenceErr = verifyAppliedRelease(o.dataDir, pub)
		}
		if evidenceErr == nil {
			// The proof just made, kept for the commands that follow; only their speed depends on it.
			// The binary is proved as the file it is: the slot may have been swapped since the upgrade.
			if id, ok := slotProof(applied, binSHA); ok {
				_ = rememberApplied(o.dataDir, mb, binSHA, id)
			}
		}
		// A backup in the volume is no rollback: the next start rebuilds the slot from the evidence,
		// and on a first apply it would only be a second copy of the image.
		pruneAppliedBackups(applied)
		backup = ""
	}
	// Record a forced downgrade in the audit log ONLY after the swap actually
	// happened — an audit line for a rollback that was aborted or failed would be a lie.
	// `from` is marked when it was DECLARED rather than measured: this record exists to
	// prove a downgrade was deliberate, and a record that cannot tell an operator's claim
	// from a reading of the box is not evidence of anything.
	if plan.IsRollback() && o.forceRollback {
		from := current.Version.Raw
		if current.Declared {
			from += "(declared)"
		}
		if err := auditRollback(o, from, m.Version, target); err != nil {
			// Appended, not printed twice: the stderr line below is untouched on both
			// panes, and the document carries the same sentence so a machine consumer
			// of `warnings` learns that this downgrade left no audit record. See the
			// note on upgradeResult.Warnings for why it cannot be collected earlier.
			res.Warnings = append(res.Warnings, fmt.Sprintf("rollback done but audit record failed: %v", err))
			fmt.Fprintf(cmd.ErrOrStderr(), "WARNING: rollback done but audit record failed: %v\n", err)
		} else {
			fmt.Fprintf(cmd.ErrOrStderr(), "AUDIT: forced rollback %s -> %s recorded.\n", from, m.Version)
		}
	}
	if evidenceErr != nil {
		return fmt.Errorf("%s is installed but its release evidence could not be stored, so the next start runs the release applied before it, or the image if there was none: %w", target, evidenceErr)
	}
	res.Action = upgradeActionInstalled
	res.Installed = newVer
	res.Backup = backup
	return renderOut(cmd, func(w io.Writer) error {
		fmt.Fprintf(w, "\ninstalled: %s is now %s\n", target, newVer)
		if applied != "" {
			// The process may itself be the applied binary, which cannot tell the image's version.
			imageVer := version
			if insideDir(image, filepath.Dir(applied)) {
				imageVer = ""
			}
			fmt.Fprintf(w, "rollback: remove %s to return to the image's binary\n", filepath.Dir(applied))
			fmt.Fprint(w, appliedNote(pub, release.EmbeddedKeyForChannel(m.Channel), imageVer, m.Version, target, keySrc))
		} else {
			// The swap backs up the binary only. The restart migrates the store, which the previous
			// binary then refuses, so "restore it" alone leaves an engine that does not start.
			fmt.Fprintf(w, "rollback: the previous binary is backed up at %s; it does not open a store this release\n"+
				"      has migrated, so take a DR bundle (olivares dr backup) before the restart and restore it\n"+
				"      with that binary to revert (see docs/UPGRADE-AND-ROLLBACK.md, section 5).\n", backup)
		}
		// These two lines are a pinned contract, not a presentation choice: VER-06
		// lot L4 compares this pane whole because two mutants deleted the pair and
		// walked through a `Contains` witness. The conversion onto the renderer
		// (327260316a) refolded the sentence into three lines and dropped the dash,
		// which is a word change the renderer's own design allows for six error
		// constructors and for nothing else. The seam stays; the bytes go back.
		r := renderTo(w)
		r.Next("restart the service to run the new binary — for zero downtime use a drain +")
		r.Line("      handover (single node) or a rolling restart (HA); see docs/UPGRADE-AND-ROLLBACK.md.")
		if o.enterprise {
			_, werr := fmt.Fprintln(w, "      then `olivares enterprise enable <preset>` to activate the add-ons.")
			return werr
		}
		return nil
	}, res)
}

// buildUpdateSource selects the transport and (for --bundle) returns a cleanup for
// any temp extraction. --enterprise enforces the license gate up front, here, before a
// single byte is read. The public community channel is ungated, and --bundle is gated in
// runUpgrade by requireBundleLicense, after the manifest verifies: only the signed manifest
// says which edition a bundle carries.
func buildUpdateSource(o *upgradeOptions, pub ed25519.PublicKey) (updateSource, func(), error) {
	if o.bundle != "" {
		dir, cleanup, err := openBundle(o.bundle)
		if err != nil {
			return nil, nil, err
		}
		return bundleSource{dir: dir}, cleanup, nil
	}
	// cli-transport-exempt: an OTA download, whose trust anchor is the Ed25519
	// manifest signature and the cosign-verified checksums verified AFTER the
	// bytes arrive (docs/RELEASE-VERIFICATION.md) — not TLS. It reaches a public
	// release endpoint, not the operator's control plane, so the client context
	// and its pins do not apply and must not be attached to it.
	client := newUpgradeClient(o.timeout)
	if o.enterprise {
		// The gated download is the self-serve counterpart to a live license — refuse
		// locally with the next step rather than fetch and be rejected by the worker.
		claims, err := requireValidLicense(o.license, o.dataDir)
		if err != nil {
			return nil, nil, err
		}
		// The token may come from the environment so it never has to sit in argv (the systemd
		// timer sets it in an EnvironmentFile). --token still wins when given. Read from the
		// environment, not the flag, is what keeps the bearer out of `/proc/<pid>/cmdline`.
		if strings.TrimSpace(o.token) == "" {
			o.token = strings.TrimSpace(osGetenv("OLIVARES_UPGRADE_TOKEN"))
		}
		if strings.TrimSpace(o.token) == "" && !o.connect && hasV2ChannelCredential(o.dataDir) {
			gated := newUpgradeClient(o.timeout)
			gated.CheckRedirect = refuseGatedRedirect
			src, err := buildV2DownloadSource(o.dataDir, o.channel, o.edition, o.endpoint, claims, gated)
			if err != nil {
				return nil, nil, err
			}
			return src, nil, nil
		}
		if strings.TrimSpace(o.token) == "" {
			return nil, nil, fmt.Errorf("the licensed download needs a token: set OLIVARES_UPGRADE_TOKEN or pass --token (get it at https://licenses.olivares.ai/portal/downloads or in your license email; it travels in the Authorization header, never the command line), " +
				"or connect this installation once with `olivares license connect start` and this command needs nothing else")
		}
		if o.endpoint == "" {
			origin, _, err := defaultLicensingEndpoint()
			if err != nil {
				return nil, nil, err
			}
			o.endpoint = origin
		}
		_ = claims // licensee is informational; the worker re-checks entitlement
		// The gated client never follows a redirect (refuseGatedRedirect); gatedGet enforces the
		// same policy on whatever client it is handed, so this is the stated default, not the
		// only guard.
		//
		// cli-transport-exempt: the GATED release download, the licensed counterpart of the
		// public OTA client above and the same transport class. Its trust anchor is not TLS
		// either: the Ed25519 manifest signature and the cosign-verified checksums, verified
		// AFTER the bytes arrive, plus the download token, which gatedGet places in the
		// Authorization header of the release endpoint and nowhere else. It reaches the
		// license worker's download route, not the operator's control plane, so cliTransport's
		// context, its pins and its control-plane credential do not apply and must not be
		// attached: a control-plane bearer traveling to a download host would be exactly the
		// credential leak this separation exists to prevent, and the download token must not
		// travel to the control plane for the same reason. What this client keeps is stricter
		// than the public one, not looser — no redirect at all (refuseGatedRedirect), so no
		// second authenticated request is ever issued — and the gated tests hold that policy
		// on the exact same code path this client feeds.
		gated := newUpgradeClient(o.timeout)
		gated.CheckRedirect = refuseGatedRedirect
		return &gatedSource{o: o, client: gated, pub: pub}, nil, nil
	}
	base := o.endpoint
	if base == "" {
		base = defaultCommunityEndpoint
	}
	// The LAYOUT is decided from the endpoint's shape, and a github.com endpoint that is
	// neither a repository nor a releases base is REFUSED rather than treated as a static
	// host (release.ResolveChannel). A wrong endpoint must read as a wrong endpoint, not
	// as an unreachable channel.
	src, err := buildCommunitySource(base, o.channel, client)
	if err != nil {
		return nil, nil, err
	}
	return src, nil, nil
}

// refuseReplacingPackageFile refuses the in-place swap of a binary a system package owns, named
// by --target or not, with the package route for the build asked for. A binary whose owner could
// not be asked is refused only when it is this executable: a --target names a path the operator
// knows no package owns (the refusal says to name it so). A binary no package owns is the
// owner's file, wherever it sits: nil.
func refuseReplacingPackageFile(target string, o *upgradeOptions, self bool) error {
	own := packageOwnerOf(target)
	switch {
	case own.Unknown != "" && !own.Owned() && self:
		return exitcode.New(exitcode.Usage, fmt.Errorf(
			"refusing to replace %s in place: the package manager could not be asked whether a package owns it (%s); "+
				"if no package owns it, pass --target %s to replace it — `olivares upgrade --check` still shows the plan", target, own.Unknown, shellQuote(target)))
	case !own.Owned():
		return nil
	}
	owner := fmt.Sprintf("the %s package %s owns it", own.Manager, own.Package)
	if self && own.Package == "olivares" && thisEdition.name != "community" {
		// The licensed build runs from the Community package's file (an earlier --target swap): the next
		// package update would put Community back. The package switch takes this server out of that state.
		return exitcode.New(exitcode.Usage, fmt.Errorf(
			"refusing to replace %s in place: %s, and this licensed build runs from that Community package's file, so the "+
				"next package update would put Olivares AI Community back over it. Run: %s — it installs olivares-business "+
				"through the package manager, which keeps this server licensed across package updates; your data and "+
				"configuration stay. `olivares upgrade --check` still shows the plan", target, owner, packageSwitchCommand))
	}
	if !o.enterprise {
		return exitcode.New(exitcode.Usage, fmt.Errorf(
			"refusing to replace %s in place: %s; "+packageManagerRoute+" — `olivares upgrade --check` still shows the plan", target, owner))
	}
	name, to := "the licensed build", strings.ToLower(strings.TrimSpace(o.edition))
	switch to {
	case license.EditionEngineer:
		name = "Olivares AI Engineer"
	case license.EditionBusiness:
		name = "Olivares AI Business"
	case license.EditionEnterprise:
		name = "Olivares AI Enterprise"
	default: // --enterprise: the licensed build, under the Business step
		to = license.EditionBusiness
	}
	step := withEdition(editionSwitchBase(installPackage), to)
	if step.Command == "" { // no licensed package for this package manager: the step says where the build runs from
		return exitcode.New(exitcode.Usage, fmt.Errorf(
			"refusing to replace %s in place: %s. For %s: %s `olivares upgrade --check` still shows the plan",
			target, owner, name, step.Then))
	}
	return exitcode.New(exitcode.Usage, fmt.Errorf(
		"refusing to replace %s in place: %s. For %s run: %s — %s `olivares upgrade --check` still shows the plan",
		target, owner, name, step.Command, step.Then))
}

// applyEditionFlag reads --edition: the licensed route under the name the console, the portal
// and the docs use. Engineer, Business and Enterprise are one build (the license decides what it
// enables; Enterprise is a negotiated scope), so all three select it; any other value is refused with the one it accepts, never guessed.
func applyEditionFlag(cmd *cobra.Command, o *upgradeOptions) error {
	if !cmd.Flags().Changed("edition") {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(o.edition)) {
	case "engineer", "business", "enterprise":
		o.enterprise = true
		return nil
	}
	return exitcode.New(exitcode.Usage, fmt.Errorf("unknown --edition %q (want engineer or business): Community is the public build, and `olivares upgrade` with no --edition keeps the edition installed", o.edition))
}

// preferConnectedToken makes the licensed route need nothing typed on an installation that is
// already connected: with no --token and no OLIVARES_UPGRADE_TOKEN, the data directory's own
// identity fetches the download token, as the console's update does. A token given either way
// wins, and the unit --install-timer writes is generated before this runs, so it is unchanged.
func preferConnectedToken(o *upgradeOptions) {
	if !o.enterprise || o.connect || o.bundle != "" || strings.TrimSpace(o.token) != "" ||
		strings.TrimSpace(osGetenv("OLIVARES_UPGRADE_TOKEN")) != "" {
		return
	}
	o.connect = isConnected(o.dataDir)
}

// defaultToLicensedChannel makes a Business build upgrade from the licensed channel.
//
// The public channel is signed by the same OTA key and its manifest carries no edition, so a
// Business binary that read it would verify and install the newer Community binary over the
// Business one: the swap succeeds and the install silently loses its edition. A Business
// build therefore reads `upgrade` as `upgrade --enterprise`, and so does the unit
// --install-timer writes, because both pass through here before the route is read.
//
// The test is "not Community", so a build whose edition name is empty or unknown fails
// closed onto the licensed route instead of onto the public one.
//
// --bundle keeps its own gate (requireBundleLicense, after the manifest verifies). An
// explicit --endpoint without --enterprise names a public or static channel, and the licensed
// route would send the download token to it, so it is refused with the way out instead of
// being promoted.
func defaultToLicensedChannel(o *upgradeOptions) error {
	if thisEdition.name == "community" || o.enterprise || o.bundle != "" {
		return nil
	}
	// A blank --endpoint is no endpoint: buildUpdateSource tests the raw string, so it must
	// not see the spaces after the default has promoted the run.
	o.endpoint = strings.TrimSpace(o.endpoint)
	if o.endpoint != "" {
		return exitcode.New(exitcode.Usage, errors.New("this is an Olivares AI Business build and upgrades only from the licensed channel; "+
			"--endpoint alone names a public or static one. Add --enterprise to point the licensed download at that endpoint, "+
			"use --bundle for an offline install, or drop --endpoint"))
	}
	o.enterprise = true
	return nil
}

// installedVersion is what the updater KNOWS about the binary at --target. Known is
// the whole point: anti-rollback and min_version are ordering guards, and an ordering
// guard fed a guess is not a guard.
type installedVersion struct {
	Version release.Version
	Known   bool
	// Reason names WHY it is unknown, in the operator's terms. There are exactly two
	// ways not to know and they share this one type, one resolution and one refusal
	// — an unstamped build asked about itself, and a target whose exec-probe
	// could not run. They are the same missing fact (no position in the ordering) with
	// the same remedy (--current-version), so they must not become two guards that
	// drift apart; only the sentence shown to the operator differs.
	Reason string
	// Declared records that this version was ASSERTED by the operator via
	// --current-version rather than measured, so the audit trail can say which it was.
	// A record that cannot tell a measurement from a claim is not evidence.
	Declared bool
	// Edition is the edition installed at the target, measured the way the version is
	// ("" when the route does not need it; release.EditionUnknown when the target could not say).
	Edition string
}

// currentInstalledVersion resolves the version installed AT TARGET.
//
// THE MEASUREMENT WINS. The target's own exec-probe (or, for the default target, this
// build's stamp — the running executable IS this build) is the fact; --current-version
// is a FALLBACK for when nothing can be measured, never an override of what was. The
// first cut of this had it backwards: the declaration was consulted first, so
// `--current-version 26.0.0` beat a working probe reading 26.8.0 and installed a
// 26.7.0 DOWNGRADE with exit 0 and no audit line — an unaudited bypass of
// anti-rollback, and of min_version too, which not even --force-rollback can override.
// The escape hatch was strictly more powerful than the audited door beside it, and the
// refusal message advertised it. A declaration that CONTRADICTS a successful probe is
// now refused outright: the operator's belief about the box is demonstrably wrong, and
// the useful answer is to say so rather than to pick a side.
//
// It NEVER substitutes this process's main.version for a --target it was asked about —
// that is a different binary, and reporting it as `current:` was both a false statement
// to the operator and a false input to anti-rollback.
func currentInstalledVersion(ctx context.Context, target string, held *os.File, declared string, targetIsSelf bool) installedVersion {
	// Validate the declaration before anything else, so a malformed one is an error even
	// when the probe could have answered — a flag that is silently ignored is a trap.
	var declaredV release.Version
	haveDeclared := false
	if declared != "" {
		d := strings.TrimSpace(declared)
		switch {
		case d == "":
			return installedVersion{Reason: "--current-version was given but is blank"}
		case release.IsUnstamped(d):
			return installedVersion{Reason: fmt.Sprintf("--current-version %q is not a version, it is the absence of one", d)}
		}
		v, err := release.ParseBuildVersion(d)
		if err != nil {
			return installedVersion{Reason: fmt.Sprintf("--current-version %q is not a valid version: %v", d, err)}
		}
		declaredV, haveDeclared = v, true
	}

	// 1) Measure.
	measured, ok := release.Version{}, false
	probeErr := "no target to probe"
	if target != "" {
		line, err := execProbe(ctx, target, held, "")
		switch {
		case err != nil:
			probeErr = fmt.Sprintf("%s could not be run to ask its version: %v", target, err)
		case release.IsUnstamped(versionToken(line)):
			probeErr = fmt.Sprintf("%s reports %q — it is an unstamped build and carries no version", target, versionToken(line))
		default:
			v, perr := release.ParseBuildVersion(versionToken(line))
			if perr != nil {
				probeErr = fmt.Sprintf("%s reported an unparseable version %q: %v", target, versionToken(line), perr)
			} else {
				measured, ok = v, true
			}
		}
	}
	// The default target is THIS running executable, so main.version is authoritative
	// for it — when it is stamped at all.
	if !ok && targetIsSelf {
		if release.IsUnstamped(version) {
			probeErr = "this binary was built from source without a version stamp (main.version=" + version + ")"
		} else if v, err := release.ParseBuildVersion(version); err == nil {
			measured, ok = v, true
		}
	}

	// 2) A measurement settles it — and a contradicting declaration is a refusal, not a
	//    tie the operator gets to win.
	if ok {
		if haveDeclared && release.Compare(measured, declaredV) != 0 {
			return installedVersion{Reason: fmt.Sprintf(
				"--current-version says %s but %s reports %s — refusing to act on a declaration the target contradicts (drop the flag to use what is actually installed)",
				declaredV.Raw, target, measured.Raw)}
		}
		return installedVersion{Version: measured, Known: true}
	}

	// 3) Nothing measurable: the declaration is the only thing left, and it is marked as
	//    a claim so the audit record can say so.
	if haveDeclared {
		return installedVersion{Version: declaredV, Known: true, Declared: true}
	}
	return installedVersion{Reason: probeErr}
}

// licensedEdition is the edition name of a build the licensed route delivers: what
// thisEdition.name reports in a Business build.
const licensedEdition = "enterprise"

// deliversLicensedBuild reports whether this run installs the Business build: the licensed
// route, not an air-gap bundle (whose manifest says its own edition).
func deliversLicensedBuild(o *upgradeOptions) bool { return o.enterprise && o.bundle == "" }

// installedEdition is the edition installed at target: "community", the licensed build's
// name, or release.EditionUnknown when it did not say (a build from before the field, one that
// cannot run, or any other name, which is never copied into the plan or the result document).
// The running executable IS this build, so thisEdition answers for it; any other target is
// asked `version -o json` like its version.
func installedEdition(ctx context.Context, target string, held *os.File, targetIsSelf bool) string {
	ed := thisEdition.name
	if !targetIsSelf {
		ed = probedEdition(ctx, target, held)
	}
	switch ed = strings.TrimSpace(ed); ed {
	case release.EditionCommunity, licensedEdition:
		return ed
	}
	return release.EditionUnknown
}

// refuseBusinessTargetOnPublicRoute stops a Community build from replacing a Business binary
// with a Community release. The public channel's manifest carries no edition, so without this
// the swap verifies, succeeds and the target silently loses its edition (a package upgrade
// later does the same to a swapped-in /usr/bin/olivares). Exit 2, before any download.
//
// Only a target that reports the licensed edition is refused: one that reports nothing (a
// build from before `version -o json` carried the edition) cannot be told from Community and
// upgrades as before. The licensed route (--enterprise, --edition) and --bundle are untouched,
// and so is the running binary, which is Community here. --check is refused too: the plan it
// would print is an upgrade that must not be run.
func refuseBusinessTargetOnPublicRoute(ctx context.Context, o *upgradeOptions, target string, held *os.File, targetIsSelf bool) error {
	if thisEdition.name != "community" || o.enterprise || o.bundle != "" || targetIsSelf {
		return nil
	}
	if strings.TrimSpace(probedEdition(ctx, target, held)) != licensedEdition {
		return nil
	}
	return exitcode.New(exitcode.Usage, fmt.Errorf("%s is an Olivares AI Business build and this is a Community build: the public channel carries "+
		"Community only, so upgrading it from here would replace Olivares AI Business with Community. Nothing was changed. "+
		"To get the licensed build, install a license and run `olivares upgrade --edition business` "+
		"(docs.olivares.ai/how-to/install-a-license), or run `olivares upgrade` with the Olivares AI Business build itself", target))
}

// probedEdition is what target's `version -o json` reports as its edition ("" = nothing usable).
func probedEdition(ctx context.Context, target string, held *os.File) string {
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := probeCommand(pctx, target, held, "version", "-o", "json").Output()
	if err != nil {
		return ""
	}
	var v struct {
		Edition string `json:"edition"`
	}
	if json.Unmarshal(out, &v) != nil {
		return ""
	}
	return v.Edition
}

// versionToken pulls the semver token out of a `version` line
// ("olivares 26.7.0 (commit …)" -> "26.7.0").
func versionToken(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 2 && strings.EqualFold(fields[0], "olivares") {
		return fields[1]
	}
	if len(fields) >= 1 {
		return fields[0]
	}
	return ""
}

// bindVerifiedRelease is the ONE policy/plan authority for a verified channel
// manifest: wrong-channel, freshness, tuple corroboration, CRL observation, and
// PlanUpgrade. The first resolution and a same-version retry both go through it
// so a newly signed field cannot be ignored by keeping the previous plan.
func bindVerifiedRelease(out io.Writer, o *upgradeOptions, src updateSource, m release.Manifest, want string, current installedVersion, installID string, warnings *[]string, res *upgradeResult) (release.UpgradePlan, error) {
	// THE CHANNEL THE SERVER SERVED MUST BE THE CHANNEL WE ASKED FOR.
	//
	// The signature proves the manifest is OURS. It does not prove it is the one we
	// requested: `stable`, `security` and `lts` are all signed by the same key, so a
	// perfectly authentic stable manifest satisfies `--channel security` — and the only
	// thing this command did with m.Channel was PRINT it. An operator asking for the
	// security line would be told "already up to date" by a genuine stable manifest that
	// simply does not carry the fix, and nothing in the output would look wrong.
	//
	// It is not hypothetical mischief: the gate that selects the channel is one query
	// parameter (the license worker's download gate), a mirror is one
	// redirect, and an air-gapped bundle is one file copied into the wrong directory.
	// Three ordinary mistakes and one hostile one all land here.
	//
	// Deny-closed, and it does NOT fall back to stable: "the security manifest is not
	// published yet" and "here is stable instead" are different answers, and collapsing
	// them is how a missing security release reads as a healthy one. The external
	// contrast on the channel plane raised exactly this as H-01.
	if got := strings.TrimSpace(m.Channel); got != want {
		return release.UpgradePlan{}, fmt.Errorf("REFUSING to upgrade: asked for channel %q and the server served a manifest signed for channel %q — the signature is valid, so this is a wrong-channel answer, not a forgery: a stale mirror, a misrouted gate, or the wrong air-gap bundle. Re-run against the %s endpoint, or use --channel %s deliberately",
			want, got, want, got)
	}
	// Freshness (anti-freeze): a still-signed but EXPIRED manifest may be a stale or
	// hostile mirror hiding a newer (security) release. Refuse to act on it — and do
	// this BEFORE recording the license CRL, so a replayed stale manifest can never
	// touch the observation store either.
	if now := time.Now().UTC(); m.Stale(now) {
		return release.UpgradePlan{}, fmt.Errorf("REFUSING to upgrade: the %s manifest expired at %s — it may be stale or a mirror serving an old (freeze) manifest; retry against a fresh endpoint/bundle",
			m.Channel, m.Expires.Format(time.RFC3339))
	}
	// THE RESOLVED TUPLE MUST DESCRIBE THE RELEASE THAT WAS JUST VERIFIED (R5 of the 2026-09-05
	// review). The release-v1 resolution declared a version in a header; the signature proved
	// the manifest is ours and names a version of its own. Those two must be one string, byte
	// for byte, before any decision is taken on either. A transport that ignores this installs
	// what the signature covers while reporting what the header said — measured: a header
	// declaring 26.9.0 over a genuinely signed 26.8.0 installed 26.8.0 with exit 0.
	if c, ok := src.(verifiedCorroborator); ok {
		if err := c.corroborateVerified(m); err != nil {
			return release.UpgradePlan{}, fmt.Errorf("REFUSING to upgrade: %w", err)
		}
	}
	// License CRL observation: the fresh, verified manifest is the pull
	// channel the license CRL rides on. Record it independently of whether THIS
	// upgrade proceeds (up-to-date / out-of-cohort still observe). Resolve the data
	// dir the SAME way the rest of the command and the engine do, so the store lands
	// where the enterprise seat policy reads it (crlViewFromDataDir(cfg.DataDir)).
	// Recording failures warn and never block an upgrade.
	crlNow := time.Now().UTC()
	if rerr := recordCRLObservations(o.dataDir, m, crlNow); rerr != nil {
		*warnings = append(*warnings, fmt.Sprintf("could not record the channel's license CRL: %v", rerr))
		fmt.Fprintf(out, "WARNING: could not record the channel's license CRL: %v\n", rerr)
		res.CRLRecorded = ""
	} else if !m.Revoked.Empty() {
		res.CRLRecorded = crlFilePath(o.dataDir)
		fmt.Fprintf(out, "recorded the channel license CRL in %s\n", res.CRLRecorded)
	} else {
		res.CRLRecorded = ""
	}
	for _, w := range describeCRLForLicense(o.dataDir, m, crlNow) {
		*warnings = append(*warnings, w)
		fmt.Fprintf(out, "WARNING: %s\n", w)
	}

	plan, err := m.PlanUpgrade(current.Version.Raw, o.goos, o.goarch, installID, time.Now().UTC())
	if err != nil {
		return release.UpgradePlan{}, err
	}
	// The licensed route delivers the Business build, whose version equals Community's, so the
	// installed edition is part of "up to date". The ordering guards (rollback, min_version)
	// read versions and are unaffected.
	if deliversLicensedBuild(o) && current.Edition != "" {
		plan.FromEdition, plan.ToEdition = current.Edition, licensedEdition
	}
	printPlan(out, o, m, plan, current)

	res.Status = upgradeStatusToken(plan)
	res.Channel = m.Channel
	res.Available = m.Version
	res.EditionCurrent, res.EditionAvailable = plan.FromEdition, plan.ToEdition
	res.ReleasedAt = m.ReleasedAt.UTC().Format(time.RFC3339)
	res.Security = m.Security
	res.Advisories = []string{}
	res.Advisories = append(res.Advisories, plan.Advisories...)
	res.MinVersion = strings.TrimSpace(m.MinVersion)
	res.Eligible = plan.Eligible
	res.Notes = m.Notes
	res.Warnings = *warnings
	if m.EOLAt != nil {
		res.EOLAt = m.EOLAt.UTC().Format(time.RFC3339)
	} else {
		res.EOLAt = ""
	}
	return plan, nil
}

func takeRefreshedVerifiedManifest(src updateSource) (release.Manifest, bool) {
	taker, ok := src.(refreshedVerifiedManifest)
	if !ok {
		return release.Manifest{}, false
	}
	return taker.takeRefreshedVerifiedManifest()
}

// concludeVerifiedPlan applies the ordering and cohort gates to a plan produced
// by bindVerifiedRelease. Both the first resolution and a same-version retry use
// it, so a retry cannot keep a plan that the current signed policy would refuse.
func concludeVerifiedPlan(cmd *cobra.Command, o *upgradeOptions, m release.Manifest, plan release.UpgradePlan, current installedVersion, target string, res *upgradeResult) (proceed bool, err error) {
	if !current.Known {
		// Worded so it is TRUE on every path that reaches it, --check included: --check
		// installs nothing, so it may not be told that an install was about to happen. It
		// still fails, and should — a check that cannot evaluate the gates has not
		// checked anything, and reporting that is the whole job.
		return false, fmt.Errorf("cannot establish the version installed at %s: %s\n"+
			"REFUSING: anti-rollback and the minimum-version gate are both claims ABOUT the installed version, so neither can be evaluated here. This upgrade is unverifiable, not merely unattempted.\n"+
			"Way out: re-run with --current-version <version> to declare what is installed there (both guards stay armed, and the audit record says the value was declared), or make %s answer `%s version`",
			target, current.Reason, target, target)
	}
	if plan.IsUpToDate() {
		res.Action = upgradeActionUpToDate
		return false, renderOut(cmd, func(w io.Writer) error {
			_, werr := fmt.Fprintf(w, "\nalready on %s (channel %s) — nothing to do.\n", m.Version, m.Channel)
			return werr
		}, *res)
	}
	if err := refuseIfPlanCannotInstall(o, m, plan, current); err != nil {
		return false, err
	}
	if o.ifEligible && !plan.Eligible {
		res.Action = upgradeActionNotInCohor
		return false, renderOut(cmd, func(w io.Writer) error {
			_, werr := fmt.Fprintf(w, "\nnot in the staged-rollout cohort for %s yet — skipping (this is expected during a partial rollout).\n", m.Version)
			return werr
		}, *res)
	}
	if o.check {
		res.Action = upgradeActionChecked
		return false, renderOut(cmd, func(w io.Writer) error {
			guidance := "Re-run without --check to install."
			install := *o
			install.check = false
			if requireBundleInstallEdition(&install) != nil {
				guidance = "Offline bundle installation requires Olivares AI Enterprise."
			}
			_, werr := fmt.Fprintf(w, "\n--check OK: manifest verifies and an upgrade is available. %s\n", guidance)
			return werr
		}, *res)
	}
	return true, nil
}

func refuseIfPlanCannotInstall(o *upgradeOptions, m release.Manifest, plan release.UpgradePlan, current installedVersion) error {
	if !plan.HasArtifact {
		return fmt.Errorf("release %s has no artifact for %s/%s (platforms: %s)", m.Version, o.goos, o.goarch, strings.Join(m.Platforms(), ", "))
	}
	if plan.MinTooOld {
		return fmt.Errorf("cannot jump directly to %s: it requires a minimum current version of %s (you are on %s) — upgrade to an intermediate release first",
			m.Version, m.MinVersion, current.Version.Raw)
	}
	if plan.IsRollback() && !o.forceRollback {
		return fmt.Errorf("REFUSING to downgrade %s -> %s (anti-rollback): re-run with --force-rollback to override (it will be audited)",
			current.Version.Raw, m.Version)
	}
	return nil
}

// planEditionNames is an edition move in the names a person bought: the licensed build is one file
// for every paid edition, so the license says which one it serves here. The result document keeps
// the build's own name.
func planEditionNames(o *upgradeOptions, plan release.UpgradePlan) (from, to string) {
	name := func(build string) string {
		if build != licensedEdition {
			return licensedEditionLabel(build)
		}
		if lic, err := requireValidLicense(o.license, o.dataDir); err == nil {
			if named := lic.NamedEdition(); named != "" && named != license.EditionCommunity {
				return licensedEditionLabel(named)
			}
		}
		return "the licensed build"
	}
	return name(plan.FromEdition), name(plan.ToEdition)
}

// printPlan renders the human-readable upgrade plan (also the body of --check).
func printPlan(out io.Writer, o *upgradeOptions, m release.Manifest, plan release.UpgradePlan, current installedVersion) {
	fmt.Fprintf(out, "channel:   %s\n", m.Channel)
	// An unknown version is printed as unknown, WITH its cause. Printing this build's
	// own main.version here was the visible half of the defect: `current: dev`
	// read as a fact about the target, and it was never asked.
	switch {
	case !plan.CurrentKnown:
		fmt.Fprintf(out, "current:   UNKNOWN — %s\n", current.Reason)
	case current.Declared:
		fmt.Fprintf(out, "current:   %s (declared with --current-version, not measured)\n", plan.Current.Raw)
	default:
		fmt.Fprintf(out, "current:   %s\n", plan.Current.Raw)
	}
	fmt.Fprintf(out, "available: %s (released %s)\n", m.Version, m.ReleasedAt.Format("2006-01-02"))
	if plan.EditionMove() {
		from, to := planEditionNames(o, plan)
		fmt.Fprintf(out, "edition:   %s -> %s\n", from, to)
		// At the same version the edition is the only thing that tells Community from Business,
		// so a target that did not report one is said out loud and is not read as up to date.
		if plan.FromEdition == release.EditionUnknown {
			fmt.Fprintln(out, "           the installed binary did not report its edition, so it is treated as Community")
		}
	}
	switch {
	// An unknown current version yields NO ordering claim. IsUpToDate and IsRollback are
	// both false when CurrentKnown is false, so without this arm every unknown fell into
	// the default and printed "upgrade available" — the exact sentence this session cites
	// as the fail-open's signature, two lines under the word UNKNOWN.
	case !plan.CurrentKnown:
		fmt.Fprintln(out, "status:    UNKNOWN — no upgrade, downgrade or up-to-date claim can be made")
	case plan.IsUpToDate():
		fmt.Fprintln(out, "status:    up to date")
	case plan.IsRollback():
		fmt.Fprintln(out, "status:    DOWNGRADE (blocked unless --force-rollback)")
	default:
		fmt.Fprintln(out, "status:    upgrade available")
	}
	if m.Security {
		adv := "security release"
		if len(plan.Advisories) > 0 {
			adv += " — fixes " + strings.Join(plan.Advisories, ", ")
		}
		fmt.Fprintf(out, "security:  %s\n", adv)
	}
	if m.MinVersion != "" {
		note := cond(plan.MinTooOld, " (YOU ARE TOO OLD — step through an intermediate)", "")
		if !plan.CurrentKnown {
			note = " (NOT CHECKABLE — the installed version is unknown)"
		}
		fmt.Fprintf(out, "min_ver:   %s%s\n", m.MinVersion, note)
	}
	if !plan.Eligible {
		fmt.Fprintln(out, "rollout:   this node is NOT yet in the staged-rollout cohort")
	}
	if m.EOLAt != nil {
		fmt.Fprintf(out, "eol:       channel %s reaches end-of-life %s\n", m.Channel, m.EOLAt.Format("2006-01-02"))
	}
	if strings.TrimSpace(m.Notes) != "" {
		fmt.Fprintf(out, "notes:     %s\n", m.Notes)
	}
}

func cond(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// resolveInstallID returns a stable per-install identity for staged-rollout
// bucketing: a random id persisted in the data dir on first use, else the hostname.
// It is NOT a secret and never leaves the node except as an anonymous rollout bucket.
func resolveInstallID(dataDir string) string {
	dir := dataDir
	if dir == "" {
		resolved, err := defaultDataDir()
		if err != nil {
			// This function already degrades to the hostname when it cannot read a
			// persisted id, and an unresolvable data dir is that same case: an
			// anonymous rollout bucket is never worth guessing a filesystem path for.
			return installIDFallback()
		}
		dir = resolved
	}
	p := filepath.Join(dir, "install-id")
	empty := false
	if b, err := os.ReadFile(p); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id
		}
		empty = true
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err == nil {
		id := hex.EncodeToString(buf)
		// Created once and flushed (secure.CreateSecretFile): an id lost to a power cut would
		// put this install in another rollout bucket. An empty file (one a cut left before this
		// write was durable) gives way to the new id; one another process wrote first is read.
		if !empty || os.Remove(p) == nil {
			if err := secure.CreateSecretFile(p, []byte(id+"\n")); errors.Is(err, fs.ErrExist) {
				if b, rerr := os.ReadFile(p); rerr == nil {
					if won := strings.TrimSpace(string(b)); won != "" {
						return won
					}
				}
			}
		}
		return id
	}
	return installIDFallback()
}

// installIDFallback is the non-filesystem identity: the hostname, else a constant.
// Factored out because resolveInstallID reaches it from two places — no persisted
// id, and no resolvable data directory to persist one in.
func installIDFallback() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "unknown-install"
}

// auditRollback appends a tamper-evident-intent record of a forced downgrade to the
// data dir. A standalone CLI has no engine ledger to sign into, so this is an honest
// append-only local record (who/when/from/to/target) plus the loud stderr AUDIT line
// and the kept .bak — the operator's evidence that a downgrade was deliberate.
func auditRollback(o *upgradeOptions, from, to, target string) error {
	dir := o.dataDir
	if dir == "" {
		resolved, derr := defaultDataDir()
		if derr != nil {
			return derr
		}
		dir = resolved
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	who := "unknown"
	if u, err := user.Current(); err == nil {
		who = u.Username
	}
	rec := fmt.Sprintf("%s\tforce-rollback\tfrom=%s\tto=%s\ttarget=%s\tby=%s\n",
		time.Now().UTC().Format(time.RFC3339), from, to, target, who)
	f, err := os.OpenFile(filepath.Join(dir, upgradeAuditLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.WriteString(rec)
	return err
}

// requireValidLicense resolves the at-rest license and requires it to verify and be
// live (valid or perpetual). It returns a clear next step otherwise. (reused.)
//
// TWO routes call it now — the gated enterprise download and --bundle (C02-20) — so its
// refusals name no flag: they used to end in "re-run `upgrade --enterprise`", which is the
// wrong next step for an operator who typed --bundle. The route each caller is about is
// added by the caller, which is the only place that knows it.
func requireValidLicense(explicitPath, dataDir string) (license.Verified, error) {
	dir := dataDir
	if dir == "" {
		resolved, derr := defaultDataDir()
		if derr != nil {
			return license.Verified{}, derr
		}
		dir = resolved
	}
	src, err := resolveLicense(explicitPath, dir, osGetenv)
	if err != nil {
		return license.Verified{}, err
	}
	if src.Blob == "" {
		return license.Verified{}, fmt.Errorf("no license installed, and the Olivares AI Business download needs a live license. " +
			"With an activation key: sudo olivares activate. With a license file: olivares license install <file>")
	}
	// The same license trust keyring boot, reload and install use (license_trust.go).
	kr, terr := licenseKeyringForDataDir(dir)
	if terr != nil {
		return license.Verified{}, fmt.Errorf("cannot establish this deployment's license trust: %w", withLicenseTrustAction(terr))
	}
	if kr.Len() == 0 {
		return license.Verified{}, fmt.Errorf("this build embeds no license key (license-key=%s) and the data directory configures none; cannot verify the installed license", license.KeyOrigin())
	}
	lic, verr := kr.Verify(src.Blob, time.Now().UTC())
	if verr != nil {
		return license.Verified{}, fmt.Errorf("the installed license does not verify against this deployment's license trust: %w", withLicenseTrustAction(verr))
	}
	// StatusPerpetual is unreachable since the v8 package made every offer term-only,
	// but the arm stays: the constant is still exported for compatibility, and a build
	// that silently changed its answer if it ever came back would be worse than a dead
	// case (core/license, StatusPerpetual).
	switch st := lic.Status(time.Now().UTC()); st {
	case license.StatusExpired:
		return license.Verified{}, fmt.Errorf("the installed license is EXPIRED: renew it, install the reissued license, then re-run the upgrade")
	case license.StatusValid, license.StatusPerpetual:
		return lic, nil
	case license.StatusGrace:
		// A license inside its attested grace window is in a BILLING failure, not a
		// software one, and it says so. The old text was "the installed license is not
		// live (status grace)", which named a state and no action — an operator whose
		// renewal charge bounced could not tell what to do from it. Refusing is still
		// right: fetching a new enterprise binary is not the way out of a lapsed term.
		return license.Verified{}, fmt.Errorf(
			"the installed license is inside its GRACE window (its term ended %s): settle the renewal, install the reissued license, then re-run the upgrade — the engine keeps running meanwhile",
			lic.Term().UTC().Format(time.RFC3339))
	default:
		return license.Verified{}, fmt.Errorf("the installed license is not live (status %s)", st)
	}
}

// resolveReleaseKey returns the verification key: an explicit --pubkey (base64 or
// @file) when given, else the stable OTA key embedded in this build. Absent both fails closed.
func resolveReleaseKey(flag string) (ed25519.PublicKey, string, error) {
	flag = strings.TrimSpace(flag)
	if flag == "" {
		pub := release.EmbeddedKey()
		if pub == nil {
			return nil, "", fmt.Errorf("%w", release.ErrNoKey)
		}
		return pub, "embedded", nil
	}
	raw := flag
	if strings.HasPrefix(flag, "@") {
		b, err := os.ReadFile(flag[1:])
		if err != nil {
			return nil, "", fmt.Errorf("read --pubkey file: %w", err)
		}
		raw = strings.TrimSpace(string(b))
	}
	pub, err := release.DecodePublicKey(raw)
	if err != nil {
		return nil, "", err
	}
	return pub, "--pubkey", nil
}

// resolveReleaseKeyForChannel returns the channel-bound verification key: an explicit
// --pubkey when given, else EmbeddedNightlyKey() for ChannelNightly and EmbeddedKey()
// for stable, security, and lts. Domain separation ensures a nightly key is never used
// to verify stable/security/lts channels, and nightly fails closed when no nightly key
// is embedded.
func resolveReleaseKeyForChannel(flag, channel string) (ed25519.PublicKey, string, error) {
	if strings.TrimSpace(flag) != "" {
		return resolveReleaseKey(flag)
	}
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = release.ChannelStable
	}
	if ch == release.ChannelNightly {
		pub := release.EmbeddedNightlyKey()
		if pub == nil {
			return nil, "", fmt.Errorf("%w (nightly channel requires an embedded nightly OTA key or --pubkey)", release.ErrNoKey)
		}
		return pub, "embedded-nightly", nil
	}
	return resolveReleaseKey("")
}

// Download protocols the engine speaks to the licensed worker.
const (
	// downloadProtocolReleaseV1 is the first-party default: /download/release-v1 resolves ONE
	// consistent {version,set,manifest,signature} tuple and corroborates it on every request, so
	// three fetches cannot mix two releases.
	downloadProtocolReleaseV1 = "release-v1"
	// downloadProtocolLegacy is the existing per-request /download route, kept for a custom or
	// older gateway. It gains NO permission to bypass token version, manifest verification or the
	// artifact SHA — it just does not negotiate consistency.
	downloadProtocolLegacy = "legacy"
)

const (
	releaseV1Path       = "/download/release-v1"
	releaseV1Marker     = "release-v1"
	hdrDownloadProtocol = "Olivares-Download-Protocol"
	hdrDownloadError    = "Olivares-Download-Error"
	hdrReleaseVersion   = "Olivares-Release-Version"
	hdrReleaseSet       = "Olivares-Release-Set"
	hdrManifestSHA256   = "Olivares-Manifest-SHA256"
	hdrSignatureSHA256  = "Olivares-Signature-SHA256"
	// hdrArtifactSHA256 is the signed descriptor's digest the worker echoes on the artifact
	// response when the manifest carries one — a consistency identifier the client compares
	// with the descriptor it verified, never a substitute for VerifyArtifactSHA256.
	hdrArtifactSHA256 = "Olivares-Artifact-SHA256"
)

func validDownloadProtocol(p string) bool {
	return p == "" || p == downloadProtocolReleaseV1 || p == downloadProtocolLegacy
}

// upgradeRedirectRefusal is the owned gated-redirect refusal. from and to are
// display-only scheme://host labels (or fixed fallbacks). Operator text is
// formatted from these fields only; it is never authenticated by matching
// arbitrary transport error strings.
type upgradeRedirectRefusal struct {
	from string
	to   string
}

func (e *upgradeRedirectRefusal) Error() string {
	return "refusing to follow a redirect from " + e.from + " to " + e.to +
		": gated downloads carry a bearer and are answered directly by the license worker, so no redirected request is sent — point --endpoint at the gateway you mean"
}

func newUpgradeRedirectRefusal(fromRaw, toRaw string) *upgradeRedirectRefusal {
	from, to := "the endpoint", "another location"
	if fromRaw != "" {
		from = displayEndpoint(fromRaw)
	}
	if toRaw != "" {
		to = displayEndpoint(toRaw)
	}
	return &upgradeRedirectRefusal{from: from, to: to}
}

// refuseGatedRedirect is the redirect policy of EVERY gated request: none is followed.
//
// The license worker answers its gated routes directly, so a redirect is a misconfigured
// endpoint or something between the client and the worker — and following it would carry the
// bearer to wherever it points. Go's client copies Authorization onto a redirect to the same
// HOST regardless of scheme or port; measured on 2026-09-05: an HTTPS gateway answering 302 to
// an HTTP origin on another port received the dummy bearer and the request "succeeded" (R1 of
// the independent review). CheckRedirect runs BEFORE the redirected request is issued, so this
// refusal means no second authenticated request is ever sent. The anonymous community transport
// (httpGet) keeps the default policy: it carries no credential, and GitHub release assets are
// served through redirects by design.
func refuseGatedRedirect(req *http.Request, via []*http.Request) error {
	fromRaw, toRaw := "", ""
	if len(via) > 0 && via[0].URL != nil {
		fromRaw = via[0].URL.String()
	}
	if req != nil && req.URL != nil {
		toRaw = req.URL.String()
	}
	return newUpgradeRedirectRefusal(fromRaw, toRaw)
}

// staleUpgradeNote is the one sentence a run says when the previous upgrade of target ended
// before it finished: previous names its process ("pid N", or "" when an older release held the
// lock), left counts the files of it this run removed. Its lock needs no clearing: the kernel
// released it with the process.
func staleUpgradeNote(target, previous string, left int) string {
	who := "an earlier upgrade of " + target
	if previous != "" {
		who += " (" + previous + ")"
	}
	files := "it left no file behind"
	switch {
	case left == 1:
		files = "this run removed the file it left beside the binary"
	case left > 1:
		files = fmt.Sprintf("this run removed the %d files it left beside the binary", left)
	}
	return fmt.Sprintf("olivares: %s ended before it finished; its lock ended with it, and %s.", who, files)
}

// gatedGet performs ONE authenticated GET against the licensed worker. The download token
// travels in the Authorization header, NEVER the query string, argv or a redirect: a bearer in
// the query lands in access logs, `/proc/<pid>/cmdline` and referers (C03-17), and a redirect
// is refused before it is followed (refuseGatedRedirect). It returns the body, the response
// headers (the v1 consumer reads its consistency identifiers from them) and the status (so a
// typed 409/503/404 refusal is actionable) rather than only an error.
func gatedGet(
	ctx context.Context,
	client *http.Client,
	endpoint, token, path string,
	q url.Values,
) ([]byte, http.Header, int, error) {
	var buf bytes.Buffer
	hdr, status, err := gatedGetTo(ctx, client, endpoint, token, path, q, func(http.Header) (io.Writer, error) { return &buf, nil })
	if err != nil || status != http.StatusOK {
		return nil, hdr, status, err
	}
	return buf.Bytes(), hdr, status, nil
}

// gatedGetTo is gatedGet streaming a 200 body into the writer accept returns. accept sees the
// response headers first and may refuse the answer before a byte of its body is read; any other
// status is answered with its headers and no body. The body is bounded by maxArtifactBytes: a
// longer one is an error, never a silently shortened copy.
func gatedGetTo(
	ctx context.Context,
	client *http.Client,
	endpoint, token, path string,
	q url.Values,
	accept func(http.Header) (io.Writer, error),
) (http.Header, int, error) {
	base, err := url.Parse(strings.TrimRight(endpoint, "/") + path)
	if err != nil {
		return nil, 0, wrapUpgradeTransport(endpoint, err)
	}
	base.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, 0, wrapUpgradeTransport(endpoint, err)
	}
	req.Header.Set("User-Agent", "olivares-upgrade")
	req.Header.Set("Authorization", "Bearer "+token)
	// The redirect policy is a property of the REQUEST CLASS, not of whichever client a caller
	// happened to build: every gated request goes out through a copy of the caller's client
	// (same transport, stall bound and TLS settings) that refuses to follow any redirect.
	gated := *client
	gated.CheckRedirect = refuseGatedRedirect
	resp, err := gated.Do(req)
	if err != nil {
		return nil, 0, wrapUpgradeTransport(endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return resp.Header, resp.StatusCode, nil
	}
	w, err := accept(resp.Header)
	if err != nil {
		return resp.Header, resp.StatusCode, err
	}
	if err := copyBounded(w, resp.Body, maxArtifactBytes); err != nil {
		return nil, 0, wrapDownloadCopy(endpoint, err)
	}
	return resp.Header, resp.StatusCode, nil
}

// copyBounded copies r to w and refuses a stream longer than limit bytes, after limit bytes, so
// neither memory nor disk is spent beyond it. A write that fails (a full disk) and a stream over
// the limit come back as localCopyError, which is not the network's to answer for; any other
// error is the reader's.
func copyBounded(w io.Writer, r io.Reader, limit int64) error {
	lw := &writeRecorder{w: w}
	n, err := io.Copy(lw, io.LimitReader(r, limit+1))
	if lw.err != nil {
		return localCopyError{fmt.Errorf("write the download: %w", lw.err)}
	}
	if err != nil {
		return err
	}
	if n > limit {
		return localCopyError{fmt.Errorf("the response is larger than the %d bytes a release may hold", limit)}
	}
	return nil
}

// localCopyError is an error of copyBounded that happened on this host, said as it is.
type localCopyError struct{ error }

func (e localCopyError) Unwrap() error { return e.error }

// writeRecorder keeps the error of the writer, so a copy can tell its own failure from the reader's.
type writeRecorder struct {
	w   io.Writer
	err error
}

func (r *writeRecorder) Write(p []byte) (int, error) {
	n, err := r.w.Write(p)
	if err != nil {
		r.err = err
	}
	return n, err
}

// wrapDownloadCopy is wrapUpgradeTransport for the error of copying a response body: a failure on
// this host is said as it is, only the network's is redacted as a transport error.
func wrapDownloadCopy(rawURL string, err error) error {
	var local localCopyError
	if errors.As(err, &local) {
		return local.error
	}
	return wrapUpgradeTransport(rawURL, err)
}

// downloadGated fetches one gated object from the licensed worker's LEGACY /download route (gate contract): kind "" is the binary; "manifest"/"manifest.sig" the signed channel manifest
// and its detached signature. The binary request carries the VERIFIED manifest's version
// so the worker keys the artifact to the version the client just authenticated, never a mutable
// "latest". The token is in Authorization, not the query (recovered from f32329a38d5).
func downloadGated(ctx context.Context, client *http.Client, o *upgradeOptions, kind, version string) ([]byte, error) {
	var buf bytes.Buffer
	if err := downloadGatedTo(ctx, client, o, kind, version, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// downloadGatedTo is downloadGated streaming the object into w.
func downloadGatedTo(ctx context.Context, client *http.Client, o *upgradeOptions, kind, version string, w io.Writer) error {
	q := url.Values{}
	q.Set("os", o.goos)
	q.Set("arch", o.goarch)
	if o.channel != "" {
		q.Set("channel", o.channel)
	}
	if kind != "" {
		q.Set("kind", kind)
	} else {
		if version == "" {
			return fmt.Errorf("signed manifest did not name a release version")
		}
		q.Set("version", version)
	}
	_, status, err := gatedGetTo(ctx, client, o.endpoint, o.token, "/download", q, func(http.Header) (io.Writer, error) { return w, nil })
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return &httpStatusError{status: status, url: displayEndpoint(o.endpoint)}
	}
	return nil
}

// v1Tuple is the {set, digests, version} the release-v1 manifest resolution answers and the
// signature and artifact requests corroborate. It is a consistency assertion the CLIENT records,
// never authority: the Ed25519 manifest signature and the artifact SHA remain the trust anchors.
type v1Tuple struct {
	set             string
	manifestSHA256  string
	signatureSHA256 string
	version         string
}

// releaseV1Refusal is a TYPED refusal from the release-v1 route: the HTTP status and the error
// NAME the worker put in Olivares-Download-Error. A caller branches on `code` — the contract
// (lot 1 addendum §4) — never on the sentence, which is for the operator and may be reworded.
// The operator message displays only the documented code vocabulary; an unknown header
// value becomes a fixed label, not an excerpt.
type releaseV1Refusal struct {
	status int
	code   string // raw worker code; branching uses this, display uses displayV1RefusalCode
	origin string // the license service asked, whose portal gives a new download token
}

func (e *releaseV1Refusal) Error() string {
	msg := fmt.Sprintf("release-v1 endpoint returned %d (%s)", e.status, displayV1RefusalCode(e.code))
	if e.code == v1ErrTokenInvalid {
		msg += ": the download token has ended or is not valid (signing out of the portal ends it); get a new one"
		// Scheme and host only: an endpoint may carry credentials.
		if u, err := url.Parse(e.origin); err == nil && u.Host != "" {
			msg += " at " + u.Scheme + "://" + u.Host + "/portal/downloads"
		}
		msg += " and run the command again with it"
	}
	return msg
}

// The license worker's conflict names (its release-v1 download route).
const (
	v1ErrTokenVersionStale = "release_token_version_stale"
	v1ErrSetChanged        = "entitlement_set_changed"
	v1ErrMetadataChanged   = "release_metadata_changed"
	v1ErrTokenInvalid      = "token_invalid"
	v1RefusalCodeUnknown   = "unknown"
)

// v1RefusalCodes is the documented Olivares-Download-Error vocabulary from the
// worker's ReleaseV1ErrorCode union. Display uses only these tokens.
var v1RefusalCodes = map[string]struct{}{
	"protocol_unknown_parameter":     {},
	"protocol_selector_refused":      {},
	"protocol_duplicate_parameter":   {},
	"protocol_token_presented_twice": {},
	"protocol_invalid_channel":       {},
	"protocol_invalid_kind":          {},
	"protocol_platform_incomplete":   {},
	"protocol_platform_required":     {},
	"protocol_invalid_platform":      {},
	"protocol_unexpected_tuple":      {},
	"protocol_missing_tuple":         {},
	"protocol_invalid_expected_set":  {},
	"protocol_invalid_hash":          {},
	"release_token_version_invalid":  {},
	"token_missing":                  {},
	v1ErrTokenInvalid:                {},
	"ota_token_transport":            {},
	"ota_lineage_refused":            {},
	"license_not_live":               {},
	"no_live_grants":                 {},
	"channel_not_entitled":           {},
	"platform_unsupported":           {},
	"release_unavailable":            {},
	v1ErrTokenVersionStale:           {},
	v1ErrSetChanged:                  {},
	v1ErrMetadataChanged:             {},
	"release_metadata_unavailable":   {},
	"release_metadata_invalid":       {},
}

func displayV1RefusalCode(code string) string {
	if _, ok := v1RefusalCodes[code]; ok {
		return code
	}
	return v1RefusalCodeUnknown
}

// sameVersionConflict reports whether err is a release-v1 refusal naming a SAME-VERSION conflict:
// the publication's metadata or the holder's set moved while the token's version is still the
// current one. Addendum §4 permits exactly ONE fresh resolution for these. A version conflict
// (release_token_version_stale) is never one of them — a newer version needs a new authorization,
// which no retry from an old bearer can obtain.
func sameVersionConflict(err error) bool {
	var r *releaseV1Refusal
	if !errors.As(err, &r) {
		return false
	}
	return r.code == v1ErrSetChanged || r.code == v1ErrMetadataChanged
}

var (
	v1HexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// The set slug alphabet the worker allowlists (`biz`, `biz+reg`, `ent`, …).
	v1SetSlug = regexp.MustCompile(`^[a-z]+(\+[a-z]+)*$`)
)

// parseV1Tuple reads the resolution headers and validates every field's SHAPE before anything is
// recorded: a missing or malformed field is a refusal, never a blank to carry forward as if it
// had been answered (R5 of the 2026-09-05 review). The version must be a parseable release
// version with no surrounding whitespace — the worker binds it byte for byte, and so does the
// comparison against the verified manifest that follows.
func parseV1Tuple(hdr http.Header) (v1Tuple, error) {
	t := v1Tuple{
		set:             hdr.Get(hdrReleaseSet),
		manifestSHA256:  hdr.Get(hdrManifestSHA256),
		signatureSHA256: hdr.Get(hdrSignatureSHA256),
		version:         hdr.Get(hdrReleaseVersion),
	}
	var missing []string
	for _, f := range []struct{ name, value string }{
		{hdrReleaseVersion, t.version}, {hdrReleaseSet, t.set}, {hdrManifestSHA256, t.manifestSHA256}, {hdrSignatureSHA256, t.signatureSHA256},
	} {
		if f.value == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return v1Tuple{}, fmt.Errorf("the resolution answered without %s; an incomplete tuple is not a resolution", strings.Join(missing, ", "))
	}
	if strings.TrimSpace(t.version) != t.version {
		return v1Tuple{}, fmt.Errorf("the resolution declared a version with surrounding whitespace; refusing to normalise a signed claim")
	}
	if _, err := release.ParseVersion(t.version); err != nil {
		return v1Tuple{}, fmt.Errorf("the resolution declared an unparseable version")
	}
	if !v1SetSlug.MatchString(t.set) {
		return v1Tuple{}, fmt.Errorf("the resolution declared a malformed set")
	}
	if !v1HexDigest.MatchString(t.manifestSHA256) || !v1HexDigest.MatchString(t.signatureSHA256) {
		return v1Tuple{}, fmt.Errorf("the resolution declared malformed digests (%s, %s): lowercase 64-hex SHA-256 expected",
			hdrManifestSHA256, hdrSignatureSHA256)
	}
	return t, nil
}

// corroborateV1Headers requires a SUBSEQUENT success response — the signature or the artifact —
// to name exactly the tuple the resolution answered. The worker sets the four headers on every
// release-v1 success; a response that names another version, set or pair is a response about
// another release, and its bytes are not installed. These headers are consistency identifiers,
// not signatures: the Ed25519 check and the artifact SHA remain the trust anchors.
func corroborateV1Headers(hdr http.Header, t v1Tuple, step string) error {
	got, err := parseV1Tuple(hdr)
	if err != nil {
		return fmt.Errorf("release-v1 %s response: %w", step, err)
	}
	if got != t {
		return fmt.Errorf("release-v1 %s response names another tuple than the resolution; refusing to mix two releases", step)
	}
	return nil
}

// downloadReleaseV1 performs one request of the resolved-download protocol. `kind` empty is the
// artifact (needs os/arch and the tuple); "manifest" is the resolution step (no tuple); the
// signature and artifact requests carry the tuple. It refuses to treat a non-marked response as
// a v1 answer — a 404 without the marker is an old gateway, an explicit compatibility diagnostic,
// not an invitation to downgrade silently.
func downloadReleaseV1(
	ctx context.Context,
	client *http.Client,
	o *upgradeOptions,
	kind string,
	t *v1Tuple,
) ([]byte, http.Header, error) {
	var buf bytes.Buffer
	hdr, err := downloadReleaseV1To(ctx, client, o, kind, t, func(http.Header) (io.Writer, error) { return &buf, nil })
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), hdr, nil
}

// downloadReleaseV1To is downloadReleaseV1 streaming the 200 body into the writer accept returns,
// after the release-v1 marker is checked and accept has seen the headers: an unmarked or
// mis-described answer is refused before a byte of its body is read.
func downloadReleaseV1To(
	ctx context.Context,
	client *http.Client,
	o *upgradeOptions,
	kind string,
	t *v1Tuple,
	accept func(http.Header) (io.Writer, error),
) (http.Header, error) {
	q := url.Values{}
	if o.channel != "" {
		q.Set("channel", o.channel)
	}
	if kind != "" {
		q.Set("kind", kind)
	} else {
		q.Set("os", o.goos)
		q.Set("arch", o.goarch)
	}
	if kind == "manifest.sig" || kind == "" {
		if t == nil {
			return nil, fmt.Errorf("release-v1 %q request needs the resolved tuple", kind)
		}
		q.Set("expected_set", t.set)
		q.Set("manifest_sha256", t.manifestSHA256)
		q.Set("signature_sha256", t.signatureSHA256)
	}
	errUnmarked200 := fmt.Errorf("the gateway answered 200 without the %s marker; refusing to treat it as a release-v1 response", hdrDownloadProtocol)
	hdr, status, err := gatedGetTo(ctx, client, o.endpoint, o.token, releaseV1Path, q, func(h http.Header) (io.Writer, error) {
		if h.Get(hdrDownloadProtocol) != releaseV1Marker {
			return nil, errUnmarked200
		}
		return accept(h)
	})
	if err != nil {
		return nil, err
	}
	marker := hdr.Get(hdrDownloadProtocol)
	if status == http.StatusNotFound && marker != releaseV1Marker {
		return nil, fmt.Errorf(
			"this endpoint does not speak the release-v1 download protocol (404 with no %s marker); "+
				"re-run with --download-protocol=legacy for a custom or older gateway", hdrDownloadProtocol)
	}
	if status != http.StatusOK {
		// A MARKED refusal is typed: the worker's error name travels in the header and the
		// caller branches on it (a same-version conflict may be re-resolved once; a version
		// conflict never). An UNMARKED non-200 is not a release-v1 answer at all.
		if marker == releaseV1Marker {
			return nil, &releaseV1Refusal{status: status, code: hdr.Get(hdrDownloadError), origin: o.endpoint}
		}
		return nil, fmt.Errorf("the gateway answered %d without the %s marker; not a release-v1 response",
			status, hdrDownloadProtocol)
	}
	return hdr, nil
}

// resolveTargetBinary resolves the binary path to replace: an explicit --target,
// else the running executable with symlinks resolved.
func resolveTargetBinary(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	return runningBinary()
}

// runningBinary is the file this process runs from, symlinks resolved. A variable so a
// test can stand a stub in for the image binary.
var runningBinary = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot resolve the running executable (pass --target): %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// checkWritable verifies the target file and its directory are writable.
func checkWritable(target string) error {
	dir := filepath.Dir(target)
	probe, err := os.CreateTemp(dir, ".olivares-upgrade-probe-*")
	if err != nil {
		return fmt.Errorf("the install directory %s is not writable (upgrade this deployment via its package/image instead): %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	if fi, err := os.Stat(target); err == nil && fi.Mode()&0o200 == 0 {
		return fmt.Errorf("the binary %s is read-only; make it writable or upgrade via the package/image", target)
	}
	return nil
}

// atomicSwapStaged installs the candidate tmpName, written beside target (the upgrade unpacks it
// there from the artifact, never through memory), atomically, keeping a timestamped backup for
// rollback. It NEVER replaces the binary until the candidate exec-probes OK, and reverts to the
// backup if the post-swap probe fails. The candidate is renamed into place, or removed when the
// swap does not happen. candidateSHA is the digest of the bytes the upgrade unpacked: the candidate
// is opened once, must be those bytes, and both probes run that open file, which must also be what
// the target's path names after the swap, so a file put at either path in between never runs.
// Returns the backup path and the new binary's `version` line, which names the edition of the server
// at dataDir.
func atomicSwapStaged(target, tmpName, candidateSHA, dataDir string) (string, string, error) {
	// The exec-probes are LOCAL operations with their own short timeout; they must
	// NOT inherit the (possibly exhausted) network-download deadline, or a slow
	// download would spuriously fail the post-swap probe and roll back a valid
	// upgrade. Use a fresh background context for the probes.
	probeCtx := context.Background()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()
	candidate, err := openCandidate(tmpName, candidateSHA)
	if err != nil {
		return "", "", fmt.Errorf("the downloaded binary was not swapped in: %w", err)
	}
	defer func() { _ = candidate.Close() }()

	// Exec-probe the CANDIDATE before touching the live binary — the strongest
	// rollback is the one you never needed.
	newVer, err := execProbe(probeCtx, tmpName, candidate, dataDir)
	if err != nil {
		return "", "", fmt.Errorf("the downloaded binary failed its self-check (not swapped): %w", err)
	}

	// THE BACKUP PATH MUST BE UNIQUE, AND SECONDS ARE NOT UNIQUE (C03-23).
	//
	// This was `fmt.Sprintf("%s.bak-%d", target, time.Now().Unix())`. Two installs that
	// reached this line in the same second computed the SAME path, and the second
	// copyFilePreserve overwrote the first's backup — so run A's automatic rollback
	// restored run B's binary and its post-swap probe passed, reporting a successful
	// rollback to a version nobody asked for. The upgrade lock now makes two concurrent
	// olivares upgrades impossible, but a backup name that relies on nothing else running
	// is a guarantee borrowed from another mechanism; O_EXCL makes it the file system's.
	//
	// The timestamp stays in the name because operators read it to find the previous
	// binary, and the tests glob `<target>.bak-*`. os.CreateTemp appends its own random
	// suffix and creates with O_EXCL, so the name is unique even at the same second, and
	// the timestamp keeps its ordering role.
	stamp := fmt.Sprintf("%s.bak-%d-", target, time.Now().Unix())
	backup, err := uniqueBackupPath(stamp)
	if err != nil {
		return "", "", fmt.Errorf("reserve a backup path for the current binary: %w", err)
	}
	if err := copyFilePreserve(target, backup); err != nil {
		return "", "", fmt.Errorf("back up the current binary: %w", err)
	}
	// The new binary's bytes are on the disk before they take the engine's name: a power cut
	// after the swap then leaves the old binary or the new one, never an empty file.
	if err := flushFile(tmpName); err != nil {
		return "", "", fmt.Errorf("write the new binary to the disk: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", "", fmt.Errorf("swap in the new binary: %w", err)
	}
	cleanupTmp = false

	// Post-swap verification: the installed target must be the candidate, and run. If not, roll back.
	err = sameFileAt(candidate, target)
	if err == nil {
		_, err = execProbe(probeCtx, target, candidate, dataDir)
	}
	if err != nil {
		if rbErr := os.Rename(backup, target); rbErr != nil {
			return "", "", fmt.Errorf("the new binary does not run AND rollback failed (restore %s manually): probe=%v rollback=%v", backup, err, rbErr)
		}
		return "", "", fmt.Errorf("the new binary did not run after the swap; rolled back to the previous binary: %w", err)
	}
	return backup, newVer, nil
}

// flushFile flushes the bytes of the file at path to the disk.
func flushFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(secure.SyncFile(f), f.Close())
}

// probeCommand is `<bin> <args>` as every question to a target binary is asked (its version, its
// edition): under the probe name, so the binary answers for itself and does not hand over to an
// applied release in the data volume. held, when not nil, is bin as it was proved, open: it is what
// runs, whatever the path names by then.
func probeCommand(ctx context.Context, bin string, held *os.File, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- bin is the binary `upgrade` was asked to replace (the running executable or the operator's --target); args are the fixed `version` / `version -o json`
	cmd.Args[0] = probeArg0
	if held != nil {
		probeOpenFile(cmd, held)
	}
	return cmd
}

// openCandidate opens the binary the upgrade unpacked at path, makes it executable and proves on
// the open file that it holds the bytes of digest want, with nobody left who can write to it.
func openCandidate(path, want string) (_ *os.File, err error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
		}
	}()
	if fi, serr := f.Stat(); serr != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if err = f.Chmod(0o755); err != nil {
		return nil, err
	}
	// Where the filesystem has leases, nobody writes to it from here on. One is not given while
	// somebody has it open for writing, as a child this process starts does until its exec.
	for try := 0; ; try++ {
		if _, free := leaseSlot(f); free {
			break
		}
		if try == slotProofRetries {
			return nil, fmt.Errorf("%s is still open for writing", path)
		}
		time.Sleep(slotProofRetryWait)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return nil, fmt.Errorf("%s changed after it was unpacked", path)
	}
	return f, nil
}

// sameFileAt says whether path names the open file f itself.
func sameFileAt(f *os.File, path string) error {
	open, err := f.Stat()
	if err != nil {
		return err
	}
	named, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(open, named) {
		return fmt.Errorf("%s is no longer the binary the upgrade put there", path)
	}
	return nil
}

// execProbe runs `<bin> version` (held, when not nil: probeCommand) with a short timeout and returns
// its trimmed first line, requiring a zero exit and recognizable output. dataDir, when given, is the
// server the line speaks of; it goes in the environment, since an older binary's `version` has no
// --data-dir.
func execProbe(ctx context.Context, bin string, held *os.File, dataDir string) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := probeCommand(pctx, bin, held, "version")
	if dataDir != "" {
		cmd.Env = append(os.Environ(), "OLIVARES_DATA_DIR="+dataDir)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v (output: %s)", err, strings.TrimSpace(buf.String()))
	}
	line := strings.TrimSpace(buf.String())
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if !strings.Contains(strings.ToLower(line), "olivares") {
		return "", fmt.Errorf("unexpected version output: %q", line)
	}
	return line, nil
}

// copyFilePreserve copies src to dst preserving mode; dst is written atomically.
func copyFilePreserve(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	// THE STAGING FILE MUST BE UNIQUE TOO (C03-23).
	//
	// This staged at the FIXED path `dst + ".tmp"` with O_TRUNC. Two callers copying to
	// the same dst interleaved their writes into one file and then each published it with
	// os.Rename, so the "atomic" copy could publish a torn mixture of two binaries. A
	// backup that exists and is corrupt is worse than one that is missing: the rollback
	// path finds a file, restores it, and only the exec-probe stands between that and a
	// dead install. CreateTemp is O_EXCL with a random suffix, so each caller stages its
	// own file and the rename remains the atomic publish.
	out, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	// CreateTemp makes 0o600; the copy must preserve the source's mode, which for a
	// binary being backed up is what makes the restored file runnable.
	if err := out.Chmod(fi.Mode().Perm()); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = secure.SyncFile(out) // a rename must not publish a copy the disk does not hold
	}
	if err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// confirm prompts on stderr and reads a yes/no from stdin.
func confirm(cmd *cobra.Command, prompt string) bool {
	fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N]: ", prompt)
	r := bufio.NewReader(cmd.InOrStdin())
	line, _ := r.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// appliedEditionOf is the licensed edition an upgrade into the data volume installs, as the applied
// release records it ("" for the public Community build).
func appliedEditionOf(o *upgradeOptions) string {
	if !deliversLicensedBuild(o) {
		return ""
	}
	if ed := strings.ToLower(strings.TrimSpace(o.edition)); isLicensedEdition(ed) {
		return ed
	}
	return license.EditionBusiness
}

// upgradesTheVolume reports an upgrade that installs into the data volume rather than over the
// running file: always in a Docker or Podman container, and in a Kubernetes pod only once its
// volume holds an applied release (a licensed build the pod already runs from there). A pod
// without one is rolled by its manifest, and the upgrade keeps replacing the file it runs from.
func upgradesTheVolume(dataDir string) bool {
	if inContainer() {
		return true
	}
	if !inPod() {
		return false
	}
	_, err := os.Lstat(appliedBinaryPath(dataDir))
	return err == nil
}
