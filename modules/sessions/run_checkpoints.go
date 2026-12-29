// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A SESSION'S TURNS, one checkpoint each: what each turn changed in the session's
// folder, and the folder as it was before any turn, to rewind to.
//
// The folder is the agent's, so nothing here runs in it or reads a setting from it. The
// snapshots live in a git repository of the engine's own, under the data directory (a
// confined session never reaches it). The engine reads the folder's files through the root
// it holds and hands them to git (run_checkpoint_snapshot.go): git is never in the folder,
// and reads no hook, filter or configuration the agent could have written. A snapshot is
// one tree object per turn start, taken before the tool is handed the message; a turn's
// files are the difference between its tree and the next turn's (the last one's, the folder
// now).
//
// A rewind writes into the folder as the engine, so it goes through os.Root, as the
// reads of run_changes.go do: git only materializes the files to restore into a
// directory of the engine's own, and each file is placed from there, so no path and no
// link can lead a write out of the folder. It is the session's own write path:
// openRunGit's admission, a folder that is not read-only, and the audit intent sealed
// before the first file is touched (beginRunGitWrite).
//
// A TURN'S CHECKPOINT IS NEVER SKIPPED ON A LOADED HOST. A message waits for its snapshot
// at most checkpointDeadline; past it the message goes on and the snapshot goes on after
// it, bounded by the snapshot's own ceiling (worktreeGitTimeout) and ended by the session's
// end. The turn is kept at once as delayed, so the turns after it keep their numbers, and
// becomes an ordinary (complete) turn when its snapshot completes. A snapshot that goes on
// after the message keeps only what it can show was the folder at the message's moment
// (run_checkpoint_snapshot.go): otherwise, or when it cannot be taken at all, the turn is
// failed, says why, and its changes join the previous turn's, as a turn without a
// checkpoint always did. A rewind (and a fork) refuses a delayed or a failed turn
// (checkpoint_delayed, checkpoint_failed); while any checkpoint of the session is delayed
// every rewind is refused, since the state before a rewind is kept as the newest turn's
// end, which a delayed turn has not got yet.
//
// A stop, an interrupt, a resume or a cleanup that comes while the message waits still
// ends the snapshot (lockRunControl): the control does not wait for it, and the turn is
// failed, not delayed. A snapshot that went on would hold the checkpoint repository that
// the session's release waits for (removeCheckpoints), and a stop that ends the session
// would end it anyway.
//
// Two locks: the checkpoint repository's (checkpointLockKey), held by every snapshot, and
// the turn index's (checkpointTurnsKey), held only to read or rewrite turns.json. The
// index's is taken under the repository's, never the other way round, so a delayed turn is
// kept, and the turns listed, while its snapshot holds the repository.
//
// ponytail: files the folder's .gitignore names, empty folders and the contents of a
// nested repository are not in a snapshot, so they are neither listed nor rewound. A
// background pass (warmCheckpoint) reads the folder when the session goes live and after
// every turn, so a message's snapshot re-reads only what changed since.
// Upgrade trigger: a person asks to rewind an ignored file.
// checkpointDeadline bounds the snapshot a message waits for under the run's lock. It is
// what the first-token row (500 ms at most) leaves after the rest of the
// engine's work on a message; a one-file folder's snapshot measured 121 / 138 / 254 ms
// fastest / median / slowest on a CI host. A folder whose read takes longer
// gets a delayed checkpoint. A stop never waits for it (lockRunControl). A variable only so
// a test can allow a snapshot a minute.
var checkpointDeadline = 400 * time.Millisecond

// A turn's checkpoint, as listed.
const (
	// checkpointComplete: the folder as the message found it is kept.
	checkpointComplete = "complete"
	// checkpointDelayed: the snapshot goes on after the message.
	checkpointDelayed = "delayed"
	// checkpointFailed: none is kept; the turn's changes are counted in the turn before it.
	checkpointFailed = "failed"
)

var (
	errCheckpointDelayed = &codedRunErr{conflictErr("a checkpoint of this session is still being taken: try again once it is complete"), "checkpoint_delayed"}
	errCheckpointFailed  = &codedRunErr{conflictErr("this turn has no checkpoint: its changes are counted in the turn before it, so use that turn instead"), "checkpoint_failed"}
)

const (
	// checkpointMaxTurns is the most turns kept; the next message after it is sent
	// without a checkpoint.
	checkpointMaxTurns = 1000
	// checkpointPromptMax is how much of a message is kept with its turn: the index is
	// rewritten whole on every turn and listed whole, so 1000 turns stay under 16 MiB.
	checkpointPromptMax = 16 << 10
	checkpointIndexFile = "turns.json"
	checkpointRepoDir   = "repo.git"
	// checkpointBatch is how many paths one git call materializes.
	checkpointBatch = 200
	// checkpointAttributes: nothing the folder says may convert a file on its way in or out.
	checkpointAttributes = "* -text -ident -filter -working-tree-encoding\n"
)

var errNoCheckpoints = errors.New("turn checkpoints are not kept on this node")

// checkpointTurn is one turn as kept: its prompt, the tree its folder started from and,
// once the next turn (or a rewind) closed it, the tree it ended with and the files
// between them.
type checkpointTurn struct {
	Seq       int                `json:"seq"`
	Prompt    string             `json:"prompt"`
	InputID   string             `json:"input_id,omitempty"`
	Clipped   bool               `json:"clipped,omitempty"`
	At        string             `json:"at"`
	Start     string             `json:"start"`
	End       string             `json:"end,omitempty"`
	Files     []worktreeDiffFile `json:"files,omitempty"`
	Truncated bool               `json:"truncated,omitempty"`
	// Checkpoint is delayed or failed; empty for a complete one, and for every turn kept
	// before checkpoints could be delayed. A delayed or failed turn has no Start.
	Checkpoint string `json:"checkpoint,omitempty"`
	// Reason says why a failed turn has no checkpoint: fixed text, never a path.
	Reason string `json:"reason,omitempty"`
	// Left is the folder as the turn left it, taken when the tool said the turn ended
	// (keepTurnLeft), and LeftAt when. End is where the next turn starts, which an idle
	// session reaches only later: what changed between Left and the next Start was not
	// this session's turn (run_ship_own.go). Empty for a turn that did not end while the
	// session ran, and for every turn kept before 1.0.2.
	Left   string `json:"left,omitempty"`
	LeftAt string `json:"left_at,omitempty"`
	// StartedAt is when the engine began the turn's checkpoint, before the tool was handed
	// the message: At to the nanosecond, which a ship compares with other sessions' turns.
	StartedAt string `json:"started_at,omitempty"`
}

type runCheckpointDTO struct {
	Seq    int    `json:"seq"`
	Prompt string `json:"prompt"`
	// InputID is the accepted input that began the turn; the message in the conversation
	// carries the same input_id. Absent for a turn kept before inputs were named.
	InputID string `json:"input_id,omitempty"`
	// Clipped is true when Prompt is the start of a longer message.
	Clipped bool   `json:"clipped"`
	At      string `json:"at"`
	// Open is true for the newest turn until the next one starts: its files are the
	// folder's changes so far.
	Open      bool               `json:"open"`
	Files     []worktreeDiffFile `json:"files"`
	Truncated bool               `json:"truncated"`
	// FilesUnreadable is true when the snapshots of the turn could not be read, or are not
	// taken (a delayed or failed checkpoint, or the turn after it delayed): Files is then
	// empty, which does not mean the turn changed nothing. Absent otherwise.
	FilesUnreadable bool `json:"files_unreadable,omitempty"`
	// Checkpoint is complete, delayed (its snapshot goes on after the message; a rewind to
	// it is refused until it is complete) or failed (none was kept; its changes are counted
	// in the turn before it).
	Checkpoint string `json:"checkpoint"`
	// CheckpointReason says why a failed turn has no checkpoint. Absent otherwise.
	CheckpointReason string `json:"checkpoint_reason,omitempty"`
}

type runCheckpointsDTO struct {
	// Available is false when this session's folder cannot be checkpointed; Reason says why.
	Available bool               `json:"available"`
	Reason    string             `json:"reason,omitempty"`
	Turns     []runCheckpointDTO `json:"turns"`
	// Files is what the folder differs by now from the start of the first turn: the whole
	// session's changes, not the union of its turns'. Truncated as for a turn.
	Files     []worktreeDiffFile `json:"files"`
	Truncated bool               `json:"truncated"`
}

type runRewindRequest struct {
	// To is start (the folder as it was before the turn) or end (as it was when the turn
	// ended, which undoes a rewind made after it).
	To string `json:"to"`
}

type rewindFile struct {
	Path string `json:"path"`
	// Action is restored (the file is back as it was) or removed (it did not exist then).
	Action string `json:"action"`
}

type runRewindDTO struct {
	Seq   int          `json:"seq"`
	To    string       `json:"to"`
	Files []rewindFile `json:"files"`
}

