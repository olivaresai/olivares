// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/connectors/redact"
)

// The state of a session's folder is recorded when an approval opens and compared before it is spent:
// what a person approved runs in the folder they saw. The state (approval_workspace_drift_state.go) is
// made of what the filesystem says of every entry (mode, size, inode and the times a process cannot set
// back), of what Git would run or read (configuration, hooks, HEAD and the staged tree), and never of
// file contents. A folder is never refused for what it holds: what is not covered is said in the receipt.

const (
	workspaceDriftSnapshotVersion = 3

	// The limits of the walk over the folder. A larger one keeps its Git state and says so.
	workspaceDriftMaxEntries = 200_000
	workspaceDriftWalkBudget = 8 * time.Second

	// workspaceDriftMaxTopEntries bounds the top-level entries a snapshot names; the rest share one digest.
	workspaceDriftMaxTopEntries = 256

	workspaceDriftMaxPathLen     = 1024
	workspaceDriftMaxNoticeBytes = 2048
	maxChangedPaths              = 20
	workspaceDriftSaltBytes      = 32

	DriftOutcomeVerifiedUnchanged = "verified_unchanged"
	DriftOutcomeBlockedDrifted    = "blocked_drifted"

	// DriftCoverageTree: every entry of the folder outside the directories Git ignores and the
	// dependency and cache directories (driftGeneratedDirs), and the Git state.
	DriftCoverageTree = "tree"
	// DriftCoverageGitOnly: the folder is too large to walk; its Git state is covered.
	DriftCoverageGitOnly = "git_only"
	// DriftCoverageNone: nothing was compared.
	DriftCoverageNone = "none"

	DriftErrorClassTimeout         = "timeout"
	DriftErrorClassCanceled        = "canceled"
	DriftErrorClassLimitExceeded   = "limit_exceeded"
	DriftErrorClassSnapshotInvalid = "snapshot_invalid"
	DriftErrorClassDrifted         = "drifted"
)

var (
	// ErrWorkspaceDrifted: the folder changed between the approval and its use, or that it did not
	// change could not be shown.
	ErrWorkspaceDrifted = errors.New("sessions: workspace tree drifted since approval opened")

	// ErrWorkspaceSnapshotInvalid: the folder or its recorded state is missing, unreadable or malformed.
	ErrWorkspaceSnapshotInvalid = errors.New("sessions: workspace tree snapshot is invalid")

	// ErrWorkspaceSnapshotLimitExceeded: the folder, or its hooks, are larger than the walk covers.
	ErrWorkspaceSnapshotLimitExceeded = errors.New("sessions: workspace tree snapshot limit exceeded")

	// ErrWorkspaceSnapshotTimeout: the state was not read within its deadline.
	ErrWorkspaceSnapshotTimeout = errors.New("sessions: workspace tree snapshot timed out")
)

// WorkspaceTreeSnapshot is the recorded state of a folder. Digests are keyed by HashSalt, new in every
// snapshot, so they say nothing about names or contents; only top-level names are kept, redacted.
type WorkspaceTreeSnapshot struct {
	Version          int    `json:"version"`
	Coverage         string `json:"coverage"`
	HashSalt         string `json:"hash_salt"`
	WorkspaceDir     string `json:"workspace_dir"`
	WorkspaceDirHMAC string `json:"workspace_dir_hmac"`
	IsGitRepo        bool   `json:"is_git_repo"`
	HeadCommit       string `json:"head_commit,omitempty"`
	// GitRunsDigest covers what decides which programs Git runs here: its configuration and hooks.
	GitRunsDigest string `json:"git_runs_digest,omitempty"`
	// GitStateDigest covers HEAD and the staged tree.
	GitStateDigest string            `json:"git_state_digest,omitempty"`
	Entries        map[string]string `json:"entries,omitempty"`
	EntryCount     int               `json:"entry_count,omitempty"`
	Digest         string            `json:"digest"`
}

