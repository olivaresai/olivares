// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// notAKeySentence answers a key that cannot be an activation key, before anything is sent.
const notAKeySentence = "That is not an activation key: a key is 8 to 256 printable characters without spaces, as in your license email."

// osHostname, activateInstallKind, activateGeteuid, runActivateEditionSwitch and runsFromCommunityPackage are
// injectable for unit tests.
var (
	osHostname               = os.Hostname
	activateInstallKind      = installKind
	activateGeteuid          = os.Geteuid
	runActivateEditionSwitch = runLiveEditionSwitch
	runsFromCommunityPackage = licensedBuildOnCommunityPackage
)

// licensedBuildOnCommunityPackage reports a licensed build running from the file the Community package owns: an
// earlier `olivares upgrade --target` swapped it in, and the next package update would put Community back over it.
// The package database, not the running build, says which package this server is on.
func licensedBuildOnCommunityPackage() bool {
	return thisEdition.name != "community" && runningBinaryOwnership().Package == "olivares"
}

// activateSwitchesPackage says that `olivares activate` installs the licensed package on this host: a package or WSL 2
// install that runs Community, or a licensed build swapped over the Community package's file.
func activateSwitchesPackage(kind string) bool {
	return (kind == installPackage || kind == installWSL) && (thisEdition.name == "community" || runsFromCommunityPackage())
}

// licensePortalURL is the license portal of the license service at base, the origin this
// command used (OLIVARES_LICENSE_SERVICE, else the production service): a key that service does
// not know is looked up in its own portal, never in another service's.
func licensePortalURL(base string) string {
	return strings.TrimRight(base, "/") + "/portal/licenses"
}

// activationLimitHolder formats the already-sanitized active server metadata from an
// activation_limit ServiceError, falling back to "another server" when absent.
func activationLimitHolder(err error) string {
	var se *activation.ServiceError
	if !errors.As(err, &se) || se.ActiveServer == nil {
		return "another server"
	}
	who := se.ActiveServer.Name
	if who == "" {
		who = "another server"
	}
	var meta []string
	if se.ActiveServer.BoundAt != "" {
		meta = append(meta, "bound "+se.ActiveServer.BoundAt)
	}
	if se.ActiveServer.LastSeen != "" {
		meta = append(meta, "last seen "+se.ActiveServer.LastSeen)
	}
	if len(meta) == 0 {
		return who
	}
	return who + " (" + strings.Join(meta, ", ") + ")"
}

// editionTitle returns the human-readable product edition name.
func editionTitle(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case license.EditionEngineer:
		return "Olivares AI Engineer"
	case license.EditionBusiness:
		return "Olivares AI Business"
	case license.EditionEnterprise:
		return "Olivares AI Enterprise"
	}
	return "Olivares AI Community"
}

// instanceFingerprintFile is the fallback identity for containers or hosts without a machine-id:
// a random 64-hex value stored in the data directory so it survives container recreation.
func instanceFingerprintFile(dataDir string) (string, error) {
	path := filepath.Join(dataDir, activation.InstanceFingerprintFile)
	// The replicas of one deployment present the one identity their Secret holds (OLIVARES_INSTANCE_ID_FILE),
	// except a server already activated under the identity its volume keeps: changing it would end that activation.
	if fp, ok, err := instanceIDFromEnv(); ok && !activatedUnderVolumeIdentity(dataDir, path) {
		return fp, err
	}
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) == 64 {
		return strings.TrimSpace(string(b)), nil
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	fp := activation.FingerprintOf(raw[:])
	if err := writeKeyFile(path, []byte(fp+"\n"), 0o600, true, "instance fingerprint"); err != nil {
		return "", fmt.Errorf("keep this server's identity in %s: %w", path, err)
	}
	return fp, nil
}

