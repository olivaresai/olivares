// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Watched pull-request transition event kinds delivered to subscribed sessions.
const (
	PRWatchEventCheckFailed     = "check_failed"
	PRWatchEventChecksPassed    = "checks_passed"
	PRWatchEventReviewOrComment = "new_review_or_comment"
	PRWatchEventMergeConflict   = "merge_conflict"
	PRWatchEventStateChanged    = "state_changed"
)

var defaultPRWatchEvents = []string{
	PRWatchEventCheckFailed,
	PRWatchEventChecksPassed,
	PRWatchEventReviewOrComment,
	PRWatchEventMergeConflict,
	PRWatchEventStateChanged,
}

const (
	maxWatchedPRsPerSweep = 50
	maxCursorEntries      = 256
	maxLinkedPRsPerCall   = 32
)

// PRWatchHooks connects governed PR watch transitions to the session runtime and S7 emergency stop.
type PRWatchHooks struct {
	// IsEmergencyStopped reports whether S7 emergency stop (estate or scoped) pauses this session's watch.
	IsEmergencyStopped func(ctx context.Context, tenant model.TenantID, sessionRun string) (bool, error)
	// RunExists reports whether the subscribed session run still exists (false cleans up the watch).
	RunExists func(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string) (bool, error)
	// WakeSession delivers one or more deduplicated PR state-transition events to the subscribed session.
	WakeSession func(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string, events []PRWatchEvent) error
}

// PRWatchEvent is one structured, credential-free state transition on a watched pull request.
type PRWatchEvent struct {
	Kind         string                 `json:"event_type"`
	Fingerprint  string                 `json:"fingerprint"`
	TargetID     string                 `json:"target_id"`
	Number       int                    `json:"number"`
	URL          string                 `json:"url,omitempty"`
	Title        string                 `json:"title,omitempty"`
	State        string                 `json:"state"`
	HeadRef      string                 `json:"head_ref,omitempty"`
	BaseRef      string                 `json:"base_ref,omitempty"`
	HeadSHA      string                 `json:"head_sha,omitempty"`
	ChecksState  string                 `json:"checks_state,omitempty"`
	FailedChecks []string               `json:"failed_checks,omitempty"`
	Conflict     bool                   `json:"conflict,omitempty"`
	Review       *gp.PullRequestReview  `json:"review,omitempty"`
	Comment      *gp.PullRequestComment `json:"comment,omitempty"`
	Summary      string                 `json:"summary"`
	ObservedAt   time.Time              `json:"observed_at"`
}

// PRRefInput identifies one pull request either by (Target, Number) or by its forge URL.
type PRRefInput struct {
	Target model.ID
	Number int
	URL    string
}

// LinkedPullRequest is one linked (and optionally watched) pull request of a session.
type LinkedPullRequest struct {
	ID             string    `json:"id"`
	TargetID       string    `json:"target_id"`
	WorkspaceID    string    `json:"workspace_id"`
	SessionRun     string    `json:"session_run"`
	Number         int       `json:"number"`
	URL            string    `json:"url,omitempty"`
	Title          string    `json:"title,omitempty"`
	State          string    `json:"state"`
	HeadRef        string    `json:"head_ref,omitempty"`
	BaseRef        string    `json:"base_ref,omitempty"`
	HeadSHA        string    `json:"head_sha,omitempty"`
	ChecksState    string    `json:"checks_state"`
	FailedChecks   []string  `json:"failed_checks,omitempty"`
	Conflict       bool      `json:"conflict"`
	Watching       bool      `json:"watching"`
	WatchEvents    []string  `json:"watch_events,omitempty"`
	StackIndex     int       `json:"stack_index"`
	LastObservedAt time.Time `json:"last_observed_at,omitempty"`
}

// LinkPullRequestsOutcome reports linked pull requests and any URLs that did not match an approved target.
type LinkPullRequestsOutcome struct {
	Linked      []LinkedPullRequest `json:"linked"`
	InvalidURLs []string            `json:"invalid_urls,omitempty"`
}

// PRWatchWakeCredential is the non-secret queued credential binding persisted inside
// cursor_json so a watched pull request can still re-validate its launcher and resume a
// stopped session across engine restarts without schema changes.
type PRWatchWakeCredential struct {
	ID      model.ID `json:"id,omitempty"`
	UserID  model.ID `json:"user_id,omitempty"`
	Kind    string   `json:"kind,omitempty"`
	Version int64    `json:"version,omitempty"`
	Seal    string   `json:"seal,omitempty"`
}

type prWatchCursor struct {
	BaselineRecorded bool                   `json:"baseline_recorded,omitempty"`
	FailedChecks     []string               `json:"failed_checks,omitempty"`
	SeenReviewIDs    []string               `json:"seen_review_ids,omitempty"`
	SeenCommentIDs   []string               `json:"seen_comment_ids,omitempty"`
	Delivered        []string               `json:"delivered,omitempty"`
	WakeCredential   *PRWatchWakeCredential `json:"wake_credential,omitempty"`
}

type prWatchRow struct {
	ID             model.ID
	Workspace      model.ID
	Target         model.ID
	Number         int
	SessionRun     string
	CreatedBy      string
	URL            string
	Title          string
	State          string
	HeadRef        string
	BaseRef        string
	HeadSHA        string
	ChecksState    string
	Conflict       bool
	Watching       bool
	WatchEvents    []string
	Cursor         prWatchCursor
	LastObservedAt time.Time
	Version        int64
}

