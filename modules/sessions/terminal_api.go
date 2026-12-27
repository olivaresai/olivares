// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// terminalRoutes mounts the browser terminal of a folder under
// /v1/m/sessions/workspaces/{ref}/terminals. The output is server-sent events and the
// input a plain request, as the rest of this module's live routes: one transport, no new
// dependency, and it passes the proxies the console already passes.
//
// Starting needs the folder's write, create and erase rights (a shell can do all three)
// and the deployment's step-up; an API token has no human assurance and never starts
// one. The routes that follow act on the starter's own terminal, which any other
// person, or an ended terminal, answers as not found.
func (m *Module) terminalRoutes(reg api.RouteRegistrar, folder api.EntityRef) {
	reg.HandleEntity("GET", "/workspaces/{ref}/terminals", permTerminal, folder, m.handleListTerminals)
	reg.HandleEntity("POST", "/workspaces/{ref}/terminals", permTerminal, folder, m.handleStartTerminal)
	reg.HandleEntity("GET", "/workspaces/{ref}/terminals/{tid}/stream", permTerminal, folder, m.handleTerminalStream)
	reg.HandleEntity("POST", "/workspaces/{ref}/terminals/{tid}/input", permTerminal, folder, m.handleTerminalInput)
	reg.HandleEntity("POST", "/workspaces/{ref}/terminals/{tid}/size", permTerminal, folder, m.handleTerminalSize)
	reg.HandleEntity("DELETE", "/workspaces/{ref}/terminals/{tid}", permTerminal, folder, m.handleCloseTerminal)
}

// handleListTerminals lists the caller's own terminals in the folder, open or ended with a server restart, oldest first, so a browser that lost the ids of its terminals (another browser, cleared site data) can reach them again and close them; an ended one carries exited and the reason, keeps its history to read, and takes no input. The optional query parameter session lists only the terminals opened from that session. It needs the same rights as starting one. Another person's terminals are never listed.
func (m *Module) handleListTerminals(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.terminalAllowed(w, r, mc) {
		return
	}
	items := []terminalRowDTO{}
	session, filtered := r.URL.Query()["session"]
	for _, t := range m.terminals.listOf(mc.Tenant, terminalKeyOf(r), terminalWhoOf(mc)) {
		if filtered && t.session != session[0] {
			continue
		}
		item := terminalRowDTO{Terminal: t.id, Confinement: string(t.confinement.Mode), ConfinementReason: t.confinement.Reason, Shell: t.shell, StartedAt: t.started.UTC().Format(time.RFC3339), Exited: t.restored}
		if t.restored {
			item.Reason = terminalRestartReason
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, terminalListDTO{Items: items})
}

// handleStartTerminal opens a shell in the folder, confined as a session in that folder is, and answers with the terminal's id. It needs the folder's write, create and erase rights and the step-up this deployment requires; an API token is refused. The optional body gives the window size in rows and columns, and session, the session of this folder the terminal is opened from: the shell then has that session's network, never more than its agent (none while the session is not running); without it the shell is held to no host: the organization's network from a namespace of its own, never this server's own loopback, addresses, metadata services or unix sockets. Each person may keep a few terminals open.
func (m *Module) handleStartTerminal(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.terminalAllowed(w, r, mc) {
		return
	}
	var body struct {
		Rows    uint16 `json:"rows"`
		Cols    uint16 `json:"cols"`
		Session string `json:"session"`
	}
	if !decodeOptionalJSONBody(w, r, &body) {
		return
	}
	var t *terminal
	var err error
	if run, ok := runTerminalOf(r); ok {
		// A session's own folder: the terminal is opened from that session, always.
		t, err = m.startRunFolderTerminal(r.Context(), mc.Tenant, run, mc.Principal.UserID, terminalWhoOf(mc), body.Rows, body.Cols,
			m.terminalTools(r.Context(), mc.Tenant, "", mc.Principal)...)
	} else {
		t, err = m.startSessionTerminal(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), body.Session, mc.Principal.UserID, terminalWhoOf(mc), body.Rows, body.Cols,
			m.terminalTools(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal)...)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	go m.terminalWatch(t, mc)
	writeJSON(w, http.StatusCreated, terminalStartedDTO{Terminal: t.id, Confinement: string(t.confinement.Mode), ConfinementReason: t.confinement.Reason, Shell: t.shell})
}

// terminalRights are the folder rights, each asked under permWsWrite, that a terminal needs. SFTP
// asks the same ones, at its door and at every rights check of a credential.
var terminalRights = []auth.TrusteeRight{auth.TrusteeWrite, auth.TrusteeCreate, auth.TrusteeErase}

// terminalAllowed applies the same current folder rights and assurance to every
// request, including reconnects. A request that fails them is refused.
func (m *Module) terminalAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) bool {
	allowed, _ := m.terminalAccess(w, r, mc)
	return allowed
}