// WithCheckpointRoot sets where each session's turn checkpoints are kept. Unset, none are
// taken and the routes answer that they are not available.
func WithCheckpointRoot(dir string) Option {
	return func(m *Module) {
		if filepath.IsAbs(dir) {
			m.rt.checkpointRoot = filepath.Clean(dir)
		}
	}
}

// checkpointRunDir is where the run's checkpoints are kept (runDirUnder).
func (m *Module) checkpointRunDir(tenant model.TenantID, runRef string) (string, error) {
	if m.rt.checkpointRoot == "" {
		return "", errNoCheckpoints
	}
	return runDirUnder(m.rt.checkpointRoot, tenant, runRef)
}

func checkpointLockKey(tenant model.TenantID, runRef string) string {
	return "checkpoints|" + liveKey(tenant, runRef)
}

// checkpointTurnsKey holds the run's turn index; under checkpointLockKey when both are held.
func checkpointTurnsKey(tenant model.TenantID, runRef string) string {
	return "checkpoint-turns|" + liveKey(tenant, runRef)
}

// checkpointGit marks ctx so that every git it starts on a checkpoint repository runs in the
// checkpoint git's own SELinux domain on the Olivares Server (withGitDomain): an MCP stdio
// server or any other program the engine runs never shares a domain that writes these
// repositories, so none can rewrite a session's rewind history. Everywhere else it is confined
// to the directory that holds repo, and to more where a caller names it. Each function here that
// runs git on a checkpoint repository marks its own context.
func checkpointGit(ctx context.Context, repo string, more ...string) context.Context {
	return withGitDomain(ctx, confine.CheckpointGitDomain, append([]string{filepath.Dir(repo)}, more...)...)
}

// shadowGit runs git on the checkpoint repository with folder, a directory of the engine's
// own, as its work tree. A session's folder is never named here: the engine reads it.
func shadowGit(ctx context.Context, repo, folder string, args ...string) (string, error) {
	ctx = checkpointGit(ctx, repo, folder)
	return gitOK(ctx, repo, append([]string{
		"--git-dir=" + repo, "--work-tree=" + folder,
		"-c", "core.bare=false", "-c", "core.autocrlf=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false",
	}, args...)...)
}

// checkpointDefaultExclude is the default repo/info/exclude written by ensureCheckpointRepo.
func checkpointDefaultExclude() string {
	var skip strings.Builder
	for _, name := range slices.Sorted(maps.Keys(changesSkippedDirs)) {
		skip.WriteString(name + "/\n")
	}
	return skip.String()
}

// checkpointRepoConfig is added to the configuration git gives a new checkpoint repository.
const checkpointRepoConfig = "[gc]\n\tauto = 0\n[maintenance]\n\tauto = false\n"

