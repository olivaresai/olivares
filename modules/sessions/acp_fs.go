// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// fs/write_text_file is how OpenCode writes an edit once the person (or the live
// policy) approved it through session/request_permission: the agent asks its CLIENT
// to write the file. The engine is not confined the way the child is, so this write
// may reach what the child itself may write in its session folder and not more: the
// folder jail of the governed file API (workspace_fs.go), minus what the child cannot
// change (the Git hooks and configuration, read-only folders, engine folders). The
// scope is decided at launch (newFileScope). A link in the path is judged by where it
// leads, before the file is opened and again on the open descriptor.
//
// A write refused or failed after the open removes the file and the folders it
// created. The removal is best effort: a racing swap of a folder for a link can leave
// an empty folder in a path the child cannot change, never content.
//
// Every fs/write_text_file request requires either a verified prior
// session/request_permission grant for that exact canonical path during the active turn
// or live authorization from DriverSessionConfig.Approve (deny-closed when neither is
// present), and emits a per-path audit event via DriverSessionConfig.OnFileWrite before
// writing to disk.
//
// An existing file gets its new content in one step, from a new file that takes its name
// (namedEntry.write). It is written in place in a write-without-delete folder, where a
// rename would break the rule, and where the session may write the file and not its folder.
// A path is compared as written on Linux filesystems.

// maxQueuedFileWrites bounds the writes waiting for the one that runs. The engine's
// memory holds each request until its turn, and the child sends them as fast as the
// pump reads.
const maxQueuedFileWrites = 16

var (
	errFileBusy      = errors.New("too many file writes are waiting")
	errSessionClosed = errors.New("the session is closed")
)

// fileScope is where the engine may write a file for one session's agent.
type fileScope struct {
	root string // the session folder
	// judged is the directory the session folder was when the launch judged it. Every
	// write is carried out in that directory, or refused: the folder's name is resolved
	// again for each write, and what it leads to by then may be another folder.
	judged fs.FileInfo
	allow  []string // the workspace's allowed subpaths; none means the whole folder
	denied []string // paths inside root the child cannot change
	// gitGuarded keeps every Git directory of the folder out of reach (gitControlPath): the
	// folder is one other people may write (resolvedWorkspace.shared).
	gitGuarded bool
	// inPlace keeps every write off rename: the folder is write-without-delete.
	inPlace bool

	// queue counts the writes running or waiting; mu lets one run at a time, so two
	// requests for one file do not interleave.
	queue chan struct{}
	mu    sync.Mutex
	// afterJudged runs between the look at the path and the open; a test swaps a
	// folder for a link there. Nil in production.
	afterJudged func()
	// stageReader, inPlaceFile and syncDir allow tests to inject mid-write and directory
	// fsync I/O failures directly on namedEntry and parent directory syncs. Nil in production.
	stageReader func([]byte) io.Reader
	inPlaceFile func(*os.File) contentFile
	syncDir     func(*os.File) error
	// guardOverwrite, when set, runs write, which replaces the file at entry, once nothing the
	// organization keeps stands there (Module.onEntries).
	guardOverwrite func(ctx context.Context, entry *namedEntry, write func(context.Context) error) error
}

// newFileScope is nil, which keeps every file request refused, when the session may
// not write its folder or the engine cannot reach it: a read-only session or
// workspace, a container whose folder is not the engine's path, a platform where the
// open file cannot be asked for its path.
func newFileScope(dir string, container bool, preset string, ws *resolvedWorkspace, policy *confine.Policy, mounts confine.Mounts) *fileScope {
	if !fileScopeSupported || dir == "" || container || preset == PresetReadOnly {
		return nil
	}
	scope := &fileScope{root: dir, queue: make(chan struct{}, maxQueuedFileWrites), denied: append([]string(nil), mounts.ReadOnly...)}
	if ws != nil {
		if ws.mountMode == mountRO {
			return nil
		}
		scope.allow = append([]string(nil), ws.allowSubpaths...)
		scope.denied = append(scope.denied, ws.readOnlyFolders...)
		scope.gitGuarded = ws.shared()
		scope.inPlace = ws.mountMode == mountNoDelete
	}
	if policy != nil {
		scope.denied = append(scope.denied, policy.Protect...)
	}
	// The registered folder as the launch holds it; any other session folder as it is now.
	var err error
	if ws != nil && ws.root != nil && dir == ws.rootReal {
		scope.judged, err = ws.root.Stat(".")
	} else {
		scope.judged, err = os.Stat(dir)
	}
	if err != nil {
		return nil // no folder to write: the session's tool writes nothing through the engine
	}
	return scope
}

