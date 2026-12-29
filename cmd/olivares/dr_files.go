// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// drDataTrees are the data-directory subtrees a backup carries: the tools' own
// sign-ins and homes, the provider account homes, the installed tools and the skill
// homes of the sessions, plus installed add-on configuration and uploads, and the
// declared modules' own stores outside the registry (store.OutsideStoreDir). A
// subtree the host does not have is skipped.
const drActivationConfigTree = "enterprise-activation.d"

// drAccountsTree holds the provider accounts' homes and every person's terminal home
// (.persons/<tenant>/<person>/home); a backup packs it, and a restore writes it, in a
// child of its own (dr_tree_child.go).
const drAccountsTree = "accounts"

var drDataTrees = []string{"profile-homes", toolLoginsDir, "tools", "tools.jobs", "session-skill-homes", drAccountsTree, "gitpublish", "skills", drActivationConfigTree, sessionCheckpointDirName, store.OutsideStoreDir, "session-cockpit"}

// drDataTreesLeftOut are subtrees that exist but are deliberately not carried.
var drDataTreesLeftOut = []struct{ name, reason string }{
	{"model-servers", "model files that download again"},
	{"ollama", "model files that download again"},
}

// drGitGuardReason is why a backup leaves the Git guard (sessions.GitGuardDir) out of the
// installed tools: it is a copy of the engine's own binary, hundreds of megabytes, which the
// engine that serves the restored data directory installs again from its own binary before a
// person's terminal starts, and refuses the terminal when it cannot.
const drGitGuardReason = "the Git guard, a copy of the engine's own program that the engine installs again before a terminal starts; a backup does not carry it"

// drToolsSkip are the folders of the installed tools a backup does not carry; a test empties it
// to take a backup as 1.0.0 to 1.0.3 took it, with the guard.
var drToolsSkip = map[string]string{sessions.GitGuardDir: drGitGuardReason}

// drSkippedTreeReasons say what each other folder of the data directory holds, for the
// backup that does not carry it (drSkippedDataTrees).
var drSkippedTreeReasons = map[string]string{
	"run":                         "the sessions' run files, credentials and sockets, which belong to the engine that wrote them",
	sessionWorkspaceDirName:       "the folders of sessions that named no registered folder",
	sessionWorktreeDirName:        "the Git worktrees of sessions launched with a new worktree",
	sessionAttachmentDirName:      "the images attached to session messages",
	sessionTerminalHistoryDirName: "the output history of each open terminal",
	"tool-tmp":                    "the AI tools' temporary files",
	"tmp":                         "the engine's temporary files",
	"backups":                     "the backups this server keeps",
	"ota":                         "the applied release, which the update channel brings again",
	"connect":                     "the connected service's state",
	"public":                      "the public certificate",
	"quickstart":                  "the quickstart's corpus",
	"home":                        "the engine account's own home",
	"claude-home":                 "the engine account's own home for its tools",
	"podman-client":               "the engine account's rootless container client",
}