// ensureCheckpointRepo makes the run's repository the first time and says where it is.
func ensureCheckpointRepo(ctx context.Context, dir string) (string, error) {
	repo := filepath.Join(dir, checkpointRepoDir)
	ctx = checkpointGit(ctx, repo)
	if _, err := os.Stat(filepath.Join(repo, "HEAD")); err == nil {
		return repo, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if _, err := gitOK(ctx, dir, "init", "--quiet", "--bare", repo); err != nil {
		return "", err
	}
	// Its objects stay loose whoever runs git on it: a backup reads each one decompressed,
	// and leaves a pack out, since it cannot look inside one to mask it. The engine writes the
	// two settings itself: a message may wait for this repository, and each git is a process.
	config, err := os.OpenFile(filepath.Join(repo, "config"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return "", err
	}
	_, err = config.WriteString(checkpointRepoConfig)
	if err := errors.Join(err, config.Close()); err != nil {
		return "", err
	}
	// The folders run_changes.go does not call the session's work are not snapshotted.
	if err := os.MkdirAll(filepath.Join(repo, "info"), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(repo, "info", "exclude"), []byte(checkpointDefaultExclude()), 0o600); err != nil {
		return "", err
	}
	return repo, os.WriteFile(filepath.Join(repo, "info", "attributes"), []byte(checkpointAttributes), 0o600)
}

// checkpointDiff lists what differs between two snapshots, as the folder at b is to a.
func checkpointDiff(ctx context.Context, repo, a, b string) ([]worktreeDiffFile, bool, error) {
	ctx = checkpointGit(ctx, repo)
	if a == b {
		return []worktreeDiffFile{}, false, nil
	}
	out, err := gitOK(ctx, repo, "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", a, b)
	if err != nil {
		return nil, false, err
	}
	files, truncated := worktreeDiffFiles(out, nil, worktreeGitOutputLimit)
	if err := worktreeLineCounts(ctx, repo, a, b, files); err != nil {
		return nil, false, err
	}
	return files, truncated, nil
}

// checkpointDiffMemoMax bounds what the list keeps. A panel that is open reads the list
// again and again, and each read needs the same few pairs of trees until the folder changes.
const checkpointDiffMemoMax = 256

// checkpointDiffMemo keeps checkpointDiff's answers by repository and pair of trees. A tree
// is named by its content, so the difference between two never changes and nothing here
// can be stale. The repository's path holds the tenant and the run, so one session never
// reads another's. Only an answer is kept, never an error: a read that failed is tried again.
type checkpointDiffMemo struct {
	mu   sync.Mutex
	kept map[string]checkpointDiffAnswer
}

type checkpointDiffAnswer struct {
	files     []worktreeDiffFile
	truncated bool
}

// diff is checkpointDiff through the memo. The files returned are the caller's own.
func (c *checkpointDiffMemo) diff(ctx context.Context, repo, a, b string) ([]worktreeDiffFile, bool, error) {
	key := repo + "\x00" + a + "\x00" + b
	c.mu.Lock()
	got, ok := c.kept[key]
	c.mu.Unlock()
	if ok {
		return slices.Clone(got.files), got.truncated, nil
	}
	files, truncated, err := checkpointDiff(ctx, repo, a, b)
	if err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	if c.kept == nil || len(c.kept) >= checkpointDiffMemoMax {
		c.kept = map[string]checkpointDiffAnswer{}
	}
	c.kept[key] = checkpointDiffAnswer{files: slices.Clone(files), truncated: truncated}
	c.mu.Unlock()
	return files, truncated, nil
}

func readCheckpointTurns(dir string) ([]checkpointTurn, error) {
	raw, err := os.ReadFile(filepath.Join(dir, checkpointIndexFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var turns []checkpointTurn
	return turns, json.Unmarshal(raw, &turns)
}

// writeCheckpointTurns replaces the index whole. Every caller holds the run's checkpoint
// lock, so the temporary name is its own.
func writeCheckpointTurns(dir string, turns []checkpointTurn) error {
	raw, err := json.Marshal(turns)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, checkpointIndexFile+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// Synced before the rename: a crash must leave the old index or the new one, never an
	// empty file that would fail every later read of this session's turns.
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, checkpointIndexFile))
}

// closeCheckpointTurn ends a turn at the tree end and keeps what it changed.
func closeCheckpointTurn(ctx context.Context, repo string, t *checkpointTurn, end string) error {
	files, truncated, err := checkpointDiff(ctx, repo, t.Start, end)
	if err != nil {
		return err
	}
	t.End, t.Files, t.Truncated = end, files, truncated
	return nil
}

// closeCheckpointTurns ends each turn whose end is known: where the next turn with a
// checkpoint starts. A failed turn between them is passed over (its changes are counted
// in the turn before it); a delayed one is waited for. The caller holds the repository.
func closeCheckpointTurns(ctx context.Context, repo string, turns []checkpointTurn) error {
	next := ""
	for i := len(turns) - 1; i >= 0; i-- {
		switch turns[i].Checkpoint {
		case checkpointDelayed:
			next = ""
		case checkpointFailed:
		default:
			if turns[i].End == "" && next != "" {
				if err := closeCheckpointTurn(ctx, repo, &turns[i], next); err != nil {
					return err
				}
			}
			next = turns[i].Start
		}
	}
	return nil
}

// settleCheckpointStates fails each delayed turn whose snapshot no longer runs (running
// does not name it): the engine stopped, or the session ended, before it was taken.
func settleCheckpointStates(turns []checkpointTurn, running map[int]bool) {
	for i := range turns {
		if turns[i].Checkpoint == checkpointDelayed && !running[turns[i].Seq] {
			turns[i].Checkpoint, turns[i].Reason = checkpointFailed, "the session ended before the checkpoint was taken"
		}
	}
}

// endAwaitsDelayed reports whether turn i ends where a delayed turn starts: its end is not
// known until that checkpoint completes.
func endAwaitsDelayed(turns []checkpointTurn, i int) bool {
	for _, t := range turns[i+1:] {
		switch t.Checkpoint {
		case checkpointDelayed:
			return true
		case checkpointFailed:
		default:
			return false
		}
	}
	return false
}

// turnSideRefused says why side ("start", "end" or "current") of turn i cannot be read; nil
// when it can. The folder now (current) is always read. A turn without a snapshot of its own
// has no start or end, and one whose end is a delayed turn's start has no end yet.
func turnSideRefused(turns []checkpointTurn, i int, side string) error {
	switch t := turns[i]; {
	case side == "current":
	case t.Checkpoint == checkpointDelayed || side == "end" && t.End == "" && endAwaitsDelayed(turns, i):
		return errCheckpointDelayed
	case t.Checkpoint == checkpointFailed:
		return errCheckpointFailed
	}
	return nil
}

// checkpointState is a kept turn's checkpoint as listed.
func checkpointState(t checkpointTurn) string {
	if t.Checkpoint == "" {
		return checkpointComplete
	}
	return t.Checkpoint
}

// beginCheckpoint takes the snapshot a message's turn starts from, before the message goes
// to the tool, and returns what keeps the turn, named by the message's input id, once the
// tool took the message. A message into a turn that is already open (a steer) starts
// none, and so does one sent while an accepted turn's end is unread (an interrupted turn
// whose end the tool has not written yet): its snapshot would cut that turn's changes in
// two. The folder is judged and held first, before the snapshot waits for the repository,
// and the snapshot is of the directory that was judged (holdRunFolder). Nothing here
// refuses a message. The message waits for
// its snapshot at most checkpointDeadline: past it the turn is kept as delayed and the
// snapshot completes it later (completeCheckpoint). A snapshot that fails, or that a stop
// ends while the message waits (lockRunControl), keeps the turn as failed; the log says
// why, and the conversation says so for a stop and for a delay.
func (m *Module) beginCheckpoint(ctx context.Context, tenant model.TenantID, runRef, text, inputID string, rec model.Record) func(keepOutcome) {
	nothing := func(keepOutcome) {}
	// Before the folder is read and the tool is handed the message: the turn's work starts after it.
	began := m.now()
	dir, err := m.checkpointRunDir(tenant, runRef)
	if err != nil || rec.String(colRunWorkspacePath) == "" || m.queueHold(rec) == queueHoldTurn || m.turnEndUnread(tenant, runRef) {
		return nothing
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok || lr.context == nil {
		return nothing // no live session takes the message
	}
	// The snapshot reads as the message's request does, and ends with the session, or for a
	// control while the message waits.
	snap, end := context.WithCancelCause(context.WithoutCancel(ctx))
	sessionEnded := context.AfterFunc(lr.context, func() { end(context.Canceled) })
	if !lr.checkpoints.beginMessage(end) {
		sessionEnded()
		end(errCheckpointControl)
		return m.keepWithoutCheckpoint(ctx, tenant, runRef, dir, text, inputID, errCheckpointControl)
	}
	// wentOn is the moment the message went on without its snapshot; -1 once the snapshot
	// ended first. Whichever side sets it first decides.
	wentOn := &atomic.Int64{}
	taken := make(chan messageSnapshot, 1)
	decided := make(chan int, 1) // the delayed turn's number once kept; 0 when none is
	go func() {
		defer end(nil)
		defer sessionEnded()
		// The folder is judged and held first, before any wait for the repository. On a
		// loaded host that can land after the message went on: such a hold never vouches
		// for the folder (a directory above the root swapped since leaves the root as it
		// was), and the turn is failed (run_checkpoint_snapshot.go, line 10 of its list).
		// The repository is then held from the snapshot to the turn it completes, if late.
		(&snapshotWatch{step: m.rt.checkpointStep}).at("hold", "")
		held, err := m.holdRunFolder(snap, tenant, rec)
		if err == nil && wentOn.Load() > 0 {
			held.close()
			err = errHeldLate
		}
		release := func() {}
		if err == nil {
			defer held.close()
			release, err = m.rt.lockRunContext(snap, checkpointLockKey(tenant, runRef))
			if err != nil {
				release = func() {}
			}
		}
		got := messageSnapshot{err: err}
		if err == nil {
			got = m.snapshotMessage(snap, dir, held, wentOn)
		}
		got.err, got.began = withCause(snap, got.err), began
		if wentOn.CompareAndSwap(0, -1) {
			release()
			taken <- got
			return
		}
		defer release()
		defer lr.checkpoints.lateEnded()
		// Both callers always say whether the tool took the message (keep), whatever ends.
		if seq := <-decided; seq > 0 {
			m.completeCheckpoint(lr, dir, seq, got)
		}
	}()
	// The moment the message goes on is the module's clock, and a test may stand in for the
	// deadline's timer (checkpointTimer): it can then say when the message goes on and what
	// that moment is.
	passed := make(chan struct{})
	after := realAfterFunc
	if m.rt.checkpointTimer != nil {
		after = m.rt.checkpointTimer
	}
	timer := after(checkpointDeadline, func() { close(passed) })
	defer timer.Stop()
	select {
	case got := <-taken:
		lr.checkpoints.endMessage()
		return m.keepTaken(ctx, tenant, runRef, dir, text, inputID, got)
	case <-passed:
	}
	lr.checkpoints.goLate()
	if !wentOn.CompareAndSwap(0, m.now().UnixNano()) {
		lr.checkpoints.lateEnded() // the snapshot ended as the deadline passed
		return m.keepTaken(ctx, tenant, runRef, dir, text, inputID, <-taken)
	}
	m.warnf("session checkpoint delayed", "run_ref", runRef, "deadline", checkpointDeadline)
	m.publishCheckpointNotice(tenant, runRef, "checkpoint_delayed", "This folder is taking longer than usual to checkpoint. The turn goes on, and its checkpoint is listed as delayed until it is complete; it cannot be rewound to until then.")
	return func(outcome keepOutcome) {
		seq := 0
		switch outcome {
		case keepTaken:
			seq = m.keepDelayedTurn(context.WithoutCancel(ctx), lr, dir, text, inputID, began)
		case keepUnknown:
			m.keepFailedTurn(context.WithoutCancel(ctx), tenant, runRef, dir, text, inputID, errDeliveryUnknown)
		}
		decided <- seq
	}
}

// keepOutcome is what became of the message a checkpoint was begun for.
type keepOutcome int

const (
	// keepNotTaken: the tool did not take the message, so there is no turn.
	keepNotTaken keepOutcome = iota
	// keepTaken: the tool took it, and the turn is kept.
	keepTaken
	// keepUnknown: a panic left it unknown. The turn is kept as failed, so the turns after it
	// keep their numbers.
	keepUnknown
)

// keepOutcomeOf is the outcome of a send that returned (or panicked: returned false) and
// whose tool took the message or not.
func keepOutcomeOf(returned, taken bool) keepOutcome {
	switch {
	case !returned:
		return keepUnknown
	case taken:
		return keepTaken
	}
	return keepNotTaken
}

// errHeldLate is a message's snapshot that could hold the folder only after the message
// went on: it cannot say the folder is the one the message found.
var errHeldLate = errors.New("the folder could be opened only after the message went on")

// errDeliveryUnknown is a message whose send ended in a panic before the tool's answer.
var errDeliveryUnknown = errors.New("it is not known whether the tool took the message")

// messageSnapshot is what a message's snapshot took: the tree, or why there is none.
type messageSnapshot struct {
	tree string
	err  error
	// began is when the engine began the message's checkpoint.
	began time.Time
}

// snapshotMessage takes a message's snapshot of the held folder, under the repository's
// lock. Whatever it reads after the message went on (wentOn) is kept only as the message
// found it (errFolderMovedOn).
func (m *Module) snapshotMessage(ctx context.Context, dir string, held *resolvedWorkspace, wentOn *atomic.Int64) messageSnapshot {
	repo, err := ensureCheckpointRepo(ctx, dir)
	if err != nil {
		return messageSnapshot{err: err}
	}
	tree, err := watchedSnapshot(ctx, repo, held, true, &snapshotWatch{wentOn: wentOn, step: m.rt.checkpointStep})
	return messageSnapshot{tree: tree, err: err}
}

// withCause names what ended ctx (a control, or the session's end) in err, a failure that
// ctx's end caused.
func withCause(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); err != nil && cause != nil && !errors.Is(err, cause) {
		return fmt.Errorf("%w: %w", cause, err)
	}
	return err
}

// keepTaken keeps the turn of a snapshot the message waited for.
func (m *Module) keepTaken(ctx context.Context, tenant model.TenantID, runRef, dir, text, inputID string, got messageSnapshot) func(keepOutcome) {
	if got.err != nil {
		return m.keepWithoutCheckpoint(ctx, tenant, runRef, dir, text, inputID, got.err)
	}
	return func(outcome keepOutcome) {
		switch outcome {
		case keepNotTaken:
			return
		case keepUnknown:
			m.keepFailedTurn(context.WithoutCancel(ctx), tenant, runRef, dir, text, inputID, errDeliveryUnknown)
			return
		}
		if err := m.appendCheckpointAt(context.WithoutCancel(ctx), tenant, runRef, dir, got.tree, text, inputID, got.began); err != nil {
			m.warnf("session checkpoint not kept", "run_ref", runRef, "error", err)
		}
	}
}

// keepWithoutCheckpoint keeps the turn of a message whose snapshot failed, as failed: the
// turns after it keep their numbers.
func (m *Module) keepWithoutCheckpoint(ctx context.Context, tenant model.TenantID, runRef, dir, text, inputID string, cause error) func(keepOutcome) {
	m.warnf("session checkpoint not taken", "run_ref", runRef, "error", cause)
	if errors.Is(cause, errCheckpointControl) {
		m.publishCheckpointNotice(tenant, runRef, "checkpoint_not_taken", "A stop came while this folder was being checkpointed, so this turn has no checkpoint to rewind to. Its changes join the previous turn's.")
	}
	return func(outcome keepOutcome) {
		if outcome != keepNotTaken {
			m.keepFailedTurn(context.WithoutCancel(ctx), tenant, runRef, dir, text, inputID, cause)
		}
	}
}

// keepFailedTurn keeps the turn of a message as failed, saying why (cause).
func (m *Module) keepFailedTurn(ctx context.Context, tenant model.TenantID, runRef, dir, text, inputID string, cause error) {
	turn := m.newCheckpointTurn(text, inputID)
	turn.Checkpoint, turn.Reason = checkpointFailed, checkpointFailure(cause)
	if _, err := m.keepCheckpointTurn(ctx, tenant, runRef, dir, turn, nil); err != nil {
		m.warnf("session checkpoint not kept", "run_ref", runRef, "error", err)
	}
}

// keepDelayedTurn keeps the turn of a message that went on without its snapshot, as delayed,
// and returns its number; 0 when it could not be kept.
func (m *Module) keepDelayedTurn(ctx context.Context, lr *liveRun, dir, text, inputID string, began time.Time) int {
	turn, work := m.newCheckpointTurn(text, inputID), &lr.checkpoints
	turn.Checkpoint, turn.StartedAt = checkpointDelayed, began.UTC().Format(time.RFC3339Nano)
	if err := lr.context.Err(); err != nil {
		// The session ended, and its snapshot with it.
		turn.Checkpoint, turn.Reason, work = checkpointFailed, checkpointFailure(err), nil
	}
	seq, err := m.keepCheckpointTurn(ctx, lr.tenant, lr.runRef, dir, turn, work)
	if work == nil {
		seq = 0 // nothing to complete
	}
	if err != nil {
		m.warnf("session checkpoint not kept", "run_ref", lr.runRef, "error", err)
		return 0
	}
	return seq
}

// completeCheckpoint ends the delayed turn seq with what its snapshot took: the tree it
// starts from, or failed and why. The caller holds the repository's lock.
func (m *Module) completeCheckpoint(lr *liveRun, dir string, seq int, got messageSnapshot) {
	ctx, cancel := context.WithTimeout(context.Background(), worktreeGitTimeout)
	defer cancel()
	err := func() error {
		releaseTurns, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(lr.tenant, lr.runRef))
		if err != nil {
			return err
		}
		defer releaseTurns()
		defer lr.checkpoints.delayedEnded(seq) // under the index's lock: the turn is never listed delayed and not running
		turns, err := readCheckpointTurns(dir)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Seq == seq })
		if i < 0 || turns[i].Checkpoint != checkpointDelayed {
			return nil // already settled, by a later run of the session
		}
		if got.err == nil {
			turns[i].Start, turns[i].Checkpoint = got.tree, ""
		} else {
			turns[i].Checkpoint, turns[i].Reason = checkpointFailed, checkpointFailure(got.err)
		}
		_, running := m.delayedCheckpoints(lr.tenant, lr.runRef)
		settleCheckpointStates(turns, running)
		if err := closeCheckpointTurns(ctx, filepath.Join(dir, checkpointRepoDir), turns); err != nil {
			// The turns stay open; the next turn kept closes them.
			m.warnf("sessions: the turns before a delayed checkpoint were not closed", "run_ref", lr.runRef, "error", err)
		}
		return writeCheckpointTurns(dir, turns)
	}()
	if err != nil {
		lr.checkpoints.delayedEnded(seq)
		m.warnf("session checkpoint not kept", "run_ref", lr.runRef, "seq", seq, "error", err)
	}
	if got.err != nil {
		m.warnf("session checkpoint not taken", "run_ref", lr.runRef, "seq", seq, "error", got.err)
		m.publishCheckpointNotice(lr.tenant, lr.runRef, "checkpoint_failed", "The delayed checkpoint of turn "+strconv.Itoa(seq)+" could not be taken ("+checkpointFailure(got.err)+"), so that turn has no checkpoint to rewind to. Its changes join the previous turn's.")
	}
}