// attachFileScopeHoldGuard wires legal-hold and folder-retention checks under the store's
// disposition barrier onto scope, so overwriting an existing file through ACP fs/write_text_file
// refuses before any byte is truncated whenever a legal hold covers the session, its folder
// or an overlapping registered folder. Creating a new file destroys nothing and stays allowed.
func (m *Module) attachFileScopeHoldGuard(scope *fileScope, tenant model.TenantID, runRef string, ws *resolvedWorkspace) {
	if scope == nil || m == nil {
		return
	}
	var own *resolvedWorkspace
	if ws != nil {
		// The launch closes its handle before the session ends: the registered path is opened.
		own = &resolvedWorkspace{ref: ws.ref, rootReal: ws.rootReal, retentionDays: ws.retentionDays}
	}
	session := func(ctx context.Context) error {
		if runRef == "" {
			return nil
		}
		return m.guardRunOrSessionHold(ctx, tenant, runRef, "the session's files",
			"this session is under a legal hold; existing files cannot be overwritten until the hold is released")
	}
	scope.guardOverwrite = func(ctx context.Context, entry *namedEntry, write func(context.Context) error) error {
		entries := []*namedEntry{entry}
		return m.onEntries(ctx, tenant, "acp-write", own, session, entries, func(ctx context.Context) error {
			return m.whileTaken(ctx, tenant, own, entries, func() error { return write(ctx) })
		})
	}
}

// fileRefusal is a request the scope understood and will not carry out.
type fileRefusal string

func (e fileRefusal) Error() string { return string(e) }

// writeFile replaces the content of the file at the absolute path, creating it and
// its folders when they are missing. live runs once the write holds its turn and is
// the last word on whether the session may still write.
func (f *fileScope) writeFile(path, content string, live func() error) error {
	return f.writeFileExpected(path, "", content, live)
}

