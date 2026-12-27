// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/envconfig"
)

type zstdReadCloser struct {
	*zstd.Decoder
}

func (z zstdReadCloser) Close() error {
	z.Decoder.Close()
	return nil
}

func init() {
	// Register native zstd decompression so core/airgap supports .tar.zst kits
	// without adding external compression dependencies to core/go.mod.
	airgap.RegisterZstdDecompressor(func(r io.Reader) (io.ReadCloser, error) {
		dec, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20), zstd.WithDecoderMaxWindow(64<<20))
		if err != nil {
			return nil, err
		}
		return zstdReadCloser{Decoder: dec}, nil
	})
}

// Enterprise overlay hooks for air-gap kit lifecycle verbs. When nil (in
// Community or Business builds, or before the Enterprise overlay wires them),
// each verb refuses with exit code 9 naming Olivares AI Enterprise.
var (
	airgapBundleCmdFn func() *cobra.Command
	airgapImportCmdFn func() *cobra.Command
	airgapMirrorCmdFn func() *cobra.Command
	airgapLeaseCmdFn  func() *cobra.Command
)

// newAirgapCmd builds the top-level `olivares airgap` command group.
// `verify` and `status` work in every edition; `bundle`, `import`, `mirror`,
// and `lease` require Olivares AI Enterprise.
func newAirgapCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "airgap",
		Short:       "Offline Air-Gap Kit v1 verification, status, and lifecycle",
		Long: "airgap manages turnkey Air-Gap Kit v1 bundles for disconnected deployments.\n\n" +
			"`verify` and `status` work offline in every edition without touching the network\n" +
			"or mutating host state. `bundle`, `import`, `mirror`, and `lease` require\n" +
			"Olivares AI Enterprise.",
		Example: "  olivares airgap verify --bundle ./olivares-airgap-1.1.0-ent.tar.zst -o json\n" +
			"  olivares airgap status -o json",
	}
	bundleCmd := defaultAirgapBundleStubCmd
	if airgapBundleCmdFn != nil {
		bundleCmd = airgapBundleCmdFn
	}
	importCmd := defaultAirgapImportStubCmd
	if airgapImportCmdFn != nil {
		importCmd = airgapImportCmdFn
	}
	mirrorCmd := defaultAirgapMirrorStubCmd
	if airgapMirrorCmdFn != nil {
		mirrorCmd = airgapMirrorCmdFn
	}
	leaseCmd := defaultAirgapLeaseStubCmd
	if airgapLeaseCmdFn != nil {
		leaseCmd = airgapLeaseCmdFn
	}
	cmd.AddCommand(
		newAirgapVerifyCmd(),
		newAirgapStatusCmd(),
		bundleCmd(),
		importCmd(),
		mirrorCmd(),
		leaseCmd(),
	)
	return cmd
}

