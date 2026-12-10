// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// osHostname, activateInstallKind, activateGeteuid, and runActivateEditionSwitch are injectable for unit tests.
var (
	osHostname               = os.Hostname
	activateInstallKind      = installKind
	activateGeteuid          = os.Geteuid
	runActivateEditionSwitch = runLiveEditionSwitch
)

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
	path := filepath.Join(dataDir, "instance-fingerprint")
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

// readActivationKeySecret reads the OAI-... activation key without encouraging keys on argv (#S2-F3).
// Precedence: --key-file, positional "-" (stdin), positional arg (fallback), or no-echo TTY prompt.
func readActivationKeySecret(cmd *cobra.Command, args []string, keyFile string) (string, error) {
	if strings.TrimSpace(keyFile) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(keyFile))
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
			"Docker Compose:\n" +
			"  docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate",
		Example: "  sudo olivares activate\n" +
			"  sudo olivares activate --transfer\n" +
			"  docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate",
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
			"  docker compose -f deploy/compose/docker-compose.yml exec olivares olivares deactivate",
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

func runActivateCmd(cmd *cobra.Command, args []string, transfer bool, flagDataDir, keyFile string) error {
	ctx := cmd.Context()
	kind := activateInstallKind()
	dir := resolveActivateCmdDataDir(flagDataDir, kind)
	rootManaged := kind == installPackage || kind == installAppliance || kind == installWSL

	if rootManaged && activateGeteuid() != 0 {
		return sentence(exitcode.Usage, "activate switches system packages on this host: run it with sudo (`sudo olivares activate`).")
	}

	key, err := readActivationKeySecret(cmd, args, keyFile)
	if err != nil {
		return err
	}

	base, err := activation.BaseURL(osGetenv)
	if err != nil {
		return sentence(exitcode.Usage, "%v", err)
	}
	fp, err := activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(dir) })
	if err != nil {
		return err
	}
	host, _ := osHostname()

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
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return sentence(exitcode.Usage, "That activation key was not recognized or is no longer active. Check your license email or https://licenses.olivares.ai/portal/licenses.")
		case errors.Is(err, activation.ErrActivationLimit):
			return sentence(exitcode.Usage, "This license is already active on another server. Deactivate the other server (`sudo olivares deactivate`) or re-run with `--transfer` (at most 3 transfers per 30 days).")
		case errors.Is(err, activation.ErrTransferLimit):
			return sentence(exitcode.Usage, "Transfer limit reached (3 transfers per 30 days). Deactivate the previous server or contact support.")
		case errors.Is(err, activation.ErrUnreachable):
			return sentence(exitcode.Server, "Could not reach %s (%v). Nothing was changed.", base, err)
		default:
			return err
		}
	}

	// Verify signed CredentialV3 + compact och2 channel token BEFORE writing anything to disk.
	now := time.Now().UTC()
	keys := stage2VerificationKeys(dir)
	var verified license.Verified
	verifiedOK := false
	for _, pub := range keys {
		v, vErr := license.VerifyEnvelope(strings.TrimSpace(act.License), pub)
		if vErr == nil {
			verified = v
			verifiedOK = true
			break
		}
	}
	if !verifiedOK {
		return sentence(exitcode.Server, "The license returned by %s failed signature verification against this build's key. Nothing was changed.", base)
	}
	if _, err := activation.VerifyChannelToken(act.PackageCredential.Password, keys, now); err != nil {
		return sentence(exitcode.Server, "The channel credential returned by %s failed verification (%v). Nothing was changed.", base, err)
	}
	entitledEd := strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now))))
	if entitledEd == "" || entitledEd == license.EditionCommunity {
		entitledEd = strings.ToLower(strings.TrimSpace(act.Edition))
	}

	// Persist ONLY license.key, channel-credential.tok, and activation-refresh.json (ZERO OAI- key on disk, SP-4).
	// Builder Note #2: writeIntoDataDir automatically chowns all three files to the /var/lib/olivares owner (0600).
	refreshAfter := act.RefreshAfter
	if refreshAfter.IsZero() {
		refreshAfter = now.Add(12 * time.Hour)
	}
	refreshState := &activation.RefreshState{
		InstanceID:   act.InstanceID,
		RefreshToken: act.RefreshToken,
		RefreshAfter: refreshAfter.UTC(),
		Edition:      entitledEd,
		State:        activation.StateActive,
		Install:      kind,
		ActivatedAt:  now,
		LastRefresh:  now,
	}
	willDirectSwitch := thisEdition.name == "community" && (kind == installPackage || kind == installWSL)
	if err := writeIntoDataDir(cmd, dir, func() error {
		if err := writeKeyFile(licenseDataDirPath(dir), []byte(strings.TrimSpace(act.License)+"\n"), 0o600, true, "installed license"); err != nil {
			return err
		}
		if err := writeKeyFile(filepath.Join(dir, activation.ChannelCredentialFile), []byte(strings.TrimSpace(act.PackageCredential.Password)+"\n"), 0o600, true, "channel credential"); err != nil {
			return err
		}
		if err := activation.WriteRefreshState(dir, refreshState); err != nil {
			return err
		}
		// Do not ring license.changed before runActivateEditionSwitch on Community package/WSL hosts:
		// olivares-edition-switch.path watches license.changed and would race on /run/olivares-edition-switch.lock.
		if willDirectSwitch {
			return nil
		}
		return notifyLicenseChanged(dir)
	}); err != nil {
		return err
	}

	fmt.Fprintf(cmd.ErrOrStderr(), "License verified for %s (instance %s).\n", editionTitle(entitledEd), act.InstanceID)

	// Already on a paid build? Reload service and finish cleanly.
	if thisEdition.name != "community" {
		if _, err := os.Stat("/run/systemd/system"); err == nil && rootManaged {
			_ = exec.CommandContext(ctx, "systemctl", "reload-or-restart", "olivares").Run()
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s is active on this server.\n", editionTitle(entitledEd))
		return nil
	}

	// Chain build switch in 1 command based on installation kind.
	switch kind {
	case installPackage, installWSL:
		fmt.Fprintln(cmd.ErrOrStderr(), "Switching package to olivares-business...")
		res, err := runActivateEditionSwitch(ctx, dir, true)
		if err != nil {
			return err
		}
		if res.Skipped {
			return sentence(exitcode.Conflict, "Another edition switch is already running on this server. Wait for it to finish (inspect `sudo systemctl status olivares-edition-switch.service`) and re-run `sudo olivares edition-switch` if needed.")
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

	case installBinary, installContainer:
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

func runDeactivateCmd(cmd *cobra.Command, args []string, flagDataDir, keyFile string) error {
	ctx := cmd.Context()
	kind := installKind()
	dir := resolveActivateCmdDataDir(flagDataDir, kind)
	rootManaged := kind == installPackage || kind == installAppliance || kind == installWSL

	if rootManaged && os.Geteuid() != 0 {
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
	base, err := activation.BaseURL(osGetenv)
	if err != nil {
		return sentence(exitcode.Usage, "%v", err)
	}
	client := activation.NewClient(base, version)
	if err := client.Deactivate(ctx, activation.DeactivateRequest{
		Key:        key,
		InstanceID: st.InstanceID,
	}); err != nil {
		if errors.Is(err, activation.ErrUnreachable) {
			return sentence(exitcode.Server, "Could not reach %s (%v); nothing was changed. Run again when online, or activate on the new server with `--transfer`.", base, err)
		}
		if !errors.Is(err, activation.ErrInvalidKey) {
			return err
		}
	}

	// Remove license.key, channel-credential.tok, and activation-refresh.json cleanly via writeIntoDataDir.
	if err := writeIntoDataDir(cmd, dir, func() error {
		for _, name := range []string{licenseFileName, activation.ChannelCredentialFile, activation.RefreshStateFile} {
			if rmErr := os.Remove(filepath.Join(dir, name)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				return rmErr
			}
		}
		return notifyLicenseChanged(dir)
	}); err != nil {
		return err
	}

	// Remove private package channel credentials on root-managed package hosts.
	if pm := detectActivationPackageManager(); pm != "" && os.Geteuid() == 0 {
		for _, p := range entitledrepo.ChannelPaths(pm) {
			_ = os.Remove(p)
		}
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil && rootManaged {
		_ = exec.CommandContext(ctx, "systemctl", "reload-or-restart", "olivares").Run()
	}

	fmt.Fprintln(cmd.OutOrStdout(), "Activation released: this key can now be activated on another server without using a transfer.")
	fmt.Fprintln(cmd.OutOrStdout(), "This server now runs with Olivares AI Community features; all stored data remains readable, exportable, and removable.")
	return nil
}