// drSkippedDataTrees gives every entry of the data directory dataDir that this bundle does not
// carry one of two ends: left out by a rule, with its reason (Kind dr.TreeKindData), or unknown
// (Kind dr.NotIncludedUnknown), which ends the backup with exit 7 and the API's job as failed. An
// entry is carried when it is a data tree (drCarriedTrees), a file the backup sealed or its store
// (carriedFiles), or a registered folder of sources; named are the entries the caller already
// lists as left out. Nothing is passed over: a directory that cannot be read is an error, and a
// folder that holds a registered folder is listed when it holds anything beside it.
func drSkippedDataTrees(dataDir string, sources []dr.TreeSource, named []dr.NotIncluded, carriedFiles map[string]bool) ([]dr.NotIncluded, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, fmt.Errorf("list the data directory to say what the backup leaves out: %w", err)
	}
	own := drAdministratorsOwn()
	carriedTrees := drCarriedTrees()
	listed := map[string]bool{}
	var folders []string
	for _, n := range named {
		listed[n.Path] = true
		if n.Kind == dr.TreeKindFolder && n.Path != dataDir {
			folders = append(folders, filepath.Clean(n.Path))
		}
	}
	for _, src := range sources {
		if src.Kind == dr.TreeKindFolder {
			folders = append(folders, filepath.Clean(src.Path))
		}
	}
	var left []dr.NotIncluded
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(dataDir, name)
		if listed[path] {
			continue
		}
		folder, what := e.IsDir(), "a file"
		if e.Type()&fs.ModeSymlink != 0 {
			// A link to a folder is that folder here too: the backup follows a data tree's own
			// root (dr.PackTree), and an administrator links backups or models to another disk.
			info, err := os.Stat(path)
			folder = err == nil && info.IsDir()
		}
		if folder {
			what = "a folder"
			if slices.Contains(carriedTrees, name) {
				continue
			}
		} else if carriedFiles[name] {
			continue
		}
		leaveOut := func(reason string) {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: name, Path: path, Reason: reason + "; a backup does not carry it"})
		}
		unknown := func(reason string) {
			left = append(left, dr.NotIncluded{Kind: dr.NotIncludedUnknown, Name: name, Path: path, Reason: reason + "; a backup does not carry it"})
		}
		beside := ""
		if folder {
			// A registered folder is stored at its real path, so its folder here is resolved too.
			at, err := filepath.EvalSymlinks(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed since the data directory was listed: the server is running
			}
			if err != nil {
				return nil, fmt.Errorf("list the data directory to say what the backup leaves out: %w", err)
			}
			rest, holds, err := drBesideFolders(at, folders)
			if err != nil {
				return nil, fmt.Errorf("list what %s holds beside the registered folders: %w", path, err)
			}
			if holds && len(rest) == 0 {
				continue
			}
			if holds {
				beside = ", which holds this beside the registered folders in it: " + strings.Join(rest, ", ")
			}
		}
		external, supplied := drExternalCustodyReason(dataDir, name)
		reason, ruled := drLeftOutRule(dataDir, name, folder)
		switch {
		case !folder && supplied:
			leaveOut(external)
		case !folder && drIsCustodyFile(dataDir, name) && !e.Type().IsRegular():
			if _, tls := tlsCustodyFile(name); tls {
				leaveOut("a TLS file that is not a regular file (a link is not followed)")
			} else {
				leaveOut("a file the bundle carries only when it is a regular file: a link is not followed")
			}
		case !folder && drIsCustodyFile(dataDir, name):
			unknown("a file the bundle carries, which appeared while the backup ran: take the backup again")
		case ruled:
			leaveOut(reason + beside)
		case folder && drHoldsOnlyAuditArchive(path):
			leaveOut("the audit archive that " + auditArchiveDirEnv + " names, which the operator keeps under its own retention: copy it on its own" + beside)
		case folder && name == personalFilesDirName:
			leaveOut("people's own folders, each carried when it is registered" + beside)
		case own[name]:
			leaveOut(what + " the administrator keeps in the data directory" + beside + ", left out by " + drLeaveOutVariable)
		case folder && drHoldsOnlyOperatorSigningKeys(path):
			leaveOut("a folder that holds only signing key files the server's variables name, which the operator holds: keep it with the bundles")
		default:
			unknown(what + " of the data directory that no version of the server declares" + beside)
		}
	}
	return left, nil
}

// drHoldsOnlyAuditArchive reports whether dir, a folder of the data directory, is the audit
// archive OLIVARES_AUDIT_ARCHIVE_DIR names, or holds it and nothing else. The operator chooses the
// folder and may reach it through a link, so the folders are compared, not their paths. The
// archive is a copy of the ledger, which the bundle carries with the store and nothing prunes.
func drHoldsOnlyAuditArchive(dir string) bool {
	configured := strings.TrimSpace(osGetenv(auditArchiveDirEnv))
	if configured == "" {
		return false
	}
	archive, err := os.Stat(configured)
	if err != nil {
		return false
	}
	var holds func(at string) bool
	holds = func(at string) bool {
		if info, err := os.Stat(at); err == nil && os.SameFile(info, archive) {
			return true
		}
		entries, err := os.ReadDir(at)
		if err != nil || len(entries) == 0 {
			return false
		}
		for _, e := range entries {
			if !e.IsDir() || !holds(filepath.Join(at, e.Name())) {
				return false
			}
		}
		return true
	}
	return holds(dir)
}