// checkpointFailure says why a turn has no checkpoint, in fixed words: never a path.
func checkpointFailure(err error) string {
	switch {
	case errors.Is(err, errFolderMovedOn):
		return "the folder changed too near the message for its checkpoint to show it as the message found it"
	case errors.Is(err, errCheckpointControl):
		return "a stop, interrupt, resume or cleanup came first"
	case errors.Is(err, errDeliveryUnknown), errors.Is(err, errHeldLate):
		return err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "the folder took longer to read than a checkpoint is allowed"
	case errors.Is(err, context.Canceled):
		return "the session ended before the checkpoint was taken"
	}
	return "the folder could not be read"
}

// newCheckpointTurn is the turn of a message, as kept: the start of its text, and when.
func (m *Module) newCheckpointTurn(prompt, inputID string) checkpointTurn {
	turn := checkpointTurn{Prompt: prompt, InputID: inputID, At: m.now().UTC().Format(time.RFC3339)}
	if len(prompt) > checkpointPromptMax {
		turn.Prompt, turn.Clipped = strings.ToValidUTF8(prompt[:checkpointPromptMax], ""), true
	}
	return turn
}

// keepCheckpointTurn adds turn, which has no checkpoint (delayed or failed), to the run's
// index under the index's lock alone and returns its number. A delayed turn is named in
// work (its snapshot runs) under the same lock.
func (m *Module) keepCheckpointTurn(ctx context.Context, tenant model.TenantID, runRef, dir string, turn checkpointTurn, work *checkpointWork) (int, error) {
	release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
	if err != nil {
		return 0, err
	}
	defer release()
	turns, err := m.nextCheckpointTurn(dir, tenant, runRef, &turn)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	if err := writeCheckpointTurns(dir, turns); err != nil {
		return 0, err
	}
	if work != nil {
		work.delayedRuns(turn.Seq)
	}
	return turn.Seq, nil
}

// nextCheckpointTurn reads the run's index, numbers turn after its last turn and returns
// the index with turn added. The caller holds the index's lock.
func (m *Module) nextCheckpointTurn(dir string, tenant model.TenantID, runRef string, turn *checkpointTurn) ([]checkpointTurn, error) {
	turns, err := readCheckpointTurns(dir)
	if err != nil {
		return nil, err
	}
	if len(turns) >= checkpointMaxTurns {
		return nil, fmt.Errorf("this session has the most turns kept (%d)", checkpointMaxTurns)
	}
	_, running := m.delayedCheckpoints(tenant, runRef)
	settleCheckpointStates(turns, running)
	turn.Seq = 1
	if n := len(turns); n > 0 {
		turn.Seq = turns[n-1].Seq + 1
	}
	// The live session's turn now runs as this one: its end is kept as this turn's
	// (keepTurnLeft).
	if lr, ok := m.rt.getLive(tenant, runRef); ok {
		lr.checkpoints.began(turn.Seq)
	}
	return append(turns, *turn), nil
}

// errCheckpointControl ends a message's snapshot for a stop, an interrupt, a resume or a
// cleanup that waits for the run's lock.
var errCheckpointControl = errors.New("a stop, interrupt, resume or cleanup came first")

// checkpointWork is what a live session's checkpoints do beside the run's lock: the
// message's snapshot that a control ends, and the controls waiting meanwhile.
type checkpointWork struct {
	mu sync.Mutex
	// message ends the message's snapshot that runs; nil when none does.
	message context.CancelCauseFunc
	// controls counts the controls waiting for the run's lock: no message snapshot starts
	// while one waits.
	controls int
	// warming is true while a background pass runs; again asks it for one more.
	warming, again bool
	// late counts the message snapshots that go on after their message; delayed names, by
	// number, the delayed turns whose snapshot still runs.
	late    int
	delayed map[int]bool
	// turn is the number of the turn kept for the tool's turn that runs, until its end
	// takes it (ended); 0 when none is.
	turn int
}

// began says the tool's turn that runs is kept as turn seq.
func (w *checkpointWork) began(seq int) {
	w.mu.Lock()
	w.turn = seq
	w.mu.Unlock()
}

// ended takes the number of the turn whose end the tool just said, 0 when none was kept.
func (w *checkpointWork) ended() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	seq := w.turn
	w.turn = 0
	return seq
}

