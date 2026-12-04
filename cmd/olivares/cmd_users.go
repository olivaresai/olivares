// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

const (
	usersPath            = "/v1/users"
	usersSuperadminsPath = "/v1/users/superadmins"
)

// `olivares users` is the ACCOUNT half of the browser-free first run: the global
// principals a membership is later granted to. It is a thin client over /v1/users
// (core/api/server.go:798), which is superadmin-gated end to end (user:read for the
// listings, user:write to create — handlers_core.go:234,257).
//
// THE TWO VERBS THIS FILE USED TO WITHHOLD, AND WHY WITHHOLDING THEM WAS WRONG.
// POST /v1/users/{id}/disable and /enable are gated on an AAL3 step-up
// (handlers_core.go:306) and this comment used to conclude that no credential the
// CLI can hold reaches AAL3, so a command for them "could only ever exit 3".
//
// Half of that is right and half of it is a legitimate caller shut out. An API
// token genuinely can never pass: its principal sets no assurance level at all
// (core/auth/authenticator.go:223), and a password session is minted at AAL1. But
// a step-up does not mint a new credential — it ELEVATES THE SESSION ROW the
// caller already holds (core/auth/assurance.go:57), for 15 minutes
// (assurance.go:31), and `auth login --token` exists precisely to carry "a session
// you already hold". So a superadmin who ran the WebAuthn/PIV ceremony in the
// console CAN drive these from the CLI, and the only thing stopping them was the
// absence of the command. Withholding it did not protect the gate — requireStepUp
// (core/api/middleware.go:298) protects the gate, and it is untouched here; it
// just denied the operator the surface.
//
// So the verbs exist, and they carry the caller's credential like every other verb
// in this tree. A caller below AAL3 gets the engine's refusal, translated into a
// message that names the ceremony and how to bring an elevated session
// (bootstrapclient.go:138) instead of a bare 403.
func newUsersCmd() *cobra.Command {
	flags := &authClientFlags{}
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "users",
		Short:       "User accounts: list, create, disable, enable, reset a member's password",
		Long: "Manage the global user accounts of this installation. A user is an identity; what it\n" +
			"may DO comes from the tenant memberships granted to it with `olivares members grant`.\n" +
			"Every verb here is superadmin-gated by the engine, but reset-password, which an\n" +
			"administrator of the tenant runs for one of its members.\n\n" +
			"disable/enable also need a signed-in session (`olivares login`), never an API token, and\n" +
			"may ask for an extra check if your administrator turned one on (Settings › Sign-in › Extra check for administrative actions).",
		Example: `  olivares users ls
  olivares users create --email ops@example.com --display-name "Ops" --password-file /run/secrets/pw
  olivares users superadmins
  olivares users reset-password noah@larkspur.example --password-file /run/secrets/temp-pw
  olivares users disable 018f2c2e-0000-7000-8000-000000000002 --yes`,
	}
	flags.addPersistent(root)
	client := bootstrapClient{flags: flags, surface: "users"}
	root.AddCommand(usersListCmd(client), usersCreateCmd(client), usersSuperadminsCmd(client),
		usersDisableCmd(client), usersEnableCmd(client), usersTOTPCmd(client), usersTOTPResetCmd(client),
		usersResetPasswordCmd(client))
	return root
}

