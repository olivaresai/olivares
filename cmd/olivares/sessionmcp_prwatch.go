// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions"
)

// OwnSessionPRWatchMinEdition is the minimum edition required for a session to link,
// list, watch, and unwatch pull requests of its own launcher (sameLauncher).
const OwnSessionPRWatchMinEdition = license.EditionCommunity

const (
	prLinkTool    = "olivares_pr_link"
	prUnlinkTool  = "olivares_pr_unlink"
	prListTool    = "olivares_pr_list"
	prWatchTool   = "olivares_pr_watch"
	prUnwatchTool = "olivares_pr_unwatch"
)

type sessionPRLinkArgs struct {
	URL      string   `json:"url,omitempty"`
	URLs     []string `json:"urls,omitempty"`
	TargetID string   `json:"target_id,omitempty"`
	Number   int      `json:"number,omitempty"`
}

type sessionPRUnlinkArgs struct {
	URL      string   `json:"url,omitempty"`
	URLs     []string `json:"urls,omitempty"`
	TargetID string   `json:"target_id,omitempty"`
	Number   int      `json:"number,omitempty"`
	States   []string `json:"states,omitempty"`
}

type sessionPRListArgs struct {
	States []string `json:"states,omitempty"`
}

type sessionPRWatchArgs struct {
	URL      string   `json:"url,omitempty"`
	TargetID string   `json:"target_id,omitempty"`
	Number   int      `json:"number,omitempty"`
	Events   []string `json:"events,omitempty"`
}

type sessionPRUnwatchArgs struct {
	URL      string `json:"url,omitempty"`
	TargetID string `json:"target_id,omitempty"`
	Number   int    `json:"number,omitempty"`
	Unlink   bool   `json:"unlink,omitempty"`
}

// sessionPRWatcher is the engine side of the governed pull-request link and watch tools.
type sessionPRWatcher interface {
	prWatchAvailable() bool
	callPRWatch(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, tenant model.TenantID, tool string, arguments json.RawMessage) error
}

func sessionMCPEditionCovers(minEdition string) bool {
	if license.EditionCovers(license.EditionCommunity, minEdition) {
		return true
	}
	return thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), minEdition)
}

func (h *sessionMCPHandler) resolvePRWatcher() sessionPRWatcher {
	if w, ok := h.configurer.(sessionPRWatcher); ok && w != nil && w.prWatchAvailable() {
		return w
	}
	return nil
}

// prWatchTools lists the governed PR link and watch tools when offered on this session edge.
func (h *sessionMCPHandler) prWatchTools(_ context.Context, _ auth.Principal, _ model.TenantID) []mcpc.Tool {
	if !h.issuedSessionOnly || !sessionMCPEditionCovers(OwnSessionPRWatchMinEdition) {
		return nil
	}
	if _, ok := h.authr.(sessionLauncherAuthenticator); !ok || h.resolvePRWatcher() == nil {
		return nil
	}
	return []mcpc.Tool{
		sessionTool(prLinkTool, "Link one or more pull requests on an approved publication target in this session's workspace to this session (url or urls, or target_id and number). Linked pull requests are returned in bottom-to-top stack order.",
			sessionPRLinkArgs{}, nil, false),
		sessionTool(prUnlinkTool, "Remove one or more pull request links from this session by url, urls, target_id and number, or last known states (open, closed, merged).",
			sessionPRUnlinkArgs{}, nil, false),
		sessionTool(prListTool, "List this session's linked pull requests with their last observed state, check status, conflict state, watch status, and bottom-to-top stack order.",
			sessionPRListArgs{}, nil, true),
		sessionTool(prWatchTool, "Subscribe this session to governed pull-request state transitions (check_failed, checks_passed, new_review_or_comment, merge_conflict, state_changed) via Olivares's host credential broker. Automatically wakes this session on transitions across pushes until olivares_pr_unwatch or session deletion.",
			sessionPRWatchArgs{}, nil, false),
		sessionTool(prUnwatchTool, "Stop automatic pull-request transition wakeups on this session while keeping the pull-request link unless unlink is true.",
			sessionPRUnwatchArgs{}, nil, false),
	}
}