// readActivationKeySecret reads the OAI-... activation key without encouraging keys on argv.
// Precedence: --key-file, positional "-" (stdin), positional arg (fallback), or no-echo TTY prompt.
func readActivationKeySecret(cmd *cobra.Command, args []string, keyFile string) (string, error) {
	if strings.TrimSpace(keyFile) != "" {
		raw, err := readMountedSecret(strings.TrimSpace(keyFile), 4<<10)
		if err != nil {
			return "", fmt.Errorf("read --key-file: %w", err)
		}
		k := strings.TrimSpace(string(raw))
		if k == "" {
			return "", sentence(exitcode.Usage, "The file passed to --key-file is empty.")
		}
		return k, nil
	}
	if len(args) == 1 {
		raw := strings.TrimSpace(args[0])
		if raw == "-" {
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return "", err
			}
			k := strings.TrimSpace(line)
			if k == "" {
				return "", sentence(exitcode.Usage, "No activation key was provided on standard input.")
			}
			return k, nil
		}
		if raw != "" {
			return raw, nil
		}
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Activation key: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", err
		}
		k := strings.TrimSpace(string(b))
		if k == "" {
			return "", sentence(exitcode.Usage, "No activation key was entered.")
		}
		return k, nil
	}
	// Non-interactive stdin (e.g. `printf '%s\n' "$KEY" | sudo olivares activate`).
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	k := strings.TrimSpace(line)
	if k == "" {
		return "", sentence(exitcode.Usage, "Provide an activation key via interactive prompt, stdin (`-`), or `--key-file`.")
	}
	return k, nil
}

func resolveActivateCmdDataDir(dataDir, kind string) string {
	if strings.TrimSpace(dataDir) != "" {
		return strings.TrimSpace(dataDir)
	}
	switch kind {
	case installPackage, installAppliance, installWSL:
		return packagedDataDir
	default:
		if d, err := defaultDataDir(); err == nil && d != "" {
			return d
		}
		return packagedDataDir
	}
}

func newActivateCmd() *cobra.Command {
	var (
		transfer bool
		dataDir  string
		keyFile  string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "activate",
		Short:       "Activate a paid edition with one activation key and switch this server in place",
		Long: "activate binds this server to your Olivares AI activation key, writes the verified signed\n" +
			"license and compact channel credential into the data directory (never keeping the raw key\n" +
			"on disk), and switches this installation to the licensed build in one step. Prompts without\n" +
			"echo so the activation key never appears in shell history or process lists.\n\n" +
			"When this server is already activated and the switch did not finish (the package manager,\n" +
			"the network or the channel stopped it), run it again with no key: it finishes the switch\n" +
			"from the stored activation.\n\n" +
			"In a container (Docker Compose, docker run, Podman), run it in the container; the server there\n" +
			"restarts on the licensed build of the same version, kept in the data volume:\n" +
			"  docker exec -it olivares olivares activate\n" +
			"(The documented docker run and Compose files name the container olivares; `docker ps` shows yours.)",
		Example: "  sudo olivares activate\n" +
			"  sudo olivares activate --transfer\n" +
			"  docker exec -it olivares olivares activate",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runActivateCmd(cmd, args, transfer, dataDir, keyFile)
		},
	}
	cmd.Flags().BoolVar(&transfer, "transfer", false, "move the license here from another server (at most 3 times in 30 days)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory of the service (default /var/lib/olivares on package installs)")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "read the activation key from a file instead of prompting")
	return cmd
}