// usersResetPasswordCmd is an administrator's reset of a member's forgotten password
// (POST /v1/members/{id}/password): the member signs in with the temporary password and
// chooses their own, and every session of the account ends. The password comes from a
// file or stdin, never from argv.
func usersResetPasswordCmd(client bootstrapClient) *cobra.Command {
	var passwordFile string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "reset-password <email-or-user-id>",
		Short:       "Reset a member's forgotten password to a temporary one",
		Long: "Set a temporary password for a member of the tenant (--tenant, or the current context)\n" +
			"who forgot theirs. The member signs in with it and chooses their own at once, and\n" +
			"every session of the account ends. The password is read from --password-file, or\n" +
			"stdin with --password-file -, never from the command line. The engine refuses a person\n" +
			"on the organization's single sign-on, an account this organization does not hold,\n" +
			"your own account (change it with your account's password change), a member above your\n" +
			"role and a caller confined to a workspace. It needs user:write and a signed-in session\n" +
			"(never an API token), and may ask for the extra check of administrative actions.",
		Example: `  olivares users reset-password noah@larkspur.example --password-file /run/secrets/temp-pw
  printf '%s' "$TEMP_PW" | olivares users reset-password 018f2c2e-0000-7000-8000-000000000002 --password-file -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(passwordFile) == "" {
				return exitcode.New(exitcode.Usage, fmt.Errorf(
					"a temporary password is required: pass --password-file <file> (or - for stdin)"))
			}
			pw, err := readSecretValue(cmd, "", passwordFile)
			if err != nil {
				return err
			}
			if pw == "" {
				return exitcode.New(exitcode.Usage, fmt.Errorf("the password file is empty"))
			}
			id, email, err := memberByEmailOrID(cmd, client, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			path := "/v1/members/" + bootstrapPathID(id) + "/password"
			if _, err := client.expect(cmd, http.MethodPost, path, map[string]any{"password": pw}, http.StatusNoContent); err != nil {
				return redactCoded(err, pw)
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, werr := fmt.Fprintf(out, "password of %s reset; they choose their own at the next sign-in, and their sessions ended\n",
					safeCLIValue(email, pw))
				return werr
			}, map[string]any{"user_id": id, "email": email, "password_reset": true})
		},
	}
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "read the temporary password from a file, or - for stdin")
	return cmd
}

// memberByEmailOrID resolves a member of the tenant by email address or account id
// through the tenant's roster (GET /v1/members), so a refusal names a member, not a guess.
func memberByEmailOrID(cmd *cobra.Command, client bootstrapClient, who string) (id, email string, err error) {
	raw, err := client.expect(cmd, http.MethodGet, "/v1/members", nil, http.StatusOK)
	if err != nil {
		return "", "", err
	}
	var roster struct {
		Items []struct {
			UserID string `json:"user_id"`
			Email  string `json:"email"`
		} `json:"items"`
	}
	if err := decodeBootstrapJSON("users", raw, &roster); err != nil {
		return "", "", err
	}
	for _, m := range roster.Items {
		if m.UserID == who || strings.EqualFold(m.Email, who) {
			return m.UserID, m.Email, nil
		}
	}
	return "", "", exitcode.New(exitcode.NotFound, fmt.Errorf("%s is not a member of this tenant", safeCLIValue(who, "")))
}

// usersDisableCmd and usersEnableCmd drive the superadmin lifecycle: a
// non-destructive, reversible withdrawal of a global principal's access. The
// engine keeps every decision — user:write, the AAL3 step-up, and the deny-closed
// refusal to disable the last active superadmin (auth.ErrLastSuperadmin → 409,
// which this maps to exit 5 through the shared classifier).
func usersDisableCmd(client bootstrapClient) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "disable <user-id>",
		Short:       "Disable a superadmin account (reversible)",
		Long: "Withdraw a superadmin account's access without deleting anything: sessions and tokens\n" +
			"stop authenticating and `users enable` restores it exactly. The engine refuses to\n" +
			"disable the LAST active superadmin — check how many are left with `users superadmins`\n" +
			"first. It needs a signed-in session, never an API token, and may ask for an extra\n" +
			"check if your administrator turned one on.",
		Example: "  olivares users disable 018f2c2e-0000-7000-8000-000000000002 --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirmDestructive(cmd, yes, fmt.Sprintf(
				"disable account %q (its sessions and tokens stop authenticating; this is reversible)",
				safeCLIValue(args[0], ""))); err != nil {
				return err
			}
			return setUserActive(cmd, client, args[0], "disable")
		},
	}
	addYesFlag(cmd, &yes)
	return cmd
}

func usersEnableCmd(client bootstrapClient) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "enable <user-id>",
		Short:       "Re-enable a disabled superadmin account",
		Long: "Restore a superadmin account that `users disable` withdrew. It is the safe direction\n" +
			"and asks for no confirmation; it needs the same signed-in session as `users disable`,\n" +
			"because granting access back is as privileged as withdrawing it.",
		Example: "  olivares users enable 018f2c2e-0000-7000-8000-000000000002",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setUserActive(cmd, client, args[0], "enable")
		},
	}
}

func setUserActive(cmd *cobra.Command, client bootstrapClient, id, verb string) error {
	path := usersPath + "/" + bootstrapPathID(id) + "/" + verb
	raw, err := client.expect(cmd, http.MethodPost, path, nil, http.StatusOK)
	if err != nil {
		return err
	}
	var user cliUserRow
	if err := decodeBootstrapJSON("users", raw, &user); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		_, werr := fmt.Fprintf(out, "account %s (%s) is now %s\n",
			safeCLIValue(user.ID, ""), safeCLIValue(user.Email, ""), safeCLIValue(user.Status, ""))
		return werr
	}, json.RawMessage(raw))
}

// cliUserRow mirrors core/api UserDTO — never a password hash, by construction of
// the server DTO (dto.go:150).
type cliUserRow struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	DisplayName  string `json:"display_name,omitempty"`
	Status       string `json:"status"`
	IsSuperadmin bool   `json:"is_superadmin"`
	CreatedAt    string `json:"created_at"`
}

type cliUserList struct {
	Items   []cliUserRow `json:"items"`
	Cursor  string       `json:"cursor,omitempty"`
	HasMore bool         `json:"has_more,omitempty"`
}

func usersListCmd(client bootstrapClient) *cobra.Command {
	var limit int
	var cursor string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the global user accounts",
		Long: "List every user account known to this installation, with its status and whether it is\n" +
			"a superadmin. The engine authorizes this as a system read (user:read); a caller without\n" +
			"it is refused there, not here.",
		Example: `  olivares users ls
  olivares users ls -o json
  olivares users ls --limit 100`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet,
				usersPath+listQuerySuffix(limit, cursor), nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderUserList(cmd, raw, "no user accounts exist yet")
		},
	}
	addListPageFlags(cmd, &limit, &cursor)
	return cmd
}

func usersSuperadminsCmd(client bootstrapClient) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "superadmins",
		Short:       "List the superadmin accounts and whether each is active",
		Long: "List every superadmin account with its active/inactive status — the read side of the\n" +
			"superadmin lifecycle. Use it before `users disable`: the engine refuses to disable the\n" +
			"last active superadmin, and this is how you see how many are left.",
		Example: "  olivares users superadmins",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.expect(cmd, http.MethodGet, usersSuperadminsPath, nil, http.StatusOK)
			if err != nil {
				return err
			}
			return renderUserList(cmd, raw, "no superadmin accounts exist yet")
		},
	}
}

func usersCreateCmd(client bootstrapClient) *cobra.Command {
	var email, displayName, password, passwordFile, memberOf, role string
	var superadmin bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "create",
		Short:       "Create a global user account (superadmin)",
		Long: "Create a user account. Give it a password with --password-file (a file, or - to read\n" +
			"stdin) so the secret never appears in the process table or the shell history; --password\n" +
			"exists for parity with the rest of the CLI and warns when used. --member-of grants the\n" +
			"account its first tenant membership (at --role) in the same transaction; an account that\n" +
			"already exists is never joined to a tenant later without its holder's consent.",
		Example: `  olivares users create --email ops@example.com --display-name "Ops" --password-file /run/secrets/pw \
    --member-of <tenant-id> --role admin
  printf '%s' "$PW" | olivares users create --email ops@example.com --password-file -`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			email = strings.TrimSpace(email)
			if email == "" {
				return exitcode.New(exitcode.Usage, fmt.Errorf("--email is required"))
			}
			pw, err := readSecretValue(cmd, password, passwordFile)
			if err != nil {
				return err
			}
			// The house helper (cmd_secrets.go:253) prefers the FILE when both are
			// given; warn on the flag form either way, because the value is visible
			// in `ps` for as long as the process lives.
			if password != "" {
				fmt.Fprintln(cmd.ErrOrStderr(),
					"WARNING: --password puts the secret in this host's process table; prefer --password-file (or - for stdin)")
			}
			if pw == "" {
				return exitcode.New(exitcode.Usage, fmt.Errorf(
					"a password is required: pass --password-file <file> (or - for stdin)"))
			}
			body := map[string]any{"email": email, "password": pw}
			if displayName != "" {
				body["display_name"] = displayName
			}
			if superadmin {
				body["superadmin"] = true
			}
			if t := strings.TrimSpace(memberOf); t != "" {
				role = strings.TrimSpace(role)
				if !isKnownTokenRole(role) {
					return exitcode.New(exitcode.Usage, fmt.Errorf(
						"--role must be one of viewer, member, editor, admin, owner (got %q)", role))
				}
				body["tenant"], body["role"] = t, role
			}
			raw, err := client.expect(cmd, http.MethodPost, usersPath, body, http.StatusCreated)
			if err != nil {
				// The password traveled in this request body. Nothing in the engine's
				// error envelope echoes it, but an intermediary's error page could, so
				// scrub it from anything that reaches the operator's terminal or logs.
				return redactCoded(err, pw)
			}
			var user cliUserRow
			if err := decodeBootstrapJSON("users", raw, &user); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "created user %s (id %s, superadmin %t)\n",
					safeCLIValue(user.Email, pw), safeCLIValue(user.ID, pw), user.IsSuperadmin)
				if err != nil {
					return err
				}
				if strings.TrimSpace(memberOf) != "" {
					_, err = fmt.Fprintf(out, "→ member of tenant %s with the role %q\n",
						safeCLIValue(memberOf, pw), safeCLIValue(role, pw))
					return err
				}
				_, err = fmt.Fprintln(out,
					"→ it holds no membership and can do nothing; a tenant cannot join an existing account "+
						"without its holder's consent, so give the first membership at creation (--member-of)")
				return err
			}, json.RawMessage(raw))
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "email address that identifies the account (required)")
	cmd.Flags().StringVar(&displayName, "display-name", "", "human name shown in the console and audit ledger")
	cmd.Flags().StringVar(&password, "password", "", "initial password (prefer --password-file: this form is visible in the process table)")
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "read the initial password from a file, or - for stdin")
	cmd.Flags().BoolVar(&superadmin, "superadmin", false, "create the account as a cross-tenant superadmin (the engine accepts this only from a superadmin)")
	cmd.Flags().StringVar(&memberOf, "member-of", "", "grant the account its first membership in this tenant, in the same transaction")
	cmd.Flags().StringVar(&role, "role", "viewer", "role of the first membership: viewer, member, editor, admin or owner (with --member-of)")
	_ = cmd.RegisterFlagCompletionFunc("role", completeTokenRole)
	return cmd
}

func renderUserList(cmd *cobra.Command, raw []byte, emptyNote string) error {
	var list cliUserList
	if err := decodeBootstrapJSON("users", raw, &list); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		if len(list.Items) == 0 {
			_, err := fmt.Fprintln(out, emptyNote)
			return err
		}
		tbl := termrender.Table{Header: []string{"id", "email", "display name", "status", "superadmin", "created"}}
		for _, u := range list.Items {
			tbl.Rows = append(tbl.Rows, []string{
				safeCLIValue(u.ID, ""), safeCLIValue(u.Email, ""),
				orDash(safeCLIValue(u.DisplayName, "")), safeCLIValue(u.Status, ""),
				flagCell(u.IsSuperadmin), safeCLIValue(u.CreatedAt, ""),
			})
		}
		renderTo(out).Table(tbl)
		return writeMorePages(out, list.HasMore, list.Cursor)
	}, json.RawMessage(raw))
}
