// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// `olivares governance rbac` — WHO CAN DO WHAT, and with what vocabulary.
//
// Eight read routes, none of which paged or filtered before this: every one returns its whole
// set. That is not an omission to fix here — it is what the handlers do (`loadScopedGrants` reads
// them all and sorts), so declaring --limit/--cursor would be a wrong answer rather than a
// missing one.
//
// ⭐ AND THE PAIRING WORTH KNOWING, because it is the question an operator actually has:
// `governance pdp active` reports `grants_expired` — this process is past its offline-staleness
// bound, so POSITIVE grants abstain while forbid rules stay enforced. `rbac grants` is what says
// WHICH grants those were. One says the permits stopped counting; the other says what stopped
// counting. Neither is readable without the other, so each one's help points at its half.
func governanceRBACCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "rbac",
		Short:       "Who can do what: the grant vocabulary, the custom roles and the scoped grants",
		Long: "rbac reads the authorization model: the vocabulary a grant may be built from\n" +
			"(`catalog`), what you yourself may delegate (`delegation-authority`), the custom roles\n" +
			"and permission groups, the scoped grants in force, and the inheritance filters that\n" +
			"stop rights from above a node (`filters`, the one verb here that also sets).\n\n" +
			"Pairs with `governance pdp active`: that one says whether positive grants have expired,\n" +
			"this one says which grants they were. `rights` says what one subject holds at one node.",
		Example: "  olivares governance rbac grants ls\n" +
			"  olivares governance rbac catalog -o json\n" +
			"  olivares governance rbac rights agent <agent-id> --subject <user-id>",
	}
	cmd.AddCommand(
		rbacCatalogCmd(flags), rbacDelegationCmd(flags),
		rbacRolesCmd(flags), rbacPermGroupsCmd(flags), rbacGrantsCmd(flags),
		rbacFiltersCmd(flags), rbacRightsCmd(flags),
	)
	return cmd
}

type cliRBACCatalog struct {
	Kinds        []string `json:"kinds"`
	TreeKinds    []string `json:"tree_kinds"`
	Permissions  []string `json:"permissions"`
	Verbs        []string `json:"verbs"`
	BuiltinRoles []string `json:"builtin_roles"`
	ScopeTrees   []string `json:"scope_trees"`
	SubjectKinds []string `json:"subject_kinds"`
}

// rbacCatalogCmd — the vocabulary, and the ONE distinction the module warns about.
//
// `kinds` and `tree_kinds` are not the same list and the difference is not cosmetic: a module
// permission is grantable WITHOUT being a scope-tree node, so a picker that reads only `kinds`
// offers combinations validateScopeRefs then rejects. The text view therefore prints them as
// separate rows and says which one a scope picker must filter on — printing them merged would
// reproduce the exact bug the module documents.
func rbacCatalogCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "catalog",
		Short:       "The vocabulary a grant can be built from",
		Example: "  olivares governance rbac catalog\n" +
			"  olivares governance rbac catalog -o json",
		Long: "Every value a scoped grant may use: grantable kinds, the subset that lives in the\n" +
			"scope tree, the module permissions, the verbs, the built-in roles and the subject kinds.\n\n" +
			"KINDS and TREE-KINDS are different on purpose. A module permission is grantable without\n" +
			"being a scope-tree node, so a scope picker must filter on TREE-KINDS: filtering on KINDS\n" +
			"offers combinations the engine will reject.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet, path: "/rbac/catalog",
			}.do(cmd)
			if err != nil {
				return err
			}
			var c cliRBACCatalog
			if err := res.decode(&c); err != nil {
				return err
			}
			fields := make([]termrender.Field, 0, 7)
			for _, row := range []struct {
				label string
				vals  []string
			}{
				{"kinds (grantable)", c.Kinds},
				{"tree-kinds (scope picker)", c.TreeKinds},
				{"module permissions", c.Permissions},
				{"verbs", c.Verbs},
				{"built-in roles", c.BuiltinRoles},
				{"scope trees", c.ScopeTrees},
				{"subject kinds", c.SubjectKinds},
			} {
				fields = append(fields, termrender.Field{
					Key: row.label, Value: observeCell(strings.Join(row.vals, " ")),
				})
			}
			return renderFieldsOut(cmd, fields, observeJSON(res.raw))
		},
	}
}

