// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Permission tiers for the OPERATE surface (verb-namespaced so roles grant by
// tier). Listing and output are separate; stopping grants no input authority.
// Admin also permits cleanup/delete of sessions started by another person.
const (
	permRunRead   auth.Permission = "sessions:run:read"
	permRunWrite  auth.Permission = "sessions:run:write"
	permRunAdmin  auth.Permission = "sessions:run:admin"
	permRunStop   auth.Permission = "sessions:stop:write"
	permRunOutput auth.Permission = "sessions:output:read"
	// permRunGit changes a session's repository: stage, commit, branch, merge,
	// init and rewind. Reading its changes stays sessions:output:read.
	permRunGit auth.Permission = "sessions:git:write"
	// permOversightRead reads other people's sessions for what they are (who started which
	// tool, in which folder, its state and times), never what they hold, and only under
	// Business oversight; with sessions:stop:write it stops them. It is an administrator's
	// read (adminReadPerms): a role holds it from admin up, and the helpdesk by its preset.
	permOversightRead auth.Permission = "sessions:oversight:read"
)

// ownRunsFilter is the store filter that keeps a caller to the runs they launched
// (ownRunsOf). Other people's runs, with their cost and tokens, are the administrator's
// read: a caller the admission seam admits for sessions:run:admin gets no filter (ok
// false). A run with no recorded launcher is nobody's own.
func ownRunsFilter(ctx context.Context, mc api.ModuleContext) (model.Filter, bool) {
	if mc.Admits(ctx, permRunAdmin, mc.Resource) {
		return model.Filter{}, false
	}
	return ownRunsOf(mc.Principal), true
}

// ownRunsOf is the filter of the runs caller launched: the runs its account is recorded as
// the launcher of. A credential with no account (a token minted with the host operator's
// own credential, ensureLocalOperatorToken, such as a CI token) records no launcher when it
// launches, so its runs are the ones claimed under it, "token:<id>" (claim_holder: the
// launch claims the run under its caller's actor, and a resume claims it again). An empty
// launcher is never an empty account: a run no person's account is recorded on is
// otherwise an administrator's (readableRuns).
func ownRunsOf(caller auth.Principal) model.Filter {
	if tokenOwnsRuns(caller) {
		return eq(colClaimHolder, caller.Actor())
	}
	return eq(colRunLauncherUserID, caller.UserID.String())
}

// tokenOwnsRuns reports whether caller's own runs are the ones claimed under its token
// (ownRunsOf): a credential with no account.
func tokenOwnsRuns(caller auth.Principal) bool {
	return caller.UserID.IsZero() && caller.Kind == auth.KindToken && !caller.CredID.IsZero()
}

// ownsRun reports whether rec is one of caller's own runs, by the rule of ownRunsOf.
// A run with no recorded launcher is nobody's own, and a caller with neither an account
// nor a token of its own started none.
func ownsRun(rec model.Record, caller auth.Principal) bool {
	if tokenOwnsRuns(caller) {
		return rec.String(colClaimHolder) == caller.Actor()
	}
	launcher := rec.String(colRunLauncherUserID)
	return !caller.UserID.IsZero() && launcher != "" && launcher == caller.UserID.String()
}

// readableRuns is the store filter of the runs a caller reaches: their list, one run, its
// transcript and output, its live rows and its stream, and every act on one run
// (refuseUnreachedRun, asked by every run route). Another person's run is reached only under
// Business oversight (Dependencies.SteerOthers) by a caller the admission seam admits for
// sessions:run:admin (ok false, no filter), for what it is: its content stays its launcher's,
// the administrator's included (readsContent). An administrator also reaches the
// runs no person launched (OpEqOrUnset); anyone else reaches their own. Usage totals keep
// ownRunsFilter: the administrator sees usage per person, not transcripts.
func (m *Module) readableRuns(ctx context.Context, mc api.ModuleContext) (model.Filter, bool) {
	own, ownOnly := ownRunsFilter(ctx, mc)
	if ownOnly {
		return own, true
	}
	if m.overseesOthers() {
		return model.Filter{}, false
	}
	return model.Filter{Column: colRunLauncherUserID, Op: model.OpEqOrUnset, Value: mc.Principal.UserID.String()}, true
}

// contentRuns is readableRuns for a route that serves a session's content (such as an
// observed session's timeline of tools and resources): another person's launched run stays
// its launcher's under Business oversight too (readsContent). An administrator still reads
// their own runs and rows no person launched (OpEqOrUnset).
func (m *Module) contentRuns(ctx context.Context, mc api.ModuleContext) (model.Filter, bool) {
	own, ownOnly := ownRunsFilter(ctx, mc)
	if ownOnly {
		return own, true
	}
	return model.Filter{Column: colRunLauncherUserID, Op: model.OpEqOrUnset, Value: mc.Principal.UserID.String()}, true
}

// launcherReads is the read rule of a session's routes for a read registered under another
// permission: a run the caller may not read (readableRuns) answers store.ErrNotFound, so the
// route answers 404 as if it were absent. ownedRunRoutes gives it to every route under
// sessions:run:read and output:read; a read that needs sessions:run:write (GET
// /runs/{ref}/commands asks the tool through the session's stdin) still reads that session,
// and its handler asks here first.
func (m *Module) launcherReads(ctx context.Context, mc api.ModuleContext, ref string) error {
	own, ownOnly := m.readableRuns(ctx, mc)
	if !ownOnly {
		return nil
	}
	rec, err := m.loadRun(ctx, mc.Tenant, ref)
	if err == nil && !readsRun(own, rec) {
		err = store.ErrNotFound
	}
	return err
}

// storeFilters is own, readableRuns' filter, as the filters of a store query: a credential's
// claim filter (ownRunsOf) also asks for an unset launcher, the condition readsRun asks of
// one row, so a list and a read of one run answer the same.
func storeFilters(own model.Filter) []model.Filter {
	if own.Column == colClaimHolder {
		return []model.Filter{own, {Column: colRunLauncherUserID, Op: model.OpIsNull}}
	}
	return []model.Filter{own}
}

// readsRun reports whether rec passes own, readableRuns' filter, asked of one stored run.
// A recorded launcher is compared with the caller's account, never an empty one with an
// empty one; a credential with no account reads the runs it launched by their claim.
func readsRun(own model.Filter, rec model.Record) bool {
	launcher := rec.String(colRunLauncherUserID)
	switch {
	case own.Column == colClaimHolder:
		return launcher == "" && rec.String(colClaimHolder) == own.Value
	case own.Op == model.OpEqOrUnset:
		return launcher == "" || launcher == own.Value
	default:
		return launcher != "" && launcher == own.Value
	}
}

// ownRunRefs lists the refs of the caller's runs (own is ownRunsFilter's filter),
// newest first, for reads keyed by run_ref.
// ponytail: the newest runListScanPage runs only; a live row of an older run of the
// same person is not listed for them. Upgrade to a store join if a person needs more.
func ownRunRefs(ctx context.Context, sc store.Scope, own model.Filter) ([]string, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{
		Filters: storeFilters(own), Sort: []model.Sort{{Column: model.ColCreatedAt, Desc: true}}, Limit: runListScanPage,
	})
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(recs))
	for _, rec := range recs {
		refs = append(refs, rec.String(colRunRef))
	}
	return refs, nil
}

// ownsRunRef reports whether runRef names a run the caller launched (own is
// ownRunsFilter's filter). An empty ref, a row the plane only observes, is nobody's.
func ownsRunRef(ctx context.Context, sc store.Scope, own model.Filter, runRef string) (bool, error) {
	if runRef == "" {
		return own.Op == model.OpEqOrUnset, nil
	}
	repo, err := sc.Ext(runKind)
	if err != nil {
		return false, err
	}
	// A run not found (yet) answers store.ErrNotFound, never a remembered false: the
	// stream asks again, so a run the caller has just started is not hidden for good.
	rec, err := findRunRec(ctx, repo, runRef)
	if err != nil {
		return false, err
	}
	return readsRun(own, rec), nil
}

// runtimePermissions are the operate permissions, appended to the module's set.
func runtimePermissions() []auth.Permission {
	return []auth.Permission{permRunRead, permRunWrite, permRunAdmin, permRunStop, permRunOutput, permRunGit, permOversightRead}
}

// oversightReads reports whether the caller reads other people's sessions for what they are
// (permOversightRead on res), which only Business oversight gives.
func (m *Module) oversightReads(ctx context.Context, mc api.ModuleContext, res auth.ResourceAttrs) bool {
	return m.overseesOthers() && mc.Admits(ctx, permOversightRead, res)
}

// sessionsListed is readableRuns for a read of what sessions are, never what they hold: the
// session list, one session's metadata, the live rows and the live stream. Under oversight a
// caller who reads sessions for what they are (oversightReads) reaches every session there;
// what a session holds stays its launcher's on the routes that serve it (readsContent), and
// the live plane keeps a frame's words to a reader of the run's output.
func (m *Module) sessionsListed(ctx context.Context, mc api.ModuleContext) (model.Filter, bool) {
	own, ownOnly := m.readableRuns(ctx, mc)
	if ownOnly && m.oversightReads(ctx, mc, mc.Resource) {
		return model.Filter{}, false
	}
	return own, ownOnly
}