// terminalAccess is terminalAllowed that also says whether a refusal is definite: the
// person no longer holds the folder rights (accessLost). A step-up that went stale, or a check
// that could not be answered, refuses the request and is not definite. Neither is a refusal
// given after the request ended (the person left the page while its stream asked): the
// authorizer fails closed on a question whose request is gone, which proves nothing about
// the right, and the shell's own watch keeps asking for it (terminalWatch).
func (m *Module) terminalAccess(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) (allowed, definite bool) {
	refuse, definite := m.terminalRefusal(r, mc)
	if refuse != nil {
		refuse(w)
		return false, definite
	}
	return true, false
}

// terminalRefusal asks what terminalAccess asks and returns the answer to write when the
// request is refused (nil when it is allowed), so that a caller whose response is already an
// event stream can say it in the stream's own format.
func (m *Module) terminalRefusal(r *http.Request, mc api.ModuleContext) (refuse func(http.ResponseWriter), definite bool) {
	if !auth.StepUpSatisfied(r.Context(), mc.Principal) {
		refusal := auth.StepUpRefusal(r.Context(), mc.Principal)
		return func(w http.ResponseWriter) {
			if api.WriteStepUpPolicyUnavailable(w, refusal) {
				return
			}
			writeJSON(w, http.StatusForbidden, api.ErrorBody("step_up_required",
				"a terminal needs the step-up this deployment requires; complete it and retry"))
		}, false
	}
	lost := func(err error) bool { return accessLost(err) && r.Context().Err() == nil }
	// The terminal right itself, asked again at every request and not only by the door that
	// opened the shell: a person who lost it ends their open shell here.
	if err := terminalRight(r.Context(), mc); err != nil {
		return func(w http.ResponseWriter) { writeRunErr(w, r, err) }, lost(err)
	}
	if run, ok := runTerminalOf(r); ok {
		if _, _, err := m.runOwnFolder(r.Context(), mc.Tenant, run, mc.Principal.UserID); err != nil {
			return func(w http.ResponseWriter) { writeRunErr(w, r, err) }, lost(err)
		}
		return nil, false
	}
	if _, err := m.loadWorkspaceRec(r.Context(), mc.Tenant, chi.URLParam(r, "ref")); err != nil {
		return func(w http.ResponseWriter) { writeRunErr(w, r, err) }, lost(err)
	}
	// A shell reads the folder's files: it asks the content read first,
	// then the rights a terminal needs to write. In a folder a grant guards, a person the
	// grant does not let read it is answered as for a folder that does not exist, as the
	// file routes answer (workspaceAllowed).
	if err := m.authorizeWorkspaceRight(r.Context(), mc, permWsContent, auth.TrusteeRead, mc.Resource); err != nil {
		err = m.concealUnreadFolder(r.Context(), mc, auth.TrusteeRead, err)
		return func(w http.ResponseWriter) { writeRunErr(w, r, err) }, lost(err)
	}
	for _, right := range terminalRights {
		if err := m.authorizeWorkspaceRight(r.Context(), mc, permWsWrite, right, mc.Resource); err != nil {
			err = m.concealUnreadFolder(r.Context(), mc, right, err)
			return func(w http.ResponseWriter) { writeRunErr(w, r, err) }, lost(err)
		}
	}
	return nil, false
}