// drStoreSnapshot names the store snapshot a bundle carries, so the backup reads
// the folder registry from the same bytes it seals.
type drStoreSnapshot struct {
	engine store.Engine
	// path is the SQLite snapshot or the PostgreSQL custom-format dump. It is empty
	// for a PITR companion, which carries no store bytes.
	path string
	// pgRestore is the pg_restore that reads a PostgreSQL dump ("" is the one on PATH).
	pgRestore string
	// carriedFiles are the names of the files at the top of the data directory this bundle
	// carries (drCarriedFileSet).
	carriedFiles map[string]bool
}

// drTreeSources lists what a backup carries beside the store: the data
// directory's subtrees and every registered folder not registered with
// backup: false, read from the snapshot the bundle holds, on either engine.
func drTreeSources(ctx context.Context, dataDir string, snap drStoreSnapshot) ([]dr.TreeSource, []dr.NotIncluded, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, nil, err
	}
	var sources []dr.TreeSource
	left := unwholeSealerFiles(abs)
	for _, name := range drCarriedTrees() {
		src := dr.TreeSource{Kind: dr.TreeKindData, Name: name, Path: filepath.Join(abs, name)}
		if name == "tools" {
			src.Skip = drToolsSkip
		}
		sources = append(sources, src)
	}
	// Not one of them: this is not the data directory of a server that has worked, and without a
	// word the bundle would look as if that server had no files.
	if !slices.ContainsFunc(sources, func(src dr.TreeSource) bool {
		_, err := os.Stat(src.Path)
		return !errors.Is(err, fs.ErrNotExist)
	}) {
		left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: "data-directory", Path: abs,
			Reason: "it has none of the folders a server keeps its files in (" + strings.Join(drDataTrees, ", ") + "), so this bundle has none of them; where several servers have one database, take the backup with the data directory they share"})
	}
	for _, l := range drDataTreesLeftOut {
		if _, err := os.Stat(filepath.Join(abs, l.name)); err == nil {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: l.name, Path: filepath.Join(abs, l.name), Reason: l.reason})
		}
	}
	var folders []sessions.BackupFolder
	switch {
	case snap.engine == store.EnginePostgres && snap.path == "":
		// The store of a PITR companion is recovered out of band from the WAL
		// archive, so there is no snapshot here to read the registry from.
		left = append(left, dr.NotIncluded{Kind: dr.TreeKindFolder, Name: "registered-folders", Path: abs,
			Reason: "a PITR companion carries no store snapshot to read the folder registry from; copy the registered folders with the base backup, or take a pg_dump backup, which carries them"})
		skipped, err := drSkippedDataTrees(abs, sources, left, snap.carriedFiles)
		return sources, append(left, skipped...), err
	case snap.engine == store.EnginePostgres:
		folders, err = pgDumpFolders(ctx, snap.pgRestore, snap.path)
	default:
		folders, err = registeredFolders(ctx, snap.path)
	}
	if err != nil {
		return nil, nil, err
	}
	for _, f := range folders {
		if !f.Backup {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindFolder, Name: f.Ref, Path: f.RootPath, Reason: "registered with backup: false"})
			continue
		}
		if drFolderRootMoved(f.RootPath) {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindFolder, Name: f.Ref, Path: f.RootPath, Reason: drFolderRootMovedReason})
			continue
		}
		if reason := sessions.BackupFolderRefusal(f.RootPath); reason != "" {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindFolder, Name: f.Ref, Path: f.RootPath, Reason: reason})
			continue
		}
		sources = append(sources, dr.TreeSource{Kind: dr.TreeKindFolder, Name: f.Ref, Path: f.RootPath})
	}
	skipped, err := drSkippedDataTrees(abs, sources, left, snap.carriedFiles)
	return sources, append(left, skipped...), err
}

// drFolderRootMovedReason is the sentence a backup gives for a folder whose stored path
// no longer resolves to itself.
const drFolderRootMovedReason = "the stored path no longer resolves to itself (it, or a folder above it, became a link), so the backup did not follow it; register the folder again at its real path, or replace the link with a bind mount"

// drFolderRootMoved reports whether a registered folder's stored path now resolves to
// another place: registration stores the canonical path, so a difference means the path,
// or a folder above it, became a link since. The backup packs a tree by resolving its
// links (dr.PackTree), so following it would carry another folder's files under this
// folder's reference, and a restore would write them at the registered path.
// A path that cannot be resolved is left to the backup, which says when a folder is gone.
//
// note: a canonical-root rule for folder registration and use is coming; when it
// lands, this comparison should become a call to its check, so the rule is written once.
func drFolderRootMoved(root string) bool {
	resolved, err := filepath.EvalSymlinks(root)
	return err == nil && resolved != filepath.Clean(root)
}

