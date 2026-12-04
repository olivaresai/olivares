// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/secure"
)

// certificateACMECmd is the CLI of the certificate the server obtains and renews by itself by
// ACME DNS-01. The DNS provider's token is read from a file or standard input, never from the
// command line, and is never printed.
func certificateACMECmd(client bootstrapClient) *cobra.Command {
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "acme",
		Short:       "Have the server obtain and renew its certificate by ACME DNS-01",
		Long: "Have the server obtain a certificate for its address from an ACME authority (Let's Encrypt unless " +
			"another directory is named), proving the name with a TXT record the company's DNS provider publishes, " +
			"and renew it 30 days before it expires. The server needs no public port. The provider's API token is " +
			"kept in the sealed secret store and never shown. Changing it requires system administration and the " +
			"administrative step-up (totp or passkey).",
		Example: "  olivares certificate acme show\n" +
			"  olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt\n" +
			"  olivares certificate acme remove --yes\n" +
			"  olivares certificate acme retire-legacy-token",
	}
	root.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show",
		Short:       "Show what is saved for ACME and how the last attempt went",
		Long:        "Show the saved ACME settings and the status of certificate issuance. When ACME is off, list the supported DNS providers.",
		Example:     "  olivares certificate acme show",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet, "/v1/server/acme", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderACME(cmd, raw)
		},
	})
	var email, provider, directory, tokenFile, fieldsFile string
	set := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "set --email <address> --provider <name> [--fields-file <path>|-]",
		Short:       "Save the ACME settings and obtain a certificate now",
		Long: "Save the ACME contact address and DNS provider, then request a certificate. Supply the provider fields " +
			"as a JSON object with --fields-file. Use - to read standard input. Use acme show to see the field names. " +
			"To keep existing credentials for the same provider, omit the file. Cloudflare also accepts --token-file.",
		Example: "  olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if email == "" || provider == "" {
				return exitcode.New(exitcode.Usage, errors.New("--email and --provider are required"))
			}
			if !slices.Contains(secure.ACMEProviders(), provider) {
				for _, unavailable := range secure.ACMEUnavailableProviders() {
					if unavailable.Name == provider {
						return exitcode.New(exitcode.Usage, errors.New(provider+" is not available: "+unavailable.Detail+" ("+strings.Join(unavailable.Sources, ", ")+")"))
					}
				}
				return exitcode.New(exitcode.Usage, errors.New("unknown DNS provider; acme show lists the supported names"))
			}
			input := map[string]any{"email": email, "provider": provider, "directory": directory}
			switch {
			case tokenFile != "" && (fieldsFile != "" || provider != "cloudflare"):
				return exitcode.New(exitcode.Usage, errors.New("--token-file is only for Cloudflare and cannot be combined with --fields-file"))
			case fieldsFile != "":
				fields, err := readACMEFields(cmd, fieldsFile)
				if err != nil {
					return err
				}
				if problem := secure.ACMEFieldProblem(provider, fields); problem != "" {
					return exitcode.New(exitcode.Usage, errors.New(problem))
				}
				input["fields"] = fields
			case tokenFile != "":
				token, err := readACMEToken(cmd, tokenFile)
				if err != nil {
					return err
				}
				input["token"] = token
			}
			raw, err := client.expect(cmd, http.MethodPut, "/v1/server/acme", input, http.StatusAccepted)
			if err != nil {
				return err
			}
			return renderACME(cmd, raw)
		},
	}
	set.Flags().StringVar(&email, "email", "", "the ACME account's contact address")
	set.Flags().StringVar(&provider, "provider", "", "the DNS provider (acme show lists them)")
	set.Flags().StringVar(&directory, "directory", "", "the https URL of the ACME directory (default: Let's Encrypt)")
	set.Flags().StringVar(&tokenFile, "token-file", "", "file holding the DNS provider's API token, or - for standard input")
	set.Flags().StringVar(&fieldsFile, "fields-file", "", "JSON file containing the DNS provider fields, or - for standard input")
	var yes bool
	remove := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "remove --yes",
		Short:       "Stop obtaining and renewing by ACME",
		Long: "Forget the ACME settings and this node's DNS provider credentials. The certificate served now stays served until " +
			"it expires or is replaced; olivares certificate revert serves the server's own authority again. A " +
			"deployment-wide DNS token that other nodes may still read is kept: the answer names it, and " +
			"acme retire-legacy-token retires it.",
		Example: "  olivares certificate acme remove --yes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !yes {
				return exitcode.New(exitcode.Usage, errors.New("the certificate will no longer be renewed: pass --yes to stop"))
			}
			raw, err := client.expect(cmd, http.MethodDelete, "/v1/server/acme", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderACME(cmd, raw)
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "confirm that the certificate is no longer renewed")
	var retireYes bool
	retire := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "retire-legacy-token [--yes]",
		Short:       "List the nodes that read the deployment-wide DNS token, then retire it",
		Long: "List the nodes the store knows to read the deployment-wide DNS token, which nodes without " +
			"credentials of their own use, and with --yes erase it for every node. A listed node cannot obtain " +
			"a certificate until it saves credentials of its own with acme set. A node that stayed offline " +
			"may be missing from the list. The retirement is audited with the nodes listed.",
		Example: "  olivares certificate acme retire-legacy-token\n" +
			"  olivares certificate acme retire-legacy-token --yes",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet, "/v1/server/acme", nil, http.StatusOK)
			if err != nil {
				return err
			}
			var st api.ServerACME
			if err := decodeBootstrapJSON("acme", raw, &st); err != nil {
				return err
			}
			if st.LegacyToken == nil {
				return renderOut(cmd, func(out io.Writer) error {
					_, err := fmt.Fprintln(out, "No deployment-wide DNS token is stored.")
					return err
				}, st)
			}
			if !retireYes {
				if err := renderOut(cmd, func(out io.Writer) error { return renderLegacyToken(out, *st.LegacyToken) }, st.LegacyToken); err != nil {
					return err
				}
				return exitcode.New(exitcode.Usage, errors.New("the listed nodes will no longer obtain a certificate with it: pass --yes to retire it"))
			}
			raw, err = client.expect(cmd, http.MethodDelete, "/v1/server/acme/legacy-token", nil, http.StatusOK)
			if err != nil {
				return err
			}
			var retired api.ACMELegacyToken
			if err := decodeBootstrapJSON("acme legacy token", raw, &retired); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				if err := renderLegacyNodes(out, retired); err != nil {
					return err
				}
				_, err := fmt.Fprintf(out, "Retired %s. A listed node obtains a certificate again once it saves credentials of its own.\n", termSafe(retired.Name))
				return err
			}, retired)
		},
	}
	retire.Flags().BoolVar(&retireYes, "yes", false, "confirm that the listed nodes can no longer use the token")
	root.AddCommand(set, remove, retire)
	return root
}