// WorkspaceTreeDrift is the structured report comparing a baseline approval
// snapshot against a current workspace snapshot. It holds only digests, commit
// IDs, counts, error classification, and bounded redacted relative paths.
type WorkspaceTreeDrift struct {
	Drifted         bool     `json:"drifted"`
	ApprovalID      string   `json:"approval_id,omitempty"`
	SnapshotVersion int      `json:"snapshot_version,omitempty"`
	Coverage        string   `json:"coverage,omitempty"`
	ErrorClass      string   `json:"error_class,omitempty"`
	BaselineDigest  string   `json:"baseline_digest,omitempty"`
	CurrentDigest   string   `json:"current_digest,omitempty"`
	HeadChanged     bool     `json:"head_changed"`
	OldHead         string   `json:"old_head,omitempty"`
	NewHead         string   `json:"new_head,omitempty"`
	GitStateChanged bool     `json:"git_state_changed,omitempty"`
	Added           []string `json:"added,omitempty"`
	Modified        []string `json:"modified,omitempty"`
	Removed         []string `json:"removed,omitempty"`
	ChangedCount    int      `json:"changed_count"`
	Truncated       bool     `json:"truncated,omitempty"`
	Reason          string   `json:"reason,omitempty"`
}

// WorkspaceDriftError wraps ErrWorkspaceDrifted with structured drift metadata
// safe for ApprovalReview warnings and audit ledger Meta.
type WorkspaceDriftError struct {
	Drift  WorkspaceTreeDrift
	Reason string
	cause  error
}

// Error returns a concise, redacted error message without leaking secrets or
// file contents.
func (e *WorkspaceDriftError) Error() string {
	if e == nil {
		return ErrWorkspaceDrifted.Error()
	}
	notice := FormatDriftNotice(e.Drift)
	if notice != "" {
		return ErrWorkspaceDrifted.Error() + ": " + notice
	}
	if reason := strings.TrimSpace(redact.Clean(e.Reason)); reason != "" {
		return ErrWorkspaceDrifted.Error() + ": " + reason
	}
	return ErrWorkspaceDrifted.Error()
}

// Unwrap allows callers to match ErrWorkspaceDrifted (and the underlying cause
// such as ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded,
// ErrWorkspaceSnapshotTimeout, or context.DeadlineExceeded) via errors.Is.
func (e *WorkspaceDriftError) Unwrap() []error {
	if e == nil {
		return nil
	}
	if e.cause != nil {
		return []error{ErrWorkspaceDrifted, e.cause}
	}
	return []error{ErrWorkspaceDrifted}
}

// AuditMeta returns minimal-data ledger metadata describing this drift error.
func (e *WorkspaceDriftError) AuditMeta() map[string]any {
	if e == nil {
		return WorkspaceTreeDrift{
			Drifted:         true,
			SnapshotVersion: workspaceDriftSnapshotVersion,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassDrifted,
		}.AuditMeta()
	}
	meta := e.Drift.AuditMeta()
	if e.Reason != "" {
		if _, exists := meta["reason"]; !exists {
			meta["reason"] = redact.Clean(e.Reason)
		}
	}
	if _, exists := meta["error_class"]; !exists && e.cause != nil {
		if cls := ClassifyWorkspaceDriftError(e.cause); cls != "" {
			meta["error_class"] = cls
		}
	}
	return meta
}

// Notice returns a human-readable banner summary safe for ApprovalReview.SecurityWarning.
func (e *WorkspaceDriftError) Notice() string {
	if e == nil {
		return ""
	}
	return FormatDriftNotice(e.Drift)
}