func prWatchFrom(r model.Record) prWatchRow {
	var events []string
	if raw := strings.TrimSpace(r.String("watch_events")); raw != "" {
		events = strings.Split(raw, ",")
	}
	var cur prWatchCursor
	if raw := r.String("cursor_json"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &cur)
	}
	return prWatchRow{
		ID:             model.ID(r.String(model.ColID)),
		Workspace:      model.ID(r.String("workspace_id")),
		Target:         model.ID(r.String("target_id")),
		Number:         int(r.Int("pr_number")),
		SessionRun:     r.String("session_run"),
		CreatedBy:      r.String("created_by"),
		URL:            r.String("pr_url"),
		Title:          r.String("title"),
		State:          r.String("state"),
		HeadRef:        r.String("head_ref"),
		BaseRef:        r.String("base_ref"),
		HeadSHA:        r.String("head_sha"),
		ChecksState:    r.String("checks_state"),
		Conflict:       r.Bool("conflict"),
		Watching:       r.Bool("watching"),
		WatchEvents:    events,
		Cursor:         cur,
		LastObservedAt: parseTS(r.String("last_observed_at")),
		Version:        r.Int(model.ColVersion),
	}
}

func (w prWatchRow) record() model.Record {
	curRaw, _ := json.Marshal(w.Cursor)
	state := w.State
	if state == "" {
		state = "unknown"
	}
	checks := w.ChecksState
	if checks == "" {
		checks = gp.ChecksUnknown
	}
	rec := model.Record{
		"workspace_id":     w.Workspace.String(),
		"target_id":        w.Target.String(),
		"pr_number":        int64(w.Number),
		"session_run":      w.SessionRun,
		"created_by":       nullable(w.CreatedBy),
		"pr_url":           w.URL,
		"title":            w.Title,
		"state":            state,
		"head_ref":         w.HeadRef,
		"base_ref":         w.BaseRef,
		"head_sha":         w.HeadSHA,
		"checks_state":     checks,
		"conflict":         w.Conflict,
		"watching":         w.Watching,
		"watch_events":     strings.Join(w.WatchEvents, ","),
		"cursor_json":      string(curRaw),
		"last_observed_at": ts(w.LastObservedAt),
	}
	if w.ID != "" {
		rec[model.ColID] = w.ID.String()
		rec[model.ColVersion] = w.Version
	}
	return rec
}

func (w prWatchRow) dto(stackIndex int) LinkedPullRequest {
	return LinkedPullRequest{
		ID:             w.ID.String(),
		TargetID:       w.Target.String(),
		WorkspaceID:    w.Workspace.String(),
		SessionRun:     w.SessionRun,
		Number:         w.Number,
		URL:            w.URL,
		Title:          w.Title,
		State:          w.State,
		HeadRef:        w.HeadRef,
		BaseRef:        w.BaseRef,
		HeadSHA:        w.HeadSHA,
		ChecksState:    w.ChecksState,
		FailedChecks:   slices.Clone(w.Cursor.FailedChecks),
		Conflict:       w.Conflict,
		Watching:       w.Watching,
		WatchEvents:    slices.Clone(w.WatchEvents),
		StackIndex:     stackIndex,
		LastObservedAt: w.LastObservedAt,
	}
}

// verifySameLauncher enforces that caller is the human launcher of sessionRun in workspace.
// Cross-user access is refused (sameLauncher invariant).
func (m *Module) verifySameLauncher(ctx context.Context, c Caller, workspace model.ID, sessionRun string) error {
	if !m.wired() {
		return errUnavailable
	}
	if workspace.IsZero() || strings.TrimSpace(sessionRun) == "" {
		return errInvalid
	}
	if c.Principal.SessionIdentity != "" || c.Principal.SessionRunRef != "" {
		return errRuntimeCredential
	}
	if m.opts.Sessions == nil {
		return errUnavailable
	}
	if c.Principal.UserID.IsZero() {
		return refuse("forbidden", http.StatusForbidden)
	}
	launcherID, err := m.opts.Sessions.ReachesRun(ctx, c.Tenant, workspace, sessionRun, c.Principal.UserID, func(context.Context) (bool, error) {
		return false, nil
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return refuse("not_found", http.StatusNotFound)
		}
		return errUnavailable
	}
	if launcherID.IsZero() || launcherID != c.Principal.UserID {
		return refuse("not_found", http.StatusNotFound)
	}
	return nil
}

// resolvePRRef resolves a PRRefInput against the workspace's approved targets without opening any arbitrary URL.
func (m *Module) resolvePRRef(ctx context.Context, c Caller, workspace model.ID, ref PRRefInput) (Target, int, string, error) {
	if !ref.Target.IsZero() && ref.Number > 0 {
		tg, err := m.admitted(ctx, c, workspace, ref.Target, permTargetRead, "")
		if err != nil {
			return Target{}, 0, "", err
		}
		canonical := m.canonicalPRURL(ctx, c.Tenant, tg, ref.Number)
		return tg, ref.Number, canonical, nil
	}
	rawURL := strings.TrimSpace(ref.URL)
	if rawURL == "" {
		return Target{}, 0, "", errInvalid
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return Target{}, 0, "", refuse("invalid_pull_request_url", http.StatusUnprocessableEntity)
	}
	targets, err := m.WorkspaceTargets(ctx, c.Tenant, workspace)
	if err != nil {
		return Target{}, 0, "", err
	}
	for _, candidate := range targets {
		number, canonical, ok := m.matchTargetPRURL(ctx, c.Tenant, candidate, parsed)
		if !ok {
			continue
		}
		tg, aerr := m.admitted(ctx, c, workspace, candidate.ID, permTargetRead, "")
		if aerr != nil {
			return Target{}, 0, "", aerr
		}
		return tg, number, canonical, nil
	}
	return Target{}, 0, "", refuse("invalid_pull_request_url", http.StatusUnprocessableEntity)
}