// renderLegacyToken says that the deployment-wide DNS token remains, by name and date, never
// its value, with the nodes known to read it and the command that retires it.
func renderLegacyToken(out io.Writer, t api.ACMELegacyToken) error {
	if _, err := fmt.Fprintf(out, "Legacy token: %s, stored %s, remains for nodes without credentials of their own; %s retires it.\n",
		termSafe(t.Name), termSafe(t.StoredAt), termSafe(t.RetireCommand)); err != nil {
		return err
	}
	return renderLegacyNodes(out, t)
}

func renderLegacyNodes(out io.Writer, t api.ACMELegacyToken) error {
	if len(t.Nodes) == 0 {
		_, err := fmt.Fprintln(out, "  No node is known to read it.")
		return err
	}
	for _, n := range t.Nodes {
		if _, err := fmt.Fprintf(out, "  node %s for %s, reads it since %s\n", termSafe(n.Directory), termSafe(n.Address), termSafe(n.Since)); err != nil {
			return err
		}
	}
	return nil
}

func readACMEFields(cmd *cobra.Command, path string) (map[string]string, error) {
	r := cmd.InOrStdin()
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, exitcode.New(exitcode.Usage, errors.New("could not open the provider fields file"))
		}
		defer f.Close()
		r = f
	}
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(raw) > limit {
		return nil, exitcode.New(exitcode.Usage, errors.New("could not read the provider fields within 32 KiB"))
	}
	defer clear(raw)
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, exitcode.New(exitcode.Usage, errors.New("provider fields must be a JSON object of string values"))
	}
	return fields, nil
}

// readACMEToken reads the token from path, or standard input for "-"; "" keeps the stored one.
func readACMEToken(cmd *cobra.Command, path string) (string, error) {
	var r io.Reader
	switch path {
	case "":
		return "", nil
	case "-":
		r = cmd.InOrStdin()
	default:
		f, err := os.Open(path)
		if err != nil {
			return "", exitcode.New(exitcode.Usage, fmt.Errorf("read the token file: %w", err))
		}
		defer f.Close()
		r = f
	}
	raw, err := io.ReadAll(io.LimitReader(r, 8<<10))
	if err != nil {
		return "", exitcode.New(exitcode.Usage, fmt.Errorf("read the token: %w", err))
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", exitcode.New(exitcode.Usage, errors.New("the token file is empty"))
	}
	return token, nil
}

func renderACME(cmd *cobra.Command, raw []byte) error {
	var st api.ServerACME
	if err := decodeBootstrapJSON("acme", raw, &st); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		p := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
		for _, def := range st.ProviderFields {
			var fields []string
			for _, f := range def.Fields {
				label := f.Name
				if f.Optional {
					label += " (optional)"
				}
				fields = append(fields, label)
			}
			p("%s: %s\n", termSafe(def.Name), termSafe(strings.Join(fields, ", ")))
			for _, group := range def.Alternatives {
				p("  credential option: %s\n", termSafe(strings.Join(group, " + ")))
			}
		}
		if st.LegacyToken != nil {
			if err := renderLegacyToken(out, *st.LegacyToken); err != nil {
				return err
			}
		}
		if !st.Enabled {
			p("ACME:        off (providers: %s)\n", strings.Join(st.Providers, ", "))
			return nil
		}
		token := "not stored"
		if st.TokenStored {
			token = "stored (sealed)"
		}
		p("ACME:        on, for %s\n", termSafe(st.Address))
		p("Directory:   %s\n", termSafe(st.Directory))
		p("Contact:     %s\n", termSafe(st.Email))
		p("Provider:    %s, token %s\n", termSafe(st.Provider), token)
		if st.LastAttemptAt != "" {
			p("Last try:    %s\n", st.LastAttemptAt)
		}
		if st.LastIssuedAt != "" {
			p("Issued:      %s\n", st.LastIssuedAt)
		}
		if st.LastError != "" {
			p("Last error:  %s\n", termSafe(st.LastError))
		}
		return nil
	}, st)
}