// concealUnreadFolder turns err, a refusal of right in the request's folder, into the folder's
// 404 when the caller may not read that folder (folderConcealed).
func (m *Module) concealUnreadFolder(ctx context.Context, mc api.ModuleContext, right auth.TrusteeRight, err error) error {
	var denied *runErr
	if errors.As(err, &denied) && denied.status == http.StatusForbidden && m.folderConcealed(ctx, mc, right, err) {
		return errWorkspaceNotFound
	}
	return err
}

// accessLost reports whether err proves the person no longer has the access: the
// credential is gone or its tenant admission withdrawn, the person's membership in the
// tenant is gone or the tenant excluded them (a removal, though they still belong to another
// organization), or the folder or a right was refused (403) or is not there (404). Anything
// else (an unavailable store or evidence, a deadline) says nothing about the right and never
// ends a shell at once.
func accessLost(err error) bool {
	var refused *runErr
	switch {
	case auth.TenantAccessLost(err), errors.Is(err, auth.ErrPrincipalScopeAdmissionRequired), errors.Is(err, auth.ErrCredentialBindingCeiling):
		return true
	case errors.As(err, &refused):
		return refused.status == http.StatusForbidden || refused.status == http.StatusNotFound
	}
	return false
}

// currentFolderAccess asks, for the person held in mc, what a terminal asks at every request: the
// person is read again from the credential they signed in with, as a detached operation does, the
// folder is still there and active, and they hold the rights a terminal needs in it. It returns mc
// with the person as they are now.
func (m *Module) currentFolderAccess(ctx context.Context, mc api.ModuleContext, folderRef string) (api.ModuleContext, error) {
	ref, ok := mc.Principal.Ref()
	if !ok || !m.CommunicationAuthority.bound() {
		return mc, errSFTPRefused
	}
	current, err := m.CommunicationAuthority.resolver.ResolvePrincipalScope(ctx, ref, mc.Tenant)
	if err != nil {
		return mc, err
	}
	mc.Principal = current
	rec, err := m.loadWorkspaceRec(ctx, mc.Tenant, folderRef)
	if err != nil {
		return mc, err
	}
	if rec.String(colWsState) == wsDisabled {
		return mc, forbiddenErr("the folder is disabled")
	}
	if err := m.authorizeWorkspaceRight(ctx, mc, permWsContent, auth.TrusteeRead, mc.Resource); err != nil {
		return mc, err
	}
	for _, right := range terminalRights {
		if err := m.authorizeWorkspaceRight(ctx, mc, permWsWrite, right, mc.Resource); err != nil {
			return mc, err
		}
	}
	return mc, nil
}

// terminalUnverifiedGrace is how long a person's standing may stay unprovable before the shell
// ends: the same bound as an operated session's owner check (ownerAccessReadGrace). A person
// removed from the tenant is a proven loss (auth.TenantAccessLost) and ends the shell at once;
// this bound is for evidence that cannot be read, so a shell kept past a store outage still
// ends when standing never comes back.
var terminalUnverifiedGrace = ownerAccessReadGrace

// terminalStreamRecheck is how often an open output stream asks the folder rights again, and so
// the most a stream relays after its person lost them (plus the one question). The live
// sessions stream asks its own questions on the same schedule (handleStream). Input and
// resize ask on every request; the stream asked on every chunk, which every echoed character
// and every redraw of an editor paid as ten store transactions.
var terminalStreamRecheck = 5 * time.Second

// terminalWatchDeadline bounds one rights check of the watch. A check that ran into it was
// not answered: the authorizer fails closed on a question whose context expired, and that
// refusal reads as a 403 (accessLost) though it proves nothing about the right.
var terminalWatchDeadline = 10 * time.Second