// warmCheckpoint starts the background pass: when the session
// goes live and after every turn's end, the session's folder is snapshotted as the message
// does it, and what was read is kept for the next snapshot (checkpointSnapshot remembers),
// so the message's own snapshot re-reads only stat and what changed since. It takes the
// checkpoint repository's lock only, never the run's: a message whose snapshot comes
// meanwhile waits for it within its own bound. It reads through the held folder like every
// snapshot, keeps no turn, and ends when the session ends (the run's context); an engine stop
// waits for that end. One pass runs at a time; a turn that ends during one asks for one more
// after it.
func (m *Module) warmCheckpoint(lr *liveRun) {
	if lr == nil || lr.context == nil {
		return
	}
	if _, err := m.checkpointRunDir(lr.tenant, lr.runRef); err != nil {
		return
	}
	w := &lr.checkpoints
	w.mu.Lock()
	if w.warming {
		w.again = true
		w.mu.Unlock()
		return
	}
	w.warming = true
	w.mu.Unlock()
	m.startRunFollowUp(func() {
		for {
			m.warmCheckpointOnce(lr)
			w.mu.Lock()
			if !w.again || lr.context.Err() != nil {
				w.warming, w.again = false, false
				w.mu.Unlock()
				return
			}
			w.again = false
			w.mu.Unlock()
		}
	})
}

// warmCheckpointOnce is one background pass. A pass that fails is said in the debug log
// only: the message's own snapshot says what it could not take.
func (m *Module) warmCheckpointOnce(lr *liveRun) {
	ctx := lr.context
	if ctx.Err() != nil || m.runtimeData(ctx) == nil {
		return
	}
	dir, err := m.checkpointRunDir(lr.tenant, lr.runRef)
	if err != nil {
		return
	}
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if err != nil || rec.String(colRunWorkspacePath) == "" {
		return
	}
	held, err := m.holdRunFolder(ctx, lr.tenant, rec)
	if err == nil {
		_, err = m.snapshotRun(ctx, lr.tenant, lr.runRef, dir, held)
		held.close()
	}
	if err != nil && ctx.Err() == nil {
		m.debugf("session checkpoint not warmed", "run_ref", lr.runRef, "error", err)
	}
}

// beginMessage registers the message's snapshot, ended by end; false when a control waits.
func (w *checkpointWork) beginMessage(end context.CancelCauseFunc) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.controls > 0 {
		return false
	}
	w.message = end
	return true
}

func (w *checkpointWork) endMessage() {
	w.mu.Lock()
	w.message = nil
	w.mu.Unlock()
}

// goLate: the message goes on without its snapshot, which a control no longer ends.
func (w *checkpointWork) goLate() {
	w.mu.Lock()
	w.message = nil
	w.late++
	w.mu.Unlock()
}

func (w *checkpointWork) lateEnded() {
	w.mu.Lock()
	w.late--
	w.mu.Unlock()
}

// delayedRuns names the delayed turn seq, whose snapshot runs.
func (w *checkpointWork) delayedRuns(seq int) {
	w.mu.Lock()
	if w.delayed == nil {
		w.delayed = map[int]bool{}
	}
	w.delayed[seq] = true
	w.mu.Unlock()
}

func (w *checkpointWork) delayedEnded(seq int) {
	w.mu.Lock()
	delete(w.delayed, seq)
	w.mu.Unlock()
}

// delayedCheckpoints reports whether a message's snapshot of the run goes on after its
// message (late), and the delayed turns whose snapshot runs.
func (m *Module) delayedCheckpoints(tenant model.TenantID, runRef string) (late bool, running map[int]bool) {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return false, nil
	}
	w := &lr.checkpoints
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.late > 0, maps.Clone(w.delayed)
}

// controlWaits ends the message's snapshot that runs and keeps the next from starting
// until controlHolds.
func (w *checkpointWork) controlWaits() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.controls++
	if w.message != nil {
		w.message(errCheckpointControl)
	}
}

func (w *checkpointWork) controlHolds() {
	w.mu.Lock()
	w.controls--
	w.mu.Unlock()
}

// lockRunControl is the run's lock for a stop, an interrupt, a resume or a cleanup. A
// message's snapshot the message waits for under that lock is ended first, so the control
// never waits for it: the message goes to the tool without a checkpoint just before the
// control, as if the control had come a moment later. One that went on after its
// message is not under the run's lock, and goes on.
func (m *Module) lockRunControl(ctx context.Context, tenant model.TenantID, runRef string) (func(), error) {
	if lr, ok := m.rt.getLive(tenant, runRef); ok {
		lr.checkpoints.controlWaits()
		defer lr.checkpoints.controlHolds()
	}
	return m.rt.lockRunContext(ctx, liveKey(tenant, runRef))
}

// publishCheckpointNotice tells the conversation what became of a turn's checkpoint: code is
// checkpoint_not_taken, checkpoint_delayed or checkpoint_failed.
func (m *Module) publishCheckpointNotice(tenant model.TenantID, runRef, code, why string) {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return
	}
	data, _ := json.Marshal(struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}{"olivares_notice", code, why})
	m.publishRuntimeOutput(lr, streamStdout, lr.redact.apply(data), m.now())
}

// turnEndUnread reports an accepted input whose turn has not ended as far as the engine
// has read: a Claude Code result not read yet for every message it took, or a driver's
// turn still active.
func (m *Module) turnEndUnread(tenant model.TenantID, runRef string) bool {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return false
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.session != nil {
		return lr.session.ActiveTurn() != ""
	}
	return lr.claudePendingTurns > 0
}

// snapshotRun is checkpointSnapshot for a run, under its checkpoint lock.
func (m *Module) snapshotRun(ctx context.Context, tenant model.TenantID, runRef, dir string, folder *resolvedWorkspace) (string, error) {
	release, err := m.rt.lockRunContext(ctx, checkpointLockKey(tenant, runRef))
	if err != nil {
		return "", err
	}
	defer release()
	repo, err := ensureCheckpointRepo(ctx, dir)
	if err != nil {
		return "", err
	}
	return checkpointSnapshot(ctx, repo, folder, true)
}

// appendCheckpoint keeps the turn that starts at tree, closing the one before it there.
func (m *Module) appendCheckpoint(ctx context.Context, tenant model.TenantID, runRef, dir, tree, prompt, inputID string) error {
	return m.appendCheckpointAt(ctx, tenant, runRef, dir, tree, prompt, inputID, m.now())
}

// appendCheckpointAt is appendCheckpoint for a turn whose checkpoint began at began.
func (m *Module) appendCheckpointAt(ctx context.Context, tenant model.TenantID, runRef, dir, tree, prompt, inputID string, began time.Time) error {
	release, err := m.rt.lockRunContext(ctx, checkpointLockKey(tenant, runRef))
	if err != nil {
		return err
	}
	defer release()
	releaseTurns, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
	if err != nil {
		return err
	}
	defer releaseTurns()
	turn := m.newCheckpointTurn(prompt, inputID)
	turn.Start, turn.StartedAt = tree, began.UTC().Format(time.RFC3339Nano)
	turns, err := m.nextCheckpointTurn(dir, tenant, runRef, &turn)
	if err != nil {
		return err
	}
	if err := closeCheckpointTurns(ctx, filepath.Join(dir, checkpointRepoDir), turns); err != nil {
		return err
	}
	return writeCheckpointTurns(dir, turns)
}

// removeCheckpoints deletes what a released session kept, once a background pass that
// was still ending (warmCheckpoint) let go of it.
func (m *Module) removeCheckpoints(tenant model.TenantID, runRef string) {
	dir, err := m.checkpointRunDir(tenant, runRef)
	if err == nil {
		var release, releaseTurns func()
		if release, err = m.rt.lockRunContext(context.Background(), checkpointLockKey(tenant, runRef)); err == nil {
			if releaseTurns, err = m.rt.lockRunContext(context.Background(), checkpointTurnsKey(tenant, runRef)); err == nil {
				err = os.RemoveAll(dir)
				releaseTurns()
			}
			release()
		}
	}
	if err != nil && !errors.Is(err, errNoCheckpoints) {
		m.warnf("sessions: the checkpoints of a released session were not removed", "run_ref", runRef, "error", err)
	}
}

// checkpointUnavailable says why a run's folder cannot be checkpointed, "" when it can.
func (m *Module) checkpointUnavailable(tenant model.TenantID, runRef, folder string) (string, error) {
	if _, err := m.checkpointRunDir(tenant, runRef); err != nil {
		if errors.Is(err, errNoCheckpoints) {
			return err.Error(), nil
		}
		return "", err
	}
	if folder == "" {
		return "this session has no folder", nil
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return "the session's folder is gone", nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "git is not available on this node", nil
	}
	return "", nil
}

