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
	"github.com/olivaresai/olivares/core/auth"
)

// `olivares vault shared`: the organization's shared vaults (Olivares AI Business), over the
// routes the console's Vault › Shared vaults uses. Their items are read and written with the
// personal vault's own commands and --vault <name>.
const sharedVaultsPath = "/v1/m/governance/vaults"

type sharedVaultRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Role    string `json:"role,omitempty"`
	ShareBy string `json:"share_by"`
}

type sharedVaultShareRow struct {
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
	Name        string `json:"name,omitempty"`
	Department  string `json:"department,omitempty"`
	Role        string `json:"role"`
	GrantedBy   string `json:"granted_by,omitempty"`
}

func newVaultSharedCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "shared",
		Short:       "Shared vaults: secrets people read, shared with people, groups and departments",
		Long: "A shared vault holds items that the people it is shared with read back, each with the\n" +
			"role they were given: viewer reads, editor also writes, owner also shares. It is\n" +
			"Olivares AI Business. Its items are listed, read and written with `vault ls`, `vault get`\n" +
			"and `vault put` and --vault <name>.\n" + vaultExitCodes,
		Example: "  olivares vault shared ls\n" +
			"  olivares vault shared share \"Finance Vault\" --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13 --role viewer\n" +
			"  olivares vault get --vault \"Finance Vault\" bank",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(vaultSharedListCmd(flags), vaultSharedCreateCmd(flags), vaultSharedSharesCmd(flags),
		vaultSharedShareCmd(flags), vaultSharedUnshareCmd(flags))
	return cmd
}

// sharedVaults lists the shared vaults the caller holds a role at.
func sharedVaults(cmd *cobra.Command, cfg agentClientConfig) ([]sharedVaultRow, error) {
	_, body, err := cfg.do(cmd.Context(), http.MethodGet, sharedVaultsPath, nil)
	if err != nil {
		return nil, redactCoded(err, cfg.token)
	}
	var list struct {
		Vaults []sharedVaultRow `json:"vaults"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, exitcode.New(exitcode.Server, fmt.Errorf("decode the shared vaults: %w", err))
	}
	return list.Vaults, nil
}

// sharedVaultID is the id of the shared vault arg names, by its id or its name.
func sharedVaultID(cmd *cobra.Command, cfg agentClientConfig, arg string) (string, error) {
	vaults, err := sharedVaults(cmd, cfg)
	if err != nil {
		return "", err
	}
	var named []sharedVaultRow
	for _, v := range vaults {
		if v.ID == arg {
			return v.ID, nil
		}
		if v.Name == arg {
			named = append(named, v)
		}
	}
	switch len(named) {
	case 1:
		return named[0].ID, nil
	case 0:
		return "", sentence(exitcode.NotFound, "No shared vault named %s is shared with you. List them: olivares vault shared ls", termSafe(arg))
	}
	return "", sentence(exitcode.Usage, "%d shared vaults are named %s. Name it by its id: olivares vault shared ls -o json", len(named), termSafe(arg))
}

// sharedVaultPrefix is the vault/<vault-id>/ prefix of the items of the shared vault arg names.
func sharedVaultPrefix(cmd *cobra.Command, cfg agentClientConfig, arg string) (string, error) {
	id, err := sharedVaultID(cmd, cfg, arg)
	if err != nil {
		return "", err
	}
	return auth.PersonalVaultPrefix + id + "/", nil
}

func vaultSharedListCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the shared vaults you hold a role at",
		Long:        "ls prints each shared vault you were given, with your role and who may share it.\n" + vaultExitCodes,
		Example:     "  olivares vault shared ls -o json",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			vaults, err := sharedVaults(cmd, cfg)
			if err != nil {
				return err
			}
			table := termrender.Table{
				Header: []string{"vault", "id", "your-role", "shared-by"},
				Empty:  "No shared vault is shared with you.",
			}
			for _, v := range vaults {
				table.Rows = append(table.Rows, []string{termSafe(v.Name), termSafe(v.ID), observeCell(v.Role), observeCell(v.ShareBy)})
			}
			return renderOut(cmd, func(w io.Writer) error {
				renderTo(w).Table(table)
				return nil
			}, vaults)
		},
	}
}

func vaultSharedCreateCmd(flags *authClientFlags) *cobra.Command {
	var shareBy string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "create <name>",
		Short:       "Make a shared vault; you are its owner",
		Long: "create makes an empty shared vault. Its maker is its owner. --share-by editor lets its\n" +
			"editors share it too; by default only its owners do.\n" + vaultExitCodes,
		Example: "  olivares vault shared create \"Finance Vault\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			body := map[string]string{"name": args[0]}
			if shareBy != "" {
				body["share_by"] = shareBy
			}
			_, raw, err := cfg.do(cmd.Context(), http.MethodPost, sharedVaultsPath, body, http.StatusCreated)
			if err != nil {
				return redactCoded(err, cfg.token)
			}
			var v sharedVaultRow
			if err := json.Unmarshal(raw, &v); err != nil {
				return exitcode.New(exitcode.Server, fmt.Errorf("decode the new vault: %w", err))
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Made the shared vault %s (%s).\n", termSafe(v.Name), termSafe(v.ID))
				return err
			}, v)
		},
	}
	cmd.Flags().StringVar(&shareBy, "share-by", "", "who may share it: owner (the default) or editor")
	return cmd
}

func vaultSharedSharesCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "shares <vault>",
		Short:       "Whom a shared vault is shared with",
		Long:        "shares prints each person, group and department the vault is shared with, and their role.\n" + vaultExitCodes,
		Example:     "  olivares vault shared shares \"Finance Vault\"",
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			id, err := sharedVaultID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			_, raw, err := cfg.do(cmd.Context(), http.MethodGet, sharedVaultsPath+"/"+url.PathEscape(id)+"/shares", nil)
			if err != nil {
				return redactCoded(err, cfg.token)
			}
			var got struct {
				Shares []sharedVaultShareRow `json:"shares"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				return exitcode.New(exitcode.Server, fmt.Errorf("decode the shares: %w", err))
			}
			table := termrender.Table{
				Header: []string{"name", "kind", "id", "department", "role"},
				Empty:  "The vault is shared with nobody yet.",
			}
			for _, s := range got.Shares {
				table.Rows = append(table.Rows, []string{observeCell(s.Name), s.SubjectKind, termSafe(s.SubjectRef), observeCell(s.Department), s.Role})
			}
			return renderOut(cmd, func(w io.Writer) error {
				renderTo(w).Table(table)
				return nil
			}, got.Shares)
		},
	}
}