// writeFileExpected writes content to path and, when expectedCanonical is non-empty,
// requires the resolved and opened file descriptor path to match expectedCanonical
// before truncating or writing, blocking intra-workspace symlink-swap TOCTOU races.
func (f *fileScope) writeFileExpected(path, expectedCanonical, content string, live func() error) error {
	select {
	case f.queue <- struct{}{}:
		defer func() { <-f.queue }()
	default:
		return errFileBusy
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if live != nil {
		if err := live(); err != nil {
			return err
		}
	}
	rootReal, rel, err := f.target(path)
	if err != nil {
		return err
	}
	wantCanonical := filepath.Join(rootReal, rel)
	if expectedCanonical != "" {
		if wantCanonical != expectedCanonical {
			return fileRefusal("the path no longer matches the approved target")
		}
		wantCanonical = expectedCanonical
	}
	if f.afterJudged != nil {
		f.afterJudged()
	}
	root, err := os.OpenRoot(rootReal)
	if err != nil {
		return err
	}
	defer root.Close()
	// The directory opened is the one the launch judged, or nothing is written.
	if now, err := root.Stat("."); err != nil || !os.SameFile(f.judged, now) {
		return fileRefusal("the session's folder is no longer the folder the session was started in")
	}

	// The file's folder, made when it is missing, following no link: the write is done in
	// this open directory (workspace_entry.go).
	dir, made, err := openDirBelow(root, filepath.Dir(rel), true)
	done := false
	defer func() {
		if !done {
			for _, dir := range made {
				_ = root.Remove(dir)
			}
		}
	}()
	if errors.Is(err, errTraversal) {
		return fileRefusal("the path is outside the session folder or runs through a symbolic link")
	}
	if err != nil {
		return asRefusal(err)
	}
	entry := &namedEntry{
		root:        root,
		dir:         dir,
		dirAbs:      filepath.Dir(wantCanonical),
		base:        filepath.Base(rel),
		abs:         wantCanonical,
		name:        rel,
		stageReader: f.stageReader,
		inPlaceFile: f.inPlaceFile,
	}
	defer entry.close()
	entry.noRename = f.inPlace || f.judge(rootReal, filepath.Join(entry.dirAbs, asideName())) != nil
	if dirIs(dir, entry.dirAbs) != nil {
		return fileRefusal("the opened folder does not match the approved path")
	}
	if err := f.judge(rootReal, wantCanonical); err != nil {
		return err
	}
	// A new file destroys nothing, so nothing is asked; what stands at a taken name is judged.
	err = entry.look()
	taken := entry.exists
	if err == nil && !taken {
		if err = entry.write([]byte(content), true); nameTaken(err) {
			taken, err = true, entry.look()
		}
	}
	if err == nil && taken {
		if entry.exists && !entry.isRegular() {
			return fileRefusal("the path is not a regular file")
		}
		replace := func(context.Context) error { return entry.write([]byte(content), false) }
		if f.guardOverwrite != nil {
			err = f.guardOverwrite(context.Background(), entry, replace)
		} else {
			entry.rule = recordsRule{judged: true} // a scope with no organization behind it
			err = replace(context.Background())
		}
	}
	if err == nil {
		done = true
		err = f.syncWrittenDirs(dir, root, made)
	}
	var refused *runErr
	var changed *versionErr
	switch {
	case err == nil:
		return nil
	case errors.As(err, new(*codedRunErr)):
		return err // a hold's or a retention period's own answer
	case errors.As(err, &refused):
		return fileRefusal(refused.msg)
	case errors.As(err, &changed):
		return fileRefusal(changed.msg)
	}
	return asRefusal(err)
}

func openDirForSync(root *os.Root, rel string) (*os.File, error) {
	rel = filepath.Clean(rel)
	if rel == "." {
		return root.OpenFile(".", syscall.O_RDONLY|syscall.O_DIRECTORY, 0)
	}
	dir, _, err := openDirBelow(root, rel, false)
	return dir, err
}

func (f *fileScope) syncFile(d *os.File) error {
	if f.syncDir != nil {
		return f.syncDir(d)
	}
	return d.Sync()
}

func (f *fileScope) syncWrittenDirs(dir *os.File, root *os.Root, made []string) error {
	if err := f.syncFile(dir); err != nil {
		return err
	}
	for _, created := range made {
		parent, err := openDirForSync(root, filepath.Dir(created))
		if err != nil {
			return err
		}
		syncErr := f.syncFile(parent)
		closeErr := parent.Close()
		if err := errors.Join(syncErr, closeErr); err != nil {
			return err
		}
	}
	return nil
}

// target judges the path the agent named and returns the session folder and the
// file's path below it, links resolved.
func (f *fileScope) target(path string) (rootReal, rel string, err error) {
	if !filepath.IsAbs(path) || strings.IndexByte(path, 0) >= 0 {
		return "", "", fileRefusal("the path must be absolute")
	}
	// Stricter than the jail: Clean would fold "link/.." where the kernel follows the link.
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if part == ".." {
			return "", "", fileRefusal("the path must not contain ..")
		}
	}
	if rootReal, err = filepath.EvalSymlinks(f.root); err != nil {
		return "", "", err
	}
	rel, ok := relativeTo(path, f.root, rootReal)
	if !ok {
		return "", "", fileRefusal("the path is outside the session folder")
	}
	abs, err := resolveWithin(rootReal, rel, false)
	if errors.Is(err, errTraversal) {
		return "", "", fileRefusal("the path is outside the session folder or runs through a file")
	}
	if err != nil {
		return "", "", err
	}
	// From here on only the real path is used: a link in the path the agent named is
	// judged by where it leads, and the file is opened where it leads.
	realPath := realTarget(abs)
	if err := f.judge(rootReal, realPath); err != nil {
		return "", "", err
	}
	// Whatever link is left at the end of a resolved path leads nowhere.
	if info, err := os.Lstat(realPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", "", fileRefusal("the path is a link that leads nowhere")
	}
	if rel, err = filepath.Rel(rootReal, realPath); err != nil {
		return "", "", err
	}
	return rootReal, rel, nil
}

