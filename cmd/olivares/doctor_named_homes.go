// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/modules/sessions"
)

// doctorNamedHomes lists the provider profiles whose HOME an administrator named and whose SELinux type refuses their
// sessions, reading the installation the way the read-only commands do. A variable so a test can stand for a store.
var doctorNamedHomes = func(ctx context.Context, dataDir string) ([]sessions.NamedHomeLabel, error) {
	eng, err := boot(ctx, bootConfig{DataDir: dataDir, Version: version, Logger: cliBootLogger(slog.LevelError),
		ReadOnly: true, NoIngest: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = eng.Close() }()
	if eng.sessionsMod == nil {
		return nil, nil
	}
	tenants, err := servedWorkTenants(ctx, eng.store)
	if err != nil {
		return nil, err
	}
	return eng.sessionsMod.NamedHomesSELinuxRefused(ctx, tenants)
}

// doctorSELinuxNamedHomes reports, where SELinux enforces the product's policy, each provider profile whose HOME an
// administrator named with a type that refuses every session on it (a folder made with mkdir keeps its path's type),
// with the command that labels it: a person's own profile's HOME as an account home, a shared profile's HOME as a
// folder under the data directory. Under /var/lib/olivares a profile the organization shares works as it is: the
// policy types the persons folder its sessions run in, and the engine may cover the HOME.
func doctorSELinuxNamedHomes(ctx context.Context, deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "selinux-named-homes", Status: "not_applicable"}
	if deps.readFile == nil || deps.stat == nil || dataDir == "" {
		c.Status, c.Detail = "unknown", "this run cannot read the host's SELinux state and the provider profiles"
		c.Remediation = "run olivares doctor as root on the engine host, with its --data-dir"
		return c
	}
	enforce, err := deps.readFile(selinuxEnforcePath)
	switch {
	case err != nil:
		c.Detail = "SELinux is off on this host"
		return c
	case strings.TrimSpace(string(enforce)) != "1":
		c.Detail = "SELinux is permissive on this host, so it refuses nothing"
		return c
	case !selinuxPolicyPackageInstalled(deps.stat):
		c.Detail = "the Olivares AI SELinux policy package (olivares-selinux) is not installed on this host"
		return c
	case !fileExistsAt(filepath.Join(dataDir, coreStoreFile)) && !dirExistsAt(filepath.Join(dataDir, "postgres")):
		c.Detail = "this data directory has no configured store to inspect"
		return c
	}
	homes, err := doctorNamedHomes(ctx, dataDir)
	if len(homes) > 0 {
		var said, commands, unnamable, taken []string
		for _, h := range homes {
			said = append(said, fmt.Sprintf("provider profile %s (organization %s): its HOME %s has the SELinux type %s, so SELinux refuses every session on it",
				h.Profile, h.Tenant, h.Home, h.Type))
			if h.Taken {
				taken = append(taken, h.Home)
				continue
			}
			if h.Command == "" {
				unnamable = append(unnamable, h.Home)
				continue
			}
			commands = append(commands, h.Command)
		}
		c.Status, c.Detail = "fail", strings.Join(said, "; ")
		var steps []string
		if len(commands) > 0 {
			steps = append(steps, "label each HOME, as root: "+strings.Join(commands, "; "))
		}
		if len(unnamable) > 0 {
			steps = append(steps, "SELinux cannot label a shared profile's HOME whose path holds a space ("+strings.Join(unnamable, ", ")+
				"): use a HOME at a path without spaces for that profile")
		}
		if len(taken) > 0 {
			steps = append(steps, "the SELinux type of "+strings.Join(taken, ", ")+" belongs to another service or to the system: "+
				"do not change that label, and use a HOME in another folder for that profile")
		}
		c.Remediation = strings.Join(steps, "; ")
		return c
	}
	if err != nil {
		c.Status, c.Detail = "unknown", "the provider profiles could not be read: "+err.Error()
		c.Remediation = "run olivares doctor as root on the engine host, with its --data-dir"
		return c
	}
	c.Status, c.Detail = "pass", "no provider profile's named HOME has an SELinux type that refuses its sessions"
	return c
}
