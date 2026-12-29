// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" // #nosec G505 -- Git SHA-1 blob object hash format (non-cryptographic content addressing)
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SHIP COMMITS THIS SESSION'S CHANGES AND NOTHING ELSE. A session works in the registered
// folder itself unless it was launched with a worktree, so several sessions, of one person
// or of several, can share one work tree, and a person or a program outside Olivares can
// change it too. A change the engine cannot show is this session's alone stays in the work
// tree and index, untouched, and is listed with why (gitpublish.LeftChange).
//
// What the engine knows is the session's turn checkpoints (run_checkpoints.go): the folder
// as each turn found it (Start, taken before the tool is handed the message) and as the
// turn left it (Left, taken at the turn-end frame: keepTurnLeft), with when (StartedAt,
// LeftAt); and for a remote-control session that keeps no turns, its windows
// (run_ship_remote.go: Start at launch, closed at each ship and on stop). A path is this
// session's alone when every step from what HEAD holds to what the folder holds now was made
// by this session's turns (or windows):
//
//  1. a complete turn (Start and Left) changed it, and the folder still holds what the last
//     such turn left (nothing changed it since);
//  2. going back from that turn, each turn that changed it found it as the turn before that
//     changed it left it (nothing changed it between this session's turns), down to a turn
//     that found it as HEAD holds it;
//  3. its index entry is either what HEAD holds or what this session's last turn left: an
//     entry another person staged is never overwritten;
//  4. no in-product write at a known path (Files routes, rewind, document conversion, Git
//     conflict resolution, wiki init) touched it since the start of the earliest turn in (2);
//  5. no other person had an open terminal, writable SFTP connection or worktree-modifying
//     Git action in this folder or an overlapping folder while one of those turns ran (the
//     shipper's own terminal or SFTP connection changes nothing);
//  6. no other session working in this folder or an overlapping folder had a turn running
//     while one of those turns ran, and no remote-control session of an overlapping folder
//     was live then.
//
// The commit is built directly from the judged snapshot objects (git fast-import,
// CommitEntries) on top of the judged HEAD, never by re-reading the work tree: a write that
// lands after judgment cannot enter the commit and remains uncommitted in the folder.
//
// Remaining limit (told to the person where they ship): an edit made outside Olivares (for
// example in an external editor or the shipper's own terminal) while a turn runs, or in the
// brief moment before the turn-end snapshot finishes reading, counts as that turn's change.

// runShipPreview is what a ship of the session would commit now, what it would leave in the
// folder, uncommitted, and why, and what commits already on the branch would be pushed with it.
type runShipPreview struct {
	// Commit are this session's changes: the paths a ship commits.
	Commit []string `json:"commit"`
	// LeftOut are the folder's other changes, which a ship leaves where they are.
	LeftOut []runShipLeftOut `json:"left_out"`
	// Truncated: the folder holds more changes than the 200 its status lists.
	Truncated bool `json:"truncated"`
	// Push describes commits already on the branch that will be pushed.
	Push *runShipPushPreview `json:"push,omitempty"`
}

// runShipLeftOut is one change a ship leaves out: outside_session, other_session,
// other_person, or unknown. SessionRun and SessionName name the other session only when it
// is the reader's own.
type runShipLeftOut struct {
	Path        string `json:"path"`
	Reason      string `json:"reason"`
	SessionRun  string `json:"session_run,omitempty"`
	SessionName string `json:"session_name,omitempty"`
}

// shipPreview judges the folder's changes for the reader as a ship would, without taking any
// lock a turn needs. A judgment that fails says every change is not known to be this session's.
func (m *Module) shipPreview(ctx context.Context, mc api.ModuleContext, rec model.Record, g sessionGit, status runGitStatus, base string) *runShipPreview {
	own, err := m.judgeOwnChanges(ctx, mc.Tenant, rec, g, status, mc.Principal, false)
	if err != nil {
		m.warnf("sessions: what a ship would commit could not be read, so none is offered", "run", rec.String(colRunRef), "error", err)
		own = unknownChanges(status)
	}
	out := &runShipPreview{
		Commit:    own.Paths,
		LeftOut:   make([]runShipLeftOut, 0, len(own.Left)),
		Truncated: own.Truncated,
		Push:      m.shipPushPreview(ctx, mc.Tenant, rec.String(colRunRef), g, base, mc.Principal),
	}
	for _, l := range own.Left {
		out.LeftOut = append(out.LeftOut, runShipLeftOut{Path: l.Path, Reason: l.Reason, SessionRun: l.SessionRun, SessionName: l.SessionName})
	}
	return out
}

// judgedEntry is one path judged as this session's alone, with what HEAD held (Was) and
// what this session's last turn left (Now, whose ID is a SHA-1 object in Repo unless empty
// for deletion or a gitlink commit id).
type judgedEntry struct {
	Path     string
	Was, Now gitpublish.TreeEntry
}

// ownChanges is a ship's judgment of the folder's changes: what is this session's alone
// (with the exact entries to commit) and what is left out.
type ownChanges struct {
	// Paths are this session's changes that differ from HEAD: what a ship commits.
	Paths []string
	// Entries are the judged entries parallel to Paths, for CommitEntries.
	Entries []judgedEntry
	// Conversions are the Git attribute conversions for candidate paths.
	Conversions map[string]gitpublish.Conversion
	// Parent is the HEAD commit SHA Entries were judged against ("" on an unborn branch).
	Parent string
	// Dir and Repo are the checkpoint run directory and bare checkpoint repo holding Now objects.
	Dir, Repo string
	// NowTree and NowAt are the snapshot taken for an open remote-control window.
	NowTree string
	NowAt   time.Time
	// Left are the folder's other changes, as the status lists them, and why.
	Left []gitpublish.LeftChange
	// Truncated: the status lists 200 changes and the folder holds more.
	Truncated bool
}

// shipBlobLimit bounds a file read to compare or convert it through Git attributes/SHA-256.
const shipBlobLimit = 32 << 20

// treeChange is one path between two snapshots: the entry before (old) and after (new); an
// absent side has an empty ID.
type treeChange struct {
	old, new gitpublish.TreeEntry
}