// judge refuses a real path the session may not write.
func (f *fileScope) judge(rootReal, resolved string) error {
	switch {
	case !within(rootReal, resolved):
		return fileRefusal("the path is outside the session folder")
	case resolved == rootReal:
		return fileRefusal("the path names the session folder itself")
	case !underAllowedSubpath(rootReal, f.allow, resolved):
		return fileRefusal("the path is outside the workspace's allowed folders")
	case f.protected(resolved):
		return fileRefusal("the path is read-only in this session")
	case f.gitGuarded && gitControlPath(rootReal, resolved):
		return fileRefusal("the path is in a Git directory of a folder other people work in, which a session does not change through file requests")
	}
	return nil
}

// asRefusal makes a request the filesystem cannot take (a directory where a file is
// named, a file where a folder is, a link that leaves the folder) a refusal; any
// other failure stays the engine's.
func asRefusal(err error) error {
	switch {
	case errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ELOOP),
		errors.Is(err, syscall.ENAMETOOLONG):
		return fileRefusal("the path cannot be written as a file")
	// os.Root does not export its escape error.
	case strings.Contains(err.Error(), "path escapes from parent"):
		return fileRefusal("the path is outside the session folder")
	}
	return err
}

// protected reports whether the real path is one the child cannot change. A denied
// path that does not exist yet is judged by its deepest existing ancestor.
func (f *fileScope) protected(resolved string) bool {
	for _, denied := range f.denied {
		if filepath.IsAbs(denied) && within(realTarget(denied), resolved) {
			return true
		}
	}
	return false
}

// relativeTo is path below the first root that holds it (the session folder as
// given, or with its links resolved), as a path relative to that root.
func relativeTo(path string, roots ...string) (string, bool) {
	path = filepath.Clean(path)
	for _, root := range roots {
		if rel, err := filepath.Rel(root, path); err == nil && rel != "." && within(".", rel) {
			return rel, true
		}
	}
	return "", false
}

// realTarget is abs with the links of its existing ancestors resolved, so a folder
// that is a link into a protected path is judged by where it leads.
func realTarget(abs string) string {
	tail := ""
	for p := abs; ; p = filepath.Dir(p) {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(resolved, tail)
		}
		if filepath.Dir(p) == p {
			return abs
		}
		tail = filepath.Join(filepath.Base(p), tail)
	}
}

// ACPFileWriteAudit describes one ACP fs/write_text_file attempt for the per-path audit log.
// It never carries file content.
type ACPFileWriteAudit struct {
	ConversationID string
	TurnID         string
	Path           string
	Outcome        string // "allowed", "refused", or "failed"
	Reason         string
	ViaPriorGrant  bool
	Bytes          int
}

// recordApprovedWritePaths records canonical paths approved via session/request_permission
// for the active turn so a subsequent fs/write_text_file for one of those paths is verified.
// When singleUse is true (e.g. an allow_once grant), the entry is consumed on first use.
func (s *acpSession) recordApprovedWritePaths(turn string, singleUse bool, groups ...[]string) {
	if turn == "" || s.cfg.files == nil {
		return
	}
	var canonical []string
	for _, group := range groups {
		for _, p := range group {
			// The path is the one that was approved, as given: a name with a space at
			// either end is that name, never the one without it (cleanRel).
			if p == "" {
				continue
			}
			if !filepath.IsAbs(p) && s.cfg.files.root != "" {
				p = filepath.Join(s.cfg.files.root, p)
			}
			if rootReal, rel, err := s.cfg.files.target(p); err == nil {
				canonical = append(canonical, filepath.Join(rootReal, rel))
			}
		}
	}
	if len(canonical) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.promptID != turn || s.cancelledTurn == turn {
		return
	}
	if s.approvedWriteTurn != turn || s.approvedWritePaths == nil {
		s.approvedWriteTurn = turn
		s.approvedWritePaths = make(map[string]bool, len(canonical))
	}
	for _, path := range canonical {
		if len(s.approvedWritePaths) >= maxACPToolFacts {
			break
		}
		if existingSingleUse, ok := s.approvedWritePaths[path]; ok && !existingSingleUse {
			continue
		}
		s.approvedWritePaths[path] = singleUse
	}
}