func (m *Module) canonicalPRURL(ctx context.Context, tenant model.TenantID, tg Target, number int) string {
	webResolver, ok1 := m.opts.Custody.(WebBaseResolver)
	namer, ok2 := m.opts.Custody.(RepositoryNamer)
	if !ok1 || !ok2 || number < 1 {
		return ""
	}
	webBase, err1 := webResolver.RepositoryWebBase(ctx, tenant, tg.Workspace, tg.RepositoryBinding)
	repoPath, err2 := namer.RepositoryName(ctx, tenant, tg.Workspace, tg.RepositoryBinding)
	if err1 != nil || err2 != nil || webBase == "" || repoPath == "" {
		return ""
	}
	cb, err := m.opts.Custody.CredentialBinding(ctx, tenant, tg.Workspace, tg.CredentialBinding)
	if err != nil {
		return ""
	}
	webBase = strings.TrimRight(webBase, "/")
	switch {
	case cb.Host == "gitlab":
		return webBase + "/" + repoPath + "/-/merge_requests/" + strconv.Itoa(number)
	case gp.GiteaFamily(cb.Host):
		return webBase + "/" + repoPath + "/pulls/" + strconv.Itoa(number)
	default:
		return webBase + "/" + repoPath + "/pull/" + strconv.Itoa(number)
	}
}

func (m *Module) matchTargetPRURL(ctx context.Context, tenant model.TenantID, tg Target, u *url.URL) (int, string, bool) {
	webResolver, ok1 := m.opts.Custody.(WebBaseResolver)
	namer, ok2 := m.opts.Custody.(RepositoryNamer)
	if !ok1 || !ok2 {
		return 0, "", false
	}
	webBase, err1 := webResolver.RepositoryWebBase(ctx, tenant, tg.Workspace, tg.RepositoryBinding)
	repoPath, err2 := namer.RepositoryName(ctx, tenant, tg.Workspace, tg.RepositoryBinding)
	if err1 != nil || err2 != nil || webBase == "" || repoPath == "" {
		return 0, "", false
	}
	baseURL, err := url.Parse(strings.TrimRight(webBase, "/"))
	if err != nil || !strings.EqualFold(baseURL.Hostname(), u.Hostname()) || commentURLPort(baseURL) != commentURLPort(u) {
		return 0, "", false
	}
	prefix := strings.TrimRight(baseURL.Path, "/") + "/" + strings.Trim(repoPath, "/") + "/"
	path := u.Path
	if len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
		return 0, "", false
	}
	rest := strings.Trim(path[len(prefix):], "/")
	markers := []string{"pull/", "pulls/", "-/merge_requests/"}
	if cb, cerr := m.opts.Custody.CredentialBinding(ctx, tenant, tg.Workspace, tg.CredentialBinding); cerr == nil {
		switch {
		case cb.Host == "gitlab":
			markers = []string{"-/merge_requests/"}
		case gp.GiteaFamily(cb.Host):
			markers = []string{"pulls/"}
		case cb.Host == "github":
			markers = []string{"pull/"}
		}
	}
	for _, marker := range markers {
		if strings.HasPrefix(strings.ToLower(rest), marker) {
			tail := rest[len(marker):]
			numPart, _, _ := strings.Cut(tail, "/")
			n, nerr := strconv.Atoi(numPart)
			if nerr == nil && n > 0 && strconv.Itoa(n) == numPart {
				return n, m.canonicalPRURL(ctx, tenant, tg, n), true
			}
		}
	}
	return 0, "", false
}

func (m *Module) observeTargetPullRequest(ctx context.Context, tenant model.TenantID, tg Target, number int) (gp.PullRequestObservation, error) {
	reader, ok := m.opts.Custody.(RepositoryReader)
	if !ok {
		return gp.PullRequestObservation{}, errUnavailable
	}
	cb, rb, e := m.resolveBindings(ctx, tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding, reader.ReadRepositoryBinding)
	if e != nil {
		return gp.PullRequestObservation{}, e
	}
	if !gp.TargetCapabilitiesFor(cb.Host).Supports(gp.EffectPullRequest, "") {
		return gp.PullRequestObservation{}, errUnsupported
	}
	host, err := m.opts.Custody.OpenHost(ctx, tenant, cb, rb)
	if errors.Is(err, ErrBindingNotApproved) {
		return gp.PullRequestObservation{}, refuse("binding_not_approved", http.StatusUnprocessableEntity)
	}
	if err != nil {
		return gp.PullRequestObservation{}, refuse("host_unavailable", http.StatusBadGateway)
	}
	tok, err := host.Mint(ctx, gp.EffectPullRequestObserve)
	if errors.Is(err, gp.ErrCredentialRefused) {
		// Fall back to EffectObserve when an App installation lacks checks:read/issues:read.
		tok, err = host.Mint(ctx, gp.EffectObserve)
	}
	if err != nil {
		if errors.Is(err, gp.ErrTokenScope) && errors.Is(err, gp.ErrHostUnavailable) && m.opts.OnReleaseFailure != nil {
			m.opts.OnReleaseFailure(tg.ID, hostCode(err))
		}
		return gp.PullRequestObservation{}, m.hostReadFailed(tg.ID, err)
	}
	rel := &releaser{host: host, tok: tok}
	defer func() {
		if code := rel.release(ctx); code != "" && m.opts.OnReleaseFailure != nil {
			m.opts.OnReleaseFailure(tg.ID, code)
		}
	}()
	obs, err := gp.ObservePullRequest(ctx, host, tok, number)
	if err != nil {
		if errors.Is(err, gp.ErrItemNotFound) {
			return gp.PullRequestObservation{}, refuse("pull_request_not_found", http.StatusNotFound)
		}
		return gp.PullRequestObservation{}, m.hostReadFailed(tg.ID, err)
	}
	if obs.URL == "" {
		obs.URL = m.canonicalPRURL(ctx, tenant, tg, number)
	}
	return obs, nil
}