// runtimeRoutes mounts the operate endpoints under /v1/m/sessions/.
func (m *Module) runtimeRoutes(reg api.RouteRegistrar) {
	// A launch by a person confined to a department starts the session in that department
	// (createRunInternal), so the route names it as the launch's workspace: without one
	// refused every launch of a confined person as a tenant-level write. An
	// unconfined caller keeps the tenant admission it had.
	create := reg
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		create = scoped.WithCollectionScope(api.CollectionScopeRef{PrincipalWorkspace: true})
	}
	create = ownedRunRoutes{RouteRegistrar: moneyRoutes{RouteRegistrar: create, m: m}, m: m}
	reg = ownedRunRoutes{RouteRegistrar: moneyRoutes{RouteRegistrar: reg, m: m}, m: m}
	reg.Handle("GET", "/git-attribution-settings", permRunRead, m.handleGitAttributionSettings)
	reg.Handle("PUT", "/git-attribution-settings", permRunAdmin, m.handleGitAttributionSettings)
	// run_ref is a tenant-unique public reference, not the run row's primary ID.
	// Every point route authorizes its stored core workspace before runtime access.
	runEntity := api.EntityRef{
		Kind: runKind, IDParam: "ref", LookupColumn: colRunRef,
		ResourceKind:    permRunRead.Resource(),
		WorkspaceColumn: colRunAuthzWorkspaceID, ConcealDeniedAsNotFound: true,
	}
	create.Handle("POST", "/runs", permRunWrite, m.handleCreateRun)
	reg.Handle("GET", "/runs", permRunRead, m.handleListRuns)
	reg.Handle("GET", "/conversation-candidates", permRunOutput, m.handleConversationCandidates)
	reg.Handle("GET", "/limit-resume-settings", permRunRead, m.handleLimitResumeSettings)
	reg.Handle("PUT", "/limit-resume-settings", permRunWrite, m.handleLimitResumeSettings)
	// The tools a run can name, from the engine's one table (tools_api.go).
	reg.Handle("GET", "/tools", permRunRead, m.handleListTools)
	// What the runs the caller may read used, totaled by model, account, provider or tool. It
	// asks what GET /runs asks, since it totals those rows: everybody who starts sessions reads
	// their own usage, a member too, without what it cost (run_money.go).
	reg.Handle("GET", "/usage", permRunRead, m.handleRunUsage)
	// The uses of each governed connection per person, from the record (CS-12).
	reg.Handle("GET", "/usage/connections", permRunRead, m.handleConnectionUsage)
	// The caller's own uses of the secrets the store opened for them, from the record's counts.
	reg.Handle("GET", "/usage/secrets", permRunRead, m.handleSecretUsage)
	// The limits the server sets per person (usage_limits.go): everyone reads, sets and
	// removes their own, so the routes ask the read permission, as the person's own devices
	// and pins do; the handlers ask sessions:run:admin for anyone else's.
	reg.Handle("GET", "/usage/limits", permRunRead, m.handlePersonLimits)
	reg.Handle("PUT", "/usage/limits", permRunRead, m.handleSetPersonLimit)
	reg.Handle("DELETE", "/usage/limits/{id}", permRunRead, m.handleRemovePersonLimit)
	// The cockpit: the caller's own sessions in work, each with what it needs from them,
	// and their counts (runs_in_work.go). Olivares AI Engineer (core/api placedRoutes).
	reg.Handle("GET", "/cockpit", permRunRead, m.handleRunsInWork)
	// The issue or pull request a start names (session_source_item.go), read with the
	// approved repository binding; it changes nothing on the host.
	reg.Handle("GET", "/source-items", permRunWrite, m.handleSourceItem)
	// The mask of variables an administrator forwarded to sessions by hand, in the homes other
	// people's sessions run in (tool_files_forwarded.go); tenant administration, as env_allow.
	reg.Handle("POST", "/forwarded-variables/mask", permRunWrite, m.handleMaskForwardedVariables)
	// Giving up the mask of a session's tool files that cannot complete (tool_files_giveup.go);
	// tenant administration.
	reg.Handle("POST", "/tool-file-masks/give-up", permRunWrite, m.handleGiveUpRunMask)
	reg.HandleEntity("GET", "/runs/{ref}", permRunRead, runEntity, m.handleGetRun)
	// The terminal of a session that works in a folder of its own (terminal_run.go).
	m.runTerminalRoutes(reg, runEntity)
	m.runGitTrustRoutes(reg, runEntity)
	// Output refusals are 403 only for callers who can read this stored run: who hold the
	// read and reach the run by its owner rule (disclosesRun).
	outputEntity := runEntity
	outputEntity.DeniedReadPermission = permRunRead
	outputEntity.DeniedReadReaches = m.disclosesRun
	reg.HandleEntity("GET", "/runs/{ref}/events", permRunOutput, outputEntity, m.handleRunEvents)
	reg.HandleEntity("GET", "/runs/{ref}/attach", permRunOutput, outputEntity, m.handleAttachRun)
	// What the session changed in its folder (run_changes.go): read-only, nothing executed.
	reg.HandleEntity("GET", "/runs/{ref}/changes", permRunOutput, outputEntity, m.handleRunChanges)
	reg.HandleEntity("GET", "/runs/{ref}/changes/file", permRunOutput, outputEntity, m.handleRunChangedFile)
	// What the session made, without the engine's own copies (blueprint API 9).
	reg.HandleEntity("GET", "/runs/{ref}/outputs", permRunOutput, outputEntity, m.handleRunOutputs)
	reg.HandleEntity("GET", "/runs/{ref}/outputs/file", permRunOutput, outputEntity, m.handleRunOutputFile)
	// What each turn changed, and the folder put back as it was before one
	// (run_checkpoints.go): snapshots of the engine's own, nothing executed in the folder.
	reg.HandleEntity("GET", "/runs/{ref}/checkpoints", permRunOutput, outputEntity, m.handleRunCheckpoints)
	reg.HandleEntity("GET", "/runs/{ref}/git", permRunOutput, outputEntity, m.handleRunGit)
	// What the branch of the session's own worktree holds against where it began
	// (run_worktree_diff.go): committed objects only, plumbing git, read-only.
	reg.HandleEntity("GET", "/runs/{ref}/diff", permRunOutput, outputEntity, m.handleRunWorktreeDiff)
	reg.HandleEntity("GET", "/runs/{ref}/diff/file", permRunOutput, outputEntity, m.handleRunWorktreeDiffFile)
	// The ports the session's own processes listen on (preview.go).
	reg.HandleEntity("GET", "/runs/{ref}/preview", permRunRead, runEntity, m.handleRunPreviewPorts)
	// The summary a handoff to another tool would start from (session_handoff.go):
	// generated, read-only, for the person to review.
	reg.HandleEntity("GET", "/runs/{ref}/handoff", permRunOutput, outputEntity, m.handleHandoffPreview)
	// What the session's tool is doing, from the transcript it keeps (session_activity.go):
	// its agents, background tasks, changed files, task list and context. Read-only.
	reg.HandleEntity("GET", "/runs/{ref}/activity", permRunOutput, outputEntity, m.handleRunActivity)
	reg.HandleEntity("GET", "/runs/{ref}/activity/agents/{agent}", permRunOutput, outputEntity, m.handleRunAgentTranscript)
	// What a conversation row opens to (session_activity_call.go): one call whole, its
	// result a page at a time, and a subagent's records as conversation lines or live SSE stream. Read-only.
	reg.HandleEntity("GET", "/runs/{ref}/activity/agents/{agent}/lines", permRunOutput, outputEntity, m.handleRunAgentLines)
	reg.HandleEntity("GET", "/runs/{ref}/activity/agents/{agent}/stream", permRunOutput, outputEntity, m.handleRunAgentStream)
	reg.HandleEntity("GET", "/runs/{ref}/activity/calls/{call}", permRunOutput, outputEntity, m.handleRunActivityCall)
	// The messages of the session, from the same transcript (session_messages.go): its
	// index, its search and a time anchor, in pages. Read-only.
	reg.HandleEntity("GET", "/runs/{ref}/messages", permRunOutput, outputEntity, m.handleRunMessages)
	// The messages lined up for the session's next turns (run_queue.go): what the people
	// who may message it typed, so the same read as its transcript.
	reg.HandleEntity("GET", "/runs/{ref}/queue", permRunOutput, outputEntity, m.handleRunQueueGet)
	// Readers may learn a denied action as 403. Foreign, unreadable, unreached and
	// absent runs retain the same concealed 404.
	runEntity.DeniedReadPermission = permRunRead
	runEntity.DeniedReadReaches = m.disclosesRun
	reg.HandleEntity("POST", "/runs/{ref}/checkpoints/{seq}/rewind", permRunGit, runEntity, m.handleRunRewind)
	reg.HandleEntity("POST", "/runs/{ref}/git/stage", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/unstage", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/commit", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/merge", permRunGit, runEntity, m.handleRunWorktreeMerge)
	reg.HandleEntity("POST", "/runs/{ref}/git/branch", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/init", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/resolve", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/continue", permRunGit, runEntity, m.handleRunGit)
	reg.HandleEntity("POST", "/runs/{ref}/git/abort", permRunGit, runEntity, m.handleRunGit)
	// Resolve with the agent also asks sessions:run:write in the handler: it sends a turn.
	reg.HandleEntity("POST", "/runs/{ref}/git/resolve-with-agent", permRunGit, runEntity, m.handleRunGit)
	// The commands, skills and agents the session's tool reports (tool_commands.go). A GET
	// that asks the tool through the session's stdin, as an interrupt does: write.
	reg.HandleEntity("GET", "/runs/{ref}/commands", permRunWrite, runEntity, m.handleRunCommands)
	reg.HandleEntity("POST", "/runs/{ref}/input", permRunWrite, runEntity, m.handleRunInput)
	// Lining messages up while the tool works, and steering one into the running turn
	// (run_queue.go): the same write permission and edition rule as /input.
	reg.HandleEntity("POST", "/runs/{ref}/queue", permRunWrite, runEntity, m.handleRunQueueAdd)
	reg.HandleEntity("PUT", "/runs/{ref}/queue", permRunWrite, runEntity, m.handleRunQueueOrder)
	reg.HandleEntity("PATCH", "/runs/{ref}/queue/{id}", permRunWrite, runEntity, m.handleRunQueueEdit)
	reg.HandleEntity("DELETE", "/runs/{ref}/queue/{id}", permRunWrite, runEntity, m.handleRunQueueRemove)
	reg.HandleEntity("POST", "/runs/{ref}/queue/{id}/steer", permRunWrite, runEntity, m.handleRunQueueSteer)
	// Images attached to a message (run_attachment.go): stored with the session under
	// the tenant, delivered to the tool by /input, shown again by the GET.
	reg.HandleEntity("POST", "/runs/{ref}/attachments", permRunWrite, runEntity, m.handleRunAttachmentUpload)
	reg.HandleEntity("GET", "/runs/{ref}/attachments/{id}", permRunOutput, outputEntity, m.handleRunAttachmentGet)
	reg.HandleEntity("POST", "/runs/{ref}/interrupt", permRunWrite, runEntity, m.handleInterruptRun)
	reg.HandleEntity("POST", "/runs/{ref}/tasks/{task}/stop", permRunWrite, runEntity, m.handleStopRunTask)
	reg.HandleEntity("POST", "/runs/{ref}/stop", permRunStop, runEntity, m.handleStopRun)
	reg.HandleEntity("POST", "/runs/{ref}/resume", permRunWrite, runEntity, m.handleResumeRun)
	// Rebinds a stopped session to another profile of its tool, carrying the tool's
	// own conversation state (session_move.go). It starts nothing.
	reg.HandleEntity("POST", "/runs/{ref}/move", permRunWrite, runEntity, m.handleMoveRun)
	// Hot mid-session model, effort and provider switch with dry_run preview (runtime_switch.go).
	reg.HandleEntity("POST", "/runs/{ref}/switch", permRunWrite, runEntity, m.handleSwitchRun)
	// The caller's own pins (run_pin.go): a pinned session stays first in THIS
	// person's list, on the server, following them across browsers and devices.
	// READ permission on purpose — a pin is interface state, not a session
	// mutation (the favorites rule, modules/consoleviews/favorites.go) — and it
	// is not ledgered. Unreadable runs keep the concealed 404 of the entity.
	reg.HandleEntity("POST", "/runs/{ref}/pin", permRunRead, runEntity, m.handlePinRun)
	reg.HandleEntity("DELETE", "/runs/{ref}/pin", permRunRead, runEntity, m.handleUnpinRun)
	// The caller's own snooze, done and unread marks (run_mark.go), by the pin's rules.
	reg.HandleEntity("POST", "/runs/{ref}/snooze", permRunRead, runEntity, m.handleSnoozeRun)
	reg.HandleEntity("DELETE", "/runs/{ref}/snooze", permRunRead, runEntity, m.handleUnsnoozeRun)
	reg.HandleEntity("POST", "/runs/{ref}/done", permRunRead, runEntity, m.handleDoneRun)
	reg.HandleEntity("DELETE", "/runs/{ref}/done", permRunRead, runEntity, m.handleUndoneRun)
	// POST marks the run unread for the caller; DELETE marks it read (they have seen it).
	reg.HandleEntity("POST", "/runs/{ref}/unread", permRunRead, runEntity, m.handleUnreadRun)
	reg.HandleEntity("DELETE", "/runs/{ref}/unread", permRunRead, runEntity, m.handleReadRun)
	// Starts a NEW session in another profile, linked to this one, from a reviewed
	// summary and the attached transcript (session_handoff.go).
	reg.HandleEntity("POST", "/runs/{ref}/handoff", permRunWrite, runEntity, m.handleHandoffRun)
	reg.HandleEntity("PUT", "/runs/{ref}/peers", permRunWrite, runEntity, m.handleSetRunPeers)
	// The session's own name and archived mark (run_name_archive.go): one value on
	// the run that every reader sees, so WRITE and ledgered, unlike a pin.
	reg.HandleEntity("PUT", "/runs/{ref}/name", permRunWrite, runEntity, m.handleSetRunName)
	// Its title, cut from the first message (run_title.go); the handler also asks for output read.
	reg.HandleEntity("POST", "/runs/{ref}/title", permRunWrite, runEntity, m.handleGenerateRunTitle)
	reg.HandleEntity("POST", "/runs/{ref}/archive", permRunWrite, runEntity, m.handleArchiveRun)
	reg.HandleEntity("DELETE", "/runs/{ref}/archive", permRunWrite, runEntity, m.handleUnarchiveRun)
	// A browser preview sends the person's requests into the session's app.
	reg.HandleEntity("POST", "/runs/{ref}/preview", permRunWrite, runEntity, m.handleOpenRunPreview)
	reg.HandleEntity("POST", "/runs/{ref}/cleanup", permRunWrite, runEntity, m.handleCleanupRun)
	reg.HandleEntity("DELETE", "/runs/{ref}", permRunWrite, runEntity, m.handleDeleteRun)
}

func (m *Module) handleCreateRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("runtime not available"))
		return
	}
	var body createRunRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	idemKey, hasIdemKey, err := parseRunIdempotencyKey(r)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var idemClaim *runIdempotencyClaim
	if hasIdemKey {
		fp, err := runCreateRequestFingerprint(body)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		scope := runCreateIdempotencyScopeFor(mc.Tenant, mc.Principal, idemKey)
		claim, replay, err := m.runCreates.claim(r.Context(), m.now, scope, fp)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			writeRunErr(w, r, err)
			return
		}
		if replay != nil {
			w.Header().Set(runIdempotencyReplayedHeader, "true")
			if replay.location != "" {
				w.Header().Set("Location", replay.location)
			}
			writeJSON(w, replay.status, json.RawMessage(replay.body))
			return
		}
		idemClaim = claim
		defer idemClaim.abort()
	}
	// Refuse a name the rename refuses, one a session of the caller already holds, and a known
	// runner mismatch, before resolving (and possibly creating) the default profile:
	// a refused launch leaves nothing behind. In-process launches repeat these
	// checks in createRunInternal.
	if err := checkRunName(strings.TrimSpace(body.Name)); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if err := m.refuseHeldRunName(r.Context(), mc.Tenant, nameOwnerOfCaller(mc.Principal), strings.TrimSpace(body.Name)); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if body.ImportConversationID != "" && !m.mayImportConversations(r.Context(), mc) {
		writeRunErr(w, r, forbiddenErr("reading tool accounts and session output is required to import conversations"))
		return
	}
	if body.RunOn != "" {
		if _, err := m.checkRunPlacement(r.Context(), mc.Tenant, body.RunOn, mc.Principal); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	if tplID := strings.TrimSpace(body.TemplateID); tplID != "" && tplID != EditsAndCommandsRef {
		isCommunityDefault := false
		if m.Data != nil {
			if dto, err := m.loadTemplate(launchConfig(r.Context()), mc.Tenant, tplID); err == nil && dto.Builtin && dto.Name == EditsAndCommandsTemplate {
				isCommunityDefault = true
			}
		}
		if !isCommunityDefault {
			if err := mc.GatedRouteEdition(http.MethodPost, "/v1/m/sessions/templates"); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
	}
	if err := m.refuseRemoteInputs(CreateRunParams{RunOn: body.RunOn, GitRead: body.GitRead, Credentials: body.Credentials, Worktree: body.Worktree, WorktreeFrom: body.WorktreeFrom, WorkspaceRef: body.WorkspaceRef, RepositoryURL: body.RepositoryURL, Isolation: Isolation(body.Isolation), Transport: Transport(body.Transport)}); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if err := m.refuseUnsupportedIsolation(r.Context(), Isolation(body.Isolation)); err != nil {
		writeRunErr(w, r, err)
		return
	}
	// "The default works" (NEXT-COMMON): a launch that names no profile runs under the
	// one the engine resolves for Claude Code, the default tool, exactly as `session
	// start` and the console's first session do (provider_profile_resolve.go). Resolving
	// may create that profile, so it needs the caller's profile write; without it the
	// refusal below stands.
	//
	// An import that names no profile continues a conversation of this server's own tool
	// login (handleConversationCandidates): the tool is the one whose login holds it.
	//
	// A caller who may not write profiles starts so only on a key of their own that the
	// decision names (launchOwnKey), its profile made on first use; anything else keeps the
	// refusal below.
	driver := providerDriverClaude
	if body.Driver != "" {
		if body.ProviderProfileRef != "" || body.ImportConversationID != "" {
			writeJSON(w, http.StatusBadRequest, errorBody("driver names the tool of a session that names no provider profile and imports no conversation"))
			return
		}
		d, _, err := resolveDriver(body.Driver)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		driver = d
	}
	if body.ProviderProfileRef == "" && m.mayWriteProfiles(r.Context(), mc) {
		if body.ImportConversationID != "" && m.ServerToolLogin != nil {
			home, _ := m.ServerToolLogin(r.Context(), mc.Tenant, providerDriverCodex)
			driver = importConversationDriver(r.Context(), home, body.ImportConversationID)
		}
		got, err := m.decideLaunch(r.Context(), mc, driver, launchResolve)
		if err != nil {
			writeLaunchErr(w, r, err)
			return
		}
		body.ProviderProfileRef = got.Profile.Ref
	} else if body.ProviderProfileRef == "" && body.ImportConversationID == "" {
		got, err := m.decideLaunch(r.Context(), mc, driver, launchOwnKey)
		if err != nil {
			writeLaunchErr(w, r, err)
			return
		}
		body.ProviderProfileRef = got.Profile.Ref
	}
	// A new folder of the session's own names no folder: the two do not combine.
	if body.NewFolder && strings.TrimSpace(body.WorkspaceRef) != "" {
		writeJSON(w, http.StatusBadRequest, errorBody("new_folder starts the session in a folder of its own: it takes no workspace_ref"))
		return
	}
	// A session that names no folder, repository or template starts in its launcher's
	// own folder (personal_folder.go), where Landlock limits its writes, instead of an
	// empty temporary directory, unless it asked for a new folder of its own
	// (new_folder). A node without one keeps the temporary directory.
	if !body.NewFolder && body.WorkspaceRef == "" && body.RepositoryURL == "" && body.SourceURL == "" && body.TemplateID == "" && body.RunOn == "" && !body.Worktree {
		ref, err := m.ensurePersonalFolder(folderRegistryContext(r.Context(), mc), mc.Tenant, mc.Principal)
		if err != nil {
			m.warnf("sessions: could not make the personal folder", "err", redactErr(err))
		}
		body.WorkspaceRef = ref
	}
	credential, _ := auth.QueuedCredentialFrom(mc.Principal)
	dto, err := m.createRun(r.Context(), mc.Tenant, CreateRunParams{
		queuedCredential:     credential,
		Name:                 body.Name,
		ImportConversationID: body.ImportConversationID,
		RepositoryURL:        body.RepositoryURL, RepositoryRef: body.RepositoryRef, CostCapMicroUSD: body.CostCapMicroUSD, TimeoutSeconds: body.TimeoutSeconds,
		Transport:      Transport(body.Transport),
		PermissionMode: body.PermissionMode,
		Effort:         body.Effort,
		Model:          body.Model,
		FastMode:       body.FastMode,
		ServiceTier:    body.ServiceTier,
		WorkspaceRef:   body.WorkspaceRef,
		Worktree:       body.Worktree,
		NoSetup:        body.NoSetup,
		WorktreeFrom:   body.WorktreeFrom,
		FromCheckpoint: body.FromCheckpoint,
		SourceURL:      body.SourceURL,
		TemplateID:     body.TemplateID,
		Isolation:      Isolation(body.Isolation),
		EnvAllow:       body.EnvAllow,
		SecretEnv:      body.SecretEnv,
		GitRead:        body.GitRead,
		Credentials:    body.Credentials,
		RunOn:          body.RunOn,
		// The profile is a REFERENCE; its homes are resolved and validated on the
		// server. The DTO has no field for a home, an environment or a snapshot.
		ProviderProfileRef: body.ProviderProfileRef,
		Actor:              mc.Principal.Actor(),
		ActorKind:          mc.Principal.ActorKind(),
		// Server-set from the AUTHENTICATED identity, never from the body: the DTO
		// has no agent_ref field and must not grow one (confused-deputy).
		AgentRef: mc.Principal.AgentIdentity,
		// An agent's start is held to the template revision it was admitted under, set by
		// the server on its own request (WithAgentStart), never by the body.
		ExpectedTemplateVersion: AgentStartTemplateVersion(r.Context(), body.TemplateID),
		// Asked after the template merge, only if the effective terms need them.
		asks: m.callerQuestions(r.Context(), mc),
	})
	if err != nil {
		writeLaunchErr(w, r, err)
		return
	}
	if dto.State == stateWaitingApproval {
		location := "/v1/m/governance/approvals/" + dto.ApprovalRef
		idemClaim.complete(http.StatusAccepted, location, dto)
		w.Header().Set("Location", location)
		writeJSON(w, http.StatusAccepted, dto)
		return
	}
	idemClaim.complete(http.StatusCreated, "", dto)
	writeJSON(w, http.StatusCreated, dto)
}

// writeLaunchErr answers a session start that failed. A start whose tool account or key is
// gone says which and what to do, not a bare «not found» (the console shows the message as
// it is); any other error is answered as writeRunErr answers it.
func writeLaunchErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrProfileNotFound):
		writeJSON(w, http.StatusNotFound, errorBody("The AI tool account chosen for this session no longer exists. Choose another for the session, or add a key in Providers."))
	case errors.Is(err, ErrProviderRecordNotFound):
		writeJSON(w, http.StatusNotFound, errorBody("The provider key of the AI tool account chosen for this session no longer exists. Add a key in Providers, or choose another account for the session."))
	default:
		writeRunErr(w, r, err)
	}
}