func (s *acpSession) consumeApprovedWritePath(turn, canonical string) bool {
	if turn == "" || canonical == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.promptID != turn || s.cancelledTurn == turn || s.approvedWriteTurn != turn {
		return false
	}
	singleUse, ok := s.approvedWritePaths[canonical]
	if !ok {
		return false
	}
	if singleUse {
		delete(s.approvedWritePaths, canonical)
	}
	return true
}

type acpWriteTextFileParams struct {
	SessionID string  `json:"sessionId"`
	Path      string  `json:"path"`
	Content   *string `json:"content"`
}

// writeTextFile answers one fs/write_text_file, with an empty result or a protocol
// error. It runs off the pump. It sends nothing when the session is gone, since the
// connection is too.
func (s *acpSession) writeTextFile(id json.RawMessage, raw json.RawMessage) {
	ctx := context.Background()
	refuse := func(code int, log, msg string) {
		s.warn("sessions: a provider file write "+log, "run_ref", s.cfg.RunRef)
		if err := s.conn.respondError(ctx, id, code, msg); err != nil && !errors.Is(err, errRPCClosed) {
			s.warn("sessions: could not answer a provider file write", "run_ref", s.cfg.RunRef, "cause", errorCause(err, "unavailable"))
		}
	}
	auditWrite := func(ev ACPFileWriteAudit) error {
		if s.cfg.OnFileWrite == nil {
			return nil
		}
		return s.cfg.OnFileWrite(ctx, ev)
	}
	var params acpWriteTextFileParams
	if err := json.Unmarshal(raw, &params); err != nil || params.Content == nil {
		_ = auditWrite(ACPFileWriteAudit{Path: params.Path, Outcome: "refused", Reason: "malformed request"})
		refuse(acpErrInvalidParams, "could not be read and was refused", "the write request needs a sessionId, a path and content")
		return
	}
	session := s.ConversationID()
	if session == "" || params.SessionID != session {
		_ = auditWrite(ACPFileWriteAudit{ConversationID: params.SessionID, Path: params.Path, Outcome: "refused", Reason: "foreign conversation"})
		refuse(acpErrInvalidParams, "named a foreign conversation and was refused", "the write names another conversation")
		return
	}
	s.mu.Lock()
	turn, closed := s.promptID, s.closed
	canceling := turn != "" && s.cancelledTurn == turn
	s.mu.Unlock()
	if closed {
		return
	}
	if turn == "" || canceling {
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: params.Path, Outcome: "refused", Reason: "no live turn"})
		refuse(acpErrInvalidParams, "was refused: the session has no live turn to write for", "the session has no live turn to write for")
		return
	}
	if s.cfg.AuthorityCheck != nil && s.cfg.AuthorityCheck(ctx) != nil {
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: params.Path, Outcome: "refused", Reason: "launch authority lost"})
		refuse(acpErrInvalidParams, "was refused: this session no longer holds its launch authority", "this session no longer holds its launch authority")
		return
	}
	rootReal, rel, err := s.cfg.files.target(params.Path)
	if err != nil {
		var refusal fileRefusal
		if errors.As(err, &refusal) {
			_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: params.Path, Outcome: "refused", Reason: string(refusal)})
			refuse(acpErrInvalidParams, "was refused: "+string(refusal), string(refusal))
			return
		}
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: params.Path, Outcome: "failed", Reason: fileFailure(err)})
		refuse(acpErrInternal, "failed ("+fileFailure(err)+")", "the file could not be written")
		return
	}
	canonical := filepath.Join(rootReal, rel)
	viaPrior := s.consumeApprovedWritePath(turn, canonical)
	if !viaPrior {
		if s.cfg.Approve == nil {
			_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: rel, Outcome: "refused", Reason: "file write requires approval"})
			refuse(acpErrInvalidParams, "was refused: file write requires prior approval", "the file write was not approved")
			return
		}
		deadline := s.cfg.ApprovalDeadline
		if deadline <= 0 {
			deadline = defaultDriverApprovalDeadline
		}
		actx, cancel := context.WithTimeout(ctx, deadline)
		dec, aerr := s.cfg.Approve(actx, ProviderApprovalRequest{
			Driver:             s.driver,
			RunRef:             s.cfg.RunRef,
			ProfileRef:         s.cfg.ProfileRef,
			ConversationID:     session,
			TurnID:             turn,
			Method:             acpReqWriteTextFile,
			Kind:               acpKindToolCallPermission,
			ToolKind:           "edit",
			Requested:          []string{acpPermissionAllowOnce},
			FilePaths:          []string{canonical},
			EffectiveFilePaths: []string{canonical},
			FactsComplete:      true,
		})
		timedOut := actx.Err() != nil
		cancel()
		if aerr != nil || timedOut || !dec.Allow {
			reason := "file write was not approved"
			if aerr != nil {
				reason = "approval authority failed"
			} else if timedOut {
				reason = "approval timed out"
			}
			_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: rel, Outcome: "refused", Reason: reason})
			refuse(acpErrInvalidParams, "was refused: "+reason, "the file write was not approved")
			return
		}
	}
	// The write has the last look just before it runs, behind the writes ahead of it.
	live := func() error {
		s.mu.Lock()
		curTurn, curClosed := s.promptID, s.closed
		curCanceling := curTurn != "" && s.cancelledTurn == curTurn
		s.mu.Unlock()
		switch {
		case curClosed:
			return errSessionClosed
		case curTurn == "" || curTurn != turn || curCanceling:
			return fileRefusal("the session has no live turn to write for")
		case s.cfg.AuthorityCheck != nil && s.cfg.AuthorityCheck(ctx) != nil:
			return fileRefusal("this session no longer holds its launch authority")
		}
		return nil
	}
	if err := live(); err != nil {
		if errors.Is(err, errSessionClosed) {
			return
		}
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: rel, Outcome: "refused", Reason: err.Error(), ViaPriorGrant: viaPrior})
		refuse(acpErrInvalidParams, "was refused: "+err.Error(), err.Error())
		return
	}
	// Audit before mutating disk: an unaudited write is refused fail-closed.
	if err := auditWrite(ACPFileWriteAudit{
		ConversationID: session,
		TurnID:         turn,
		Path:           rel,
		Outcome:        "allowed",
		ViaPriorGrant:  viaPrior,
		Bytes:          len(*params.Content),
	}); err != nil {
		refuse(acpErrInternal, "could not be audited and was refused", "the file write could not be audited")
		return
	}
	err = s.cfg.files.writeFileExpected(canonical, canonical, *params.Content, live)
	var refusal fileRefusal
	switch {
	case errors.Is(err, errSessionClosed):
	case errors.As(err, &refusal):
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: rel, Outcome: "refused", Reason: string(refusal), ViaPriorGrant: viaPrior})
		refuse(acpErrInvalidParams, "was refused: "+string(refusal), string(refusal))
	case isLegalHoldErr(err):
		refuse(acpErrInvalidParams, "was refused: legal hold", "this folder or session is under a legal hold; existing files cannot be overwritten")
	case isRetentionErr(err):
		refuse(acpErrInvalidParams, "was refused: retention period", "this folder has an active retention period; existing files cannot be overwritten")
	case isLegalHoldUnavailableErr(err):
		refuse(acpErrInternal, "was refused: legal-hold check unavailable", "legal-hold check unavailable; the file was not changed")
	case err != nil:
		_ = auditWrite(ACPFileWriteAudit{ConversationID: session, TurnID: turn, Path: rel, Outcome: "failed", Reason: fileFailure(err), ViaPriorGrant: viaPrior})
		refuse(acpErrInternal, "failed ("+fileFailure(err)+")", "the file could not be written")
	default:
		if err := s.conn.respond(ctx, id, struct{}{}); err != nil && !errors.Is(err, errRPCClosed) {
			s.warn("sessions: could not answer a provider file write", "run_ref", s.cfg.RunRef, "cause", errorCause(err, "unavailable"))
		}
	}
}