// callPRWatchTool serves a call to one of the governed PR watch tools and reports whether it handled name.
func (h *sessionMCPHandler) callPRWatchTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage, bearer string) bool {
	switch name {
	case prLinkTool, prUnlinkTool, prListTool, prWatchTool, prUnwatchTool:
	default:
		return false
	}
	if !h.issuedSessionOnly {
		return false
	}
	if !sessionMCPEditionCovers(OwnSessionPRWatchMinEdition) {
		sessionRPCError(w, id, -32602, fmt.Sprintf("%s requires Olivares AI %s", name, OwnSessionPRWatchMinEdition))
		return true
	}
	watcher := h.resolvePRWatcher()
	launcherAuth, ok := h.authr.(sessionLauncherAuthenticator)
	if watcher == nil || !ok {
		return false
	}
	launcher, err := launcherAuth.AuthenticateLauncher(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, store.ErrStoreUnavailable) {
			sessionRPCError(w, id, -32001, "Session tools unavailable")
			return true
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	if fullLauncher, ok := h.authr.(interface {
		LauncherForRun(context.Context, auth.Principal) (auth.Principal, error)
	}); ok {
		if lp, lerr := fullLauncher.LauncherForRun(r.Context(), p); lerr == nil {
			launcher = lp
		}
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	if err := watcher.callPRWatch(r.Context(), response, p, launcher, tenant, name, arguments); err != nil {
		sessionRPCError(w, id, -32602, err.Error())
		return true
	}
	writeSessionAPIResult(w, id, response, bearer)
	return true
}

func decodeStrictMCPArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := strictSessionJSON(bytes.NewReader(trimmed), dst); err != nil {
		return errors.New("Invalid arguments; use the schema from tools/list") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	return nil
}

func parsePRRefArg(rawURL, targetID string, number int) (gitpublish.PRRefInput, error) {
	u := strings.TrimSpace(rawURL)
	tid := strings.TrimSpace(targetID)
	if tid != "" || number > 0 {
		if tid == "" || number <= 0 {
			return gitpublish.PRRefInput{}, errors.New("provide both target_id and a positive number, or provide url")
		}
		parsed, err := model.ParseID(tid)
		if err != nil || parsed.IsZero() {
			return gitpublish.PRRefInput{}, errors.New("target_id is not a valid publication target id")
		}
		return gitpublish.PRRefInput{Target: parsed, Number: number, URL: u}, nil
	}
	if u == "" {
		return gitpublish.PRRefInput{}, errors.New("provide url (or target_id and number)")
	}
	return gitpublish.PRRefInput{URL: u}, nil
}

func writePRWatchJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePRWatchModuleError(w http.ResponseWriter, err error) {
	var gpErr *gitpublish.Error
	if errors.As(err, &gpErr) {
		status := gpErr.Status
		if status < 400 {
			status = http.StatusUnprocessableEntity
		}
		writePRWatchJSON(w, status, map[string]any{
			"error": map[string]string{
				"code":    gpErr.Code,
				"message": gpErr.Error(),
			},
		})
		return
	}
	writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
		"error": map[string]string{
			"code":    "pr_watch_unavailable",
			"message": "Pull request observation is temporarily unavailable.",
		},
	})
}

var (
	prWatchRunCredentialsMu sync.RWMutex
	prWatchRunCredentials   = map[string]auth.QueuedCredential{}
	prWatchRunCredOrder     []string
)

const maxPRWatchCachedCredentials = 4096

var errSessionRunNotFound = errors.New("session run not found")

func prWatchCredCacheKey(tenant model.TenantID, sessionRun string) string {
	return tenant.String() + "/" + sessionRun
}

func cachePRWatchCredential(tenant model.TenantID, sessionRun string, bound auth.QueuedCredential) {
	key := prWatchCredCacheKey(tenant, sessionRun)
	prWatchRunCredentialsMu.Lock()
	defer prWatchRunCredentialsMu.Unlock()
	if _, exists := prWatchRunCredentials[key]; !exists {
		for len(prWatchRunCredentials) >= maxPRWatchCachedCredentials && len(prWatchRunCredOrder) > 0 {
			evict := prWatchRunCredOrder[0]
			prWatchRunCredOrder = prWatchRunCredOrder[1:]
			delete(prWatchRunCredentials, evict)
		}
		prWatchRunCredOrder = append(prWatchRunCredOrder, key)
	}
	prWatchRunCredentials[key] = bound
}