func applyObservationToRow(row *prWatchRow, obs gp.PullRequestObservation, now time.Time) {
	state := obs.State
	if state == "open" && obs.Draft {
		state = "draft"
	}
	if state != "" {
		row.State = state
	}
	if obs.URL != "" {
		row.URL = obs.URL
	}
	if obs.Title != "" {
		row.Title = boundedText(obs.Title, 512)
	}
	if obs.HeadRef != "" {
		row.HeadRef = boundedText(obs.HeadRef, 255)
	}
	if obs.BaseRef != "" {
		row.BaseRef = boundedText(obs.BaseRef, 255)
	}
	if obs.HeadSHA != "" {
		row.HeadSHA = boundedText(obs.HeadSHA, 64)
	}
	if obs.ChecksState != "" {
		row.ChecksState = obs.ChecksState
	}
	row.Cursor.FailedChecks = slices.Clone(obs.FailedChecks)
	if obs.MergeableKnown {
		row.Conflict = obs.Conflict
	} else if state == "merged" || state == "closed" {
		row.Conflict = false
	}
	row.LastObservedAt = now
}

// LinkPullRequests links one or more pull requests to sessionRun in workspace.
// URLs that do not match an approved target in workspace are returned in InvalidURLs when BatchURLs is used.
func (m *Module) LinkPullRequests(ctx context.Context, c Caller, workspace model.ID, sessionRun string, refs []PRRefInput, allowInvalidURLs bool) (LinkPullRequestsOutcome, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	if len(refs) == 0 || len(refs) > maxLinkedPRsPerCall {
		return LinkPullRequestsOutcome{}, errInvalid
	}
	if err := m.verifySameLauncher(actx, c, workspace, sessionRun); err != nil {
		return LinkPullRequestsOutcome{}, err
	}
	actor := SubjectOf(c.Principal).Actor
	actorKind := c.Principal.ActorKind()
	var outcome LinkPullRequestsOutcome
	for _, ref := range refs {
		tg, number, canonicalURL, err := m.resolvePRRef(actx, c, workspace, ref)
		if err != nil {
			var gpErr *Error
			if allowInvalidURLs && ref.Target.IsZero() && ref.URL != "" && errors.As(err, &gpErr) && gpErr.Code == "invalid_pull_request_url" {
				outcome.InvalidURLs = append(outcome.InvalidURLs, ref.URL)
				continue
			}
			return LinkPullRequestsOutcome{}, err
		}
		now := m.now()
		obs, obsErr := m.observeTargetPullRequest(actx, c.Tenant, tg, number)
		var saved prWatchRow
		err = m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
			existing, found, lerr := findPRWatchRow(actx, sc, sessionRun, tg.ID, number)
			if lerr != nil {
				return lerr
			}
			if found {
				saved = existing
			} else {
				saved = prWatchRow{
					Workspace:   workspace,
					Target:      tg.ID,
					Number:      number,
					SessionRun:  sessionRun,
					CreatedBy:   actor,
					URL:         canonicalURL,
					State:       "open",
					ChecksState: gp.ChecksUnknown,
				}
			}
			if obsErr == nil {
				applyObservationToRow(&saved, obs, now)
			} else if saved.URL == "" {
				saved.URL = canonicalURL
			}
			var uerr error
			saved, uerr = upsertPRWatchRow(actx, sc, saved)
			if uerr != nil {
				return uerr
			}
			return appendAudit(actx, sc, actor, actorKind, "gitpublish.pr_watch.linked", kindPRWatch, saved.ID, map[string]any{
				"target_id":   tg.ID.String(),
				"number":      strconv.Itoa(number),
				"session_run": sessionRun,
				"state":       saved.State,
			})
		})
		if err != nil {
			return LinkPullRequestsOutcome{}, storeError(err)
		}
		outcome.Linked = append(outcome.Linked, saved.dto(0))
	}
	outcome.Linked = orderPRStack(outcome.Linked)
	return outcome, nil
}

// UnlinkPullRequests removes one specific PR link or all links of sessionRun whose state is in states.
func (m *Module) UnlinkPullRequests(ctx context.Context, c Caller, workspace model.ID, sessionRun string, ref *PRRefInput, states []string) (int, bool, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	if err := m.verifySameLauncher(actx, c, workspace, sessionRun); err != nil {
		return 0, false, err
	}
	actor := SubjectOf(c.Principal).Actor
	actorKind := c.Principal.ActorKind()

	var targetFilter model.ID
	var numberFilter int
	if ref != nil {
		tg, num, _, err := m.resolvePRRef(actx, c, workspace, *ref)
		if err != nil {
			return 0, false, err
		}
		targetFilter, numberFilter = tg.ID, num
	} else if len(states) == 0 {
		return 0, false, errInvalid
	}

	removed := 0
	err := m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(kindPRWatch)
		if err != nil {
			return err
		}
		recs, err := listAll(actx, sc, kindPRWatch, eq("session_run", sessionRun), eq("workspace_id", workspace.String()))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			row := prWatchFrom(rec)
			if ref != nil {
				if row.Target != targetFilter || row.Number != numberFilter {
					continue
				}
			} else if !matchesPRStateFilter(row.State, states) {
				continue
			}
			if derr := repo.Delete(actx, row.ID); derr != nil {
				return derr
			}
			removed++
			if aerr := appendAudit(actx, sc, actor, actorKind, "gitpublish.pr_watch.unlinked", kindPRWatch, row.ID, map[string]any{
				"target_id":   row.Target.String(),
				"number":      strconv.Itoa(row.Number),
				"session_run": sessionRun,
			}); aerr != nil {
				return aerr
			}
		}
		return nil
	})
	if err != nil {
		return 0, false, storeError(err)
	}
	return removed, removed > 0, nil
}