func newDeactivateCmd() *cobra.Command {
	var (
		dataDir string
		keyFile string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "deactivate",
		Short:       "Free this server's activation slot so the key can be used on another server",
		Long: "deactivate releases this server's activation slot on the license service without counting\n" +
			"against the 30-day transfer limit, removes the local license and channel credential, and\n" +
			"returns this server to Olivares AI Community features while keeping all stored data readable.",
		Example: "  sudo olivares deactivate\n" +
			"  docker exec -it olivares olivares deactivate",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeactivateCmd(cmd, args, dataDir, keyFile)
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory of the service (default /var/lib/olivares on package installs)")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "read the activation key from a file instead of prompting")
	return cmd
}

func runActivateCmd(cmd *cobra.Command, args []string, transfer bool, flagDataDir, keyFile string) (retErr error) {
	// Ctrl-C, SIGTERM, or SIGHUP (a dropped SSH session) ends the wait for a license that starts
	// after this clock, never the storing of what the license service answered: once its answer is
	// read, the refresh token it rotated to is on disk and the lock is released cleanly before this
	// command can end.
	ctx, stopSignals := signal.NotifyContext(cmd.Context(), terminationSignals()...)
	defer stopSignals()
	kind := activateInstallKind()
	dir := resolveActivateCmdDataDir(flagDataDir, kind)
	rootManaged := kind == installPackage || kind == installAppliance || kind == installWSL

	if rootManaged && activateGeteuid() != 0 {
		return sentence(exitcode.Usage, "activate switches system packages on this host: run it with sudo (`sudo olivares activate`).")
	}

	// No key given, and this server already holds its activation while it still runs Community: the switch did not
	// finish (the package manager, the network or the channel stopped it). Finish it from the stored activation; a key
	// piped on standard input still activates afresh.
	if strings.TrimSpace(keyFile) == "" && len(args) == 0 && !transfer {
		if stored, edition, ok := storedActivationFor(dir, activateSwitchesPackage(kind) || thisEdition.name == "community"); ok {
			piped, err := readPipedActivationKey(cmd)
			if err != nil {
				return err
			}
			if piped == "" {
				fmt.Fprintf(cmd.ErrOrStderr(), "This server is already activated for %s (instance %s): finishing the switch from the stored activation, no key needed.\n", editionTitle(edition), stored.InstanceID)
				return switchToLicensedBuild(cmd, kind, dir, edition, stored)
			}
			args = []string{piped}
		}
	}

	key, err := readActivationKeySecret(cmd, args, keyFile)
	if err != nil {
		return err
	}
	if !activation.KeyShape(key) {
		return sentence(exitcode.Usage, notAKeySentence+" Nothing was sent and nothing was changed.")
	}

	// Fail fast on a noexec data volume before writing a volume fingerprint or contacting the
	// license service, so a noexec container/pod never claims a remote slot or burns --transfer.
	if thisEdition.name == "community" && (kind == installContainer || kind == installKubernetes) {
		if err := probeVolumeExec(dir); err != nil {
			return sentence(exitcode.Server, "the data volume is mounted noexec, so the licensed build cannot run from it: mount it without noexec, or run the licensed image from your own registry (%v). Nothing was changed on this server.", err)
		}
	}

	base, err := activation.BaseURL(osGetenv)
	if err != nil {
		return sentence(exitcode.Usage, "%v", err)
	}
	host, _ := osHostname()

	// What this command writes into the data directory belongs to the engine's account: decided
	// before the service is asked, so that nothing can refuse the storing of its answer.
	handover, err := dataowner.Begin(dir, cmd.CommandPath()+" …")
	if err != nil {
		return err
	}
	defer func() { retErr = handover.Finish(func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) }, retErr) }()

	// From the request until its answer is stored, no other activation, renewal or license change
	// of this data directory runs: the service rotates the refresh token for each activation in the
	// order it receives them, and this server must store them in that order. Computing the
	// fallback instance fingerprint under this same lock keeps two first activations on a host
	// without /etc/machine-id from writing two different fingerprints.
	release, err := activation.Serialize(ctx, dir, func() {
		fmt.Fprintf(cmd.ErrOrStderr(), "Another activation or renewal of this server's license is in progress: waiting for it to finish (at most %s).\n", activation.AboutDuration(activation.RequestWait))
		activateStep(ctx, "queued")
	})
	if err != nil {
		return requestLockSentence(err, "`sudo olivares activate`")
	}
	defer release()
	fp, err := activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(dir) })
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Contacting %s...\n", base)
	client := activation.NewClient(base, version)
	act, err := client.Activate(ctx, activation.ActivateRequest{
		Key:         key,
		Fingerprint: fp,
		Hostname:    host,
		Version:     version,
		Transfer:    transfer,
	})
	if err != nil {
		// The attempt may have reached the service, which may have rotated the token: renew once
		// with the token this server holds, so that the service learns which one it kept.
		// An answer not received whole may have rotated the token away at the service.
		var confirmed activation.RefreshResult
		if activation.Sent(err) {
			lost := errors.Is(err, activation.ErrUnreachable) || errors.Is(err, activation.ErrUnexpectedAnswer)
			confirmed = confirmToken(ctx, dir, base, lost, nil, cliBootLogger(slog.LevelError))
		}
		release()
		// unchanged is what this server kept: nothing changed, unless that renewal was refused, or
		// the service no longer accepts the activation this server holds.
		unchanged := func(s string) string {
			switch confirmed.Outcome {
			case activation.RefreshOutcomeRefused:
				return refusedAfterActivation(confirmed.Reason)
			case activation.RefreshOutcomeNotAccepted:
				return s + " " + notAcceptedSentence(dir, "`sudo olivares activate`")
			}
			return s
		}
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return sentence(exitcode.Usage, "The license service refused the key (invalid_key): that activation key was not recognized or is no longer active. %s Check your license email or %s.", unchanged("Nothing was changed."), licensePortalURL(base))
		case errors.Is(err, activation.ErrActivationLimit):
			return sentence(exitcode.Usage, "The license service refused the activation (activation_limit): this license is already active on %s. Deactivate the other server (`sudo olivares deactivate`), release it in your customer portal at %s, or re-run with `--transfer` (at most 3 transfers per 30 days). %s", activationLimitHolder(err), licensePortalURL(base), unchanged("Nothing was changed."))
		case errors.Is(err, activation.ErrTransferLimit):
			return sentence(exitcode.Usage, "The license service refused the transfer (transfer_limit): 3 transfers per 30 days. Deactivate the previous server or contact support. %s", unchanged("Nothing was changed."))
		case errors.Is(err, activation.ErrBadRequest):
			return sentence(exitcode.Usage, "The license service refused the request as malformed (%v). %s", err, unchanged("Nothing was changed."))
		case errors.Is(err, activation.ErrUnexpectedAnswer):
			return sentence(exitcode.Server, "%s gave an answer this version does not know (%v). %s", base, err, unchanged("Nothing was changed; try again later."))
		case errors.Is(err, activation.ErrUnreachable):
			return sentence(exitcode.Server, "Could not reach %s (%v). %s", base, err, unchanged("Nothing was changed on this server."+lostAnswer(dir, err, confirmed, "`sudo olivares activate`")))
		default:
			return err
		}
	}

	// The answer is read. Its refresh token is stored first (the service rotated to it when it
	// answered), then the license as this server's clock allows: installed, held for its start, or
	// not installed when it has already ended here.
	activateStep(ctx, "answered")
	keys := stage2VerificationKeys(dir)
	// A Community image refuses here, before anything is written, when its volume cannot run the
	// licensed build or the license service does not offer the one of this image's version.
	if thisEdition.name == "community" && (kind == installContainer || kind == installKubernetes) {
		preflightEd := strings.ToLower(strings.TrimSpace(act.Edition))
		if err := containerSwitchPreflight(ctx, dir, preflightEd, act.PackageCredential.Password); err != nil {
			release()
			return sentence(exitcode.Server, "%v. Nothing was changed on this server.", err)
		}
	}
	acc, err := storeActivation(dir, act, keys, kind, time.Now().UTC())
	activateStep(ctx, "stored")
	// Then one renewal with the token this server holds now, stored or not, under the same lock.
	// An answer not stored leaves the token the service may have rotated away.
	confirmed := confirmToken(ctx, dir, base, err != nil, nil, cliBootLogger(slog.LevelError))
	release()
	if err != nil {
		then := ""
		switch confirmed.Outcome {
		case activation.RefreshOutcomeRefused:
			then = " " + refusedAfterActivation(confirmed.Reason)
		case activation.RefreshOutcomeNotAccepted:
			then = " " + notAcceptedSentence(dir, "`sudo olivares activate`")
		}
		return sentence(exitcode.Server, "The license service activated this server, but storing its answer in %s failed (%v). Run `sudo olivares activate` again: the license service keeps this server's activation and answers again.%s", dir, err, then)
	}
	if confirmed.Outcome == activation.RefreshOutcomeRefused {
		return sentence(exitcode.Server, "The license service activated this server (instance %s), and this server stored the activation. %s", act.InstanceID, refusedAfterActivation(confirmed.Reason))
	}
	switch acc.Outcome {
	case activation.AcceptUntrusted:
		if holdsActivation(dir, act.InstanceID) {
			return sentence(exitcode.Server, "The license returned by %s failed signature verification against this build's key. This server keeps the license it has; its activation with the license service is stored and renews it.", base)
		}
		return sentence(exitcode.Server, "The license returned by %s failed signature verification against this build's key. Nothing was changed.", base)
	case activation.AcceptClockAhead:
		reloadEngine(ctx, rootManaged)
		return sentence(exitcode.Degraded, "The license service activated this server (instance %s), and this server stored the activation. %s", act.InstanceID, acc.Detail)
	case activation.AcceptHeld:
		wait := time.Until(acc.ValidFrom)
		st, _, _ := activation.ReadRefreshState(dir)
		if wait > activation.ClockSkew {
			reloadEngine(ctx, rootManaged)
			return sentence(exitcode.Degraded, "The license service activated this server (instance %s), and this server stored the activation. %s %s", act.InstanceID, activation.HeldSentence(st, time.Now().UTC()), heldNextStep(thisEdition.name, kind))
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "This server's clock is about %s behind the license service's: waiting for the license to start. The activation is stored; interrupting the wait changes nothing.\n", activation.AboutDuration(wait))
		activateStep(ctx, "waiting")
		if err := activationSleep(ctx, wait+time.Second); err != nil {
			reloadEngine(context.Background(), rootManaged)
			return sentence(exitcode.Degraded, "Stopped waiting. The license service activated this server (instance %s), and this server stored the activation. %s %s", act.InstanceID, activation.HeldSentence(st, time.Now().UTC()), heldNextStep(thisEdition.name, kind))
		}
		// The wait ended: this clock reached the license's start. The engine installs it as well;
		// whichever comes first installs it at this clock, never at one ahead of it.
		if err := installDueNow(ctx, dir, keys); err != nil {
			return sentence(exitcode.Server, "The license service activated this server and its activation is stored, but installing the license in %s failed (%v). The engine installs it at its next renewal pass; or run `sudo olivares activate` again.", dir, err)
		}
		if cur, ok, _ := activation.ReadRefreshState(dir); ok && stillHeld(cur, acc.ValidFrom) {
			// The clock was stepped back during the wait: the license still starts later here.
			reloadEngine(context.Background(), rootManaged)
			return sentence(exitcode.Degraded, "The license service activated this server (instance %s), and this server stored the activation. %s %s", act.InstanceID, activation.HeldSentence(cur, activateNow().UTC()), heldNextStep(thisEdition.name, kind))
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "This server's clock is about %s behind the license service's: waited for the license to start.\n", activation.AboutDuration(wait))
	}
	activateStep(ctx, "installed")
	now := activateNow().UTC()
	verified, ok := activationLicense(dir, keys, act.InstanceID, now)
	if !ok {
		return sentence(exitcode.Server, "The license service activated this server (instance %s), but the license in %s is not valid at this server's clock (%s). Run `sudo olivares license status` to see why.", act.InstanceID, dir, now.Format(time.RFC3339))
	}
	entitledEd := strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now))))
	if entitledEd == "" || entitledEd == license.EditionCommunity {
		entitledEd = strings.ToLower(strings.TrimSpace(act.Edition))
	}
	willDirectSwitch := activateSwitchesPackage(kind)
	if _, err := activation.VerifyChannelToken(readChannelCredential(dir), keys, now); err != nil && willDirectSwitch {
		return sentence(exitcode.Server, "The license is installed, but the package channel credential the license service returned did not verify (%v), and switching this server's package needs it. Run `sudo olivares activate` again later.", err)
	}
	// Do not ring license.changed before runActivateEditionSwitch on Community package/WSL hosts:
	// olivares-edition-switch.path watches license.changed and would race on /run/olivares-edition-switch.lock.
	if !willDirectSwitch {
		if err := notifyLicenseChanged(dir); err != nil {
			return err
		}
	}

	fmt.Fprintf(cmd.ErrOrStderr(), "License verified for %s (instance %s).\n", editionTitle(entitledEd), act.InstanceID)

	// Already on a paid build, and on its own package where there is one? Reload service and finish cleanly.
	if thisEdition.name != "community" && !willDirectSwitch {
		if _, err := os.Stat("/run/systemd/system"); err == nil && rootManaged {
			reloadEngine(ctx, rootManaged)
		} else if os.Getenv(envActivateAtStart) == "" && (kind == installContainer || kind == installKubernetes) {
			_ = signalServer(dir)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this server.\n", editionTitle(entitledEd))
		return nil
	}

	stored, _, _ := activation.ReadRefreshState(dir)
	return switchToLicensedBuild(cmd, kind, dir, entitledEd, stored)
}