func registeredFolders(ctx context.Context, snapshot string) (_ []sessions.BackupFolder, err error) {
	u := url.URL{Scheme: "file", Path: snapshot, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("read registered folders: %w", err)
	}
	defer func() {
		if cerr := db.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("read registered folders: %w", cerr)
		}
	}()
	return sessions.ListBackupFolders(ctx, db)
}

// restoreTreeFiles writes the bundle's files once the store is restored and
// proven. An in-place restore first moves the live data subtrees aside, as it does
// the store and the keys, so nothing of the previous state is lost.
// It returns what it wrote (dr.TreeRestoreReport: the entries restored with root as
// their owner, as the backup recorded them, and every entry it made or replaced), also
// when it fails part way.
func restoreTreeFiles(cmd *cobra.Command, cipher *dr.KeyCipher, work string, targets []dr.TreeTarget, inPlace bool, ts string) (dr.TreeRestoreReport, error) {
	if len(targets) == 0 {
		return dr.TreeRestoreReport{}, nil
	}
	if inPlace {
		if err := dr.PreserveDataTrees(targets, ".pre-restore-"+ts); err != nil {
			return dr.TreeRestoreReport{}, err
		}
	}
	rep, err := dr.RestoreTreesWith(cipher, work, targets, drRestoreTree)
	if err != nil {
		return rep, fmt.Errorf("the store is restored but its files are not: %w", err)
	}
	for _, target := range targets {
		if target.Tree.Kind == dr.TreeKindData && target.Tree.Name == drActivationConfigTree {
			if err := relocateRestoredConfigurationFiles(target, rep.Wrote); err != nil {
				return rep, fmt.Errorf("the configuration files were restored but their managed paths could not be relocated: %w", err)
			}
		}
	}
	drNote(cmd, fmt.Sprintf("restored %d files (%d bytes) from %d folders", rep.Files, rep.Bytes, len(targets)))
	if made := drParentsMade(rep); made != "" {
		drNote(cmd, made)
	}
	for _, link := range rep.LinksLeft {
		drNote(cmd, "note: "+dr.LinkLeftNote(link))
	}
	if rep.OwnerSkipped > 0 || rep.ACLSkipped > 0 {
		drNote(cmd, fmt.Sprintf("note: %d owners and %d ACLs were not restored (run the restore as root on a filesystem with ACLs to keep them)", rep.OwnerSkipped, rep.ACLSkipped))
	}
	return rep, nil
}

// commitRestoredTrees removes the copies a completed restore of run ts kept of the files it replaced
// (dr.CommitTreeRestore), and says which it could not.
func commitRestoredTrees(cmd *cobra.Command, rep dr.TreeRestoreReport, ts string) {
	if err := dr.CommitTreeRestore(rep, ".pre-restore-"+ts); err != nil {
		drNote(cmd, fmt.Sprintf("note: these copies of the files the restore replaced could not be removed: %v", err))
	}
}

// drParentMadeHow says what a restore gave a folder it made above a restored folder.
func drParentMadeHow(m dr.TreeParentMade) string {
	switch {
	case m.AsRecorded && m.OwnerMapped:
		return fmt.Sprintf("mode %#o as the backup found it, and the service account's here as it was there", m.Mode)
	case m.AsRecorded && m.OwnerGiven:
		return fmt.Sprintf("mode %#o and owner as the backup found it", m.Mode)
	case m.AsRecorded:
		return fmt.Sprintf("mode %#o as the backup found it; its owner is the account the restore ran as", m.Mode)
	case m.Elsewhere:
		return fmt.Sprintf("default mode %#o applied: the folder goes elsewhere than where the backup was taken", m.Mode)
	}
	return fmt.Sprintf("default mode %#o applied: the bundle has no record of it", m.Mode)
}