func matchesPRStateFilter(rowState string, states []string) bool {
	if len(states) == 0 {
		return true
	}
	normalized := rowState
	if normalized == "draft" {
		normalized = "open"
	}
	for _, want := range states {
		w := strings.ToLower(strings.TrimSpace(want))
		if w == rowState || w == normalized {
			return true
		}
	}
	return false
}

// ListSessionPullRequests lists sessionRun's linked pull requests in bottom-to-top stack order.
func (m *Module) ListSessionPullRequests(ctx context.Context, c Caller, workspace model.ID, sessionRun string, states []string) ([]LinkedPullRequest, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	if err := m.verifySameLauncher(actx, c, workspace, sessionRun); err != nil {
		return nil, err
	}
	var rows []prWatchRow
	err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
		recs, err := listAll(actx, sc, kindPRWatch, eq("session_run", sessionRun), eq("workspace_id", workspace.String()))
		for _, rec := range recs {
			row := prWatchFrom(rec)
			if matchesPRStateFilter(row.State, states) {
				rows = append(rows, row)
			}
		}
		return err
	})
	if err != nil {
		return nil, storeError(err)
	}
	dtos := make([]LinkedPullRequest, 0, len(rows))
	for _, row := range rows {
		dtos = append(dtos, row.dto(0))
	}
	return orderPRStack(dtos), nil
}

// orderPRStack sorts pull requests bottom-to-top: if PR A's head_ref equals PR B's base_ref
// on the same target, PR A precedes PR B. Ties break deterministically by target_id then number.
func orderPRStack(items []LinkedPullRequest) []LinkedPullRequest {
	if len(items) == 0 {
		return []LinkedPullRequest{}
	}
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b LinkedPullRequest) int {
		if a.TargetID != b.TargetID {
			return strings.Compare(a.TargetID, b.TargetID)
		}
		if a.Number < b.Number {
			return -1
		}
		if a.Number > b.Number {
			return 1
		}
		return 0
	})
	headIndex := map[string]int{}
	for i, it := range sorted {
		if it.HeadRef != "" {
			headIndex[it.TargetID+"\x00"+it.HeadRef] = i
		}
	}
	visited := make([]int, len(sorted)) // 0=unvisited, 1=visiting, 2=done
	out := make([]LinkedPullRequest, 0, len(sorted))
	var visit func(int)
	visit = func(i int) {
		if visited[i] != 0 {
			return
		}
		visited[i] = 1
		if parent, ok := headIndex[sorted[i].TargetID+"\x00"+sorted[i].BaseRef]; ok && parent != i {
			visit(parent)
		}
		visited[i] = 2
		item := sorted[i]
		item.StackIndex = len(out)
		out = append(out, item)
	}
	for i := range sorted {
		visit(i)
	}
	return out
}

func normalizeWatchEvents(events []string) ([]string, error) {
	if len(events) == 0 {
		return slices.Clone(defaultPRWatchEvents), nil
	}
	var out []string
	for _, e := range events {
		clean := strings.ToLower(strings.TrimSpace(e))
		if !slices.Contains(defaultPRWatchEvents, clean) {
			return nil, errInvalid
		}
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	return out, nil
}

// WatchPullRequest subscribes sessionRun to state-transition wakeups on the pull request,
// linking it automatically if not yet linked, and persists across pushes until UnwatchPullRequest
// or run deletion.
func (m *Module) WatchPullRequest(ctx context.Context, c Caller, workspace model.ID, sessionRun string, ref PRRefInput, events []string) (LinkedPullRequest, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	selectedEvents, err := normalizeWatchEvents(events)
	if err != nil {
		return LinkedPullRequest{}, err
	}
	if err := m.verifySameLauncher(actx, c, workspace, sessionRun); err != nil {
		return LinkedPullRequest{}, err
	}
	tg, number, canonicalURL, err := m.resolvePRRef(actx, c, workspace, ref)
	if err != nil {
		return LinkedPullRequest{}, err
	}
	obs, err := m.observeTargetPullRequest(actx, c.Tenant, tg, number)
	if err != nil {
		return LinkedPullRequest{}, err
	}
	now := m.now()
	actor := SubjectOf(c.Principal).Actor
	actorKind := c.Principal.ActorKind()

	var saved prWatchRow
	err = m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		existing, found, lerr := findPRWatchRow(actx, sc, sessionRun, tg.ID, number)
		if lerr != nil {
			return lerr
		}
		if found {
			saved = existing
		} else {
			saved = prWatchRow{
				Workspace:  workspace,
				Target:     tg.ID,
				Number:     number,
				SessionRun: sessionRun,
				CreatedBy:  actor,
				URL:        canonicalURL,
			}
		}
		applyObservationToRow(&saved, obs, now)
		saved.WatchEvents = selectedEvents
		saved.Watching = obs.State == "open"
		if !saved.Cursor.BaselineRecorded {
			for _, rv := range obs.Reviews {
				saved.Cursor.SeenReviewIDs = appendBoundedSet(saved.Cursor.SeenReviewIDs, rv.ID)
			}
			for _, cm := range obs.Comments {
				saved.Cursor.SeenCommentIDs = appendBoundedSet(saved.Cursor.SeenCommentIDs, cm.ID)
			}
			if obs.ChecksState == gp.ChecksPassed && !obs.Conflict && obs.HeadSHA != "" {
				saved.Cursor.Delivered = appendBoundedSet(saved.Cursor.Delivered, checksPassedFingerprint(obs.HeadSHA))
			}
			saved.Cursor.BaselineRecorded = true
		}
		var uerr error
		saved, uerr = upsertPRWatchRow(actx, sc, saved)
		if uerr != nil {
			return uerr
		}
		return appendAudit(actx, sc, actor, actorKind, "gitpublish.pr_watch.watched", kindPRWatch, saved.ID, map[string]any{
			"target_id":    tg.ID.String(),
			"number":       strconv.Itoa(number),
			"session_run":  sessionRun,
			"head_sha":     saved.HeadSHA,
			"checks_state": saved.ChecksState,
			"watching":     strconv.FormatBool(saved.Watching),
		})
	})
	if err != nil {
		return LinkedPullRequest{}, storeError(err)
	}
	return saved.dto(0), nil
}

