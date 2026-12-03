// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/release"
)

// cmd_release_install_trust.go is the installation's side of the installed evidence
// contract (scripts/release/installed-evidence/CONTRACT.md, «Installation trust»):
// `olivares release install-trust` takes the signed release receipt the producer sealed
// and the pin selected for this installation and hands them to core/release, which checks
// them with the OTA key this binary embeds, exactly as the supply-chain read will, before
// it places them under the root-owned /etc/olivares/trust.

// maxTrustFile bounds each of the three files read into memory.
const maxTrustFile = 1 << 20

type installTrustOptions struct {
	receipt, signature, pin string
}

type installTrustResult struct {
	Dir                     string                   `json:"dir"`
	Release                 release.InstalledRelease `json:"release"`
	SignerSPKISHA256        string                   `json:"signer_spki_sha256"`
	CandidateManifestSHA256 string                   `json:"candidate_manifest_sha256,omitempty"`
	Replaced                bool                     `json:"replaced"`
}

func newReleaseInstallTrustCmd() *cobra.Command {
	o := &installTrustOptions{}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "install-trust",
		Short:       "Install the installation's signed release receipt and its pin under " + installTrustDir,
		Long: "install-trust provisions the installation's trust for the supply chain read: the signed\n" +
			"release receipt (installed-release.json and installed-release.sig) that the candidate's\n" +
			"producer sealed, and the pin (installed-release.pin.json) that names the release this\n" +
			"installation was given, selected independently of the receipt.\n\n" +
			"The receipt's signature must verify under the OTA key this binary embeds, and the\n" +
			"receipt and the pin must name the same release, signer and candidate manifest. Only\n" +
			"then are the three files placed under " + installTrustDir + ", owned by root, in one\n" +
			"rename that also replaces a trust installed before. Anything else changes nothing.\n" +
			"In a container " + installTrustDir + " is the trust volume's mount point, which no\n" +
			"rename moves: the files are staged inside it and renamed into it one by one.\n" +
			"Run it as root, after the packages and the evidence overlay are installed.",
		Example: "  sudo olivares release install-trust --receipt transaction/installed-release.json \\\n" +
			"    --signature transaction/installed-release.sig --pin installed-release.pin.json",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runReleaseInstallTrust(cmd, o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.receipt, "receipt", "", "the signed release receipt, installed-release.json (required)")
	f.StringVar(&o.signature, "signature", "", "its detached signature, installed-release.sig (required)")
	f.StringVar(&o.pin, "pin", "", "the pin selected for this installation, installed-release.pin.json (required)")
	return cmd
}

func runReleaseInstallTrust(cmd *cobra.Command, o *installTrustOptions) error {
	paths := []struct{ flag, path string }{{"--receipt", o.receipt}, {"--signature", o.signature}, {"--pin", o.pin}}
	for _, p := range paths {
		if strings.TrimSpace(p.path) == "" {
			return fmt.Errorf("%s is required", p.flag)
		}
	}
	// The trust is root's: a caller that is not root is refused before anything is read, so
	// it never belongs to another user.
	if os.Geteuid() != 0 {
		return fmt.Errorf("the installation's trust is owned by root: run install-trust as root (nothing was changed in %s)", installTrustDir)
	}
	files := make([][]byte, len(paths))
	for i, p := range paths {
		b, err := readTrustSource(p.path)
		if err != nil {
			return fmt.Errorf("read %s: %w (nothing was changed in %s)", p.path, err, installTrustDir)
		}
		files[i] = b
	}
	trust, replaced, err := release.InstallReleaseTrust(installTrustDir, files[0], files[1], files[2], release.EmbeddedKey(),
		func(path string) error { return os.Lchown(path, 0, 0) })
	if err != nil {
		return fmt.Errorf("%w (nothing was changed in %s)", err, installTrustDir)
	}
	res := installTrustResult{Dir: installTrustDir, Release: trust.Release, SignerSPKISHA256: trust.SignerSPKI,
		CandidateManifestSHA256: trust.CandidateManifestSHA256, Replaced: replaced}
	return renderOut(cmd, func(w io.Writer) error {
		r := trust.Release
		_, werr := fmt.Fprintf(w, "installed the trust of Olivares AI %s %s (%s, %s channel) in %s, signer %s\n",
			r.Edition, r.Version, r.Platform, r.Channel, installTrustDir, trust.SignerSPKI)
		return werr
	}, res)
}

// readTrustSource reads one input: a regular file, not followed through a symbolic link,
// at most maxTrustFile bytes.
func readTrustSource(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTrustFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxTrustFile {
		return nil, fmt.Errorf("larger than %d bytes", maxTrustFile)
	}
	return b, nil
}
