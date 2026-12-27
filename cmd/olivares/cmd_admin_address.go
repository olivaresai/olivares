// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// adminAddressResult is what `admin address` reports.
type adminAddressResult struct {
	// LastServed is the address the last start printed (<data>/console.json), "" when none.
	LastServed string `json:"last_served"`
	// SavedPort is the saved console port, 0 for the deployment's.
	SavedPort int `json:"saved_port"`
	// SavedPublicURL is the saved server address, "" when none.
	SavedPublicURL string `json:"saved_public_url"`
	// PortChanged and CertificateReverted say what this run changed.
	PortChanged         bool `json:"port_changed"`
	CertificateReverted bool `json:"certificate_reverted"`
}

// adminAddressCmd is the way back from the host when a port or a certificate saved in the
// console leaves the console unreachable: it shows the address and sets the port back or
// serves the server's own authority again, with the host's access to the data directory.
func adminAddressCmd() *cobra.Command {
	var dataDir, engine, dsn, actorFlag, reasonFlag string
	var port int
	var revert, yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "address [--port <n>] [--revert-certificate]",
		Short:       "Show the server's address, set its port back or serve its own authority again",
		Long: "address is for an administrator who saved a port or a certificate that leaves the console\n" +
			"unreachable. With no flag it shows the address the last start served and the saved port and\n" +
			"address. --port saves another port (0: the deployment's, 8443 by default) and moves a saved\n" +
			"address on the old port with it; --revert-certificate sets an uploaded certificate aside and\n" +
			"serves the server's own authority again. Stop the engine first, run it, then start the engine:\n" +
			"the port applies at the start. Every change is audited.",
		Example: "  olivares admin address --port 0 --actor ops-oncall --reason \"console unreachable\" --yes\n" +
			"  olivares admin address --revert-certificate --actor ops-oncall --reason \"wrong certificate\" --yes",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			setPort := cmd.Flags().Changed("port")
			if setPort && (port < 0 || port > 65535) {
				return sessionCLIUsage(fmt.Sprintf("port %d is not a port: give a number from 1 to 65535, or 0 for the deployment's", port))
			}
			changing := setPort || revert
			if changing && !yes {
				return sessionCLIUsage("this changes the address the server serves at its next start: pass --yes")
			}
			eng, err := storeBoot(cmd, dataDir, engine, dsn)
			if err != nil {
				return err
			}
			defer func() { _ = eng.Close() }()
			ctx := cmd.Context()
			var op auth.Principal
			if changing {
				if err := requireStoreWriter(eng); err != nil {
					return err
				}
				if op, err = requireLocalActor(viaCLIAdminAddress, actorFlag, reasonFlag); err != nil {
					return err
				}
			}
			var result adminAddressResult
			if setPort {
				before, err := eng.authr.ConsoleExposure(ctx)
				if err != nil {
					return err
				}
				served, next := orDefaultPort(before.ListenPort), orDefaultPort(port)
				image := imagePortRecoveryAvailable(eng.dataDir, imageConsolePortUnit)
				if image {
					served = defaultConsolePort
					if state, err := readConsoleState(eng.dataDir); err == nil && listenPortOf(state.Listen) > 0 {
						served = listenPortOf(state.Listen)
					}
				}
				err = newProductSettings(eng.store, eng.dataDir).update(ctx, op, "console.exposure",
					map[string]any{"listen_port": port, "via": viaCLIAdminAddress}, func(doc *productSettingsDoc) {
						if doc.ConsoleExposure == nil {
							doc.ConsoleExposure = &auth.ConsoleExposureSettings{}
						}
						if image {
							doc.ConsoleExposure.RequestListenPort(port, served)
						} else {
							doc.ConsoleExposure.MoveListenPort(port, served, next)
						}
					})
				if err != nil {
					return err
				}
				if image {
					if err := writeRecoveredImagePort(eng.dataDir, port); err != nil {
						return err
					}
				}
				result.PortChanged = true
			}
			exposure, err := eng.authr.ConsoleExposure(ctx)
			if err != nil {
				return err
			}
			result.SavedPort, result.SavedPublicURL = exposure.ListenPort, exposure.PublicURL
			if revert {
				host := ""
				if addr, err := webaddr.Parse("public_url", exposure.PublicURL); err == nil {
					host = addr.Host
				}
				err := secure.RevertToLocalTLS(filepath.Join(eng.dataDir, "tls.crt"), filepath.Join(eng.dataDir, "tls.key"), host, time.Now())
				switch {
				case errors.Is(err, secure.ErrNoUploadedTLSPair):
				case err != nil:
					return err
				default:
					if err := appendLocalAudit(cmd, eng, op, "server.certificate.reverted", "core.server_certificate"); err != nil {
						return err
					}
					result.CertificateReverted = true
				}
			}
			if state, err := readConsoleState(eng.dataDir); err == nil {
				result.LastServed = state.Browse
			}
			return renderOut(cmd, func(out io.Writer) error {
				p := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
				p("Last start served: %s\n", orNone(termSafe(result.LastServed)))
				if result.SavedPort == 0 {
					p("Saved port:        none (the deployment's, %d unless --listen names another)\n", defaultConsolePort)
				} else {
					p("Saved port:        %d\n", result.SavedPort)
				}
				p("Saved address:     %s\n", orNone(termSafe(result.SavedPublicURL)))
				if result.PortChanged {
					p("The port is saved. Start the engine to serve it.\n")
				}
				switch {
				case result.CertificateReverted:
					p("The uploaded certificate is set aside: the server serves its own authority's again.\n")
				case revert:
					p("The server already serves its own authority's certificate: nothing to revert.\n")
				}
				return nil
			}, result)
		},
	}
	addServiceStoreFlags(cmd, &dataDir, &engine, &dsn)
	addLocalActorFlags(cmd, &actorFlag, &reasonFlag)
	cmd.Flags().IntVar(&port, "port", 0, "save this console port; 0 goes back to the deployment's (8443 by default)")
	cmd.Flags().BoolVar(&revert, "revert-certificate", false, "set an uploaded certificate aside and serve the server's own authority again")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the change")
	return cmd
}

func orDefaultPort(port int) int {
	if port == 0 {
		return defaultConsolePort
	}
	return port
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// appendLocalAudit appends one event of a host-local repair in its own transaction.
func appendLocalAudit(cmd *cobra.Command, eng *engine, op auth.Principal, action, target string) error {
	return appendLocalAuditMeta(cmd, eng, op, action, target, nil)
}

// appendLocalAuditMeta is appendLocalAudit with the event's metadata; the local operator's
// own (who, on which path, why, on which host) is added to it.
func appendLocalAuditMeta(cmd *cobra.Command, eng *engine, op auth.Principal, action, target string, meta map[string]any) error {
	return appendLocalAuditStore(cmd.Context(), eng.store, op, action, target, meta)
}

// appendLocalAuditStore appends one event of a local operator to st's system ledger, in its own
// transaction, with the operator's own metadata added to meta.
func appendLocalAuditStore(ctx context.Context, st store.Store, op auth.Principal, action, target string, meta map[string]any) error {
	if local := op.AuditMeta(); len(local) > 0 {
		merged := make(map[string]any, len(meta)+len(local))
		for k, v := range meta {
			merged[k] = v
		}
		for k, v := range local {
			merged[k] = v
		}
		meta = merged
	}
	return st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: op.Actor(), ActorKind: op.ActorKind(), Action: action, TargetKind: model.Kind(target), Meta: meta,
		})
		if err == nil && event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return err
	})
}