// fileFailure names why a write failed, without the path or any text of the file.
func fileFailure(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}
	if errors.Is(err, errFileBusy) {
		return "busy"
	}
	return "unavailable"
}

const maxReadTextFileBytes = 4 << 20

// readScope is where the engine may read a text file for one session's ACP agent.
// Unlike fileScope, it stays available in read-only sessions and read-only workspaces,
// while enforcing the exact workspace root, allowed subpaths and engine-protected paths.
type readScope struct {
	root   string
	judged fs.FileInfo
	allow  []string
	denied []string
	queue  chan struct{}
}

func newReadScope(dir string, container bool, ws *resolvedWorkspace, policy *confine.Policy) *readScope {
	if !fileScopeSupported || dir == "" || container {
		return nil
	}
	scope := &readScope{root: dir, queue: make(chan struct{}, maxQueuedFileWrites)}
	if ws != nil {
		scope.allow = append([]string(nil), ws.allowSubpaths...)
	}
	if policy != nil {
		scope.denied = append(scope.denied, policy.Protect...)
	}
	var err error
	if ws != nil && ws.root != nil && dir == ws.rootReal {
		scope.judged, err = ws.root.Stat(".")
	} else {
		scope.judged, err = os.Stat(dir)
	}
	if err != nil {
		return nil
	}
	return scope
}