// turnRecord is one turn (or remote-control window) of this session: when it ran and what it changed.
type turnRecord struct {
	seq      int
	from, to time.Time
	left     string
	changes  map[string]treeChange
	complete bool
}

// keepTurnLeft keeps the folder as the turn seq left it, when the tool said that turn
// ended: the snapshot is taken at the turn-end frame, and kept as the turn's Left when the
// turn is still the newest. When a newer turn already started, the newer turn's start is the
// folder as this one left it, and is kept instead.
func (m *Module) keepTurnLeft(lr *liveRun, seq int) {
	ctx := lr.context
	if seq <= 0 || ctx == nil || ctx.Err() != nil || m.runtimeData(ctx) == nil {
		return
	}
	dir, err := m.checkpointRunDir(lr.tenant, lr.runRef)
	if err != nil {
		return
	}
	tree, at, err := m.snapshotNow(ctx, lr.tenant, lr.runRef, dir)
	if err != nil {
		m.warnf("sessions: the folder as a turn left it was not kept", "run_ref", lr.runRef, "seq", seq, "error", err)
		return
	}
	release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(lr.tenant, lr.runRef))
	if err != nil {
		return
	}
	defer release()
	turns, err := readCheckpointTurns(dir)
	if err != nil {
		m.warnf("sessions: the folder as a turn left it was not kept", "run_ref", lr.runRef, "seq", seq, "error", err)
		return
	}
	i := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Seq == seq })
	if i < 0 || turns[i].Left != "" || turns[i].Checkpoint == checkpointFailed {
		return
	}
	if i+1 < len(turns) {
		next := turns[i+1]
		if next.Start == "" {
			return // the next turn's start is not known: this turn's end is not either
		}
		tree, at = next.Start, firstSet(next.StartedAt, next.At)
	}
	turns[i].Left, turns[i].LeftAt = tree, at
	if err := writeCheckpointTurns(dir, turns); err != nil {
		m.warnf("sessions: the folder as a turn left it was not kept", "run_ref", lr.runRef, "seq", seq, "error", err)
	}
}

// snapshotNow takes a snapshot of the run's folder as it is now under the checkpoint lock,
// and says when.
func (m *Module) snapshotNow(ctx context.Context, tenant model.TenantID, runRef, dir string) (string, string, error) {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return "", "", err
	}
	if rec.String(colRunWorkspacePath) == "" {
		return "", "", errors.New("the session has no folder")
	}
	held, err := m.holdRunFolder(ctx, tenant, rec)
	if err != nil {
		return "", "", err
	}
	defer held.close()
	tree, err := m.snapshotRun(ctx, tenant, runRef, dir, held)
	if err != nil {
		return "", "", err
	}
	return tree, m.now().UTC().Format(time.RFC3339Nano), nil
}

// shipPreviewCache caches remote-control preview snapshots per folder state so repeated
// preview reads on an unchanged folder never re-snapshot the folder (N7).
type shipPreviewCache struct {
	mu      sync.Mutex
	entries map[string]shipPreviewCached
}

type shipPreviewCached struct {
	fingerprint string
	tree        string
	at          time.Time
}

const shipPreviewCacheMax = 128

func (c *shipPreviewCache) get(key, fp string) (string, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || e.fingerprint != fp {
		return "", time.Time{}, false
	}
	return e.tree, e.at, true
}

func (c *shipPreviewCache) put(key, fp, tree string, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= shipPreviewCacheMax {
		c.entries = map[string]shipPreviewCached{}
	}
	c.entries[key] = shipPreviewCached{fingerprint: fp, tree: tree, at: at}
}

func previewLockKey(tenant model.TenantID, runRef string) string {
	return "ship-preview|" + tenant.String() + "|" + runRef
}

// folderStateFingerprint summarizes the folder's visible state (HEAD, status entries with
// sizes and mtimes) so a cached preview snapshot is reused while the folder is unchanged.
func folderStateFingerprint(status runGitStatus) string {
	var b strings.Builder
	if status.Head != nil {
		b.WriteString(status.Head.Commit)
		b.WriteByte(':')
		b.WriteString(status.Head.Tree)
	}
	if status.Truncated {
		b.WriteString(":trunc")
	}
	for _, f := range status.Files {
		b.WriteByte('\x00')
		b.WriteString(f.Index)
		b.WriteString(f.Worktree)
		b.WriteByte(':')
		b.WriteString(f.Path)
		if f.Size != nil {
			b.WriteByte(':')
			b.WriteString(strconv.FormatInt(*f.Size, 10))
		}
		if f.ModifiedAt != "" {
			b.WriteByte(':')
			b.WriteString(f.ModifiedAt)
		}
	}
	return b.String()
}

