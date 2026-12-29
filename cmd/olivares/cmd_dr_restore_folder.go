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
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
)

// drFolderCopyTimeout bounds the restore a running engine makes, which unpacks and verifies the
// whole bundle before it answers, when --timeout says nothing.
const drFolderCopyTimeout = 2 * time.Hour

// drFolderCopyRefused starts the refusals of a restore whose ledger entry cannot be written.
const drFolderCopyRefused = "restore refused, nothing was written: its ledger entry cannot be written"

type drFolderCopyOpts struct {
	sf             drFlags
	kf             kekFlags
	engine         authClientFlags
	in, folder, to string
}

// drFolderCopyResult is what the command prints, whoever made the copy. The first fields are the
// answer of POST /v1/m/sessions/workspaces/{ref}/restore.
type drFolderCopyResult struct {
	WorkspaceRef   string              `json:"workspace_ref"`
	Backup         string              `json:"backup"`
	Path           string              `json:"path"`
	Files          int                 `json:"files"`
	SizeBytes      int64               `json:"size_bytes"`
	LinksLeftOut   int                 `json:"links_left_out"`
	Links          []dr.FolderCopyLink `json:"links"`
	EntriesLeftOut int                 `json:"entries_left_out"`
}

// drRestoreFolderCmd gets the files of one registered folder back from a backup, beside the
// ones that are there. `dr restore --folder` is the operator's other act: it replaces the folder.
func drRestoreFolderCmd() *cobra.Command {
	var opts drFolderCopyOpts
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "restore-folder",
		Short:       "Get one folder's files back from a backup, into a new subfolder of it",
		Long: "restore-folder puts what a backup holds of one registered folder into a new subfolder of\n" +
			"that folder, restored-<YYYYMMDD> unless --to names another. It changes no file that is\n" +
			"there, no other folder and no database. Symbolic links are left out and named; those of\n" +
			"another person's own folder are only counted.\n\n" +
			"While an engine serves the data directory (or with --server), the engine makes the copy:\n" +
			"the backup must be one of its own, --in names it, and the restore is yours if the folder\n" +
			"is, if you administer the organization and the folder belongs to no department, or if you\n" +
			"are a superadministrator. The backup is opened with --passphrase-file, or with the\n" +
			"passphrase of the engine's own backup schedule. With the engine stopped, the\n" +
			"command makes the copy itself, as the account that runs it, and needs the passphrase or\n" +
			"the key file. Either way the restore is recorded in the audit ledger, with the backup, the\n" +
			"folder and who made it, before a file is written.\n\n" +
			"To replace a folder with its backup instead, use `olivares dr restore --folder`.",
		Example: "  olivares dr restore-folder --in olivares-2026-07-14.drbundle --folder ws_docs\n" +
			"  olivares dr restore-folder --in /srv/backups/olivares-2026-07-14.drbundle --folder ws_docs --to recovered/july --passphrase-file /run/secrets/dr-passphrase",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.in == "" || opts.folder == "" {
				return exitcode.New(exitcode.Usage, errors.New("--in and --folder are required"))
			}
			res, err := runDRFolderCopy(cmd, &opts)
			if err != nil {
				return err
			}
			for _, l := range res.Links {
				drNote(cmd, fmt.Sprintf("left out the link %s -> %s", termSafe(l.Path), termSafe(l.Target)))
			}
			if more := res.LinksLeftOut - len(res.Links); more > 0 {
				drNote(cmd, fmt.Sprintf("left out %d links that are not named here", more))
			}
			if res.EntriesLeftOut > 0 {
				drNote(cmd, fmt.Sprintf("left out %d entries outside the subfolders this folder shows", res.EntriesLeftOut))
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "Restored %d files (%d bytes) of folder %s from %s into its new subfolder %s.\n",
					res.Files, res.SizeBytes, termSafe(res.WorkspaceRef), termSafe(res.Backup), termSafe(res.Path))
				return err
			}, res)
		},
	}
	addDRStoreFlags(cmd, &opts.sf)
	addKEKFlags(cmd, &opts.kf)
	opts.engine.add(cmd)
	cmd.Flags().StringVar(&opts.in, "in", "", "the DR bundle: a file, or the name of one of the engine's own backups (required)")
	cmd.Flags().StringVar(&opts.folder, "folder", "", "the folder's reference, or its registered path (required)")
	cmd.Flags().StringVar(&opts.to, "to", "", "the new subfolder to restore into, relative to the folder; it must not exist (default restored-<YYYYMMDD>)")
	_ = cmd.MarkFlagRequired("in")
	_ = cmd.MarkFlagRequired("folder")
	return cmd
}