// UnwatchPullRequest stops automatic wakeups on a watched pull request while keeping its link
// (unless unlink is true).
func (m *Module) UnwatchPullRequest(ctx context.Context, c Caller, workspace model.ID, sessionRun string, ref PRRefInput, unlink bool) (bool, error) {
	if unlink {
		_, wasLinked, err := m.UnlinkPullRequests(ctx, c, workspace, sessionRun, &ref, nil)
		return wasLinked, err
	}
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	if err := m.verifySameLauncher(actx, c, workspace, sessionRun); err != nil {
		return false, err
	}
	tg, number, _, err := m.resolvePRRef(actx, c, workspace, ref)
	if err != nil {
		return false, err
	}
	actor := SubjectOf(c.Principal).Actor
	actorKind := c.Principal.ActorKind()
	wasWatching := false
	err = m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		existing, found, lerr := findPRWatchRow(actx, sc, sessionRun, tg.ID, number)
		if lerr != nil || !found {
			return lerr
		}
		wasWatching = existing.Watching
		if !existing.Watching {
			return nil
		}
		existing.Watching = false
		updated, uerr := upsertPRWatchRow(actx, sc, existing)
		if uerr != nil {
			return uerr
		}
		return appendAudit(actx, sc, actor, actorKind, "gitpublish.pr_watch.unwatched", kindPRWatch, updated.ID, map[string]any{
			"target_id":   tg.ID.String(),
			"number":      strconv.Itoa(number),
			"session_run": sessionRun,
		})
	})
	if err != nil {
		return false, storeError(err)
	}
	return wasWatching, nil
}

// SaveWatchWakeCredential persists the non-secret queued credential binding inside
// cursor_json for all PR watch records belonging to (workspace, sessionRun) so session
// wakeup and resume survive engine restarts.
func (m *Module) SaveWatchWakeCredential(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string, cred PRWatchWakeCredential) error {
	if !m.wired() || tenant.IsZero() || workspace.IsZero() || strings.TrimSpace(sessionRun) == "" || cred.ID.IsZero() || cred.Seal == "" {
		return nil
	}
	return m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindPRWatch, eq("session_run", sessionRun), eq("workspace_id", workspace.String()))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			row := prWatchFrom(rec)
			copied := cred
			row.Cursor.WakeCredential = &copied
			if _, uerr := upsertPRWatchRow(ctx, sc, row); uerr != nil {
				return uerr
			}
		}
		return nil
	})
}

// LoadWatchWakeCredential loads the persisted queued credential binding for
// (workspace, sessionRun) from any linked/watched PR record.
func (m *Module) LoadWatchWakeCredential(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string) (PRWatchWakeCredential, bool, error) {
	if !m.wired() || tenant.IsZero() || workspace.IsZero() || strings.TrimSpace(sessionRun) == "" {
		return PRWatchWakeCredential{}, false, nil
	}
	var found PRWatchWakeCredential
	ok := false
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindPRWatch, eq("session_run", sessionRun), eq("workspace_id", workspace.String()))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			row := prWatchFrom(rec)
			if row.Cursor.WakeCredential != nil && !row.Cursor.WakeCredential.ID.IsZero() && row.Cursor.WakeCredential.Seal != "" {
				found = *row.Cursor.WakeCredential
				ok = true
				return nil
			}
		}
		return nil
	})
	return found, ok, err
}

// HasActiveWatchForRun reports whether any watched PR remains active for (workspace, sessionRun).
func (m *Module) HasActiveWatchForRun(ctx context.Context, tenant model.TenantID, workspace model.ID, sessionRun string) (bool, error) {
	if !m.wired() || tenant.IsZero() || workspace.IsZero() || strings.TrimSpace(sessionRun) == "" {
		return false, nil
	}
	active := false
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindPRWatch, eq("session_run", sessionRun), eq("workspace_id", workspace.String()), eq("watching", true))
		if err != nil {
			return err
		}
		active = len(recs) > 0
		return nil
	})
	return active, err
}

