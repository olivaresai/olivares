// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

const (
	requestSecretTool = "olivares_request_secret"
	// secretRequestSpendWindow bounds approval consumption after a person submits a secret.
	secretRequestSpendWindow = 10 * time.Second
	// secretFileTTL bounds how long a delivery="file" 0400 tmpfs file stays readable before
	// automatic zero-overwrite and removal.
	secretFileTTL = 10 * time.Minute
)

type sessionRequestSecretArgs struct {
	Label       string `json:"label"`
	Reason      string `json:"reason"`
	Placeholder string `json:"placeholder,omitempty"`
	URL         string `json:"url,omitempty"`
	Delivery    string `json:"delivery,omitempty"`
}

// sessionSecretRequester is the engine side of the olivares_request_secret session MCP tool.
type sessionSecretRequester interface {
	requestSecret(ctx context.Context, w http.ResponseWriter, hold func(time.Duration) error, session auth.Principal, tenant model.TenantID, arguments json.RawMessage) error
}

type pendingSecretRequest struct {
	tenant     model.TenantID
	sessionRef string
	runRef     string
	label      string
	delivery   string
	secretRef  string
	secretName string
	filePath   string
	runBaseDir string
	fileRel    string
	sealed     bool
}

type secretRunKey struct {
	tenant model.TenantID
	runRef string
}

type deliveredSecretRecord struct {
	secretName string
	filePath   string
	runBaseDir string
	fileRel    string
}

// sessionSecretRequests coordinates interactive secret prompts from running sessions:
// opens a session-scoped approval card with SecretPrompt metadata, seals the submitted
// secret directly into the encrypted SecretStore (and optional 0400 ephemeral file) via
// Capture without ever storing or auditing the raw value in governance, and returns only
// the opaque one-use secret_ref (or file_path) to the session.
type sessionSecretRequests struct {
	approvals  *governance.EngineApprovals
	secrets    *auth.SecretStore
	beginCall  func(context.Context, auth.Principal) (context.Context, func(), error)
	beginWait  func(context.Context, auth.Principal, string, time.Time) (func(), error)
	launcher   func(context.Context, auth.Principal) (auth.Principal, error)
	runTempDir func(model.TenantID, string) string
	waitBudget time.Duration
	fileDir    string
	fileTTL    time.Duration
	log        *slog.Logger

	mu        sync.Mutex
	pending   map[string]*pendingSecretRequest
	delivered map[secretRunKey][]deliveredSecretRecord
}

func newSessionSecretRequests(e *engine) *sessionSecretRequests {
	if e == nil || e.engineApprovals == nil || e.secretStore == nil || e.sessionsMod == nil || e.sessionHooks == nil || e.sessionHooks.SessionCredentials == nil {
		return nil
	}
	return &sessionSecretRequests{
		approvals:  e.engineApprovals,
		secrets:    e.secretStore,
		beginCall:  e.sessionsMod.BeginSessionCall,
		beginWait:  e.sessionsMod.BeginApprovalWait,
		launcher:   e.sessionHooks.LauncherForRun,
		runTempDir: e.sessionsMod.LiveRunTempDir,
		waitBudget: managedMCPApprovalWait,
		fileTTL:    secretFileTTL,
		log:        e.log,
		pending:    make(map[string]*pendingSecretRequest),
		delivered:  make(map[secretRunKey][]deliveredSecretRecord),
	}
}

func (e *engine) sessionSecretRequester() sessionSecretRequester {
	if e == nil || e.secretRequests == nil {
		return nil
	}
	return e.secretRequests
}

// secretRequestTools lists olivares_request_secret to issued session credentials.
func (h *sessionMCPHandler) secretRequestTools() []mcpc.Tool {
	if h.secretRequester == nil || !h.issuedSessionOnly {
		return nil
	}
	return []mcpc.Tool{
		sessionTool(
			requestSecretTool,
			"Ask the person operating this session for one masked secret (API token, password, PIN, or pairing code) via a single-line card inline in the conversation. The submitted value is sealed directly into Olivares's encrypted SecretStore and never enters chat history, approvals, or logs. Returns only a one-use secret_ref (or an ephemeral 0400 file_path when delivery is \"file\"). Optional https url shows a sign-in or token setup link.",
			sessionRequestSecretArgs{},
			[]string{"label", "reason"},
			false,
		),
	}
}

