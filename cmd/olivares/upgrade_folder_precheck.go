// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// upgradeFolderPrecheck names, before `olivares upgrade` changes anything or contacts the update
// source, every registered folder the folder rule refuses: one that touches the server's data
// or another organization's or person's folder. Each keeps its registration and its files, and
// every use of it answers 409 after the upgrade as before it; the line says what it touches
// and the step to take.
//
// It reads the installation the way the read-only commands do (a read-only boot without the
// runtime), and only when the data directory holds its store: the SQLite database, or the
// saved PostgreSQL configuration (<data>/postgres). A store the data directory does not record
// (a DSN only the service's environment names) is not read here, and the engine's first start
// names the folders. What cannot be read is said in one line and does not stop the upgrade.
func upgradeFolderPrecheck(ctx context.Context, out io.Writer, dataDir string, warnings *[]string) {
	if !fileExistsAt(filepath.Join(dataDir, coreStoreFile)) && !dirExistsAt(filepath.Join(dataDir, "postgres")) {
		return
	}
	// As every warning of the run: on the progress stream, and in the document's warnings.
	say := func(line string) {
		fmt.Fprintf(out, "WARNING: %s\n", line)
		*warnings = append(*warnings, line)
	}
	eng, err := boot(ctx, bootConfig{
		DataDir: dataDir, Version: version, Logger: cliBootLogger(slog.LevelError),
		ReadOnly: true, NoIngest: true,
	})
	if err != nil {
		say(fmt.Sprintf("folders: the registered folders could not be read before the upgrade (%v); the engine names each folder it refuses in its log when it starts", err))
		return
	}
	defer func() { _ = eng.Close() }()
	if eng.sessionsMod == nil {
		return
	}
	tenants, err := servedWorkTenants(ctx, eng.store)
	if err != nil {
		say(fmt.Sprintf("folders: the organizations could not be read before the upgrade (%v); the engine names each folder it refuses in its log when it starts", err))
		return
	}
	refused, err := eng.sessionsMod.RefusedFolders(ctx, tenants)
	for _, f := range refused {
		say(fmt.Sprintf("folder refused at every use (organization %s, folder %s): %s", f.Tenant, f.Ref, f.Reason))
	}
	if err != nil {
		say(fmt.Sprintf("folders: not every registered folder could be read before the upgrade (%v); the engine names each folder it refuses in its log when it starts", err))
	}
}

// folderIntegrityRemedy is the step for a folder whose My files allocation this engine did not
// record: the release never adopts such a registration (nothing infers who owns its files), so
// the folder stays refused with its files untouched, and the server is served from a store this
// release created.
const folderIntegrityRemedy = "each named folder stays refused and its files stay on disk: this release does not adopt a My files registration it did not record; serve this server from a store this release created, by restoring a backup it took (olivares dr restore) or by setting up a new data directory (olivares setup)"

// folderRegistryUnreadRemedy is the step when the registry could not be read whole: doctor reads
// the store the way the service does, and on PostgreSQL lists every organization through the
// directory reader whose connection the data directory keeps (postgres/admin.dsn).
const folderRegistryUnreadRemedy = "run olivares doctor as the account the service runs as, on the engine host; on PostgreSQL keep the directory reader's connection in <data>/postgres/admin.dsn so every organization can be listed"

func doctorFolderIntegrity(ctx context.Context, dataDir string) doctorCheck {
	check := doctorCheck{Name: "personal-folder-integrity"}
	if !fileExistsAt(filepath.Join(dataDir, coreStoreFile)) && !dirExistsAt(filepath.Join(dataDir, "postgres")) {
		check.Status, check.Detail = "not_applicable", "this data directory has no configured store to inspect"
		return check
	}
	findings, err := readFolderIntegrity(ctx, dataDir)
	check.Required = true
	switch {
	case len(findings) > 0:
		check.Status, check.Detail = "fail", strings.Join(findings, " ")
		check.Remediation = folderIntegrityRemedy
		if err != nil {
			check.Detail += " The remaining folder registrations could not be checked."
			check.Remediation += "; then " + folderRegistryUnreadRemedy
		}
	case err != nil:
		check.Status, check.Detail = "unknown", "the folder registry could not be checked"
		check.Remediation = folderRegistryUnreadRemedy
	default:
		check.Status, check.Detail = "pass", "personal folder allocations agree with the registry"
	}
	return check
}

func readFolderIntegrity(ctx context.Context, dataDir string) ([]string, error) {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cfg, dir, err := offlineStoreConfig(cmd, dataDir, "sqlite", "", "")
	if err != nil {
		return nil, err
	}
	// The configured directory reader can enumerate tenants that have no memberships.
	if cfg.Engine == store.EnginePostgres {
		adminFile := filepath.Join(dir, "postgres", "admin.dsn")
		if fileExistsAt(adminFile) {
			cfg.AdminDSN, err = resolveDSNRef(ctx, "--admin-dsn", "file:"+adminFile, osGetenv)
			if err != nil {
				return nil, err
			}
		}
	}
	reader, err := coreengine.OpenExtensionReader(ctx, cfg, sessions.FolderAllocationProjection())
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	orgs, complete, err := reader.ListOrgsVisible(ctx)
	if err != nil {
		return nil, err
	}
	tenants, err := servedTenantsFromInventory(ctx, reader, orgs, complete)
	if err != nil {
		return nil, err
	}
	folders := sessions.New()
	if err := folders.UsePersonalFilesRoot(filepath.Join(dir, personalFilesDirName)); err != nil {
		return nil, err
	}
	findings, err := folders.PersonalFolderIntegrity(ctx, tenants, reader.View)
	if err == nil && !complete {
		err = store.ErrEnumerationNotAuthoritative
	}
	return findings, err
}