type cliDelegationDomain struct {
	ScopeTree   string   `json:"scope_tree"`
	ScopeRef    string   `json:"scope_ref,omitempty"`
	ScopeClass  string   `json:"scope_class,omitempty"`
	Permissions []string `json:"permissions"`
}

type cliDelegationAuthority struct {
	Superadmin bool                  `json:"superadmin"`
	Domains    []cliDelegationDomain `json:"domains"`
}

// rbacDelegationCmd — what YOU may hand to someone else, which is not what you may do.
func rbacDelegationCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "delegation-authority",
		Short:       "What the calling principal may delegate, and where",
		Example:     "  olivares governance rbac delegation-authority",
		Long: "The domains in which you may create grants for others. This is a different question\n" +
			"from what you may DO: holding a permission does not imply being able to hand it on.\n\n" +
			"A superadmin answer means the domain list is not the bound.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet,
				path: "/rbac/delegation-authority",
			}.do(cmd)
			if err != nil {
				return err
			}
			var d cliDelegationAuthority
			if err := res.decode(&d); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				if d.Superadmin {
					if _, err := fmt.Fprintln(out,
						"superadmin: yes — the domains below do not bound what you may delegate"); err != nil {
						return err
					}
				}
				t := termrender.Table{
					Header: []string{"scope-tree", "ref", "class", "permissions"},
					Empty:  "no delegation domain",
				}
				for _, x := range d.Domains {
					t.Rows = append(t.Rows, []string{
						observeCell(x.ScopeTree), observeCell(x.ScopeRef),
						observeCell(x.ScopeClass), observeCell(strings.Join(x.Permissions, " ")),
					})
				}
				renderTo(out).Table(t)
				return nil
			}, observeJSON(res.raw))
		},
	}
}

type cliCustomRole struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	BaseRole    string   `json:"base_role,omitempty"`
	Permissions []string `json:"permissions"`
	Groups      []string `json:"groups,omitempty"`
	Excludes    []string `json:"excludes,omitempty"`
	CreatedBy   string   `json:"created_by,omitempty"`
}

type cliCustomRoleList struct {
	Items []cliCustomRole `json:"items"`
}

func rbacRolesCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "roles",
		Short:       "Custom roles: what each one grants, and what it takes away",
		Long: "The tenant's own roles, as opposed to the built-in ones. A custom role is a permission\n" +
			"set plus an EXCLUDES list, and the exclusions are the half that surprises: a role can\n" +
			"subtract a permission its group grants, so reading the grants alone tells you less than\n" +
			"you think.",
		Example: "  olivares governance rbac roles ls\n" +
			"  olivares governance rbac roles get incident-responder",
	}
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Short:       "List the custom roles",
		Example: "  olivares governance rbac roles ls\n" +
			"  olivares governance rbac roles ls -o json",
		Long: "The tenant's custom roles. EXCLUDES is the column to read twice: a role can subtract\n" +
			"from its base, so the permission list alone does not tell you what it grants.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet, path: "/rbac/roles",
			}.do(cmd)
			if err != nil {
				return err
			}
			var list cliCustomRoleList
			if err := res.decode(&list); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				t := termrender.Table{
					Header: []string{"name", "base", "permissions", "groups", "excludes", "created-by"},
					Empty:  "no custom role",
				}
				for _, r := range list.Items {
					t.Rows = append(t.Rows, []string{
						observeCell(r.Name), observeCell(r.BaseRole),
						strconv.Itoa(len(r.Permissions)), strconv.Itoa(len(r.Groups)),
						strconv.Itoa(len(r.Excludes)), observeCell(r.CreatedBy),
					})
				}
				renderTo(out).Table(t)
				return nil
			}, observeJSON(res.raw))
		},
	})
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "get <name>",
		Short:       "One custom role, with its full permission set",
		Long: "One role in full. `excludes` is printed even when empty, so an absent exclusion list is\n" +
			"visible rather than inferred from a missing line: a role that subtracts nothing and a\n" +
			"role whose exclusions you failed to notice look identical otherwise.",
		Example: "  olivares governance rbac roles get incident-responder",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet,
				path: "/rbac/roles/" + url.PathEscape(args[0]),
			}.do(cmd)
			if err != nil {
				return err
			}
			var r cliCustomRole
			if err := res.decode(&r); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				return rbacRenderRole(out, r)
			}, observeJSON(res.raw))
		},
	})
	return cmd
}