// terminalWatch ends t when its person loses access while nobody reads from it, until t ends: at
// once on a proven loss, and when standing could not be proven for terminalUnverifiedGrace. mc holds
// only what the rights check reads, never the request.
func (m *Module) terminalWatch(t *terminal, held api.ModuleContext) {
	mc := api.ModuleContext{Principal: held.Principal, Tenant: held.Tenant, Resource: held.Resource, Admission: held.Admission}
	tick := time.NewTicker(sftpRecheckInterval)
	defer tick.Stop()
	var unverifiedSince time.Time
	for {
		select {
		case <-t.done():
			return
		case <-tick.C:
		case <-t.askNow:
		}
		// A shell that ended before any input holds nothing a lost right must end: every read
		// of what it left asks the rights again (terminalFrom).
		if t.over() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), terminalWatchDeadline)
		_, err := m.currentTerminalAccess(ctx, mc, t.folderRef)
		// Read before cancel(), which always leaves the context done: a check that ran into
		// its own deadline is unverified, never a refusal (the request handlers ask the same
		// of r.Context() in terminalAccess).
		expired := ctx.Err() != nil
		cancel()
		switch {
		case err == nil:
			unverifiedSince = time.Time{}
		case !expired && accessLost(err):
			t.close("access_revoked")
			return
		default:
			if unverifiedSince.IsZero() {
				unverifiedSince = time.Now()
			}
			if time.Since(unverifiedSince) >= terminalUnverifiedGrace {
				t.close("access_unverified")
				return
			}
		}
	}
}

func terminalWhoOf(mc api.ModuleContext) terminalWho {
	return terminalWho{Actor: mc.Principal.Actor(), Kind: mc.Principal.ActorKind()}
}

// terminalFrom is the caller's own terminal named by the path, or the answer is written.
// The terminal is looked up first: only the caller's own terminals are found, so a path
// that names none, or another person's, is answered 404 alike, and a folder the caller may
// not see was answered as unknown at the folder door before this. A definite refusal of the
// access then ends the caller's open shell, and the requests after it find nothing (404),
// which is how the console knows the shell is gone.
func (m *Module) terminalFrom(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) (*terminal, bool) {
	t, err := m.terminalOf(mc.Tenant, terminalKeyOf(r), chi.URLParam(r, "tid"), terminalWhoOf(mc))
	if err != nil {
		writeRunErr(w, r, err)
		return nil, false
	}
	if allowed, definite := m.terminalAccess(w, r, mc); !allowed {
		if definite {
			t.close("access_revoked")
		}
		return nil, false
	}
	return t, true
}