// SweepWatchedPullRequests polls active PR watch subscriptions in tenant, respects S7 emergency
// stop, removes subscriptions whose session run was deleted, and wakes subscribed sessions on
// deduplicated state transitions.
func (m *Module) SweepWatchedPullRequests(ctx context.Context, tenant model.TenantID) error {
	if !m.wired() {
		return errUnavailable
	}
	var watches []prWatchRow
	err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindPRWatch, eq("watching", true))
		for _, rec := range recs {
			if len(watches) >= maxWatchedPRsPerSweep {
				break
			}
			watches = append(watches, prWatchFrom(rec))
		}
		return err
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, w := range watches {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if oerr := m.observeOneWatchedPR(ctx, tenant, w); oerr != nil {
			errs = append(errs, oerr)
		}
	}
	return errors.Join(errs...)
}

func (m *Module) observeOneWatchedPR(ctx context.Context, tenant model.TenantID, row prWatchRow) error {
	// S7 invariant: emergency stop pauses PR watch polling and wakeups without dropping subscriptions.
	if m.prWatch.IsEmergencyStopped != nil {
		stopped, err := m.prWatch.IsEmergencyStopped(ctx, tenant, row.SessionRun)
		if err != nil {
			return err
		}
		if stopped {
			return nil
		}
	}
	// Auto-clean subscriptions when the owning session run has been deleted.
	if m.prWatch.RunExists != nil {
		exists, err := m.prWatch.RunExists(ctx, tenant, row.Workspace, row.SessionRun)
		if err != nil {
			return err
		}
		if !exists {
			return m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, rerr := sc.Ext(kindPRWatch)
				if rerr != nil {
					return rerr
				}
				if derr := repo.Delete(ctx, row.ID); derr != nil && !errors.Is(derr, store.ErrNotFound) {
					return derr
				}
				return appendAudit(ctx, sc, "", "", "gitpublish.pr_watch.cleaned_deleted_run", kindPRWatch, row.ID, map[string]any{
					"target_id":   row.Target.String(),
					"number":      strconv.Itoa(row.Number),
					"session_run": row.SessionRun,
				})
			})
		}
	}

	var tg Target
	if err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		var lerr error
		tg, lerr = loadTarget(ctx, sc, row.Target)
		return lerr
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}

	rctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	obs, err := m.observeTargetPullRequest(rctx, tenant, tg, row.Number)
	if err != nil {
		return err
	}

	now := m.now()
	events, nextCursor := evaluatePRWatchTransitions(row, obs, now)

	// Deliver wakeup BEFORE marking fingerprints as delivered, so a transient delivery
	// failure retries on the next sweep rather than dropping the transition.
	woke := false
	if len(events) > 0 && m.prWatch.WakeSession != nil {
		if werr := m.prWatch.WakeSession(ctx, tenant, row.Workspace, row.SessionRun, events); werr != nil {
			return werr
		}
		woke = true
	}

	return m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(kindPRWatch)
		if rerr != nil {
			return rerr
		}
		curRec, gerr := repo.Get(ctx, row.ID)
		if errors.Is(gerr, store.ErrNotFound) {
			return nil
		}
		if gerr != nil {
			return gerr
		}
		latest := prWatchFrom(curRec)
		if !latest.Watching {
			return nil
		}
		applyObservationToRow(&latest, obs, now)
		if len(events) == 0 || woke || m.prWatch.WakeSession == nil {
			// The wake credential is bound to the watch, not to one transition: a new cursor
			// keeps it, or the next wake after a restart would have no credential to revalidate.
			nextCursor.WakeCredential = latest.Cursor.WakeCredential
			latest.Cursor = nextCursor
		}
		if obs.State == "merged" || obs.State == "closed" {
			latest.Watching = false
		}
		updated, uerr := repo.Update(ctx, latest.record())
		if uerr != nil {
			return uerr
		}
		if woke {
			kinds := make([]string, 0, len(events))
			for _, ev := range events {
				kinds = append(kinds, ev.Kind)
			}
			return appendAudit(ctx, sc, "", "", "gitpublish.pr_watch.woke", kindPRWatch, model.ID(updated.String(model.ColID)), map[string]any{
				"target_id":   row.Target.String(),
				"number":      strconv.Itoa(row.Number),
				"session_run": row.SessionRun,
				"head_sha":    obs.HeadSHA,
				"events":      strings.Join(kinds, ","),
			})
		}
		return nil
	})
}

func checksFailedFingerprint(sha string, failed []string) string {
	sorted := slices.Clone(failed)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\x00")))
	return sha + ":check_failed:" + hex.EncodeToString(sum[:8])
}

func checksPassedFingerprint(sha string) string {
	return sha + ":checks_passed"
}

func conflictFingerprint(sha, base string) string {
	return sha + ":merge_conflict:" + base
}

func stateFingerprint(state, sha string) string {
	return "state:" + state + ":" + sha
}

