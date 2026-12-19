// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/olivaresai/olivares/connectors/redact"
)

// Workspace tree-state drift detection guards pending approvals against TOCTOU
// modifications in shared-folder workspaces. When an approval opens, the engine
// captures a deterministic, full-coverage WorkspaceTreeSnapshot of the working
// tree (all files, including ignored files, directories, symlinks, and mode
// bits) plus safe filter-free Git plumbing state and critical .git security
// surfaces. Before executing after approval arrives, the engine re-snapshots
// using the baseline's per-snapshot HMAC salt, verifies 100% unchanged state
// fail-closed, and emits tamper-evident audit receipt metadata on both clean
// passes and fail-closed blocks.

const (
	// workspaceDriftSnapshotVersion identifies the canonical hardened snapshot format.
	workspaceDriftSnapshotVersion = 2

	// workspaceDriftGitTimeout bounds each git plumbing subprocess invoked during snapshotting.
	workspaceDriftGitTimeout = 5 * time.Second

	// workspaceDriftMaxGitOutputBytes bounds stdout read from git plumbing commands.
	workspaceDriftMaxGitOutputBytes = 8 << 20 // 8 MiB

	// workspaceDriftMaxGitStderrBytes bounds stderr captured from git plumbing commands.
	workspaceDriftMaxGitStderrBytes = 4 << 10 // 4 KiB

	// workspaceDriftMaxFileBytes bounds the maximum size of any single regular file.
	// Every regular file is stream-hashed in full; exceeding this limit fails closed.
	workspaceDriftMaxFileBytes int64 = 16 << 20 // 16 MiB

	// workspaceDriftMaxTotalBytes bounds total file bytes hashed across one snapshot.
	// Exceeding this limit fails closed.
	workspaceDriftMaxTotalBytes int64 = 64 << 20 // 64 MiB

	// workspaceDriftMaxEntries bounds the maximum number of tree entries
	// (files, directories, symlinks, deleted index entries) in one snapshot.
	// Exceeding this limit fails closed.
	workspaceDriftMaxEntries = 4096

	// workspaceDriftMaxDirs bounds directories traversed in one snapshot.
	// Exceeding this limit fails closed.
	workspaceDriftMaxDirs = 1024

	// workspaceDriftMaxDepth bounds directory recursion depth in one snapshot.
	// Exceeding this limit fails closed.
	workspaceDriftMaxDepth = 32

	// workspaceDriftMaxPathLen bounds any single normalized relative path.
	workspaceDriftMaxPathLen = 1024

	// workspaceDriftMaxNoticeBytes bounds FormatDriftNotice output so it stays
	// safely within ApprovalReview.SecurityWarning limits.
	workspaceDriftMaxNoticeBytes = 2048

	// maxChangedPaths bounds the number of changed paths surfaced in
	// WorkspaceTreeDrift, AuditMeta, and FormatDriftNotice.
	maxChangedPaths = 20

	// workspaceDriftSaltBytes is the size of the per-snapshot random HMAC key.
	workspaceDriftSaltBytes = 32

	// workspaceDriftModeMask captures permission bits plus setuid, setgid, and sticky bits.
	workspaceDriftModeMask = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

	// DriftOutcomeVerifiedUnchanged records a clean pre-execution verification
	// pass proving the workspace tree digest matched the approved baseline.
	DriftOutcomeVerifiedUnchanged = "verified_unchanged"

	// DriftOutcomeBlockedDrifted records a fail-closed verification block
	// because the workspace tree drifted or could not be proven unchanged.
	DriftOutcomeBlockedDrifted = "blocked_drifted"

	// DriftCoverageFull indicates 100% of workspace entries and bytes were hashed
	// without truncation. Only DriftCoverageFull may ever produce verified_unchanged.
	DriftCoverageFull = "full"

	// DriftCoverageNone indicates snapshot capture failed closed before full coverage.
	DriftCoverageNone = "none"

	// Canonical error classes emitted in fail-closed audit receipts.
	DriftErrorClassSymlinkEscape   = "symlink_escape"
	DriftErrorClassGitFailure      = "git_failure"
	DriftErrorClassTimeout         = "timeout"
	DriftErrorClassCanceled        = "canceled"
	DriftErrorClassLimitExceeded   = "limit_exceeded"
	DriftErrorClassSnapshotInvalid = "snapshot_invalid"
	DriftErrorClassDrifted         = "drifted"
)

var (
	// ErrWorkspaceDrifted is returned when the workspace tree state changed
	// between approval creation and review/execution, or when unchanged state
	// cannot be proven fail-closed.
	ErrWorkspaceDrifted = errors.New("sessions: workspace tree drifted since approval opened")

	// ErrWorkspaceSymlinkEscape is returned when a workspace contains a symbolic
	// link or path component that escapes the workspace root directory.
	ErrWorkspaceSymlinkEscape = errors.New("sessions: workspace path escapes root via symbolic link")

	// ErrWorkspaceSnapshotInvalid is returned when a workspace directory or
	// snapshot is missing, unreadable, corrupted, exceeds limits, times out, or
	// otherwise cannot be verified with full coverage.
	ErrWorkspaceSnapshotInvalid = errors.New("sessions: workspace tree snapshot is invalid")

	// ErrWorkspaceSnapshotLimitExceeded is returned (wrapped with ErrWorkspaceSnapshotInvalid)
	// when a workspace exceeds file size, total byte, entry count, directory count,
	// or directory depth limits. Snapshots always fail closed on any limit overflow.
	ErrWorkspaceSnapshotLimitExceeded = errors.New("sessions: workspace tree snapshot limit exceeded")

	// ErrWorkspaceSnapshotTimeout is returned (wrapped with ErrWorkspaceSnapshotInvalid
	// and context.DeadlineExceeded) when snapshot capture exceeds its deadline.
	ErrWorkspaceSnapshotTimeout = errors.New("sessions: workspace tree snapshot timed out")

	// ErrWorkspaceGitFailed is returned (wrapped with ErrWorkspaceSnapshotInvalid)
	// when safe git plumbing fails or a repository configures disallowed settings
	// such as core.worktree.
	ErrWorkspaceGitFailed = errors.New("sessions: workspace git inspection failed")
)

type workspaceDriftLimits struct {
	maxFileBytes  int64
	maxTotalBytes int64
	maxEntries    int
	maxDirs       int
	maxDepth      int
}

func defaultWorkspaceDriftLimits() workspaceDriftLimits {
	return workspaceDriftLimits{
		maxFileBytes:  workspaceDriftMaxFileBytes,
		maxTotalBytes: workspaceDriftMaxTotalBytes,
		maxEntries:    workspaceDriftMaxEntries,
		maxDirs:       workspaceDriftMaxDirs,
		maxDepth:      workspaceDriftMaxDepth,
	}
}