// snapshotPreview takes (or reuses) a snapshot of a live remote-control session's folder for
// preview without ever acquiring checkpointLockKey, using its own lock and scratch directory.
func (m *Module) snapshotPreview(ctx context.Context, tenant model.TenantID, rec model.Record, dir string, status runGitStatus) (string, time.Time, error) {
	runRef := rec.String(colRunRef)
	key := tenant.String() + "\x00" + runRef
	fp := folderStateFingerprint(status)
	if !status.Truncated {
		if tree, at, ok := m.rt.shipPreview.get(key, fp); ok {
			return tree, at, nil
		}
	}
	release, err := m.rt.lockRunContext(ctx, previewLockKey(tenant, runRef))
	if err != nil {
		return "", time.Time{}, err
	}
	defer release()
	if !status.Truncated {
		if tree, at, ok := m.rt.shipPreview.get(key, fp); ok {
			return tree, at, nil
		}
	}
	held, err := m.holdRunFolder(ctx, tenant, rec)
	if err != nil {
		return "", time.Time{}, err
	}
	defer held.close()
	repo, err := ensureCheckpointRepo(ctx, dir)
	if err != nil {
		return "", time.Time{}, err
	}
	previewDir := filepath.Join(dir, "preview")
	if err := os.MkdirAll(previewDir, 0o700); err != nil {
		return "", time.Time{}, err
	}
	last := readSnapshotCache(ctx, previewDir, repo)
	tree, next, err := snapshotFolder(ctx, previewDir, repo, held.root, last, nil)
	if err != nil && (last.Tree != "" || len(last.Entries) > 0) && ctx.Err() == nil {
		tree, next, err = snapshotFolder(ctx, previewDir, repo, held.root, snapshotCache{}, nil)
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if !snapshotCacheEqual(last, next) {
		writeSnapshotCache(previewDir, next)
	}
	at := m.now()
	if !status.Truncated {
		m.rt.shipPreview.put(key, fp, tree, at)
	}
	return tree, at, nil
}

// judgeOwnChanges tells this session's changes from the folder's others (the rule above).
// status is the folder's status as the ship read it; viewer is the person shipping;
// forCommit is true for CommitRun and false for the Ship preview.
func (m *Module) judgeOwnChanges(ctx context.Context, tenant model.TenantID, rec model.Record, g sessionGit, status runGitStatus, viewer auth.Principal, forCommit bool) (ownChanges, error) {
	runRef := rec.String(colRunRef)
	out := ownChanges{Paths: []string{}, Left: []gitpublish.LeftChange{}, Truncated: status.Truncated}
	if status.Head != nil {
		out.Parent = status.Head.Commit
	}
	listed := make([]string, 0, len(status.Files))
	isListed := make(map[string]bool, len(status.Files))
	for _, f := range status.Files {
		listed = append(listed, f.Path)
		isListed[f.Path] = true
	}
	dir, err := m.checkpointRunDir(tenant, runRef)
	if errors.Is(err, errNoCheckpoints) {
		return unknownChanges(status), nil
	}
	if err != nil {
		return ownChanges{}, err
	}
	repo := filepath.Join(dir, checkpointRepoDir)
	out.Dir, out.Repo = dir, repo

	remote := keepsNoTurns(Transport(rec.String(colTransport)))
	var turns []checkpointTurn
	if remote {
		release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
		if err != nil {
			return ownChanges{}, err
		}
		windows, werr := readShipWindows(dir)
		release()
		if werr != nil {
			return ownChanges{}, werr
		}
		if len(windows) == 0 {
			// Started before 1.0.2 or initial snapshot failed: no start record.
			return unknownChanges(status), nil
		}
		_, live := m.rt.getLive(tenant, runRef)
		var nowTree string
		var nowAt time.Time
		if last := windows[len(windows)-1]; last.Left == "" && !last.Ended && live {
			if forCommit {
				var atStr string
				nowTree, atStr, err = m.snapshotNow(ctx, tenant, runRef, dir)
				if err != nil {
					return ownChanges{}, err
				}
				nowAt, _ = time.Parse(time.RFC3339Nano, atStr)
			} else {
				nowTree, nowAt, err = m.snapshotPreview(ctx, tenant, rec, dir, status)
				if err != nil {
					return ownChanges{}, err
				}
			}
			out.NowTree, out.NowAt = nowTree, nowAt
		}
		turns = windowRecords(windows, nowTree, nowAt, live)
	} else {
		turns, err = m.readCheckpointIndex(ctx, tenant, runRef, dir)
		if err != nil {
			return ownChanges{}, err
		}
	}

	records := make([]turnRecord, 0, len(turns))
	var earliestFrom time.Time
	for _, t := range turns {
		r := turnRecord{seq: t.Seq, left: t.Left}
		r.from, _ = time.Parse(time.RFC3339Nano, firstSet(t.StartedAt, t.At))
		r.to, _ = time.Parse(time.RFC3339Nano, t.LeftAt)
		if t.Start != "" && t.Left != "" && t.Checkpoint == "" && !r.from.IsZero() && !r.to.IsZero() {
			changes, err := snapshotChanges(ctx, repo, t.Start, t.Left)
			if err != nil {
				return ownChanges{}, err
			}
			r.changes, r.complete = changes, true
			if earliestFrom.IsZero() || r.from.Before(earliestFrom) {
				earliestFrom = r.from
			}
		}
		records = append(records, r)
	}

	// Build candidate paths in O(N): status paths plus every path changed by this session's turns.
	candSet := make(map[string]struct{}, len(listed))
	for _, p := range listed {
		candSet[p] = struct{}{}
	}
	for _, r := range records {
		for p := range r.changes {
			candSet[p] = struct{}{}
		}
	}
	candidates := make([]string, 0, len(candSet))
	for p := range candSet {
		candidates = append(candidates, p)
	}
	slices.Sort(candidates)
	want := dfRelatedMatcher(candSet)

	local := g.local()
	head, conversions, err := m.headAgainst(ctx, local, out.Parent, repo, candidates, want)
	if err != nil {
		return ownChanges{}, err
	}
	out.Conversions = conversions

	indexEntries, err := local.IndexEntries(ctx, out.Parent, want)
	if err != nil {
		return ownChanges{}, err
	}

	// Check ignored untracked paths (a file created before .gitignore ignored it must not ship).
	// When status is not truncated, any untracked path already absent from status.Files is
	// either ignored or absent; check-ignore only needs to run for untracked paths not in
	// status.Files (or all untracked paths when status was truncated).
	var untrackedCands []string
	for _, p := range candidates {
		if _, inHead := head.entries[p]; !inHead && (status.Truncated || !isListed[p]) {
			untrackedCands = append(untrackedCands, p)
		}
	}
	ignored, err := local.Ignored(ctx, untrackedCands)
	if err != nil {
		return ownChanges{}, err
	}

	// Hold the run's folder once to verify touched paths directly without a full-folder
	// snapshot or checkpointLockKey (N7).
	held, err := m.holdRunFolder(ctx, tenant, rec)
	if err != nil {
		return ownChanges{}, err
	}
	defer held.close()

	matchMemo := map[string]bool{}
	changedSince := func(last turnRecord, path string) (bool, error) {
		if out.NowTree != "" && last.left == out.NowTree {
			return false, nil // open remote-control window ends at nowTree itself
		}
		wantEntry := last.changes[path].new
		key := path + "\x00" + wantEntry.Mode + "\x00" + wantEntry.ID
		if changed, ok := matchMemo[key]; ok {
			return changed, nil
		}
		same, err := folderEntryMatches(ctx, held.root, path, wantEntry)
		if err != nil {
			return true, err
		}
		matchMemo[key] = !same
		return !same, nil
	}

	folder := canonicalFolder(rec.String(colRunWorkspacePath))
	others, activities, err := m.folderNeighborsAndActivity(ctx, tenant, rec, folder, earliestFrom, viewer)
	if err != nil {
		return ownChanges{}, err
	}

	leftByPath := make(map[string]gitpublish.LeftChange, len(candidates))
	for _, p := range candidates {
		if ignored[p] {
			continue // untracked and ignored by .gitignore: neither committed nor listed
		}
		reason, by, err := judgePath(p, folder, records, head, indexEntries, others, activities, viewer, changedSince, remote)
		if err != nil {
			return ownChanges{}, err
		}
		if reason == "" {
			last := lastTouching(records, p)
			nowEntry := last.changes[p].new
			same, err := head.matches(p, nowEntry)
			if err != nil {
				return ownChanges{}, err
			}
			if !same {
				out.Paths = append(out.Paths, p)
				out.Entries = append(out.Entries, judgedEntry{Path: p, Was: head.entries[p], Now: nowEntry})
			}
			continue
		}
		if !isListed[p] {
			continue // changed in a turn, and as HEAD holds it now: nothing to leave out
		}
		left := gitpublish.LeftChange{Path: p, Reason: reason}
		if by != nil {
			left.SessionRun, left.SessionName, left.Yours = by.ref, by.name, true
		}
		out.Left = append(out.Left, left)
		leftByPath[p] = left
	}
	excludeDFConflicts(&out, head.entries, indexEntries, leftByPath)
	return out, nil
}

// dfRelatedMatcher matches paths in candSet plus any path that is an ancestor or descendant
// component of a path in candSet so HEAD and index entries that directory/file-conflict with
// a candidate are always loaded.
func dfRelatedMatcher(candSet map[string]struct{}) func(string) bool {
	ancestors := make(map[string]struct{})
	for p := range candSet {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				ancestors[p[:i]] = struct{}{}
			}
		}
	}
	return func(p string) bool {
		if _, ok := candSet[p]; ok {
			return true
		}
		if _, ok := ancestors[p]; ok {
			return true
		}
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				if _, ok := candSet[p[:i]]; ok {
					return true
				}
			}
		}
		return false
	}
}

