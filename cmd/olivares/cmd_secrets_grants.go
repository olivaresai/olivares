// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// `olivares secrets grants`: who the agents' secrets are granted to. Unlike the
// rest of `olivares secrets`, which opens the store of a stopped engine, these talk to the
// running engine with the caller's sign-in, in the organization's own scope: the routes the
// console and the SDKs use, with the same permission and the same refusal.
const sessionSecretsPath = "/v1/m/governance/session-secrets"

// organizationSecretsPath is the organization's own store, where env/ and mcp/ secrets live.
const organizationSecretsPath = "/v1/console/secrets?scope=tenant"

const secretGrantExitCodes = "Exit codes: 0 done, 2 wrong use, 3 refused (not an administrator of these secrets; for register and add also no step-up, or an API token), 4 no such secret or grant, 5 a conflict (the secret has no address or no value yet, or a secret with the same variable is already granted to that subject), 6 the engine is down or answered badly, 9 the edition does not hold it, 1 any other failure."

type secretGrantRow struct {
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
	GrantedBy   string `json:"granted_by,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

type grantedSecretRow struct {
	ID     string           `json:"id"`
	Secret string           `json:"secret"`
	Env    string           `json:"env"`
	Host   string           `json:"host"`
	Label  string           `json:"label,omitempty"`
	Grants []secretGrantRow `json:"grants,omitempty"`
}

func newSecretsGrantsCmd() *cobra.Command {
	flags := &authClientFlags{}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "grants",
		Short:       "Grant the secrets that agents use to people, groups and departments",
		Long: "A secret that agents use is entered once in the organization's store (env/<name>) and is\n" +
			"never read back by anyone. An administrator registers it with the variable it declares and\n" +
			"the one HTTPS address where it is used, and grants it: to a person in Olivares AI Engineer;\n" +
			"to a person, a group or a department in Olivares AI Business. A secret with no address\n" +
			"cannot be granted.\n\n" +
			"A grant is stored, listed and removable. It hands no value to a session: the value never\n" +
			"enters one. A session of that person says that the secret is not in it; the grant takes\n" +
			"effect when the server can add the secret at its address. Removing a grant stops the\n" +
			"sessions that were started under it.\n\n" +
			"These commands talk to the running engine with your sign-in. register and add need a\n" +
			"signed-in session with the sign-in step-up this deployment asks for, as storing the value\n" +
			"does: an API token is refused there, and still lists and removes. No command prints a\n" +
			"value; register reads a new one from a file.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants register env/facturas --env FACTURAS_TOKEN --host https://facturas.example\n" +
			"  olivares secrets grants add env/facturas --user 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b11\n" +
			"  olivares secrets grants ls",
		Args: cobra.NoArgs,
	}
	flags.addPersistent(cmd)
	cmd.AddCommand(secretsGrantsListCmd(flags), secretsGrantsRegisterCmd(flags), secretsGrantsAddCmd(flags),
		secretsGrantsRemoveCmd(flags), secretsGrantsUnregisterCmd(flags))
	return cmd
}

// grantedSecrets reads what the caller may see: an administrator every registered secret
// with its grants, anyone else the secrets granted to them.
func grantedSecrets(cmd *cobra.Command, cfg agentClientConfig) ([]grantedSecretRow, error) {
	_, body, err := cfg.do(cmd.Context(), http.MethodGet, sessionSecretsPath, nil)
	if err != nil {
		return nil, redactCoded(err, cfg.token)
	}
	var list struct {
		Items []grantedSecretRow `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, exitcode.New(exitcode.Server, fmt.Errorf("decode the secrets list: %w", err))
	}
	return list.Items, nil
}

// grantedSecretID is the id of the registered secret arg names: its env/<name>, or its id.
func grantedSecretID(cmd *cobra.Command, cfg agentClientConfig, arg string) (string, error) {
	if !strings.HasPrefix(arg, "env/") {
		return arg, nil
	}
	rows, err := grantedSecrets(cmd, cfg)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Secret == arg {
			return r.ID, nil
		}
	}
	return "", sentence(exitcode.NotFound, "%s is not registered. Register it first: olivares secrets grants register %s --env <VARIABLE> --host https://<host>", arg, arg)
}

func secretsGrantsListCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the secrets that agents use and who they are granted to (never a value)",
		Long: "ls prints one row per secret: its name in the store, the variable it declares, the address\n" +
			"where it is used and who it is granted to. An administrator of these secrets sees every\n" +
			"one; anyone else sees the ones granted to them, without the other grants. -o json prints\n" +
			"the rows as an array.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants ls\n  olivares secrets grants ls -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			rows, err := grantedSecrets(cmd, cfg)
			if err != nil {
				return err
			}
			if rows == nil {
				rows = []grantedSecretRow{}
			}
			table := termrender.Table{
				Header: []string{"secret", "label", "variable", "address", "granted to", "id"},
				Empty:  "No secret that agents use is registered. Register one: olivares secrets grants register env/<name> --env <VARIABLE> --host https://<host>",
			}
			for _, r := range rows {
				to := make([]string, 0, len(r.Grants))
				for _, g := range r.Grants {
					to = append(to, g.SubjectKind+" "+g.SubjectRef)
				}
				granted := strings.Join(to, ", ")
				if granted == "" {
					granted = "-"
				}
				address := r.Host
				if address == "" {
					address = "-"
				}
				label := r.Label
				if label == "" {
					label = "-"
				}
				table.Rows = append(table.Rows, []string{termSafe(r.Secret), termSafe(label), termSafe(r.Env), termSafe(address), termSafe(granted), r.ID})
			}
			return renderOut(cmd, func(w io.Writer) error {
				renderTo(w).Table(table)
				return nil
			}, rows)
		},
	}
}

func secretsGrantsRegisterCmd(flags *authClientFlags) *cobra.Command {
	var env, host, label, valueFile string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "register <env/name>",
		Short:       "Make a stored secret something that can be granted, with its variable and the address where it is used",
		Long: "register names the variable the secret declares and the one HTTPS address where it is used\n" +
			"(https://<host> or https://<host>:<port>, with no path, query or user). A secret with no\n" +
			"address cannot be registered or granted. The value comes from --value-file, which enters\n" +
			"it in the organization's store first; without it, the value must be there already (the\n" +
			"console's Administration › Secrets enters it too). Registering again changes the variable\n" +
			"and the address and keeps the grants. It needs a signed-in session with the sign-in\n" +
			"step-up this deployment asks for; an API token is refused.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants register env/facturas --env FACTURAS_TOKEN --host https://facturas.example --value-file ./facturas-token",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(env) == "" {
				return sentence(exitcode.Usage, "Name the variable: --env <VARIABLE>.")
			}
			if strings.TrimSpace(host) == "" {
				return sentence(exitcode.Usage, "Name the address where the secret is used: --host https://<host>. A secret with no address cannot be granted.")
			}
			var value string
			if cmd.Flags().Changed("value-file") {
				var err error
				if value, err = readSecretValue(cmd, "", valueFile); err != nil {
					return err
				}
				if value == "" {
					return sentence(exitcode.Usage, "The value is empty. Give it in a file: --value-file <file>.")
				}
			}
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			if value != "" {
				if _, _, err := cfg.do(cmd.Context(), http.MethodPut, organizationSecretsPath,
					map[string]string{"name": args[0], "value": value}); err != nil {
					// A proxy in front of the engine may echo the request body in its error.
					return redactCoded(redactCoded(err, value), cfg.token)
				}
			}
			registration := map[string]string{"secret": args[0], "env": env, "host": host}
			// Without --label the stored label is kept; --label "" removes it.
			if cmd.Flags().Changed("label") {
				registration["label"] = label
			}
			_, body, err := cfg.do(cmd.Context(), http.MethodPut, sessionSecretsPath, registration)
			if err != nil {
				return redactCoded(err, cfg.token)
			}
			var row grantedSecretRow
			if err := json.Unmarshal(body, &row); err != nil {
				return exitcode.New(exitcode.Server, fmt.Errorf("decode the registered secret: %w", err))
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Registered %s as %s, used at %s.\n", termSafe(row.Secret), termSafe(row.Env), termSafe(row.Host))
				return err
			}, row)
		},
	}
	cmd.Flags().StringVar(&env, "env", "", "the environment variable the secret declares")
	cmd.Flags().StringVar(&host, "host", "", "the one HTTPS address where the secret is used: https://<host> or https://<host>:<port>")
	cmd.Flags().StringVar(&valueFile, "value-file", "", "enter the secret's value first, read from a file, or - for stdin; omit to keep the stored one")
	cmd.Flags().StringVar(&label, "label", "", "what the secret is for, in words a person reads wherever it is listed (never the value); omit to keep the stored one")
	return cmd
}

// secretGrantSubjectFlags are the three ways to name who a secret is granted to.
type secretGrantSubjectFlags struct{ user, group, department string }

func (f *secretGrantSubjectFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.user, "user", "", "the person's id")
	cmd.Flags().StringVar(&f.group, "group", "", "the id of the directory group (Olivares AI Business)")
	cmd.Flags().StringVar(&f.department, "department", "", "the id of the department (Olivares AI Business)")
}