func forgetPRWatchCredential(tenant model.TenantID, sessionRun string) {
	key := prWatchCredCacheKey(tenant, sessionRun)
	prWatchRunCredentialsMu.Lock()
	delete(prWatchRunCredentials, key)
	for i := 0; i < len(prWatchRunCredOrder); i++ {
		if prWatchRunCredOrder[i] == key {
			prWatchRunCredOrder = append(prWatchRunCredOrder[:i], prWatchRunCredOrder[i+1:]...)
			break
		}
	}
	prWatchRunCredentialsMu.Unlock()
}

func (e *engine) rememberPRWatchCredential(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string, launcher auth.Principal) {
	if e == nil || e.authr == nil || tenant.IsZero() || sessionRun == "" {
		return
	}
	qc, ok := auth.QueuedCredentialFrom(launcher)
	if !ok {
		return
	}
	bound, err := e.authr.BindQueuedCredential(ctx, qc)
	if err != nil {
		return
	}
	cachePRWatchCredential(tenant, sessionRun, bound)
	if e.gitpublish != nil && !workspace.IsZero() {
		_ = e.gitpublish.SaveWatchWakeCredential(ctx, tenant, workspace, sessionRun, gitpublish.PRWatchWakeCredential{
			ID:      bound.ID,
			UserID:  bound.UserID,
			Kind:    string(bound.Kind),
			Version: bound.Version,
			Seal:    bound.Seal,
		})
	}
}

func loadPRWatchCredential(tenant model.TenantID, sessionRun string) (auth.QueuedCredential, bool) {
	prWatchRunCredentialsMu.RLock()
	qc, ok := prWatchRunCredentials[prWatchCredCacheKey(tenant, sessionRun)]
	prWatchRunCredentialsMu.RUnlock()
	return qc, ok
}

func (e *engine) prWatchAvailable() bool {
	return e != nil && e.gitpublish != nil && (e.moduleOn == nil || e.moduleOn("gitpublish")) && e.sessionsMod != nil && e.api != nil
}

func (e *engine) beginSessionMCPCall(ctx context.Context, session auth.Principal) (context.Context, func(), error) {
	if e.sessionCallOverride != nil {
		return e.sessionCallOverride(ctx, session)
	}
	return e.sessionsMod.BeginSessionCall(ctx, session)
}