// mayWriteProfiles reports whether the authenticated caller may create provider
// profiles in this tenant. No authorizer wired is a no.
func (m *Module) mayWriteProfiles(ctx context.Context, mc api.ModuleContext) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{
		Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: permProfileWrite, Resource: auth.ResourceFor(permProfileWrite),
	}).Allow
}

// callerQuestions are the authenticated caller's two launch questions, each asked
// at most once, and only when a launch or resume asks it (CreateRunParams.asks).
func (m *Module) callerQuestions(ctx context.Context, mc api.ModuleContext) callerAsks {
	return callerAsks{
		runUnrestricted: sync.OnceValue(func() bool { return m.mayRunUnrestricted(ctx, mc) }),
		secretEnv:       sync.OnceValue(func() bool { return m.mayUseSecretEnv(ctx, mc) }),
		grantedSecrets:  m.askGrantedSecrets(mc.Tenant, mc.Principal),
		belowEdition:    m.askSecretsBelowEdition(mc.Tenant, mc.Principal),
		person:          auth.PersonRefOf(mc.Principal),
		attachesSecrets: sync.OnceValue(m.askAttachesSecrets(ctx, mc.Tenant, mc.Principal)),
		secretStepUp:    func() error { return secretStepUp(ctx, mc.Principal) },
		profileAccess:   m.askProfileAccess(ctx, mc.Tenant, mc.Principal),
		modelAccess:     m.askModelAccess(ctx, mc.Tenant, mc.Principal),
		userGroups:      mc.Principal.RestrictingGroupsIn(mc.Tenant),
		standing:        m.askStanding(ctx, mc.Tenant, mc.Principal),
		workspaceRights: m.askWorkspaceRights(ctx, mc.Tenant, mc.Principal, func(q auth.Request) bool { return mc.Admission != nil && mc.Admission(ctx, q) }),
		folderHeld:      m.askFolderHeld(mc.Tenant, mc.Principal, mc.Admission),
		folderAsOf:      m.rt.folderRights.changes.Load(),
		networkAccess:   m.askNetworkAccess(ctx, mc.Tenant, mc.Principal),
		providerReach: func(askCtx context.Context, rec ProviderRecord) ProviderReach {
			return m.providerReachFor(askCtx, mc, rec)
		},
	}
}