// switchToLicensedBuild is the second half of `olivares activate` on a Community build: the switch to the licensed
// build for the way this server is installed. It runs after a fresh activation, and again on its own when
// `olivares activate` finds the activation stored and the switch not finished.
func switchToLicensedBuild(cmd *cobra.Command, kind, dir, entitledEd string, stored *activation.RefreshState) error {
	ctx := cmd.Context()
	switch kind {
	case installPackage, installWSL:
		fmt.Fprintln(cmd.ErrOrStderr(), "Switching package to olivares-business...")
		res, err := runActivateEditionSwitch(ctx, dir, true)
		if err != nil {
			if res.Status.Phase == activation.SwitchPhaseFailed {
				// The switch's own words, why it stopped and the one next step: the step `license status` and the
				// console print for this state, from the same code.
				if step, ok := keyActivationStepFrom(kind, stored, &res.Status); ok {
					step = *withEdition(step, entitledEd)
					return errors.New(step.Then + "\nNext step: " + step.Command)
				}
			}
			return err
		}
		if res.Skipped {
			return sentence(exitcode.Conflict, "Another edition switch is already running on this server. Wait for it to finish (inspect `sudo systemctl status olivares-edition-switch.service`); if it did not finish the switch, run `sudo olivares activate` again (it needs no key).")
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this server.\n", editionTitle(entitledEd))
		return nil

	case installAppliance:
		fmt.Fprintln(cmd.ErrOrStderr(), "Refreshing appliance repository and starting olivares-edition.service...")
		if err := exec.CommandContext(ctx, "systemctl", "start", "olivares-entitled-repo.service").Run(); err != nil {
			return fmt.Errorf("start olivares-entitled-repo.service: %w", err)
		}
		if err := exec.CommandContext(ctx, "systemctl", "start", "olivares-edition.service").Run(); err != nil {
			return fmt.Errorf("start olivares-edition.service: %w", err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this Olivares AI Server.\n", editionTitle(entitledEd))
		return nil

	case installContainer, installKubernetes:
		return containerActivateSwitch(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), dir, entitledEd)

	case installBinary:
		if err := probeVolumeExec(dir); err != nil {
			return err
		}
		fmt.Fprintln(cmd.ErrOrStderr(), "Downloading verified licensed binary...")
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}
		// #nosec G204 -- executes this binary (os.Executable) with fixed upgrade subcommand and resolved data directory
		upCmd := exec.CommandContext(ctx, exe, "upgrade", "--edition", "business", "--yes", "--data-dir", dir)
		upCmd.Stdout = cmd.OutOrStdout()
		upCmd.Stderr = cmd.ErrOrStderr()
		if err := upCmd.Run(); err != nil {
			return fmt.Errorf("switch to licensed binary: %w", err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is activated and staged. Restart the service or container to run the licensed build.\n", editionTitle(entitledEd))
		return nil

	default:
		fmt.Fprintf(cmd.OutOrStdout(), "License installed for %s. Roll your deployment image to the licensed build to complete the switch.\n", editionTitle(entitledEd))
		return nil
	}
}

// storedActivationToFinish is this server's activation by key, stored by an earlier `olivares activate` or Settings ›
// Edition, while this build is still Community: the license service accepts it (not refused), its channel credential is
// there, and its license verifies and entitles a paid edition now. That is what `olivares activate` finishes with no
// key. Anything else (no activation, a refused or lapsed one) asks for the key as a first activation does.
func storedActivationToFinish(dir string) (*activation.RefreshState, string, bool) {
	return storedActivationFor(dir, thisEdition.name == "community")
}

// storedActivationFor is storedActivationToFinish with the caller's answer to "is a switch still to be made here":
// `olivares activate` also makes it from a licensed build swapped over the Community package's file.
func storedActivationFor(dir string, switchToMake bool) (*activation.RefreshState, string, bool) {
	if !switchToMake {
		return nil, "", false
	}
	st, ok, err := activation.ReadRefreshState(dir)
	if err != nil || !ok || st == nil || st.State == activation.StateRefused {
		return nil, "", false
	}
	if tok, ok, err := activation.ReadChannelCredential(dir); err != nil || !ok || tok == "" {
		return nil, "", false
	}
	blob, err := os.ReadFile(licenseDataDirPath(dir))
	if err != nil {
		return nil, "", false
	}
	now := time.Now().UTC()
	for _, pub := range stage2VerificationKeys(dir) {
		v, err := license.VerifyEnvelope(strings.TrimSpace(string(blob)), pub)
		if err != nil {
			continue
		}
		if ed := v.Edition(v.Status(now)); ed != "" && ed != license.EditionCommunity {
			return st, ed, true
		}
	}
	return nil, "", false
}

// readPipedActivationKey is a key piped on standard input (`printf '%s\n' "$KEY" | sudo olivares activate`), or ""
// when standard input is a terminal or carries nothing.
func readPipedActivationKey(cmd *cobra.Command) (string, error) {
	if in, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(in.Fd())) {
		return "", nil
	}
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func runDeactivateCmd(cmd *cobra.Command, args []string, flagDataDir, keyFile string) (retErr error) {
	ctx, stopSignals := signal.NotifyContext(cmd.Context(), terminationSignals()...)
	defer stopSignals()
	kind := activateInstallKind()
	dir := resolveActivateCmdDataDir(flagDataDir, kind)
	rootManaged := kind == installPackage || kind == installAppliance || kind == installWSL

	if rootManaged && activateGeteuid() != 0 {
		return sentence(exitcode.Usage, "deactivate removes root-owned repository credentials: run it with sudo (`sudo olivares deactivate`).")
	}

	st, ok, err := activation.ReadRefreshState(dir)
	if err != nil {
		return err
	}
	if !ok || st == nil {
		return sentence(exitcode.NotFound, "This server has no active license key activation to release.")
	}

	key, err := readActivationKeySecret(cmd, args, keyFile)
	if err != nil {
		return err
	}
	if !activation.KeyShape(key) {
		return sentence(exitcode.Usage, notAKeySentence+" Nothing was sent; this server keeps its license.")
	}
	base, err := activation.BaseURL(osGetenv)
	if err != nil {
		return sentence(exitcode.Usage, "%v", err)
	}
	// What this command writes into the data directory (the request lock it may create) belongs to
	// the engine's account.
	handover, err := dataowner.Begin(dir, cmd.CommandPath()+" …")
	if err != nil {
		return err
	}
	defer func() { retErr = handover.Finish(func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) }, retErr) }()
	// From the activation read again below until its removal is stored, no activation or renewal
	// of this data directory runs: the instance released is the one this server holds.
	release, err := activation.Serialize(ctx, dir, func() {
		fmt.Fprintf(cmd.ErrOrStderr(), "Another activation or renewal of this server's license is in progress: waiting for it to finish (at most %s).\n", activation.AboutDuration(activation.RequestWait))
	})
	if err != nil {
		return requestLockSentence(err, "`sudo olivares deactivate`")
	}
	defer release()
	if st, ok, err = activation.ReadRefreshState(dir); err != nil {
		return err
	} else if !ok || st == nil {
		return sentence(exitcode.NotFound, "This server has no active license key activation to release.")
	}
	client := activation.NewClient(base, version)
	if err := client.Deactivate(ctx, activation.DeactivateRequest{
		Key:        key,
		InstanceID: st.InstanceID,
	}); err != nil {
		// Only the service's success releases the activation: any other answer changes nothing here.
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return sentence(exitcode.Usage, "The license service refused the key (invalid_key: %v): it is not the activation key this server was activated with, or that key is no longer active. Nothing was changed; this server keeps its license. Check your license email or %s.", err, licensePortalURL(base))
		case errors.Is(err, activation.ErrBadRequest):
			return sentence(exitcode.Usage, "The license service refused the request as malformed (%v). Nothing was changed; this server keeps its license.", err)
		case errors.Is(err, activation.ErrUnexpectedAnswer):
			return sentence(exitcode.Server, "%s gave an answer this version does not know (%v). Nothing was changed; this server keeps its license. Try again later.", base, err)
		case errors.Is(err, activation.ErrUnreachable):
			return sentence(exitcode.Server, "Could not reach %s (%v); nothing was changed. Run again when online, or activate on the new server with `--transfer`.", base, err)
		default:
			return err
		}
	}

	// Remove license.key, channel-credential.tok, and activation-refresh.json, under the activation's
	// lock and only if the activation is still the one the service released.
	if err := activation.Update(dir, func(tx *activation.Tx) error {
		if tx.State != nil && tx.State.InstanceID != st.InstanceID {
			return nil
		}
		if err := tx.RemoveLicense(); err != nil {
			return err
		}
		if err := tx.RemoveChannelCredential(); err != nil {
			return err
		}
		return tx.RemoveState()
	}); err != nil {
		return err
	}
	release()
	if err := notifyLicenseChanged(dir); err != nil {
		return err
	}

	// The add-ons the license turned on by itself go with it: a Community start refuses while
	// the manifest activates a Business capability, and these were never the operator's choice.
	released, relErr := releaseLicensedDefaults(dir, "deactivate", time.Now())

	// Remove private package channel credentials on root-managed package hosts.
	if pm := detectActivationPackageManager(); pm != "" && activateGeteuid() == 0 {
		for _, p := range entitledrepo.ChannelPaths(pm) {
			_ = os.Remove(p)
		}
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil && rootManaged {
		_ = exec.CommandContext(ctx, "systemctl", "reload-or-restart", "olivares").Run()
	}

	fmt.Fprintln(cmd.OutOrStdout(), "Activation released: this key can now be activated on another server without using a transfer.")
	fmt.Fprintln(cmd.OutOrStdout(), "This server now runs with Olivares AI Community features; all stored data remains readable, exportable, and removable.")
	if s := licenseReleaseSentence(released); s != "" {
		fmt.Fprintln(cmd.OutOrStdout(), s)
	}
	if s := licenseKeptSentence(released, dir); s != "" {
		fmt.Fprintln(cmd.OutOrStdout(), s)
	}
	if relErr != nil {
		return exitcode.New(exitcode.Degraded, fmt.Errorf("the activation is released, but the add-ons the license turned on by itself could not be turned off (%w); "+
			"Olivares AI Community refuses to start while they are on: turn them off with %s", relErr, enterpriseDisableCommand([]string{"full"}, dir)))
	}
	return nil
}

// reloadEngine reloads the engine of a root-managed install after its activation changed: it
// applies the license and wakes its refresh loop, which installs a renewal held for this server's
// clock at its start.
func reloadEngine(ctx context.Context, rootManaged bool) {
	if _, err := os.Stat("/run/systemd/system"); err == nil && rootManaged {
		_ = exec.CommandContext(ctx, "systemctl", "reload-or-restart", "olivares").Run()
	}
}

// heldNextStep says what completes an activation whose license waits for this server's clock.
func heldNextStep(build, kind string) string {
	if build == "community" && (kind == installPackage || kind == installWSL) {
		return "Once it is installed, run `sudo olivares edition-switch` to switch this server's package, or run `sudo olivares activate` again once the clock is right."
	}
	return "Nothing else is needed: this server installs it then, or run `sudo olivares activate` again once the clock is right."
}

// activateStep marks a step of `olivares activate` and of the console's activation after the license
// service answered; tests cancel the command's context there.
var activateStep = func(context.Context, string) {}

// lostAnswerSentence is what a person needs to know when an activation's answer did not arrive
// whole on a server already activated: the license service may have answered, and an activation
// of the same server gives it a new refresh token and retires the one stored here. Running the
// activation again stores the next answer.
// lostAnswer is lostAnswerSentence, unless the renewal that followed the attempt (confirmToken) was
// answered: then the activation this server holds still renews, or the service no longer accepts
// it, which notAcceptedSentence says instead.
func lostAnswer(dir string, err error, confirmed activation.RefreshResult, again string) string {
	switch confirmed.Outcome {
	case activation.RefreshOutcomeRenewed, activation.RefreshOutcomePending, activation.RefreshOutcomeNotAccepted:
		return ""
	}
	return lostAnswerSentence(dir, err, again)
}

func lostAnswerSentence(dir string, err error, again string) string {
	st, ok, rerr := activation.ReadRefreshState(dir)
	if rerr != nil || !ok || st.State != activation.StateActive {
		return ""
	}
	var se *activation.ServiceError
	if errors.As(err, &se) && se.Status == http.StatusOK {
		return " The license service answered, but its answer could not be read, so this server's stored activation may no longer renew. Activate again now with " + again + ": the license service answers again, and this server stores that answer."
	}
	return " If the license service received the request, this server's stored activation may no longer renew: activate again with " + again + " once the license service can be reached, and this server stores its answer."
}

// requestLockSentence says why an activation, a deactivation or a license change did not start:
// another one held the request lock past activation.RequestWait, or the wait was interrupted, or
// the lock could not be taken. Nothing was sent and nothing was changed.
func requestLockSentence(err error, again string) error {
	switch {
	case errors.Is(err, activation.ErrActivationInProgress):
		return sentence(exitcode.Conflict, "Another activation or renewal of this server's license has been in progress for more than %s. Nothing was sent and nothing was changed: run %s again once it has finished.", activation.AboutDuration(activation.RequestWait), again)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return sentence(exitcode.Err, "Stopped waiting for another activation or renewal of this server's license. Nothing was sent and nothing was changed.")
	}
	return sentence(exitcode.Server, "Could not take this server's activation lock (%v). Nothing was sent and nothing was changed.", err)
}

// installDueNow installs a held renewal whose start this server's clock reached, under the request
// lock, at the real clock.
func installDueNow(ctx context.Context, dir string, keys []ed25519.PublicKey) error {
	release, err := activation.Serialize(ctx, dir, nil)
	if err != nil {
		return err
	}
	defer release()
	_, err = activation.InstallDue(dir, keys, activateNow().UTC())
	return err
}

// activateNow is this server's clock for what `olivares activate` decides after its wait; tests
// move it as the wait they replace would have.
var activateNow = time.Now

// stillHeld reports whether st still holds the renewal that starts at validFrom.
func stillHeld(st *activation.RefreshState, validFrom time.Time) bool {
	for _, h := range st.Held {
		if h.ValidFrom.Equal(validFrom) {
			return true
		}
	}
	return false
}