// ClassifyWorkspaceDriftError maps any snapshot or verification error to a
// canonical, stable audit error_class string.
func ClassifyWorkspaceDriftError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrWorkspaceSnapshotTimeout) || errors.Is(err, context.DeadlineExceeded):
		return DriftErrorClassTimeout
	case errors.Is(err, context.Canceled):
		return DriftErrorClassCanceled
	case errors.Is(err, ErrWorkspaceSnapshotLimitExceeded):
		return DriftErrorClassLimitExceeded
	case errors.Is(err, ErrWorkspaceSnapshotInvalid):
		return DriftErrorClassSnapshotInvalid
	case errors.Is(err, ErrWorkspaceDrifted):
		return DriftErrorClassDrifted
	default:
		return DriftErrorClassSnapshotInvalid
	}
}

// Outcome returns the canonical audit disposition for this drift report:
// DriftOutcomeVerifiedUnchanged when Drifted is false, or
// DriftOutcomeBlockedDrifted when Drifted is true.
func (d WorkspaceTreeDrift) Outcome() string {
	if d.Drifted {
		return DriftOutcomeBlockedDrifted
	}
	return DriftOutcomeVerifiedUnchanged
}

// AuditMeta returns minimal-data audit ledger metadata containing the drift
// disposition, approval_id (when set), snapshot_version, coverage, error_class
// (when set), baseline and current digests (and Git HEAD commit IDs when
// present), HEAD movement state, total changed count, and bounded redacted
// relative paths. File contents, HMAC salts, and raw host paths are never included.
func (d WorkspaceTreeDrift) AuditMeta() map[string]any {
	version := d.SnapshotVersion
	if version == 0 {
		version = workspaceDriftSnapshotVersion
	}
	coverage := d.Coverage
	if coverage == "" {
		coverage = DriftCoverageNone
	}
	meta := map[string]any{
		"drifted":          d.Drifted,
		"drift_outcome":    d.Outcome(),
		"snapshot_version": version,
		"coverage":         coverage,
		"baseline_digest":  d.BaselineDigest,
		"current_digest":   d.CurrentDigest,
		"head_changed":     d.HeadChanged,
		"changed_count":    d.ChangedCount,
	}
	if id := strings.TrimSpace(redact.Clean(d.ApprovalID)); id != "" {
		meta["approval_id"] = id
	}
	if d.ErrorClass != "" {
		meta["error_class"] = d.ErrorClass
	}
	if d.OldHead != "" {
		meta["baseline_head"] = d.OldHead
		if d.HeadChanged {
			meta["old_head"] = d.OldHead
		}
	}
	if d.NewHead != "" {
		meta["current_head"] = d.NewHead
		if d.HeadChanged {
			meta["new_head"] = d.NewHead
		}
	}
	if d.GitStateChanged {
		meta["git_state_changed"] = true
	}
	if d.Truncated {
		meta["truncated"] = true
	}
	if reason := strings.TrimSpace(redact.Clean(d.Reason)); reason != "" {
		meta["reason"] = reason
	}
	added := sanitizeDriftPathSlice(d.Added)
	modified := sanitizeDriftPathSlice(d.Modified)
	removed := sanitizeDriftPathSlice(d.Removed)
	added, modified, removed, boundedTrunc := boundChangedPaths(added, modified, removed, maxChangedPaths)
	if boundedTrunc {
		meta["truncated"] = true
	}
	changedPaths := make([]string, 0, len(added)+len(modified)+len(removed))
	changedPaths = append(changedPaths, added...)
	changedPaths = append(changedPaths, modified...)
	changedPaths = append(changedPaths, removed...)
	slices.Sort(changedPaths)
	changedPaths = slices.Compact(changedPaths)
	if len(changedPaths) > 0 {
		meta["changed_paths"] = changedPaths
	}
	if len(added) > 0 {
		meta["added_paths"] = added
	}
	if len(modified) > 0 {
		meta["modified_paths"] = modified
	}
	if len(removed) > 0 {
		meta["removed_paths"] = removed
	}
	return meta
}