// mayRunUnrestricted reports whether the authenticated caller may choose the
// "full" preset: run administration in this tenant, and not confined to one
// workspace. No authorizer wired is a no.
func (m *Module) mayRunUnrestricted(ctx context.Context, mc api.ModuleContext) bool {
	return m.principalMayRunUnrestricted(ctx, mc.Tenant, mc.Principal)
}

// principalMayRunUnrestricted is that one question for any principal: the caller of
// a launch or resume, or the launcher of a queued launch as it is restored, CURRENT,
// when its approval arrives (Root on first-hour check).
func (m *Module) principalMayRunUnrestricted(ctx context.Context, tenant model.TenantID, p auth.Principal) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{
		Principal: p, Tenant: tenant,
		Permission: permRunAdmin, Resource: auth.ResourceFor(permRunAdmin),
	}).Allow
}

// principalAsks is the questions a resume or launch asks about a principal that is
// not the request's caller: a queued launch's restored launcher, or the engine's own resume.
func (m *Module) principalAsks(ctx context.Context, tenant model.TenantID, p auth.Principal) callerAsks {
	return callerAsks{
		runUnrestricted: func() bool { return m.principalMayRunUnrestricted(ctx, tenant, p) },
		secretEnv:       func() bool { return m.principalMayUseSecretEnv(ctx, tenant, p) },
		grantedSecrets:  m.askGrantedSecrets(tenant, p),
		belowEdition:    m.askSecretsBelowEdition(tenant, p),
		person:          auth.PersonRefOf(p),
		attachesSecrets: m.askAttachesSecrets(ctx, tenant, p),
		secretStepUp:    func() error { return unattendedSecretStepUp(p) },
		profileAccess:   m.askProfileAccess(ctx, tenant, p),
		modelAccess:     m.askModelAccess(ctx, tenant, p),
		userGroups:      p.RestrictingGroupsIn(tenant),
		standing:        m.askStanding(ctx, tenant, p),
		workspaceRights: m.askWorkspaceRights(ctx, tenant, p, func(q auth.Request) bool {
			return m.WorkAuthorizer != nil && m.WorkAuthorizer.Authorize(ctx, q).Allow
		}),
		folderHeld:    m.askFolderHeld(tenant, p, nil),
		folderAsOf:    m.rt.folderRights.changes.Load(),
		networkAccess: m.askNetworkAccess(ctx, tenant, p),
		providerReach: func(askCtx context.Context, rec ProviderRecord) ProviderReach {
			return m.providerReachFor(askCtx, api.ModuleContext{Tenant: tenant, Principal: p}, rec)
		},
	}
}

// mayUseSecretEnv reports whether the authenticated caller may give vault secrets
// to a session: tenant administration, the permission the vault's tenant scope
// already requires (core/api handlers_secrets.go), and not confined to one
// workspace. No authorizer wired is a no.
func (m *Module) mayUseSecretEnv(ctx context.Context, mc api.ModuleContext) bool {
	return m.principalMayUseSecretEnv(ctx, mc.Tenant, mc.Principal)
}

// principalMayUseSecretEnv is that one question for any principal: the caller of a
// launch or resume, or the launcher of a queued launch as it is restored, CURRENT,
// when its approval arrives (SR2 on 834b0c8c).
func (m *Module) principalMayUseSecretEnv(ctx context.Context, tenant model.TenantID, p auth.Principal) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	const tenantAdmin = auth.Permission("tenant:admin")
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{
		Principal: p, Tenant: tenant,
		Permission: tenantAdmin, Resource: auth.ResourceFor(tenantAdmin),
	}).Allow
}

// A derived-state run list on the recency page reads the stored-running set a store
// page at a time and cuts to the page size a plain list would have: the default,
// or the limit clamped to the store's largest page.
const (
	runListScanPage     = 1000
	runListDefaultLimit = 100
)

// runsDisplayedAs returns every run matching q whose displayed state is state
// (running or idle), newest first. The recency page has no cursor, so the stored
// running set is read in id order a store page at a time until it is exhausted:
// no ceiling, so no run is left unlooked-at. q must already narrow to stored running.
func (m *Module) runsDisplayedAs(ctx context.Context, repo store.GenericRepo, q model.Query, state string) ([]model.Record, error) {
	q.Sort, q.Cursor, q.Limit = nil, "", runListScanPage
	var kept []model.Record
	for {
		recs, page, err := repo.List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			if m.deriveRunState(rec) == state {
				kept = append(kept, rec)
			}
		}
		if !page.HasMore {
			break
		}
		if page.Cursor == "" {
			// An id-ordered page always carries one. Stopping here would answer
			// "there are no more" for rows that were never read.
			return nil, errors.New("sessions: run list page has more rows and no cursor")
		}
		q.Cursor = page.Cursor
	}
	// The id walk keeps ties in id order; the stable sort keeps them there, which is
	// the store's own order for the recency page (created_at DESC, id ASC).
	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].String(model.ColCreatedAt) > kept[j].String(model.ColCreatedAt)
	})
	return kept, nil
}