// callSecretRequestTool serves olivares_request_secret and reports whether it handled name.
func (h *sessionMCPHandler) callSecretRequestTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage, bearer string) bool {
	if name != requestSecretTool || h.secretRequester == nil || !h.issuedSessionOnly {
		return false
	}
	rc := http.NewResponseController(w)
	hold := func(d time.Duration) error {
		if err := rc.SetWriteDeadline(time.Now().Add(d)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		return nil
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	if err := h.secretRequester.requestSecret(r.Context(), response, hold, p, tenant, arguments); err != nil {
		sessionRPCError(w, id, -32602, err.Error())
		return true
	}
	writeSessionAPIResult(w, id, response, bearer)
	return true
}

func validateRequestSecretArgs(raw json.RawMessage) (sessionRequestSecretArgs, error) {
	var a sessionRequestSecretArgs
	if strictSessionJSON(bytes.NewReader(raw), &a) != nil {
		return sessionRequestSecretArgs{}, errors.New("Invalid arguments; use the schema from tools/list") //nolint:revive,staticcheck // user-facing sentence
	}
	a.Label = strings.TrimSpace(a.Label)
	if a.Label == "" || len(a.Label) > 160 || !utf8.ValidString(a.Label) {
		return sessionRequestSecretArgs{}, errors.New("label is required and must be at most 160 bytes of valid UTF-8")
	}
	if err := singleLine("label", a.Label); err != nil {
		return sessionRequestSecretArgs{}, err
	}
	a.Reason = strings.TrimSpace(a.Reason)
	if a.Reason == "" || len(a.Reason) > 1000 || !utf8.ValidString(a.Reason) || strings.ContainsRune(a.Reason, '\x00') {
		return sessionRequestSecretArgs{}, errors.New("reason is required and must be at most 1000 bytes of valid UTF-8")
	}
	a.Placeholder = strings.TrimSpace(a.Placeholder)
	if a.Placeholder != "" {
		if len(a.Placeholder) > 160 || !utf8.ValidString(a.Placeholder) {
			return sessionRequestSecretArgs{}, errors.New("placeholder must be at most 160 bytes of valid UTF-8")
		}
		if err := singleLine("placeholder", a.Placeholder); err != nil {
			return sessionRequestSecretArgs{}, err
		}
	}
	a.URL = strings.TrimSpace(a.URL)
	if a.URL != "" {
		if len(a.URL) > 2048 || !utf8.ValidString(a.URL) {
			return sessionRequestSecretArgs{}, errors.New("url must be at most 2048 bytes of valid UTF-8")
		}
		if err := singleLine("url", a.URL); err != nil {
			return sessionRequestSecretArgs{}, err
		}
		parsed, err := url.Parse(a.URL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return sessionRequestSecretArgs{}, errors.New("url must be a valid https URL")
		}
	}
	a.Delivery = strings.TrimSpace(a.Delivery)
	if a.Delivery == "" {
		a.Delivery = governance.SecretDeliveryRef
	}
	if a.Delivery != governance.SecretDeliveryRef && a.Delivery != governance.SecretDeliveryFile {
		return sessionRequestSecretArgs{}, errors.New("delivery must be \"secret_ref\" or \"file\"")
	}
	return a, nil
}

// Capture implements governance.SecretRequestCapture: seals the operator's submitted
// secret directly into the encrypted SecretStore (and optional 0400 ephemeral file)
// before the approval decision commits. The raw value is never persisted in governance.
func (s *sessionSecretRequests) Capture(ctx context.Context, tenant model.TenantID, decider auth.Principal, approvalID, value string) error {
	if s == nil || s.secrets == nil {
		return errors.New("secret store is unavailable")
	}
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n\x00") {
		return errors.New("secret_value must be a non-empty single line")
	}
	s.mu.Lock()
	entry, ok := s.pending[approvalID]
	if !ok || entry.tenant != tenant {
		s.mu.Unlock()
		return errors.New("this secret request is no longer waiting for a value")
	}
	if entry.sealed {
		s.mu.Unlock()
		return errors.New("a secret was already provided for this request")
	}
	delivery := entry.delivery
	runRef := entry.runRef
	label := entry.label
	s.mu.Unlock()

	secretName := "sreq/" + approvalID
	secretRef := "store:" + secretName
	if len(value) < auth.MinSecretValue {
		if decider.UserID.IsZero() {
			return fmt.Errorf("secret needs at least %d characters", auth.MinSecretValue)
		}
		secretName = auth.PersonalVaultPrefix + decider.UserID.String() + "/sreq_" + approvalID
		secretRef = "vault:" + decider.UserID.String() + "/sreq_" + approvalID
	}
	desc := fmt.Sprintf("One-use secret (%s) provided for session %s", label, runRef)
	if _, err := s.secrets.Put(ctx, decider, tenant, secretName, value, desc); err != nil {
		return err
	}

	var filePath, runBaseDir, fileRel string
	if delivery == governance.SecretDeliveryFile {
		path, base, rel, err := s.writeEphemeralSecretFileForRun(tenant, runRef, approvalID, value)
		if err != nil {
			s.deleteSealedSecret(ctx, tenant, secretName)
			return fmt.Errorf("failed to stage ephemeral secret file: %w", err)
		}
		filePath, runBaseDir, fileRel = path, base, rel
	}

	s.mu.Lock()
	if cur, exists := s.pending[approvalID]; exists && cur == entry {
		cur.secretName = secretName
		cur.secretRef = secretRef
		cur.filePath = filePath
		cur.runBaseDir = runBaseDir
		cur.fileRel = fileRel
		cur.sealed = true
		if s.delivered == nil {
			s.delivered = make(map[secretRunKey][]deliveredSecretRecord)
		}
		key := secretRunKey{tenant: tenant, runRef: runRef}
		s.delivered[key] = append(s.delivered[key], deliveredSecretRecord{
			secretName: secretName,
			filePath:   filePath,
			runBaseDir: runBaseDir,
			fileRel:    fileRel,
		})
		s.mu.Unlock()
		if filePath != "" && s.fileTTL > 0 {
			time.AfterFunc(s.fileTTL, func() {
				wipeStagedSecretFile(runBaseDir, fileRel, filePath)
			})
		}
		return nil
	}
	s.mu.Unlock()
	wipeStagedSecretFile(runBaseDir, fileRel, filePath)
	s.deleteSealedSecret(ctx, tenant, secretName)
	return errors.New("this secret request ended before the secret could be delivered")
}

// CleanupRun wipes every ephemeral file and deletes every remaining unconsumed secret
// handed to (tenant, runRef) via olivares_request_secret when the session ends (EDITIONS.md X1).
func (s *sessionSecretRequests) CleanupRun(ctx context.Context, tenant model.TenantID, runRef string) {
	if s == nil || tenant.IsZero() || runRef == "" {
		return
	}
	key := secretRunKey{tenant: tenant, runRef: runRef}
	s.mu.Lock()
	records := s.delivered[key]
	delete(s.delivered, key)
	for _, entry := range s.pending {
		if entry.tenant == tenant && entry.runRef == runRef && entry.sealed {
			records = append(records, deliveredSecretRecord{
				secretName: entry.secretName,
				filePath:   entry.filePath,
				runBaseDir: entry.runBaseDir,
				fileRel:    entry.fileRel,
			})
		}
	}
	s.mu.Unlock()

	seenSecrets := make(map[string]struct{}, len(records))
	for _, rec := range records {
		if rec.filePath != "" || rec.fileRel != "" {
			wipeStagedSecretFile(rec.runBaseDir, rec.fileRel, rec.filePath)
		}
		if rec.secretName != "" {
			if _, dup := seenSecrets[rec.secretName]; !dup {
				seenSecrets[rec.secretName] = struct{}{}
				s.deleteSealedSecret(ctx, tenant, rec.secretName)
			}
		}
	}
}

func (s *sessionSecretRequests) deleteSealedSecret(ctx context.Context, tenant model.TenantID, name string) {
	if s == nil || s.secrets == nil || tenant.IsZero() || name == "" {
		return
	}
	op, err := auth.NewSystemOperator("sessions.request-secret", "ephemeral session secret cleanup")
	if err != nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.secrets.Delete(cleanupCtx, op, tenant, name)
}

func (s *sessionSecretRequests) ephemeralBaseDir() string {
	if s.fileDir != "" {
		return s.fileDir
	}
	if info, err := os.Stat("/dev/shm"); err == nil && info.IsDir() {
		return filepath.Join("/dev/shm", "olivares-sreq")
	}
	return filepath.Join(os.TempDir(), "olivares-sreq")
}

// writeEphemeralSecretFileForRun stages a 0400 secret file inside the live confined
// session's private TMPDIR (which is bind-mounted into its mount namespace and readable
// under Landlock) using os.OpenRoot to defeat symlink escapes from the child's writable
// TMPDIR. When the run is unconfined or has no private TMPDIR (tests, macOS, Windows),
// it falls back to ephemeralBaseDir().
func (s *sessionSecretRequests) writeEphemeralSecretFileForRun(tenant model.TenantID, runRef, approvalID, value string) (fullPath, runBaseDir, fileRel string, err error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", "", err
	}
	name := fmt.Sprintf("sreq-%s-%s.secret", approvalID, hex.EncodeToString(rnd[:]))

	runTmp := ""
	if s.fileDir == "" && s.runTempDir != nil && !tenant.IsZero() && runRef != "" {
		runTmp = strings.TrimSpace(s.runTempDir(tenant, runRef))
	}
	if runTmp != "" {
		root, rerr := os.OpenRoot(runTmp)
		if rerr == nil {
			defer root.Close()
			if merr := root.Mkdir("olivares-sreq", 0o700); merr != nil && !os.IsExist(merr) {
				return "", "", "", merr
			}
			sub, serr := root.OpenRoot("olivares-sreq")
			if serr != nil {
				return "", "", "", serr
			}
			defer sub.Close()
			f, ferr := sub.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
			if ferr != nil {
				return "", "", "", ferr
			}
			rel := filepath.Join("olivares-sreq", name)
			full := filepath.Join(runTmp, rel)
			if _, werr := f.WriteString(value); werr != nil {
				_ = f.Close()
				wipeSecretFileInRoot(runTmp, rel)
				return "", "", "", werr
			}
			if cerr := f.Chmod(0o400); cerr != nil {
				_ = f.Close()
				wipeSecretFileInRoot(runTmp, rel)
				return "", "", "", cerr
			}
			if cerr := f.Close(); cerr != nil {
				wipeSecretFileInRoot(runTmp, rel)
				return "", "", "", cerr
			}
			return full, runTmp, rel, nil
		}
	}

	path, werr := s.writeEphemeralSecretFile(approvalID, name, value)
	if werr != nil {
		return "", "", "", werr
	}
	return path, "", "", nil
}