// SnapshotWorkspaceTree records the state of workspaceDir under a new salt.
func SnapshotWorkspaceTree(ctx context.Context, workspaceDir string) (*WorkspaceTreeSnapshot, error) {
	salt, err := generateDriftHashSalt()
	if err != nil {
		return nil, fmt.Errorf("%w: generate snapshot salt", ErrWorkspaceSnapshotInvalid)
	}
	snap, err := driftFolderState(ctx, workspaceDir, salt, true)
	if err == nil && snap.Coverage == DriftCoverageTree {
		return snap, nil
	}
	if errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) && ctx.Err() == nil {
		return driftFolderState(ctx, workspaceDir, salt, false)
	}
	return snap, err
}

// SnapshotWorkspaceTreeForBaseline records the state of workspaceDir as baseline did, to compare them.
func SnapshotWorkspaceTreeForBaseline(ctx context.Context, workspaceDir string, baseline *WorkspaceTreeSnapshot) (*WorkspaceTreeSnapshot, error) {
	if !isValidDriftSnapshot(baseline) {
		return nil, fmt.Errorf("%w: invalid baseline snapshot", ErrWorkspaceSnapshotInvalid)
	}
	salt, err := hex.DecodeString(baseline.HashSalt)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid baseline snapshot", ErrWorkspaceSnapshotInvalid)
	}
	return driftFolderState(ctx, workspaceDir, salt, baseline.Coverage == DriftCoverageTree)
}

// VerifyWorkspaceGitRuns says whether what decides the programs Git runs in workspaceDir is still what
// baselineJSON recorded. It is the check of a decision a person gave for the rest of the session: the
// agent keeps editing the folder under it, but not its hooks.
func VerifyWorkspaceGitRuns(ctx context.Context, workspaceDir string, baselineJSON []byte) error {
	var baseline WorkspaceTreeSnapshot
	if err := json.Unmarshal(baselineJSON, &baseline); err != nil || !isValidDriftSnapshot(&baseline) {
		return fmt.Errorf("%w: stored state is malformed or of another version", ErrWorkspaceSnapshotInvalid)
	}
	dir, err := canonicalizeWorkspaceDir(workspaceDir)
	if err != nil {
		return err
	}
	if !baselineMatchesWorkspaceDir(&baseline, dir) {
		return fmt.Errorf("%w: workspace directory does not match approval baseline", ErrWorkspaceSnapshotInvalid)
	}
	salt, err := hex.DecodeString(baseline.HashSalt)
	if err != nil {
		return ErrWorkspaceSnapshotInvalid
	}
	repo, isRepo := findDriftGitDir(dir)
	if isRepo != baseline.IsGitRepo {
		return ErrWorkspaceDrifted
	}
	if !isRepo {
		return nil
	}
	digest, err := gitRunsDigest(ctx, dir, repo, salt)
	if err != nil {
		return wrapDriftContextError(err)
	}
	if digest != baseline.GitRunsDigest {
		return ErrWorkspaceDrifted
	}
	return nil
}