// excludeDFConflicts drops any non-deletion entry from out.Entries/out.Paths that has a
// directory/file conflict with a path remaining in HEAD or the Git index (not deleted by
// out.Entries), moving it to out.Left so preview and commit agree and never delete left-out
// files or wipe another person's staged index entry.
func excludeDFConflicts(out *ownChanges, headEntries map[string]gitpublish.TreeEntry, indexEntries map[string]gitpublish.IndexEntry, leftByPath map[string]gitpublish.LeftChange) {
	if len(out.Entries) == 0 {
		return
	}
	deleted := make(map[string]bool)
	for _, je := range out.Entries {
		if je.Now.Mode == "" {
			deleted[je.Path] = true
		}
	}
	remaining := make(map[string]bool)
	for p, e := range headEntries {
		if e.Mode != "" && !deleted[p] {
			remaining[p] = true
		}
	}
	for p, idx := range indexEntries {
		if (idx.Mode != "" || idx.Unmerged) && !deleted[p] {
			remaining[p] = true
		}
	}
	if len(remaining) == 0 {
		return
	}
	remPaths := make([]string, 0, len(remaining))
	for p := range remaining {
		remPaths = append(remPaths, p)
	}
	slices.Sort(remPaths)
	remainingAncestors := make(map[string]string)
	for _, p := range remPaths {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				anc := p[:i]
				if remainingAncestors[anc] == "" {
					remainingAncestors[anc] = p
				}
			}
		}
	}
	keptEntries := make([]judgedEntry, 0, len(out.Entries))
	keptPaths := make([]string, 0, len(out.Paths))
	moved := false
	for _, je := range out.Entries {
		blocker := ""
		if je.Now.Mode != "" {
			for i := 0; i < len(je.Path); i++ {
				if je.Path[i] == '/' {
					anc := je.Path[:i]
					if remaining[anc] {
						blocker = anc
						break
					}
				}
			}
			if blocker == "" {
				blocker = remainingAncestors[je.Path]
			}
		}
		if blocker == "" {
			keptEntries = append(keptEntries, je)
			keptPaths = append(keptPaths, je.Path)
			continue
		}
		moved = true
		left := gitpublish.LeftChange{Path: je.Path, Reason: gitpublish.LeftOutsideSession}
		if b, ok := leftByPath[blocker]; ok {
			left.Reason, left.SessionRun, left.SessionName, left.Yours = b.Reason, b.SessionRun, b.SessionName, b.Yours
		}
		out.Left = append(out.Left, left)
	}
	if moved {
		out.Entries = keptEntries
		out.Paths = keptPaths
		slices.SortFunc(out.Left, func(a, b gitpublish.LeftChange) int {
			return strings.Compare(a.Path, b.Path)
		})
	}
}

// unknownChanges leaves every change of the folder out, as not known to be this session's.
func unknownChanges(status runGitStatus) ownChanges {
	out := ownChanges{Paths: []string{}, Left: make([]gitpublish.LeftChange, 0, len(status.Files)), Truncated: status.Truncated}
	if status.Head != nil {
		out.Parent = status.Head.Commit
	}
	for _, f := range status.Files {
		out.Left = append(out.Left, gitpublish.LeftChange{Path: f.Path, Reason: gitpublish.LeftUnknown})
	}
	return out
}

// lastTouching is the newest complete turn that changed path.
func lastTouching(records []turnRecord, path string) turnRecord {
	for i := len(records) - 1; i >= 0; i-- {
		if _, ok := records[i].changes[path]; ok {
			return records[i]
		}
	}
	return turnRecord{}
}

