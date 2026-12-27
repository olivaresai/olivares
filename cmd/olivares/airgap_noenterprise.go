// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/audit"
)

// newDDILCmd is the Community build's `olivares ddil`. Transfer between disconnected
// sites is Business and this build links none of it (cmd_ddil.go and
// cmd_ddil_import.go are the licensed build's). The group and its four verbs keep their
// names, help, flags and usage rules, so `--help`, the CLI reference and a script's
// usage errors are the same in every build; every verb refuses with the sentence other
// paid verbs give, "DDIL air-gap transfer is part of Olivares AI Business: <url>", exit code 9.
func newDDILCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ddil",
		Short:       "Air-gap DDIL bundles: export, verify and import governance state across a disconnected gap",
		Long: "ddil moves governance state across a gap no network crosses: export signs a\n" +
			"bundle on the connected side, a courier carries it, and import verifies,\n" +
			"reconciles and applies it on the disconnected side.\n\n" +
			"verify is the same check as import's first phase without applying anything, so\n" +
			"a bundle can be inspected before it is trusted. Every stage is fail-closed: an\n" +
			"unverifiable bundle is never partially applied.",
		Example: "  olivares ddil keygen --out ddil-private.b64 > ddil-public.b64\n" +
			"  olivares ddil verify --bundle transfer.ddil --pubkey @ddil-public.b64 -o json\n" +
			"  olivares ddil import --bundle transfer.ddil --pubkey @ddil-public.b64 \\\n" +
			"    --tenant t_abc123 --audit-out /srv/ddil/audit",
		// This build links no air-gap transfer: every verb refuses before cobra checks the
		// required flags or any file is touched, and installEditionAnswers words the
		// refusal. The bare group keeps printing its help. An unknown flag or a stray
		// argument is still a usage error (exit code 2).
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if !isGroupStub(cmd) {
				return notInEdition()
			}
			return nil
		},
	}
	cmd.AddCommand(newDDILExportCmd(), newDDILVerifyCmd(), newDDILImportCmd(), newDDILKeygenCmd())
	return cmd
}

// refuseDDILVerb is every verb's run: the group's edition check refuses first, so this
// answers only a caller that bypasses it.
func refuseDDILVerb(*cobra.Command, []string) error { return notInEdition() }

func newDDILExportCmd() *cobra.Command {
	var (
		dataDir, engineName, dsn string
		tenant, out, signKey     string
		fromSeq                  int64
		segmentEvents            int
		evidenceSpecs            []string
		maxStaleness, expires    time.Duration
		notes                    string
		noPolicy                 bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "export",
		Short:       "Assemble and sign a DDIL bundle from the local governance store",
		Long: "export assembles one tenant's audit segments, active policy snapshot and optional evidence\n" +
			"into a signed courier bundle for transfer across a disconnected or air-gapped boundary.",
		Example: `  olivares ddil export --tenant t_abc123 --out transfer.ddil \
    --sign-key @ddil-private.b64 --evidence assessment=./assessment.pdf --expires 168h`,
		Args: cobra.NoArgs,
		RunE: refuseDDILVerb,
	}
	addStoreFlags(cmd, &dataDir, &engineName, &dsn)
	cmd.Flags().StringVar(&tenant, "tenant", "", "tenant id to export (default $OLIVARES_TENANT)")
	cmd.Flags().StringVar(&out, "out", "", "output DDIL bundle file")
	cmd.Flags().StringVar(&signKey, "sign-key", "", "Ed25519 private key (base64 key/seed, or @file)")
	cmd.Flags().Int64Var(&fromSeq, "from-seq", 1, "first ledger sequence number to include")
	cmd.Flags().IntVar(&segmentEvents, "segment-events", audit.DefaultSegmentEvents, "maximum events per audit segment")
	cmd.Flags().StringArrayVar(&evidenceSpecs, "evidence", nil, "evidence file as name=path (repeatable)")
	cmd.Flags().DurationVar(&maxStaleness, "max-staleness", 0, "per-tenant policy freshness bound carried with the snapshot")
	cmd.Flags().DurationVar(&expires, "expires", 0, "bundle lifetime from creation (zero means no expiry)")
	cmd.Flags().StringVar(&notes, "notes", "", "optional bundle notes")
	cmd.Flags().BoolVar(&noPolicy, "no-policy", false, "omit the active policy snapshot plane")
	_ = cmd.MarkFlagRequired("out")
	_ = cmd.MarkFlagRequired("sign-key")
	return cmd
}