// DiffWorkspaceTree compares two recorded states. A missing, malformed or unrelated one counts as a change.
func DiffWorkspaceTree(baseline, current *WorkspaceTreeSnapshot) WorkspaceTreeDrift {
	drift := WorkspaceTreeDrift{
		SnapshotVersion: safeSnapshotVersion(baseline),
		Coverage:        DriftCoverageNone,
		BaselineDigest:  safeSnapshotDigest(baseline),
		CurrentDigest:   safeSnapshotDigest(current),
		OldHead:         safeSnapshotHead(baseline),
		NewHead:         safeSnapshotHead(current),
	}
	invalid := func(reason string) WorkspaceTreeDrift {
		drift.Drifted, drift.ErrorClass, drift.Reason = true, DriftErrorClassSnapshotInvalid, reason
		return drift
	}
	switch {
	case !isValidDriftSnapshot(baseline):
		return invalid("baseline workspace snapshot is missing or invalid")
	case !isValidDriftSnapshot(current):
		return invalid("current workspace snapshot is missing or invalid")
	case baseline.HashSalt != current.HashSalt:
		return invalid("workspace snapshot HMAC salt mismatch")
	case baseline.WorkspaceDir != current.WorkspaceDir || baseline.WorkspaceDirHMAC != current.WorkspaceDirHMAC:
		return invalid("workspace directory does not match approval baseline")
	case baseline.Coverage != current.Coverage:
		return invalid("the folder is no longer covered as when the approval opened")
	}
	drift.Coverage = baseline.Coverage
	if baseline.IsGitRepo != current.IsGitRepo {
		drift.Drifted, drift.GitStateChanged, drift.HeadChanged, drift.ErrorClass = true, true, true, DriftErrorClassDrifted
		drift.Reason = "workspace changed from non-Git directory to Git repository"
		if baseline.IsGitRepo {
			drift.Reason = "workspace is no longer a valid Git repository"
		}
		return drift
	}
	drift.HeadChanged = baseline.HeadCommit != current.HeadCommit
	runs := baseline.GitRunsDigest != current.GitRunsDigest
	drift.GitStateChanged = runs || baseline.GitStateDigest != current.GitStateDigest

	added, modified, removed := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for name, digest := range current.Entries {
		if was, ok := baseline.Entries[name]; !ok {
			added[name] = struct{}{}
		} else if was != digest {
			modified[name] = struct{}{}
		}
	}
	for name := range baseline.Entries {
		if _, ok := current.Entries[name]; !ok {
			removed[name] = struct{}{}
		}
	}
	a, m, r := sortedSanitizedKeys(added), sortedSanitizedKeys(modified), sortedSanitizedKeys(removed)
	drift.ChangedCount = len(a) + len(m) + len(r)
	drift.Added, drift.Modified, drift.Removed, drift.Truncated = boundChangedPaths(a, m, r, maxChangedPaths)
	if drift.ChangedCount == 0 && baseline.Digest == current.Digest {
		return drift
	}
	drift.Drifted, drift.ErrorClass = true, DriftErrorClassDrifted
	switch {
	case runs:
		drift.Reason = "Git repository configuration or hooks changed since approval opened"
	case drift.HeadChanged && drift.ChangedCount > 0:
		drift.Reason = "Git HEAD and workspace files changed since approval opened"
	case drift.HeadChanged:
		drift.Reason = "Git HEAD moved since approval opened"
	case drift.GitStateChanged:
		drift.Reason = "the Git index or branch changed since approval opened"
	case drift.ChangedCount > 0:
		drift.Reason = "workspace files changed since approval opened"
	default:
		drift.Reason = "workspace state digest changed since approval opened"
	}
	return drift
}

func isValidDriftSnapshot(s *WorkspaceTreeSnapshot) bool {
	if s == nil || s.Version != workspaceDriftSnapshotVersion || !validDriftHexID(s.HashSalt, workspaceDriftSaltBytes*2) || !validDriftHexID(s.Digest, 64) {
		return false
	}
	switch s.Coverage {
	case DriftCoverageTree:
	case DriftCoverageGitOnly:
		if !s.IsGitRepo {
			return false
		}
	case DriftCoverageNone:
		if s.IsGitRepo {
			return false
		}
	default:
		return false
	}
	if s.WorkspaceDir == "" || !filepath.IsAbs(s.WorkspaceDir) || strings.ContainsRune(s.WorkspaceDir, 0) || !baselineMatchesWorkspaceDir(s, s.WorkspaceDir) {
		return false
	}
	if !s.IsGitRepo {
		return s.HeadCommit == "" && s.GitRunsDigest == "" && s.GitStateDigest == ""
	}
	return validDriftHexID(s.GitRunsDigest, 64) && validDriftHexID(s.GitStateDigest, 64) && (s.HeadCommit == "" || validDriftHexID(s.HeadCommit, 40, 64))
}