// judgePath says why path is not this session's alone, "" when it is. by names the other
// session, only when it is the viewer's own.
func judgePath(
	path, folder string,
	records []turnRecord,
	head *headView,
	indexEntries map[string]gitpublish.IndexEntry,
	others []neighbor,
	activities []folderActivity,
	viewer auth.Principal,
	changedSince func(last turnRecord, path string) (bool, error),
	remote bool,
) (string, *neighbor, error) {
	hasIncomplete := func(maxSeq int) bool {
		for _, r := range records {
			if !r.complete && (maxSeq == 0 || r.seq <= maxSeq) {
				return true
			}
		}
		return false
	}
	hasIncompleteAfter := func(minSeq int) bool {
		for _, r := range records {
			if !r.complete && r.seq > minSeq {
				return true
			}
		}
		return false
	}
	hasIncompleteBetween := func(a, b int) bool {
		for _, r := range records {
			if !r.complete && r.seq > a && r.seq < b {
				return true
			}
		}
		return false
	}

	var touching []turnRecord
	for _, r := range records {
		if _, ok := r.changes[path]; ok {
			touching = append(touching, r)
		}
	}
	if len(touching) == 0 {
		if (remote && len(records) == 0) || hasIncomplete(0) {
			return gitpublish.LeftUnknown, nil, nil
		}
		return gitpublish.LeftOutsideSession, nil, nil
	}
	last := touching[len(touching)-1]
	changed, err := changedSince(last, path)
	if err != nil {
		return "", nil, err
	}
	if changed {
		if hasIncompleteAfter(last.seq) {
			return gitpublish.LeftUnknown, nil, nil
		}
		return gitpublish.LeftOutsideSession, nil, nil
	}
	// Back from the last turn that changed it, to a turn that found it as HEAD holds it.
	first := -1
	for i := len(touching) - 1; i >= 0; i-- {
		found := touching[i].changes[path].old
		same, err := head.matches(path, found)
		if err != nil {
			return "", nil, err
		}
		if same {
			first = i
			break
		}
		if i == 0 {
			if hasIncomplete(touching[0].seq - 1) {
				return gitpublish.LeftUnknown, nil, nil
			}
			return gitpublish.LeftOutsideSession, nil, nil
		}
		if touching[i-1].changes[path].new != found {
			if hasIncompleteBetween(touching[i-1].seq, touching[i].seq) || hasIncomplete(touching[0].seq-1) {
				return gitpublish.LeftUnknown, nil, nil
			}
			return gitpublish.LeftOutsideSession, nil, nil
		}
	}
	if first < 0 {
		if hasIncomplete(touching[0].seq - 1) {
			return gitpublish.LeftUnknown, nil, nil
		}
		return gitpublish.LeftOutsideSession, nil, nil
	}

	// B3: another person's staged version is never overwritten. indexEntries holds every path
	// whose index differs from HEAD.
	if idx, staged := indexEntries[path]; staged {
		if idx.Unmerged {
			return gitpublish.LeftOutsideSession, nil, nil
		}
		wantRepo, err := head.repoEntry(path, last.changes[path].new)
		if err != nil {
			return "", nil, err
		}
		if idx.TreeEntry != wantRepo {
			return gitpublish.LeftOutsideSession, nil, nil
		}
	}

	// B1 (known-path writes): any in-product write touching this path since the start of the
	// earliest turn in the chain leaves it out.
	chainStart := touching[first].from.Truncate(time.Microsecond)
	for i := range activities {
		a := &activities[i]
		if a.Paths == nil {
			continue
		}
		if a.Ended.Before(chainStart) {
			continue
		}
		if !activityTouchesPath(folder, *a, path) {
			continue
		}
		if isSamePerson(*a, viewer) {
			return gitpublish.LeftOutsideSession, nil, nil
		}
		return gitpublish.LeftOtherSession, nil, nil
	}

	// B1 (unknown-path presences: terminal, writable SFTP, Git pane worktree ops) and B2
	// (other sessions in overlapping folders).
	for _, r := range touching[first:] {
		for i := range others {
			if others[i].workedDuring(r.from, r.to) {
				if others[i].yours {
					return gitpublish.LeftOtherSession, &others[i], nil
				}
				return gitpublish.LeftOtherSession, nil, nil
			}
		}
		for i := range activities {
			a := &activities[i]
			if a.Paths != nil {
				continue
			}
			if !windowOverlapsStore(r.from, r.to, a.Started, a.Ended) {
				continue
			}
			if strings.HasPrefix(a.Source, "terminal:") || strings.HasPrefix(a.Source, "sftp:") {
				// The shipper's own terminal or SFTP connection changes nothing.
				if isSamePerson(*a, viewer) {
					continue
				}
				return gitpublish.LeftOtherPerson, nil, nil
			}
			// Worktree-modifying Git pane operations (branch switch, continue, abort, merge).
			if isSamePerson(*a, viewer) {
				return gitpublish.LeftOutsideSession, nil, nil
			}
			return gitpublish.LeftOtherPerson, nil, nil
		}
	}
	return "", nil, nil
}

// isSamePerson reports whether activity a was performed by viewer.
func isSamePerson(a folderActivity, viewer auth.Principal) bool {
	if viewer.Kind != auth.KindUser {
		return false
	}
	if !viewer.UserID.IsZero() && !a.User.IsZero() {
		return a.User == viewer.UserID
	}
	return viewer.Actor() != "" && a.Actor == viewer.Actor()
}

// activityTouchesPath reports whether a known-path activity a (relative to a.Folder)
// touches path (relative to folder), handling nested/overlapping folders and directory ops.
func activityTouchesPath(folder string, a folderActivity, rel string) bool {
	absP := filepath.Join(folder, filepath.FromSlash(rel))
	actRoot := canonicalFolder(a.Folder)
	for _, ap := range a.Paths {
		cleaned := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(ap)), "./")
		var absA string
		if cleaned == "" || cleaned == "." {
			absA = actRoot
		} else {
			absA = filepath.Join(actRoot, filepath.FromSlash(cleaned))
		}
		if absA == absP || within(absA, absP) || within(absP, absA) {
			return true
		}
	}
	return false
}