func (e *engine) callPRWatch(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, tenant model.TenantID, tool string, raw json.RawMessage) error {
	if !e.prWatchAvailable() {
		return errors.New("Pull request tools are unavailable on this node") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	workspace, confined := session.ConfinedWorkspaceIn(tenant)
	if !confined || workspace.IsZero() || session.SessionRunRef == "" {
		return errors.New("This session has no confined workspace or run reference") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	callCtx, endCall, err := e.beginSessionMCPCall(ctx, session)
	if err != nil {
		writePRWatchJSON(w, http.StatusForbidden, map[string]any{
			"error": map[string]string{"code": "session_turn_ended", "message": "The session turn has ended"},
		})
		return nil
	}
	defer endCall()

	caller := gitpublish.Caller{Principal: launcher, Tenant: tenant}
	runRef := session.SessionRunRef

	switch tool {
	case prLinkTool:
		var a sessionPRLinkArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		var refs []gitpublish.PRRefInput
		batchURLs := len(a.URLs) > 0
		for _, u := range a.URLs {
			trimmed := strings.TrimSpace(u)
			if trimmed != "" {
				refs = append(refs, gitpublish.PRRefInput{URL: trimmed})
			}
		}
		if strings.TrimSpace(a.URL) != "" || strings.TrimSpace(a.TargetID) != "" || a.Number > 0 {
			ref, perr := parsePRRefArg(a.URL, a.TargetID, a.Number)
			if perr != nil {
				return perr
			}
			refs = append(refs, ref)
		}
		if len(refs) == 0 {
			return errors.New("Provide url, urls, or target_id and number") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		out, lerr := e.gitpublish.LinkPullRequests(callCtx, caller, workspace, runRef, refs, batchURLs)
		if lerr != nil {
			writePRWatchModuleError(w, lerr)
			return nil
		}
		e.rememberPRWatchCredential(callCtx, tenant, workspace, runRef, launcher)
		writePRWatchJSON(w, http.StatusOK, out)
		return nil

	case prUnlinkTool:
		var a sessionPRUnlinkArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		if len(a.URLs) > 0 {
			total := 0
			for _, u := range a.URLs {
				trimmed := strings.TrimSpace(u)
				if trimmed == "" {
					continue
				}
				ref := gitpublish.PRRefInput{URL: trimmed}
				removed, _, uerr := e.gitpublish.UnlinkPullRequests(callCtx, caller, workspace, runRef, &ref, nil)
				if uerr != nil {
					writePRWatchModuleError(w, uerr)
					return nil
				}
				total += removed
			}
			if active, aerr := e.gitpublish.HasActiveWatchForRun(callCtx, tenant, workspace, runRef); aerr == nil && !active {
				forgetPRWatchCredential(tenant, runRef)
			}
			writePRWatchJSON(w, http.StatusOK, map[string]any{"removed": total, "was_linked": total > 0})
			return nil
		}
		var refPtr *gitpublish.PRRefInput
		if strings.TrimSpace(a.URL) != "" || strings.TrimSpace(a.TargetID) != "" || a.Number > 0 {
			ref, perr := parsePRRefArg(a.URL, a.TargetID, a.Number)
			if perr != nil {
				return perr
			}
			refPtr = &ref
		} else if len(a.States) == 0 {
			return errors.New("Provide url, urls, target_id and number, or states") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		removed, wasLinked, uerr := e.gitpublish.UnlinkPullRequests(callCtx, caller, workspace, runRef, refPtr, a.States)
		if uerr != nil {
			writePRWatchModuleError(w, uerr)
			return nil
		}
		if active, aerr := e.gitpublish.HasActiveWatchForRun(callCtx, tenant, workspace, runRef); aerr == nil && !active {
			forgetPRWatchCredential(tenant, runRef)
		}
		writePRWatchJSON(w, http.StatusOK, map[string]any{"removed": removed, "was_linked": wasLinked})
		return nil

	case prListTool:
		var a sessionPRListArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		items, lerr := e.gitpublish.ListSessionPullRequests(callCtx, caller, workspace, runRef, a.States)
		if lerr != nil {
			writePRWatchModuleError(w, lerr)
			return nil
		}
		writePRWatchJSON(w, http.StatusOK, map[string]any{"items": items})
		return nil

	case prWatchTool:
		var a sessionPRWatchArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		ref, perr := parsePRRefArg(a.URL, a.TargetID, a.Number)
		if perr != nil {
			return perr
		}
		item, werr := e.gitpublish.WatchPullRequest(callCtx, caller, workspace, runRef, ref, a.Events)
		if werr != nil {
			writePRWatchModuleError(w, werr)
			return nil
		}
		e.rememberPRWatchCredential(callCtx, tenant, workspace, runRef, launcher)
		writePRWatchJSON(w, http.StatusOK, item)
		return nil

	case prUnwatchTool:
		var a sessionPRUnwatchArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		ref, perr := parsePRRefArg(a.URL, a.TargetID, a.Number)
		if perr != nil {
			return perr
		}
		wasWatching, uerr := e.gitpublish.UnwatchPullRequest(callCtx, caller, workspace, runRef, ref, a.Unlink)
		if uerr != nil {
			writePRWatchModuleError(w, uerr)
			return nil
		}
		if active, aerr := e.gitpublish.HasActiveWatchForRun(callCtx, tenant, workspace, runRef); aerr == nil && !active {
			forgetPRWatchCredential(tenant, runRef)
		}
		writePRWatchJSON(w, http.StatusOK, map[string]any{"was_watching": wasWatching, "unlinked": a.Unlink})
		return nil
	}
	return errors.New("Unknown pull request tool") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
}

// prWatchHooks returns the composition hooks that connect gitpublish's PR watch sweep
// to S7 emergency stop and automatic session wakeup.
func (b *bootState) prWatchHooks() gitpublish.PRWatchHooks {
	return gitpublish.PRWatchHooks{
		IsEmergencyStopped: func(ctx context.Context, tenant model.TenantID, sessionRun string) (bool, error) {
			if b.runtimeEngine == nil {
				return true, errors.New("engine not ready")
			}
			return b.runtimeEngine.isSessionEmergencyStopped(ctx, tenant, sessionRun)
		},
		RunExists: func(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string) (bool, error) {
			if b.runtimeEngine == nil || b.runtimeEngine.sessionsMod == nil {
				return false, errors.New("sessions module unavailable")
			}
			_, err := b.runtimeEngine.sessionsMod.ReadRunWorkspacePath(ctx, tenant, workspace, sessionRun)
			if errors.Is(err, store.ErrNotFound) {
				forgetPRWatchCredential(tenant, sessionRun)
				return false, nil
			}
			if err != nil {
				return false, err
			}
			return true, nil
		},
		WakeSession: func(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string, events []gitpublish.PRWatchEvent) error {
			if b.runtimeEngine == nil {
				return errors.New("engine not ready")
			}
			return b.runtimeEngine.wakeSessionWithPREvents(ctx, tenant, workspace, sessionRun, events)
		},
	}
}

func (e *engine) isSessionEmergencyStopped(ctx context.Context, tenant model.TenantID, sessionRun string) (bool, error) {
	if e == nil {
		return true, errors.New("engine unavailable")
	}
	if e.killSwitch == nil {
		return false, nil
	}
	st, err := e.killSwitch.KillSwitchState(api.DetachRequestContext(ctx), tenant)
	if err != nil {
		// Fail closed on S7 read errors: pause wakeups and schedules rather than acting blindly.
		return true, err
	}
	if st.EstateStopped {
		return true, nil
	}
	if sessionRun != "" {
		if _, stopped := st.Stopped(sessionRun); stopped {
			return true, nil
		}
		if e.sessionsMod != nil {
			if dims, live := e.sessionsMod.LiveStopDims(tenant, sessionRun); live && scopedStopSubject(dims) {
				if _, _, stopped := st.StoppedSubject(sessionStopSubject(dims)); stopped {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func formatPRWatchWakeMessage(events []gitpublish.PRWatchEvent) string {
	var sb strings.Builder
	sb.WriteString("<pr_watch_event>\n")
	for _, ev := range events {
		payload, _ := json.Marshal(ev)
		sb.Write(payload)
		sb.WriteByte('\n')
	}
	sb.WriteString("</pr_watch_event>")
	return sb.String()
}

func (e *engine) resolveRunLauncherForWake(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string) (auth.Principal, error) {
	if e.sessionHooks != nil && e.sessionHooks.SessionCredentials != nil {
		if sessP, _, err := e.sessionHooks.ResolveRun(ctx, tenant, sessionRun); err == nil {
			if launcher, lerr := e.sessionHooks.LauncherForRun(ctx, sessP); lerr == nil {
				return launcher, nil
			}
		}
	}
	// A credential bound when the watch began is the wake's only authority: one that no longer
	// revalidates (a revoked API token, a signed-out browser session) ends the wake, and the
	// run's launcher is never looked up by user in its place. A stored credential that cannot
	// be read is not known to be absent, so it ends the wake too.
	if qc, ok := loadPRWatchCredential(tenant, sessionRun); ok && e.authr != nil && e.authz != nil {
		launcher, err := authorizeQueuedSessionLaunch(ctx, e.authr, e.authz, tenant, qc, sessionRun, workspace)
		if err != nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return launcher, nil
	}
	if e.gitpublish != nil && e.authr != nil && e.authz != nil {
		stored, ok, err := e.gitpublish.LoadWatchWakeCredential(ctx, tenant, workspace, sessionRun)
		if err != nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		if ok {
			qc := auth.QueuedCredential{
				ID:      stored.ID,
				UserID:  stored.UserID,
				Kind:    auth.PrincipalKind(stored.Kind),
				Version: stored.Version,
				Seal:    stored.Seal,
			}
			launcher, lerr := authorizeQueuedSessionLaunch(ctx, e.authr, e.authz, tenant, qc, sessionRun, workspace)
			if lerr != nil {
				return auth.Principal{}, auth.ErrUnauthenticated
			}
			cachePRWatchCredential(tenant, sessionRun, qc)
			return launcher, nil
		}
	}
	if e.sessionsMod == nil || e.store == nil || e.authr == nil {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	var started auth.PersonRef
	if err := e.store.View(ctx, tenant, func(sc store.Scope) error {
		var rerr error
		started, rerr = e.sessionsMod.RunLauncher(ctx, sc, sessionRun)
		return rerr
	}); err != nil || started.User == "" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	p, found, err := e.authr.PrincipalForUser(ctx, started.User, auth.AAL1)
	if err != nil || !found || p.ExcludedFrom(tenant) {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	if dept, confined := p.ConfinedWorkspaceIn(tenant); confined && dept != workspace {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return p, nil
}

func (e *engine) wakeSessionWithPREvents(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string, events []gitpublish.PRWatchEvent) error {
	if len(events) == 0 {
		return nil
	}
	launcher, err := e.resolveRunLauncherForWake(ctx, tenant, workspace, sessionRun)
	if err != nil {
		return err
	}
	text := formatPRWatchWakeMessage(events)
	cmdID := uuid.NewString()
	return e.deliverOrWakeSessionRun(ctx, tenant, launcher, sessionRun, text, cmdID)
}

// deliverOrWakeSessionRun sends text directly into an idle live session run, or queues it
// and resumes a stopped session run when launcher carries live launch authority, on the terms
// the run ran under: a resume that would run it wider is refused and the text stays queued.
func (e *engine) deliverOrWakeSessionRun(ctx context.Context, tenant model.TenantID, launcher auth.Principal, sessionRun, text, commandID string) error {
	if e != nil && e.sessionDeliveryOverride != nil {
		return e.sessionDeliveryOverride(ctx, launcher, sessionRun, text, commandID)
	}
	if e == nil || e.api == nil {
		return errors.New("session API unavailable")
	}
	escapedRun := url.PathEscape(sessionRun)
	if commandID == "" {
		commandID = uuid.NewString()
	}

	// 1. Try direct input delivery when the run is currently idle and accepting input. Input
	// also resumes a stopped run, and the session asked for this wake: it resumes on the terms
	// it ran under, never wider (sessions.WithOwnResume).
	inputBody, _ := json.Marshal(map[string]any{"text": text, "command_id": commandID})
	inReq, err := http.NewRequestWithContext(sessions.WithOwnResume(ctx), http.MethodPost, "/v1/m/sessions/runs/"+escapedRun+"/input", bytes.NewReader(inputBody))
	if err != nil {
		return err
	}
	inReq.Header.Set("Content-Type", "application/json")
	inResp := &sessionAPIResponse{header: make(http.Header)}
	e.api.ServeSessionWake(inResp, inReq, launcher, tenant)
	if inResp.status == http.StatusAccepted || inResp.status == http.StatusOK {
		return nil
	}

	// 2. Otherwise enqueue onto the run's durable turn queue so an active turn drains it next
	// and a stopped run drains it upon resume.
	queueBody, _ := json.Marshal(map[string]any{"text": text, "command_id": commandID})
	qReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/m/sessions/runs/"+escapedRun+"/queue", bytes.NewReader(queueBody))
	if err != nil {
		return err
	}
	qReq.Header.Set("Content-Type", "application/json")
	qResp := &sessionAPIResponse{header: make(http.Header)}
	e.api.ServeSessionWake(qResp, qReq, launcher, tenant)
	if qResp.status == http.StatusNotFound {
		return fmt.Errorf("%w: enqueue wakeup failed with status %d", errSessionRunNotFound, qResp.status)
	}
	if qResp.status < 200 || qResp.status >= 300 {
		return fmt.Errorf("enqueue wakeup failed with status %d", qResp.status)
	}

	// 3. If the run is currently stopped or failed and launcher holds an authenticated
	// credential reference, resume the run so the queued wakeup executes immediately.
	if _, hasRef := launcher.Ref(); !hasRef {
		return nil
	}
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "/v1/m/sessions/runs/"+escapedRun, nil)
	if err != nil {
		return nil
	}
	getResp := &sessionAPIResponse{header: make(http.Header)}
	e.api.ServeSessionWake(getResp, getReq, launcher, tenant)
	if getResp.status == http.StatusOK {
		var dto struct {
			State string `json:"state"`
		}
		if json.Unmarshal(getResp.body.Bytes(), &dto) == nil && (dto.State == "stopped" || dto.State == "failed") {
			// On the terms it ran under, as the input above.
			resReq, rerr := http.NewRequestWithContext(sessions.WithOwnResume(ctx), http.MethodPost, "/v1/m/sessions/runs/"+escapedRun+"/resume", strings.NewReader(`{}`))
			if rerr == nil {
				resReq.Header.Set("Content-Type", "application/json")
				resResp := &sessionAPIResponse{header: make(http.Header)}
				e.api.ServeSessionWake(resResp, resReq, launcher, tenant)
				if resResp.status == http.StatusUnauthorized || resResp.status == http.StatusForbidden {
					return fmt.Errorf("resume wakeup refused with status %d", resResp.status)
				}
			}
		}
	}
	return nil
}