func vaultSharedShareCmd(flags *authClientFlags) *cobra.Command {
	var who secretGrantSubjectFlags
	var role string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "share <vault>",
		Short:       "Share a vault with a person, a group or a department",
		Long: "share gives one person, directory group or department a role at the vault: viewer reads\n" +
			"its items, editor also writes them, owner also shares the vault. Sharing again changes the\n" +
			"role.\n" + vaultExitCodes,
		Example: "  olivares vault shared share \"Finance Vault\" --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13 --role viewer",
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
			id, err := sharedVaultID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			subject["role"] = strings.TrimSpace(role)
			_, raw, err := cfg.do(cmd.Context(), http.MethodPut, sharedVaultsPath+"/"+url.PathEscape(id)+"/shares", subject)
			if err != nil {
				return redactCoded(err, cfg.token)
			}
			var s sharedVaultShareRow
			if err := json.Unmarshal(raw, &s); err != nil {
				return exitcode.New(exitcode.Server, fmt.Errorf("decode the share: %w", err))
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Shared %s with %s %s as %s.\n", termSafe(args[0]), subject["subject_kind"], termSafe(subject["subject_ref"]), termSafe(s.Role))
				return err
			}, s)
		},
	}
	who.add(cmd)
	cmd.Flags().StringVar(&role, "role", "viewer", "viewer, editor or owner")
	return cmd
}

func vaultSharedUnshareCmd(flags *authClientFlags) *cobra.Command {
	var who secretGrantSubjectFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "unshare <vault>",
		Short:       "End a vault's share with a person, a group or a department",
		Long:        "unshare ends one share. The items stay in the vault; that subject no longer reads them.\n" + vaultExitCodes,
		Example:     "  olivares vault shared unshare \"Finance Vault\" --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13",
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := who.subject()
			if err != nil {
				return err
			}
			cfg, err := mcpClient(cmd, flags)
			if err != nil {
				return err
			}
			id, err := sharedVaultID(cmd, cfg, args[0])
			if err != nil {
				return err
			}
			if _, _, err := cfg.do(cmd.Context(), http.MethodDelete, sharedVaultsPath+"/"+url.PathEscape(id)+"/shares", subject, http.StatusNoContent); err != nil {
				return redactCoded(err, cfg.token)
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Ended the share of %s with %s %s.\n", termSafe(args[0]), subject["subject_kind"], termSafe(subject["subject_ref"]))
				return err
			}, map[string]any{"vault": id, "subject_kind": subject["subject_kind"], "subject_ref": subject["subject_ref"], "revoked": true})
		},
	}
	who.add(cmd)
	return cmd
}