// windowOverlapsStore compares a turn window [from, to] (nanosecond clock) against a store
// window [aFrom, aTo] (which PostgreSQL truncates to microseconds).
func windowOverlapsStore(from, to, aFrom, aTo time.Time) bool {
	lo := from.Truncate(time.Microsecond)
	hi := to.Truncate(time.Microsecond).Add(time.Microsecond)
	return !aFrom.After(hi) && !aTo.Before(lo)
}

// folderEntryMatches checks whether the folder held by root currently holds want at rel
// (file mode and Git blob SHA-1, symlink target, gitlink commit, or absence for deletion).
func folderEntryMatches(ctx context.Context, root *os.Root, rel string, want gitpublish.TreeEntry) (bool, error) {
	if root == nil {
		return false, errors.New("the session's folder is not held")
	}
	p := filepath.FromSlash(rel)
	if want.ID == "" {
		info, err := root.Lstat(p)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		// In Git, an ordinary directory has no tree entry of its own (a file replaced by a
		// directory means the file entry at p is absent; only a nested repository / gitlink
		// occupies p as a 160000 entry).
		if info.IsDir() {
			dir, base := filepath.Dir(p), filepath.Base(p)
			parent := root
			if dir != "." {
				opened, oerr := root.OpenRoot(dir)
				if oerr != nil {
					if errors.Is(oerr, os.ErrNotExist) || errors.Is(oerr, syscall.ENOTDIR) {
						return true, nil
					}
					return false, oerr
				}
				defer opened.Close()
				parent = opened
			}
			_, nested := nestedRepository(parent, base, root, rel)
			return !nested, nil
		}
		return false, nil
	}
	info, err := root.Lstat(p)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch want.Mode {
	case "120000":
		if info.Mode()&os.ModeSymlink == 0 {
			return false, nil
		}
		target, err := readHeldLink(ctx, root, p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		return gitBlobSHA1Bytes([]byte(target)) == want.ID, nil
	case "160000":
		if !info.IsDir() {
			return false, nil
		}
		dir, base := filepath.Dir(p), filepath.Base(p)
		parent := root
		if dir != "." {
			opened, err := root.OpenRoot(dir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
					return false, nil
				}
				return false, err
			}
			defer opened.Close()
			parent = opened
		}
		oid, nested := nestedRepository(parent, base, root, rel)
		return nested && oid == want.ID, nil
	case "100644", "100755":
		if !info.Mode().IsRegular() {
			return false, nil
		}
		wantExec := want.Mode == "100755"
		gotExec := info.Mode()&0o111 != 0
		if wantExec != gotExec {
			return false, nil
		}
		f, err := root.Open(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return false, err
		}
		if !st.Mode().IsRegular() {
			return false, nil
		}
		h := sha1.New() // #nosec G401 -- Git SHA-1 blob object hash format (non-cryptographic content addressing)
		_, _ = fmt.Fprintf(h, "blob %d\x00", st.Size())
		n, err := io.Copy(h, f)
		if err != nil {
			return false, err
		}
		if n != st.Size() {
			return false, nil // file changed while being read
		}
		return hex.EncodeToString(h.Sum(nil)) == want.ID, nil
	default:
		return false, nil
	}
}

func gitBlobSHA1Bytes(b []byte) string {
	h := sha1.New() // #nosec G401 -- Git SHA-1 blob object hash format (non-cryptographic content addressing)
	_, _ = fmt.Fprintf(h, "blob %d\x00", len(b))
	_, _ = h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

func gitBlobSHA256Bytes(b []byte) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "blob %d\x00", len(b))
	_, _ = h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// snapshotChanges streams what differs between two snapshots of the session's folder, path by
// path, with each side's mode and object. Unbounded (no argv path list, no 8 MiB output cap).
func snapshotChanges(ctx context.Context, repo, a, b string) (map[string]treeChange, error) {
	out := map[string]treeChange{}
	if a == b {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(checkpointGit(ctx, repo), worktreeGitTimeout)
	defer cancel()
	cmd, release, err := gitCommand(ctx, repo, "", "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", a, b)
	if err != nil {
		return nil, err
	}
	defer release()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &cappedBuffer{limit: worktreeGitOutputLimit}
	cmd.Stderr = stderr
	if err := startGit(ctx, cmd); err != nil {
		return nil, err
	}
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		metaRec, rerr := reader.ReadString(0)
		if rerr == io.EOF && metaRec == "" {
			break
		}
		if rerr != nil {
			_ = cmd.Wait()
			return nil, rerr
		}
		pathRec, perr := reader.ReadString(0)
		if perr != nil {
			_ = cmd.Wait()
			return nil, perr
		}
		meta := strings.Fields(strings.TrimPrefix(strings.TrimSuffix(metaRec, "\x00"), ":"))
		if len(meta) != 5 {
			continue
		}
		c := treeChange{
			old: gitpublish.TreeEntry{Mode: meta[0], ID: meta[2]},
			new: gitpublish.TreeEntry{Mode: meta[1], ID: meta[3]},
		}
		if strings.Trim(c.old.ID, "0") == "" {
			c.old = gitpublish.TreeEntry{}
		}
		if strings.Trim(c.new.ID, "0") == "" {
			c.new = gitpublish.TreeEntry{}
		}
		out[strings.TrimSuffix(pathRec, "\x00")] = c
	}
	if err := cmd.Wait(); err != nil {
		return nil, errors.New(gitMessage(stderr.buf.String()))
	}
	return out, nil
}

// headView says whether a snapshot's entry for a path is what HEAD holds there, accounting
// for SHA-256 repositories and Git attribute conversions (eol, ident, working-tree-encoding).
type headView struct {
	entries     map[string]gitpublish.TreeEntry
	conversions map[string]gitpublish.Conversion
	sha256Repo  bool
	ctx         context.Context
	repo        string
	local       gitpublish.LocalRepository
	memo        map[string]string
}