// handleRunCheckpoints lists the session's turns, oldest first: the prompt of each and the
// files it changed, read from snapshots the engine took (nothing is executed in the
// folder). The newest turn lists the folder's changes so far. A session whose folder
// cannot be checkpointed answers available false and why.
func (m *Module) handleRunCheckpoints(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	rec, err := m.loadRun(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	folder := rec.String(colRunWorkspacePath)
	out := runCheckpointsDTO{Turns: []runCheckpointDTO{}, Files: []worktreeDiffFile{}}
	if out.Reason, err = m.checkpointUnavailable(mc.Tenant, ref, folder); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if out.Reason != "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	// The folder is judged, and what is read below is the directory that was judged. The
	// workspace's allowed subpaths bound every list here, as they bound a file read.
	ws, err := m.holdRunFolder(r.Context(), mc.Tenant, rec)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	defer ws.close()
	if err := m.listsRunFolder(r.Context(), mc, ws); err != nil {
		writeRunErr(w, r, err)
		return
	}
	out.Available = true
	dir, _ := m.checkpointRunDir(mc.Tenant, ref)
	// A message's snapshot that goes on after its message holds the repository: the turns
	// are then listed from the index alone, without the folder now.
	late, _ := m.delayedCheckpoints(mc.Tenant, ref)
	if !late {
		release, err := m.rt.lockRunContext(r.Context(), checkpointLockKey(mc.Tenant, ref))
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		defer release()
	}
	turns, err := m.readCheckpointIndex(r.Context(), mc.Tenant, ref, dir)
	if err != nil {
		if errors.Is(err, errReadingTurns) {
			api.LogRequestFailed(r.Context(), err)
			writeJSON(w, http.StatusInternalServerError, errorBody("could not read the session's turns"))
			return
		}
		writeRunErr(w, r, err)
		return
	}
	if len(turns) == 0 {
		writeJSON(w, http.StatusOK, out)
		return
	}
	// The folder now: the open turn's end and the whole session's, from the first turn
	// with a checkpoint. A snapshot or a diff that cannot be read leaves that part without
	// files; it never fails the list.
	repo := filepath.Join(dir, checkpointRepoDir)
	var now string
	var nowErr error = errCheckpointDelayed
	if !late {
		now, nowErr = checkpointSnapshot(r.Context(), repo, ws, true)
	}
	if first := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Start != "" }); nowErr == nil && first >= 0 {
		var err error
		out.Files, out.Truncated, err = m.rt.checkpointDiffs.diff(r.Context(), repo, turns[first].Start, now)
		if err != nil {
			m.warnf("sessions: the session's changes could not be read", "run_ref", ref, "error", err)
			out.Files, out.Truncated = nil, false
		}
		out.Files = ws.inScopeFiles(out.Files)
		if out.Files == nil {
			out.Files = []worktreeDiffFile{}
		}
	} else if nowErr != nil && !late {
		m.warnf("sessions: the session's folder could not be read", "run_ref", ref, "error", nowErr)
	}
	for i, t := range turns {
		dto := runCheckpointDTO{Seq: t.Seq, Prompt: t.Prompt, InputID: t.InputID, Clipped: t.Clipped, At: t.At, Files: t.Files, Truncated: t.Truncated,
			Checkpoint: checkpointState(t), CheckpointReason: t.Reason}
		switch {
		case t.Checkpoint != "" || t.End == "" && endAwaitsDelayed(turns, i):
			// No snapshot of its own yet, or none at all, or its end is a delayed turn's start.
			dto.Files, dto.Truncated, dto.FilesUnreadable = nil, false, true
		case t.End == "":
			// The newest turn with a checkpoint: its files are what the folder differs by now.
			dto.Open = i == len(turns)-1
			err := nowErr
			if err == nil {
				dto.Files, dto.Truncated, err = m.rt.checkpointDiffs.diff(r.Context(), repo, t.Start, now)
			}
			if err != nil {
				if !late {
					m.warnf("sessions: the files of a turn could not be read", "run_ref", ref, "seq", t.Seq, "error", err)
				}
				dto.Files, dto.Truncated, dto.FilesUnreadable = nil, false, true
			}
		}
		dto.Files = ws.inScopeFiles(dto.Files)
		if dto.Files == nil {
			dto.Files = []worktreeDiffFile{}
		}
		out.Turns = append(out.Turns, dto)
	}
	writeJSON(w, http.StatusOK, out)
}

// errReadingTurns is a run's turn index that could not be read.
var errReadingTurns = errors.New("could not read the session's turns")

// readCheckpointIndex reads the run's turns under the index's lock, each delayed turn whose
// snapshot no longer runs read as failed (settleCheckpointStates).
func (m *Module) readCheckpointIndex(ctx context.Context, tenant model.TenantID, runRef, dir string) ([]checkpointTurn, error) {
	release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
	if err != nil {
		return nil, err
	}
	defer release()
	turns, err := readCheckpointTurns(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errReadingTurns, err)
	}
	_, running := m.delayedCheckpoints(tenant, runRef)
	settleCheckpointStates(turns, running)
	return turns, nil
}

// handleRunRewind puts the session's folder back as it was before a turn (to start), or
// as it was when the turn ended (to end, which undoes a rewind). Files the turns since
// changed or added are restored or removed; nothing else in the folder is touched, and
// the conversation of the tool is not changed. It needs the run's write permission, a
// folder that is not read-only, and a session that is not working on a turn; the intent
// is sealed in the ledger before the first file changes.
func (m *Module) handleRunRewind(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	ref := chi.URLParam(r, "ref")
	seq, err := strconv.Atoi(chi.URLParam(r, "seq"))
	if err != nil || seq < 1 {
		writeJSON(w, http.StatusBadRequest, errorBody("seq must be the number of a turn"))
		return
	}
	var body runRewindRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.To != "start" && body.To != "end" {
		writeJSON(w, http.StatusBadRequest, errorBody("to must be start or end"))
		return
	}
	dir, err := m.checkpointRunDir(mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, &runErr{http.StatusServiceUnavailable, err.Error()})
		return
	}
	g, rec, release, err := m.openRunGit(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	defer release()
	if hold := m.queueHold(rec); hold == queueHoldTurn || hold == queueHoldApproval {
		writeRunErr(w, r, conflictErr("the session is working: interrupt it, or wait for its turn to end, before rewinding"))
		return
	}
	if g.workspace != nil && g.workspace.mountMode == mountNoDelete {
		writeRunErr(w, r, &runErr{http.StatusForbidden, "this session folder does not allow removing files, so it cannot be rewound"})
		return
	}
	out, err := m.rewind(r.Context(), mc, rec, g, dir, seq, body.To)
	if err != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// rewind is handleRunRewind after admission, under the run's lock. While a checkpoint of
// the session is delayed it is refused at once, without waiting for the repository the
// snapshot holds; a turn without a checkpoint (failed) is refused.
func (m *Module) rewind(ctx context.Context, mc api.ModuleContext, rec model.Record, g sessionGit, dir string, seq int, to string) (runRewindDTO, error) {
	ref := rec.String(colRunRef)
	if late, _ := m.delayedCheckpoints(mc.Tenant, ref); late {
		return runRewindDTO{}, errCheckpointDelayed
	}
	if m.rt.rewindAdmitted != nil {
		m.rt.rewindAdmitted()
	}
	release, err := m.rt.lockRunContext(ctx, checkpointLockKey(mc.Tenant, ref))
	if err != nil {
		return runRewindDTO{}, err
	}
	defer release()
	// The index is held until the newest turn is closed below. The run's lock keeps every
	// message out meanwhile, so no turn is added.
	releaseTurns, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(mc.Tenant, ref))
	if err != nil {
		return runRewindDTO{}, err
	}
	defer func() {
		if releaseTurns != nil {
			releaseTurns()
		}
	}()
	turns, err := readCheckpointTurns(dir)
	if err != nil {
		return runRewindDTO{}, err
	}
	_, running := m.delayedCheckpoints(mc.Tenant, ref)
	settleCheckpointStates(turns, running)
	if slices.ContainsFunc(turns, func(t checkpointTurn) bool { return t.Checkpoint == checkpointDelayed }) {
		return runRewindDTO{}, errCheckpointDelayed
	}
	i := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Seq == seq })
	if i < 0 {
		return runRewindDTO{}, &runErr{http.StatusNotFound, "this session has no such turn"}
	}
	if turns[i].Checkpoint == checkpointFailed {
		return runRewindDTO{}, errCheckpointFailed
	}
	repo := filepath.Join(dir, checkpointRepoDir)
	// The directory openRunGit judged, held: the snapshot reads it and the restore writes it,
	// whatever its name leads to from here on.
	admitted := g.workspace
	if admitted == nil {
		admitted = &resolvedWorkspace{}
	}
	held, err := holdRunDir(admitted, g.dir)
	if err != nil {
		return runRewindDTO{}, err
	}
	defer held.close()
	// The folder as it is now closes the newest turn with a checkpoint (any failed turn
	// after it counts in it), so the state before the rewind is kept and a rewind can be
	// undone.
	now, err := checkpointSnapshot(ctx, repo, held, true)
	if err != nil {
		return runRewindDTO{}, err
	}
	if err := closeCheckpointTurns(ctx, repo, turns); err != nil {
		return runRewindDTO{}, err
	}
	newest := len(turns) - 1
	for newest >= 0 && turns[newest].Start == "" {
		newest--
	}
	if newest >= 0 && turns[newest].End == "" {
		if err := closeCheckpointTurn(ctx, repo, &turns[newest], now); err != nil {
			return runRewindDTO{}, err
		}
	}
	if err := writeCheckpointTurns(dir, turns); err != nil {
		return runRewindDTO{}, err
	}
	releaseTurns()
	releaseTurns = nil
	target := turns[i].Start
	if to == "end" {
		target = turns[i].End
	}
	if target == "" {
		return runRewindDTO{}, errCheckpointFailed
	}
	files, truncated, err := checkpointDiff(ctx, repo, now, target)
	if err != nil {
		return runRewindDTO{}, err
	}
	if truncated {
		return runRewindDTO{}, &runErr{http.StatusUnprocessableEntity, "too many files differ to rewind here"}
	}
	// Rewinding overwrites or removes files changed after the target turn. What git has to
	// do, and finding each file once (workspace_entry.go), comes before anything is locked.
	restored := make([]string, 0, len(files))
	for _, f := range files {
		restored = append(restored, f.Path)
	}
	restore, err := prepareRestore(ctx, dir, repo, held, target, files)
	if err != nil {
		return runRewindDTO{}, err
	}
	defer restore.close()
	session := func(ctx context.Context) error {
		if err := m.guardRunDestructionHold(ctx, mc.Tenant, ref, "the session's checkpoints and files",
			"this session or its folder is under a legal hold; checkpoints cannot be rewound until the hold is released"); err != nil {
			return err
		}
		if g.workspace == nil {
			return nil
		}
		return m.guardFolderHold(ctx, mc.Tenant, g.workspace.ref)
	}
	// A rewind writes the folder's own files and nothing in its Git directories: a hold on the
	// repository the folder is a linked worktree of does not refuse it.
	g.gitUnderHold = nil
	if err := m.onEntries(ctx, mc.Tenant, "checkpoint-rewind", g.workspace, session, restore.entries, func(ctx context.Context) error {
		if err := m.beginRunGitWrite(ctx, mc.Tenant, rec, g, mc.Principal, "rewind", map[string]any{"seq": seq, "to": to}, nil, restored...); err != nil {
			return err
		}
		if err := restore.run(); err != nil {
			return refusalWithCause(&runErr{http.StatusInternalServerError, "the rewind did not finish: " + gitMessage(err.Error())}, err)
		}
		return nil
	}); err != nil {
		return runRewindDTO{}, err
	}
	out := runRewindDTO{Seq: seq, To: to, Files: make([]rewindFile, 0, len(files))}
	for _, f := range files {
		// files read as the target is to now: a path the target has is restored, one it lacks removed.
		action := "restored"
		if f.Status == "deleted" {
			action = "removed"
		}
		out.Files = append(out.Files, rewindFile{Path: f.Path, Action: action})
	}
	return out, nil
}

