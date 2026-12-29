// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/secure"
)

// newCertificateCmd is the CLI of Settings › Server address › Certificate: the certificate the
// server serves, the company's own uploaded in its place, and the server's own authority again.
// The engine decides who may (system:admin past the configured step-up); the CLI carries the
// caller's session and the files, and never prints the key.
func newCertificateCmd() *cobra.Command {
	flags := &authClientFlags{}
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "certificate",
		Short:       "Show or replace the certificate the server serves",
		Long: "Show the TLS certificate browsers receive from the server, upload the company's own certificate in its " +
			"place, or go back to the server's own authority. The running server serves a change at once, with no " +
			"restart. Changing it requires system administration and the administrative step-up (totp or passkey).",
		Example: "  olivares certificate show\n" +
			"  olivares certificate upload --cert chain.pem --key server-key.pem\n" +
			"  olivares certificate revert --yes\n" +
			"  olivares certificate replace-authority --reason \"the key may have been read\" --yes\n" +
			"  olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt",
	}
	flags.addPersistent(root)
	client := bootstrapClient{flags: flags, surface: "certificate"}
	root.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show",
		Short:       "Show the certificate the server serves",
		Long: "Show who the served certificate names, who issued it, when it expires, its SHA-256 fingerprint and " +
			"whether it is the server's own authority's, an uploaded company certificate, or one the deployment names.",
		Example: "  olivares certificate show\n  olivares certificate show -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet, "/v1/server/certificate", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderCertificate(cmd, raw)
		},
	})
	root.AddCommand(certificateUploadCmd(client), certificateRevertCmd(client), certificateReplaceAuthorityCmd(client), certificateACMECmd(client))
	return root
}

func certificateUploadCmd(client bootstrapClient) *cobra.Command {
	var certPath, keyPath string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "upload --cert <chain.pem> --key <key.pem>",
		Short:       "Serve the company's own certificate",
		Long: "Upload the company's certificate chain (the server's certificate first, then the intermediate " +
			"certificates; PEM) and its private key (PEM, no passphrase). The server checks that the key matches, " +
			"is strong enough, that the certificate is valid now and names the server's address, and that the chain " +
			"reaches an authority, then serves it with no restart. A failed check changes nothing. Convert a .pfx " +
			"or .p12 file to PEM first with openssl pkcs12.",
		Example: "  olivares certificate upload --cert chain.pem --key server-key.pem",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if certPath == "" || keyPath == "" {
				return exitcode.New(exitcode.Usage, errors.New("--cert and --key name the certificate chain and its private key (PEM)"))
			}
			chain, err := readCertificatePEM(certPath, "certificate chain")
			if err != nil {
				return err
			}
			key, err := readCertificatePEM(keyPath, "private key")
			if err != nil {
				return err
			}
			raw, err := client.expect(cmd, http.MethodPut, "/v1/server/certificate",
				map[string]string{"certificate_pem": string(chain), "private_key_pem": string(key)}, http.StatusOK)
			if err != nil {
				return err
			}
			return renderCertificate(cmd, raw)
		},
	}
	cmd.Flags().StringVar(&certPath, "cert", "", "PEM file with the server's certificate, then the intermediate certificates")
	cmd.Flags().StringVar(&keyPath, "key", "", "PEM file with the certificate's private key, no passphrase")
	return cmd
}

func certificateRevertCmd(client bootstrapClient) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "revert --yes",
		Short:       "Serve the certificate of the server's own authority again",
		Long: "Go back to the server's own authority, with no restart. The uploaded pair is set aside on the server, " +
			"which keeps the newest three set-aside pairs and deletes older ones. Devices that trust only the company's authority see a warning until they trust the " +
			"server's own from its /trust page.",
		Example: "  olivares certificate revert --yes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !yes {
				return exitcode.New(exitcode.Usage, errors.New("devices that trust only the company's authority will warn: pass --yes to serve the server's own authority again"))
			}
			raw, err := client.expect(cmd, http.MethodDelete, "/v1/server/certificate", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderCertificate(cmd, raw)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm serving the server's own authority again")
	return cmd
}