// repoEntry is the TreeEntry Git would store in the folder's repository for snapshot entry e
// at path (applying Git conversions and object format when needed).
func (h *headView) repoEntry(path string, e gitpublish.TreeEntry) (gitpublish.TreeEntry, error) {
	if e.ID == "" || e.Mode == "160000" {
		return e, nil
	}
	if e.Mode == "120000" {
		if !h.sha256Repo {
			return e, nil
		}
		key := path + "\x00" + e.ID
		if id, ok := h.memo[key]; ok {
			return gitpublish.TreeEntry{Mode: e.Mode, ID: id}, nil
		}
		content, err := readCheckpointBlob(h.ctx, h.repo, e.ID)
		if err != nil {
			return gitpublish.TreeEntry{}, err
		}
		id := gitBlobSHA256Bytes(content)
		h.memo[key] = id
		return gitpublish.TreeEntry{Mode: e.Mode, ID: id}, nil
	}
	conv := h.conversions[path]
	if !h.sha256Repo && !conv.Any() {
		return e, nil
	}
	key := path + "\x00" + e.ID
	if id, ok := h.memo[key]; ok {
		return gitpublish.TreeEntry{Mode: e.Mode, ID: id}, nil
	}
	content, err := readCheckpointBlob(h.ctx, h.repo, e.ID)
	if err != nil {
		return gitpublish.TreeEntry{}, err
	}
	if !h.sha256Repo && !conv.Converts(content) {
		h.memo[key] = e.ID
		return e, nil
	}
	id, err := h.local.WriteObject(h.ctx, path, bytes.NewReader(content), false)
	if err != nil {
		return gitpublish.TreeEntry{}, err
	}
	h.memo[key] = id
	return gitpublish.TreeEntry{Mode: e.Mode, ID: id}, nil
}

// matches compares by what a commit holds: mode and object in the folder's repository format
// after attribute conversions.
func (h *headView) matches(path string, e gitpublish.TreeEntry) (bool, error) {
	committed, ok := h.entries[path]
	if e.ID == "" || !ok {
		return e.ID == "" && !ok, nil
	}
	if committed.Mode != e.Mode {
		return false, nil
	}
	if committed.ID == e.ID && !h.sha256Repo && (e.Mode == "120000" || !h.conversions[path].Any()) {
		return true, nil
	}
	re, err := h.repoEntry(path, e)
	if err != nil {
		return false, err
	}
	return re.ID == committed.ID, nil
}

// headAgainst reads what HEAD holds at each candidate path and what Git attribute conversions
// apply, all streamed with no paths on argv.
func (m *Module) headAgainst(ctx context.Context, local gitpublish.LocalRepository, parent, repo string, candidates []string, want func(string) bool) (*headView, map[string]gitpublish.Conversion, error) {
	h := &headView{
		entries: map[string]gitpublish.TreeEntry{},
		ctx:     ctx,
		repo:    repo,
		local:   local,
		memo:    map[string]string{},
	}
	if parent != "" {
		entries, err := local.HeadEntries(ctx, want)
		if err != nil {
			return nil, nil, err
		}
		h.entries = entries
		h.sha256Repo = len(parent) != 40
	} else if len(candidates) > 0 {
		format, err := local.ObjectFormat(ctx)
		if err == nil && format != "" && format != "sha1" {
			h.sha256Repo = true
		}
	}
	conversions, err := local.Conversions(ctx, candidates)
	if err != nil {
		return nil, nil, err
	}
	h.conversions = conversions
	return h, conversions, nil
}

// readCheckpointBlob reads the raw bytes of blob id from the session's bare checkpoint repo.
func readCheckpointBlob(ctx context.Context, repo, id string) ([]byte, error) {
	content, code, stderr, err := gitRunCapped(checkpointGit(ctx, repo), repo, "", shipBlobLimit, "cat-file", "blob", id)
	switch {
	case err != nil:
		return nil, err
	case code != 0:
		return nil, errors.New(gitMessage(stderr, content))
	case len(content) >= shipBlobLimit:
		return nil, errors.New("file exceeds the ship conversion size limit")
	}
	return []byte(content), nil
}

// blobBatch streams blob contents from the checkpoint repository using a single
// `git cat-file --batch` process, so committing tens of thousands of files spawns one process.
type blobBatch struct {
	cmd     *exec.Cmd
	release func()
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	stderr  *cappedBuffer
	needLF  bool
}

func startBlobBatch(ctx context.Context, repo string) (*blobBatch, error) {
	ctx = checkpointGit(ctx, repo)
	cmd, release, err := gitCommand(ctx, repo, "", "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		release()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		release()
		return nil, err
	}
	stderr := &cappedBuffer{limit: worktreeGitOutputLimit}
	cmd.Stderr = stderr
	if err := startGit(ctx, cmd); err != nil {
		_ = stdin.Close()
		release()
		return nil, err
	}
	return &blobBatch{cmd: cmd, release: release, stdin: stdin, stdout: bufio.NewReaderSize(stdout, 64<<10), stderr: stderr}, nil
}

func (b *blobBatch) source(id string) (int64, io.Reader, error) {
	if b.needLF {
		if ch, err := b.stdout.ReadByte(); err != nil || ch != '\n' {
			return 0, nil, fmt.Errorf("unexpected checkpoint stream framing: %v", err)
		}
		b.needLF = false
	}
	if _, err := io.WriteString(b.stdin, id+"\n"); err != nil {
		return 0, nil, err
	}
	header, err := b.stdout.ReadString('\n')
	if err != nil {
		return 0, nil, err
	}
	fields := strings.Fields(header)
	if len(fields) != 3 || fields[1] != "blob" {
		return 0, nil, fmt.Errorf("checkpoint object %s is not available (%s)", id, strings.TrimSpace(header))
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		return 0, nil, fmt.Errorf("invalid checkpoint object size for %s", id)
	}
	b.needLF = true
	return size, io.LimitReader(b.stdout, size), nil
}

func (b *blobBatch) close() {
	if b == nil {
		return
	}
	_ = b.stdin.Close()
	_ = b.cmd.Wait()
	if b.release != nil {
		b.release()
	}
}