// rbacRenderRole prints EXCLUDES even when empty. A role that subtracts nothing and a role whose
// subtractions were not reported look identical if the line is omitted, and that is the field
// that decides what the role actually grants.
func rbacRenderRole(out io.Writer, r cliCustomRole) error {
	fields := []termrender.Field{
		{Key: "name", Value: observeCell(r.Name)},
		{Key: "display", Value: observeCell(r.DisplayName)},
		{Key: "base role", Value: observeCell(r.BaseRole)},
	}
	if r.Description != "" {
		fields = append(fields, termrender.Field{Key: "description", Value: r.Description})
	}
	for _, row := range []struct {
		label string
		vals  []string
	}{{"permissions", r.Permissions}, {"groups", r.Groups}, {"excludes", r.Excludes}} {
		v := strings.Join(row.vals, " ")
		if v == "" {
			v = "(none)"
		}
		fields = append(fields, termrender.Field{Key: row.label, Value: v})
	}
	fields = append(fields, termrender.Field{Key: "created by", Value: observeCell(r.CreatedBy)})
	renderTo(out).Fields(fields)
	return nil
}

type cliPermGroup struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Permissions []string `json:"permissions"`
	CreatedBy   string   `json:"created_by,omitempty"`
}

type cliPermGroupList struct {
	Items []cliPermGroup `json:"items"`
}

func rbacPermGroupsCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "permission-groups",
		Short:       "Named bundles of permissions that roles reuse",
		Long: "A permission group is a named set of permissions that roles include by reference, so a\n" +
			"change to the group reaches every role that uses it. Read this before editing a role:\n" +
			"the permission you are looking for may come from a group rather than from the role.",
		Example: "  olivares governance rbac permission-groups ls\n" +
			"  olivares governance rbac permission-groups get on-call",
	}
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Short:       "List the permission groups",
		Long: "Every permission group with the count of permissions it carries. Use `get` for the\n" +
			"members: this listing answers which groups exist, not what is in them.",
		Example: "  olivares governance rbac permission-groups ls",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet, path: "/rbac/permission-groups",
			}.do(cmd)
			if err != nil {
				return err
			}
			var list cliPermGroupList
			if err := res.decode(&list); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				t := termrender.Table{
					Header: []string{"name", "display", "permissions", "created-by"},
					Empty:  "no permission group",
				}
				for _, g := range list.Items {
					t.Rows = append(t.Rows, []string{
						observeCell(g.Name), observeCell(g.DisplayName),
						strconv.Itoa(len(g.Permissions)), observeCell(g.CreatedBy),
					})
				}
				renderTo(out).Table(t)
				return nil
			}, observeJSON(res.raw))
		},
	})
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "get <name>",
		Short:       "One permission group, with its members",
		Long: "One group with its full permission list and its description. The description is printed\n" +
			"as `-` when absent rather than omitted, so a group WITH a description and one without\n" +
			"are not identical on screen.",
		Example: "  olivares governance rbac permission-groups get on-call",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet,
				path: "/rbac/permission-groups/" + url.PathEscape(args[0]),
			}.do(cmd)
			if err != nil {
				return err
			}
			var g cliPermGroup
			if err := res.decode(&g); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				v := strings.Join(g.Permissions, " ")
				if v == "" {
					v = "(none)"
				}
				// `description` is decoded and the engine populates it, so leaving it out of the
				// text view made a group WITH a description and one without look identical — the
				// same defect the empty `excludes` line above exists to avoid. Printed through
				// observeCell so an absent one shows as "-" instead of a blank the eye skips.
				_, err := fmt.Fprintf(out, "name:        %s\ndisplay:     %s\ndescription: %s\npermissions: %s\ncreated by:  %s\n",
					observeCell(g.Name), observeCell(g.DisplayName), observeCell(g.Description), v, observeCell(g.CreatedBy))
				return err
			}, observeJSON(res.raw))
		},
	})
	return cmd
}

