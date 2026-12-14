// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/auth"
)

// The stored restrictions below their edition (modules/sessions restriction_lift.go): folders
// reached only through a grant (Olivares AI Engineer) and the organization's providers reached
// only by their assignees (Olivares AI Business). Each keeps holding in every license state; an
// administrator of the organization reads what is in force and lifts it below the edition.
// The stored controls (modules/sessions stored_controls.go) are the same for what a build that
// does not carry their enforcer refuses: the login posture, a managed SCIM target, tool pins,
// policies assigned to a department, required recording and decoy credentials.

// cliRestriction mirrors modules/sessions restriction_lift.go restrictionView.
type cliRestriction struct {
	Restriction    string `json:"restriction"`
	Edition        string `json:"edition"`
	EditionInForce bool   `json:"edition_in_force"`
	InForce        bool   `json:"in_force"`
	Lifted         bool   `json:"lifted"`
	Scope          string `json:"scope,omitempty"`
	Refusal        string `json:"refusal,omitempty"`
	Stored         []struct {
		Kind string `json:"kind"`
		Ref  string `json:"ref"`
		Name string `json:"name,omitempty"`
	} `json:"stored,omitempty"`
	Opens []struct {
		Kind   string `json:"kind"`
		Ref    string `json:"ref"`
		Name   string `json:"name,omitempty"`
		People []struct {
			UserID string `json:"user_id"`
			Name   string `json:"name,omitempty"`
			Email  string `json:"email,omitempty"`
			Access string `json:"access"`
		} `json:"people"`
	} `json:"opens"`
}

var restrictionKinds = append([]string{"folders", "providers"}, auth.StoredControlKeys...)

func governanceRestrictionsCmd(flags *authClientFlags) *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "restrictions",
		Short:       "Stored restrictions below their edition, and how an administrator lifts them",
		Long: "A restriction the organization stored keeps holding in every license state: folders\n" +
			"reached only through a grant (Olivares AI Engineer) and the organization's providers\n" +
			"reached only by the people they were assigned to (Olivares AI Business). Below the\n" +
			"edition nobody can change them grant by grant, so there are two ways out: install the\n" +
			"edition's license, or lift the restriction for the organization. A lift is an\n" +
			"administrator's act, recorded in the audit log; it opens what `show` lists, and only\n" +
			"the edition restores the restriction.\n\n" +
			"A control stored under Olivares AI Business that this build cannot enforce is a refusal\n" +
			"too, closed to everyone but the administrators: login-posture (sign-in), managed-scim\n" +
			"(removing a member), tool-pins (a changed tool), department-policies (a person an\n" +
			"assigned policy reaches), recording (a recorded surface) and decoys (the server plants\n" +
			"none). Its lift ends the refusal of what is stored now; login-posture and decoys are\n" +
			"the deployment's, and only a superadmin reads and lifts them.",
		Example: "  olivares governance restrictions show\n" +
			"  olivares governance restrictions lift folders --yes\n" +
			"  olivares governance restrictions lift tool-pins --yes",
	}
	cmd.AddCommand(governanceRestrictionsShowCmd(flags), governanceRestrictionsLiftCmd(flags))
	return cmd
}

func governanceRestrictionsShowCmd(flags *authClientFlags) *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show [" + strings.Join(restrictionKinds, "|") + "]",
		Short:       "What is in force, and exactly what a lift would open and to whom",
		Long: "show lists every stored restriction currently held below its edition, or inspects one\n" +
			"named restriction, reporting whether it is in force, which edition restores it, and\n" +
			"what lifting it would open and to whom. Deployment-wide controls (login-posture and\n" +
			"decoys) are readable by a superadmin only.",
		Example:   "  olivares governance restrictions show\n  olivares governance restrictions show providers -o json\n  olivares governance restrictions show login-posture",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: restrictionKinds,
		RunE: func(cmd *cobra.Command, args []string) error {
			var views []cliRestriction
			var jsonVal any
			if len(args) == 1 {
				if err := validRestrictionKind(args[0]); err != nil {
					return err
				}
				res, err := observeCall{flags: flags, ns: "sessions", method: http.MethodGet, path: "/restrictions/" + args[0]}.do(cmd)
				if err != nil {
					return err
				}
				var v cliRestriction
				if err := res.decode(&v); err != nil {
					return err
				}
				views, jsonVal = []cliRestriction{v}, observeJSON(res.raw)
			} else {
				// Every restriction this administrator lifts, in one read; JSON stays an array of views.
				res, err := observeCall{flags: flags, ns: "sessions", method: http.MethodGet, path: "/restrictions"}.do(cmd)
				if err != nil {
					return err
				}
				var list struct {
					Restrictions json.RawMessage `json:"restrictions"`
				}
				if err := res.decode(&list); err != nil {
					return err
				}
				if err := (observeResult{raw: list.Restrictions}).decode(&views); err != nil {
					return err
				}
				jsonVal = observeJSON(list.Restrictions)
			}
			return renderOut(cmd, func(out io.Writer) error {
				for _, v := range views {
					if err := writeRestriction(out, v); err != nil {
						return err
					}
				}
				return nil
			}, jsonVal)
		},
	}
}