func (r *readScope) protected(targetReal string) bool {
	for _, denied := range r.denied {
		if filepath.IsAbs(denied) && within(realTarget(denied), targetReal) {
			return true
		}
	}
	return false
}

func (r *readScope) judge(rootReal, targetReal string) error {
	switch {
	case !within(rootReal, targetReal):
		return fileRefusal("the path is outside the session folder")
	case targetReal == rootReal:
		return fileRefusal("the path names the session folder itself")
	case !underAllowedSubpath(rootReal, r.allow, targetReal):
		return fileRefusal("the path is outside the workspace's allowed folders")
	case r.protected(targetReal):
		return fileRefusal("the path is not readable in this session")
	}
	return nil
}

func (r *readScope) target(path string) (rootReal, rel string, err error) {
	if !filepath.IsAbs(path) || strings.IndexByte(path, 0) >= 0 {
		return "", "", fileRefusal("the path must be absolute")
	}
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if part == ".." {
			return "", "", fileRefusal("the path must not contain ..")
		}
	}
	if rootReal, err = filepath.EvalSymlinks(r.root); err != nil {
		return "", "", err
	}
	rel, ok := relativeTo(path, r.root, rootReal)
	if !ok {
		return "", "", fileRefusal("the path is outside the session folder")
	}
	abs, err := resolveWithin(rootReal, rel, false)
	if errors.Is(err, errTraversal) {
		return "", "", fileRefusal("the path is outside the session folder or runs through a file")
	}
	if err != nil {
		return "", "", err
	}
	targetReal := realTarget(abs)
	if err := r.judge(rootReal, targetReal); err != nil {
		return "", "", err
	}
	if info, err := os.Lstat(targetReal); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", "", fileRefusal("the path is a link that leads nowhere")
	}
	if rel, err = filepath.Rel(rootReal, targetReal); err != nil {
		return "", "", err
	}
	return rootReal, rel, nil
}