func runDRFolderCopy(cmd *cobra.Command, opts *drFolderCopyOpts) (drFolderCopyResult, error) {
	if cmd.Flags().Changed("server") {
		return copyDRFolderThroughEngine(cmd, opts)
	}
	dataDir, err := resolveDataDir(opts.sf.dataDir)
	if err != nil {
		return drFolderCopyResult{}, err
	}
	opts.sf.dataDir = dataDir
	if origin := engineServingDataDir(cmd.Context(), dataDir); origin != "" {
		// The folders and the ledger are that engine's: a sign-in to another one does not serve.
		resolved, err := opts.engine.resolve(cmd)
		if err != nil {
			return drFolderCopyResult{}, err
		}
		if !sameLocalEngineServer(dataDir, origin, resolved.Server) {
			return drFolderCopyResult{}, exitcode.New(exitcode.Conflict, fmt.Errorf(
				"the engine serving %s answers at %s, and the CLI's sign-in reaches %s: run the restore with --server %s; nothing was written",
				dataDir, origin, resolved.Server, origin))
		}
		return copyDRFolderThroughEngine(cmd, opts)
	}
	return copyDRFolderOffline(cmd, opts)
}

// copyDRFolderThroughEngine asks the engine for the copy: it holds the folder, decides who may
// restore it and records the restore.
func copyDRFolderThroughEngine(cmd *cobra.Command, opts *drFolderCopyOpts) (drFolderCopyResult, error) {
	var none drFolderCopyResult
	if opts.kf.keyFile != "" {
		return none, exitcode.New(exitcode.Usage, errors.New("a running engine opens a backup with its passphrase, not with a key file: pass --passphrase-file, or stop the engine and restore with --kek-key-file"))
	}
	ref, name, createdAt := opts.folder, filepath.Base(opts.in), ""
	m, err := readDRManifestAt(opts.in)
	switch {
	case err == nil:
		tree, err := dr.SelectFolderTree(m, opts.folder)
		if err != nil {
			return none, exitcode.New(exitcode.NotFound, err)
		}
		ref, createdAt = tree.Name, m.CreatedAt
	case !errors.Is(err, os.ErrNotExist) || name != opts.in:
		return none, err // a path was named and it is not a readable bundle
	}
	client := bootstrapClient{flags: &opts.engine, surface: "folder backups", carriesSecret: true}
	route := "/v1/m/sessions/workspaces/" + url.PathEscape(ref)
	raw, err := client.expect(cmd, http.MethodGet, route+"/backups", nil, http.StatusOK)
	if err != nil {
		return none, err
	}
	var held struct {
		Items []struct {
			Backup    string `json:"backup"`
			CreatedAt string `json:"created_at"`
		} `json:"items"`
	}
	if err := decodeBootstrapJSON(client.surface, raw, &held); err != nil {
		return none, err
	}
	found := false
	for _, b := range held.Items {
		// A file of the same name taken at another moment is another backup.
		if b.Backup == name && (createdAt == "" || b.CreatedAt == createdAt) {
			found = true
		}
	}
	if !found {
		return none, exitcode.New(exitcode.NotFound, fmt.Errorf(
			"the engine keeps no backup %s that holds the folder %s: put the file in the engine's backup directory, or stop the engine and run this command on its host; nothing was written",
			shellQuote(name), shellQuote(ref)))
	}
	body := map[string]any{"backup": name, "to": opts.to}
	if opts.kf.passphraseFile != "" {
		pass, err := readPassphrase(opts.kf.passphraseFile)
		if err != nil {
			return none, err
		}
		body["passphrase"] = string(pass)
	}
	if !cmd.Flags().Changed("timeout") {
		opts.engine.timeout = drFolderCopyTimeout
	}
	raw, err = client.expect(cmd, http.MethodPost, route+"/restore", body, http.StatusCreated)
	if err != nil {
		return none, err
	}
	var res drFolderCopyResult
	if err := decodeBootstrapJSON(client.surface, raw, &res); err != nil {
		return none, err
	}
	return res, nil
}