// drParentsMade says which folders above the restored folders the restore made, what it gave
// each, and which it left as made, or "" when it made none.
func drParentsMade(rep dr.TreeRestoreReport) string {
	var lines []string
	for _, m := range rep.ParentsMade {
		how := drParentMadeHow(m)
		lines = append(lines, fmt.Sprintf("made %s (%s)", m.Path, how))
	}
	for _, s := range rep.ParentsSkipped {
		lines = append(lines, "note: left as made: "+s)
	}
	return strings.Join(lines, "\n")
}

// drTreesSummary is what a backup prints about the files it carried, or "" when it
// carried no file and left no registered folder out, so a backup without files
// prints what it always did.
func drTreesSummary(m *dr.Manifest) string {
	files, bytes, changed, leftFolders := 0, int64(0), []string{}, 0
	for _, t := range m.Trees {
		files += len(t.Files)
		for _, f := range t.Files {
			bytes += f.SizeBytes
			if f.Changed {
				changed = append(changed, t.ID+"/"+f.Path)
			}
		}
	}
	for _, n := range m.NotIncluded {
		if n.Kind == dr.TreeKindFolder {
			leftFolders++
		}
	}
	if files == 0 && leftFolders == 0 {
		return ""
	}
	line := fmt.Sprintf("  files: %d in %d folders (%d bytes)  left out: %d", files, len(m.Trees), bytes, len(m.NotIncluded))
	if len(changed) > 0 {
		if len(changed) > 3 {
			changed = changed[:3]
		}
		line += fmt.Sprintf("\n  note: files were written to while they were copied (%s ...); back up again with the sessions paused for a clean copy", strings.Join(changed, ", "))
	}
	return line
}

// relocateRestoredActivation reads the verified database snapshot, never a newer
// node cache. The existing settings writer records only changed managed paths.
// With keyRetired it signs nothing: the node's file alone gets the changed paths, newer than the
// record, and the next start records it (reconcileActivation).
func relocateRestoredActivation(ctx context.Context, settings *productSettings, targets []dr.TreeTarget, keyRetired bool) error {
	doc, _, err := settings.load(ctx)
	if err != nil {
		return err
	}
	manifest := doc.Activation
	if manifest == nil {
		manifest = &ActivationManifest{Version: activationManifestVersion}
	}
	changed := false
	for _, target := range targets {
		if target.Tree.Kind != dr.TreeKindData || target.Tree.Name != drActivationConfigTree {
			continue
		}
		dest, err := filepath.Abs(target.Dest)
		if err != nil {
			return err
		}
		for i, entry := range manifest.Entries {
			path := relocatedActivationPath(entry.Value, target.Tree.Path, dest)
			if path != entry.Value {
				manifest.Entries[i].Value, changed = path, true
			}
		}
	}
	if !changed {
		return SaveActivationManifest(settings.dataDir, manifest, activationTime(manifest))
	}
	if keyRetired {
		// In whole seconds, as the file keeps it, and also where this clock is behind the one
		// of the server that made the record.
		at := settings.now().Truncate(time.Second)
		if recorded := activationTime(manifest); !at.After(recorded) {
			at = recorded.Add(time.Second)
		}
		return SaveActivationManifest(settings.dataDir, manifest, at)
	}
	actor, err := auth.NewSystemOperator("dr/activation-relocation", "restore carried add-on configuration at its destination")
	if err != nil {
		return err
	}
	return settings.SaveActivation(ctx, actor, manifest, nil)
}

// restoredHomesMarker is the data-dir file a restore leaves when it put a data subtree at
// another path than the subtree had on the server that took the backup (a new data directory):
// it names each such subtree and that path. The restore brings the store back as the backup
// holds it; the next serving start moves the homes the sessions' rows name under those paths to
// the same subtrees of the data directory it serves (sessions.Dependencies.RestoredHomes), so
// the sessions the backup carried resume there, and removes the file.
const restoredHomesMarker = "restored-homes.pending"

// restoredHomesRecord is restoredHomesMarker's content: each moved data subtree by its name and
// where it lay on the server that took the backup.
type restoredHomesRecord struct {
	Trees []restoredHomesTree `json:"trees"`
}

type restoredHomesTree struct {
	Name string `json:"name"`
	From string `json:"from"`
}