func (s *sessionSecretRequests) writeEphemeralSecretFile(_, name, value string) (string, error) {
	base := s.ephemeralBaseDir()
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(base, 0o700)
	path := filepath.Join(base, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(value); err != nil {
		_ = f.Close()
		wipeSecretFile(path)
		return "", err
	}
	if err := f.Chmod(0o400); err != nil {
		_ = f.Close()
		wipeSecretFile(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		wipeSecretFile(path)
		return "", err
	}
	return path, nil
}

func wipeStagedSecretFile(runBaseDir, fileRel, fallbackPath string) {
	if runBaseDir != "" && fileRel != "" {
		wipeSecretFileInRoot(runBaseDir, fileRel)
		return
	}
	wipeSecretFile(fallbackPath)
}

func wipeSecretFileInRoot(runBaseDir, rel string) {
	if runBaseDir == "" || rel == "" {
		return
	}
	root, err := os.OpenRoot(runBaseDir)
	if err != nil {
		return
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = root.Chmod(rel, 0o600)
	if f, oerr := root.OpenFile(rel, os.O_WRONLY, 0o600); oerr == nil {
		if sz := info.Size(); sz > 0 && sz <= maxSecretFileWipeBytes {
			_, _ = f.Write(make([]byte, sz))
		}
		_ = f.Close()
	}
	_ = root.Remove(rel)
}

func wipeSecretFile(path string) {
	if path == "" {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = os.Chmod(path, 0o600)
	if f, oerr := os.OpenFile(path, os.O_WRONLY, 0o600); oerr == nil {
		if sz := info.Size(); sz > 0 && sz <= maxSecretFileWipeBytes {
			_, _ = f.Write(make([]byte, sz))
		}
		_ = f.Close()
	}
	_ = os.Remove(path)
}

const maxSecretFileWipeBytes = 64 * 1024

func (s *sessionSecretRequests) waiting(ctx context.Context, tenant model.TenantID, sid string) (bool, error) {
	for cursor := ""; ; {
		items, page, err := s.approvals.List(ctx, tenant, governance.ActionSessionRequestSecret, nbPending, cursor)
		if err != nil {
			return false, err
		}
		for _, item := range items {
			if item.SessionRef == sid {
				return true, nil
			}
		}
		if !page.HasMore {
			break
		}
		if page.Cursor == "" || page.Cursor == cursor {
			return false, errors.New("pending secret requests have no next page")
		}
		cursor = page.Cursor
	}
	return false, nil
}

func (s *sessionSecretRequests) requestSecret(ctx context.Context, w http.ResponseWriter, hold func(time.Duration) error, p auth.Principal, tenant model.TenantID, raw json.RawMessage) error {
	args, err := validateRequestSecretArgs(raw)
	if err != nil {
		return err
	}
	if p.SessionIdentity == "" || p.SessionRunRef == "" {
		publishRefusal(w, http.StatusForbidden, "session_turn_ended", "This session cannot request a secret.")
		return nil
	}
	unavailable := func(what string, err error, kv ...any) error {
		if s.log != nil {
			s.log.Warn("session secret request: "+what, append(kv, "err", err)...)
		}
		publishRefusal(w, http.StatusServiceUnavailable, "secret_request_unavailable", "The secret request service could not answer; ask again later.")
		return nil
	}
	budget := s.waitBudget
	if budget <= 0 {
		budget = managedMCPApprovalWait
	}
	if err := hold(budget + secretRequestSpendWindow); err != nil {
		return unavailable("the reply deadline could not be set", err, "session", p.SessionIdentity)
	}
	ctx, endCall, err := s.beginCall(ctx, p)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			return unavailable("session turn unavailable", err, "session", p.SessionIdentity)
		}
		publishRefusal(w, http.StatusForbidden, "session_turn_ended", "The session turn has ended")
		return nil
	}
	defer endCall()

	if busy, err := s.waiting(ctx, tenant, p.SessionIdentity); err != nil {
		return unavailable("pending secret requests unreadable", err, "session", p.SessionIdentity)
	} else if busy {
		publishRefusal(w, http.StatusConflict, "secret_request_pending", "This session already has a secret request waiting for a person; wait for its answer.")
		return nil
	}

	launcher, err := s.launcher(ctx, p)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			return unavailable("launcher unresolved", err, "session", p.SessionIdentity)
		}
		publishRefusal(w, http.StatusForbidden, "session_access_ended", "This session's launcher can no longer answer secret requests.")
		return nil
	}
	launchedBy := launcher.Actor()
	if !launcher.UserID.IsZero() {
		launchedBy = "user:" + launcher.UserID.String()
	}

	waitCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	reviewText := fmt.Sprintf("label: %s\ndelivery: %s\nreason: %s", args.Label, args.Delivery, args.Reason)
	subject := approvalcore.EncodeSubjectRef(p.SessionRunRef, hexSHA(governance.ActionSessionRequestSecret+"\x00"+reviewText))
	expSecs := int64(budget / time.Second)
	if expSecs < 1 {
		expSecs = 1
	}
	approval, err := s.approvals.Request(waitCtx, tenant, p, governance.ApprovalRequest{
		SessionRef:       p.SessionIdentity,
		Action:           governance.ActionSessionRequestSecret,
		SubjectKind:      governance.SubjectKindSessionSecretRequest,
		SubjectRef:       subject,
		Reason:           args.Reason,
		ExpiresInSeconds: expSecs,
		LaunchedBy:       launchedBy,
		Review: &governance.ApprovalReview{
			Tool: "Request secret",
			Text: reviewText,
			SecretPrompt: &governance.ApprovalSecretPrompt{
				Label:       args.Label,
				Placeholder: args.Placeholder,
				URL:         args.URL,
				Delivery:    args.Delivery,
			},
		},
	})
	if err != nil {
		return unavailable("the secret request could not be opened", err, "session", p.SessionIdentity)
	}

	entry := &pendingSecretRequest{
		tenant:     tenant,
		sessionRef: p.SessionIdentity,
		runRef:     p.SessionRunRef,
		label:      args.Label,
		delivery:   args.Delivery,
	}
	s.mu.Lock()
	if s.pending == nil {
		s.pending = make(map[string]*pendingSecretRequest)
	}
	s.pending[approval.ID] = entry
	s.mu.Unlock()

	pending := true
	delivered := false
	defer func() {
		s.mu.Lock()
		var fileToWipe, baseToWipe, relToWipe, secretToDelete string
		if cur, ok := s.pending[approval.ID]; ok && cur == entry {
			if !delivered {
				fileToWipe = cur.filePath
				baseToWipe = cur.runBaseDir
				relToWipe = cur.fileRel
				secretToDelete = cur.secretName
			}
			delete(s.pending, approval.ID)
		}
		s.mu.Unlock()
		if fileToWipe != "" || relToWipe != "" {
			wipeStagedSecretFile(baseToWipe, relToWipe, fileToWipe)
		}
		if secretToDelete != "" {
			s.deleteSealedSecret(ctx, tenant, secretToDelete)
		}
		if !pending {
			return
		}
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if _, cerr := s.approvals.Cancel(cleanup, tenant, p, approval.ID); cerr != nil && s.log != nil {
			s.log.Warn("session secret request: approval withdrawal incomplete", "approval_ref", approval.ID, "err", cerr)
		}
	}()

	deadline, _ := waitCtx.Deadline()
	if approval.ExpiresAt != "" {
		if at, perr := model.ParseTimestamp(approval.ExpiresAt); perr == nil && at.Time().Before(deadline) {
			deadline = at.Time()
		}
	}
	endWait, err := s.beginWait(waitCtx, p, approval.ID, deadline)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			return unavailable("session approval wait unavailable", err, "approval_ref", approval.ID)
		}
		publishRefusal(w, http.StatusForbidden, "session_turn_ended", "The session could not wait for the secret request")
		return nil
	}
	defer endWait()

	answer, err := s.approvals.Wait(waitCtx, tenant, approval.ID)
	endWait()
	if errors.Is(err, context.DeadlineExceeded) && answer.Status != "" && answer.Status != nbExpired {
		err = nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		pending = false
		publishRefusal(w, http.StatusConflict, "secret_request_expired", "No person answered the secret request in time ("+approval.ID+").")
		return nil
	}
	if err != nil {
		return unavailable("secret request wait failed", err, "approval_ref", approval.ID)
	}
	pending = false
	if answer.Status != nbApproved {
		publishRefusal(w, http.StatusForbidden, "secret_request_declined", "The secret request was declined ("+answer.Status+", "+approval.ID+").")
		return nil
	}
	if answer.SessionRef != p.SessionIdentity || answer.Action != governance.ActionSessionRequestSecret || answer.SubjectKind != governance.SubjectKindSessionSecretRequest || answer.SubjectRef != subject {
		publishRefusal(w, http.StatusForbidden, "approval_scope_changed", "The secret request no longer matches this session ("+approval.ID+").")
		return nil
	}

	after, done := context.WithTimeout(context.WithoutCancel(ctx), secretRequestSpendWindow)
	defer done()
	spent, err := s.approvals.Consume(after, tenant, approval.ID, newSingleUseConsumerID(), "")
	if err != nil {
		return unavailable("secret request spend failed", err, "approval_ref", approval.ID)
	}
	if !spent.Granted || spent.Replay {
		publishRefusal(w, http.StatusConflict, "approval_spent", "The secret request is no longer valid ("+approval.ID+").")
		return nil
	}

	s.mu.Lock()
	sealed := entry.sealed
	secretRef := entry.secretRef
	filePath := entry.filePath
	s.mu.Unlock()
	if !sealed || secretRef == "" {
		publishRefusal(w, http.StatusConflict, "secret_not_captured", "No secret was captured for this request.")
		return nil
	}
	delivered = true

	result := map[string]any{
		"status":     "provided",
		"delivery":   args.Delivery,
		"secret_ref": secretRef,
		"one_use":    true,
	}
	if args.Delivery == governance.SecretDeliveryFile && filePath != "" {
		result["file_path"] = filePath
		result["mode"] = "0400"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
	return nil
}