func newAirgapVerifyCmd() *cobra.Command {
	var (
		bundlePath       string
		pubkeyFlag       string
		cosignPubkeyPath string
		requireFIPS      bool
		requireSTIG      bool
		requireTools     bool
		nowStr           string
		installedVersion string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "verify",
		Short:       "Verify an Air-Gap Kit v1 offline without mutating host state",
		Long: "verify performs fail-closed offline cryptographic verification of an Air-Gap Kit v1\n" +
			"(directory, .tar.zst, .tar.gz, or .tar): Ed25519 manifest and checksums signatures,\n" +
			"anti-freeze expiry, full-tree SHA-256 coverage, OTA manifest cross-check, secondary\n" +
			"trust roots, OS packages, AI tool archives, and supply-chain documents.",
		Example: "  olivares airgap verify --bundle ./olivares-airgap-1.1.0-ent.tar.zst -o json\n" +
			"  olivares airgap verify --bundle ./kit --pubkey @ota.pub --require-fips --require-tools",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pub, _, err := resolveReleaseKey(pubkeyFlag)
			if err != nil {
				return err
			}
			opts := airgap.VerifyOptions{
				PubKey:           pub,
				CosignPubKeyPath: cosignPubkeyPath,
				RequireFIPS:      requireFIPS,
				RequireSTIG:      requireSTIG,
				RequireTools:     requireTools,
				InstalledVersion: strings.TrimSpace(installedVersion),
			}
			if strings.TrimSpace(nowStr) != "" {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(nowStr))
				if err != nil {
					return exitcode.New(exitcode.Usage, fmt.Errorf("invalid --now timestamp %q (want RFC3339): %w", nowStr, err))
				}
				opts.Now = func() time.Time { return parsed.UTC() }
			}
			res, err := airgap.VerifyKit(cmd.Context(), bundlePath, opts)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Air-Gap Kit v1 verified: OK\n")
			_, _ = fmt.Fprintf(out, "  kit_id:        %s\n", res.KitID)
			_, _ = fmt.Fprintf(out, "  version:       %s (%s, %s)\n", res.Version, res.Edition, res.Channel)
			_, _ = fmt.Fprintf(out, "  expires_at:    %s\n", res.ExpiresAt.UTC().Format(time.RFC3339))
			_, _ = fmt.Fprintf(out, "  files:         %d verified\n", res.FilesVerified)
			_, _ = fmt.Fprintf(out, "  components:    ota=%t packages=%d oci_images=%d (fips=%t stig=%t) chart=%t tools=%d supply_chain=%d\n",
				res.OTAVerified, res.PackagesCount, res.OCIImagesCount, res.HasFIPS, res.HasSTIG, res.ChartVerified, res.ToolsCount, res.SupplyChainCount)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&bundlePath, "bundle", "", "path to Air-Gap Kit v1 (.tar.zst, .tar.gz, .tar, or directory)")
	f.StringVar(&pubkeyFlag, "pubkey", "", "Ed25519 OTA public key (base64 or @file; default: embedded OTA key)")
	f.StringVar(&cosignPubkeyPath, "cosign-pubkey", "", "optional external cosign public key file")
	f.BoolVar(&requireFIPS, "require-fips", false, "fail unless the kit contains a FIPS OCI image variant")
	f.BoolVar(&requireSTIG, "require-stig", false, "fail unless the kit contains a STIG OCI image variant")
	f.BoolVar(&requireTools, "require-tools", false, "fail unless the kit contains verified AI tool tarballs")
	f.StringVar(&nowStr, "now", "", "override UTC verification clock (RFC3339)")
	f.StringVar(&installedVersion, "installed-version", "", "optional installed version to check against kit min_version")
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}

type airgapStatusReport struct {
	AirgapMode         bool     `json:"airgap_mode"`
	AllowCIDRs         []string `json:"allow_cidrs,omitempty"`
	AllowCIDRsError    string   `json:"allow_cidrs_error,omitempty"`
	EgressBlockedTotal int64    `json:"egress_blocked_total"`
	DataDir            string   `json:"data_dir"`
	LocalRepoStatePath string   `json:"local_repo_state_path"`
	LocalRepoPresent   bool     `json:"local_repo_present"`
	ToolMirrorPath     string   `json:"tool_mirror_path"`
	ToolMirrorPresent  bool     `json:"tool_mirror_present"`
	CRLPath            string   `json:"crl_path"`
	CRLPresent         bool     `json:"crl_present"`
}

func newAirgapStatusCmd() *cobra.Command {
	var dataDir string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "status",
		Short:       "Report air-gap mode, zero-egress fence, and local mirror status",
		Long: "status reports whether air-gap mode is active, configured local/LAN CIDR\n" +
			"allowlists, blocked outbound dial counts, and the presence of staged local\n" +
			"package repositories, AI tool mirrors, and offline CRL snapshots.",
		Example:      "  olivares airgap status\n  olivares airgap status -o json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir := strings.TrimSpace(dataDir)
			if dir == "" {
				dir = strings.TrimSpace(envconfig.Get("OLIVARES_DATA_DIR"))
			}
			if dir == "" {
				dir = "/var/lib/olivares"
			}
			cidrs, cidrsErr := airgap.AllowCIDRsFrom(envconfig.Get)
			cidrStrings := make([]string, 0, len(cidrs))
			for _, c := range cidrs {
				cidrStrings = append(cidrStrings, c.String())
			}
			repoState := filepath.Join(dir, "airgap", "repo", "state.json")
			if filepath.Clean(dir) == "/var/lib/olivares" {
				repoState = "/var/lib/olivares-airgap/repo/state.json"
			}
			toolMirror := filepath.Join(dir, "airgap", "tools", "tools-index.v1.json")
			crlPath := filepath.Join(dir, "license-crl.json")

			rep := airgapStatusReport{
				AirgapMode:         airgap.EnabledFrom(envconfig.Get) || airgap.Active(),
				AllowCIDRs:         cidrStrings,
				EgressBlockedTotal: airgap.TotalEgressBlocked(),
				DataDir:            dir,
				LocalRepoStatePath: repoState,
				LocalRepoPresent:   fileExistsRegular(repoState),
				ToolMirrorPath:     toolMirror,
				ToolMirrorPresent:  fileExistsRegular(toolMirror),
				CRLPath:            crlPath,
				CRLPresent:         fileExistsRegular(crlPath),
			}
			if cidrsErr != nil {
				rep.AllowCIDRsError = cidrsErr.Error()
			}
			if outputIsJSON(cmd) {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(rep)
			}
			out := cmd.OutOrStdout()
			modeText := "disabled"
			if rep.AirgapMode {
				modeText = "enabled (zero-egress fence active)"
			}
			_, _ = fmt.Fprintf(out, "Air-Gap Mode:        %s\n", modeText)
			if len(rep.AllowCIDRs) > 0 {
				_, _ = fmt.Fprintf(out, "Allowed CIDRs:       %s\n", strings.Join(rep.AllowCIDRs, ", "))
			}
			if rep.AllowCIDRsError != "" {
				_, _ = fmt.Fprintf(out, "Allowed CIDRs Error: %s\n", rep.AllowCIDRsError)
			}
			_, _ = fmt.Fprintf(out, "Egress Blocked:      %d\n", rep.EgressBlockedTotal)
			_, _ = fmt.Fprintf(out, "Local Repo State:    %s (present=%t)\n", rep.LocalRepoStatePath, rep.LocalRepoPresent)
			_, _ = fmt.Fprintf(out, "Local Tool Mirror:   %s (present=%t)\n", rep.ToolMirrorPath, rep.ToolMirrorPresent)
			_, _ = fmt.Fprintf(out, "Offline CRL:         %s (present=%t)\n", rep.CRLPath, rep.CRLPresent)
			return nil
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "service data directory (default $OLIVARES_DATA_DIR or /var/lib/olivares)")
	return cmd
}