// markRestoredHomes leaves restoredHomesMarker in dataDir when targets put a data subtree at
// another path than it had on the server that took the backup, and removes a stale one when
// none moved.
func markRestoredHomes(dataDir string, targets []dr.TreeTarget) error {
	var rec restoredHomesRecord
	for _, target := range targets {
		if target.Tree.Kind != dr.TreeKindData {
			continue
		}
		dest, err := filepath.Abs(target.Dest)
		if err != nil {
			return err
		}
		if dest != target.Tree.Path {
			rec.Trees = append(rec.Trees, restoredHomesTree{Name: target.Tree.Name, From: target.Tree.Path})
		}
	}
	path := filepath.Join(dataDir, restoredHomesMarker)
	if len(rec.Trees) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".restored-homes-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone once renamed
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// restoredHomes reads the restoredHomesMarker of dataDir for the sessions module: each subtree
// the restore moved, from where it lay to where it lies in dataDir, and the call that removes
// the marker. No marker: nothing (a nil done).
func restoredHomes(dataDir string) ([]sessions.RestoredTree, func(), error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, nil, err
	}
	path := filepath.Join(abs, restoredHomesMarker)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var rec restoredHomesRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	trees := make([]sessions.RestoredTree, 0, len(rec.Trees))
	for _, t := range rec.Trees {
		if !slices.Contains(drCarriedTrees(), t.Name) {
			return nil, nil, fmt.Errorf("%s names %q, which is no subtree of the data directory", path, t.Name)
		}
		trees = append(trees, sessions.RestoredTree{From: t.From, To: filepath.Join(abs, t.Name)})
	}
	return trees, func() {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Default().Warn("dr: the restored homes are moved but the restore's marker could not be removed; the next start moves what is left", "err", err)
		}
	}, nil
}

func relocatedActivationPath(value, source, dest string) string {
	if !filepath.IsAbs(value) {
		return value
	}
	rel, err := filepath.Rel(source, value)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return value
	}
	return filepath.Join(dest, rel)
}

// Only carried JSON configuration and its managed upload references are edited.
// Root confines every read/write; files retain their owner, ACL and exact mode. wrote is what the
// restore wrote, by the names the files have: the manifest's list has another for one that is not UTF-8.
func relocateRestoredConfigurationFiles(target dr.TreeTarget, wrote []string) error {
	dest, err := filepath.Abs(target.Dest)
	if err != nil || dest == target.Tree.Path {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, full := range wrote {
		file, err := filepath.Rel(target.Dest, full)
		if err != nil || !filepath.IsLocal(file) || !strings.EqualFold(filepath.Ext(file), ".json") {
			continue
		}
		info, err := root.Lstat(file)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		raw, err := root.ReadFile(file)
		if err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			continue
		}
		changed := false
		for name, value := range fields {
			if !strings.HasSuffix(name, "_file") {
				continue
			}
			var path string
			if json.Unmarshal(value, &path) != nil {
				continue
			}
			relocated := relocatedActivationPath(path, target.Tree.Path, dest)
			if relocated != path {
				fields[name], err = json.Marshal(relocated)
				if err != nil {
					return err
				}
				changed = true
			}
		}
		if !changed {
			continue
		}
		raw, err = json.MarshalIndent(fields, "", "  ")
		if err != nil {
			return err
		}
		mode := info.Mode().Perm()
		if err := root.Chmod(file, mode|0200); err != nil {
			return err
		}
		writeErr := root.WriteFile(file, append(raw, '\n'), mode)
		if err := errors.Join(writeErr, root.Chmod(file, mode)); err != nil {
			return err
		}
	}
	return nil
}

// unprovenToolFilesNote says which files of the AI tools the bundle carries whose mask could not
// be proven (sessions.UnprovenToolFiles), as information. They never stop a backup and are never
// left out of it: a backup carries every person's file. Each travels as every other file of its
// tree does, masked of every value the store holds and of every value a session's run still keeps
// sealed (sessions.KeptRunValues: a run whose file is listed keeps its values for as long as it is
// listed). It is empty when there is none.
func unprovenToolFilesNote(dataDir string) (string, error) {
	unproven, err := sessions.UnprovenToolFiles(dataDir)
	if err != nil {
		return "", fmt.Errorf("the list of the tools' files whose mask is unproven could not be read: %w", err)
	}
	if len(unproven) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "note: %d file(s) of the AI tools could not be proven masked after their session; the backup carries them, masked of every value the store holds and of every value a session's run keeps sealed:", len(unproven))
	for _, u := range unproven {
		fmt.Fprintf(&b, "\n  %s (session %s: %s)", u.Path, u.Run, u.Reason)
	}
	b.WriteString("\nEach stays listed until a later mask proves it, or until an administrator gives that session's mask up: olivares session give-up-mask <session> (--dry-run first). Nothing needs to be deleted.")
	return b.String(), nil
}

