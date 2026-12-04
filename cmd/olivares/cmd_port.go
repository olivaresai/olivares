// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/webaddr"
)

// newPortCmd is the CLI of Settings › Server address › Port: the port the console listens on.
// The engine decides who may (system:admin past the configured step-up) and checks whether the port is available. The CLI carries the caller's session.
func newPortCmd() *cobra.Command {
	flags := &authClientFlags{}
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "port",
		Short:       "Show or change the port the console listens on",
		Long: "Show the port the console listens on (8443 by default), or save another one, such as 443. The " +
			"server checks the request before saving it. On the managed Server image the request stays pending " +
			"until restart. Elsewhere the server binds the port before saving it and restarts to serve it. The certificate stays as " +
			"it is. Changing it requires system administration and the administrative step-up (totp or " +
			"passkey). If the console becomes unreachable, `olivares admin address` on the host sets it back.",
		Example: "  olivares port show\n" +
			"  olivares port set 443\n" +
			"  olivares port set 0",
	}
	flags.addPersistent(root)
	client := bootstrapClient{flags: flags, surface: "port"}
	root.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show",
		Short:       "Show the port the console listens on",
		Long:        "Show the port the console listens on now, the saved one and the deployment's.",
		Example:     "  olivares port show\n  olivares port show -o json",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet, "/v1/server/address", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderPort(cmd, raw)
		},
	})
	root.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "set <port>",
		Short:       "Save the port the console should listen on at its next start",
		Long: "Save a port from 1 to 65535, or 0 to go back to the deployment's (8443 unless --listen names " +
			"another). A saved server address on the old port moves to the new one. Ports below 1024 need an " +
			"install that lets the engine bind them.",
		Example: "  olivares port set 443",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			port, err := strconv.Atoi(args[0])
			if err != nil || port < 0 || port > 65535 {
				return exitcode.New(exitcode.Usage, errors.New("the port is a number from 1 to 65535, or 0 for the deployment's"))
			}
			raw, err := client.expect(cmd, http.MethodPut, "/v1/server/port", map[string]int{"port": port}, http.StatusOK)
			if err != nil {
				return err
			}
			var st api.ServerAddress
			if err := decodeBootstrapJSON("port", raw, &st); err != nil {
				return err
			}
			if st.Restarting {
				next := st.SavedPort
				if next == 0 {
					next = st.DefaultPort
				}
				if moved, err := followSavedSignIn(client.flags, cmd, st.Port, next); err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: the saved sign-in still names port %d: %v\n", st.Port, err)
				} else if moved != "" {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "The saved sign-in now names %s.\n", termSafe(moved))
				}
			}
			return renderPort(cmd, raw)
		},
	})
	return root
}

// followSavedSignIn moves the saved sign-in this command used from the old port to the new one,
// so the next command reaches the server with no --server. A server named by --server, by
// OLIVARES_SERVER_URL or by the local engine's record (which the engine rewrites itself) is not
// saved, and nothing changes. It returns the new address, or "" when nothing moved.
func followSavedSignIn(flags *authClientFlags, cmd *cobra.Command, oldPort, newPort int) (string, error) {
	opts, err := flags.resolutionOptions(cmd)
	if err != nil {
		return "", err
	}
	opts.SkipCredentials = true
	resolved, err := resolveCLIConfig(opts)
	if err != nil || resolved.ContextName == "" {
		return "", err
	}
	cfg, path, err := loadCLIConfig()
	if err != nil || path == "" {
		return "", err
	}
	for i, c := range cfg.Contexts {
		if c.Name != resolved.ContextName || c.Server != resolved.Server {
			continue
		}
		addr, err := webaddr.Parse("server", c.Server)
		if err != nil || addr.PortNumber() != oldPort {
			return "", nil
		}
		cfg.Contexts[i].Server = addr.WithPort(newPort).Origin
		return cfg.Contexts[i].Server, writeCLIConfig(path, cfg)
	}
	return "", nil
}

func renderPort(cmd *cobra.Command, raw []byte) error {
	var st api.ServerAddress
	if err := decodeBootstrapJSON("port", raw, &st); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		p := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
		p("Port:         %d\n", st.Port)
		if st.SavedPort == 0 {
			p("Saved port:   none (the deployment's, %d)\n", st.DefaultPort)
		} else {
			p("Saved port:   %d\n", st.SavedPort)
		}
		if st.SavedPublicURL != "" {
			p("Address:      %s\n", termSafe(st.SavedPublicURL))
		}
		if st.PortSetByDeployment {
			p("The deployment sets this server's port (--listen, or the port a container publishes): a saved one does not apply.\n")
		}
		if st.PortPending {
			next := st.SavedPort
			if next == 0 {
				next = st.DefaultPort
			}
			p("Requested %d, in force %d until restart.\n", next, st.Port)
		}
		if st.PortError != "" {
			p("Warning: %s\n", termSafe(st.PortError))
		}
		if st.Restarting {
			p("The server is restarting to listen on the new port.\n")
		}
		return nil
	}, st)
}