func (m *Module) handleListRuns(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	selection, proceed := m.editionRunListFilter(w, r)
	if !proceed {
		return
	}
	q := listQuery(r)
	if selection != nil {
		q.Filters = append(q.Filters, *selection)
	}
	if r.URL.Query().Get("pagination") != "cursor" {
		q.Cursor = ""
		q.Sort = []model.Sort{{Column: model.ColCreatedAt, Desc: true}}
	}
	// state and provider_profile_ref narrow IN THE STORE, for the reason given at
	// claude_session_id below: this endpoint pages by recency, so a filter applied
	// after the read answers "among the N most recent runs". A dispatcher counting
	// the running sessions of one account asks about the OLDEST runs, the ones a
	// post-filter loses first. A ref nobody holds is an empty list, not an error.
	//
	// Every state is a stored value except two: running and idle are both stored
	// as running, and deriveRunState tells them apart from the last activity and from
	// the live handle's wait for input, which is memory no predicate can see. The
	// store narrows to stored running and deriveRunState, the one rule, decides.
	// Optional rail/scope and oversight audit-mode filters.
	// own_only=true or scope=mine restricts GET /runs to the caller's own sessions even for
	// administrators under Business oversight, avoiding passive oversight ledger bloat.
	forceOwnOnly, auditMode, listFilterErr := parseRunListScopeParams(r.URL.Query())
	if listFilterErr != nil {
		writeRunErr(w, r, listFilterErr)
		return
	}
	// The caller's own runs, before every other narrowing and the store read.
	var own model.Filter
	var ownOnly bool
	if forceOwnOnly {
		if mc.Principal.UserID.IsZero() && !tokenOwnsRuns(mc.Principal) {
			writeJSON(w, http.StatusOK, listResponse[runDTO]{Items: []runDTO{}})
			return
		}
		own, ownOnly = ownRunsOf(mc.Principal), true
	} else {
		own, ownOnly = m.sessionsListed(auth.WithAuthorizationRecording(r.Context(), nil), mc)
	}
	if ownOnly {
		q.Filters = append(q.Filters, storeFilters(own)...)
	}
	if ref := r.URL.Query().Get("provider_profile_ref"); ref != "" {
		q.Filters = append(q.Filters, eq(colRunProfileID, ref))
	}
	// department narrows in the store to the sessions of one department: who used what per
	// department is Business's, so below it the narrowing is refused with the
	// edition that holds it. It never widens the caller's own scope above.
	department, narrow, narrowErr := departmentQuery(r.URL.Query())
	if narrowErr != nil {
		writeRunErr(w, r, narrowErr)
		return
	}
	if narrow != nil {
		if !m.perDepartment() {
			departmentRefusal(w, "Sessions per department")
			return
		}
		q.Filters = append(q.Filters, *narrow)
	}
	// archived narrows in the store too: Settings › Archive lists every archived run,
	// and the archive is the oldest rows, the first a recency page loses.
	switch r.URL.Query().Get("archived") {
	case "":
	case "true":
		q.Filters = append(q.Filters, model.Filter{Column: colRunArchivedAt, Op: model.OpNotNull})
	case "false":
		q.Filters = append(q.Filters, model.Filter{Column: colRunArchivedAt, Op: model.OpIsNull})
	default:
		writeJSON(w, http.StatusBadRequest, errorBody("archived must be true or false"))
		return
	}
	displayed := "" // the derived state to keep, when the request asks for running or idle
	if state := r.URL.Query().Get("state"); state != "" {
		stored := state
		if state == stateRunning || state == stateIdle {
			stored, displayed = stateRunning, state
		}
		q.Filters = append(q.Filters, eq(colState, stored))
	}
	// which runs DRIVE a given observed session — the answer to "did we launch
	// this, or did we only find it?". The join key is the provider's session id: a
	// run's claude_session_id IS the session_ref of the live/timeline tables (the
	// same identity export.go:253 resolves a recording credential through).
	//
	// It is a STORE filter, not a post-filter over the page, and
	// that difference is the whole point. This endpoint pages by RECENCY and ignores
	// the cursor, so a filter applied after the read answers "…among the N most
	// recent runs" while looking like it answered "…among all runs". For a facet over
	// a list the operator is already scrolling, that is a narrowing they can see; for
	// the provenance of ONE session it would be a silent lie — a session launched by
	// a run older than the page would come back with zero rows, and the console would
	// render "discovered" for a session Olivares started itself. Deny-closed applies
	// to answers too: the third answer is "I did not look", never "there is none".
	//
	// A run whose id was never captured (remote-control relays its I/O to Anthropic's
	// cloud, so no init frame reaches the bridge) has NULL here and is matched by no
	// ref — correct: the plane holds no evidence linking it to an observed session.
	//
	// B2: that bare-id lookup is LEGACY. Two homes may announce one id, so for a
	// profile-scoped row the console asks by live_ref instead, and the answer is
	// the run the plane PROVED owns the row (a managed row's run_ref, written by
	// the bridge in the transaction that bound the id). An observed, source or
	// legacy row has no proven run: the answer is none, never "the first match".
	if ref := r.URL.Query().Get("claude_session_id"); ref != "" {
		// LEGACY runs only (no persisted profile). A profiled run also records the id
		// it captured, but that id is scoped to its profile: answering it here would
		// let a legacy row borrow a profiled run — or the reverse — on a bare string
		// two homes may share. A profiled run is found through its live_ref.
		q.Filters = append(q.Filters, eq(colClaudeSessionID, ref), model.Filter{Column: colRunProfileID, Op: model.OpIsNull})
	}
	out := listResponse[runDTO]{Items: []runDTO{}}
	if raw := r.URL.Query().Get("live_ref"); raw != "" {
		id, ok := parseLiveRef(raw)
		if !ok {
			writeJSON(w, http.StatusOK, out)
			return
		}
		runRef := ""
		err := mc.Data.View(r.Context(), func(sc store.Scope) error {
			rec, err := findLiveByID(r.Context(), sc, id)
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if attributionOf(rec.String(colObservationScope)) == attributionManaged {
				runRef = rec.String(colLiveRunRef)
			}
			return nil
		})
		if err != nil {
			writeStoreError(w, r, err)
			return
		}
		if runRef == "" {
			writeJSON(w, http.StatusOK, out)
			return
		}
		q.Filters = append(q.Filters, eq(colRunRef, runRef))
	}
	var shown []model.Record
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		// Cursor mode keeps the store's page: a page whose rows derive to the other
		// state is short, even empty, and the cursor still reaches every row.
		var recs []model.Record
		if byRecency := displayed != "" && len(q.Sort) > 0; byRecency {
			if recs, err = m.runsDisplayedAs(r.Context(), repo, q, displayed); err != nil {
				return err
			}
			limit := min(q.Limit, runListScanPage) // the store's own clamp
			if limit <= 0 {
				limit = runListDefaultLimit
			}
			if len(recs) > limit {
				recs, out.HasMore = recs[:limit], true
			}
		} else {
			var page model.Page
			if recs, page, err = repo.List(r.Context(), q); err != nil {
				return err
			}
			out.HasMore, out.Cursor = page.HasMore, page.Cursor
		}
		// A department narrowing holds every row to that department: a Scope confined to
		// a department selects its own department's rows whatever the filter on that column
		// says, and another department's list is then empty, never the caller's own.
		recs = runsOfDepartment(recs, department)
		// The caller's own pins (run_pin.go) mark their rows. The page's order is
		// the published one; each client puts its pinned rows first.
		pins, err := ownRunPinAts(r.Context(), sc, mc.Principal.Actor())
		if err != nil {
			return err
		}
		// A list narrowed to one session (live_ref, claude_session_id) answers for
		// that session alone, a cursor traversal already reaches every run once,
		// in ID order, `limit` per page, and a list narrowed by state,
		// provider_profile_ref, department or archived answers the narrowed query alone: the pin append
		// reads rows the store filter never saw, so it must not ride along on a
		// narrowed answer. Any other list also carries the caller's pinned runs
		// the page was too short to reach.
		query := r.URL.Query()
		if selection == nil && query.Get("live_ref") == "" && query.Get("claude_session_id") == "" && query.Get("pagination") != "cursor" &&
			query.Get("state") == "" && query.Get("provider_profile_ref") == "" && !query.Has("department") && query.Get("archived") == "" {
			inPage := make(map[string]bool, len(recs))
			for _, rec := range recs {
				inPage[rec.String(colRunRef)] = true
			}
			extra, err := pinnedRunsOutside(r.Context(), sc, pins, inPage)
			if err != nil {
				return err
			}
			for _, rec := range extra {
				// A pin names a run, not a right to read it.
				if !ownOnly || readsRun(own, rec) {
					recs = append(recs, rec)
				}
			}
		}
		refs := make([]string, 0, len(recs))
		for _, rec := range recs {
			refs = append(refs, rec.String(colRunRef))
		}
		marks, err := ownRunMarks(r.Context(), sc, mc.Principal.Actor(), refs, m.now())
		if err != nil {
			return err
		}
		shown = make([]model.Record, 0, len(recs))
		for _, rec := range recs {
			dto := m.toRunDTO(rec)
			if displayed != "" && dto.State != displayed {
				continue
			}
			decorateRunPin(&dto, rec, pins)
			decorateRunMark(&dto, rec, marks)
			dto.WorkLeaseState = runWorkLeaseState(r.Context(), sc, rec)
			if (dto.State == stateStopped && (endedByTheEngine(dto.Reason) || dto.ResumeApprovalRef != "" || isBootHibernatedCut(dto.Reason))) || strings.Contains(dto.Reason, approvalCutDetail) {
				if lt, ltErr := lastRunTurn(r.Context(), sc, dto.RunRef); ltErr == nil {
					dto.LastTurn = lt
				}
			}
			out.Items = append(out.Items, dto)
			shown = append(shown, rec)
		}
		m.attachRunFacts(r.Context(), sc, mc.Tenant, out.Items, shown)
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	m.attachSourcedFacts(r.Context(), mc.Tenant, out.Items, shown)
	for i := range out.Items {
		m.showContent(r.Context(), mc, shown[i], &out.Items[i])
	}
	// A page that shows an overseer runs other people started is in the record before it is
	// served (run_oversight_record.go); only oversight lists another person's run here.
	if !ownOnly {
		if err := m.recordRunListOversightMode(r.Context(), mc, shown, "GET /runs", auditMode); err != nil {
			writeStoreError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func parseRunListScopeParams(q interface{ Get(string) string }) (forceOwnOnly bool, auditMode string, err error) {
	rawOwn := strings.ToLower(strings.TrimSpace(q.Get("own_only")))
	switch rawOwn {
	case "", "false", "0":
	case "true", "1":
		forceOwnOnly = true
	default:
		return false, "", badRequest("own_only must be true or false")
	}
	rawScope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	switch rawScope {
	case "":
	case "mine":
		forceOwnOnly = true
	case "org", "organization":
		if rawOwn == "true" || rawOwn == "1" {
			return false, "", badRequest("own_only=true cannot be combined with scope=org")
		}
	default:
		return false, "", badRequest("scope must be mine or org")
	}
	auditMode = strings.ToLower(strings.TrimSpace(q.Get("audit")))
	switch auditMode {
	case "", "open", "poll":
	default:
		return false, "", badRequest("audit must be open or poll")
	}
	return forceOwnOnly, auditMode, nil
}

func (m *Module) handleGetRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("run ref required"))
		return
	}
	// Only this authorized read route may project actual lease state. Shared
	// runtime reads also serve write-only controls and keep the unknown posture.
	var dto runDTO
	var rec model.Record
	// The read rule asks the admission seam, which reads the store: never from inside the
	// read below, where a store of one connection would wait on itself. ownedRunRoutes
	// already enforced and recorded the direct entity gate before calling handleGetRun.
	own, ownOnly := m.sessionsListed(auth.WithAuthorizationRecording(r.Context(), nil), mc)
	err := m.runtimeData(r.Context()).View(r.Context(), mc.Tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err = findRunRec(r.Context(), repo, ref)
		if err != nil {
			return err
		}
		// Another person's run is concealed as absent, like a foreign one.
		if ownOnly && !readsRun(own, rec) {
			return store.ErrNotFound
		}
		dto = m.toRunDTO(rec)
		dto.LastTurn, err = lastRunTurn(r.Context(), sc, ref)
		if err != nil {
			return err
		}
		pins, err := ownRunPinAts(r.Context(), sc, mc.Principal.Actor())
		if err != nil {
			return err
		}
		decorateRunPin(&dto, rec, pins)
		marks, err := ownRunMarks(r.Context(), sc, mc.Principal.Actor(), []string{dto.RunRef}, m.now())
		if err != nil {
			return err
		}
		decorateRunMark(&dto, rec, marks)
		dto.WorkLeaseState = runWorkLeaseState(r.Context(), sc, rec)
		one := []runDTO{dto}
		m.attachRunFacts(r.Context(), sc, mc.Tenant, one, []model.Record{rec})
		dto = one[0]
		return nil
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	one := []runDTO{dto}
	m.attachSourcedFacts(r.Context(), mc.Tenant, one, []model.Record{rec})
	m.showContent(r.Context(), mc, rec, &one[0])
	writeJSON(w, http.StatusOK, one[0])
}

func (m *Module) handleRunEvents(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("run ref required"))
		return
	}
	q := listQuery(r)
	q.Cursor = ""
	q.Sort = []model.Sort{{Column: colEvSeq, Desc: false}}
	out := listResponse[runEventDTO]{Items: []runEventDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		recs, page, err := store.ListInheritedExtension(r.Context(), sc, runEventKind, model.ID(mc.Resource.ID), q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, toRunEventDTO(rec))
		}
		out.HasMore = page.HasMore
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrLineageUnavailable) {
			writeJSON(w, http.StatusServiceUnavailable, errorBody("event lineage unavailable"))
			return
		}
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleRunInput(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	ref := chi.URLParam(r, "ref")
	var body inputRequest
	if !decodeMessageBody(w, r, &body) {
		return
	}
	if body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid request body"))
		return
	}
	if body.ReviewComment != nil {
		if !body.ReviewComment.valid() {
			writeJSON(w, http.StatusBadRequest, errorBody("invalid review_comment: send a path of the diff, a line from 1 and the side original or modified"))
			return
		}
		if len(body.Attachments) > 0 {
			writeJSON(w, http.StatusBadRequest, errorBody("a review comment carries no attachments"))
			return
		}
	}
	commandID, ok := parseCommandID(body.CommandID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorBody("command_id must be a UUID in its canonical lower-case form"))
		return
	}
	if commandID != "" {
		// The input the id names: everything the caller sent but the id and the fence.
		named := body
		named.CommandID, named.WorkLeaseFence = "", nil
		if len(named.Message) > 0 {
			named.Message = json.RawMessage(compactJSON(named.Message))
		}
		input, err := json.Marshal(named)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody("invalid request body"))
			return
		}
		command := newRunCommand(mc.Principal.Actor(), commandID, input)
		if err := m.commandSeen(r.Context(), mc.Tenant, ref, command); err != nil {
			writeInputErr(w, r, err, commandID)
			return
		}
		r = r.WithContext(withRunCommand(r.Context(), command))
	}
	m.adoptQueued(r.Context(), mc.Tenant, ref, mc.Principal)
	var woke bool
	if body.WorkLeaseFence == nil {
		actor, actorKind := controlActor(r.Context(), mc.Principal)
		cred, _ := auth.QueuedCredentialFrom(mc.Principal)
		cred = m.bindResumeCredential(r.Context(), ref, cred)
		principalRef, hasPrincipalRef := mc.Principal.Ref()
		r = r.WithContext(withWakeCaller(r.Context(), wakeCaller{
			actor:           actor,
			actorKind:       actorKind,
			agentIdentity:   mc.Principal.AgentIdentity,
			asks:            m.callerQuestions(r.Context(), mc),
			credential:      cred,
			principalRef:    principalRef,
			hasPrincipalRef: hasPrincipalRef,
			rawText:         body.Text,
			attachments:     body.Attachments,
			commandID:       commandID,
			woke:            &woke,
		}))
	}
	if len(body.Attachments) > 0 {
		m.handleRunInputWithImages(w, r, mc, ref, body, &woke)
		return
	}
	// `text` is the input of a session driven by an OWNED provider protocol: the
	// driver encodes it as that provider's own turn method. It is deliberately a
	// separate field from line/message rather than a reinterpretation of them —
	// those two are raw frames for the Claude stream-json child, and a raw frame
	// must never reach an RPC peer that would read it as a method call.
	//
	// TrimSpace is used only to detect nonblank input. The original content is
	// forwarded, so indentation and newlines are preserved and the work-fenced
	// byte accounting measures the text as submitted.
	if strings.TrimSpace(body.Text) != "" {
		if body.Line != "" || len(body.Message) > 0 {
			writeJSON(w, http.StatusBadRequest, errorBody("send text, or line/message, not both"))
			return
		}
		// A work-bound run reaches its driver through the SAME fence its other
		// controls use. Refusing text here was the reason a work-launched Codex
		// session had no input route at all: the unfenced text form refused it for
		// being work-bound, and the fenced form only spoke raw bytes.
		var err error
		if body.WorkLeaseFence != nil {
			err = m.TextForWork(r.Context(), mc.Tenant, ref, *body.WorkLeaseFence, body.Text)
		} else {
			err = m.sendTextInput(r.Context(), mc.Tenant, ref, body.Text)
		}
		if err != nil {
			writeInputErr(w, r, err, body.CommandID)
			return
		}
		m.auditReviewComment(r, mc, ref, body.ReviewComment)
		m.titleFromFirstInput(r.Context(), mc, ref, body.Text)
		receipt := inputReceipt(body.CommandID)
		if woke {
			receipt["woke"] = true
		}
		writeJSON(w, http.StatusAccepted, receipt)
		return
	}
	line := []byte(body.Line)
	if len(body.Message) > 0 {
		line = []byte(compactJSON(body.Message))
	}
	if len(line) == 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("input requires a non-empty line, message or text"))
		return
	}
	var err error
	if body.WorkLeaseFence != nil {
		err = m.InputForWork(r.Context(), mc.Tenant, ref, *body.WorkLeaseFence, line)
	} else {
		err = m.sendInput(r.Context(), mc.Tenant, ref, line)
	}
	if err != nil {
		writeInputErr(w, r, err, body.CommandID)
		return
	}
	m.auditReviewComment(r, mc, ref, body.ReviewComment)
	m.titleFromFirstInput(r.Context(), mc, ref, inputLineText(line))
	receipt := inputReceipt(body.CommandID)
	if woke {
		receipt["woke"] = true
	}
	writeJSON(w, http.StatusAccepted, receipt)
}

