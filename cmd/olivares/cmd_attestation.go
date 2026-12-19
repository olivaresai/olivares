// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

// The observability group and the proof of origin of the running binary (every edition; the
// route is an open route of core/api/edition_routes.go). The ingestion health and the traces
// under the same group are Engineer: cmd_observability.go adds them where the
// build carries it, and a build without it refuses them with the edition exit code.

const observabilityNS = "observability"

func newObservabilityCmd() *cobra.Command {
	var flags authClientFlags
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "observability",
		Aliases:     []string{"obs"},
		Short:       "Inspect ingestion health, ledger traces and binary attestation",
		Long: "observability answers three separate questions: is telemetry arriving and under\n" +
			"which standards, what did one correlated trace do, and what is the measured\n" +
			"identity of the running binary.\n\n" +
			"Everything under `traces` is derived from the AUDIT LEDGER rather than from OTel\n" +
			"spans. Durations are the ledger-event window, not span durations, and the span\n" +
			"status is always \"unset\" because the ledger does not store one. The engine\n" +
			"refuses to invent those figures and so does this command.",
		Example: observabilityExample(),
	}
	flags.addPersistent(root)
	addCommands(root,
		withheldFlaggedCommand("observability ingestion-health", &flags),
		withheldFlaggedCommand("observability traces", &flags),
		newObservabilityAttestationCmd(&flags),
		newObservabilitySupplyChainCmd(&flags),
	)
	return root
}

// observabilityExample names only the subcommands this build runs.
func observabilityExample() string {
	var lines []string
	if commandInThisBuild("observability ingestion-health") {
		lines = append(lines, "  olivares observability ingestion-health")
	}
	if commandInThisBuild("observability traces") {
		lines = append(lines, "  olivares observability traces ls --limit 20",
			"  olivares observability traces get 4bf92f3577b34da6a3ce929d0e0e4736")
	}
	return strings.Join(append(lines,
		"  olivares observability attestation -o json",
		"  olivares observability supply-chain -o json",
	), "\n")
}

// ---- attestation -----------------------------------------------------------------

type obsAttestation struct {
	Binary struct {
		Version   string `json:"version"`
		Commit    string `json:"commit"`
		BuildDate string `json:"build_date"`
		GoVersion string `json:"go_version"`
		OS        string `json:"os"`
		Arch      string `json:"arch"`
		// The wire name is fips140, not fips (modules/attestation/dto.go:58).
		FIPS struct {
			Enabled bool   `json:"enabled"`
			Version string `json:"version,omitempty"`
		} `json:"fips140"`
		// SelfSHA256 is the stream hash of the executable the engine is running
		// from. It is OMITTED on error rather than sent empty, so an absent value
		// means "could not be measured", which the note explains.
		SelfSHA256   string `json:"self_sha256,omitempty"`
		SelfHashNote string `json:"self_hash_note,omitempty"`
		Status       string `json:"status"`
	} `json:"binary"`
	CapturedAt string `json:"captured_at"`
}

func newObservabilityAttestationCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "attestation",
		Short:       "Show the measured attestation of the running binary",
		Long: "attestation reports what the engine can MEASURE about itself — version, commit,\n" +
			"build date, Go toolchain, platform and FIPS mode — separately from what is only\n" +
			"DECLARED about its pipeline, and separately again from the measured ABSENCE of\n" +
			"a release signature.\n\n" +
			"The three blocks are kept apart on purpose and this command does not merge\n" +
			"them: use -o json to read the release and pipeline blocks in full, which is\n" +
			"where the distinction between measured and declared is visible.",
		Example: "  olivares observability attestation\n  olivares observability attestation -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: observabilityNS, method: http.MethodGet, path: "/attestation",
			}.do(cmd)
			if err != nil {
				return err
			}
			var a obsAttestation
			if err := res.decode(&a); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				tw := newTabWriter(w)
				fmt.Fprintf(tw, "version\t%s\n", observeCell(a.Binary.Version))
				fmt.Fprintf(tw, "commit\t%s\n", observeCell(a.Binary.Commit))
				fmt.Fprintf(tw, "built\t%s\n", observeCell(a.Binary.BuildDate))
				fmt.Fprintf(tw, "go\t%s\n", observeCell(a.Binary.GoVersion))
				fmt.Fprintf(tw, "platform\t%s/%s\n", observeCell(a.Binary.OS), observeCell(a.Binary.Arch))
				fmt.Fprintf(tw, "fips mode\t%s\n",
					observeBool(a.Binary.FIPS.Enabled, "on "+a.Binary.FIPS.Version, "off"))
				if a.Binary.SelfSHA256 != "" {
					fmt.Fprintf(tw, "self sha256\t%s\n", observeCell(a.Binary.SelfSHA256))
				} else {
					fmt.Fprintf(tw, "self sha256\tNOT MEASURED (%s)\n", observeCell(a.Binary.SelfHashNote))
				}
				fmt.Fprintf(tw, "captured\t%s\n", observeCell(a.CapturedAt))
				if err := tw.Flush(); err != nil {
					return err
				}
				_, err := fmt.Fprintln(w,
					"the release and pipeline blocks (measured absence vs declared provenance) are in -o json")
				return err
			}, observeJSON(res.raw))
		},
	}
}

