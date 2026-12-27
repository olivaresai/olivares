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
	"github.com/olivaresai/olivares/core/api"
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

// activationInForce is the activation in dataDir that the license service has not ended, or nil.
func activationInForce(dataDir string) *activation.RefreshState {
	st, ok, err := activation.ReadRefreshState(dataDir)
	if err != nil || !ok || st.State == activation.StateRefused {
		return nil
	}
	return st
}

// licenseIdentity is the identity this server presents to the license service, and whether the
// activation in dataDir was made on another server, which the license service renews for that server
// only.
//
// A server is its machine id, or what its data directory or Secret says where it has none. Servers on
// several machines that keep one data directory are one server to the license service under the identity
// in OLIVARES_INSTANCE_ID_FILE, once the license is activated under it: an activation made before the
// file was set keeps the server it was made on.
func licenseIdentity(dataDir string) (fp string, others bool, err error) {
	own, err := activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(dataDir) })
	if err != nil {
		return "", false, err
	}
	st := activationInForce(dataDir)
	if st != nil && (st.Server == "" || st.Server == activation.ServerID(own)) {
		return own, false, nil
	}
	fp, given, err := instanceIDFromEnv(dataDir)
	if err != nil {
		return "", false, err
	}
	if !given {
		fp = own
	}
	return fp, st != nil && st.Server != activation.ServerID(fp), nil
}

// activationIdentity is the identity the license is activated under here: licenseIdentity's, or with
// --transfer the one in OLIVARES_INSTANCE_ID_FILE when it is set, so that an activation made before it
// moves to it.
func activationIdentity(dataDir string, transfer bool) (string, error) {
	if transfer {
		if fp, given, err := instanceIDFromEnv(dataDir); given {
			return fp, err
		}
	}
	fp, _, err := licenseIdentity(dataDir)
	return fp, err
}

