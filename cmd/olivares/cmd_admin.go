// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// The `olivares admin` command: host-local repairs an administrator cannot make
// through the console because the console is what they lost. Like
// `superadmin`, it opens the store the engine uses with the host's own access; there
// is no API route, token or network. Run it against a STOPPED engine: only one process
// writes the store (requireStoreWriter).
func newAdminCmd() *cobra.Command {
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "admin",
		Short:       "Host-local repairs: a way back for a lost passkey or password, or an unreachable console",
		Long: "Repairs that run on the engine's host with its access to the database, for the cases\n" +
			"the console cannot reach. Stop the engine first, on every node of it: only one process\n" +
			"writes the database. On PostgreSQL a repair beside a running engine is refused with\n" +
			"exit code 5 and changes nothing. On a package install they use the store and the audit\n" +
			"key of the service; for a server started by hand on PostgreSQL, pass the --dsn,\n" +
			"--owner-dsn and --admin-dsn it is started with. Every repair is audited.",
		Example: "  olivares admin recover --email ops@example.com --actor ops-oncall --reason \"lost passkey\" --yes\n" +
			"  olivares admin password --email ops@example.com --actor ops-oncall --reason \"signs in only through SSO\" --yes\n" +
			"  olivares admin address --port 0 --actor ops-oncall --reason \"console unreachable\" --yes",
	}
	addTextJSONFormatFlag(root)
	addCommands(root, adminRecoverCmd(), adminPasswordCmd(), adminPasswordlessCmd(), adminAddressCmd(),
		withheldCommand("admin policy"))
	return root
}

// adminRecoverResult is what `admin recover` reports. Like the superadmin receipts it
// carries the account id and no email (core/model/auth.go: email is PII).
type adminRecoverResult struct {
	UserID          string   `json:"user_id"`
	PasskeysRemoved int      `json:"passkeys_removed"`
	SessionsEnded   int      `json:"sessions_ended"`
	ActiveTokens    []string `json:"active_tokens"`
}

func adminRecoverCmd() *cobra.Command {
	var dataDir, engine, dsn, email, actorFlag, reasonFlag string
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "recover",
		Short:       "Remove a person's passkeys and end their sessions so they can add a new passkey",
		Long: "recover is for someone who lost their only passkey on a deployment whose step-up\n" +
			"policy asks for passkeys. In one audited transaction it removes that person's\n" +
			"passkeys and ends their sessions. Nothing else changes: not the deployment's policy,\n" +
			"other people, their password or their API tokens. The person then signs in with\n" +
			"their password, registers a new passkey and steps up with it.",
		Example: "  olivares admin recover --email ops@example.com --actor ops-oncall --reason \"lost passkey\" --yes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(email) == "" {
				return sessionCLIUsage("provide --email")
			}
			if !yes {
				return sessionCLIUsage("this removes every passkey of " + email + " and ends their sessions: pass --yes")
			}
			eng, err := auditBoot(cmd, dataDir, engine, dsn)
			if err != nil {
				return err
			}
			defer func() { _ = eng.Close() }()
			op, err := requireLocalActor(viaCLIAdminRecover, actorFlag, reasonFlag)
			if err != nil {
				return err
			}
			uid, err := resolveUserID(cmd.Context(), eng, "", email)
			if err != nil {
				return err
			}
			got, err := eng.authr.RecoverPasskeys(cmd.Context(), op, uid)
			if err != nil {
				return err
			}
			result := adminRecoverResult{UserID: uid.String(), PasskeysRemoved: got.Passkeys, SessionsEnded: got.Sessions,
				ActiveTokens: []string{}}
			for _, t := range got.Tokens {
				result.ActiveTokens = append(result.ActiveTokens, t.String())
			}
			return renderOut(cmd, func(out io.Writer) error {
				tokens := "owns none."
				if n := len(result.ActiveTokens); n > 0 {
					tokens = fmt.Sprintf("owns %d active (%s); revoke one with olivares tokens revoke <token-id>.",
						n, strings.Join(result.ActiveTokens, ", "))
				}
				_, err := fmt.Fprintf(out, "Removed %d passkeys of %s and ended %d sessions.\n"+
					"Next: %s signs in with their password, registers a new passkey and steps up with it.\n"+
					"API tokens are unchanged: %s %s\n",
					result.PasskeysRemoved, email, result.SessionsEnded, email, email, tokens)
				return err
			}, result)
		},
	}
	addServiceStoreFlags(cmd, &dataDir, &engine, &dsn)
	addLocalActorFlags(cmd, &actorFlag, &reasonFlag)
	cmd.Flags().StringVar(&email, "email", "", "REQUIRED: the email of the person who lost their passkey")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm removing that person's passkeys and ending their sessions")
	return cmd
}