// certificateReplaceAuthorityCmd asks for a new authority of the server, with a new key, and a new key of
// the server (POST /v1/server/ca/replace, new_authority), also when the one in use is limited to
// the server's names already.
func certificateReplaceAuthorityCmd(client bootstrapClient) *cobra.Command {
	var yes bool
	var reason string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "replace-authority --reason <why> --yes",
		Short:       "Give the server a new authority and a new key; every device must trust it again",
		Long: "Replace the server's own certificate authority and the server's own key, for example when somebody may " +
			"have read tls.key or tls.key.ca. The server restarts and serves a certificate of the new authority. " +
			"From then on every browser, workstation and program that trusted the old authority refuses the server " +
			"until it trusts the new one from the server's /trust page, and one that pinned the server's key needs " +
			"the new pin. Remove the old authority from those devices: its key can still sign for this server's " +
			"names. Other nodes that share the server's data directory serve the new certificate after a restart; a " +
			"node with a data directory of its own has its own authority: run the command against it too.\n\n" +
			"A server that serves the company's certificate answers that there is no authority of its own to replace.",
		Example: "  olivares certificate replace-authority --reason \"the key may have been read\" --yes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			reason = strings.TrimSpace(reason)
			if reason == "" {
				return exitcode.New(exitcode.Usage, errors.New("--reason says why the authority is replaced: the audit record keeps it"))
			}
			if !yes {
				return exitcode.New(exitcode.Usage, errors.New("every device must trust the server again after this, from its /trust page: pass --yes to replace the server's own authority and the server's key; nothing was changed"))
			}
			raw, err := client.expect(cmd, http.MethodPost, "/v1/server/ca/replace", map[string]any{"new_authority": true, "reason": reason}, http.StatusOK)
			if err != nil {
				return err
			}
			var done struct {
				Restarting bool `json:"restarting"`
			}
			if err := decodeBootstrapJSON("certificate", raw, &done); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				how := "Restart the server: it makes the new authority and the new key at its start."
				if done.Restarting {
					how = "The server restarts now and makes the new authority and the new key."
				}
				_, err := fmt.Fprintf(out, "The old authority was retired. %s\nEvery device must trust the server again: open its /trust page on each one, and remove the old authority there.\n", how)
				return err
			}, done)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the authority is replaced, for the audit record")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that every device must trust the server again")
	return cmd
}

// readCertificatePEM reads a PEM file the operator names, bounded like the upload itself.
func readCertificatePEM(path, what string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, exitcode.New(exitcode.Usage, fmt.Errorf("read the %s: %w", what, err))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, secure.MaxUploadedPEM+1))
	if err != nil {
		return nil, exitcode.New(exitcode.Usage, fmt.Errorf("read the %s: %w", what, err))
	}
	if len(data) > secure.MaxUploadedPEM {
		return nil, exitcode.New(exitcode.Usage, fmt.Errorf("the %s is larger than %d KiB", what, secure.MaxUploadedPEM>>10))
	}
	return data, nil
}

func renderCertificate(cmd *cobra.Command, raw []byte) error {
	var st api.ServerCertificate
	if err := decodeBootstrapJSON("certificate", raw, &st); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		p := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
		source := map[string]string{"own_authority": "the server's own authority", "uploaded": "uploaded company certificate",
			"deployment": "set by the deployment (--tls-cert, --tls-key)", "none": "none (the server serves plain HTTP)"}[st.Source]
		p("Source:      %s\n", source)
		if st.Source == "none" {
			return nil
		}
		p("Subject:     %s\n", termSafe(st.Subject))
		p("Issuer:      %s\n", termSafe(st.Issuer))
		p("Names:       %s\n", termSafe(strings.Join(append(append([]string{}, st.DNSNames...), st.IPAddresses...), ", ")))
		p("Valid until: %s\n", st.NotAfter)
		p("SHA-256:     %s\n", st.FingerprintSHA256)
		if st.ExpiresSoon {
			p("Warning: the certificate expires within 30 days. Upload a renewed one.\n")
		}
		if st.Address != "" && !st.CoversAddress {
			p("Warning: the certificate does not name the server's address, %s.\n", termSafe(st.Address))
		}
		return nil
	}, st)
}