func canonicalizeWorkspaceDir(workspaceDir string) (string, error) {
	if workspaceDir == "" || strings.ContainsRune(workspaceDir, 0) || !utf8.ValidString(workspaceDir) {
		return "", fmt.Errorf("%w: workspace directory is empty or invalid", ErrWorkspaceSnapshotInvalid)
	}
	absDir, err := filepath.Abs(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("%w: resolve workspace directory: %v", ErrWorkspaceSnapshotInvalid, err)
	}
	resolved, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", fmt.Errorf("%w: workspace directory is unreadable", ErrWorkspaceSnapshotInvalid)
	}
	clean := filepath.Clean(resolved)
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf("%w: workspace directory is unreadable", ErrWorkspaceSnapshotInvalid)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: workspace path is not a directory", ErrWorkspaceSnapshotInvalid)
	}
	return clean, nil
}

func workspaceDirBindingHMAC(salt []byte, canonicalAbsDir string) string {
	return driftHMACHex(salt, []byte("workspace_dir:"+canonicalAbsDir))
}

func baselineMatchesWorkspaceDir(baseline *WorkspaceTreeSnapshot, canonicalAbsDir string) bool {
	if baseline == nil || canonicalAbsDir == "" {
		return false
	}
	if baseline.WorkspaceDir != canonicalAbsDir {
		return false
	}
	salt, err := hex.DecodeString(baseline.HashSalt)
	if err != nil || len(salt) != workspaceDriftSaltBytes {
		return false
	}
	expected := workspaceDirBindingHMAC(salt, canonicalAbsDir)
	return hmac.Equal([]byte(baseline.WorkspaceDirHMAC), []byte(expected))
}

func wrapDriftContextError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrWorkspaceSnapshotTimeout) || errors.Is(err, ErrWorkspaceSnapshotInvalid) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w: %w", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotTimeout, err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrWorkspaceSnapshotInvalid, err)
	}
	return err
}

// FormatDriftNotice renders a concise, redacted, UTF-8-safe human-readable
// banner suitable for ApprovalReview.SecurityWarning. It returns an empty
// string when drift.Drifted is false.
func FormatDriftNotice(drift WorkspaceTreeDrift) string {
	if !drift.Drifted {
		return ""
	}
	var parts []string
	if drift.GitStateChanged {
		if reason := strings.TrimSpace(redact.Clean(drift.Reason)); reason != "" {
			parts = append(parts, reason)
		} else {
			parts = append(parts, "workspace Git repository state changed")
		}
	} else if drift.HeadChanged {
		parts = append(parts, fmt.Sprintf("Git HEAD moved from %s to %s", shortDriftHead(drift.OldHead), shortDriftHead(drift.NewHead)))
	}

	added := sanitizeDriftPathSlice(drift.Added)
	modified := sanitizeDriftPathSlice(drift.Modified)
	removed := sanitizeDriftPathSlice(drift.Removed)
	added, modified, removed, boundedTrunc := boundChangedPaths(added, modified, removed, maxChangedPaths)
	shown := len(added) + len(modified) + len(removed)
	total := drift.ChangedCount
	if total < shown {
		total = shown
	}

	if total > 0 {
		noun := "files"
		if total == 1 {
			noun = "file"
		}
		var details []string
		if len(added) > 0 {
			details = append(details, "added: "+strings.Join(added, ", "))
		}
		if len(modified) > 0 {
			details = append(details, "modified: "+strings.Join(modified, ", "))
		}
		if len(removed) > 0 {
			details = append(details, "removed: "+strings.Join(removed, ", "))
		}
		if remaining := total - shown; remaining > 0 {
			details = append(details, fmt.Sprintf("+%d more", remaining))
		} else if drift.Truncated || boundedTrunc {
			details = append(details, "truncated")
		}
		if len(details) > 0 {
			parts = append(parts, fmt.Sprintf("%d %s changed (%s)", total, noun, strings.Join(details, "; ")))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s changed", total, noun))
		}
	}

	if len(parts) == 0 {
		if reason := strings.TrimSpace(redact.Clean(drift.Reason)); reason != "" {
			parts = append(parts, reason)
		} else {
			parts = append(parts, "workspace state changed")
		}
	}

	notice := "Workspace changed since approval opened: " + strings.Join(parts, "; ") + "."
	notice = strings.ReplaceAll(notice, "\r", " ")
	notice = strings.ReplaceAll(notice, "\n", " ")
	notice = strings.ToValidUTF8(notice, "")
	notice = strings.TrimSpace(redact.Clean(notice))
	return truncateDriftUTF8(notice, workspaceDriftMaxNoticeBytes)
}