// adminPasswordResult is what `admin password` reports: the account id, no email (PII), and the
// one-time password, shown once.
type adminPasswordResult struct {
	UserID   string `json:"user_id"`
	Password string `json:"one_time_password"`
}

func adminPasswordCmd() *cobra.Command {
	var dataDir, engine, dsn, email, actorFlag, reasonFlag string
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "password",
		Short:       "Give a person a one-time password and end their sessions",
		Long: "password is the way back for someone who cannot sign in with a password: one who\n" +
			"signs in only through an identity provider this build does not carry (single sign-on\n" +
			"in Olivares AI Community), or one who lost their password. In one audited\n" +
			"transaction it sets a one-time password, which the person changes at their next\n" +
			"sign-in, and ends their sessions. Nothing else changes: not their passkeys, their API\n" +
			"tokens, their roles or anyone else. The password is printed once; give it to the\n" +
			"person over a channel you trust.",
		Example: "  olivares admin password --email ops@example.com --actor ops-oncall --reason \"signs in only through SSO\" --yes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(email) == "" {
				return sessionCLIUsage("provide --email")
			}
			if !yes {
				return sessionCLIUsage("this sets a one-time password for " + email + " and ends their sessions: pass --yes")
			}
			eng, err := auditBoot(cmd, dataDir, engine, dsn)
			if err != nil {
				return err
			}
			defer func() { _ = eng.Close() }()
			op, err := requireLocalActor(viaCLIAdminPassword, actorFlag, reasonFlag)
			if err != nil {
				return err
			}
			uid, err := resolveUserID(cmd.Context(), eng, "", email)
			if err != nil {
				return err
			}
			password, err := oneTimePassword()
			if err != nil {
				return err
			}
			if err := eng.authr.SetPassword(cmd.Context(), op, uid, password); err != nil {
				return err
			}
			result := adminPasswordResult{UserID: uid.String(), Password: password}
			return renderOut(cmd, func(out io.Writer) error {
				r := renderTo(out)
				r.Line(fmt.Sprintf("Set a one-time password for %s and ended their sessions: %s", email, result.Password))
				r.Line(fmt.Sprintf("%s signs in with it and chooses their own password at that sign-in.", email))
				return nil
			}, result)
		},
	}
	addServiceStoreFlags(cmd, &dataDir, &engine, &dsn)
	addLocalActorFlags(cmd, &actorFlag, &reasonFlag)
	cmd.Flags().StringVar(&email, "email", "", "REQUIRED: the email of the person who needs a password")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm setting that person's password and ending their sessions")
	return cmd
}

// oneTimePassword is 144 random bits, written in 24 URL-safe characters.
func oneTimePassword() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// passwordRecoveryStep is the host-local step that gives an account a password, for one that
// signs in only through an identity provider this build does not carry.
const passwordRecoveryStep = "olivares admin password --email <email> --actor <who> --reason <why> --yes"

// adminPasswordlessAccount is one row of `admin passwordless`: a host-local read, so it names
// the email the next step needs.
type adminPasswordlessAccount struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name,omitempty"`
}

func adminPasswordlessCmd() *cobra.Command {
	var dataDir, engine, dsn string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "passwordless",
		Short:       "List the active accounts that have no password",
		Long: "passwordless lists the active accounts that have no password: they sign in only\n" +
			"through an identity provider (single sign-on, a directory). Where this build does not\n" +
			"carry that provider (single sign-on in Olivares AI Community), they cannot sign in\n" +
			"until an administrator on this host gives them a password with `olivares admin\n" +
			"password`. It reads only; `olivares doctor` runs it.",
		Example: "  olivares admin passwordless -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			eng, err := auditBootRO(cmd, dataDir, engine, dsn)
			if err != nil {
				return err
			}
			defer func() { _ = eng.Close() }()
			users, err := eng.authr.PasswordlessAccounts(cmd.Context())
			if err != nil {
				return err
			}
			rows := make([]adminPasswordlessAccount, 0, len(users))
			for _, u := range users {
				rows = append(rows, adminPasswordlessAccount{UserID: u.ID.String(), Email: u.Email, DisplayName: u.DisplayName})
			}
			return renderOut(cmd, func(out io.Writer) error {
				if len(rows) == 0 {
					_, err := fmt.Fprintln(out, "Every active account has a password.")
					return err
				}
				for _, r := range rows {
					if _, err := fmt.Fprintf(out, "%s\t%s\n", r.Email, r.UserID); err != nil {
						return err
					}
				}
				_, err := fmt.Fprintf(out, "Give one a password on this host: %s\n", passwordRecoveryStep)
				return err
			}, rows)
		},
	}
	addServiceStoreFlags(cmd, &dataDir, &engine, &dsn)
	return cmd
}