func fileExistsRegular(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !errors.Is(err, os.ErrNotExist) && fi.Mode().IsRegular()
}

func refuseAirgapEnterprise(verb string) error {
	return sentence(exitcode.Edition, "Air-gap kit %s requires Olivares AI Enterprise: %s. Use `olivares airgap verify` to inspect a kit offline.", verb, pricingURL)
}

func defaultAirgapBundleStubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "bundle",
		Short:       "Assemble and sign an Air-Gap Kit v1 (requires Olivares AI Enterprise)",
		Long: "Assemble and sign a turnkey Air-Gap Kit v1 archive or directory containing OTA\n" +
			"artifacts, OS packages, OCI images, Helm charts, pinned AI tool tarballs, and\n" +
			"signed checksums for disconnected deployments.\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement; use `olivares airgap verify`\n" +
			"to verify an existing kit offline.",
		Example: "  olivares airgap bundle --version 1.1.0 --set airgap-v1 --channel stable --ota-dir ./ota --packages-dir ./pkgs --sign-key @ota.key --out ./olivares-airgap-1.1.0.tar.zst\n" +
			"  olivares airgap bundle --version 1.1.0 --set airgap-v1 --ota-dir ./ota --image registry.example.com/olivares:1.1.0 --chart ./olivares-1.1.0.tgz --sign-key @ota.key --out ./kit",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("bundle") },
	}
	f := cmd.Flags()
	f.String("version", "", "release version (X.Y.Z)")
	f.String("min-version", "", "minimum installed version for anti-rollback")
	f.String("set", "", "entitled set slug")
	f.String("channel", "stable", "release channel (stable, security, lts)")
	f.String("edition", "enterprise", "kit edition (enterprise, business, community)")
	f.String("out", "", "output kit path (.tar.zst, .tar.gz, or directory)")
	f.Bool("force", false, "replace existing non-empty --out")
	f.String("ota-dir", "", "local OTA artifacts directory")
	f.String("packages-dir", "", "local RPM/DEB packages directory")
	f.String("rpm-dir", "", "local RPM repository directory (repodata/repomd.xml + *.rpm)")
	f.String("deb-dir", "", "local DEB repository directory (Release + *.deb)")
	f.StringArray("image", nil, "standard OCI image reference (repeatable)")
	f.StringArray("fips-image", nil, "FIPS OCI image reference (repeatable)")
	f.StringArray("stig-image", nil, "STIG OCI image reference (repeatable)")
	f.StringArray("collector-image", nil, "collector OCI image reference (repeatable)")
	f.String("chart", "", "Helm chart path or .tgz")
	f.String("chart-sig", "", "detached cosign signature for Helm chart (default <chart>.sig)")
	f.String("chart-prov", "", "optional Helm GPG provenance file (.prov)")
	f.String("tools-dir", "", "pinned AI tool tarballs directory")
	f.String("sbom-dir", "", "SBOM artifacts directory")
	f.String("vex-dir", "", "OpenVEX artifacts directory")
	f.String("provenance-dir", "", "SLSA provenance artifacts directory")
	f.String("sign-key", "", "Ed25519 OTA signing key (base64 or @file)")
	f.String("cosign-pubkey", "", "cosign public key file to bind in trust/cosign.pub")
	f.String("rpm-gpg", "", "RPM repository GPG public key file to bind in trust/rpm-gpg.asc")
	f.String("apt-gpg", "", "APT repository GPG public key file to bind in trust/apt-gpg.asc")
	f.Duration("expires-in", 2160*time.Hour, "anti-freeze kit expiry window")
	f.StringArray("revoke-serial", nil, "license serial to revoke in offline CRL (repeatable)")
	f.StringArray("revoke-holder", nil, "license holder to revoke in offline CRL (repeatable)")
	f.Int64("license-key-epoch", 0, "minimum accepted license key epoch")
	return cmd
}

func defaultAirgapImportStubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "import",
		Short:       "Verify and stage an Air-Gap Kit v1 on an air-gapped host (requires Olivares AI Enterprise)",
		Long: "Verify an Air-Gap Kit v1 offline and stage its local package repository, AI tool\n" +
			"mirror, and upgrade artifacts on an air-gapped host, with optional binary upgrade\n" +
			"(--apply) or offline edition switch (--switch-edition).\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement; use `olivares airgap verify`\n" +
			"to inspect a kit offline.",
		Example: "  olivares airgap import --bundle ./olivares-airgap-1.1.0.tar.zst --dry-run\n" +
			"  olivares airgap import --bundle ./olivares-airgap-1.1.0.tar.zst --data-dir /var/lib/olivares --apply --yes",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("import") },
	}
	f := cmd.Flags()
	f.String("bundle", "", "path to Air-Gap Kit v1")
	f.String("data-dir", "", "service data directory")
	f.String("repo-dir", "", "root-owned local package repository directory")
	f.String("pubkey", "", "Ed25519 OTA public key (base64 or @file)")
	f.String("cosign-pubkey", "", "optional external cosign public key file")
	f.String("license", "", "path to local offline Olivares AI Enterprise license.key")
	f.String("installed-version", "", "optional installed version to check against kit min_version")
	f.Bool("require-fips", false, "fail unless the kit contains a FIPS OCI image variant")
	f.Bool("require-stig", false, "fail unless the kit contains a STIG OCI image variant")
	f.Bool("require-tools", false, "fail unless the kit contains verified AI tool tarballs")
	f.Bool("allow-downgrade", false, "permit importing a kit older than installed-kit.json")
	f.Bool("apply", false, "apply binary upgrade after staging")
	f.Bool("switch-edition", false, "run offline Server edition switch after staging")
	f.Bool("dry-run", false, "verify and plan without mutating host state")
	f.Bool("yes", false, "skip confirmation prompt")
	return cmd
}

func defaultAirgapMirrorStubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "mirror",
		Short:       "Verify and load OCI images and Helm chart into a private registry (requires Olivares AI Enterprise)",
		Long: "Verify an Air-Gap Kit v1 and push its OCI container images and Helm chart into a\n" +
			"private OCI registry reachable from a disconnected environment.\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement; use `olivares airgap verify`\n" +
			"to inspect a kit offline.",
		Example: "  olivares airgap mirror --bundle ./olivares-airgap-1.1.0.tar.zst --registry registry.internal:5000/olivares\n" +
			"  olivares airgap mirror --bundle ./kit --registry registry.internal:5000/olivares --pubkey @ota.pub --cosign-pubkey ./cosign.pub",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("mirror") },
	}
	f := cmd.Flags()
	f.String("bundle", "", "path to Air-Gap Kit v1")
	f.String("registry", "", "target private OCI registry host[:port][/prefix]")
	f.Bool("insecure", false, "allow plain HTTP or self-signed TLS on the private registry")
	f.String("pubkey", "", "Ed25519 OTA public key (base64 or @file)")
	f.String("cosign-pubkey", "", "optional external cosign public key file")
	f.String("values-out", "", "optional path to write install-by-digest Helm values YAML")
	f.Bool("require-fips", false, "fail unless the kit contains a FIPS OCI image variant")
	f.Bool("require-stig", false, "fail unless the kit contains a STIG OCI image variant")
	return cmd
}

func defaultAirgapLeaseStubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "lease",
		Short:       "Manage hardware-anchored offline leases (requires Olivares AI Enterprise)",
		Long: "Manage hardware-anchored offline leases for disconnected Olivares AI Enterprise\n" +
			"hosts, including generating lease challenges (`request`), installing signed\n" +
			"leases (`install`), and inspecting active lease state (`status`).\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement.",
		Example: "  olivares airgap lease request --anchor auto --out ./lease-challenge.json\n" +
			"  olivares airgap lease install --lease ./signed-lease.json\n" +
			"  olivares airgap lease status",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("lease") },
	}
	reqCmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "request",
		Short:       "Generate an external-anchored offline lease challenge (requires Olivares AI Enterprise)",
		Long: "Generate an offline lease challenge JSON bound to a host anchor (TPM 2.0 NV\n" +
			"monotonic counter, PKCS#11 HSM key, or courier counter) to request a signed\n" +
			"offline lease.\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement.",
		Example: "  olivares airgap lease request --anchor auto --validity 2160h --out ./lease-challenge.json\n" +
			"  olivares airgap lease request --anchor tpm2_nv --tpm-device /dev/tpmrm0 --tpm-nv-index 0x01500001 --out -",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("lease request") },
	}
	rf := reqCmd.Flags()
	rf.String("data-dir", "", "Olivares data directory")
	rf.String("anchor", "auto", "anchor type: auto | tpm2_nv | pkcs11_hsm | courier_counter")
	rf.String("tpm-device", "/dev/tpmrm0", "TPM 2.0 resource manager device path")
	rf.String("tpm-nv-index", "", "TPM 2.0 NV monotonic counter index")
	rf.String("tpm-ak-handle", "", "TPM 2.0 persistent Attestation Key handle")
	rf.String("pkcs11-socket", "", "Unix socket path for the PKCS#11 HSM agent")
	rf.String("pkcs11-key-id", "", "Key identifier inside the PKCS#11 HSM")
	rf.Duration("validity", 90*24*time.Hour, "requested offline lease validity")
	rf.String("out", "-", "output path for the challenge JSON")

	instCmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "install",
		Short:       "Verify and install a signed Olivares AI Enterprise offline lease (requires Olivares AI Enterprise)",
		Long: "Verify the signature and anchor binding of a signed Olivares AI Enterprise\n" +
			"offline lease file (or stdin with `--lease -`) and install it into the local\n" +
			"data directory.\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement.",
		Example: "  olivares airgap lease install --lease ./signed-lease.json --data-dir /var/lib/olivares\n" +
			"  olivares airgap lease install --lease - --tpm-device /dev/tpmrm0 --tpm-nv-index 0x01500001",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("lease install") },
	}
	inf := instCmd.Flags()
	inf.String("data-dir", "", "Olivares data directory")
	inf.String("lease", "", "path to signed offline lease file ('-' for stdin)")
	inf.String("file", "", "alias for --lease: path to signed offline lease file ('-' for stdin)")
	inf.String("tpm-device", "/dev/tpmrm0", "TPM 2.0 resource manager device path")
	inf.String("tpm-nv-index", "", "TPM 2.0 NV monotonic counter index")
	inf.String("tpm-ak-handle", "", "TPM 2.0 persistent Attestation Key handle")
	inf.String("pkcs11-socket", "", "Unix socket path for the PKCS#11 HSM agent")
	inf.String("pkcs11-key-id", "", "Key identifier inside the PKCS#11 HSM")
	inf.Bool("allow-software-anchor", false, "permit courier_counter anchor when authorized by contract")

	statusCmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "status",
		Short:       "Inspect offline lease status (requires Olivares AI Enterprise)",
		Long: "Inspect the currently installed offline lease, its anchor binding, and remaining\n" +
			"validity window in the service data directory.\n\n" +
			"This command requires an Olivares AI Enterprise contract. In Community, running\n" +
			"it exits with code 9 and explains the requirement.",
		Example: "  olivares airgap lease status\n" +
			"  olivares airgap lease status --data-dir /var/lib/olivares -o json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return refuseAirgapEnterprise("lease status") },
	}
	sf := statusCmd.Flags()
	sf.String("data-dir", "", "Olivares data directory")
	sf.String("tpm-device", "", "override TPM 2.0 device path or TCTI spec")
	sf.String("tpm-nv-index", "", "override TPM 2.0 NV monotonic counter index")
	sf.String("tpm-ak-handle", "", "override TPM 2.0 persistent Attestation Key handle")
	sf.String("pkcs11-socket", "", "override PKCS#11 HSM agent Unix socket path")
	sf.String("pkcs11-key-id", "", "override PKCS#11 HSM key identifier")

	cmd.AddCommand(reqCmd, instCmd, statusCmd)
	return cmd
}