// drDataTreesNoKeyReason is why a backup with no store key in effect leaves a data tree out,
// and the step that brings it in. No data tree is proven unable to hold a stored value: the
// tools' homes and sign-ins hold what a session prints, the installed tools, the Git
// publication state and the skills are written by sessions and people, and the add-on
// configuration under enterprise-activation.d is filled in by an operator.
const drDataTreesNoKeyReason = "no store key is in effect, so the stored values this tree must be masked of cannot be opened; " +
	"make the store key available: " + drBackupStoreKeyRemedy

// drActivationNoKeyStep is what restores the add-on activation left out of such a bundle.
const drActivationNoKeyStep = " Without it, activate the license again after restore and enter each add-on's configuration again."

// maskToolHomes masks every data tree of sources (the tools' homes and sign-ins, and the rest of
// the data directory's trees) of every value the sealed store holds (storeValues) and every
// token the run directories hold, in every form (sessions.BackupMasker): a tree packed in this
// process through its Substitute, the accounts tree in the engine's child, which is handed the
// values (MaskValues). No file of the trees is written. It returns the sources
// to carry, the data trees it leaves out, and what it masked. With no store key in effect and
// values in the store, it cannot mask the data trees, none of which is proven unable to hold a
// stored value: it leaves every data tree out, named with the reason and the step that brings it
// in, and carries the rest (the store, the registered folders, the host files). A backup that
// cannot read the values for another reason is refused.
func maskToolHomes(ctx context.Context, sources []dr.TreeSource, dataDir string, storeValues func(context.Context) ([][]byte, int, error)) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
	var values [][]byte
	var masking dr.Masking
	var left []dr.NotIncluded
	if storeValues != nil {
		stored, read, err := storeValues(ctx)
		if err != nil {
			for _, v := range stored {
				clear(v)
			}
		}
		switch {
		case errors.Is(err, auth.ErrNoSecretSealer):
			kept := sources[:0:0]
			for _, src := range sources {
				if src.Kind != dr.TreeKindData {
					kept = append(kept, src)
					continue
				}
				reason := drDataTreesNoKeyReason
				if src.Name == drActivationConfigTree {
					reason += drActivationNoKeyStep
				}
				left = append(left, dr.NotIncluded{Kind: src.Kind, Name: src.Name, Path: src.Path, Reason: reason})
				masking.DataTreesLeftOut = append(masking.DataTreesLeftOut, src.Name)
			}
			slices.Sort(masking.DataTreesLeftOut)
			sources = kept
		case err != nil:
			return nil, nil, dr.Masking{}, fmt.Errorf("backup refused, nothing was written: the values a backup masks out of the tools' homes could not be read: %w", err)
		default:
			values, masking.SecretValuesRead = stored, read
		}
	}
	tokens, err := sessions.RunTokens(dataDir)
	if err != nil {
		for _, v := range values {
			clear(v)
		}
		return nil, nil, dr.Masking{}, fmt.Errorf("backup refused, nothing was written: the sessions' run files could not be read: %w", err)
	}
	all := append(values, tokens...)
	masker := sessions.NewBackupMasker(all)
	masking.SecretValuesShort = masker.Short
	// The accounts tree is packed in the engine's child (dr_tree_child.go), which masks it
	// itself: it is handed its own copy of the values (MaskValues, wiped once the trees are
	// packed). Every other data tree is masked here, as it is packed (Substitute).
	var forChild [][]byte
	for i := range sources {
		switch {
		case sources[i].Kind != dr.TreeKindData:
		case drTreeInChild(sources[i].Kind, sources[i].Name):
			if forChild == nil {
				forChild = make([][]byte, len(all))
				for j, v := range all {
					forChild[j] = slices.Clone(v)
				}
			}
			sources[i].MaskValues = forChild
		default:
			sources[i].Substitute = drStoreSnapshotSubstitute(ctx, sources[i], masker.Copy)
		}
	}
	for _, v := range values {
		clear(v)
	}
	return sources, left, masking, nil
}