// subject is the one subject the flags name; none or several is wrong use.
func (f *secretGrantSubjectFlags) subject() (map[string]string, error) {
	var subject map[string]string
	for _, c := range []struct{ kind, ref string }{{"user", f.user}, {"group", f.group}, {"department", f.department}} {
		if c.ref == "" {
			continue
		}
		if subject != nil {
			return nil, sentence(exitcode.Usage, "Name who once: --user <person id>, --group <group id> or --department <department id>.")
		}
		subject = map[string]string{"subject_kind": c.kind, "subject_ref": c.ref}
	}
	if subject == nil {
		return nil, sentence(exitcode.Usage, "Name who: --user <person id>, --group <group id> or --department <department id>.")
	}
	return subject, nil
}

func secretsGrantsAddCmd(flags *authClientFlags) *cobra.Command {
	var who secretGrantSubjectFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "add <env/name>",
		Short:       "Grant a secret to a person, or to a group or a department",
		Long: "add grants the secret to that person, or to the members of that group or department.\n" +
			"The grant is stored and listed. It hands no value to a session: it takes effect when the\n" +
			"server can add the secret at its address. A secret with no address is refused. Granting\n" +
			"to a person is Olivares AI Engineer; to a group or a department, Olivares AI Business.\n" +
			"Granting what is granted changes nothing. It needs a signed-in session with the sign-in\n" +
			"step-up this deployment asks for; an API token is refused.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants add env/facturas --user 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b11\n" +
			"  olivares secrets grants add env/facturas --group 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b12\n" +
			"  olivares secrets grants add env/facturas --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := who.subject()
			if err != nil {
				return err
			}
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			id, err := grantedSecretID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			_, body, err := cfg.do(cmd.Context(), http.MethodPut, sessionSecretsPath+"/"+url.PathEscape(id)+"/grants", subject)
			if err != nil {
				return redactCoded(err, cfg.token)
			}
			var row grantedSecretRow
			if err := json.Unmarshal(body, &row); err != nil {
				return exitcode.New(exitcode.Server, fmt.Errorf("decode the granted secret: %w", err))
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Granted %s to %s %s.\n", termSafe(row.Secret), subject["subject_kind"], termSafe(subject["subject_ref"]))
				return err
			}, row)
		},
	}
	who.add(cmd)
	return cmd
}

func secretsGrantsRemoveCmd(flags *authClientFlags) *cobra.Command {
	var who secretGrantSubjectFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <env/name>",
		Aliases:     []string{"remove", "revoke"},
		Short:       "Remove a grant; the sessions started under it are stopped",
		Long: "rm removes one person's, group's or department's grant. A session that was started under\n" +
			"it and is no longer covered is stopped with a sentence that says why, and their next\n" +
			"session is started without it. It works in every edition.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants rm env/facturas --user 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b11",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := who.subject()
			if err != nil {
				return err
			}
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			id, err := grantedSecretID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			if _, _, err := cfg.do(cmd.Context(), http.MethodDelete, sessionSecretsPath+"/"+url.PathEscape(id)+"/grants", subject, http.StatusNoContent); err != nil {
				return redactCoded(err, cfg.token)
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Removed the grant of %s to %s %s.\n", termSafe(args[0]), subject["subject_kind"], termSafe(subject["subject_ref"]))
				return err
			}, map[string]any{"secret": args[0], "subject_kind": subject["subject_kind"], "subject_ref": subject["subject_ref"], "revoked": true})
		},
	}
	who.add(cmd)
	return cmd
}

func secretsGrantsUnregisterCmd(flags *authClientFlags) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "unregister <env/name>",
		Short:       "Remove a secret's registration and every grant on it",
		Long: "unregister removes every grant on the secret and its registration, and stops the sessions\n" +
			"that were started under a grant on it. The value stays in the store until it is removed\n" +
			"there. It asks for confirmation on a terminal; in a script pass --yes. It works in every\n" +
			"edition.\n" + secretGrantExitCodes,
		Example: "  olivares secrets grants unregister env/facturas --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirmDestructive(cmd, yes, fmt.Sprintf("remove every grant on %q and its registration", args[0])); err != nil {
				return err
			}
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			id, err := grantedSecretID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			if _, _, err := cfg.do(cmd.Context(), http.MethodDelete, sessionSecretsPath+"/"+url.PathEscape(id), nil, http.StatusNoContent); err != nil {
				return redactCoded(err, cfg.token)
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Removed the registration of %s and its grants.\n", termSafe(args[0]))
				return err
			}, map[string]any{"secret": args[0], "unregistered": true})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