type actorOverrideKey struct{}

type actorOverride struct {
	actor string
	kind  string
}

// WithAgentActor attributes an in-process runtime control request (such as
// olivares_session_interrupt routed by another session) to the calling agent
// session while keeping authorization strictly on the launcher principal.
func WithAgentActor(ctx context.Context, sessionIdentity string) context.Context {
	if sessionIdentity == "" {
		return ctx
	}
	return context.WithValue(ctx, actorOverrideKey{}, actorOverride{
		actor: "session:" + sessionIdentity,
		kind:  model.ActorAgent,
	})
}

func controlActor(ctx context.Context, p auth.Principal) (string, string) {
	if ov, ok := ctx.Value(actorOverrideKey{}).(actorOverride); ok && ov.actor != "" {
		return ov.actor, ov.kind
	}
	return p.Actor(), p.ActorKind()
}

// handleInterruptRun cancels the active provider turn of a live session and keeps its owned process running; it is the non-terminal action, /stop remains the terminal one, and the optional body decides which path answers: absent, it is the legacy interrupt of a non-work run; with a positive work_lease_fence, it uses the fenced path that this work-bound run's input and stop already use.
func (m *Module) handleInterruptRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body interruptRunRequest
	if !decodeOptionalJSONBody(w, r, &body) {
		return
	}
	if body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid request body"))
		return
	}
	ref := chi.URLParam(r, "ref")
	// Route authorization has succeeded. Carry out the authorized Stop even if
	// the browser reloads or disconnects; preserve every request authority value.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), interruptTimeout)
	defer cancel()
	op := &interruptOperation{stage: "authorization"}
	ctx = context.WithValue(ctx, interruptOperationKey{}, op)
	actor, actorKind := controlActor(ctx, mc.Principal)
	if body.WorkLeaseFence != nil {
		// The fenced plane keeps its own error vocabulary (stale_fence,
		// dispatch_conflict, the UNKNOWN verdict) exactly as /input and /stop do;
		// writeRuntimeControlErr is what preserves both taxonomies across the seam.
		if err := m.interruptForWork(ctx, mc.Tenant, ref, *body.WorkLeaseFence,
			actor, actorKind); err != nil {
			m.writeInterruptError(ctx, w, r, ref, op, err)
			return
		}
		// The run is deliberately re-read rather than reported from the control's
		// return: an interrupt is NOT terminal, so what the caller needs back is the
		// live row it may keep speaking to.
		markInterruptStage(ctx, "read_state")
		dto, err := m.getRun(ctx, mc.Tenant, ref)
		if err != nil {
			m.writeInterruptError(ctx, w, r, ref, op, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	dto, err := m.interruptRun(ctx, mc.Tenant, ref,
		actor, actorKind)
	if err != nil {
		m.writeInterruptError(ctx, w, r, ref, op, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleStopRunTask stops one background task of a live session and answers with the
// session, which stays running (stopRunTask).
func (m *Module) handleStopRunTask(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, err := m.stopRunTask(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), chi.URLParam(r, "task"),
		mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleStopRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body stopRunRequest
	if !decodeOptionalJSONBody(w, r, &body) {
		return
	}
	if (body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0) ||
		(body.WorkLeaseFence == nil && body.Reason != "") {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid request body"))
		return
	}
	ref := chi.URLParam(r, "ref")
	ctx := withStopper(r.Context(), mc.Principal)
	if body.WorkLeaseFence != nil {
		if err := m.StopForWork(ctx, mc.Tenant, ref, *body.WorkLeaseFence, body.Reason); err != nil {
			writeRuntimeControlErr(w, r, err)
			return
		}
		dto, err := m.getRun(r.Context(), mc.Tenant, ref)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	dto, err := m.stopRun(ctx, mc.Tenant, ref, mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleResumeRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	var body struct {
		PermissionMode      string `json:"permission_mode"`
		AtReset             bool   `json:"at_reset"`
		CancelReset         bool   `json:"cancel_reset"`
		ContinueCutApproval bool   `json:"continue_cut_approval"`
	}
	if !decodeOptionalJSONBody(w, r, &body) {
		return
	}
	if body.ContinueCutApproval {
		if body.PermissionMode != "" || body.AtReset || body.CancelReset {
			writeJSON(w, http.StatusBadRequest, errorBody("continue_cut_approval cannot be combined with access or scheduling"))
			return
		}
		dto, err := m.continueRestartCutApproval(r.Context(), mc, chi.URLParam(r, "ref"))
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	if body.PermissionMode != "" {
		if body.AtReset || body.CancelReset {
			writeJSON(w, http.StatusBadRequest, errorBody("access cannot be combined with scheduling"))
			return
		}
		dto, err := m.changeRunAccess(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind(), mc.Principal.AgentIdentity, body.PermissionMode, m.callerQuestions(r.Context(), mc))
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	if body.AtReset && body.CancelReset {
		writeJSON(w, http.StatusBadRequest, errorBody("choose schedule or cancel"))
		return
	}
	ref := chi.URLParam(r, "ref")
	if body.AtReset {
		// Continuing after a limit resets is Olivares AI Engineer (checkLimitResumeEdition);
		// canceling a scheduled resume, below, and a plain resume stay open.
		if err := m.checkLimitResumeEdition(&mc); err != nil {
			writeRunErr(w, r, err)
			return
		}
		// A running session is stopped now and resumed at the reset, with nobody there to ask.
		if rec, err := m.loadRun(r.Context(), mc.Tenant, ref); err == nil {
			if err := m.callerQuestions(r.Context(), mc).refuseStoredSecrets(rec); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
		credential, _ := auth.QueuedCredentialFrom(mc.Principal)
		dto, err := m.scheduleLimitResume(r.Context(), mc.Tenant, ref, mc.Principal, credential)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	if body.CancelReset {
		release, err := m.rt.lockRunContext(r.Context(), liveKey(mc.Tenant, ref))
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		defer release()
		if err := m.cancelLimitResume(r.Context(), mc.Tenant, ref, mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
			writeRunErr(w, r, err)
			return
		}
		dto, err := m.getRun(r.Context(), mc.Tenant, ref)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
		return
	}
	asks := m.callerQuestions(r.Context(), mc)
	// A "full" or "auto" session is resumed only by a run administrator, as it is
	// started: refused here, before any side effect of the resume, when its stored mode
	// is one of them. The resume judges the effective mode again after today's template.
	if rec, err := m.loadRun(r.Context(), mc.Tenant, ref); err == nil && needsRunAdministration(rec.String(colPermissionMode)) {
		if err := refuseUnrestrictedFor(rec.String(colPermissionMode), asks.runUnrestricted()); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	m.adoptQueued(r.Context(), mc.Tenant, ref, mc.Principal)
	dto, err := m.resumeRunAsCaller(r.Context(), mc.Tenant, ref, mc.Principal.Actor(), mc.Principal.ActorKind(), mc.Principal.AgentIdentity, asks)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
	// A stopped session kept its queue (run_queue.go); no turn ends to send it now, so the
	// resume is the moment it goes.
	m.drainRunQueue(context.WithoutCancel(r.Context()), mc.Tenant, ref)
}

func (m *Module) handleMoveRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body moveRunRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if target := strings.TrimSpace(body.ProviderProfileRef); validProfileRef(target) {
		if err := m.refuseUnassignedTarget(r.Context(), mc, target); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	dto, err := m.moveRun(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), body.ProviderProfileRef,
		mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleHandoffPreview(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	dto, err := m.previewHandoff(withHomeReader(r.Context(), mc.Tenant, mc.Principal.Actor()), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// The preview returns text of the stored conversation, so every read is recorded.
	m.auditRunRead(r, mc, ref, "sessions.run.handoff_preview")
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleHandoffRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body handoffRunRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	dto, err := m.handoffRun(withHomeReader(r.Context(), mc.Tenant, mc.Principal.Actor()), mc, chi.URLParam(r, "ref"), body)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A launch the gate sent to a human is accepted, not started: the same answer a
	// create gives, with the same pointer to the approval.
	if dto.State == stateWaitingApproval {
		w.Header().Set("Location", "/v1/m/governance/approvals/"+dto.ApprovalRef)
		writeJSON(w, http.StatusAccepted, dto)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

// loadRunForRemoval preserves administration of other runs while letting a person
// remove their own. The route has already checked workspace access, the session's owner
// rule (refuseUnreachedRun: another person's run is an administrator's only under Business
// oversight) and profile ownership.
func (m *Module) loadRunForRemoval(r *http.Request, mc api.ModuleContext) (model.Record, error) {
	rec, err := m.loadRun(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		return nil, err
	}
	if (!personalRunCaller(mc.Principal) || runLauncher(rec).Compare(auth.PersonRefOf(mc.Principal)) != auth.PersonSame) &&
		!mc.Admits(r.Context(), permRunAdmin, mc.Resource) {
		return nil, forbiddenErr("only the session's owner or a session administrator may remove it")
	}
	return rec, nil
}

func personalRunCaller(p auth.Principal) bool {
	// Twin of governance's decidesAsThemselves, also admitting the
	// person's own personal token. Attribution is not personal authority: Ref
	// excludes delegated/service identities; runtime and agent bindings exclude
	// credentials acting for a session even when they retain the launcher's user.
	_, personal := p.Ref()
	_, delegated := p.ActAs()
	return personal && !p.UserID.IsZero() && !p.IsPurposeRestricted() && !delegated &&
		len(p.Audiences()) == 0 && p.AgentIdentity == "" && p.SessionIdentity == "" &&
		p.SessionRunRef == "" && p.SessionWorkspaceID.IsZero() && p.SessionFence == 0
}

func (m *Module) handleCleanupRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rec, err := m.loadRunForRemoval(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// The body is optional and as forgiving as the endpoint always was: the route has
	// taken any body and ignored it, so a body that does not parse, or carries other
	// fields, is simply no confirmation. Only an explicit discard_worktree: true is one.
	var body cleanupRunRequest
	if r.Body != nil && r.ContentLength != 0 {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		_ = json.Unmarshal(raw, &body)
	}
	// What the release throws away is read first and handed back: the person sees the
	// messages that were still waiting and can copy them (run_queue.go).
	ref := chi.URLParam(r, "ref")
	var discarded []queuedMessageDTO
	// Unstamped runs may be released by an administrator, and another person's run
	// under oversight; queued messages are conversation content and stay the launcher's.
	if personalRunCaller(mc.Principal) && launches(rec, mc.Principal) {
		discarded = m.queueSnapshot(r.Context(), mc.Tenant, ref)
	}
	dto, err := m.cleanupRunWith(r.Context(), mc.Tenant, ref, mc.Principal.Actor(), mc.Principal.ActorKind(),
		cleanupOptions(body))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	dto.DiscardedQueue = discarded
	writeJSON(w, http.StatusOK, dto)
}

func (m *Module) handleDeleteRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rec, err := m.loadRunForRemoval(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if rec.String(colState) != stateCleaned {
		// Reuse cleanup's process, credential and worktree safeguards. Unfinished
		// work still requires explicit discard confirmation through /cleanup.
		if _, err := m.cleanupRun(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	left, err := m.deleteRunLeaving(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if left != nil && !m.mayUseSecretEnv(r.Context(), mc) {
		redacted := *left
		redacted.Path = ""
		left = &redacted
	}
	writeJSON(w, http.StatusOK, deletedDTO{Deleted: true, HomeLeft: left})
}

// historyBusyTries is how many times an attach reads the stored conversation while a
// session's start keeps the tool home busy: each read waits startReadHomeWait for the home,
// so the stream waits about a minute before it says the history could not be read.
const historyBusyTries = 6

// readHistoryWaiting reads the stored conversation with read. A read refused because a
// session's start keeps the tool home busy is a moment's wait, not a failure: the stream
// says so (a history_wait event with retry_after, which the console shows as waiting) and
// reads again, at most historyBusyTries times. The last refusal is returned as it is.
func readHistoryWaiting[T any](rc *http.ResponseController, w http.ResponseWriter, read func() (T, error)) (T, error) {
	var out T
	var err error
	for try := 1; ; try++ {
		out, err = read()
		seconds, busy := RetryAfter(err)
		if !busy || try == historyBusyTries {
			return out, err
		}
		if writeSSE(rc, w, "history_wait", map[string]int{"retry_after": seconds, "try": try}) != nil {
			return out, errHistoryWrite
		}
	}
}

// handleAttachRun streams a live session's bridged I/O as server-sent events,
// replaying from an optional ?from=<seq> cursor. Native stored conversation
// retrieval is opt-in (?history=1 at cursor zero), so legacy clients receive
// ring replay immediately. It reuses the observe overlay's
// SSE plumbing (per-frame write deadline + heartbeat) but reads from the
// sequenced ring (lossless within retention, with an explicit gap marker) — NOT
// the lossy observe broker. A long session pages its buffer: ?tail=<n> on a fresh
// attach opens on the last n buffered frames, and ?before=<seq> reads one page, the
// buffered frames from the cursor up to seq, then a page event, and closes.
func (m *Module) handleAttachRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("run ref required"))
		return
	}
	// Authorize against an existing row (tenant-pinned) before opening the stream.
	rec, err := m.loadRun(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	lr, releaseView := m.holdRunOpen(mc.Tenant, ref)
	defer func() { releaseView() }() // the run may be re-pinned after the replay
	m.auditAttach(r, mc, ref)

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	if writeFrame(rc, w, ": connected\n\n") != nil {
		return
	}

	cursor := parseSeqParam(r, "from")
	before := parseSeqParam(r, "before")
	// A tail open says first whether earlier frames are buffered; a page says it last.
	tail := parseSeqParam(r, "tail")
	if cursor != 0 || before > 0 {
		tail = 0
	}
	start := func(lr *liveRun) int64 {
		if tail > 0 {
			return lr.ring.tailCursor(tail)
		}
		return cursor
	}
	// The ring's window is the frames this attach sends. A Claude Code history ends where
	// the window begins, so where it starts is fixed before the transcript is read and kept
	// while the same ring is served. What the history did send is not sent again.
	var sent sentHistory
	var windowRing *outputRing
	var windowStart int64
	historyRead := false
	if cursor == 0 && r.URL.Query().Get("history") == "1" {
		if rec.String(colRunProfileDriver) == providerDriverClaude {
			var window *claudeWindow
			if lr != nil {
				windowRing, windowStart = lr.ring, start(lr)
				window = newClaudeWindow(windowRing, windowStart)
			}
			read, historyErr := m.claudeHistory(r.Context(), mc.Tenant, ref, window, func(line []byte) error {
				sent.add(line)
				return writeSSE(rc, w, "history", map[string]string{"line": string(line)})
			})
			if errors.Is(historyErr, errHistoryWrite) {
				return
			}
			if historyErr != nil && writeSSE(rc, w, "history", map[string]string{"line": noticeLine(historyErr.Error())}) != nil {
				return
			}
			historyRead = read
		} else if rec.String(colRunProfileDriver) == providerDriverOpenCode {
			// The ring holds a conversation that began with this launch. OpenCode sends nothing
			// of one it goes on with (session/resume), so what was said before the launch is only
			// in OpenCode's own record, as all of it is for a run this engine no longer holds.
			if lr == nil || lr.hasStoredConversation {
				var window *openCodeWindow
				if lr != nil {
					windowRing, windowStart = lr.ring, start(lr)
					window = newOpenCodeWindow(windowRing, windowStart)
				}
				lines, historyErr := readHistoryWaiting(rc, w, func() ([]string, error) {
					return m.openCodeHistory(withHomeReader(r.Context(), mc.Tenant, mc.Principal.Actor()), mc.Tenant, rec, window)
				})
				if errors.Is(historyErr, errHistoryWrite) {
					return
				}
				if historyErr != nil {
					lines = []string{noticeLine(historyErr.Error())}
				}
				historyRead = historyErr == nil
				for _, line := range lines {
					if writeSSE(rc, w, "history", map[string]string{"line": line}) != nil {
						return
					}
				}
			}
		} else {
			line, historyErr := readHistoryWaiting(rc, w, func() (string, error) {
				return m.conversationHistory(withHomeReader(r.Context(), mc.Tenant, mc.Principal.Actor()), mc.Tenant, rec)
			})
			if errors.Is(historyErr, errHistoryWrite) {
				return
			}
			if historyErr != nil {
				line = noticeLine(historyErr.Error())
			}
			if line != "" && writeSSE(rc, w, "history", map[string]string{"line": line}) != nil {
				return
			}
		}
	}
	lr, releaseView = m.repinLive(mc.Tenant, ref, lr, releaseView)
	if lr == nil {
		_ = writeSSE(rc, w, "notice", attachNotice{
			Type:          "notice",
			State:         m.deriveRunState(rec),
			Detail:        "session is not live on this node; no bridged I/O stream",
			IOUnavailable: attachIOUnavailableNotLiveOnNode,
		})
		return
	}
	if lr.transport == TransportRemoteControl {
		_ = writeSSE(rc, w, "notice", attachNotice{
			Type:          "notice",
			State:         m.deriveRunState(rec),
			Detail:        "remote-control: I/O is relayed to Anthropic cloud, not bridged",
			IOUnavailable: attachIOUnavailableRemoteControl,
		})
		return
	}

	if lr.ring == windowRing {
		cursor = windowStart
	} else {
		cursor = start(lr)
	}
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	ctx := r.Context()
	var deltaVersion uint64
	for {
		wake := lr.ring.wait() // snapshot BEFORE reading (no lost wake-up)
		rd := lr.ring.readFrom(cursor)
		if rd.gap {
			// next_seq is the floor the server resumed serving from (the contract's
			// resync point) — NOT the client's now-unrecoverable stale cursor.
			resumeSeq := rd.next
			if len(rd.frames) > 0 {
				resumeSeq = rd.frames[0].Seq
			}
			if writeSSE(rc, w, "lag", map[string]any{"type": "lag", "dropped": rd.dropped, "next_seq": resumeSeq}) != nil {
				return
			}
		}
		if tail > 0 {
			// After a read transcript the ring's older frames hold no turn the history
			// did not already show.
			if writeSSE(rc, w, "page", attachPage{Type: "page", Earlier: rd.earlier && !historyRead}) != nil {
				return
			}
			tail = 0
		}
		for _, f := range rd.frames {
			if before > 0 && f.Seq >= before {
				break
			}
			if sent.has(f.Data) {
				continue
			}
			if writeSSE(rc, w, "output", attachFrame{Seq: f.Seq, Stream: f.Stream, Line: string(f.Data), At: attachFrameTime(f.At)}) != nil {
				return
			}
		}
		if before > 0 {
			// The frames below before were all buffered before the reader asked for them: one read is the page.
			_ = writeSSE(rc, w, "page", attachPage{Type: "page", Earlier: rd.earlier})
			return
		}
		if rd.delta != nil && rd.deltaVersion != deltaVersion {
			if writeSSE(rc, w, "delta", rd.delta) != nil {
				return
			}
		}
		deltaVersion = rd.deltaVersion
		cursor = rd.next
		if rd.closed {
			_ = writeSSE(rc, w, "end", map[string]any{"type": "end"})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
			if writeFrame(rc, w, ": ping\n\n") != nil {
				return
			}
		}
	}
}

// attachFrame is the SSE payload for one bridged output frame. At is when the
// engine read it, so a replay keeps the frame's own time.
type attachFrame struct {
	Seq    int64  `json:"seq"`
	Stream string `json:"stream"`
	Line   string `json:"line"`
	At     string `json:"at,omitempty"`
}

func attachFrameTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// Typed I/O-absence classifications on attach `notice` frames. Additive: a
// client must key off these values, never the English `detail`. A missing or
// unknown value is not a process-end and is not a stop-reconnect signal.
const (
	attachIOUnavailableNotLiveOnNode = "not_live_on_node"
	attachIOUnavailableRemoteControl = "remote_control"
)

// attachNotice is the SSE payload for a lifecycle notice. IOUnavailable is
// set only when this attempt has no bridged I/O to follow.
type attachNotice struct {
	Type          string `json:"type"`
	State         string `json:"state,omitempty"`
	Detail        string `json:"detail,omitempty"`
	IOUnavailable string `json:"io_unavailable,omitempty"`
}

// writeSSE marshals v and writes it as a named SSE event.
func writeSSE(rc *http.ResponseController, w http.ResponseWriter, event string, v any) error {
	// One buffer for the whole event: an output frame may be up to maxOutputLine.
	if own := moneyFilterOf(w); own != nil {
		b, err := encodeJSONVerbatim(v)
		if err == nil {
			b, err = withoutMoneyJSON(b, own)
		}
		if err != nil {
			return nil // skip a frame that cannot be filtered rather than send its cost
		}
		v = json.RawMessage(b)
	}
	var sb strings.Builder
	sb.WriteString("event: " + event + "\ndata: ")
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false) // an event stream is not HTML: a frame of markup keeps its size
	if enc.Encode(v) != nil {
		return nil // skip an unencodable frame rather than break the stream
	}
	sb.WriteString("\n") // Encode ended the data line; the blank line ends the event
	return writeFrame(rc, w, sb.String())
}

// MaxAttachEvent is the longest data line the attach stream writes: one output frame
// of maxOutputLine bytes, each byte at most six once JSON-escaped (\u00XX), and the
// event fields around it. A client of the stream reads lines up to it.
const MaxAttachEvent = 6*maxOutputLine + 64<<10

// auditAttach records that a principal attached to a live session (a privileged
// read of operated I/O), once per person and session per window: an SSE reconnect or a
// ?before= page is the same read, not a new one. Best-effort: a failed audit logs but
// never denies the attach (RBAC already gated it) — mirroring the observe stream-open audit.
func (m *Module) auditAttach(r *http.Request, mc api.ModuleContext, ref string) {
	m.auditActivityRead(r.Context(), mc, ref, "sessions.run.attach")
}

// auditRunRead records every read of a run's operated content that nothing repeats on its
// own: the handoff preview, which returns the stored conversation, and a subagent's transcript.
func (m *Module) auditRunRead(r *http.Request, mc api.ModuleContext, ref, action string) {
	if err := m.appendRunReadAudit(r.Context(), mc, ref, action); err != nil {
		m.debugf("sessions: run read audit failed", "action", action, "err", err)
	}
}

// handleRunInputWithImages is /input for a message with attachments: the sentence as
// `text`, the images by the id the upload returned. It speaks to every run the same
// way; the engine encodes it for the run's tool (a Claude user message with image
// blocks, a Codex turn with image inputs) and refuses a tool that takes neither.
func (m *Module) handleRunInputWithImages(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, ref string, body inputRequest, woke *bool) {
	switch {
	case body.Line != "" || len(body.Message) > 0:
		writeJSON(w, http.StatusBadRequest, errorBody("send attachments with text, not with a raw line or message"))
		return
	case body.WorkLeaseFence != nil:
		writeJSON(w, http.StatusBadRequest, errorBody("attachments are not available on a session started by a work item"))
		return
	}
	rec, err := m.loadRun(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// Resolve only the person's mentions, never @paths inside converted documents.
	text, err := m.expandDocumentMentions(r.Context(), mc.Tenant, rec, body.Text)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	ids, text, err := m.documentAttachments(r.Context(), mc.Tenant, ref, body.Attachments, text)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	images, err := m.loadTurnImages(mc.Tenant, ref, ids, len(text))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var sendErr error
	if len(images) == 0 {
		_, sendErr = m.sendTextInputAttempt(r.Context(), mc.Tenant, ref, text, false)
	} else {
		sendErr = m.sendImageInput(r.Context(), mc.Tenant, ref, text, images)
	}
	if err := sendErr; err != nil {
		writeInputErr(w, r, err, body.CommandID)
		return
	}
	m.titleFromFirstInput(r.Context(), mc, ref, body.Text)
	receipt := inputReceipt(body.CommandID)
	if woke != nil && *woke {
		receipt["woke"] = true
	}
	writeJSON(w, http.StatusAccepted, receipt)
}

func (m *Module) appendRunReadAudit(ctx context.Context, mc api.ModuleContext, ref, action string) error {
	return mc.Data.Mutate(ctx, func(sc store.Scope) error {
		target, err := runAuditTarget(ctx, sc, ref)
		if err != nil {
			return err
		}
		_, e := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: action, TargetKind: runKind, TargetID: target,
			Meta: map[string]any{"run_ref": ref},
		})
		return e
	})
}

// auditReviewComment records, once the input was accepted, where on the session's branch
// diff the person made the comment they sent. The ledger keeps the place (file, line and
// side), never the comment: that is the message the tool received. Like auditAttach it is
// best-effort, because the input has already reached the tool and cannot be taken back.
func (m *Module) auditReviewComment(r *http.Request, mc api.ModuleContext, ref string, place *reviewCommentPlace) {
	if place == nil {
		return
	}
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		target, err := runAuditTarget(r.Context(), sc, ref)
		if err != nil {
			return err
		}
		_, e := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: "sessions.run.review_comment", TargetKind: runKind, TargetID: target,
			Meta: map[string]any{"run_ref": ref, "path": place.Path, "line": place.Line, "side": place.Side},
		})
		return e
	})
	if err != nil {
		m.debugf("sessions: review comment audit failed", "err", err)
	}
}

// attachPage tells a paging reader whether the buffer holds frames before the ones it was sent.
type attachPage struct {
	Type    string `json:"type"`
	Earlier bool   `json:"earlier"`
}

// parseSeqParam reads an attach sequence parameter: the ?from=<seq> cursor (default 0 =
// from the start of the buffered tail), ?tail=<n> or ?before=<seq> (0 = not set).
func parseSeqParam(r *http.Request, name string) int64 {
	if s := r.URL.Query().Get(name); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n >= 0 {
			return n
		}
	}
	return 0
}

// compactJSON renders raw JSON as a single line (no embedded newlines), so a
// {"message": {...}} input body becomes one NDJSON stdin line.
func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

// writeRunErr maps a typed runErr to its HTTP status, falling back to the store
// error mapper for anything else. errors.As handles a runErr the store may have
// wrapped (e.g. a precondition rejected inside a Mutate transaction).
func writeRunErr(w http.ResponseWriter, r *http.Request, err error) {
	// ⛔ THE 409 THAT CARRIES THE ROW goes FIRST: it is the only case where the body is not an
	// `errorBody` but the resource. Decision 1 of K2: the code says «this is not the creation
	// you asked for» and the body says «and this is what there is», in one trip.
	var raced *racedRunErr
	if errors.As(err, &raced) {
		writeJSON(w, http.StatusConflict, raced.dto)
		return
	}
	var addon *addonRunErr
	if errors.As(err, &addon) {
		writeJSON(w, addon.status, addon.body)
		return
	}
	if api.WriteEditionRefusal(w, err) {
		return
	}
	var detailed *detailedRunErr
	if errors.As(err, &detailed) {
		body := api.ErrorBody(detailed.code, detailed.msg)
		if m, ok := body["error"].(map[string]string); ok {
			for k, v := range detailed.fields {
				if v != "" {
					m[k] = v
				}
			}
		}
		writeJSON(w, detailed.status, body)
		return
	}
	var coded *codedRunErr
	if errors.As(err, &coded) {
		if coded.code == "policy_unavailable" || coded.code == "rights_data_unavailable" {
			w.Header().Set("Retry-After", "5")
		}
		logRunFault(r, coded.status, err)
		writeJSON(w, coded.status, api.ErrorBody(coded.code, coded.msg))
		return
	}
	var re *runErr
	if errors.As(err, &re) {
		if seconds, passes := RetryAfter(err); passes {
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
		}
		logRunFault(r, re.status, err)
		writeJSON(w, re.status, errorBody(re.msg))
		return
	}
	// A child the host cannot confine (a terminal, the engine's git) was not started: the fixed
	// sentence says why, and what the host is missing.
	var host *confine.HostLimitError
	if errors.As(err, &host) {
		writeJSON(w, http.StatusBadGateway, errorBody(host.Error()))
		return
	}
	// A write that names a person whose standing refuses it (a removal under way) is a
	// conflict with its stable code, as on every fenced route (account_fence.go).
	if writeAccountFenceRefusal(w, err) {
		return
	}
	writeStoreError(w, r, err)
}

// logRunFault logs a runErr that is a fault of the server's (500): its sentence is for the
// person, and the cause it keeps behind it (refusalWithCause) is said nowhere else.
func logRunFault(r *http.Request, status int, err error) {
	if status != http.StatusInternalServerError {
		return
	}
	var caused *causedRunErr
	if errors.As(err, &caused) {
		err = fmt.Errorf("%s: %w", caused.msg, caused.cause)
	}
	api.LogRequestFailed(r.Context(), err)
}

// writeRuntimeControlErr preserves both error vocabularies crossed by the K2
// adapter: authority/fencing failures are WorkErrors, while a process effect
// can still return the established runErr taxonomy.
// writeInputErr answers a send that turned out to be the retry of an accepted command
// with that command's receipt, and anything else as the control error it is.
func writeInputErr(w http.ResponseWriter, r *http.Request, err error, commandID string) {
	if commandID != "" && errors.Is(err, errCommandDuplicate) {
		writeJSON(w, http.StatusAccepted, inputReceipt(commandID))
		return
	}
	var wakeApr *wakeApprovalRequiredErr
	if errors.As(err, &wakeApr) {
		receipt := map[string]any{
			"accepted":            false,
			"waking":              true,
			"resume_approval_ref": wakeApr.approvalRef,
			"approval_url":        approvalURL(wakeApr.approvalRef),
			"stashed":             wakeApr.stashed,
		}
		if commandID != "" {
			receipt["command_id"] = commandID
		}
		w.Header().Set("Location", approvalURL(wakeApr.approvalRef))
		writeJSON(w, http.StatusAccepted, receipt)
		return
	}
	writeRuntimeControlErr(w, r, err)
}

func writeRuntimeControlErr(w http.ResponseWriter, r *http.Request, err error) {
	if asWorkError(err) != nil {
		writeWorkError(w, r, err)
		return
	}
	writeRunErr(w, r, err)
}