type cliScopedGrant struct {
	ID          string `json:"id,omitempty"`
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
	Role        string `json:"role"`
	RoleCustom  bool   `json:"role_custom,omitempty"`
	ScopeTree   string `json:"scope_tree"`
	ScopeRef    string `json:"scope_ref,omitempty"`
	ScopeClass  string `json:"scope_class,omitempty"`
	Note        string `json:"note,omitempty"`
	CreatedBy   string `json:"created_by,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

type cliScopedGrantList struct {
	Items []cliScopedGrant `json:"items"`
}

func rbacGrantsCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "grants",
		Short:       "The scoped grants in force: who holds what, where",
		Example: "  olivares governance rbac grants ls\n" +
			"  olivares governance rbac grants get g-4711\n" +
			"  olivares governance rbac grants add --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13 --folder \"Finance reports\" --role editor",
		Long: "Read with `governance pdp active`: that verb says whether positive grants have\n" +
			"expired past the offline-staleness bound, and this one says which grants those are.",
	}
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Short:       "List every scoped grant",
		Example: "  olivares governance rbac grants ls\n" +
			"  olivares governance rbac grants ls -o json",
		Long: "The whole set, sorted by the engine. The route takes no filter and no cursor, so the\n" +
			"columns are the filter: SUBJECT is who, ROLE is what, and SCOPE is where it applies.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet, path: "/rbac/grants",
			}.do(cmd)
			if err != nil {
				return err
			}
			var list cliScopedGrantList
			if err := res.decode(&list); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				t := termrender.Table{
					Header: []string{"id", "subject", "kind", "role", "custom", "scope-tree", "scope-ref", "class"},
					Empty:  "no scoped grant",
				}
				for _, g := range list.Items {
					custom := "no"
					if g.RoleCustom {
						custom = "yes"
					}
					t.Rows = append(t.Rows, []string{
						observeCell(g.ID), observeCell(g.SubjectRef), observeCell(g.SubjectKind),
						observeCell(g.Role), custom, observeCell(g.ScopeTree),
						observeCell(g.ScopeRef), observeCell(g.ScopeClass),
					})
				}
				renderTo(out).Table(t)
				if len(list.Items) == 0 {
					return nil
				}
				_, err := fmt.Fprintf(out, "%d grant(s)\n", len(list.Items))
				return err
			}, observeJSON(res.raw))
		},
	})
	cmd.AddCommand(&cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "get <id>",
		Short:       "One scoped grant",
		Long: "One grant: its holder, the scope it applies in, what it grants and who issued it. Read\n" +
			"it beside `governance pdp active`, which says whether positive grants are in force at\n" +
			"all — a grant that exists and a grant that is being honored are different facts.",
		Example: "  olivares governance rbac grants get g-4711",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodGet,
				path: "/rbac/grants/" + url.PathEscape(args[0]),
			}.do(cmd)
			if err != nil {
				return err
			}
			var g cliScopedGrant
			if err := res.decode(&g); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				custom := "no"
				if g.RoleCustom {
					custom = "YES — see `governance rbac roles get`"
				}
				if _, err := fmt.Fprintf(out,
					"id:          %s\nsubject:     %s (%s)\nrole:        %s\ncustom role: %s\nscope:       %s %s %s\ncreated by:  %s\n",
					observeCell(g.ID), observeCell(g.SubjectRef), observeCell(g.SubjectKind),
					observeCell(g.Role), custom, observeCell(g.ScopeTree),
					observeCell(g.ScopeRef), observeCell(g.ScopeClass), observeCell(g.CreatedBy)); err != nil {
					return err
				}
				if g.ExpiresAt != "" {
					if _, err := fmt.Fprintf(out, "expires:     %s\n", g.ExpiresAt); err != nil {
						return err
					}
				}
				if g.Note != "" {
					_, err := fmt.Fprintf(out, "note:        %s\n", g.Note)
					return err
				}
				return nil
			}, observeJSON(res.raw))
		},
	})
	cmd.AddCommand(rbacGrantsAddCmd(flags), rbacGrantsRemoveCmd(flags))
	return cmd
}

// rbacGrantsAddCmd grants a folder to a person, a directory group or a department: the
// same route and refusal as Files › Grant access in the console.
func rbacGrantsAddCmd(flags *authClientFlags) *cobra.Command {
	var who secretGrantSubjectFlags
	var folder, role, expires, note string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "add",
		Short:       "Grant a folder to a person, a group or a department",
		Long: "add grants one registered folder, to read (--role viewer) or to work (--role editor), to a\n" +
			"person (--user), a directory group (--group) or a department (--department). --folder takes\n" +
			"the folder's name as Files shows it, or its resource id. Granting a folder to a person is\n" +
			"Olivares AI Engineer; to a group or a department, and an end date (--expires),\n" +
			"Olivares AI Business. The engine refuses what this edition does not hold, and a folder\n" +
			"that holds the server's own data.",
		Example: "  olivares governance rbac grants add --department 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13 --folder \"Finance reports\" --role editor\n" +
			"  olivares governance rbac grants add --user 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b11 --folder \"Finance reports\" --role viewer",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			subject, err := who.subject()
			if err != nil {
				return err
			}
			if strings.TrimSpace(folder) == "" || strings.TrimSpace(role) == "" {
				return sentence(exitcode.Usage, "Name the folder and the access: --folder <name or id> --role viewer|editor.")
			}
			resource, err := grantFolderResource(cmd, flags, folder)
			if err != nil {
				return err
			}
			body := map[string]string{
				"subject_kind": subject["subject_kind"], "subject_ref": subject["subject_ref"],
				"role": role, "scope_tree": "folder", "scope_ref": resource,
			}
			if expires != "" {
				body["expires_at"] = expires
			}
			if note != "" {
				body["note"] = note
			}
			res, err := observeCall{
				flags: flags, ns: governanceNS, method: http.MethodPost, path: "/rbac/grants", body: body,
			}.do(cmd)
			if err != nil {
				return err
			}
			var g cliScopedGrant
			if err := res.decode(&g); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "Granted %s as %s to %s %s: grant %s.\n", termSafe(folder),
					observeCell(g.Role), observeCell(g.SubjectKind), observeCell(g.SubjectRef), observeCell(g.ID))
				return err
			}, observeJSON(res.raw))
		},
	}
	who.add(cmd)
	cmd.Flags().StringVar(&folder, "folder", "", "the folder's name, as Files shows it, or its resource id")
	cmd.Flags().StringVar(&role, "role", "", "viewer to read, editor to work")
	cmd.Flags().StringVar(&expires, "expires", "", "when the grant ends, RFC 3339 (Olivares AI Business)")
	cmd.Flags().StringVar(&note, "note", "", "why it was granted, for the people who review it")
	return cmd
}

// grantFolderResource is the resource id of the registered folder arg names: by resource id,
// workspace reference or name, as the caller's folder list reports it.
func grantFolderResource(cmd *cobra.Command, flags *authClientFlags, arg string) (string, error) {
	type folderRow struct {
		Ref        string `json:"workspace_ref"`
		ResourceID string `json:"resource_id"`
		Name       string `json:"name"`
	}
	var named []folderRow
	q := url.Values{"pagination": {"cursor"}, "limit": {"200"}}
	for {
		res, err := observeCall{flags: flags, ns: "sessions", method: http.MethodGet, path: "/workspaces", query: q}.do(cmd)
		if err != nil {
			return "", err
		}
		var page struct {
			Items   []folderRow `json:"items"`
			Cursor  string      `json:"cursor"`
			HasMore bool        `json:"has_more"`
		}
		if err := res.decode(&page); err != nil {
			return "", err
		}
		for _, f := range page.Items {
			if f.ResourceID == "" {
				continue
			}
			if f.ResourceID == arg || f.Ref == arg {
				return f.ResourceID, nil
			}
			if f.Name == arg {
				named = append(named, f)
			}
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Set("cursor", page.Cursor)
	}
	switch len(named) {
	case 1:
		return named[0].ResourceID, nil
	case 0:
		return "", sentence(exitcode.NotFound, "No registered folder is named %s. List them: olivares agent workspace ls", termSafe(arg))
	}
	return "", sentence(exitcode.Usage, "%d folders are named %s. Name it by its resource id: olivares agent workspace ls -o json", len(named), termSafe(arg))
}

func rbacGrantsRemoveCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <id>",
		Aliases:     []string{"remove", "revoke"},
		Short:       "Remove a scoped grant",
		Long: "rm removes one grant by its id (`governance rbac grants ls`). What it gave ends at once:\n" +
			"a session that worked on a folder through it no longer reaches it.",
		Example: "  olivares governance rbac grants rm 0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b30",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := (observeCall{
				flags: flags, ns: governanceNS, method: http.MethodDelete, path: "/rbac/grants/" + url.PathEscape(args[0]),
			}).do(cmd); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "Removed grant %s.\n", termSafe(args[0]))
				return err
			}, map[string]any{"id": args[0], "revoked": true})
		},
	}
}

// effectiveRightsPath is the engine's one effective-rights read (handlers_effective_rights.go).
const effectiveRightsPath = "/v1/auth/effective-rights"

type cliEffectiveRightsStep struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

type cliEffectiveRightsSubject struct {
	Kind  string                   `json:"kind"`
	Ref   string                   `json:"ref"`
	Chain []cliEffectiveRightsStep `json:"chain,omitempty"`
}

type cliEffectiveRightsGrant struct {
	GrantID  string                    `json:"grant_id,omitempty"`
	PolicyID string                    `json:"policy_id,omitempty"`
	Node     cliEffectiveRightsStep    `json:"node"`
	Subject  cliEffectiveRightsSubject `json:"subject"`
}

type cliEffectiveRightsRemoval struct {
	Kind string                  `json:"kind"`
	ID   string                  `json:"id,omitempty"`
	Node *cliEffectiveRightsStep `json:"node,omitempty"`
}

type cliEffectiveRights struct {
	Subject struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"subject"`
	Node struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"node"`
	MembershipAsOf string `json:"membership_as_of,omitempty"`
	Path           []struct {
		Kind      string `json:"kind"`
		Ref       string `json:"ref"`
		Workspace string `json:"workspace,omitempty"`
	} `json:"path"`
	Rights []struct {
		Name      string                      `json:"name"`
		State     string                      `json:"state"`
		Because   []cliEffectiveRightsGrant   `json:"because,omitempty"`
		RemovedBy []cliEffectiveRightsRemoval `json:"removed_by,omitempty"`
	} `json:"rights"`
}

func cliEffectiveRightsGrantID(grant cliEffectiveRightsGrant) string {
	if grant.GrantID != "" {
		return grant.GrantID
	}
	return grant.PolicyID
}

func cliEffectiveRightsNode(node cliEffectiveRightsStep) string {
	return node.Kind + " " + node.Ref
}

func cliEffectiveRightsChain(subject cliEffectiveRightsSubject) string {
	if len(subject.Chain) == 0 {
		return subject.Kind + " " + subject.Ref
	}
	steps := make([]string, 0, len(subject.Chain))
	for _, step := range subject.Chain {
		steps = append(steps, cliEffectiveRightsNode(step))
	}
	return strings.Join(steps, " > ")
}

// rbacRightsCmd — what one subject holds at one node, and the path that explains it. The engine
// asks each trustee right of the Authorizer; this verb only prints the answer, and validates
// nothing the engine already refuses with its own message.
func rbacRightsCmd(flags *authClientFlags) *cobra.Command {
	var subject, subjectType string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "rights <agent|session|resource> <id>",
		Short:       "Which trustee rights a subject holds at a node, and the node's path",
		Example: "  olivares governance rbac rights agent <agent-id> --subject <user-id>\n" +
			"  olivares governance rbac rights resource <resource-id> --subject <token-id> --subject-type token -o json",
		Long: "The eight trustee rights (Supervisor, Browse, Read, Write, Create, Erase, Modify, Access\n" +
			"Control) of one user or token at one agent, session or resource, each answered by the\n" +
			"authorization engine, and the containers the node sits on, outermost first.\n\n" +
			"An administrator read (authz:admin). UNKNOWN means the engine could not decide that right;\n" +
			"the cause is in the engine log, and it is not a deny. The answer is the trustee question,\n" +
			"not a promise about one route: a route that narrows its role decides on its own.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := url.Values{
				"subject_type": {subjectType}, "subject_id": {subject}, "kind": {args[0]}, "id": {args[1]},
			}
			client := bootstrapClient{flags: flags, surface: "governance rbac rights"}
			raw, err := client.expect(cmd, http.MethodGet, effectiveRightsPath+"?"+query.Encode(), nil, http.StatusOK)
			if err != nil {
				return err
			}
			var r cliEffectiveRights
			if err := decodeBootstrapJSON(client.surface, raw, &r); err != nil {
				return err
			}
			// The engine always sends the node's path and the eight rights. A body without them
			// is not an answer, and printing it would read as "holds nothing".
			if len(r.Path) == 0 || len(r.Rights) == 0 {
				return exitcode.New(exitcode.Server, errors.New("the engine answered without the node's path or rights"))
			}
			return renderOut(cmd, func(out io.Writer) error {
				steps := make([]string, 0, len(r.Path))
				for _, s := range r.Path {
					step := observeCell(s.Kind) + " " + observeCell(s.Ref)
					if s.Workspace != "" {
						step += " (workspace " + observeCell(s.Workspace) + ")"
					}
					steps = append(steps, step)
				}
				fields := []termrender.Field{
					{Key: "subject", Value: observeCell(r.Subject.Kind) + " " + observeCell(r.Subject.ID)},
					{Key: "node", Value: observeCell(r.Node.Kind) + " " + observeCell(r.Node.ID)},
					{Key: "path", Value: strings.Join(steps, " > ")},
				}
				if r.MembershipAsOf != "" {
					fields = append(fields, termrender.Field{Key: "membership as of", Value: observeCell(r.MembershipAsOf)})
				}
				renderTo(out).Fields(fields)
				t := termrender.Table{Header: []string{"right", "state"}, Empty: "no right"}
				unknown := false
				for _, x := range r.Rights {
					unknown = unknown || x.State == "unknown"
					t.Rows = append(t.Rows, []string{observeCell(x.Name), observeCell(strings.ReplaceAll(x.State, "_", " "))})
				}
				renderTo(out).Table(t)
				for _, right := range r.Rights {
					for _, grant := range right.Because {
						id := cliEffectiveRightsGrantID(grant)
						if id == "" {
							continue
						}
						if _, err := fmt.Fprintf(out, "%s: grant %s at %s via %s\n",
							observeCell(right.Name), observeCell(id), observeCell(cliEffectiveRightsNode(grant.Node)), observeCell(cliEffectiveRightsChain(grant.Subject))); err != nil {
							return err
						}
					}
					for _, removal := range right.RemovedBy {
						if removal.ID == "" {
							continue
						}
						line := fmt.Sprintf("%s: removed by %s %s", observeCell(right.Name), observeCell(removal.Kind), observeCell(removal.ID))
						if removal.Node != nil {
							line += " at " + observeCell(cliEffectiveRightsNode(*removal.Node))
						}
						if _, err := fmt.Fprintln(out, line); err != nil {
							return err
						}
					}
				}
				if unknown {
					_, err := fmt.Fprintln(out, "unknown: the engine could not decide that right; see the engine log (not a deny)")
					return err
				}
				return nil
			}, observeJSON(raw))
		},
	}
	cmd.Flags().StringVar(&subject, "subject", "", "the id of the user or token whose rights to read")
	cmd.Flags().StringVar(&subjectType, "subject-type", "user", "user or token")
	_ = cmd.MarkFlagRequired("subject")
	return cmd
}