func evaluatePRWatchTransitions(row prWatchRow, obs gp.PullRequestObservation, now time.Time) ([]PRWatchEvent, prWatchCursor) {
	next := prWatchCursor{
		BaselineRecorded: true,
		FailedChecks:     slices.Clone(obs.FailedChecks),
		SeenReviewIDs:    slices.Clone(row.Cursor.SeenReviewIDs),
		SeenCommentIDs:   slices.Clone(row.Cursor.SeenCommentIDs),
		Delivered:        slices.Clone(row.Cursor.Delivered),
	}
	wants := func(kind string) bool {
		return len(row.WatchEvents) == 0 || slices.Contains(row.WatchEvents, kind)
	}
	baseEvent := func(kind, fp, summary string) PRWatchEvent {
		return PRWatchEvent{
			Kind:         kind,
			Fingerprint:  fp,
			TargetID:     row.Target.String(),
			Number:       row.Number,
			URL:          obs.URL,
			Title:        obs.Title,
			State:        obs.State,
			HeadRef:      obs.HeadRef,
			BaseRef:      obs.BaseRef,
			HeadSHA:      obs.HeadSHA,
			ChecksState:  obs.ChecksState,
			FailedChecks: slices.Clone(obs.FailedChecks),
			Conflict:     obs.Conflict,
			Summary:      summary,
			ObservedAt:   now,
		}
	}

	var events []PRWatchEvent

	// 1. Terminal PR state change (merged / closed).
	if obs.State == "merged" || obs.State == "closed" {
		fp := stateFingerprint(obs.State, obs.HeadSHA)
		if wants(PRWatchEventStateChanged) && !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			events = append(events, baseEvent(
				PRWatchEventStateChanged,
				fp,
				fmt.Sprintf("PR #%d (%s) is now %s at %s.", row.Number, obs.Title, obs.State, shortSHA(obs.HeadSHA)),
			))
		}
		return events, next
	}

	// 2. CI check failure on current head SHA.
	if obs.HeadSHA != "" && obs.ChecksState == gp.ChecksFailed && wants(PRWatchEventCheckFailed) {
		fp := checksFailedFingerprint(obs.HeadSHA, obs.FailedChecks)
		if !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			detail := strings.Join(obs.FailedChecks, ", ")
			if detail == "" {
				detail = "one or more checks"
			}
			events = append(events, baseEvent(
				PRWatchEventCheckFailed,
				fp,
				fmt.Sprintf("CI checks failed on PR #%d at %s: %s.", row.Number, shortSHA(obs.HeadSHA), detail),
			))
		}
	}

	// 3. CI checks all green on current head SHA.
	if obs.HeadSHA != "" && obs.ChecksState == gp.ChecksPassed && wants(PRWatchEventChecksPassed) {
		fp := checksPassedFingerprint(obs.HeadSHA)
		if !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			events = append(events, baseEvent(
				PRWatchEventChecksPassed,
				fp,
				fmt.Sprintf("All observed CI checks passed on PR #%d at %s.", row.Number, shortSHA(obs.HeadSHA)),
			))
		}
	}

	// 4. Merge conflict on current head SHA.
	if obs.HeadSHA != "" && obs.MergeableKnown && obs.Conflict && wants(PRWatchEventMergeConflict) {
		fp := conflictFingerprint(obs.HeadSHA, obs.BaseRef)
		if !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			events = append(events, baseEvent(
				PRWatchEventMergeConflict,
				fp,
				fmt.Sprintf("PR #%d has a merge conflict with %s at %s.", row.Number, obs.BaseRef, shortSHA(obs.HeadSHA)),
			))
		}
	}

	// 5. New reviews and comments.
	for i := range obs.Reviews {
		rv := obs.Reviews[i]
		if slices.Contains(next.SeenReviewIDs, rv.ID) {
			continue
		}
		next.SeenReviewIDs = appendBoundedSet(next.SeenReviewIDs, rv.ID)
		fp := "review:" + rv.ID
		if wants(PRWatchEventReviewOrComment) && !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			ev := baseEvent(
				PRWatchEventReviewOrComment,
				fp,
				fmt.Sprintf("New review (%s) on PR #%d by %s.", rv.State, row.Number, nonEmptyOr(rv.Author, "reviewer")),
			)
			rvCopy := rv
			ev.Review = &rvCopy
			events = append(events, ev)
		}
	}
	for i := range obs.Comments {
		cm := obs.Comments[i]
		if slices.Contains(next.SeenCommentIDs, cm.ID) {
			continue
		}
		next.SeenCommentIDs = appendBoundedSet(next.SeenCommentIDs, cm.ID)
		fp := "comment:" + cm.ID
		if wants(PRWatchEventReviewOrComment) && !slices.Contains(next.Delivered, fp) {
			next.Delivered = appendBoundedSet(next.Delivered, fp)
			ev := baseEvent(
				PRWatchEventReviewOrComment,
				fp,
				fmt.Sprintf("New comment on PR #%d by %s.", row.Number, nonEmptyOr(cm.Author, "commenter")),
			)
			cmCopy := cm
			ev.Comment = &cmCopy
			events = append(events, ev)
		}
	}

	return events, next
}

func findPRWatchRow(ctx context.Context, sc store.Scope, sessionRun string, target model.ID, number int) (prWatchRow, bool, error) {
	recs, err := listAll(ctx, sc, kindPRWatch,
		eq("session_run", sessionRun),
		eq("target_id", target.String()),
		eq("pr_number", int64(number)),
	)
	if err != nil || len(recs) == 0 {
		return prWatchRow{}, false, err
	}
	return prWatchFrom(recs[0]), true, nil
}

func upsertPRWatchRow(ctx context.Context, sc store.Scope, row prWatchRow) (prWatchRow, error) {
	repo, err := sc.Ext(kindPRWatch)
	if err != nil {
		return prWatchRow{}, err
	}
	if row.ID == "" {
		created, cerr := repo.Create(ctx, row.record())
		if cerr != nil {
			return prWatchRow{}, cerr
		}
		return prWatchFrom(created), nil
	}
	updated, uerr := repo.Update(ctx, row.record())
	if uerr != nil {
		return prWatchRow{}, uerr
	}
	return prWatchFrom(updated), nil
}

func appendBoundedSet(list []string, item string) []string {
	if item == "" || slices.Contains(list, item) {
		return list
	}
	list = append(list, item)
	if len(list) > maxCursorEntries {
		list = slices.Clone(list[len(list)-maxCursorEntries:])
	}
	return list
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	if sha == "" {
		return "unknown"
	}
	return sha
}

func nonEmptyOr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