// instanceFingerprintFile is the fallback identity for containers or hosts without a machine-id:
// a random 64-hex value stored in the data directory so it survives container recreation.
func instanceFingerprintFile(dataDir string) (string, error) {
	path := filepath.Join(dataDir, activation.InstanceFingerprintFile)
	// The replicas of one deployment present the one identity their Secret holds (OLIVARES_INSTANCE_ID_FILE),
	// except a server already activated under the identity its volume keeps: changing it would end that activation.
	if fp, ok, err := instanceIDFromEnv(dataDir); ok && !activatedUnderVolumeIdentity(dataDir, path) {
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
		Use:         "activate [-]",
		Short:       "Activate a paid edition with one activation key and switch this server in place",
		Long: "activate binds this server to your Olivares AI activation key, writes the verified signed\n" +
			"license and compact channel credential into the data directory (never keeping the raw key\n" +
			"on disk), and switches this installation to the licensed build in one step. Prompts without\n" +
			"echo so the activation key never appears in shell history or process lists; - reads the key\n" +
			"from standard input, and --key-file from a file.\n\n" +
			"When this server is already activated and the switch did not finish (the package manager,\n" +
			"the network or the channel stopped it), run it again with no key: it finishes the switch\n" +
			"from the stored activation.\n\n" +
			"Exit code 0 means that the license is in place on this server. When the licensed build still has\n" +
			"to follow, standard output says so and names the next step: a binary install needs a restart, and\n" +
			"Olivares AI Server stays on Olivares AI Community until its package channel gives the licensed\n" +
			"package. A switch that fails ends with another code and the reason; the license stays in place.\n\n" +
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
		Use:         "deactivate [-]",
		Short:       "Free this server's activation slot so the key can be used on another server",
		Long: "deactivate releases this server's activation slot on the license service without counting\n" +
			"against the 30-day transfer limit, removes the local license and channel credential, and\n" +
			"returns this server to Olivares AI Community features while keeping all stored data readable.\n\n" +
			"The activation key of this server's license is required. The command asks for it on a\n" +
			"terminal; without one (a script, an automation), give it in a file with --key-file or on\n" +
			"standard input.",
		Example: "  sudo olivares deactivate\n" +
			"  sudo olivares deactivate --key-file /root/olivares-key\n" +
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

	// Fail fast on a data volume the licensed build cannot run from, before writing a volume fingerprint or contacting the
	// license service, so such a container/pod never claims a remote slot or burns --transfer.
	if thisEdition.name == "community" && (kind == installContainer || kind == installKubernetes) {
		if err := probeVolumeExec(dir); err != nil {
			return sentence(exitcode.Server, "%v. Nothing was changed on this server.", licensedBuildVolumeRefusal(err))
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

	// The licensed binary of an archive install runs from the data directory: one it cannot run from is
	// refused before the license service gives this server the license.
	if thisEdition.name == "community" && kind == installBinary {
		if err := probeVolumeExec(dir); err != nil {
			return fmt.Errorf("%w. Nothing was sent and nothing was changed", err)
		}
	}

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
	fp, err := activationIdentity(dir, transfer)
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
			return sentence(exitcode.Server, "Could not reach %s (%v). %s", base, err, unchanged("Nothing was changed on this server."+lostAnswer(dir, err, confirmed, "`sudo olivares activate`")+lostFirstAnswer(dir, err, "`sudo olivares activate`", licensePortalURL(base))))
		default:
			return err
		}
	}

	// The answer is read. Its refresh token is stored first (the service rotated to it when it
	// answered), then the license as this server's clock allows: installed, held for its start, or
	// not installed when it has already ended here.
	activateStep(ctx, "answered")
	keys := stage2VerificationKeys(dir)
	acc, err := storeActivation(dir, act, fp, keys, kind, time.Now().UTC())
	activateStep(ctx, "stored")
	// Then one renewal with the token this server holds now, stored or not, under the same lock.
	// An answer not stored leaves the token the service may have rotated away.
	confirmed := confirmToken(ctx, dir, base, err != nil, nil, cliBootLogger(slog.LevelError))
	// From here the license is this server's at the license service. An activation this server could not
	// keep is given back, under the same lock, or `olivares deactivate` would not know it.
	var given string
	if err != nil || acc.Outcome == activation.AcceptUntrusted {
		given = releaseUnkept(ctx, client, dir, key, act.InstanceID, fp, "`sudo olivares activate`", licensePortalURL(base))
	}
	release()
	if err != nil {
		if given != "" {
			return sentence(exitcode.Server, "The license service activated this server, but storing its answer in %s failed (%v). %s", dir, err, given)
		}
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
		return sentence(exitcode.Server, "The license returned by %s failed signature verification against this build's key, so this server did not store it. %s", base, given)
	case activation.AcceptClockAhead:
		reloadEngine(ctx, kind, dir, rootManaged)
		return sentence(exitcode.Degraded, "The license service activated this server (instance %s), and this server stored the activation. %s", act.InstanceID, acc.Detail)
	case activation.AcceptHeld:
		wait := time.Until(acc.ValidFrom)
		st, _, _ := activation.ReadRefreshState(dir)
		if wait > activation.ClockSkew {
			reloadEngine(ctx, kind, dir, rootManaged)
			return sentence(exitcode.Degraded, "The license service activated this server (instance %s), and this server stored the activation. %s %s", act.InstanceID, activation.HeldSentence(st, time.Now().UTC()), heldNextStep(thisEdition.name, kind))
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "This server's clock is about %s behind the license service's: waiting for the license to start. The activation is stored; interrupting the wait changes nothing.\n", activation.AboutDuration(wait))
		activateStep(ctx, "waiting")
		if err := activationSleep(ctx, wait+time.Second); err != nil {
			reloadEngine(context.Background(), kind, dir, rootManaged)
			return sentence(exitcode.Degraded, "Stopped waiting. The license service activated this server (instance %s), and this server stored the activation. %s %s", act.InstanceID, activation.HeldSentence(st, time.Now().UTC()), heldNextStep(thisEdition.name, kind))
		}
		// The wait ended: this clock reached the license's start. The engine installs it as well;
		// whichever comes first installs it at this clock, never at one ahead of it.
		if err := installDueNow(ctx, dir, keys); err != nil {
			return sentence(exitcode.Server, "The license service activated this server and its activation is stored, but installing the license in %s failed (%v). The engine installs it at its next renewal pass; or run `sudo olivares activate` again.", dir, err)
		}
		if cur, ok, _ := activation.ReadRefreshState(dir); ok && stillHeld(cur, acc.ValidFrom) {
			// The clock was stepped back during the wait: the license still starts later here.
			reloadEngine(context.Background(), kind, dir, rootManaged)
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
	rang := time.Now()
	if !willDirectSwitch {
		if err := notifyLicenseChanged(dir); err != nil {
			return err
		}
	}

	fmt.Fprintf(cmd.ErrOrStderr(), "License verified for %s (instance %s).\n", editionTitle(entitledEd), act.InstanceID)

	// Already on a paid build, and on its own package where there is one? Reload service and finish cleanly.
	if thisEdition.name != "community" && !willDirectSwitch {
		running := askRunningServerLicense(ctx, dir) // before the reload, which may restart it
		reloadEngine(ctx, kind, dir, rootManaged)
		err := activeHere(cmd, running, entitledEd)
		// The package channel is the root switch's work, started by the ring above: say so when it did not run.
		reportEditionSwitch(ctx, cmd.ErrOrStderr(), dir, rang)
		return err
	}

	stored, _, _ := activation.ReadRefreshState(dir)
	return switchToLicensedBuild(cmd, kind, dir, entitledEd, stored)
}

// runningLicense is what the server running on a data directory answered about the license it uses.
type runningLicense struct {
	// file is the license file its --license flag names, "" when it uses the one the activation stored.
	file string
	// silent: this data directory has a server, and it did not say.
	silent bool
}

// askRunningServerLicense asks the server running on dir which license it uses. An activation stores
// its license in the data directory; only a service started with --license reads another one, and
// nothing this command can read says so. The flag does not change with the switch to the licensed
// build, so the answer before it holds after.
func askRunningServerLicense(ctx context.Context, dir string) runningLicense {
	if os.Getenv(envActivateAtStart) != "" {
		return runningLicense{} // the server of this container starts after this command
	}
	st, served := servedLicense(ctx, dir)
	if st == nil {
		return runningLicense{silent: served}
	}
	if st.Source != licenseSourceFlag || resolvePath(st.SourcePath) == resolvePath(licenseDataDirPath(dir)) {
		return runningLicense{}
	}
	return runningLicense{file: st.SourcePath}
}

// servedLicense is the answer of the server running on dir about its license, asked with the
// credential it leaves there for the host's own commands; nil when it gave none. served is false
// when no server has run on this data directory yet.
func servedLicense(ctx context.Context, dir string) (st *api.LicenseStatus, served bool) {
	engine := servedEngineAt(dir, func(name string) ([]byte, error) {
		return readDataDirFile(dir, name, accountFileNotWritable, anyDirOwner)
	})
	if engine.origin == "" {
		return nil, false
	}
	raw, err := readDataDirFile(dir, localOperatorTokenFile, accountFilePrivate, anyDirOwner)
	if err != nil {
		return nil, true
	}
	resolved := cliResolvedConfig{Server: engine.origin, CACert: engine.caCert, ServerName: engine.serverName}
	resolved.Token, resolved.Tenant = splitLocalOperatorFile(string(raw))
	st = &api.LicenseStatus{}
	if code, err := engineGet(ctx, resolved, "/v1/console/license", true, st, 10*time.Second); err != nil || code != http.StatusOK {
		return nil, true
	}
	return st, true
}

// problem is what the person still has to do for the server to use the license just activated, or nil.
func (r runningLicense) problem(cmd *cobra.Command) error {
	if r.silent {
		fmt.Fprintln(cmd.ErrOrStderr(), "This command could not ask the server which license it uses: it is stopped, or it has no administrator yet. Settings › Edition names the license.")
	}
	if r.file == "" {
		return nil
	}
	return sentence(exitcode.Degraded, "The activation is stored, but the server does not use it: its service starts with --license and keeps the license in %s. "+
		"Remove --license from the command that starts the server (on a package install, OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env or a systemd drop-in) and restart it. No key is needed again.", r.file)
}

// activeHere ends an activation on a server that runs the licensed build.
func activeHere(cmd *cobra.Command, running runningLicense, edition string) error {
	if err := running.problem(cmd); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this server.\n", editionTitle(edition))
	return nil
}

// switchToLicensedBuild is the second half of `olivares activate` on a Community build: the switch to the licensed
// build for the way this server is installed. It runs after a fresh activation, and again on its own when
// `olivares activate` finds the activation stored and the switch not finished.
func switchToLicensedBuild(cmd *cobra.Command, kind, dir, entitledEd string, stored *activation.RefreshState) error {
	ctx := cmd.Context()
	running := askRunningServerLicense(ctx, dir)
	switch kind {
	case installPackage, installWSL:
		fmt.Fprintln(cmd.ErrOrStderr(), "Switching package to olivares-business...")
		res, err := runActivateEditionSwitch(ctx, dir, true)
		if err != nil {
			const community = "has the Olivares AI Community package"
			if res.Status.Phase != activation.SwitchPhaseFailed {
				return licenseWithoutBuild(entitledEd, community, fmt.Errorf("%w. Once that is fixed, run `sudo olivares activate` again: it needs no key", err))
			}
			// The switch's own words, why it stopped and the one next step: the step `license status` and the
			// console print for this state, from the same code.
			if step, ok := keyActivationStepFrom(kind, stored, &res.Status); ok {
				step = *withEdition(step, entitledEd)
				if waitsForPaidRelease(&res.Status) {
					return errors.New(step.Then) // repeating the command cannot help before that release
				}
				return errors.New(step.Then + "\nNext step: " + step.Command)
			}
			// Alpine and Arch Linux have no licensed package: their step is the installation's own.
			return licenseWithoutBuild(entitledEd, community, fmt.Errorf("%w %s", err, editionSwitchBase(kind).Then))
		}
		if res.Skipped {
			return sentence(exitcode.Conflict, "Another edition switch is already running on this server. Wait for it to finish (inspect `sudo systemctl status olivares-edition-switch.service`); if it did not finish the switch, run `sudo olivares activate` again (it needs no key).")
		}
		return activeHere(cmd, running, entitledEd)

	case installAppliance:
		fmt.Fprintln(cmd.ErrOrStderr(), "Refreshing appliance repository and starting olivares-edition.service...")
		started := time.Now()
		for _, unit := range []string{"olivares-entitled-repo.service", applianceEditionUnit} {
			if err := startApplianceUnit(ctx, unit); err != nil {
				return applianceUnitFailed(ctx, dir, entitledEd, unit, started, err)
			}
		}
		// The unit also succeeds when the step only waits for its next run (SuccessExitStatus=75): the package
		// database says which edition this server has.
		if !appliancePaidPackageInstalled(ctx) {
			fmt.Fprint(cmd.OutOrStdout(), applianceStillCommunity(ctx, dir, entitledEd, started))
			return running.problem(cmd)
		}
		if err := running.problem(cmd); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this Olivares AI Server.\n", editionTitle(entitledEd))
		return nil

	case installContainer, installKubernetes:
		if err := containerActivateSwitch(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), dir, entitledEd); err != nil {
			return err
		}
		return running.problem(cmd)

	case installBinary:
		const again = "Once that is fixed, run `olivares activate` again: it needs no key"
		if err := probeVolumeExec(dir); err != nil {
			return licenseWithoutBuild(entitledEd, "runs Olivares AI Community", fmt.Errorf("%w. "+again, err))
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
			return licenseWithoutBuild(entitledEd, "runs Olivares AI Community", fmt.Errorf("`olivares upgrade` failed for the reason above (%w). "+again, err))
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is activated and staged. Restart the service or container to run the licensed build.\n", editionTitle(entitledEd))
		return running.problem(cmd)

	default:
		fmt.Fprintf(cmd.OutOrStdout(), "License installed for %s. This server still runs Olivares AI Community: roll your deployment image to the licensed build to complete the switch.\n", editionTitle(entitledEd))
		return running.problem(cmd)
	}
}

// licenseWithoutBuild is the failure of `olivares activate` once the license is in place and the licensed build is not:
// community is what this server has instead, and why is the cause, whose exit code stays, with what to do.
func licenseWithoutBuild(edition, community string, why error) error {
	return fmt.Errorf("the license for %s is installed, but this server still %s: %w", editionTitle(edition), community, why)
}

// applianceEditionUnit makes the edition installed on Olivares AI Server the one the license earns.
const applianceEditionUnit = "olivares-edition.service"

// startApplianceUnit, appliancePaidPackageInstalled and applianceUnitJournal are the server's systemd, package
// database and journal. Tests replace them.
var (
	startApplianceUnit = func(ctx context.Context, unit string) error {
		// #nosec G204 -- fixed systemctl verb and one of two constant unit names
		said, err := exec.CommandContext(ctx, "systemctl", "start", unit).CombinedOutput()
		if line := entitledrepo.OneLine(string(said)); err != nil && line != "" {
			return fmt.Errorf("%w: %s", err, line)
		}
		return err
	}
	appliancePaidPackageInstalled = func(ctx context.Context) bool {
		installed, err := isPaidPackageInstalled(ctx, entitledrepo.ManagerDNF)
		return err == nil && installed
	}
	applianceUnitJournal = func(ctx context.Context, unit string, since time.Time) string {
		// #nosec G204 -- fixed journalctl invocation: one of two constant unit names, the start time as a number
		out, err := exec.CommandContext(ctx, "journalctl", "--no-pager", "-o", "cat", "-u", unit, fmt.Sprintf("--since=@%d", since.Unix())).Output()
		if err != nil {
			return ""
		}
		return string(out)
	}
)

// applianceStillCommunity is what `olivares activate` says on Olivares AI Server when the edition step ran and left
// Olivares AI Community installed: why, and the next command. A channel that cannot be read or renewed has its recorded
// state, the one `olivares license status` prints. A channel that was read and does not give the package yet has none:
// the step's own last journal line says why.
func applianceStillCommunity(ctx context.Context, dir, entitledEd string, since time.Time) string {
	reason, command, then := "", entitledrepo.RetryCommand, entitledrepo.RetryThen
	if ch := entitledChannelStatus(dir); ch != nil {
		reason, command, then = ch.Reason, ch.Command, ch.Then
	} else {
		reason = applianceUnitSaid(ctx, applianceEditionUnit, since)
	}
	if reason == "" {
		reason = "the edition step gave none here; see `sudo " + entitledrepo.InspectCommand + "`"
	}
	return fmt.Sprintf("The license for %s is installed, but this Olivares AI Server still runs Olivares AI Community.\nReason: %s\n%s\nNext step: %s\n",
		editionTitle(entitledEd), reason, then, command)
}

// applianceUnitFailed is what `olivares activate` says on Olivares AI Server when unit failed: which edition the server
// has, why, and the next command. The channel state that this run recorded says why and what to do, as `olivares license
// status` does. Any other reason is the unit's own last journal line or, without one, what systemctl said.
func applianceUnitFailed(ctx context.Context, dir, entitledEd, unit string, since time.Time, cause error) error {
	var exit *exec.ExitError
	if ctx.Err() != nil || (errors.As(cause, &exit) && exit.ExitCode() < 0) {
		// Ctrl-C or a closed terminal stopped systemctl, not the unit: systemd goes on with it.
		return fmt.Errorf("start %s: %w", unit, cause)
	}
	has := fmt.Sprintf("The license for %s is installed, but %s failed, and this Olivares AI Server still runs Olivares AI Community.", editionTitle(entitledEd), unit)
	then, command := "the command finishes the switch; it needs no key.", packageSwitchCommand
	if appliancePaidPackageInstalled(ctx) {
		// The edition step can fail after its swap, for example when the product does not start again.
		has = fmt.Sprintf("%s is installed on this Olivares AI Server, but %s failed.", editionTitle(entitledEd), unit)
		then, command = "run the command.", entitledrepo.RetryCommand
	}
	then = "See `sudo journalctl -u " + unit + "`. When the cause is fixed, " + then
	reason := applianceUnitSaid(ctx, unit, since)
	if reason == "" {
		reason = cause.Error()
	}
	if ch := entitledChannelStatus(dir); ch != nil && ch.CheckedAt != nil && !ch.CheckedAt.Before(since.Truncate(time.Second)) {
		reason, then, command = ch.Reason, ch.Then, ch.Command
	}
	return fmt.Errorf("%s\nReason: %s\n%s\nNext step: %s", has, reason, then, command)
}

// applianceUnitSaid is the last line that the server's helper wrote to the journal of unit since then, or "".
func applianceUnitSaid(ctx context.Context, unit string, since time.Time) string {
	said := ""
	for _, line := range strings.Split(applianceUnitJournal(ctx, unit, since), "\n") {
		if text, ok := strings.CutPrefix(line, "olivares-entitled-repo: "); ok {
			said = entitledrepo.OneLine(text)
		}
	}
	return said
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
	told := reloadEngine(ctx, kind, dir, rootManaged)

	fmt.Fprintln(cmd.OutOrStdout(), "Activation released: this key can now be activated on another server without using a transfer.")
	kept := afterDeactivation(ctx, cmd.OutOrStdout(), dir, told)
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
	return kept
}

// deactivateSettle is how long `olivares deactivate` waits for the running server to apply the release.
var deactivateSettle = 20 * time.Second

// afterDeactivation says what the running server answers once the activation is released: told, it
// reads its license again in the background, so it is asked until it answers Community or the wait
// ends. It returns an error when the server still uses a license.
func afterDeactivation(ctx context.Context, out io.Writer, dir string, told bool) error {
	const kept = "All stored data remains readable, exportable, and removable."
	end := time.Now().Add(deactivateSettle)
	st, served := servedLicense(ctx, dir)
	// A server with no administrator yet leaves no credential to ask it with: waiting brings no answer.
	if _, err := os.Lstat(filepath.Join(dir, localOperatorTokenFile)); errors.Is(err, os.ErrNotExist) {
		served = false
	}
	for told && served && (st == nil || !runsCommunity(st)) && time.Now().Before(end) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
		st, _ = servedLicense(ctx, dir)
	}
	switch {
	case st == nil:
		fmt.Fprintln(out, "This command could not ask the running server. If it is running, restart it: until then it can keep the license it has in memory. "+kept)
		return nil
	case runsCommunity(st):
		fmt.Fprintln(out, "This server now runs with Olivares AI Community features; all stored data remains readable, exportable, and removable.")
		return nil
	}
	fmt.Fprintln(out, kept)
	name := editionTitle(st.LicensedEdition)
	if st.LicensedEdition == "" {
		name = "a paid edition this version does not know"
	}
	if st.Source == licenseSourceDataDir {
		return sentence(exitcode.Degraded, "The activation is released, but the running server still answers %s. If Settings › Edition still shows it in a minute, restart the server: until then it keeps the license it has in memory.", name)
	}
	return sentence(exitcode.Degraded, "The activation is released, but the running server still answers %s, from another license (%s). Remove that setting where the server starts and restart it.", name, licenseSettingName(st))
}

func runsCommunity(st *api.LicenseStatus) bool {
	return st.LicensedEdition == license.EditionCommunity
}

// licenseSettingName names the setting a server takes its license from, as an operator writes it.
func licenseSettingName(st *api.LicenseStatus) string {
	switch st.Source {
	case licenseSourceFlag:
		return "--license " + st.SourcePath
	case licenseSourceEnvPath:
		return "OLIVARES_LICENSE_PATH=" + st.SourcePath
	case licenseSourceEnvInline:
		return "OLIVARES_LICENSE"
	}
	return st.Source
}

// reloadEngine tells the running engine that its activation changed: it applies the license and wakes
// its refresh loop, which installs a renewal held for this server's clock at its start. A root-managed
// install is reloaded through systemd; a container, a pod or an archive has no service manager to ask,
// so its server is signaled. It reports whether an engine was told.
func reloadEngine(ctx context.Context, kind, dir string, rootManaged bool) bool {
	if rootManaged {
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			return false
		}
		return exec.CommandContext(ctx, "systemctl", "reload-or-restart", "olivares").Run() == nil
	}
	if os.Getenv(envActivateAtStart) != "" {
		return false // the server of this container starts after this command
	}
	switch kind {
	case installContainer, installKubernetes, installBinary:
		return len(signalServer(dir)) > 0
	}
	return false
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

// lostFirstAnswer is what a person needs to know when the answer of this server's first activation did
// not arrive: the license service may have given this server the license, and this server holds nothing
// that `olivares deactivate` could release. "" when the request never left or an activation is stored.
func lostFirstAnswer(dir string, err error, again, portal string) string {
	if _, ok, rerr := activation.ReadRefreshState(dir); rerr != nil || ok || !activation.Sent(err) {
		return ""
	}
	return " If the license service received the request, it holds the license for this server: run " + again + " again (it answers this server again), or release this server at " + portal + "."
}

// releaseUnkept gives back an activation the license service made for this server, known to it as fp,
// and this server did not keep, and says how that ended. It says nothing ("") when this server does hold
// the activation: then `olivares deactivate` releases it. A state that cannot be read is not taken for an
// absent one. The identity in OLIVARES_INSTANCE_ID_FILE is not this server's alone: another replica can
// run on the same activation from its own data directory, so that one is not given back.
func releaseUnkept(ctx context.Context, client *activation.Client, dir, key, instance, fp, again, portal string) string {
	st, ok, err := activation.ReadRefreshState(dir)
	if err == nil && ok && st.InstanceID == instance {
		return ""
	}
	if id, given, _ := instanceIDFromEnv(dir); given && id == fp {
		return fmt.Sprintf("The license stays active at the license service for every server with the identity in %s: this server did not release it, because another one can be running on it. Once this is solved, run %s again, or release it at %s.", envInstanceIDFile, again, portal)
	}
	if err == nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), confirmTimeout)
		defer cancel()
		if err = client.Deactivate(rctx, activation.DeactivateRequest{Key: key, InstanceID: instance}); err == nil {
			return "The activation was released at the license service, so the license is free for any server. Once this is solved, run " + again + " again."
		}
	}
	return fmt.Sprintf("The license is still active for this server at the license service: releasing it did not complete (%v). Run %s again (the license service answers this server again), or release this server at %s.", err, again, portal)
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