// checkpointRestore is what makes a held folder hold what a checkpoint's tree holds at each
// of files (the diff from the folder now to that tree): a path only the folder has is
// removed, any other is placed from the copy git materialized in staging, a directory of the
// engine's own. Git never sees the folder here: its work tree is that directory. There it
// writes a link as a file that holds the link's text, so the engine meets no link of its own
// making. Each entry is where files names it, and is to be judged before run.
type checkpointRestore struct {
	root    *os.Root
	staging string
	files   []worktreeDiffFile
	entries []*namedEntry
}

func prepareRestore(ctx context.Context, dir, repo string, held *resolvedWorkspace, target string, files []worktreeDiffFile) (r *checkpointRestore, err error) {
	ctx = checkpointGit(ctx, repo)
	r = &checkpointRestore{root: held.root, files: files}
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	var place []string
	for _, f := range files {
		if !isRepoRelativePath(f.Path) {
			return nil, badRequest("checkpoint path is outside the folder")
		}
		// A file or a link may stand where the checkpoint has the file's folder: it is one of
		// files too, and goes first.
		entry, err := held.entryBelow(filepath.FromSlash(f.Path))
		if err != nil && !errors.Is(err, errTraversal) {
			return nil, mapFSErr(err)
		}
		r.entries = append(r.entries, entry)
		if f.Status != "deleted" { // in the folder now, not in target
			place = append(place, f.Path)
		}
	}
	if len(place) == 0 {
		return r, nil
	}
	if r.staging, err = os.MkdirTemp(dir, "restore-"); err != nil {
		return nil, err
	}
	if _, err := gitOK(ctx, repo, "read-tree", target); err != nil {
		return nil, err
	}
	for batch := range slices.Chunk(place, checkpointBatch) {
		args := append([]string{"-c", "core.symlinks=false", "checkout-index", "-f", "--prefix=" + r.staging + "/", "--"}, batch...)
		if _, err := shadowGit(ctx, repo, r.staging, args...); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// restoreCheckpoint restores into a folder where the organization keeps nothing: the new one of
// a fork.
func restoreCheckpoint(ctx context.Context, dir, repo string, held *resolvedWorkspace, target string, files []worktreeDiffFile) error {
	restore, err := prepareRestore(ctx, dir, repo, held, target, files)
	if err != nil {
		return err
	}
	defer restore.close()
	for _, e := range restore.entries {
		e.rule = recordsRule{judged: true}
	}
	return restore.run()
}

func (r *checkpointRestore) close() {
	for _, e := range r.entries {
		e.close()
	}
	_ = os.RemoveAll(r.staging)
}

// run changes the folder: what goes first, since a file may take the place of a folder.
func (r *checkpointRestore) run() error {
	var failed []error
	for i, f := range r.files {
		if f.Status == "deleted" {
			failed = append(failed, r.remove(r.entries[i]))
		}
	}
	for i, f := range r.files {
		if f.Status != "deleted" {
			failed = append(failed, r.place(filepath.Join(r.staging, filepath.FromSlash(f.Path)), r.entries[i], f.link))
		}
	}
	return errors.Join(failed...)
}

// remove removes a file the turns added, and the folders it leaves empty.
func (r *checkpointRestore) remove(e *namedEntry) error {
	if err := e.remove(false); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errFileNotExist) {
		return err
	}
	if e.rule.keeps() {
		return nil // a kept folder keeps its folders too
	}
	for name := filepath.Dir(e.name); name != "."; name = filepath.Dir(name) {
		parent, _, err := openDirBelow(r.root, filepath.Dir(name), false)
		if err != nil {
			break
		}
		if dir, st, derr := openDirAt(parent, filepath.Base(name)); derr != nil {
			err = derr
		} else {
			_ = dir.Close()
			if rule, kept := e.kept[statID(st)]; !kept || !rule.keeps() {
				err = removeName(parent, filepath.Base(name), true)
			} else {
				err = errEntryChanged
			}
		}
		_ = parent.Close()
		if err != nil {
			break // not empty, or not ours to remove
		}
	}
	return nil
}

// place puts the file git materialized at staged at the entry, as the link whose text it holds
// when link is true, replacing what is there.
func (r *checkpointRestore) place(staged string, e *namedEntry, link bool) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return err
	}
	if e.dir == nil {
		// Its folder was not there to judge it in: the file is only added.
		if e.dir, _, err = openDirBelow(r.root, filepath.Dir(e.name), true); err != nil {
			return err
		}
	}
	if _, err := e.again(); err != nil {
		return err
	}
	if info.IsDir() { // a nested repository: only its place
		if e.isDir() {
			return nil
		}
		return unix.Mkdirat(int(e.dir.Fd()), e.base, 0o755)
	}
	if e.isDir() { // an empty one, or the file has no place
		if err := errors.Join(e.remove(false), e.look()); err != nil {
			return err
		}
	}
	if link {
		to, err := os.ReadFile(staged)
		if err != nil {
			return err
		}
		return e.putLink(string(to))
	}
	tmp := asideName()
	src, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := e.stage(tmp, src, info.Mode().Perm(), false); err != nil {
		return err
	}
	return e.putStaged(tmp, false)
}