// readDRManifestAt reads what the bundle at path says of itself.
func readDRManifestAt(path string) (*dr.Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return dr.ReadBundleManifest(f, false)
}

// copyDRFolderOffline makes the copy with no engine running: the bundle is unpacked and verified
// in a scratch folder, the ledger entry is written, and only then the folder.
func copyDRFolderOffline(cmd *cobra.Command, opts *drFolderCopyOpts) (drFolderCopyResult, error) {
	var none drFolderCopyResult
	op, err := localOperator(viaCLIDRRestore, localOperatorOwner(), "restore a folder from a backup")
	if err != nil {
		return none, fmt.Errorf("%s: %w", drFolderCopyRefused, err)
	}
	scr, err := drScratch(cmd.Context(), "olivares-dr-restore-folder-", drFileBytes(opts.in), opts.sf.dataDir)
	if err != nil {
		return none, err
	}
	defer scr.Remove()
	m, cipher, err := openVerifiedBundle(opts.in, scr.Dir, opts.kf, false)
	if err != nil {
		return none, err
	}
	defer cipher.Wipe()
	tree, err := dr.SelectFolderTree(m, opts.folder)
	if err != nil {
		return none, exitcode.New(exitcode.NotFound, err)
	}
	folder, err := os.OpenRoot(tree.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return none, exitcode.New(exitcode.NotFound, fmt.Errorf(
				"the folder %s is not on this server any more (%s): bring all of it back with `olivares dr restore --folder %s`; nothing was written",
				tree.Name, tree.Path, shellQuote(tree.Name)))
		}
		return none, err
	}
	defer func() { _ = folder.Close() }()
	dest, err := dr.PlanFolderCopy(folder, "", opts.to, time.Now())
	if err != nil {
		return none, drFolderCopyError(err)
	}
	target := dr.TreeTarget{Tree: tree, Dest: filepath.Join(tree.Path, filepath.FromSlash(dest))}
	if err := dr.CheckRestoreRoom(dr.TreeRoomNeeds([]dr.TreeTarget{target}, false)); err != nil {
		return none, drFolderCopyError(err)
	}

	st, err := openDRLedger(cmd, opts.sf.dataDir, opts.sf, drFolderCopyRefused, "restore")
	if err != nil {
		return none, err
	}
	defer func() { _ = st.Close() }()
	meta := map[string]any{"backup": filepath.Base(opts.in), "backup_created_at": m.CreatedAt,
		"workspace_ref": tree.Name, "folder": tree.Path, "path": dest, "sha256": tree.SHA256}
	if err := appendLocalAuditStore(cmd.Context(), st, op, "dr.folder.restored", "core.dr_restore", meta); err != nil {
		return none, fmt.Errorf("%s: %w", drFolderCopyRefused, err)
	}
	rep, err := dr.RestoreFolderCopy(cipher, scr.Dir, tree, folder, dest, nil)
	if err != nil {
		err = drFolderCopyError(err)
		if rerr := appendLocalAuditStore(cmd.Context(), st, op, "dr.folder.restore_failed", "core.dr_restore", meta); rerr != nil {
			err = errors.Join(err, fmt.Errorf("the ledger says the folder was restored, and that it was not could not be recorded: %w", rerr))
		}
		return none, err
	}
	return drFolderCopyResult{WorkspaceRef: tree.Name, Backup: filepath.Base(opts.in), Path: rep.Dest, Files: rep.Files,
		SizeBytes: rep.Bytes, LinksLeftOut: rep.LinksLeftOut, Links: append([]dr.FolderCopyLink{}, rep.Links...), EntriesLeftOut: rep.EntriesLeftOut}, nil
}

// drFolderCopyError gives a refused copy its exit code.
func drFolderCopyError(err error) error {
	var room *dr.NoRoomError
	switch {
	case errors.Is(err, dr.ErrFolderCopyDestination):
		return exitcode.New(exitcode.Usage, fmt.Errorf("--to: %w", err))
	case errors.Is(err, dr.ErrFolderCopyExists), errors.As(err, &room):
		return exitcode.New(exitcode.Conflict, err)
	}
	return err
}
