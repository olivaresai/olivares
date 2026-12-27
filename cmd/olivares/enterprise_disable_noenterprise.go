// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/model"
)

// `olivares enterprise disable` in Olivares AI Community: the way out of Business add-ons an
// operator turned on, with the binary a server has after it moved to Community (`dnf swap`, an
// `apt install` of the Community package). Such a server does not start while they are on
// (businessActivationRefusal), and its refusal names this command; the Business binary that
// could run it is gone with the move. It turns add-ons off in the activation manifest, under the
// lease every activation writer takes, and journals the change for the audit log, as the release
// of a license's own add-ons does (activation_release.go). It never turns one on: enable,
// promote and the presets stay with the Business edition.

func init() {
	communityRootCommands = append(communityRootCommands, newCommunityEnterpriseCmd)
	commandGroups["enterprise"] = "manage"
	topLevelNextCommands["enterprise"] = "olivares status"
}

func newCommunityEnterpriseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "enterprise",
		Short:       "Turn off Olivares AI Business add-ons left on in this server's data directory",
		Long: "enterprise holds the one activation change Olivares AI Community makes: disable turns off the\n" +
			"Olivares AI Business add-ons an operator turned on, so a server moved to Olivares AI Community\n" +
			"can start. Turning an add-on on needs Olivares AI Business: " + pricingURL,
		Example: "  sudo olivares enterprise disable threatintel incident-loop --data-dir /var/lib/olivares --yes",
		Args:    cobra.NoArgs,
	}
	cmd.AddCommand(newCommunityEnterpriseDisableCmd())
	return cmd
}

func newCommunityEnterpriseDisableCmd() *cobra.Command {
	var dataDir, actor string
	var assumeYes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "disable <add-on|full>...",
		Short:       "Turn off Olivares AI Business add-ons in the activation manifest; it turns none on",
		Long: "disable removes the activation of the named Olivares AI Business add-ons from the data\n" +
			"directory's activation manifest and records the change for the audit log; their configuration\n" +
			"files stay in place. full names every add-on that is on. It needs no license. Run it with the\n" +
			"engine stopped: an Olivares AI Community engine does not start while one of them is on, and the\n" +
			"change applies when it starts.\n\n" +
			"Exit codes: 0 done (or nothing of the named add-ons was on), 2 wrong use, 1 any other failure.",
		Example:      "  sudo olivares enterprise disable threatintel incident-loop --data-dir /var/lib/olivares --yes",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := activationManifestDir(dataDir)
			if dir == "" {
				return exitcode.New(exitcode.Usage, errors.New("no data directory: name it with --data-dir"))
			}
			if !assumeYes && !confirm(cmd, fmt.Sprintf("Turn off %s in %s?", strings.Join(args, ", "), ActivationManifestPath(dir))) {
				return errors.New("aborted by operator")
			}
			if actor == "" {
				actor = defaultCommunityActivationActor()
			}
			out, err := disableActivatedAddons(dir, args, actor, time.Now())
			if err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				if len(out.Deactivated) == 0 {
					fmt.Fprintf(w, "nothing to disable: none of %s is on.\n", strings.Join(args, ", "))
					if len(out.StillOn) > 0 {
						fmt.Fprintf(w, "on: %s\n", strings.Join(out.StillOn, ", "))
					}
					return nil
				}
				fmt.Fprintf(w, "deactivated: %s\n", strings.Join(out.Deactivated, ", "))
				if len(out.NotOn) > 0 {
					fmt.Fprintf(w, "not on: %s\n", strings.Join(out.NotOn, ", "))
				}
				if len(out.StillOn) > 0 {
					fmt.Fprintf(w, "still on: %s\n", strings.Join(out.StillOn, ", "))
				}
				fmt.Fprintln(w, "applies when the engine starts")
				return nil
			}, out)
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "the engine's data directory (default: the platform's)")
	cmd.Flags().BoolVarP(&assumeYes, "yes", "y", false, "disable without the confirmation prompt")
	cmd.Flags().StringVar(&actor, "actor", "", "who the audit record names (default: current user@host)")
	return cmd
}