// readTurnFile reads stored snapshots through the bounded blob reader and the current
// side through the governed file opener. Only turn numbers and sides are accepted,
// never a caller-supplied object id or repository.
func (m *Module) readTurnFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, root *os.Root, ws *resolvedWorkspace) {
	seq, err := strconv.Atoi(r.URL.Query().Get("turn"))
	side := r.URL.Query().Get("side")
	file := r.URL.Query().Get("path")
	if err != nil || seq < 1 || (side != "start" && side != "end" && side != "current") || !isRepoRelativePath(file) || r.URL.Query().Get("rev") != "" {
		writeJSON(w, http.StatusBadRequest, errorBody("a positive turn, start, end or current side, and relative file path are required"))
		return
	}
	ref := chi.URLParam(r, "ref")
	dir, err := m.checkpointRunDir(mc.Tenant, ref)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody("turn checkpoints are unavailable"))
		return
	}
	// While a snapshot goes on after its message it holds the repository: a side that
	// waits for it is refused at once, from the index alone.
	if late, _ := m.delayedCheckpoints(mc.Tenant, ref); late {
		if turns, err := m.readCheckpointIndex(r.Context(), mc.Tenant, ref, dir); err == nil {
			if i := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Seq == seq }); i >= 0 {
				if err := turnSideRefused(turns, i, side); err != nil {
					writeRunErr(w, r, err)
					return
				}
			}
		}
	}
	release, err := m.rt.lockRunContext(r.Context(), checkpointLockKey(mc.Tenant, ref))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	defer release()
	turns, err := m.readCheckpointIndex(r.Context(), mc.Tenant, ref, dir)
	if err != nil {
		if errors.Is(err, errReadingTurns) {
			api.LogRequestFailed(r.Context(), err)
			writeJSON(w, http.StatusInternalServerError, errorBody("could not read the session's turns"))
			return
		}
		writeRunErr(w, r, err)
		return
	}
	for i, turn := range turns {
		if turn.Seq != seq {
			continue
		}
		if err := turnSideRefused(turns, i, side); err != nil {
			writeRunErr(w, r, err)
			return
		}
		tree := turn.Start
		repo := filepath.Join(dir, checkpointRepoDir)
		// Only a file the session's turns list is served, at any side: never another file of
		// the folder or of its snapshots.
		if !m.turnsChanged(r.Context(), mc.Tenant, ref, repo, ws, turns, file) {
			writeJSON(w, http.StatusNotFound, errorBody(errNotAChange.Error()))
			return
		}
		if side != "start" {
			tree = turn.End
			if tree == "" || side == "current" {
				out, err := readChangedFile(root, ws, file)
				var refusal *runErr
				if errors.As(err, &refusal) && refusal.status == http.StatusNotFound {
					err = nil // a deleted current side is empty, as an absent snapshot side is
				}
				if errors.Is(err, fs.ErrInvalid) {
					err = badRequest("path must name a regular file inside the session's folder")
				}
				if err != nil {
					writeRunErr(w, r, err)
					return
				}
				// Keep the snapshot's policy (a file the ignore rules leave out is not
				// shown) by the snapshot's own rule, asked of the directory this request
				// holds: git reads no path of the folder.
				kept, err := folderKeeps(r.Context(), repo, ws, file)
				if err != nil {
					api.LogRequestFailed(r.Context(), err)
					writeJSON(w, http.StatusInternalServerError, errorBody("could not read the session's folder"))
					return
				}
				if !kept {
					out = runChangedFileDTO{}
				}
				// The snapshot route reports the returned text's size, including for
				// a truncated or absent side; keep that response contract.
				out.Path, out.Size = file, int64(len(out.Text))
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
		text, _, binary, truncated, err := worktreeBlobAt(r.Context(), repo, tree, file, changesMaxFileSize)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		// An absent side is empty: additions and deletions can still be compared.
		writeJSON(w, http.StatusOK, runChangedFileDTO{Path: file, Size: int64(len(text)), Text: text, Binary: binary, Truncated: truncated})
		return
	}
	writeJSON(w, http.StatusNotFound, errorBody("no such turn in this session"))
}

// turnsChanged reports whether file is a change the session's turns list, as the checkpoint
// list lists them: a closed turn's files, or what the session changed from its first
// checkpoint to now (the open turn's files and the whole session's). Now is read only when
// no delayed snapshot holds the repository, as the list reads it. The caller holds the run's
// checkpoint lock.
func (m *Module) turnsChanged(ctx context.Context, tenant model.TenantID, ref, repo string, ws *resolvedWorkspace, turns []checkpointTurn, file string) bool {
	lists := func(files []worktreeDiffFile) bool {
		return slices.ContainsFunc(ws.inScopeFiles(files), func(f worktreeDiffFile) bool { return f.Path == file })
	}
	for _, t := range turns {
		files := t.Files
		if files == nil && t.Start != "" && t.End != "" {
			// A closed turn kept with no files (none changed, or kept before they were):
			// what it changed is its two snapshots' difference, as the list counts it.
			files, _, _ = m.rt.checkpointDiffs.diff(ctx, repo, t.Start, t.End)
		}
		if lists(files) {
			return true
		}
	}
	first := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Start != "" })
	if late, _ := m.delayedCheckpoints(tenant, ref); late || first < 0 {
		return false
	}
	now, err := checkpointSnapshot(ctx, repo, ws, true)
	if err != nil {
		return false
	}
	files, _, err := m.rt.checkpointDiffs.diff(ctx, repo, turns[first].Start, now)
	return err == nil && lists(files)
}

// RunCheckpointRef names one turn of a session: a fork starts with the files that turn found.
type RunCheckpointRef struct {
	Run  string `json:"run"`
	Turn int    `json:"turn"`
}

// forkSource is where a fork's files come from: the source session's checkpoint directory and
// the tree its folder held when the named turn began.
type forkSource struct {
	tenant   model.TenantID
	run, dir string
	tree     string
}

// forkCheckpoint resolves from_checkpoint before anything is made. The source must be a
// session the caller launched (CreateRunParams.launched, the launcher term of the session
// owner rule) in the same folder, and the turn one it checkpointed; anything else answers
// as a missing session does, so a fork tells nothing about another person's work.
func (m *Module) forkCheckpoint(ctx context.Context, tenant model.TenantID, p CreateRunParams) (forkSource, error) {
	from := *p.FromCheckpoint
	rec, err := m.loadRun(ctx, tenant, from.Run)
	if err != nil {
		return forkSource{}, notFoundErr()
	}
	if !p.launched(rec) {
		return forkSource{}, notFoundErr()
	}
	if rec.String(colWorkspaceRef) != p.WorkspaceRef {
		return forkSource{}, worktreeRefusal("from_checkpoint names a session of another folder: fork it in its own folder")
	}
	dir, err := m.checkpointRunDir(tenant, from.Run)
	if err != nil {
		return forkSource{}, &codedRunErr{&runErr{http.StatusNotFound, "this session has no such turn"}, "checkpoint_not_found"}
	}
	turns, err := m.readCheckpointIndex(ctx, tenant, from.Run, dir)
	if err != nil {
		return forkSource{}, err
	}
	i := slices.IndexFunc(turns, func(t checkpointTurn) bool { return t.Seq == from.Turn })
	switch {
	case i >= 0 && turns[i].Checkpoint == checkpointDelayed:
		return forkSource{}, errCheckpointDelayed
	case i >= 0 && turns[i].Checkpoint == checkpointFailed:
		return forkSource{}, errCheckpointFailed
	case i < 0 || !validGitObjectID(turns[i].Start):
		return forkSource{}, &codedRunErr{&runErr{http.StatusNotFound, "this session has no such turn"}, "checkpoint_not_found"}
	}
	// The turn is listed but its files must still be in the engine's repository.
	repo := filepath.Join(dir, checkpointRepoDir)
	if _, err := gitOK(checkpointGit(ctx, repo), dir, "--git-dir="+repo, "cat-file", "-e", turns[i].Start+"^{tree}"); err != nil {
		return forkSource{}, &codedRunErr{&runErr{http.StatusInternalServerError, "the files of that message are no longer kept"}, "checkpoint_files_gone"}
	}
	return forkSource{tenant: tenant, run: from.Run, dir: dir, tree: turns[i].Start}, nil
}

// placeForkCheckpoint makes folder, the fork's new worktree, hold what the source's folder held
// when the turn began: the rewind of run_checkpoints.go aimed at another folder. The source's
// checkpoint lock is held, since both use its repository.
func (m *Module) placeForkCheckpoint(ctx context.Context, tenant model.TenantID, src forkSource, folder string) error {
	release, err := m.rt.lockRunContext(ctx, checkpointLockKey(tenant, src.run))
	if err != nil {
		return err
	}
	defer release()
	repo := filepath.Join(src.dir, checkpointRepoDir)
	held, err := holdRunDir(&resolvedWorkspace{}, folder)
	if err != nil {
		return err
	}
	defer held.close()
	now, err := checkpointSnapshot(ctx, repo, held, false)
	if err == nil {
		var files []worktreeDiffFile
		var truncated bool
		files, truncated, err = checkpointDiff(ctx, repo, now, src.tree)
		switch {
		case err != nil:
		case truncated:
			return &runErr{http.StatusUnprocessableEntity, "too many files differ to start a fork from this message"}
		default:
			err = restoreCheckpoint(ctx, src.dir, repo, held, src.tree, files)
		}
	}
	if err != nil {
		return refusalWithCause(&runErr{http.StatusInternalServerError, "the fork could not take the files of that message: " + gitMessage(err.Error())}, err)
	}
	return nil
}