// ---- supply-chain ---------------------------------------------------------------

type obsSupplyChain struct {
	Binary struct {
		Version    string `json:"version"`
		Commit     string `json:"commit"`
		BuildDate  string `json:"build_date"`
		GoVersion  string `json:"go_version"`
		OS         string `json:"os"`
		Arch       string `json:"arch"`
		SelfSHA256 string `json:"self_sha256,omitempty"`
		FIPS       struct {
			Enabled bool   `json:"enabled"`
			Version string `json:"version,omitempty"`
		} `json:"fips140"`
	} `json:"binary"`
	SBOM struct {
		Available          bool   `json:"available"`
		DependencyCount    int    `json:"dependency_count"`
		ExternalSummedDeps int    `json:"external_summed_deps"`
		DependencySHA256   string `json:"dependency_sha256,omitempty"`
	} `json:"sbom"`
	Advisories struct {
		Status        string `json:"status"`
		Source        string `json:"source,omitempty"`
		AffectedCount int    `json:"affected_count"`
	} `json:"advisories"`
	AISupplyChain *struct {
		SealedModelAIBOMs int64 `json:"sealed_model_aiboms"`
		SealedAgentAIBOMs int64 `json:"sealed_agent_aiboms"`
		GPAIPostures      int64 `json:"gpai_postures"`
		GPAIVerified      int64 `json:"gpai_verified"`
		MCPPinnedTools    int64 `json:"mcp_pinned_tools"`
		MCPDriftedTools   int64 `json:"mcp_drifted_tools"`
	} `json:"ai_supply_chain,omitempty"`
	CapturedAt string `json:"captured_at"`
}

func newObservabilitySupplyChainCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "supply-chain",
		Short:       "Show binary provenance, SBOM digest, advisories and AI supply-chain evidence",
		Long: "supply-chain reports the measured provenance of the running binary, its\n" +
			"embedded Go dependency SBOM digest, and security advisory posture in every\n" +
			"edition. When Olivares AI Business is active, it also includes live summary\n" +
			"counts of sealed AI BOMs, GPAI supplier posture, and MCP tool-pin integrity.",
		Example: "  olivares observability supply-chain\n  olivares observability supply-chain -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: observabilityNS, method: http.MethodGet, path: "/supply-chain",
			}.do(cmd)
			if err != nil {
				return err
			}
			var sc obsSupplyChain
			if err := res.decode(&sc); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				tw := newTabWriter(w)
				fmt.Fprintf(tw, "version\t%s\n", observeCell(sc.Binary.Version))
				fmt.Fprintf(tw, "commit\t%s\n", observeCell(sc.Binary.Commit))
				fmt.Fprintf(tw, "platform\t%s/%s\n", observeCell(sc.Binary.OS), observeCell(sc.Binary.Arch))
				fmt.Fprintf(tw, "fips mode\t%s\n",
					observeBool(sc.Binary.FIPS.Enabled, "on "+sc.Binary.FIPS.Version, "off"))
				if sc.Binary.SelfSHA256 != "" {
					fmt.Fprintf(tw, "self sha256\t%s\n", observeCell(sc.Binary.SelfSHA256))
				}
				if sc.SBOM.Available {
					fmt.Fprintf(tw, "sbom deps\t%d (%d summed)\n", sc.SBOM.DependencyCount, sc.SBOM.ExternalSummedDeps)
					fmt.Fprintf(tw, "sbom sha256\t%s\n", observeCell(sc.SBOM.DependencySHA256))
				} else {
					fmt.Fprintf(tw, "sbom\tunavailable\n")
				}
				fmt.Fprintf(tw, "advisories\t%s\n", observeCell(sc.Advisories.Status))
				if sc.AISupplyChain != nil {
					fmt.Fprintf(tw, "sealed model aiboms\t%d\n", sc.AISupplyChain.SealedModelAIBOMs)
					fmt.Fprintf(tw, "sealed agent aiboms\t%d\n", sc.AISupplyChain.SealedAgentAIBOMs)
					fmt.Fprintf(tw, "gpai postures\t%d (%d verified)\n", sc.AISupplyChain.GPAIPostures, sc.AISupplyChain.GPAIVerified)
					fmt.Fprintf(tw, "mcp pinned tools\t%d (%d drifted)\n", sc.AISupplyChain.MCPPinnedTools, sc.AISupplyChain.MCPDriftedTools)
				}
				fmt.Fprintf(tw, "captured\t%s\n", observeCell(sc.CapturedAt))
				return tw.Flush()
			}, observeJSON(res.raw))
		},
	}
}