func openDriftDir(root *os.Root, dirRel string) (*os.File, error) {
	target := "."
	if dirRel != "." {
		target = filepath.FromSlash(dirRel)
	}
	f, err := root.OpenFile(target, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.IsDir() {
		_ = f.Close()
		return nil, errors.New("not a directory")
	}
	return f, nil
}

func driftHMACHex(salt, data []byte) string {
	mac := hmac.New(sha256.New, salt)
	_, _ = mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func safeSnapshotVersion(s *WorkspaceTreeSnapshot) int {
	if s == nil || s.Version <= 0 {
		return workspaceDriftSnapshotVersion
	}
	return s.Version
}

func safeSnapshotDigest(s *WorkspaceTreeSnapshot) string {
	if s == nil {
		return ""
	}
	if validDriftHexID(s.Digest, 64) {
		return s.Digest
	}
	return ""
}

func safeSnapshotHead(s *WorkspaceTreeSnapshot) string {
	if s == nil || !s.IsGitRepo {
		return ""
	}
	if validDriftHexID(s.HeadCommit, 40, 64) {
		return s.HeadCommit
	}
	return ""
}

func validDriftHexID(id string, allowedLengths ...int) bool {
	matched := false
	for _, n := range allowedLengths {
		if len(id) == n {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func sortedSanitizedKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		cleaned := strings.TrimSpace(redact.Clean(k))
		if cleaned != "" {
			out = append(out, cleaned)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func sanitizeDriftPathSlice(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		cleaned := strings.TrimSpace(redact.Clean(p))
		if cleaned == "" {
			continue
		}
		out = append(out, truncateDriftUTF8(cleaned, workspaceDriftMaxPathLen))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func boundChangedPaths(added, modified, removed []string, limit int) (bAdded, bModified, bRemoved []string, truncated bool) {
	if limit <= 0 {
		if len(added)+len(modified)+len(removed) > 0 {
			return nil, nil, nil, true
		}
		return nil, nil, nil, false
	}
	if len(added)+len(modified)+len(removed) <= limit {
		return added, modified, removed, false
	}
	ai, mi, ri := 0, 0, 0
	taken := 0
	for taken < limit {
		progressed := false
		if ai < len(added) && taken < limit {
			ai++
			taken++
			progressed = true
		}
		if mi < len(modified) && taken < limit {
			mi++
			taken++
			progressed = true
		}
		if ri < len(removed) && taken < limit {
			ri++
			taken++
			progressed = true
		}
		if !progressed {
			break
		}
	}
	if ai > 0 {
		bAdded = slices.Clone(added[:ai])
	}
	if mi > 0 {
		bModified = slices.Clone(modified[:mi])
	}
	if ri > 0 {
		bRemoved = slices.Clone(removed[:ri])
	}
	return bAdded, bModified, bRemoved, true
}

func shortDriftHead(oid string) string {
	if oid == "" {
		return "(unborn)"
	}
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

func truncateDriftUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return s[:maxBytes]
	}
	cut := maxBytes - 3
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// CaptureWorkspaceDriftBaseline captures and serializes a baseline snapshot for
// an opening approval. On any failure it returns a fail-closed WorkspaceTreeDrift
// receipt carrying error_class and coverage metadata alongside the error.
func CaptureWorkspaceDriftBaseline(ctx context.Context, workspaceDir string) ([]byte, WorkspaceTreeDrift, error) {
	snap, err := SnapshotWorkspaceTree(ctx, workspaceDir)
	if err != nil {
		receipt := WorkspaceTreeDrift{
			Drifted:         true,
			SnapshotVersion: workspaceDriftSnapshotVersion,
			Coverage:        DriftCoverageNone,
			ErrorClass:      ClassifyWorkspaceDriftError(err),
			Reason:          "baseline workspace snapshot failed",
		}
		return nil, receipt, err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		wrapErr := fmt.Errorf("%w: marshal baseline snapshot", ErrWorkspaceSnapshotInvalid)
		receipt := WorkspaceTreeDrift{
			Drifted:         true,
			SnapshotVersion: workspaceDriftSnapshotVersion,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			Reason:          "baseline workspace snapshot could not be serialized",
		}
		return nil, receipt, wrapErr
	}
	receipt := WorkspaceTreeDrift{
		Drifted:         false,
		SnapshotVersion: snap.Version,
		Coverage:        snap.Coverage,
		BaselineDigest:  snap.Digest,
		OldHead:         safeSnapshotHead(snap),
	}
	return raw, receipt, nil
}

// VerifyWorkspaceDriftBeforeConsume compares workspaceDir with the state baselineJSON recorded when the
// approval opened. It always answers with a receipt; any error, a deadline included, refuses.
func VerifyWorkspaceDriftBeforeConsume(ctx context.Context, approvalID, workspaceDir string, baselineJSON []byte) (WorkspaceTreeDrift, error) {
	var baseline WorkspaceTreeSnapshot
	refuse := func(reason string, cause error) (WorkspaceTreeDrift, error) {
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed refusal of a state that could not be compared
			ApprovalID:      approvalID,
			SnapshotVersion: safeSnapshotVersion(&baseline),
			Coverage:        DriftCoverageNone,
			ErrorClass:      ClassifyWorkspaceDriftError(cause),
			BaselineDigest:  safeSnapshotDigest(&baseline),
			OldHead:         safeSnapshotHead(&baseline),
			Reason:          reason,
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: reason, cause: cause}
	}
	if len(baselineJSON) == 0 {
		return refuse("baseline workspace snapshot is missing or invalid", ErrWorkspaceSnapshotInvalid)
	}
	if err := json.Unmarshal(baselineJSON, &baseline); err != nil {
		return refuse("baseline workspace snapshot is malformed", ErrWorkspaceSnapshotInvalid)
	}
	if baseline.Version > 0 && baseline.Version < workspaceDriftSnapshotVersion {
		return refuse("the approval was opened by an older version; ask for it again", ErrWorkspaceSnapshotInvalid)
	}
	if !isValidDriftSnapshot(&baseline) {
		return refuse("baseline workspace snapshot is missing or invalid", ErrWorkspaceSnapshotInvalid)
	}
	dir, err := canonicalizeWorkspaceDir(workspaceDir)
	if err != nil {
		return refuse("workspace directory is missing or invalid for drift verification", err)
	}
	if !baselineMatchesWorkspaceDir(&baseline, dir) {
		return refuse("workspace directory does not match approval baseline", ErrWorkspaceSnapshotInvalid)
	}
	current, err := SnapshotWorkspaceTreeForBaseline(ctx, dir, &baseline)
	if err != nil {
		return refuse("current workspace snapshot failed before execution", wrapDriftContextError(err))
	}
	receipt := DiffWorkspaceTree(&baseline, current)
	receipt.ApprovalID = approvalID
	if receipt.Drifted {
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason}
	}
	return receipt, nil
}

func generateDriftHashSalt() ([]byte, error) {
	salt := make([]byte, workspaceDriftSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return salt, nil
}
