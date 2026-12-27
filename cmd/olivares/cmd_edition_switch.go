// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/readyzprobe"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// runEditionSwitch is the switch the command runs. Tests replace it.
var runEditionSwitch = runLiveEditionSwitch

// newEditionSwitchCmd implements `olivares edition-switch`, the zero-secret root switcher
// invoked by `olivares-edition-switch.service` (triggered by `olivares-edition-switch.path`),
// by `sudo olivares activate`, or directly by an administrator on hosts where the path unit
// is disabled.
func newEditionSwitchCmd() *cobra.Command {
	var (
		fromUnit bool
		dataDir  string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "edition-switch",
		Short:       "Verify local activation credentials and switch or refresh the entitled OS package",
		Long: "edition-switch verifies the signed license and compact channel credential in the service's\n" +
			"data directory against this binary's embedded release key, writes or removes the host's\n" +
			"entitled APT/DNF/Zypper repository configuration, swaps olivares to olivares-business\n" +
			"when needed, and waits for the service to report ready. Must run as root.",
		Example:      "  sudo olivares edition-switch",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir := strings.TrimSpace(dataDir)
			if dir == "" {
				dir = packagedDataDir
			}
			res, err := runEditionSwitch(cmd.Context(), dir, !fromUnit)
			// With no license in effect (removed, or its term ended) the unit has nothing to switch: it did its work, and
			// a failed unit would tell the administrator otherwise. By hand, the missing license stays an error.
			if fromUnit && err != nil && res.Status.Phase == activation.SwitchPhaseIdle {
				err = nil
			}
			if err != nil {
				if errors.Is(err, editionswitch.ErrPermission) {
					return exitcode.New(exitcode.Usage, errors.New("edition-switch must run as root (try: sudo olivares edition-switch)"))
				}
				return err
			}
			if res.Skipped {
				fmt.Fprintln(cmd.ErrOrStderr(), "edition-switch: another switch is already running.")
				return nil
			}
			if res.Status.Message != "" {
				fmt.Fprintln(cmd.OutOrStdout(), res.Status.Message)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fromUnit, "from-unit", false, "invoked by olivares-edition-switch.service")
	_ = cmd.Flags().MarkHidden("from-unit")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory of the service (default /var/lib/olivares)")
	return cmd
}

// detectActivationPackageManager identifies apt, dnf, or zypper on Linux package hosts. Tests replace it.
var detectActivationPackageManager = func() string {
	if pm := detectPackageManager(); pm != "" {
		return pm
	}
	if zypperPresent() {
		return entitledrepo.ManagerZypper
	}
	return ""
}

// zypperPresent says the host has zypper (openSUSE). Tests replace it.
var zypperPresent = func() bool {
	_, err := os.Stat("/usr/bin/zypper")
	return err == nil
}

// isPaidPackageInstalled queries the local package database without touching the network.
func isPaidPackageInstalled(ctx context.Context, manager string) (bool, error) {
	switch manager {
	case entitledrepo.ManagerAPT:
		// #nosec G204 -- fixed dpkg-query invocation checking constant PaidPackage
		out, err := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Status}", editionswitch.PaidPackage).CombinedOutput()
		if err != nil {
			// dpkg-query exits 1 when the package is not installed.
			return false, nil
		}
		return strings.Contains(string(out), "install ok installed"), nil
	case entitledrepo.ManagerDNF, entitledrepo.ManagerZypper:
		// #nosec G204 -- fixed rpm invocation checking constant PaidPackage
		err := exec.CommandContext(ctx, "rpm", "-q", editionswitch.PaidPackage).Run()
		return err == nil, nil
	default:
		return false, nil
	}
}