func newDDILVerifyCmd() *cobra.Command {
	var bundle, pubkey string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "verify",
		Short:       "Verify and inspect a DDIL courier bundle without applying it",
		Long: "verify authenticates a DDIL courier bundle with the pinned transport public key and\n" +
			"reports its tenant, expiry, policy snapshot, audit segments and evidence without applying it.",
		Example:      "  olivares ddil verify --bundle transfer.ddil --pubkey @ddil-public.b64 -o json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         refuseDDILVerb,
	}
	cmd.Flags().StringVar(&bundle, "bundle", "", "DDIL courier bundle file")
	cmd.Flags().StringVar(&pubkey, "pubkey", "", "pinned raw Ed25519 public key (base64, or @file)")
	addDeprecatedJSONFlag(cmd)
	_ = cmd.MarkFlagRequired("bundle")
	_ = cmd.MarkFlagRequired("pubkey")
	return cmd
}

func newDDILImportCmd() *cobra.Command {
	var dataDir, engineName, dsn string
	var bundle, pubkey, tenant, sourceTenant, auditOut, evidenceOut string
	var eventPubkeys, checkpointPubkeys []string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "import",
		Short:       "Verify, reconcile and apply a DDIL courier bundle fail-closed",
		Long: "import verifies a DDIL courier bundle, rejects tenant or audit-sequence mismatches,\n" +
			"stages carried audit segments, extracts evidence read-only and adopts a newer signed policy snapshot.\n\n" +
			"A server that was installed on its own has an organization with its own id. To give that\n" +
			"organization the policy of another one, name both: --tenant is the one of this server and\n" +
			"--source-tenant the one that exported the bundle. The audit segments keep the id they were\n" +
			"written with. Rules reach the workspaces and agent groups that have the same slug here;\n" +
			"the report lists the names this organization does not have.",
		Example: `  olivares ddil import --bundle transfer.ddil --pubkey @ddil-public.b64 \
    --tenant t_abc123 --audit-out /srv/ddil/audit --evidence-out /srv/ddil/evidence
  olivares ddil import --bundle transfer.ddil --pubkey @ddil-public.b64 \
    --tenant t_def456 --source-tenant t_abc123 --audit-out /srv/ddil/audit`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         refuseDDILVerb,
	}
	addStoreFlags(cmd, &dataDir, &engineName, &dsn)
	cmd.Flags().StringVar(&bundle, "bundle", "", "DDIL courier bundle file")
	cmd.Flags().StringVar(&pubkey, "pubkey", "", "pinned raw Ed25519 bundle public key (base64, or @file)")
	cmd.Flags().StringVar(&tenant, "tenant", "", "tenant that is allowed to receive the bundle (default $OLIVARES_TENANT)")
	cmd.Flags().StringVar(&sourceTenant, "source-tenant", "", "tenant that exported the bundle, when it is another one than --tenant")
	cmd.Flags().StringVar(&auditOut, "audit-out", "", "local WORM archive directory for carried audit segments")
	cmd.Flags().StringVar(&evidenceOut, "evidence-out", "", "directory under which carried evidence is extracted read-only")
	cmd.Flags().StringArrayVar(&eventPubkeys, "event-pubkey", nil, "per-event Ed25519 public key pin for staged archive verification (repeatable), optionally epoch-FENCED as \"<base64>@<last_seq>\" or \"<base64>@<lo>:<hi>\"; a bare key is the current generation (pin every retired generation with its boundary to fence it)")
	cmd.Flags().StringArrayVar(&checkpointPubkeys, "checkpoint-pubkey", nil, "checkpoint public key pin for staged archive verification (repeatable; raw Ed25519 or <alg>:<base64 DER SPKI>)")
	addDeprecatedJSONFlag(cmd)
	_ = cmd.MarkFlagRequired("bundle")
	_ = cmd.MarkFlagRequired("pubkey")
	return cmd
}

func newDDILKeygenCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "keygen",
		Short:       "Generate an Ed25519 DDIL transport keypair",
		Long: strings.TrimSpace(`
Generate a dedicated Ed25519 transport keypair for DDIL bundles. The private key signs
bundles through --sign-key on export; the receiving node pins its PUBLIC half through
--pubkey on import or verify. This is deliberately not the ledger or release key.`),
		Example: "  olivares ddil keygen --out ddil-private.b64 > ddil-public.b64",
		Args:    cobra.NoArgs,
		RunE:    refuseDDILVerb,
	}
	cmd.Flags().StringVar(&out, "out", "", "write the base64 private seed to this 0600 file")
	return cmd
}