func (r *readScope) readFile(path string, line, limit *int, live func() error) (string, error) {
	select {
	case r.queue <- struct{}{}:
		defer func() { <-r.queue }()
	default:
		return "", errFileBusy
	}
	if live != nil {
		if err := live(); err != nil {
			return "", err
		}
	}
	rootReal, rel, err := r.target(path)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(rootReal)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if now, err := root.Stat("."); err != nil || !os.SameFile(r.judged, now) {
		return "", fileRefusal("the session's folder is no longer the folder the session was started in")
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fileRefusal("the file does not exist")
		}
		return "", asRefusal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fileRefusal("the path is not a regular file")
	}
	if fsName, isKernel, _ := fileKernelVirtualFS(file); isKernel {
		return "", fileRefusal("the file lies on a kernel virtual or device filesystem (" + fsName + ")")
	}
	if info.Size() > maxReadTextFileBytes {
		return "", fileRefusal("the file exceeds the maximum readable size")
	}
	opened, err := openedPath(file)
	if err == nil {
		err = r.judge(rootReal, opened)
	}
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxReadTextFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxReadTextFileBytes {
		return "", fileRefusal("the file exceeds the maximum readable size")
	}
	return sliceACPTextLines(string(raw), line, limit)
}

func sliceACPTextLines(content string, line, limit *int) (string, error) {
	if line != nil && *line < 1 {
		return "", fileRefusal("the requested line must be at least 1")
	}
	if limit != nil && *limit < 0 {
		return "", fileRefusal("the requested line limit must not be negative")
	}
	if line == nil && limit == nil {
		return content, nil
	}
	lines := strings.Split(content, "\n")
	start := 0
	if line != nil {
		start = *line - 1
	}
	if start >= len(lines) {
		return "", fileRefusal("the requested line is past the end of the file")
	}
	end := len(lines)
	if limit != nil && *limit < end-start {
		end = start + *limit
	}
	return strings.Join(lines[start:end], "\n"), nil
}

type acpReadTextFileParams struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Line      *int   `json:"line,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
}

type acpReadTextFileResponse struct {
	Content string `json:"content"`
}

func (s *acpSession) readTextFile(id json.RawMessage, raw json.RawMessage) {
	ctx := context.Background()
	if !s.advertisesReadTextFile() {
		_ = s.conn.respondError(ctx, id, acpErrMethodNotSupported, "this client does not implement "+acpReqReadTextFile)
		return
	}
	refuse := func(code int, log, msg string) {
		s.warn("sessions: a provider file read "+log, "run_ref", s.cfg.RunRef)
		if err := s.conn.respondError(ctx, id, code, msg); err != nil && !errors.Is(err, errRPCClosed) {
			s.warn("sessions: could not answer a provider file read", "run_ref", s.cfg.RunRef, "cause", errorCause(err, "unavailable"))
		}
	}
	var params acpReadTextFileParams
	if err := json.Unmarshal(raw, &params); err != nil || params.Path == "" {
		refuse(acpErrInvalidParams, "could not be read and was refused", "the read request needs a sessionId and a path")
		return
	}
	if session := s.ConversationID(); session == "" || params.SessionID != session {
		refuse(acpErrInvalidParams, "named a foreign conversation and was refused", "the read names another conversation")
		return
	}
	live := func() error {
		s.mu.Lock()
		turn, closed := s.promptID, s.closed
		canceling := turn != "" && s.cancelledTurn == turn
		s.mu.Unlock()
		switch {
		case closed:
			return errSessionClosed
		case turn == "" || canceling:
			return fileRefusal("the session has no live turn to read for")
		case s.cfg.AuthorityCheck != nil && s.cfg.AuthorityCheck(ctx) != nil:
			return fileRefusal("this session no longer holds its launch authority")
		}
		return nil
	}
	content, err := s.cfg.reads.readFile(params.Path, params.Line, params.Limit, live)
	var refusal fileRefusal
	switch {
	case errors.Is(err, errSessionClosed):
	case errors.As(err, &refusal):
		refuse(acpErrInvalidParams, "was refused: "+string(refusal), string(refusal))
	case err != nil:
		refuse(acpErrInternal, "failed ("+fileFailure(err)+")", "the file could not be read")
	default:
		if err := s.conn.respond(ctx, id, acpReadTextFileResponse{Content: content}); err != nil && !errors.Is(err, errRPCClosed) {
			s.warn("sessions: could not answer a provider file read", "run_ref", s.cfg.RunRef, "cause", errorCause(err, "unavailable"))
		}
	}
}