func governanceRestrictionsLiftCmd(flags *authClientFlags) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "lift " + strings.Join(restrictionKinds, "|"),
		Short:       "Lift a stored restriction for the organization, below its edition",
		Long: "lift removes the organization's stored restriction below its edition: every folder is\n" +
			"reached by role again (folders), or the organization's providers are reached as below\n" +
			"Olivares AI Business, where a key an administrator shared is everyone's (providers).\n" +
			"It always prints what opens and to whom first, and runs only with --yes. Only an\n" +
			"administrator or owner of the organization lifts; the audit log records who. Lifting is\n" +
			"one-way below the edition: installing the edition's license restores the restriction.\n" +
			"Under the edition the restriction is its rule and is changed grant by grant: the lift\n" +
			"is refused.\n\n" +
			"A stored control's lift ends the refusal of what is stored now, on this build: the\n" +
			"login posture is cleared; any other control's lift holds until what is stored changes.\n" +
			"A build that enforces the control refuses the lift. login-posture and decoys are lifted\n" +
			"by a superadmin only.",
		Example: "  olivares governance restrictions lift folders\n" +
			"  olivares governance restrictions lift providers --yes",
		Args:      cobra.ExactArgs(1),
		ValidArgs: restrictionKinds,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validRestrictionKind(args[0]); err != nil {
				return err
			}
			res, err := observeCall{flags: flags, ns: "sessions", method: http.MethodGet, path: "/restrictions/" + args[0]}.do(cmd)
			if err != nil {
				return err
			}
			var preview cliRestriction
			if err := res.decode(&preview); err != nil {
				return err
			}
			// What the lift opens is printed before every lift, confirmed or not.
			if err := writeRestriction(cmd.ErrOrStderr(), preview); err != nil {
				return err
			}
			if !yes {
				if slices.Contains(auth.StoredControlKeys, args[0]) {
					return sessionCLIUsage("a lift ends the refusal of what is listed above: pass --yes to lift")
				}
				return sessionCLIUsage("a lift opens what is listed above and only the edition restores it: pass --yes to lift")
			}
			res, err = observeCall{flags: flags, ns: "sessions", method: http.MethodPost, path: "/restrictions/" + args[0] + "/lift",
				body: map[string]any{"confirm": true}}.do(cmd)
			if err != nil {
				return err
			}
			var lifted cliRestriction
			if err := res.decode(&lifted); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error { return writeRestriction(out, lifted) }, observeJSON(res.raw))
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the lift after reading what it opens")
	return cmd
}

func validRestrictionKind(kind string) error {
	for _, k := range restrictionKinds {
		if k == kind {
			return nil
		}
	}
	return sessionCLIUsage(fmt.Sprintf("unknown restriction %q: want one of %s", kind, strings.Join(restrictionKinds, ", ")))
}

func writeRestriction(out io.Writer, v cliRestriction) error {
	edition := "Olivares AI " + strings.ToUpper(v.Edition[:min(1, len(v.Edition))]) + v.Edition[min(1, len(v.Edition)):]
	if v.Scope != "" {
		return writeStoredControl(out, v, edition)
	}
	var lines []string
	switch {
	case v.EditionInForce:
		lines = append(lines, fmt.Sprintf("%s: the running license holds %s; its rule applies and is changed grant by grant", v.Restriction, edition))
	case v.Lifted:
		lines = append(lines, fmt.Sprintf("%s: lifted by an administrator below %s; installing its license restores it", v.Restriction, edition))
	case !v.InForce:
		lines = append(lines, fmt.Sprintf("%s: no stored restriction closes anything", v.Restriction))
	default:
		lines = append(lines, fmt.Sprintf("%s: a stored restriction of %s is in force; install its license, or lift it (olivares governance restrictions lift %s --yes)", v.Restriction, edition, v.Restriction))
	}
	if !v.EditionInForce && len(v.Opens) > 0 {
		verb := "a lift opens"
		if v.Lifted {
			verb = "the lift opened"
		}
		lines = append(lines, "  "+verb+":")
		for _, item := range v.Opens {
			name := item.Ref
			if item.Name != "" {
				name = item.Name + " (" + item.Ref + ")"
			}
			lines = append(lines, fmt.Sprintf("    %s %s", item.Kind, name))
			for _, p := range item.People {
				who := p.Email
				if who == "" {
					who = p.UserID
				}
				lines = append(lines, fmt.Sprintf("      %s: %s", who, p.Access))
			}
		}
	}
	_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
	return err
}

// writeStoredControl says what a stored control stored and whether it refuses now.
func writeStoredControl(out io.Writer, v cliRestriction, edition string) error {
	var lines []string
	switch {
	case v.EditionInForce:
		lines = append(lines, fmt.Sprintf("%s: this build enforces %s; the stored control is its rule and is changed where it is configured", v.Restriction, edition))
	case len(v.Stored) == 0:
		lines = append(lines, fmt.Sprintf("%s: nothing is stored", v.Restriction))
	case v.Lifted:
		lines = append(lines, fmt.Sprintf("%s: lifted by an administrator on this build; a change to what is stored, or installing %s, restores it", v.Restriction, edition))
	default:
		lines = append(lines, fmt.Sprintf("%s: in force (%s). %s", v.Restriction, v.Scope, v.Refusal))
	}
	if !v.EditionInForce && len(v.Stored) > 0 {
		lines = append(lines, "  stored:")
		for _, it := range v.Stored {
			line := "    " + it.Kind + " " + it.Ref
			if it.Name != "" {
				line += " (" + it.Name + ")"
			}
			lines = append(lines, line)
		}
	}
	_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
	return err
}