// handleTerminalInput types text into the caller's own terminal, or answers 410 when its shell has ended; for a shell that ended before it took any input, the 410 says so and what ended it (a signal or an exit status). Each command line is recorded in the audit ledger before the shell receives its newline, and a line typed at a hidden prompt is recorded as withheld. Another person's terminal, or one the server no longer holds, is not found.
func (m *Module) handleTerminalInput(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	t, ok := m.terminalFrom(w, r, mc)
	if !ok {
		return
	}
	var body struct {
		Data   string `json:"data"`
		Stream string `json:"stream"`
		Seq    uint64 `json:"seq"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.Stream == "" && body.Seq == 0 {
		if err := t.send(r.Context(), body.Data); err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, terminalInputDTO{})
		return
	}
	if !terminalInputStreamName.MatchString(body.Stream) || body.Seq == 0 {
		writeRunErr(w, r, &runErr{http.StatusBadRequest, "an input stream is 1 to 64 letters, digits, - or _, and its inputs are numbered from 1"})
		return
	}
	applied, err := t.sendInStream(r.Context(), body.Stream, body.Seq, body.Data)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !applied {
		// Sent again after its answer was lost: it was typed once, and is not typed again.
		writeJSON(w, http.StatusOK, terminalInputDTO{AlreadyApplied: true})
		return
	}
	writeJSON(w, http.StatusOK, terminalInputDTO{})
}

// terminalInputStreamName is the form of a client's input stream id.
var terminalInputStreamName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// handleTerminalSize sets the window size, in rows and columns, that the caller's own terminal reports to the shell and what runs in it.
func (m *Module) handleTerminalSize(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	t, ok := m.terminalFrom(w, r, mc)
	if !ok {
		return
	}
	var body struct {
		Rows uint16 `json:"rows"`
		Cols uint16 `json:"cols"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if err := t.resize(body.Rows, body.Cols); err != nil {
		writeRunErr(w, r, &runErr{http.StatusGone, "the terminal has ended"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// handleCloseTerminal ends the caller's own terminal and everything it started, and records the close in the audit ledger. A terminal has no time limit: it runs until it is closed here, its shell exits, its folder is removed, access to it is revoked or the server stops.
func (m *Module) handleCloseTerminal(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	t, ok := m.terminalFrom(w, r, mc)
	if !ok {
		return
	}
	// A restored terminal has no live shell: closing it deletes its recorded output history.
	// Ask the legal holds under the store's disposition barrier before removing it.
	if t.restored {
		if err := m.underLegalHolds(r.Context(), t.tenant, "terminal-history", func(ctx context.Context) error {
			if err := m.guardTerminalHistoryHold(ctx, t.tenant, t.folderRef, t.session, t.who.Actor); err != nil {
				return err
			}
			holdWindow("terminal-history", "destroy")
			if m.terminals.root != "" {
				if path, perr := runDirUnder(m.terminals.root, t.tenant, t.id); perr == nil {
					if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
						return rerr
					}
				}
			}
			t.close("closed_cleared")
			return nil
		}); err != nil {
			writeRunErr(w, r, err)
			return
		}
		select {
		case <-t.done():
		case <-time.After(terminalDrainWait + 5*time.Second):
		}
		writeJSON(w, http.StatusOK, terminalClosedDTO{Closed: true})
		return
	}
	t.close("closed")
	select {
	case <-t.done():
	case <-time.After(terminalDrainWait + 5*time.Second):
	}
	writeJSON(w, http.StatusOK, terminalClosedDTO{Closed: true})
}

// handleTerminalStream serves the shell's output as server-sent events: a "replay" frame
// with {"end":<offset>} comes first when kept output is due, "out" frames carry a chunk and
// the offset it starts at (those before end are history, not live output), and an "exit"
// frame ends the stream with the exit "code" and, when the server says why the shell ended,
// a "reason": "the server restarted" after a restart, or "the shell ended before it took any
// input: " and the cause, with "signal" naming the signal that ended it if one did. ?from=<offset>
// resumes after a dropped connection; the first frame says where the kept output really starts.
// A terminal keeps running, and keeps its output tail, while no stream is open; one whose shell
// ended before it took any input stays readable for ten minutes, or until it is closed.
func (m *Module) handleTerminalStream(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	t, ok := m.terminalFrom(w, r, mc)
	if !ok {
		return
	}
	from, err := strconv.ParseUint(r.URL.Query().Get("from"), 10, 64)
	if r.URL.Query().Get("from") != "" && err != nil {
		writeRunErr(w, r, badRequest("from must be an output offset"))
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	if writeFrame(rc, w, ": connected\n\n") != nil {
		return
	}
	// Output before this offset is history the stream is about to replay, so the console
	// can tell it from live output. Clients that do not know the event ignore it.
	if end := t.end(); from < end {
		if writeFrame(rc, w, fmt.Sprintf("event: replay\ndata: {\"end\":%d}\n\n", end)) != nil {
			return
		}
	}
	// terminalFrom asked the rights before the headers. From here the stream asks again only
	// every terminalStreamRecheck, and wakes at least that often to do it.
	asked := time.Now()
	for {
		// A stream whose reader left has nothing to ask: the shell keeps running.
		if r.Context().Err() != nil {
			return
		}
		if time.Since(asked) >= terminalStreamRecheck {
			asked = time.Now()
			// The headers are out: a refusal is never written as a response body. A proven
			// loss closes the shell, and the stream ends with its exit event below. A question
			// that proves nothing (a stale step-up, an answer that could not be had) ends the
			// stream only; the shell keeps running and a reconnect gets the refusal as a response.
			if refuse, definite := m.terminalRefusal(r, mc); refuse != nil {
				if !definite {
					return
				}
				t.close("access_revoked")
			}
		}
		readCtx, cancel := context.WithTimeout(r.Context(), min(heartbeatInterval, terminalStreamRecheck))
		chunk, err := t.read(readCtx, from)
		cancel()
		switch {
		case errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil:
			if writeFrame(rc, w, ": ping\n\n") != nil {
				return
			}
			continue
		case err != nil:
			return
		case chunk.Exited:
			exit := fmt.Sprintf("{\"code\":%d}", chunk.ExitCode)
			if t.restored {
				exit = fmt.Sprintf("{\"code\":%d,\"reason\":%q}", chunk.ExitCode, terminalRestartReason)
			} else if why, signal := t.endedBeforeInput(); signal != "" {
				// The shell ended before it took any input: say what ended it.
				exit = fmt.Sprintf("{\"code\":%d,\"reason\":%q,\"signal\":%q}", chunk.ExitCode, why, signal)
			} else if why != "" {
				exit = fmt.Sprintf("{\"code\":%d,\"reason\":%q}", chunk.ExitCode, why)
			} else if why := t.closeReason(); why == "access_revoked" || why == "access_unverified" {
				exit = fmt.Sprintf("{\"code\":%d,\"reason\":%q}", chunk.ExitCode, why)
			}
			_ = writeFrame(rc, w, "event: exit\ndata: "+exit+"\n\n")
			return
		}
		frame := fmt.Sprintf("event: out\ndata: {\"o\":%d,\"d\":%q}\n\n", chunk.Offset, base64.StdEncoding.EncodeToString(chunk.Data))
		if writeFrame(rc, w, frame) != nil {
			return
		}
		from = chunk.Offset + uint64(len(chunk.Data))
	}
}

// terminalRowDTO is a terminal of GET /workspaces/{ref}/terminals. Its fields are in the
// order of their keys, the order the map it replaces was written in.
type terminalRowDTO struct {
	Confinement string `json:"confinement"`
	// ConfinementReason is which protection the shell lacks, or why it runs as it does (a
	// single person's server keeps the host's view of processes); empty when it lacks none.
	ConfinementReason string `json:"confinement_reason"`
	// Exited is a terminal that ended with a restart: its history only, and Reason says why.
	Exited    bool   `json:"exited"`
	Reason    string `json:"reason,omitempty"`
	Shell     string `json:"shell"`
	StartedAt string `json:"started_at"`
	Terminal  string `json:"terminal"`
}

// terminalListDTO is the answer of GET /workspaces/{ref}/terminals.
type terminalListDTO struct {
	Items api.JSONArray[terminalRowDTO] `json:"items"`
}

// terminalStartedDTO is the answer of POST /workspaces/{ref}/terminals.
type terminalStartedDTO struct {
	Confinement string `json:"confinement"`
	// ConfinementReason is which protection the shell lacks, or why it runs as it does (a
	// single person's server keeps the host's view of processes); empty when it lacks none.
	ConfinementReason string `json:"confinement_reason"`
	// IdleSeconds and ReconnectSeconds are kept for clients that read them; 0 says there is
	// no such limit.
	IdleSeconds      int    `json:"idle_seconds"`
	ReconnectSeconds int    `json:"reconnect_seconds"`
	Shell            string `json:"shell"`
	Terminal         string `json:"terminal"`
}

// terminalClosedDTO is the answer of DELETE /workspaces/{ref}/terminals/{tid}.
type terminalClosedDTO struct {
	Closed bool `json:"closed"`
}

// terminalInputDTO is the answer of POST /workspaces/{ref}/terminals/{tid}/input: the empty
// object, or already_applied when a numbered input sent again was typed once and is not
// typed again.
type terminalInputDTO struct {
	AlreadyApplied bool `json:"already_applied,omitempty"`
}
