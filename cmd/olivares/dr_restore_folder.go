// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/modules/sessions"
)

type drRestoreFolderOpts struct {
	sf                  drFlags
	kf                  kekFlags
	decl                restoreDeclaration
	in                  string
	folder              string
	filesRoot           string
	force               bool
	inPlace             bool
	allowLegacyUnsigned bool
	pgRestoreChanged    bool
	pgDumpChanged       bool
	superuserDSN        string
}

func runDRRestoreFolder(cmd *cobra.Command, opts drRestoreFolderOpts) (err error) {
	// Named last, after every other line, also of a restore that fails with the folder in place
	// (dr_restore_source.go).
	var owners restoredOwners
	var restored dr.TreeRestoreReport
	defer func() {
		if line := owners.taken(restored); line != "" {
			drNote(cmd, line)
		}
	}()

	// Refuse full-estate / database-only flags before reading or decrypting the bundle.
	if opts.inPlace {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--folder cannot be combined with --in-place (single-folder restore always stages and swaps atomically without touching the store)"))
	}
	if opts.pgRestoreChanged {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--folder cannot be combined with --pg-restore (single-folder restore does not touch the database)"))
	}
	if opts.pgDumpChanged {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--folder cannot be combined with --pg-dump (single-folder restore does not touch the database)"))
	}
	if opts.superuserDSN != "" {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--folder cannot be combined with --superuser-dsn (single-folder restore does not touch the database)"))
	}

	resolvedDataDir, err := resolveDataDir(opts.sf.dataDir)
	if err != nil {
		return err
	}
	opts.sf.dataDir = resolvedDataDir

	scr, err := drRestoreScratch(cmd.Context(), "olivares-dr-restore-folder-", drFileBytes(opts.in), opts.sf.dataDir)
	if err != nil {
		return err
	}
	defer scr.Remove()
	work := scr.Dir

	m, kek, err := openAndCheckBundle(opts.in, work)
	if err != nil {
		return err
	}
	cipher, err := opts.kf.restoreCipher(kek)
	if err != nil {
		return err
	}
	if err := dr.CheckImportCompatibility(m, version); err != nil {
		return err
	}
	if err := dr.VerifyBundleIntegrity(work, m, kek, cipher, opts.allowLegacyUnsigned); err != nil {
		return err
	}

	target, planErr := dr.PlanSingleFolderRestore(m, opts.folder, opts.filesRoot, opts.force)
	var unwritable *dr.UnwritableFoldersError
	if planErr != nil && !errors.As(planErr, &unwritable) {
		return planErr
	}

	// Replacing a live registered folder in place requires the engine to be stopped and
	// an explicit destructive declaration (--operator and --reason). Restoring into a
	// clean alternate directory via --files-root is safe while the engine is serving.
	if opts.filesRoot == "" && destExistsAndNonEmpty(target.Dest) {
		if origin := engineServingDataDir(cmd.Context(), opts.sf.dataDir); origin != "" {
			return exitcode.New(exitcode.Conflict, fmt.Errorf(
				"an engine is serving this data directory (it answers at %s): stop it first (on a package install or Olivares AI Server: sudo systemctl stop olivares; in a container: stop the container) before replacing a live registered folder in place, or restore into a clean directory with --files-root <directory>; nothing was changed",
				origin))
		}
		if err := opts.decl.require(fmt.Sprintf("existing registered folder %s at %s", target.Tree.Name, target.Dest)); err != nil {
			return err
		}
	}

	// Check missing mounts and available space exclusively for the selected folder.
	dests := []dr.RestoreDestination{{What: treeFolderName(target.Tree.ID), Path: target.Dest, Folder: true}}
	var missing *dr.MissingMountError
	if err := dr.CheckRestoreMounts(dests); errors.As(err, &missing) && opts.force {
		for _, line := range missing.Warnings() {
			drNote(cmd, line)
		}
	} else if err != nil {
		return exitcode.New(exitcode.Conflict, err)
	}

	needs := dr.TreeRoomNeeds([]dr.TreeTarget{target}, false)
	if err := dr.CheckRestoreRoom(needs); err != nil {
		var short *dr.NoRoomError
		if errors.As(err, &short) {
			msg := short.Error() + "\nfree that much space there, then run this restore again; or restore the folder under a directory on a filesystem with room: olivares dr restore --folder " + shellQuote(opts.folder) + " … --files-root <directory>"
			return exitcode.New(exitcode.Conflict, errors.New(msg))
		}
		return err
	}

	// Pre-check writability and SELinux fcontext rules BEFORE mutating any live directory.
	if err := planRestoreOutside(opts.sf.dataDir, []dr.TreeTarget{target}, unwritable); err != nil {
		return err
	}

	// The account the folder's files go to where the engine owned them when the backup was taken
	// (dr_restore_source.go), read without touching the data directory.
	uid, gid, ok, err := dataowner.AccountOf(opts.sf.dataDir)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	targets := []dr.TreeTarget{target}
	if owners, err = giveRestoredTrees(cipher, work, m, opts.sf.dataDir, targets, uid, gid, ok); err != nil {
		return err
	}
	target = targets[0]

	// Only engage dataowner handover when the folder lives inside dataDir; never touch
	// dataDir when restoring an external folder or under --files-root.
	var handover *dataowner.Handover
	if dataowner.Inside(target.Dest, opts.sf.dataDir) {
		handover, err = dataowner.Begin(opts.sf.dataDir, "olivares dr restore --folder …")
		if err != nil {
			return err
		}
		defer func() { err = handover.Finish(func(line string) { drNote(cmd, line) }, err) }()
	}

	var restoredDest string
	defer func() {
		if restoredDest != "" {
			err = relabelRestoredSingleFolder(cmd, opts.sf.dataDir, restoredDest, err)
		}
	}()

	ts := time.Now().UTC().Format("20060102-150405")
	res, err := dr.RestoreSingleFolderAtomic(cipher, work, target, ts)
	restored = res.Report
	if err != nil {
		return err
	}
	if handover != nil {
		handover.Keep(res.Report.RootOwned...)
	}
	restoredDest = res.Dest

	fmt.Fprintf(cmd.OutOrStdout(), "restored folder %s (%d files, %d bytes) into %s\n", res.Tree.Name, res.Report.Files, res.Report.Bytes, res.Dest)
	if line := owners.note(res.Report); line != "" {
		drNote(cmd, line)
	}
	if res.BackupPath != "" {
		drNote(cmd, fmt.Sprintf("previous folder preserved at %s (remove once verified)", res.BackupPath))
	}
	if res.Report.OwnerSkipped > 0 || res.Report.ACLSkipped > 0 {
		drNote(cmd, fmt.Sprintf("folder %s: %d owner changes and %d ACL entries were skipped (run as root on an ACL-enabled filesystem to restore them)", res.Tree.Name, res.Report.OwnerSkipped, res.Report.ACLSkipped))
	}
	return nil
}