// buildCommitSpec converts judged ownChanges into a CommitSpec for CommitEntries: objects
// that need Git attribute conversion are written via WriteObject; all others stream inline
// directly from the checkpoint repository (never re-reading the work tree).
func buildCommitSpec(ctx context.Context, local gitpublish.LocalRepository, own ownChanges, message, name, email string) (gitpublish.CommitSpec, func(), error) {
	spec := gitpublish.CommitSpec{
		Message: message,
		Name:    name,
		Email:   email,
		Parent:  own.Parent,
		Entries: make([]gitpublish.CommitEntry, 0, len(own.Entries)),
	}
	needBatch := false
	for _, je := range own.Entries {
		if je.Now.Mode == "" {
			spec.Entries = append(spec.Entries, gitpublish.CommitEntry{Path: je.Path, Was: je.Was})
			continue
		}
		if je.Now.Mode == "160000" {
			spec.Entries = append(spec.Entries, gitpublish.CommitEntry{Path: je.Path, Was: je.Was, Now: je.Now})
			continue
		}
		conv := own.Conversions[je.Path]
		if je.Now.Mode != "120000" && conv.Any() {
			content, err := readCheckpointBlob(ctx, own.Repo, je.Now.ID)
			if err != nil {
				return gitpublish.CommitSpec{}, func() {}, err
			}
			if conv.Converts(content) {
				id, err := local.WriteObject(ctx, je.Path, bytes.NewReader(content), true)
				if err != nil {
					return gitpublish.CommitSpec{}, func() {}, err
				}
				spec.Entries = append(spec.Entries, gitpublish.CommitEntry{
					Path: je.Path,
					Was:  je.Was,
					Now:  gitpublish.TreeEntry{Mode: je.Now.Mode, ID: id},
				})
				continue
			}
		}
		needBatch = true
		spec.Entries = append(spec.Entries, gitpublish.CommitEntry{
			Path:   je.Path,
			Was:    je.Was,
			Now:    je.Now,
			Inline: je.Now.ID,
		})
	}
	if !needBatch {
		return spec, func() {}, nil
	}
	batch, err := startBlobBatch(ctx, own.Repo)
	if err != nil {
		return gitpublish.CommitSpec{}, func() {}, err
	}
	spec.Source = batch.source
	return spec, batch.close, nil
}

// neighbor is another session of an overlapping folder and when it worked there.
type neighbor struct {
	ref, name string
	yours     bool
	windows   []window
}

type window struct{ from, to time.Time }

// workedDuring reports a window of the neighbor that meets [from, to] (microsecond-tolerant
// for PostgreSQL timestamp precision).
func (n neighbor) workedDuring(from, to time.Time) bool {
	for _, w := range n.windows {
		if windowOverlapsStore(from, to, w.from, w.to) {
			return true
		}
	}
	return false
}

// canonicalFolder returns the cleaned canonical path of dir (resolving symlinks when present).
func canonicalFolder(dir string) string {
	dir = filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Clean(resolved)
	}
	return dir
}

// foldersOverlap reports whether a and b are the same folder, a contains b, or b contains a.
func foldersOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || within(a, b) || within(b, a)
}

// folderNeighborsAndActivity lists (B2) every other session working in an overlapping folder
// (whatever its workspace_ref) with its turn windows, and (B1) every in-product folder
// activity in an overlapping folder since earliestFrom.
func (m *Module) folderNeighborsAndActivity(
	ctx context.Context,
	tenant model.TenantID,
	rec model.Record,
	folder string,
	earliestFrom time.Time,
	viewer auth.Principal,
) ([]neighbor, []folderActivity, error) {
	self := rec.String(colRunRef)
	now := m.now()
	var others []neighbor
	var activities []folderActivity
	engineCtx := api.EngineAuthority(ctx)
	err := m.runtimeData(engineCtx).View(engineCtx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, err := listAll(engineCtx, runs)
		if err != nil {
			return err
		}
		byRef := map[string]int{}
		var refs []string
		for _, r := range rows {
			ref := r.String(colRunRef)
			if ref == self {
				continue
			}
			otherFolder := canonicalFolder(r.String(colRunWorkspacePath))
			if !foldersOverlap(folder, otherFolder) {
				continue
			}
			n := neighbor{ref: ref, name: firstSet(r.String(colRunName), r.String(colRunTitle), ref)}
			launcher := r.String(colRunLauncherUserID)
			n.yours = !viewer.UserID.IsZero() && launcher != "" && launcher == viewer.UserID.String()
			if Transport(r.String(colTransport)) == TransportRemoteControl {
				from, _ := time.Parse(time.RFC3339Nano, r.String(model.ColCreatedAt))
				to := now
				if stopped, err := time.Parse(time.RFC3339Nano, r.String(colStoppedAt)); err == nil && !isLiveState(r.String(colState)) {
					to = stopped
				}
				n.windows = append(n.windows, window{from, to})
			}
			byRef[ref] = len(others)
			others = append(others, n)
			refs = append(refs, ref)
		}
		if len(refs) > 0 {
			turns, err := sc.Ext(runTurnKind)
			if err != nil {
				return err
			}
			rowsT, err := listAll(engineCtx, turns, model.Filter{Column: "run_ref", Op: model.OpIn, Value: refs})
			if err != nil {
				return err
			}
			for _, t := range rowsT {
				i, ok := byRef[t.String("run_ref")]
				if !ok {
					continue
				}
				from, err := time.Parse(time.RFC3339Nano, t.String("started_at"))
				if err != nil {
					continue
				}
				to := now
				if ended, err := time.Parse(time.RFC3339Nano, t.String("ended_at")); err == nil {
					to = ended
				}
				others[i].windows = append(others[i].windows, window{from, to})
			}
		}
		if !earliestFrom.IsZero() {
			since := earliestFrom.Truncate(time.Microsecond)
			allAct, err := m.folderActivitySince(engineCtx, sc, since)
			if err != nil {
				return err
			}
			for _, a := range allAct {
				if foldersOverlap(folder, canonicalFolder(a.Folder)) {
					activities = append(activities, a)
				}
			}
		}
		return nil
	})
	return others, activities, err
}

// isLiveState reports a run whose process may still run.
func isLiveState(state string) bool {
	switch state {
	case stateStopped, stateFailed, stateCleaned, stateDeclined, stateExpired:
		return false
	}
	return true
}

func firstSet(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