// communityDisableOutcome is what disable did: the add-ons it turned off, and the add-ons still on.
type communityDisableOutcome struct {
	Deactivated     []string `json:"deactivated"`
	StillOn         []string `json:"still_on"`
	NotOn           []string `json:"not_on"`
	RestartRequired bool     `json:"restart_required"`
}

func defaultCommunityActivationActor() string {
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = os.Getenv("USER")
	}
	if who == "" {
		who = "operator"
	}
	host, _ := os.Hostname()
	if host == "" {
		return who
	}
	return who + "@" + host
}

// disableActivatedAddons turns off, in dataDir's activation manifest, every entry of the named
// add-ons (an entry with no add-on is named by its key; full names every entry), and journals the
// change for the audit log. A missing manifest, or one where none of them is on, changes nothing.
func disableActivatedAddons(dataDir string, names []string, actor string, now time.Time) (communityDisableOutcome, error) {
	out := communityDisableOutcome{Deactivated: []string{}, StillOn: []string{}, NotOn: []string{}}
	if _, err := os.Stat(ActivationManifestPath(dataDir)); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	wanted := map[string]bool{}
	for _, n := range names {
		wanted[normalizeAddonKey(n)] = true
	}
	named := func(e ActivationEntry) string {
		if e.Addon != "" {
			return e.Addon
		}
		return e.Env
	}
	owner, err := dataowner.For(dataDir, "olivares enterprise disable")
	if err != nil {
		return out, err
	}
	lease, err := lockActivationManifest(dataDir, owner)
	if err != nil {
		return out, err
	}
	defer func() { _ = lease.Close() }()
	m, err := LoadActivationManifest(dataDir)
	if err != nil {
		return out, err
	}
	all := wanted["full"]
	off := map[string]bool{} // what the output names, as the manifest spells it
	hit := map[string]bool{} // the names asked for that matched an entry
	kept := m.Entries[:0]
	for _, e := range m.Entries {
		key, env := normalizeAddonKey(named(e)), normalizeAddonKey(e.Env)
		if !all && !wanted[key] && !wanted[env] {
			kept = append(kept, e)
			continue
		}
		off[named(e)] = true
		hit[key], hit[env] = true, true
	}
	out.StillOn = activationListOrEmpty(keptAddons(kept))
	for _, n := range names {
		if k := normalizeAddonKey(n); k != "full" && !hit[k] && !slices.Contains(out.NotOn, n) {
			out.NotOn = append(out.NotOn, n)
		}
	}
	if len(off) == 0 {
		return out, nil
	}
	for key := range off {
		out.Deactivated = append(out.Deactivated, key)
	}
	sort.Strings(out.Deactivated)
	m.Entries = kept
	if len(m.Modules) > 0 {
		m.Modules = slices.DeleteFunc(m.Modules, func(key string) bool { return all || hit[normalizeAddonKey(key)] })
	}
	if len(m.Entries) == 0 {
		m.Preset = ""
	}
	m.UpdatedBy = actor
	// The manifest's time sorts after any record of the same second, so reconcileActivation adopts
	// this change instead of restoring the deployment settings record it was copied from.
	writeNow := now
	if prev := activationTime(m); !prev.IsZero() && !writeNow.UTC().Truncate(time.Second).After(prev) {
		writeNow = prev.Add(time.Second)
	}
	if err := writeActivationManifest(dataDir, m, writeNow, owner); err != nil {
		return communityDisableOutcome{}, err
	}
	out.RestartRequired = true
	if err := appendActivationAuditLocked(dataDir, owner, activationAuditRecord{
		At: now.UTC().Format(time.RFC3339), Actor: actor, ActorKind: model.ActorUser,
		Action: "enterprise.activation.disabled",
		Meta:   map[string]any{"deactivated": out.Deactivated, "still_on": out.StillOn, "via": "community"},
	}); err != nil {
		return out, fmt.Errorf("%s are off, but the audit record of it was not written: %w", strings.Join(out.Deactivated, ", "), err)
	}
	return out, nil
}