func destExistsAndNonEmpty(dest string) bool {
	entries, err := os.ReadDir(dest)
	return err == nil && len(entries) > 0
}

// relabelRestoredSingleFolder applies SELinux file-context rules and restorecon strictly
// to dest, never touching dataDir or unrelated workspaces.
func relabelRestoredSingleFolder(cmd *cobra.Command, dataDir, dest string, result error) error {
	if _, statErr := os.Stat(dest); statErr != nil {
		return result
	}
	var errs []error
	labeled := false
	outside := !dataowner.Inside(dest, dataDir)
	if outside {
		var err error
		labeled, err = labelRestoredFolders([]string{dest})
		if err != nil {
			errs = append(errs, fmt.Errorf("label the folder the restore wrote outside the data directory for the engine: %w; until it has the type %s the engine and its sessions are refused it: run %s",
				err, sessions.FolderSELinuxType, sessions.FolderLabelCommand(dest)))
		}
	}
	paths := []string{dest}
	on, err := restoreSELinuxLabels(paths)
	if err != nil {
		errs = append(errs, fmt.Errorf("give the restored folder the SELinux labels of this host's policy: %w; until it has them the engine may be refused it: run restorecon -R %s", err, hostcmd.Words(paths...)))
	}
	if len(errs) > 0 {
		return errors.Join(append([]error{result}, errs...)...)
	}
	if on && result == nil {
		if labeled {
			drNote(cmd, "SELinux: the restored folder outside the data directory has the workspaces' type ("+sessions.FolderSELinuxType+", semanage fcontext): "+dest)
		}
		drNote(cmd, "SELinux: the restored folder has the labels of this host's policy (restorecon -R "+shellQuote(dest)+")")
	}
	return result
}