// WorkspaceTreeFileState records the bounded, minimal-data state of one
// workspace-relative entry. File contents are never stored.
type WorkspaceTreeFileState struct {
	Path          string `json:"path"`
	Status        string `json:"status,omitempty"`
	OrigPath      string `json:"orig_path,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	HeadOID       string `json:"head_oid,omitempty"`
	IndexOID      string `json:"index_oid,omitempty"`
	Size          int64  `json:"size,omitempty"`
	Mode          uint32 `json:"mode,omitempty"`
	Deleted       bool   `json:"deleted,omitempty"`
	Kind          string `json:"kind,omitempty"`
}

// WorkspaceTreeSnapshot is a deterministic, full-coverage, minimal-data digest
// of a workspace's tree state (all files including ignored files, directories,
// symlinks, mode bits including setuid/setgid/sticky) plus Git HEAD, index, and
// critical .git security surfaces for Git repositories.
type WorkspaceTreeSnapshot struct {
	Version           int                      `json:"version"`
	Coverage          string                   `json:"coverage"`
	HashSalt          string                   `json:"hash_salt"`
	WorkspaceDir      string                   `json:"workspace_dir"`
	WorkspaceDirHMAC  string                   `json:"workspace_dir_hmac"`
	IsGitRepo         bool                     `json:"is_git_repo"`
	HeadCommit        string                   `json:"head_commit,omitempty"`
	HeadBranch        string                   `json:"head_branch,omitempty"`
	HeadUnborn        bool                     `json:"head_unborn,omitempty"`
	GitSecurityDigest string                   `json:"git_security_digest,omitempty"`
	Files             []WorkspaceTreeFileState `json:"files,omitempty"`
	TotalFilesCount   int                      `json:"total_files_count,omitempty"`
	Digest            string                   `json:"digest"`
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
// such as ErrWorkspaceSnapshotInvalid, ErrWorkspaceSymlinkEscape,
// ErrWorkspaceSnapshotLimitExceeded, ErrWorkspaceSnapshotTimeout,
// ErrWorkspaceGitFailed, or context.DeadlineExceeded) via errors.Is.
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
	case errors.Is(err, ErrWorkspaceSymlinkEscape):
		return DriftErrorClassSymlinkEscape
	case errors.Is(err, ErrWorkspaceSnapshotTimeout) || errors.Is(err, context.DeadlineExceeded):
		return DriftErrorClassTimeout
	case errors.Is(err, context.Canceled):
		return DriftErrorClassCanceled
	case errors.Is(err, ErrWorkspaceSnapshotLimitExceeded):
		return DriftErrorClassLimitExceeded
	case errors.Is(err, ErrWorkspaceGitFailed):
		return DriftErrorClassGitFailure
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
		if d.Drifted {
			coverage = DriftCoverageNone
		} else {
			coverage = DriftCoverageFull
		}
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

// SnapshotWorkspaceTree captures a full-coverage WorkspaceTreeSnapshot for
// workspaceDir using a fresh per-snapshot cryptographic random HMAC key/salt.
// Any limit overflow, timeout, symlink escape, or git inspection error fails
// closed. To capture a comparison snapshot against an existing baseline, use
// SnapshotWorkspaceTreeForBaseline.
func SnapshotWorkspaceTree(ctx context.Context, workspaceDir string) (*WorkspaceTreeSnapshot, error) {
	salt, err := generateDriftHashSalt()
	if err != nil {
		return nil, fmt.Errorf("%w: generate snapshot HMAC salt: %v", ErrWorkspaceSnapshotInvalid, err)
	}
	return snapshotWorkspaceTreeWithOptions(ctx, workspaceDir, salt, defaultWorkspaceDriftLimits())
}

// SnapshotWorkspaceTreeForBaseline captures a full-coverage comparison snapshot
// for workspaceDir keyed with baseline's per-snapshot HMAC salt so unchanged
// files and trees produce identical digests. Fails closed if baseline is invalid.
func SnapshotWorkspaceTreeForBaseline(ctx context.Context, workspaceDir string, baseline *WorkspaceTreeSnapshot) (*WorkspaceTreeSnapshot, error) {
	if !isValidDriftSnapshot(baseline) {
		return nil, fmt.Errorf("%w: baseline snapshot is missing or invalid", ErrWorkspaceSnapshotInvalid)
	}
	salt, err := hex.DecodeString(baseline.HashSalt)
	if err != nil || len(salt) != workspaceDriftSaltBytes {
		return nil, fmt.Errorf("%w: baseline snapshot HMAC salt is invalid", ErrWorkspaceSnapshotInvalid)
	}
	return snapshotWorkspaceTreeWithOptions(ctx, workspaceDir, salt, defaultWorkspaceDriftLimits())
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

// VerifyWorkspaceDriftBeforeConsume unmarshals baselineJSON, re-snapshots
// workspaceDir using baseline's HMAC salt, and verifies 100% unchanged state.
// It ALWAYS returns a structured WorkspaceTreeDrift receipt populated with
// approval_id, snapshot_version, coverage, and (on failure) error_class.
// Any error—including context.DeadlineExceeded—fails closed.
func VerifyWorkspaceDriftBeforeConsume(ctx context.Context, approvalID, workspaceDir string, baselineJSON []byte) (WorkspaceTreeDrift, error) {
	if len(baselineJSON) == 0 {
		err := fmt.Errorf("%w: stored baseline workspace snapshot is empty", ErrWorkspaceSnapshotInvalid)
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when baseline snapshot is empty
			ApprovalID:      approvalID,
			SnapshotVersion: workspaceDriftSnapshotVersion,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			Reason:          "baseline workspace snapshot is missing or invalid",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: err}
	}
	var baseline WorkspaceTreeSnapshot
	if err := json.Unmarshal(baselineJSON, &baseline); err != nil {
		wrapErr := fmt.Errorf("%w: stored baseline workspace snapshot is malformed", ErrWorkspaceSnapshotInvalid)
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when baseline snapshot is malformed
			ApprovalID:      approvalID,
			SnapshotVersion: workspaceDriftSnapshotVersion,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			Reason:          "baseline workspace snapshot is malformed",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: wrapErr}
	}
	if !isValidDriftSnapshot(&baseline) {
		err := fmt.Errorf("%w: stored baseline workspace snapshot failed validation", ErrWorkspaceSnapshotInvalid)
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when baseline snapshot fails validation
			ApprovalID:      approvalID,
			SnapshotVersion: baseline.Version,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			BaselineDigest:  safeSnapshotDigest(&baseline),
			OldHead:         safeSnapshotHead(&baseline),
			Reason:          "baseline workspace snapshot is missing or invalid",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: err}
	}

	canonDir, err := canonicalizeWorkspaceDir(workspaceDir)
	if err != nil {
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when workspace dir cannot be canonicalized
			ApprovalID:      approvalID,
			SnapshotVersion: baseline.Version,
			Coverage:        DriftCoverageNone,
			ErrorClass:      ClassifyWorkspaceDriftError(err),
			BaselineDigest:  baseline.Digest,
			OldHead:         safeSnapshotHead(&baseline),
			Reason:          "workspace directory is missing or invalid for drift verification",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: err}
	}
	if !baselineMatchesWorkspaceDir(&baseline, canonDir) {
		err := fmt.Errorf("%w: workspace directory does not match approval baseline", ErrWorkspaceSnapshotInvalid)
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when workspace dir mismatches baseline
			ApprovalID:      approvalID,
			SnapshotVersion: baseline.Version,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			BaselineDigest:  baseline.Digest,
			OldHead:         safeSnapshotHead(&baseline),
			Reason:          "workspace directory does not match approval baseline",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: err}
	}

	current, err := SnapshotWorkspaceTreeForBaseline(ctx, canonDir, &baseline)
	if err != nil {
		err = wrapDriftContextError(err)
		receipt := WorkspaceTreeDrift{
			Drifted:         true, //verifier-truth:allow fail-closed drift refusal when current workspace snapshot fails
			ApprovalID:      approvalID,
			SnapshotVersion: baseline.Version,
			Coverage:        DriftCoverageNone,
			ErrorClass:      ClassifyWorkspaceDriftError(err),
			BaselineDigest:  baseline.Digest,
			OldHead:         safeSnapshotHead(&baseline),
			Reason:          "current workspace snapshot failed before execution",
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: err}
	}

	receipt, verr := VerifyWorkspaceTreeUnchanged(&baseline, current)
	receipt.ApprovalID = approvalID
	if verr != nil {
		if receipt.ErrorClass == "" {
			receipt.ErrorClass = ClassifyWorkspaceDriftError(verr)
		}
		var driftErr *WorkspaceDriftError
		if errors.As(verr, &driftErr) {
			driftErr.Drift = receipt
			return receipt, driftErr
		}
		return receipt, &WorkspaceDriftError{Drift: receipt, Reason: receipt.Reason, cause: verr}
	}
	return receipt, nil
}

func snapshotWorkspaceTreeWithOptions(ctx context.Context, workspaceDir string, salt []byte, limits workspaceDriftLimits) (*WorkspaceTreeSnapshot, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: context is required", ErrWorkspaceSnapshotInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapDriftContextError(err)
	}
	if len(salt) != workspaceDriftSaltBytes {
		return nil, fmt.Errorf("%w: invalid snapshot HMAC salt", ErrWorkspaceSnapshotInvalid)
	}
	absDir, err := canonicalizeWorkspaceDir(workspaceDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(absDir)
	if err != nil {
		return nil, fmt.Errorf("%w: open workspace root", ErrWorkspaceSnapshotInvalid)
	}
	defer root.Close()

	gitInfo, gitErr := root.Lstat(".git")
	if gitErr != nil && !errors.Is(gitErr, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: inspect git metadata", ErrWorkspaceSnapshotInvalid)
	}
	if gitErr == nil {
		if gitInfo.Mode()&os.ModeSymlink != 0 {
			if _, err := verifyAndReadSymlinkWithinRoot(root, ".git"); err != nil {
				return nil, err
			}
		}
		return snapshotGitWorkspace(ctx, root, absDir, gitInfo, salt, limits)
	}
	return snapshotPlainWorkspace(ctx, root, absDir, salt, limits)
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
	if errors.Is(err, ErrWorkspaceSnapshotTimeout) || errors.Is(err, ErrWorkspaceSnapshotInvalid) || errors.Is(err, ErrWorkspaceSymlinkEscape) {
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

// DiffWorkspaceTree computes a structured WorkspaceTreeDrift report comparing
// baseline and current snapshots. Missing, invalid, partial, or salt-mismatched
// snapshots fail closed with Drifted set to true.
func DiffWorkspaceTree(baseline, current *WorkspaceTreeSnapshot) WorkspaceTreeDrift {
	if !isValidDriftSnapshot(baseline) {
		return WorkspaceTreeDrift{
			Drifted:         true,
			SnapshotVersion: safeSnapshotVersion(baseline),
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			BaselineDigest:  safeSnapshotDigest(baseline),
			CurrentDigest:   safeSnapshotDigest(current),
			OldHead:         safeSnapshotHead(baseline),
			NewHead:         safeSnapshotHead(current),
			Reason:          "baseline workspace snapshot is missing or invalid",
		}
	}
	if !isValidDriftSnapshot(current) {
		return WorkspaceTreeDrift{
			Drifted:         true,
			SnapshotVersion: baseline.Version,
			Coverage:        DriftCoverageNone,
			ErrorClass:      DriftErrorClassSnapshotInvalid,
			BaselineDigest:  safeSnapshotDigest(baseline),
			CurrentDigest:   safeSnapshotDigest(current),
			OldHead:         safeSnapshotHead(baseline),
			NewHead:         safeSnapshotHead(current),
			Reason:          "current workspace snapshot is missing or invalid",
		}
	}

	drift := WorkspaceTreeDrift{
		SnapshotVersion: baseline.Version,
		Coverage:        DriftCoverageFull,
		BaselineDigest:  baseline.Digest,
		CurrentDigest:   current.Digest,
		OldHead:         safeSnapshotHead(baseline),
		NewHead:         safeSnapshotHead(current),
	}

	if baseline.HashSalt != current.HashSalt {
		drift.Drifted = true
		drift.ErrorClass = DriftErrorClassSnapshotInvalid
		drift.Reason = "workspace snapshot HMAC salt mismatch"
		return drift
	}
	if baseline.WorkspaceDir != current.WorkspaceDir || baseline.WorkspaceDirHMAC != current.WorkspaceDirHMAC {
		drift.Drifted = true
		drift.ErrorClass = DriftErrorClassSnapshotInvalid
		drift.Reason = "workspace directory does not match approval baseline"
		return drift
	}

	if baseline.IsGitRepo != current.IsGitRepo {
		drift.Drifted = true
		drift.GitStateChanged = true
		drift.HeadChanged = true
		drift.ErrorClass = DriftErrorClassDrifted
		if baseline.IsGitRepo {
			drift.Reason = "workspace is no longer a valid Git repository"
		} else {
			drift.Reason = "workspace changed from non-Git directory to Git repository"
		}
		return drift
	}

	if baseline.IsGitRepo {
		if baseline.HeadCommit != current.HeadCommit || baseline.HeadUnborn != current.HeadUnborn {
			drift.HeadChanged = true
			drift.Drifted = true
		}
		if baseline.GitSecurityDigest != current.GitSecurityDigest {
			drift.GitStateChanged = true
			drift.Drifted = true
		}
	}

	baseMap := indexSnapshotFiles(baseline.Files)
	currMap := indexSnapshotFiles(current.Files)

	addedSet := make(map[string]struct{})
	modifiedSet := make(map[string]struct{})
	removedSet := make(map[string]struct{})

	for p, curr := range currMap {
		base, existed := baseMap[p]
		if !existed {
			if curr.Deleted {
				removedSet[p] = struct{}{}
			} else {
				addedSet[p] = struct{}{}
			}
			continue
		}
		if fileStateEqual(base, curr) {
			continue
		}
		if !base.Deleted && curr.Deleted {
			removedSet[p] = struct{}{}
		} else if base.Deleted && !curr.Deleted {
			addedSet[p] = struct{}{}
		} else {
			modifiedSet[p] = struct{}{}
		}
	}

	for p, base := range baseMap {
		if _, exists := currMap[p]; exists {
			continue
		}
		if base.Deleted {
			addedSet[p] = struct{}{}
		} else {
			removedSet[p] = struct{}{}
		}
	}

	// Ensure each path appears in at most one category (priority: removed, added, modified).
	for p := range removedSet {
		delete(addedSet, p)
		delete(modifiedSet, p)
	}
	for p := range addedSet {
		delete(modifiedSet, p)
	}

	added := sortedSanitizedKeys(addedSet)
	modified := sortedSanitizedKeys(modifiedSet)
	removed := sortedSanitizedKeys(removedSet)

	drift.ChangedCount = len(added) + len(modified) + len(removed)
	drift.Added, drift.Modified, drift.Removed, drift.Truncated = boundChangedPaths(added, modified, removed, maxChangedPaths)

	if drift.ChangedCount > 0 || baseline.Digest != current.Digest {
		drift.Drifted = true
	}

	if drift.Drifted {
		if drift.ErrorClass == "" {
			drift.ErrorClass = DriftErrorClassDrifted
		}
		if drift.Reason == "" {
			switch {
			case drift.HeadChanged && drift.ChangedCount > 0:
				drift.Reason = "Git HEAD and workspace files changed since approval opened"
			case drift.HeadChanged:
				drift.Reason = "Git HEAD moved since approval opened"
			case drift.GitStateChanged && drift.ChangedCount == 0:
				drift.Reason = "Git repository configuration or hooks changed since approval opened"
			case drift.ChangedCount > 0:
				drift.Reason = "workspace files changed since approval opened"
			default:
				drift.Reason = "workspace state digest changed since approval opened"
			}
		}
	}

	return drift
}

// VerifyWorkspaceTreeUnchanged compares baseline and current snapshots,
// always returning the structured WorkspaceTreeDrift receipt metadata for audit
// logging—both on a clean verification pass (err == nil, drift.Drifted == false)
// and on a fail-closed drift or invalid-snapshot block (err wraps
// ErrWorkspaceDrifted, drift.Drifted == true).
func VerifyWorkspaceTreeUnchanged(baseline, current *WorkspaceTreeSnapshot) (WorkspaceTreeDrift, error) {
	drift := DiffWorkspaceTree(baseline, current)
	if !isValidDriftSnapshot(baseline) {
		return drift, &WorkspaceDriftError{
			Drift:  drift,
			Reason: "baseline workspace snapshot is missing or invalid",
			cause:  ErrWorkspaceSnapshotInvalid,
		}
	}
	if !isValidDriftSnapshot(current) {
		return drift, &WorkspaceDriftError{
			Drift:  drift,
			Reason: "current workspace snapshot is missing or invalid",
			cause:  ErrWorkspaceSnapshotInvalid,
		}
	}
	if baseline.HashSalt != current.HashSalt {
		return drift, &WorkspaceDriftError{
			Drift:  drift,
			Reason: "workspace snapshot HMAC salt mismatch",
			cause:  ErrWorkspaceSnapshotInvalid,
		}
	}
	if !drift.Drifted {
		return drift, nil
	}
	reason := drift.Reason
	if reason == "" {
		reason = "workspace tree changed since approval opened"
	}
	return drift, &WorkspaceDriftError{
		Drift:  drift,
		Reason: reason,
	}
}

// EnforceWorkspaceTreeUnchanged fails closed whenever baseline or current is
// missing/invalid, a previously Git-backed workspace lost Git status, HEAD
// moved, Git security surfaces mutated, or any workspace file or directory changed.
func EnforceWorkspaceTreeUnchanged(baseline, current *WorkspaceTreeSnapshot) error {
	_, err := VerifyWorkspaceTreeUnchanged(baseline, current)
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

type gitIndexEntry struct {
	oid   string
	mode  string
	stage string
}

type collectedDriftEntry struct {
	rawPath string
	state   WorkspaceTreeFileState
}

func snapshotGitWorkspace(
	ctx context.Context,
	root *os.Root,
	absDir string,
	gitInfo os.FileInfo,
	salt []byte,
	limits workspaceDriftLimits,
) (*WorkspaceTreeSnapshot, error) {
	resolvedGitDir, gitFileTarget, err := resolveGitDirForWorkspace(root, absDir, gitInfo)
	if err != nil {
		return nil, err
	}

	// Fix 5: Reject any core.worktree configured in repo-local .git/config so a
	// malicious repo cannot redirect git to a clean decoy working tree.
	if err := rejectRepoCoreWorktree(ctx, resolvedGitDir, absDir); err != nil {
		return nil, err
	}

	// Fix 6: Use ONLY safe, filter-free git plumbing (never git status/diff).
	headBranch, hasSymRef, err := readGitSymbolicHead(ctx, resolvedGitDir, absDir)
	if err != nil {
		return nil, err
	}
	headCommit, headUnborn, err := readGitHeadCommit(ctx, resolvedGitDir, absDir, hasSymRef)
	if err != nil {
		return nil, err
	}
	indexEntries, err := readGitIndexEntries(ctx, resolvedGitDir, absDir)
	if err != nil {
		return nil, err
	}

	remainingBudget := limits.maxTotalBytes

	// Fix 4: Hash critical .git security surfaces (.git/config, .git/config.worktree,
	// .git/hooks/**, .git/info/**, .git/index, .git/modules/**, .gitmodules,
	// in-repo include targets, and resolved .git file target).
	gitSecDigest, err := computeGitSecuritySurfaceDigest(ctx, root, absDir, resolvedGitDir, gitFileTarget, salt, limits, &remainingBudget)
	if err != nil {
		return nil, err
	}

	// Fixes 2, 3, 4, 6, 8: Walk ALL working-tree entries (including ignored files,
	// directories, symlinks, setuid/setgid/sticky mode bits) directly in Go via os.Root.
	collected, err := walkWorkspaceTree(ctx, root, true, salt, limits, &remainingBudget, indexEntries)
	if err != nil {
		return nil, err
	}

	// Record any index-tracked paths that were deleted from the working tree.
	seenPaths := make(map[string]struct{}, len(collected))
	for _, c := range collected {
		seenPaths[c.rawPath] = struct{}{}
	}
	for normPath, idx := range indexEntries {
		if _, exists := seenPaths[normPath]; exists {
			continue
		}
		if len(collected) >= limits.maxEntries {
			return nil, fmt.Errorf("%w: %w: entry count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxEntries)
		}
		collected = append(collected, collectedDriftEntry{
			rawPath: normPath,
			state: WorkspaceTreeFileState{
				Path:     redact.Clean(normPath),
				Kind:     "deleted",
				Deleted:  true,
				IndexOID: idx.oid,
			},
		})
	}

	slices.SortFunc(collected, func(a, b collectedDriftEntry) int {
		return strings.Compare(a.rawPath, b.rawPath)
	})

	files := make([]WorkspaceTreeFileState, len(collected))
	rawPaths := make([]string, len(collected))
	for i, item := range collected {
		rawPaths[i] = item.rawPath
		files[i] = item.state
	}

	snap := &WorkspaceTreeSnapshot{
		Version:           workspaceDriftSnapshotVersion,
		Coverage:          DriftCoverageFull,
		HashSalt:          hex.EncodeToString(salt),
		WorkspaceDir:      absDir,
		WorkspaceDirHMAC:  workspaceDirBindingHMAC(salt, absDir),
		IsGitRepo:         true,
		HeadCommit:        headCommit,
		HeadBranch:        headBranch,
		HeadUnborn:        headUnborn,
		GitSecurityDigest: gitSecDigest,
		Files:             files,
		TotalFilesCount:   len(files),
	}
	snap.Digest = computeSnapshotDigest(snap, rawPaths, salt)
	return snap, nil
}

func snapshotPlainWorkspace(ctx context.Context, root *os.Root, absDir string, salt []byte, limits workspaceDriftLimits) (*WorkspaceTreeSnapshot, error) {
	remainingBudget := limits.maxTotalBytes
	collected, err := walkWorkspaceTree(ctx, root, false, salt, limits, &remainingBudget, nil)
	if err != nil {
		return nil, err
	}

	slices.SortFunc(collected, func(a, b collectedDriftEntry) int {
		return strings.Compare(a.rawPath, b.rawPath)
	})
	files := make([]WorkspaceTreeFileState, len(collected))
	rawPaths := make([]string, len(collected))
	for i, item := range collected {
		rawPaths[i] = item.rawPath
		files[i] = item.state
	}

	snap := &WorkspaceTreeSnapshot{
		Version:          workspaceDriftSnapshotVersion,
		Coverage:         DriftCoverageFull,
		HashSalt:         hex.EncodeToString(salt),
		WorkspaceDir:     absDir,
		WorkspaceDirHMAC: workspaceDirBindingHMAC(salt, absDir),
		IsGitRepo:        false,
		Files:            files,
		TotalFilesCount:  len(files),
	}
	snap.Digest = computeSnapshotDigest(snap, rawPaths, salt)
	return snap, nil
}

// resolveGitDirForWorkspace resolves .git (directory or gitdir pointer file for
// worktrees/submodules) to an absolute git directory path and returns the raw
// gitdir file target (empty when .git is a directory).
func resolveGitDirForWorkspace(root *os.Root, absDir string, gitInfo os.FileInfo) (string, string, error) {
	info := gitInfo
	if info.Mode()&os.ModeSymlink != 0 {
		var err error
		info, err = root.Stat(".git")
		if err != nil {
			return "", "", fmt.Errorf("%w: %w: cannot stat .git target", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
	}
	if info.IsDir() {
		return filepath.Join(absDir, ".git"), "", nil
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%w: %w: .git is not a directory or regular file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	f, err := openDriftRegular(root, ".git")
	if err != nil {
		return "", "", fmt.Errorf("%w: %w: cannot open .git file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, 4096+1))
	if err != nil || len(raw) > 4096 {
		return "", "", fmt.Errorf("%w: %w: .git file unreadable or oversized", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	line := strings.TrimSpace(string(raw))
	if strings.ContainsRune(line, 0) || !utf8.ValidString(line) {
		return "", "", fmt.Errorf("%w: %w: .git file contains invalid bytes", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", "", fmt.Errorf("%w: %w: malformed .git file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	target = strings.TrimSpace(target)
	if target == "" || strings.ContainsAny(target, "\r\n\x00") {
		return "", "", fmt.Errorf("%w: %w: malformed gitdir target in .git file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	rawPath := filepath.FromSlash(target)
	if !filepath.IsAbs(rawPath) {
		rawPath = rawJoinPath(absDir, rawPath)
	}
	resolved, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w: resolved gitdir does not exist or is not a directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	resolved = filepath.Clean(resolved)
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return "", "", fmt.Errorf("%w: %w: resolved gitdir does not exist or is not a directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	return resolved, target, nil
}

func runSafeGitPlumbing(ctx context.Context, resolvedGitDir, absDir string, subArgs ...string) ([]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, -1, wrapDriftContextError(err)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, workspaceDriftGitTimeout)
	defer cancel()

	args := make([]string, 0, 18+len(subArgs))
	args = append(args,
		"--no-replace-objects",
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"-c", "core.quotePath=false",
		"-c", "core.pager=cat",
		"-c", "core.hooksPath=/dev/null",
		"-c", "diff.external=",
		"-c", "credential.helper=",
		"-c", "protocol.allow=never",
	)
	args = append(args, subArgs...)

	cmd := exec.CommandContext(cmdCtx, "git", args...) // #nosec G204 -- fixed git binary with hardened filter-free plumbing args and no shell
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"LC_ALL=C",
		"GIT_DIR=" + resolvedGitDir,
		"GIT_WORK_TREE=" + absDir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
	}
	if parent := filepath.Dir(absDir); parent != "" && parent != absDir {
		env = append(env, "GIT_CEILING_DIRECTORIES="+parent)
	}
	cmd.Env = env

	stdout := &driftLimitedBuffer{limit: workspaceDriftMaxGitOutputBytes}
	stderr := &driftLimitedBuffer{limit: workspaceDriftMaxGitStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if stdout.overflow {
		return nil, -1, fmt.Errorf("%w: %w: git plumbing output exceeded safety limit", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded)
	}
	if err != nil {
		if cmdCtx.Err() != nil {
			return nil, -1, wrapDriftContextError(cmdCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return stdout.buf.Bytes(), exitErr.ExitCode(), err
		}
		return nil, -1, fmt.Errorf("%w: %w: git plumbing execution failed", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	return stdout.buf.Bytes(), 0, nil
}

func rejectRepoCoreWorktree(ctx context.Context, resolvedGitDir, absDir string) error {
	out, code, err := runSafeGitPlumbing(ctx, resolvedGitDir, absDir, "config", "--local", "--includes", "--get-all", "core.worktree")
	if err == nil {
		// Exit code 0 means core.worktree is configured in repo-local config.
		return fmt.Errorf("%w: %w: repository configures disallowed core.worktree", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	if code == 1 && len(bytes.TrimSpace(out)) == 0 {
		// Exit code 1 with empty output means key not found: safe.
		return nil
	}
	if errors.Is(err, ErrWorkspaceSnapshotInvalid) {
		return err
	}
	return fmt.Errorf("%w: %w: unable to inspect repository config", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
}

func readGitSymbolicHead(ctx context.Context, resolvedGitDir, absDir string) (branch string, hasSymRef bool, err error) {
	out, code, runErr := runSafeGitPlumbing(ctx, resolvedGitDir, absDir, "symbolic-ref", "-q", "HEAD")
	if runErr == nil {
		ref := strings.TrimSpace(string(out))
		ref = strings.TrimPrefix(ref, "refs/heads/")
		return truncateDriftUTF8(strings.TrimSpace(redact.Clean(ref)), 256), true, nil
	}
	if code == 1 {
		// Detached HEAD (exit code 1 is normal for detached HEAD).
		return "", false, nil
	}
	if errors.Is(runErr, ErrWorkspaceSnapshotInvalid) {
		return "", false, runErr
	}
	return "", false, fmt.Errorf("%w: %w: git symbolic-ref HEAD failed", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
}

func readGitHeadCommit(ctx context.Context, resolvedGitDir, absDir string, hasSymRef bool) (headCommit string, headUnborn bool, err error) {
	out, code, runErr := runSafeGitPlumbing(ctx, resolvedGitDir, absDir, "rev-parse", "--verify", "-q", "HEAD")
	if runErr == nil {
		oid := strings.TrimSpace(string(out))
		if !validDriftHexID(oid, 40, 64) {
			return "", false, fmt.Errorf("%w: %w: invalid git HEAD object id", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		return oid, false, nil
	}
	if code == 1 && hasSymRef {
		// Valid symbolic ref pointing to an unborn branch (initial repo before first commit).
		return "", true, nil
	}
	if errors.Is(runErr, ErrWorkspaceSnapshotInvalid) {
		return "", false, runErr
	}
	return "", false, fmt.Errorf("%w: %w: git rev-parse HEAD failed", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
}

func readGitIndexEntries(ctx context.Context, resolvedGitDir, absDir string) (map[string]gitIndexEntry, error) {
	out, _, runErr := runSafeGitPlumbing(ctx, resolvedGitDir, absDir, "ls-files", "--stage", "-z")
	if runErr != nil {
		if errors.Is(runErr, ErrWorkspaceSnapshotInvalid) {
			return nil, runErr
		}
		return nil, fmt.Errorf("%w: %w: git ls-files --stage failed", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	entries := make(map[string]gitIndexEntry)
	if len(out) == 0 {
		return entries, nil
	}
	records := bytes.Split(out, []byte{0})
	if len(records) > 0 && len(records[len(records)-1]) == 0 {
		records = records[:len(records)-1]
	}
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		line := string(rec)
		metaPart, rawPath, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("%w: %w: malformed git ls-files record", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		fields := strings.Fields(metaPart)
		if len(fields) != 3 {
			return nil, fmt.Errorf("%w: %w: malformed git ls-files metadata", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		oid := cleanGitOID(fields[1])
		if oid == "" {
			return nil, fmt.Errorf("%w: %w: invalid git index object id", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		norm, err := normalizeWorkspaceRelPath(rawPath)
		if err != nil {
			return nil, err
		}
		entries[norm] = gitIndexEntry{
			mode:  fields[0],
			oid:   oid,
			stage: fields[2],
		}
	}
	return entries, nil
}

// computeGitSecuritySurfaceDigest computes a deterministic HMAC-SHA256 digest
// over critical Git security surfaces: .git/config, .git/config.worktree,
// .git/hooks/**, .git/info/**, .git/index, .git/HEAD, .git/modules/**,
// .gitmodules, in-repo include targets, and resolved .git file target
// (including shared commondir surfaces for git worktrees).
func computeGitSecuritySurfaceDigest(
	ctx context.Context,
	workspaceRoot *os.Root,
	absWorkspaceDir string,
	resolvedGitDir string,
	gitFileTarget string,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
) (string, error) {
	mac := hmac.New(sha256.New, salt)
	writePart := func(s string) {
		_, _ = mac.Write([]byte(strconv.Itoa(len(s))))
		_, _ = mac.Write([]byte{':'})
		_, _ = mac.Write([]byte(s))
		_, _ = mac.Write([]byte{'\n'})
	}

	writePart("olivares.git_security_surface.v2")
	writePart("gitfile_target")
	writePart(gitFileTarget)

	// Hash .gitmodules in workspace root if present.
	if err := hashOptionalSecurityFile(ctx, workspaceRoot, ".gitmodules", "workspace:.gitmodules", salt, limits, remainingBudget, writePart); err != nil {
		return "", err
	}

	gitRoot, err := os.OpenRoot(resolvedGitDir)
	if err != nil {
		return "", fmt.Errorf("%w: %w: open git directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	defer gitRoot.Close()

	canonGitDir, err := canonicalizeWorkspaceDir(resolvedGitDir)
	if err != nil {
		return "", fmt.Errorf("%w: %w: canonicalize git directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}

	allowedRoots := []gitAllowedRoot{
		{label: "workspace", absPath: absWorkspaceDir, root: workspaceRoot},
		{label: "gitdir", absPath: canonGitDir, root: gitRoot},
	}

	var commonRoot *os.Root
	var canonCommonDir string
	if commonDir, ok, err := resolveGitCommonDir(gitRoot, resolvedGitDir); err != nil {
		return "", err
	} else if ok && commonDir != resolvedGitDir {
		commonRoot, err = os.OpenRoot(commonDir)
		if err != nil {
			return "", fmt.Errorf("%w: %w: open git common directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		defer commonRoot.Close()

		canonCommonDir, err = canonicalizeWorkspaceDir(commonDir)
		if err != nil {
			return "", fmt.Errorf("%w: %w: canonicalize git common directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		allowedRoots = append(allowedRoots, gitAllowedRoot{
			label:   "commondir",
			absPath: canonCommonDir,
			root:    commonRoot,
		})
	}

	visitedIncludes := make(map[string]struct{})

	for _, rel := range []string{"HEAD", "config", "config.worktree", "index", "commondir"} {
		if err := hashOptionalSecurityFile(ctx, gitRoot, rel, "gitdir:"+rel, salt, limits, remainingBudget, writePart); err != nil {
			return "", err
		}
	}
	for _, cfgRel := range []string{"config", "config.worktree"} {
		if err := inspectGitConfigFileIncludes(ctx, gitRoot, cfgRel, rawJoinPath(canonGitDir, cfgRel), "gitdir:"+cfgRel, allowedRoots, visitedIncludes, 0, salt, limits, remainingBudget, writePart); err != nil {
			return "", err
		}
	}
	for _, dirRel := range []string{"hooks", "info"} {
		if err := hashOptionalSecurityTree(ctx, gitRoot, dirRel, "gitdir:"+dirRel, salt, limits, remainingBudget, writePart); err != nil {
			return "", err
		}
	}
	if err := hashOptionalGitModulesSecurity(ctx, gitRoot, canonGitDir, "gitdir:modules", allowedRoots, visitedIncludes, salt, limits, remainingBudget, writePart); err != nil {
		return "", err
	}

	// For git worktrees, also hash the shared common gitdir's config,
	// config.worktree, hooks/**, info/**, and modules/**.
	if commonRoot != nil {
		for _, rel := range []string{"config", "config.worktree"} {
			if err := hashOptionalSecurityFile(ctx, commonRoot, rel, "commondir:"+rel, salt, limits, remainingBudget, writePart); err != nil {
				return "", err
			}
			if err := inspectGitConfigFileIncludes(ctx, commonRoot, rel, rawJoinPath(canonCommonDir, rel), "commondir:"+rel, allowedRoots, visitedIncludes, 0, salt, limits, remainingBudget, writePart); err != nil {
				return "", err
			}
		}
		for _, dirRel := range []string{"hooks", "info"} {
			if err := hashOptionalSecurityTree(ctx, commonRoot, dirRel, "commondir:"+dirRel, salt, limits, remainingBudget, writePart); err != nil {
				return "", err
			}
		}
		if err := hashOptionalGitModulesSecurity(ctx, commonRoot, canonCommonDir, "commondir:modules", allowedRoots, visitedIncludes, salt, limits, remainingBudget, writePart); err != nil {
			return "", err
		}
	}

	return hex.EncodeToString(mac.Sum(nil)), nil
}

const workspaceDriftMaxIncludeDepth = 8

type gitAllowedRoot struct {
	label   string
	absPath string
	root    *os.Root
}

// hashOptionalGitModulesSecurity walks modules/** inside a git directory via
// os.Root (bounded by limits with no symlink escape) and hashes every
// submodule's HEAD, config, config.worktree, index, hooks/**, and info/**,
// as well as inspecting submodule config/config.worktree includes.
func hashOptionalGitModulesSecurity(
	ctx context.Context,
	root *os.Root,
	rootAbsDir string,
	labelPrefix string,
	allowedRoots []gitAllowedRoot,
	visitedIncludes map[string]struct{},
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
	writePart func(string),
) error {
	if err := ctx.Err(); err != nil {
		return wrapDriftContextError(err)
	}
	linfo, err := root.Lstat("modules")
	if errors.Is(err, os.ErrNotExist) {
		writePart(labelPrefix + ":absent")
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, labelPrefix)
	}
	if !linfo.IsDir() {
		return fmt.Errorf("%w: %w: %s is not a directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
	}

	writePart(labelPrefix + ":dir")
	writePart(strconv.FormatUint(uint64(driftModeBits(linfo.Mode())), 8))

	dirsVisited := 0
	var walk func(curRel string, depth int) error
	walk = func(curRel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return wrapDriftContextError(err)
		}
		if depth > limits.maxDepth {
			return fmt.Errorf("%w: %w: git modules depth exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDepth)
		}
		if dirsVisited >= limits.maxDirs {
			return fmt.Errorf("%w: %w: git modules directory count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDirs)
		}
		dirsVisited++

		dirHandle, err := openDriftDir(root, curRel)
		if err != nil {
			return fmt.Errorf("%w: %w: cannot open %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
		}
		var entries []os.DirEntry
		for {
			if err := ctx.Err(); err != nil {
				_ = dirHandle.Close()
				return wrapDriftContextError(err)
			}
			batch, readErr := dirHandle.ReadDir(128)
			entries = append(entries, batch...)
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				_ = dirHandle.Close()
				return fmt.Errorf("%w: %w: cannot read %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
			}
		}
		if err := dirHandle.Close(); err != nil {
			return fmt.Errorf("%w: %w: close %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
		}
		slices.SortFunc(entries, func(a, b os.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})

		isSubmoduleGitDir := false
		if curRel != "modules" {
			for _, e := range entries {
				switch e.Name() {
				case "HEAD", "config", "config.worktree", "index", "hooks", "info":
					isSubmoduleGitDir = true
				}
			}
		}

		if isSubmoduleGitDir {
			subAbsDir := filepath.Join(rootAbsDir, filepath.FromSlash(curRel))
			for _, rel := range []string{"HEAD", "config", "config.worktree", "index"} {
				fullRel := curRel + "/" + rel
				if err := hashOptionalSecurityFile(ctx, root, fullRel, labelPrefix+":"+fullRel, salt, limits, remainingBudget, writePart); err != nil {
					return err
				}
			}
			for _, cfgRel := range []string{"config", "config.worktree"} {
				fullRel := curRel + "/" + cfgRel
				if err := inspectGitConfigFileIncludes(ctx, root, fullRel, rawJoinPath(subAbsDir, cfgRel), labelPrefix+":"+fullRel, allowedRoots, visitedIncludes, 0, salt, limits, remainingBudget, writePart); err != nil {
					return err
				}
			}
			for _, dirRel := range []string{"hooks", "info"} {
				fullRel := curRel + "/" + dirRel
				if err := hashOptionalSecurityTree(ctx, root, fullRel, labelPrefix+":"+fullRel, salt, limits, remainingBudget, writePart); err != nil {
					return err
				}
			}
		}

		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return wrapDriftContextError(err)
			}
			name := entry.Name()
			if isSubmoduleGitDir && name != "modules" && name != "worktrees" {
				continue
			}
			childRel := curRel + "/" + name
			norm, err := normalizeWorkspaceRelPath(childRel)
			if err != nil {
				return err
			}
			lstat, err := root.Lstat(filepath.FromSlash(norm))
			if err != nil {
				return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, redact.Clean(norm))
			}
			if lstat.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(norm))
			}
			if lstat.IsDir() {
				writePart(labelPrefix + ":" + norm + ":dir")
				writePart(strconv.FormatUint(uint64(driftModeBits(lstat.Mode())), 8))
				if err := walk(norm, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}

	return walk("modules", 0)
}

func inspectGitConfigFileIncludes(
	ctx context.Context,
	root *os.Root,
	configRel string,
	includingFilePath string,
	label string,
	allowedRoots []gitAllowedRoot,
	visitedIncludes map[string]struct{},
	depth int,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
	writePart func(string),
) error {
	if err := ctx.Err(); err != nil {
		return wrapDriftContextError(err)
	}
	if depth > workspaceDriftMaxIncludeDepth {
		return fmt.Errorf("%w: %w: git config include depth exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, workspaceDriftMaxIncludeDepth)
	}
	linfo, err := root.Lstat(filepath.FromSlash(configRel))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		if _, serr := verifyAndReadSymlinkWithinRoot(root, configRel); serr != nil {
			return fmt.Errorf("%w: %w: %w: %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, ErrWorkspaceSymlinkEscape, label)
		}
	}
	if linfo.Size() > limits.maxFileBytes {
		return fmt.Errorf("%w: %w: %s exceeds max file size", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, label)
	}
	f, err := openDriftRegular(root, configRel)
	if err != nil {
		return fmt.Errorf("%w: %w: open %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
	}
	finfo, statErr := f.Stat()
	_ = f.Close()
	if statErr != nil {
		return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
	}
	if finfo.Size() > limits.maxFileBytes {
		return fmt.Errorf("%w: %w: %s exceeds max file size", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, label)
	}

	includePaths, err := runSafeGitConfigIncludes(ctx, includingFilePath)
	if err != nil {
		return err
	}
	// Resolve relative include paths from the including file's own symlink/lexical
	// directory (matching git's handle_path_include), never the resolved target dir.
	configAbsDir := filepath.Dir(includingFilePath)
	for _, incPath := range includePaths {
		if err := ctx.Err(); err != nil {
			return wrapDriftContextError(err)
		}
		if incPath == "" ||
			strings.HasPrefix(incPath, "~") ||
			strings.Contains(incPath, "%(") ||
			strings.ContainsAny(incPath, "\x00\r\n") ||
			!utf8.ValidString(incPath) ||
			hasParentTraversalSegment(incPath) {
			return fmt.Errorf("%w: %w: disallowed git config include target", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}

		rawCandidate := incPath
		if !filepath.IsAbs(rawCandidate) {
			rawCandidate = rawJoinPath(configAbsDir, rawCandidate)
		}

		// Resolve physically via EvalSymlinks on the uncleaned raw joined path
		// BEFORE any lexical Clean so symlink components match kernel resolution.
		evalTarget, err := filepath.EvalSymlinks(rawCandidate)
		if err != nil {
			return fmt.Errorf("%w: %w: git config include target is missing or unreadable", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		evalTarget = filepath.Clean(evalTarget)

		evalMatched, _ := matchGitAllowedRoot(allowedRoots, evalTarget)
		if evalMatched == nil {
			return fmt.Errorf("%w: %w: %w: git config include resolves outside workspace/gitdir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, ErrWorkspaceSymlinkEscape)
		}

		lexMatched, lexRel := matchGitAllowedRoot(allowedRoots, filepath.Clean(rawCandidate))
		if lexMatched == nil {
			return fmt.Errorf("%w: %w: git config include target points outside workspace/gitdir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		normRel, err := normalizeWorkspaceRelPath(lexRel)
		if err != nil {
			return fmt.Errorf("%w: %w: invalid git config include path", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		incLinfo, err := lexMatched.root.Lstat(filepath.FromSlash(normRel))
		if err != nil {
			return fmt.Errorf("%w: %w: git config include target is missing or unreadable", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		if incLinfo.Mode()&os.ModeSymlink != 0 {
			if _, serr := verifyAndReadSymlinkWithinRoot(lexMatched.root, normRel); serr != nil {
				return fmt.Errorf("%w: %w: %w: git config include symlink escapes root", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, ErrWorkspaceSymlinkEscape)
			}
		}
		if pathEscapesViaParentSymlink(lexMatched.root, normRel) {
			return fmt.Errorf("%w: %w: %w: git config include parent symlink escapes root", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, ErrWorkspaceSymlinkEscape)
		}
		incStat, err := lexMatched.root.Stat(filepath.FromSlash(normRel))
		if err != nil || !incStat.Mode().IsRegular() {
			return fmt.Errorf("%w: %w: git config include target is not a regular file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}

		incLabel := "include:" + lexMatched.label + ":" + normRel
		if err := hashOptionalSecurityFile(ctx, lexMatched.root, normRel, incLabel, salt, limits, remainingBudget, writePart); err != nil {
			return err
		}
		nextIncludingPath := rawJoinPath(lexMatched.absPath, filepath.FromSlash(normRel))
		visitKey := filepath.Dir(nextIncludingPath) + "\x00" + evalTarget
		if _, seen := visitedIncludes[visitKey]; seen {
			continue
		}
		visitedIncludes[visitKey] = struct{}{}
		if err := inspectGitConfigFileIncludes(ctx, lexMatched.root, normRel, nextIncludingPath, incLabel, allowedRoots, visitedIncludes, depth+1, salt, limits, remainingBudget, writePart); err != nil {
			return err
		}
	}
	return nil
}

// runSafeGitConfigIncludes invokes scrubbed git config plumbing (--no-includes)
// to extract every include.path and includeIf.*.path value from configAbsPath
// using git's own parser, avoiding parser-differential bypasses.
func runSafeGitConfigIncludes(ctx context.Context, configAbsPath string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, wrapDriftContextError(err)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, workspaceDriftGitTimeout)
	defer cancel()

	args := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "protocol.allow=never",
		"config",
		"--file", configAbsPath,
		"--no-includes",
		"-z",
		"--get-regexp", `^include(if)?(\..*)?\.path$`,
	}

	cmd := exec.CommandContext(cmdCtx, "git", args...) // #nosec G204 -- fixed git binary with hardened --no-includes config plumbing and no shell
	cmd.Dir = "/"
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"LC_ALL=C",
		"HOME=/nonexistent",
		"XDG_CONFIG_HOME=/nonexistent",
		"GIT_CEILING_DIRECTORIES=/",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
	}

	stdout := &driftLimitedBuffer{limit: workspaceDriftMaxGitOutputBytes}
	stderr := &driftLimitedBuffer{limit: workspaceDriftMaxGitStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if stdout.overflow {
		return nil, fmt.Errorf("%w: %w: git config include output exceeded safety limit", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded)
	}
	if err != nil {
		if cmdCtx.Err() != nil {
			return nil, wrapDriftContextError(cmdCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 &&
			!stderr.overflow &&
			len(bytes.TrimSpace(stderr.buf.Bytes())) == 0 &&
			len(stdout.buf.Bytes()) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %w: git config include inspection failed", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}

	out := stdout.buf.Bytes()
	if len(out) == 0 {
		return nil, nil
	}
	records := bytes.Split(out, []byte{0})
	if len(records) > 0 && len(records[len(records)-1]) == 0 {
		records = records[:len(records)-1]
	}
	paths := make([]string, 0, len(records))
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		_, val, ok := strings.Cut(string(rec), "\n")
		if !ok || val == "" {
			return nil, fmt.Errorf("%w: %w: empty or valueless include.path in git config", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
		}
		paths = append(paths, val)
	}
	return paths, nil
}

// rawJoinPath concatenates base and rel with a path separator WITHOUT calling
// filepath.Clean, preserving raw ".." components for physical EvalSymlinks.
func rawJoinPath(base, rel string) string {
	if base == "" {
		return rel
	}
	if strings.HasSuffix(base, string(filepath.Separator)) {
		return base + rel
	}
	return base + string(filepath.Separator) + rel
}

func hasParentTraversalSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func matchGitAllowedRoot(allowedRoots []gitAllowedRoot, absTarget string) (*gitAllowedRoot, string) {
	var matched *gitAllowedRoot
	var matchedRel string
	for i := range allowedRoots {
		ar := &allowedRoots[i]
		rel, err := filepath.Rel(ar.absPath, absTarget)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if matched == nil || len(ar.absPath) > len(matched.absPath) {
			matched = ar
			matchedRel = filepath.ToSlash(rel)
		}
	}
	return matched, matchedRel
}

func resolveGitCommonDir(gitRoot *os.Root, resolvedGitDir string) (string, bool, error) {
	info, err := gitRoot.Lstat("commondir")
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("%w: %w: stat git commondir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if _, serr := verifyAndReadSymlinkWithinRoot(gitRoot, "commondir"); serr != nil {
			return "", false, serr
		}
	}
	f, err := openDriftRegular(gitRoot, "commondir")
	if err != nil {
		return "", false, fmt.Errorf("%w: %w: open git commondir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4096+1))
	if err != nil || len(raw) > 4096 {
		return "", false, fmt.Errorf("%w: %w: read git commondir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	target := strings.TrimSpace(string(raw))
	if target == "" || strings.ContainsAny(target, "\r\n\x00") {
		return "", false, fmt.Errorf("%w: %w: invalid git commondir", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	rawPath := filepath.FromSlash(target)
	if !filepath.IsAbs(rawPath) {
		rawPath = rawJoinPath(resolvedGitDir, rawPath)
	}
	resolved, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w: git commondir target invalid", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	resolved = filepath.Clean(resolved)
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return "", false, fmt.Errorf("%w: %w: git commondir target invalid", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed)
	}
	return resolved, true, nil
}

func hashOptionalSecurityFile(
	ctx context.Context,
	root *os.Root,
	rel string,
	label string,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
	writePart func(string),
) error {
	if err := ctx.Err(); err != nil {
		return wrapDriftContextError(err)
	}
	linfo, err := root.Lstat(filepath.FromSlash(rel))
	if errors.Is(err, os.ErrNotExist) {
		writePart(label + ":absent")
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, err := verifyAndReadSymlinkWithinRoot(root, rel)
		if err != nil {
			return err
		}
		resolvedInfo, err := root.Stat(filepath.FromSlash(rel))
		if err != nil || !resolvedInfo.Mode().IsRegular() {
			return fmt.Errorf("%w: %w: %s symlink target is not a regular file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
		}
		resolvedDigest, err := hashDriftRegularFile(ctx, root, rel, resolvedInfo, salt, limits, remainingBudget)
		if err != nil {
			return err
		}
		writePart(label + ":symlink")
		writePart(strconv.FormatUint(uint64(driftModeBits(linfo.Mode())), 8))
		writePart(driftHMACHex(salt, []byte("symlink:"+target)))
		writePart(label + ":resolved_file")
		writePart(strconv.FormatUint(uint64(driftModeBits(resolvedInfo.Mode())), 8))
		writePart(strconv.FormatInt(resolvedInfo.Size(), 10))
		writePart(resolvedDigest)
		return nil
	}
	if !linfo.Mode().IsRegular() {
		return fmt.Errorf("%w: %w: %s is not a regular file", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, label)
	}
	digest, err := hashDriftRegularFile(ctx, root, rel, linfo, salt, limits, remainingBudget)
	if err != nil {
		return err
	}
	writePart(label + ":file")
	writePart(strconv.FormatUint(uint64(driftModeBits(linfo.Mode())), 8))
	writePart(strconv.FormatInt(linfo.Size(), 10))
	writePart(digest)
	return nil
}

func hashOptionalSecurityTree(
	ctx context.Context,
	root *os.Root,
	dirRel string,
	labelPrefix string,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
	writePart func(string),
) error {
	if err := ctx.Err(); err != nil {
		return wrapDriftContextError(err)
	}
	linfo, err := root.Lstat(filepath.FromSlash(dirRel))
	if errors.Is(err, os.ErrNotExist) {
		writePart(labelPrefix + ":absent")
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, labelPrefix)
	}
	if !linfo.IsDir() {
		return fmt.Errorf("%w: %w: %s is not a directory", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
	}

	writePart(labelPrefix + ":dir")
	writePart(strconv.FormatUint(uint64(driftModeBits(linfo.Mode())), 8))

	entriesCount := 0
	dirsVisited := 0
	var walk func(curRel string, depth int) error
	walk = func(curRel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return wrapDriftContextError(err)
		}
		if depth > limits.maxDepth {
			return fmt.Errorf("%w: %w: git security surface depth exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDepth)
		}
		if dirsVisited >= limits.maxDirs {
			return fmt.Errorf("%w: %w: git security surface directory count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDirs)
		}
		dirsVisited++

		dirHandle, err := openDriftDir(root, curRel)
		if err != nil {
			return fmt.Errorf("%w: %w: cannot open %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
		}
		var entries []os.DirEntry
		for {
			if err := ctx.Err(); err != nil {
				_ = dirHandle.Close()
				return wrapDriftContextError(err)
			}
			batch, readErr := dirHandle.ReadDir(128)
			entries = append(entries, batch...)
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				_ = dirHandle.Close()
				return fmt.Errorf("%w: %w: cannot read %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
			}
		}
		if err := dirHandle.Close(); err != nil {
			return fmt.Errorf("%w: %w: close %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, labelPrefix)
		}
		slices.SortFunc(entries, func(a, b os.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})

		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return wrapDriftContextError(err)
			}
			entriesCount++
			if entriesCount > limits.maxEntries {
				return fmt.Errorf("%w: %w: git security surface entry count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxEntries)
			}
			rel := curRel + "/" + entry.Name()
			norm, err := normalizeWorkspaceRelPath(rel)
			if err != nil {
				return err
			}
			lstat, err := root.Lstat(filepath.FromSlash(norm))
			if err != nil {
				return fmt.Errorf("%w: %w: stat %s", ErrWorkspaceSnapshotInvalid, ErrWorkspaceGitFailed, redact.Clean(norm))
			}
			switch {
			case lstat.Mode()&os.ModeSymlink != 0:
				target, err := verifyAndReadSymlinkWithinRoot(root, norm)
				if err != nil {
					return err
				}
				writePart(labelPrefix + ":" + norm + ":symlink")
				writePart(strconv.FormatUint(uint64(driftModeBits(lstat.Mode())), 8))
				writePart(driftHMACHex(salt, []byte("symlink:"+target)))
			case lstat.IsDir():
				writePart(labelPrefix + ":" + norm + ":dir")
				writePart(strconv.FormatUint(uint64(driftModeBits(lstat.Mode())), 8))
				if err := walk(norm, depth+1); err != nil {
					return err
				}
			case lstat.Mode().IsRegular():
				digest, err := hashDriftRegularFile(ctx, root, norm, lstat, salt, limits, remainingBudget)
				if err != nil {
					return err
				}
				writePart(labelPrefix + ":" + norm + ":file")
				writePart(strconv.FormatUint(uint64(driftModeBits(lstat.Mode())), 8))
				writePart(strconv.FormatInt(lstat.Size(), 10))
				writePart(digest)
			default:
				writePart(labelPrefix + ":" + norm + ":other")
				writePart(strconv.FormatUint(uint64(lstat.Mode()), 8))
			}
		}
		return nil
	}

	return walk(dirRel, 0)
}

func walkWorkspaceTree(
	ctx context.Context,
	root *os.Root,
	skipTopGit bool,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
	indexEntries map[string]gitIndexEntry,
) ([]collectedDriftEntry, error) {
	type subdir struct {
		rel   string
		depth int
	}

	var collected []collectedDriftEntry
	dirsVisited := 0

	var walk func(dirRel string, depth int) error
	walk = func(dirRel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return wrapDriftContextError(err)
		}
		if depth > limits.maxDepth {
			return fmt.Errorf("%w: %w: directory depth exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDepth)
		}
		if dirsVisited >= limits.maxDirs {
			return fmt.Errorf("%w: %w: directory count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxDirs)
		}
		dirsVisited++

		dirHandle, err := openDriftDir(root, dirRel)
		if err != nil {
			return fmt.Errorf("%w: cannot read workspace directory", ErrWorkspaceSnapshotInvalid)
		}

		var entries []os.DirEntry
		for {
			if err := ctx.Err(); err != nil {
				_ = dirHandle.Close()
				return wrapDriftContextError(err)
			}
			batch, readErr := dirHandle.ReadDir(128)
			entries = append(entries, batch...)
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				_ = dirHandle.Close()
				return fmt.Errorf("%w: cannot list workspace directory", ErrWorkspaceSnapshotInvalid)
			}
		}
		if err := dirHandle.Close(); err != nil {
			return fmt.Errorf("%w: close workspace directory", ErrWorkspaceSnapshotInvalid)
		}

		slices.SortFunc(entries, func(a, b os.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})

		var subdirs []subdir
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return wrapDriftContextError(err)
			}
			name := entry.Name()
			if skipTopGit && dirRel == "." && name == ".git" {
				continue
			}
			rel := name
			if dirRel != "." {
				rel = dirRel + "/" + name
			}
			norm, err := normalizeWorkspaceRelPath(rel)
			if err != nil {
				return err
			}

			// Always check symlinks before counting entry limits so an escaping
			// symlink can never be masked by a limit error.
			if entry.Type()&fs.ModeSymlink != 0 {
				target, err := verifyAndReadSymlinkWithinRoot(root, norm)
				if err != nil {
					return err
				}
				if len(collected) >= limits.maxEntries {
					return fmt.Errorf("%w: %w: entry count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxEntries)
				}
				linfo, lerr := root.Lstat(filepath.FromSlash(norm))
				if lerr != nil {
					return fmt.Errorf("%w: stat %s", ErrWorkspaceSnapshotInvalid, redact.Clean(norm))
				}
				var indexOID string
				if idx, ok := indexEntries[norm]; ok {
					indexOID = idx.oid
				}
				collected = append(collected, collectedDriftEntry{
					rawPath: norm,
					state: WorkspaceTreeFileState{
						Path:          redact.Clean(norm),
						Kind:          "symlink",
						Mode:          driftModeBits(linfo.Mode()),
						IndexOID:      indexOID,
						ContentSHA256: driftHMACHex(salt, []byte("symlink:"+target)),
					},
				})
				continue
			}

			if len(collected) >= limits.maxEntries {
				return fmt.Errorf("%w: %w: entry count exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxEntries)
			}

			if entry.IsDir() {
				linfo, lerr := root.Lstat(filepath.FromSlash(norm))
				if lerr != nil {
					return fmt.Errorf("%w: stat %s", ErrWorkspaceSnapshotInvalid, redact.Clean(norm))
				}
				// Fix 8: Record directory entries + full mode bits (including setuid/setgid/sticky).
				collected = append(collected, collectedDriftEntry{
					rawPath: norm,
					state: WorkspaceTreeFileState{
						Path: redact.Clean(norm),
						Kind: "dir",
						Mode: driftModeBits(linfo.Mode()),
					},
				})
				subdirs = append(subdirs, subdir{rel: norm, depth: depth + 1})
				continue
			}

			var indexOID string
			if idx, ok := indexEntries[norm]; ok {
				indexOID = idx.oid
			}
			state, err := inspectDriftPath(ctx, root, norm, indexOID, salt, limits, remainingBudget)
			if err != nil {
				return err
			}
			collected = append(collected, collectedDriftEntry{
				rawPath: norm,
				state:   state,
			})
		}

		for _, sub := range subdirs {
			if err := walk(sub.rel, sub.depth); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk(".", 0); err != nil {
		return nil, err
	}
	return collected, nil
}

func inspectDriftPath(
	ctx context.Context,
	root *os.Root,
	normPath, indexOID string,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
) (WorkspaceTreeFileState, error) {
	if err := ctx.Err(); err != nil {
		return WorkspaceTreeFileState{}, wrapDriftContextError(err)
	}
	state := WorkspaceTreeFileState{
		Path:     redact.Clean(normPath),
		IndexOID: indexOID,
	}

	nativeRel := filepath.FromSlash(normPath)
	linfo, err := root.Lstat(nativeRel)
	if errors.Is(err, os.ErrNotExist) {
		state.Deleted = true
		state.Kind = "deleted"
		return state, nil
	}
	if err != nil {
		if pathEscapesViaParentSymlink(root, normPath) {
			return WorkspaceTreeFileState{}, fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
		}
		return WorkspaceTreeFileState{}, fmt.Errorf("%w: stat %s", ErrWorkspaceSnapshotInvalid, redact.Clean(normPath))
	}

	switch {
	case linfo.Mode()&os.ModeSymlink != 0:
		target, err := verifyAndReadSymlinkWithinRoot(root, normPath)
		if err != nil {
			return WorkspaceTreeFileState{}, err
		}
		state.Kind = "symlink"
		state.Mode = driftModeBits(linfo.Mode())
		state.ContentSHA256 = driftHMACHex(salt, []byte("symlink:"+target))
		return state, nil

	case linfo.IsDir():
		state.Kind = "dir"
		state.Mode = driftModeBits(linfo.Mode())
		return state, nil

	case linfo.Mode().IsRegular():
		state.Kind = "file"
		state.Size = linfo.Size()
		state.Mode = driftModeBits(linfo.Mode())
		digest, err := hashDriftRegularFile(ctx, root, normPath, linfo, salt, limits, remainingBudget)
		if err != nil {
			return WorkspaceTreeFileState{}, err
		}
		state.ContentSHA256 = digest
		return state, nil

	default:
		// Never open FIFOs, sockets, or device nodes.
		state.Kind = "other"
		state.Mode = uint32(linfo.Mode())
		state.ContentSHA256 = driftHMACHex(salt, []byte("special:"+linfo.Mode().String()))
		return state, nil
	}
}

// hashDriftRegularFile stream-hashes the ENTIRE regular file with HMAC-SHA256
// keyed by salt, bounded by limits.maxFileBytes, *remainingBudget, and ctx.
// Exceeding any limit fails closed with ErrWorkspaceSnapshotLimitExceeded.
func hashDriftRegularFile(
	ctx context.Context,
	root *os.Root,
	normPath string,
	linfo os.FileInfo,
	salt []byte,
	limits workspaceDriftLimits,
	remainingBudget *int64,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", wrapDriftContextError(err)
	}
	if linfo.Size() > limits.maxFileBytes {
		return "", fmt.Errorf("%w: %w: file %s exceeds max file size %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, redact.Clean(normPath), limits.maxFileBytes)
	}
	if linfo.Size() > *remainingBudget {
		return "", fmt.Errorf("%w: %w: workspace total hashed bytes exceeded %d", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, limits.maxTotalBytes)
	}

	capBytes := min(limits.maxFileBytes, *remainingBudget)
	f, err := openDriftRegular(root, normPath)
	if err != nil {
		if pathEscapesViaParentSymlink(root, normPath) {
			return "", fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
		}
		return "", fmt.Errorf("%w: open %s", ErrWorkspaceSnapshotInvalid, redact.Clean(normPath))
	}
	defer f.Close()

	mac := hmac.New(sha256.New, salt)
	buf := make([]byte, 32*1024)
	var totalRead int64
	for {
		if err := ctx.Err(); err != nil {
			return "", wrapDriftContextError(err)
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			totalRead += int64(n)
			if totalRead > capBytes {
				return "", fmt.Errorf("%w: %w: file %s exceeded hashing byte limit", ErrWorkspaceSnapshotInvalid, ErrWorkspaceSnapshotLimitExceeded, redact.Clean(normPath))
			}
			_, _ = mac.Write(buf[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return "", fmt.Errorf("%w: read %s", ErrWorkspaceSnapshotInvalid, redact.Clean(normPath))
		}
	}

	*remainingBudget -= totalRead
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func openDriftRegular(root *os.Root, normPath string) (*os.File, error) {
	f, err := root.OpenFile(filepath.FromSlash(normPath), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("not a regular file")
	}
	return f, nil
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

// verifyAndReadSymlinkWithinRoot reads the symlink target and fails closed with
// ErrWorkspaceSymlinkEscape if the link target is absolute, traverses above the
// workspace root, contains backslashes or NULs, loops, or resolves outside root.
func verifyAndReadSymlinkWithinRoot(root *os.Root, normPath string) (string, error) {
	nativeRel := filepath.FromSlash(normPath)
	target, err := root.Readlink(nativeRel)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
	}
	if target == "" || strings.ContainsAny(target, "\x00\\") || filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return "", fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
	}
	resolved := path.Join(path.Dir(normPath), filepath.ToSlash(target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return "", fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
	}
	if _, err := root.Stat(nativeRel); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrWorkspaceSymlinkEscape, redact.Clean(normPath))
	}
	return target, nil
}

// pathEscapesViaParentSymlink checks whether any ancestor component of normPath
// is a symlink pointing outside root.
func pathEscapesViaParentSymlink(root *os.Root, normPath string) bool {
	parts := strings.Split(normPath, "/")
	cur := ""
	for i := 0; i < len(parts)-1; i++ {
		if cur == "" {
			cur = parts[i]
		} else {
			cur += "/" + parts[i]
		}
		info, err := root.Lstat(filepath.FromSlash(cur))
		if err != nil {
			return true
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if _, serr := verifyAndReadSymlinkWithinRoot(root, cur); serr != nil {
				return true
			}
		}
	}
	return false
}

// normalizeWorkspaceRelPath validates and normalizes a workspace-relative POSIX
// path. Traversal segments, absolute paths, backslashes, NUL bytes, and control
// characters are refused.
func normalizeWorkspaceRelPath(raw string) (string, error) {
	p := strings.TrimSuffix(raw, "/")
	if p == "" || !utf8.ValidString(p) || len(p) > workspaceDriftMaxPathLen || strings.ContainsAny(p, "\\\x00") {
		return "", fmt.Errorf("%w: invalid workspace path", ErrWorkspaceSnapshotInvalid)
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: workspace path contains control character", ErrWorkspaceSnapshotInvalid)
		}
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("%w: absolute path outside workspace root", ErrWorkspaceSymlinkEscape)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal outside workspace root", ErrWorkspaceSymlinkEscape)
		}
		if seg == "" || seg == "." {
			return "", fmt.Errorf("%w: non-canonical workspace path", ErrWorkspaceSnapshotInvalid)
		}
	}
	clean := path.Clean(p)
	if clean != p || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: non-canonical workspace path", ErrWorkspaceSymlinkEscape)
	}
	return clean, nil
}

func computeSnapshotDigest(snap *WorkspaceTreeSnapshot, rawPaths []string, salt []byte) string {
	mac := hmac.New(sha256.New, salt)
	writePart := func(s string) {
		_, _ = mac.Write([]byte(strconv.Itoa(len(s))))
		_, _ = mac.Write([]byte{':'})
		_, _ = mac.Write([]byte(s))
		_, _ = mac.Write([]byte{'\n'})
	}
	writePart("olivares.workspace_tree_snapshot.v2")
	writePart(strconv.Itoa(snap.Version))
	writePart(snap.Coverage)
	writePart(snap.HashSalt)
	writePart(snap.WorkspaceDir)
	writePart(snap.WorkspaceDirHMAC)
	if snap.IsGitRepo {
		writePart("git")
	} else {
		writePart("plain")
	}
	writePart(strconv.FormatBool(snap.HeadUnborn))
	writePart(snap.HeadCommit)
	writePart(snap.HeadBranch)
	writePart(snap.GitSecurityDigest)
	writePart(strconv.Itoa(snap.TotalFilesCount))

	for i, f := range snap.Files {
		rawPath := f.Path
		if i < len(rawPaths) && rawPaths[i] != "" {
			rawPath = rawPaths[i]
		}
		writePart("entry")
		writePart(rawPath)
		writePart(f.Status)
		writePart(f.OrigPath)
		writePart(f.Kind)
		writePart(f.ContentSHA256)
		writePart(f.HeadOID)
		writePart(f.IndexOID)
		writePart(strconv.FormatInt(f.Size, 10))
		writePart(strconv.FormatUint(uint64(f.Mode), 8))
		writePart(strconv.FormatBool(f.Deleted))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func driftModeBits(m fs.FileMode) uint32 {
	return uint32(m & workspaceDriftModeMask)
}

func generateDriftHashSalt() ([]byte, error) {
	salt := make([]byte, workspaceDriftSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return salt, nil
}

func driftHMACHex(salt, data []byte) string {
	mac := hmac.New(sha256.New, salt)
	_, _ = mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func indexSnapshotFiles(files []WorkspaceTreeFileState) map[string]WorkspaceTreeFileState {
	out := make(map[string]WorkspaceTreeFileState, len(files))
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		out[f.Path] = f
	}
	return out
}

func fileStateEqual(a, b WorkspaceTreeFileState) bool {
	return a.Path == b.Path &&
		a.Status == b.Status &&
		a.OrigPath == b.OrigPath &&
		a.ContentSHA256 == b.ContentSHA256 &&
		a.HeadOID == b.HeadOID &&
		a.IndexOID == b.IndexOID &&
		a.Size == b.Size &&
		a.Mode == b.Mode &&
		a.Deleted == b.Deleted &&
		a.Kind == b.Kind
}

func isValidDriftSnapshot(s *WorkspaceTreeSnapshot) bool {
	if s == nil {
		return false
	}
	// Fix 7: Require explicit Version == workspaceDriftSnapshotVersion (reject Version == 0).
	if s.Version != workspaceDriftSnapshotVersion {
		return false
	}
	// Fix 3: Require strictly full coverage; partial/truncated snapshots never validate.
	if s.Coverage != DriftCoverageFull {
		return false
	}
	// Fix 8: Require valid 256-bit per-snapshot HMAC salt.
	if !validDriftHexID(s.HashSalt, workspaceDriftSaltBytes*2) {
		return false
	}
	if s.WorkspaceDir == "" || !filepath.IsAbs(s.WorkspaceDir) || strings.ContainsRune(s.WorkspaceDir, 0) || !utf8.ValidString(s.WorkspaceDir) {
		return false
	}
	if !validDriftHexID(s.WorkspaceDirHMAC, 64) {
		return false
	}
	salt, err := hex.DecodeString(s.HashSalt)
	if err != nil || len(salt) != workspaceDriftSaltBytes {
		return false
	}
	if !hmac.Equal([]byte(s.WorkspaceDirHMAC), []byte(workspaceDirBindingHMAC(salt, s.WorkspaceDir))) {
		return false
	}
	if !validDriftHexID(s.Digest, 64) {
		return false
	}
	if s.IsGitRepo {
		if !validDriftHexID(s.GitSecurityDigest, 64) {
			return false
		}
		if s.HeadUnborn {
			if s.HeadCommit != "" {
				return false
			}
		} else if !validDriftHexID(s.HeadCommit, 40, 64) {
			return false
		}
	}
	return true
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

func cleanGitOID(oid string) string {
	if oid == "" || strings.Trim(oid, "0") == "" {
		return ""
	}
	if !validDriftHexID(oid, 40, 64) {
		return ""
	}
	return oid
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

type driftLimitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *driftLimitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		keep := min(len(p), b.limit-b.buf.Len())
		_, _ = b.buf.Write(p[:keep])
		if keep < len(p) {
			b.overflow = true
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	return len(p), nil
}