// readPublicTLSCertNoFollow reads `<dataDir>/public/tls.crt` via descriptor-pinned os.Root
// operations, refusing symlinks at either `public` or `tls.crt` and refusing non-regular files.
func readPublicTLSCertNoFollow(dataDir string) ([]byte, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("dataDir is required")
	}
	dataRoot, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dataRoot.Close() }()

	pubInfo, err := dataRoot.Lstat(activation.PublicSubdir)
	if err != nil {
		return nil, err
	}
	if !pubInfo.IsDir() {
		return nil, fmt.Errorf("%s/%s is not a directory", dataDir, activation.PublicSubdir)
	}
	pubRoot, err := dataRoot.OpenRoot(activation.PublicSubdir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = pubRoot.Close() }()

	crtInfo, err := pubRoot.Lstat("tls.crt")
	if err != nil {
		return nil, err
	}
	if !crtInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s/%s/tls.crt is not a regular file", dataDir, activation.PublicSubdir)
	}
	f, err := pubRoot.Open("tls.crt")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s/%s/tls.crt is not a regular file", dataDir, activation.PublicSubdir)
	}
	const maxCertBytes = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxCertBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCertBytes {
		return nil, fmt.Errorf("%s/%s/tls.crt exceeds %d bytes", dataDir, activation.PublicSubdir, maxCertBytes)
	}
	return data, nil
}

// waitEngineReady polls local /readyz up to 15 minutes (package first-start migrations). A server
// that stands by has started: it answers 503 for as long as another one leads.
func waitEngineReady(ctx context.Context, dataDir string) error {
	waitCtx, cancel := context.WithTimeout(ctx, editionswitch.DefaultReadinessBudget)
	defer cancel()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	publicTLSPath := filepath.Clean(filepath.Join(dataDir, activation.PublicSubdir, "tls.crt"))

	for {
		origin, ca := readyzTarget()
		if origin == "" {
			origin = "https://127.0.0.1:8443"
		}
		var caPEM []byte
		if ca == "" || filepath.Clean(ca) == publicTLSPath {
			ca = ""
			if pemBytes, err := readPublicTLSCertNoFollow(dataDir); err == nil {
				caPEM = pemBytes
			}
		}
		res, err := readyzprobe.Check(waitCtx, readyzprobe.Config{
			Origin:  origin,
			CACert:  ca,
			CAPEM:   caPEM,
			Timeout: 3 * time.Second,
		})
		if err == nil && (res.Outcome == readyzprobe.Ready || res.Standby) {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("engine did not become ready within %s", editionswitch.DefaultReadinessBudget)
		case <-ticker.C:
		}
	}
}

// runLiveEditionSwitch invokes editionswitch.Run with live OS hooks.
func runLiveEditionSwitch(ctx context.Context, dataDir string, allowMissingPublic bool) (editionswitch.Result, error) {
	cfg := editionswitch.Config{
		DataDir:            dataDir,
		RootFS:             "/",
		EnforceRootOwner:   true,
		DetectManager:      detectActivationPackageManager,
		IsPaidInstalled:    isPaidPackageInstalled,
		WaitReady:          waitEngineReady,
		AllowMissingPublic: allowMissingPublic,
		Exec: func(ctx context.Context, name string, args ...string) (string, error) {
			var stderr bytes.Buffer
			// #nosec G204 -- invoked only by editionswitch.Run with fixed package-manager and systemctl argvs
			c := exec.CommandContext(ctx, name, args...)
			c.Stderr = &stderr
			c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C.UTF-8")
			err := c.Run()
			return stderr.String(), err
		},
		Output: func(ctx context.Context, name string, args ...string) (string, string, error) {
			var stdout, stderr bytes.Buffer
			// #nosec G204 -- invoked only by editionswitch.Run with fixed package-manager query argvs
			c := exec.CommandContext(ctx, name, args...)
			c.Stdout = &stdout
			c.Stderr = &stderr
			c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C.UTF-8")
			err := c.Run()
			return stdout.String(), stderr.String(), err
		},
	}
	return editionswitch.Run(ctx, cfg)
}
