// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// permLiveRead gates every live-operation read, including the SSE stream. Live
// operation is a privileged read (docs/SECURITY-HARDENING.md); the stream open is audited.
const permLiveRead auth.Permission = "sessions:live:read"

const (
	permWorkRead      auth.Permission = "sessions:work:read"
	permWorkWrite     auth.Permission = "sessions:work:write"
	permWorkAdmin     auth.Permission = "sessions:work:admin"
	permDecisionRead  auth.Permission = "sessions:decision:read"
	permDecisionWrite auth.Permission = "sessions:decision:write"
	permDecisionAdmin auth.Permission = "sessions:decision:admin"
	permLeaseRead     auth.Permission = "sessions:lease:read"
	permLeaseWrite    auth.Permission = "sessions:lease:write"
	permLeaseAdmin    auth.Permission = "sessions:lease:admin"

	permProtocolBindingRead  auth.Permission = "sessions:protocol-binding:read"
	permProtocolBindingWrite auth.Permission = "sessions:protocol-binding:write"
	permProtocolBindingAdmin auth.Permission = "sessions:protocol-binding:admin"
)

const (
	permChannelRead  auth.Permission = "sessions:channel:read"
	permChannelWrite auth.Permission = "sessions:channel:write"
	permChannelAdmin auth.Permission = "sessions:channel:admin"

	permMessageRead      auth.Permission = "sessions:message:read"
	permMessageWrite     auth.Permission = "sessions:message:write"
	permMessageAdmin     auth.Permission = "sessions:message:admin"
	permMessageSendWrite auth.Permission = auth.CommunicationSessionMessageSendWrite

	permDeliveryRead  auth.Permission = auth.CommunicationSessionDeliveryRead
	permDeliveryWrite auth.Permission = auth.CommunicationSessionDeliveryWrite
	permDeliveryAdmin auth.Permission = "sessions:delivery:admin"

	permDecisionRequestRead  auth.Permission = "sessions:decision-request:read"
	permDecisionRequestWrite auth.Permission = "sessions:decision-request:write"
	permDecisionRequestAdmin auth.Permission = "sessions:decision-request:admin"

	permHandoffRead          auth.Permission = "sessions:handoff:read"
	permHandoffWrite         auth.Permission = "sessions:handoff:write"
	permHandoffAdmin         auth.Permission = "sessions:handoff:admin"
	permHandoffResponseWrite auth.Permission = auth.CommunicationSessionHandoffResponseWrite

	permRouteRead  auth.Permission = "sessions:route:read"
	permRouteWrite auth.Permission = "sessions:route:write"
	permRouteAdmin auth.Permission = "sessions:route:admin"

	permSubscriptionRead  auth.Permission = "sessions:subscription:read"
	permSubscriptionWrite auth.Permission = "sessions:subscription:write"
	permSubscriptionAdmin auth.Permission = "sessions:subscription:admin"

	permEndpointRead  auth.Permission = "sessions:endpoint:read"
	permEndpointWrite auth.Permission = "sessions:endpoint:write"
	permEndpointAdmin auth.Permission = "sessions:endpoint:admin"
)

// communicationPermissionCatalog is the complete K3 (not K5) public catalog.
// The two route-specific write permissions are kept alongside the resource
// triads because they are part of communication-session's immutable ceiling.
var communicationPermissionCatalog = [...]auth.Permission{
	permChannelRead, permChannelWrite, permChannelAdmin,
	permMessageRead, permMessageWrite, permMessageAdmin, permMessageSendWrite,
	permDeliveryRead, permDeliveryWrite, permDeliveryAdmin,
	permDecisionRequestRead, permDecisionRequestWrite, permDecisionRequestAdmin,
	permHandoffRead, permHandoffWrite, permHandoffAdmin, permHandoffResponseWrite,
	permRouteRead, permRouteWrite, permRouteAdmin,
	permSubscriptionRead, permSubscriptionWrite, permSubscriptionAdmin,
	permEndpointRead, permEndpointWrite, permEndpointAdmin,
}

func communicationPermissions() []auth.Permission {
	return append([]auth.Permission(nil), communicationPermissionCatalog[:]...)
}

// communicationPermissionsReady validates the K3 slice inside the module's
// larger sessions catalog. Missing, duplicate and invented verbs on a K3
// resource all fail closed; unrelated K1/K2/runtime permissions are ignored.
func communicationPermissionsReady(declared []auth.Permission) bool {
	want := make(map[auth.Permission]struct{}, len(communicationPermissionCatalog))
	resources := make(map[string]struct{})
	for _, permission := range communicationPermissionCatalog {
		want[permission] = struct{}{}
		parts := strings.Split(string(permission), ":")
		resources[parts[1]] = struct{}{}
	}
	seen := make(map[auth.Permission]struct{}, len(want))
	for _, permission := range declared {
		parts := strings.Split(string(permission), ":")
		if len(parts) != 3 || parts[0] != Namespace {
			continue
		}
		if _, communicationResource := resources[parts[1]]; !communicationResource {
			continue
		}
		if _, expected := want[permission]; !expected {
			return false
		}
		if _, duplicate := seen[permission]; duplicate {
			return false
		}
		seen[permission] = struct{}{}
	}
	return len(seen) == len(want)
}

// APINamespace roots the module's routes at /v1/m/sessions/.
func (m *Module) APINamespace() string { return Namespace }

// Permissions declares the module's permissions so roles grant them by verb tier.
// The observe overlay's live-read, the operate tiers (run read/write/admin),
// the workspace-plane tiers (workspace read/write/admin), and the
// template tiers (template read/write/admin).
func (m *Module) Permissions() []auth.Permission {
	perms := append([]auth.Permission{permLiveRead}, runtimePermissions()...)
	perms = append(perms, workspacePermissions()...)
	perms = append(perms, templatePermissions()...)
	perms = append(perms, providerProfilePermissions()...)
	perms = append(perms, ownVendorKeyPermissions()...)
	perms = append(perms, permWorkRead, permWorkWrite, permWorkAdmin,
		permDecisionRead, permDecisionWrite, permDecisionAdmin,
		permLeaseRead, permLeaseWrite, permLeaseAdmin,
		permProtocolBindingRead, permProtocolBindingWrite, permProtocolBindingAdmin)
	perms = append(perms, schedulePermissions()...)
	perms = append(perms, bridgePermissions()...)
	return append(perms, communicationPermissions()...)
}

// APIRoutes mounts the module's observe read/stream endpoints, the operate
// (managed-run lifecycle) endpoints, and the workspace-plane endpoints.
func (m *Module) APIRoutes(reg api.RouteRegistrar) {
	m.liveRoutes(reg)
	m.runtimeRoutes(reg)
	// The caller's own Web Push devices (push.go).
	m.pushRoutes(reg)
	// The prompts the caller saved for themselves (quick_commands.go).
	m.quickCommandRoutes(reg)
	m.mailRoutes(reg)
	// Tool version rings: a candidate release tried on one agent group first.
	// Business implementation; Community keeps the published 501 routes.
	m.registerToolRingRoutes(reg)
	// Governed connections: a database, an SSH host or a service a session reaches
	// through the engine. Business implementation; Community keeps the 501 routes.
	m.registerConnectionRoutes(reg)
	// Sharing a session with guests, and a folder by link: Olivares AI Business.
	// Community registers every sharing route to refuse it naming Business, never a 404.
	m.shareRoutes(reg)
	m.workspaceRoutes(reg)
	m.netfolderRoutes(reg)
	// A stored restriction below its edition, and the administrator's lift (restriction_lift.go).
	m.restrictionRoutes(reg)
	m.templateRoutes(reg)
	m.providerProfileRoutes(reg)
	m.ownVendorKeyRoutes(reg)
	m.workRoutes(reg)
	m.protocolBindingRoutes(reg)
	m.communicationRoutes(reg)
	m.scheduleRoutes(reg)
	m.bridgeRoutes(reg)
}

// liveRoutes mounts the observe reads and the stream of observed sessions.
func (m *Module) liveRoutes(reg api.RouteRegistrar) {
	reg = moneyRoutes{RouteRegistrar: reg, m: m}
	reg.Handle("GET", "/live", permLiveRead, m.handleListLive)
	// B2: navigation by the row's own opaque reference. The bare external-id
	// routes below stay, and stay LEGACY: they answer only for a legacy row and
	// never pick "the first" of several profile-scoped rows sharing an id.
	reg.Handle("GET", "/live/by-id/{live_ref}", permLiveRead, m.handleGetLiveByID)
	reg.Handle("GET", "/live/by-id/{live_ref}/timeline", permLiveRead, m.handleTimelineByID)
	// The caller's own pin on an observed session (run_pin.go): interface state, so the
	// READ permission, as the run pin takes.
	reg.Handle("POST", "/live/by-id/{live_ref}/pin", permLiveRead, m.handlePinLive)
	reg.Handle("DELETE", "/live/by-id/{live_ref}/pin", permLiveRead, m.handleUnpinLive)
	reg.Handle("GET", "/live/{ref}", permLiveRead, m.handleGetLive)
	reg.Handle("GET", "/live/{ref}/timeline", permLiveRead, m.handleTimeline)
	reg.Handle("GET", "/stream", permLiveRead, m.handleStream)
}

// handleListLive lists live sessions, most-recently-active first. The recency
// sort is a custom order (no keyset cursor); for "more", raise the limit. The
// Claude Code state is derived per row at read time.
func (m *Module) handleListLive(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	q := listQuery(r)
	// Default recency order cannot combine with a keyset cursor, so it ignores
	// a client-supplied cursor. Complete reads opt into the store's stable ID order.
	if r.URL.Query().Get("pagination") != "cursor" {
		q.Cursor = ""
		q.Sort = []model.Sort{{Column: colLastEventAt, Desc: true}}
	}
	// cc_state is derived at read time (not a stored column), so an optional
	// cc_state filter is applied in-memory over the returned page.
	ccFilter := r.URL.Query().Get("cc_state")
	// B2: exact STORE filters for the rows of one profile and/or one external id —
	// the way a console finds the observation rows that share a managed run's
	// profile and id without ever joining them to the run. Both are equality on
	// persisted columns; neither implies attribution.
	if v := strings.TrimSpace(r.URL.Query().Get("provider_profile_ref")); v != "" {
		q.Filters = append(q.Filters, eq(colLiveProfileID, v))
	}
	if v := strings.TrimSpace(r.URL.Query().Get("session_ref")); v != "" {
		q.Filters = append(q.Filters, eq(colSessionRef, v))
	}
	out := listResponse[liveDTO]{Items: []liveDTO{}}
	own, ownOnly := m.sessionsListed(auth.WithAuthorizationRecording(r.Context(), nil), mc)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		// A live row carries its session's cost and tokens: a caller kept to their own
		// runs reads the rows of those runs, and no row the plane only observes.
		var ownRuns map[string]bool
		if ownOnly {
			refs, err := ownRunRefs(r.Context(), sc, own)
			if err != nil {
				return err
			}
			observed := own.Op == model.OpEqOrUnset // an administrator also reads observed rows
			if len(refs) == 0 && !observed {
				return nil
			}
			ownRuns = make(map[string]bool, len(refs)+1)
			for _, ref := range refs {
				ownRuns[ref] = true
			}
			if observed {
				ownRuns[""] = true
			} else {
				q.Filters = append(q.Filters, model.Filter{Column: colLiveRunRef, Op: model.OpIn, Value: refs})
			}
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		if ownOnly {
			// ponytail: an administrator's page is narrowed after the read (no store
			// predicate says "in this set or unset"), so it may hold fewer rows than asked.
			kept := recs[:0]
			for _, rec := range recs {
				if ownRuns[rec.String(colLiveRunRef)] {
					kept = append(kept, rec)
				}
			}
			recs = kept
		}
		pins, err := ownRunPinAts(r.Context(), sc, mc.Principal.Actor())
		if err != nil {
			return err
		}
		// Unless the list is narrowed or walked by cursor, it also carries the caller's
		// pinned sessions the page was too short to reach (as the run list does).
		query := r.URL.Query()
		if query.Get("pagination") != "cursor" && query.Get("provider_profile_ref") == "" &&
			query.Get("session_ref") == "" && ccFilter == "" {
			inPage := make(map[string]bool, len(recs))
			for _, rec := range recs {
				inPage[rec.String(model.ColID)] = true
			}
			extra, err := pinnedLiveOutside(r.Context(), sc, pins, inPage)
			if err != nil {
				return err
			}
			for _, rec := range extra {
				// A pin names a session, not a right to read it.
				if !ownOnly || ownRuns[rec.String(colLiveRunRef)] {
					recs = append(recs, rec)
				}
			}
		}
		for _, rec := range recs {
			dto := m.toLiveDTO(rec)
			if ccFilter != "" && dto.CCState != ccFilter {
				continue
			}
			decorateLivePin(&dto, pins)
			out.Items = append(out.Items, dto)
		}
		out.HasMore = page.HasMore
		out.Cursor = page.Cursor
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	// After the read, outside the store's scope: a run is read through the admission seam and
	// a transcript from disk.
	m.withholdConversation(r.Context(), mc, out.Items)
	m.withLastMessages(r.Context(), mc, "GET /live", out.Items)
	writeJSON(w, http.StatusOK, out)
}

// handleGetLive returns the live operation of the LEGACY row of one session by its bare external reference; a profile-scoped row is never returned here — read it by its live_ref.
func (m *Module) handleGetLive(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("session ref required"))
		return
	}
	var dto liveDTO
	found := false
	// Asked before the read: the admission seam reads the store, which a store of one
	// connection cannot do from inside it.
	own, ownOnly := m.sessionsListed(r.Context(), mc)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		// LEGACY selector: the row with no observation scope. A bare external id
		// is not enough to name a profile-scoped row, and "the first one" would be
		// a home this caller never asked for.
		recs, _, err := repo.List(r.Context(), model.Query{Filters: liveKeyFilters(ref, ""), Limit: 1})
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return nil
		}
		// Another person's row is concealed as absent, like GET /runs/{ref}.
		if ownOnly {
			mine, err := ownsRunRef(r.Context(), sc, own, recs[0].String(colLiveRunRef))
			if err != nil || !mine {
				return err
			}
		}
		found = true
		dto = m.toLiveDTO(recs[0])
		pins, err := ownRunPinAts(r.Context(), sc, mc.Principal.Actor())
		if err != nil {
			return err
		}
		decorateLivePin(&dto, pins)
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	one := []liveDTO{dto}
	m.withholdConversation(r.Context(), mc, one)
	writeJSON(w, http.StatusOK, one[0])
}

// concealOthersLive answers store.ErrNotFound for a live row that is not the caller's
// to read (own and ownOnly are readableRuns' answer, asked before the read): another person's row, or for a non-administrator one the plane
// only observes.
func concealOthersLive(ctx context.Context, sc store.Scope, own model.Filter, ownOnly bool, rec model.Record) error {
	if !ownOnly {
		return nil
	}
	mine, err := ownsRunRef(ctx, sc, own, rec.String(colLiveRunRef))
	if errors.Is(err, store.ErrNotFound) || err == nil && !mine {
		return store.ErrNotFound
	}
	return err
}

// handleGetLiveByID returns the live operation of one session row by its opaque live_ref, whichever channel it was observed through.
func (m *Module) handleGetLiveByID(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, ok := parseLiveRef(chi.URLParam(r, "live_ref"))
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	var dto liveDTO
	// Asked before the read: the admission seam reads the store, which a store of one
	// connection cannot do from inside it.
	own, ownOnly := m.sessionsListed(r.Context(), mc)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		rec, err := findLiveByID(r.Context(), sc, id)
		if err != nil {
			return err
		}
		if err := concealOthersLive(r.Context(), sc, own, ownOnly, rec); err != nil {
			return err
		}
		dto = m.toLiveDTO(rec)
		pins, err := ownRunPinAts(r.Context(), sc, mc.Principal.Actor())
		if err != nil {
			return err
		}
		decorateLivePin(&dto, pins)
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	one := []liveDTO{dto}
	m.withholdConversation(r.Context(), mc, one)
	m.withLastMessages(r.Context(), mc, "GET /live/by-id/{live_ref}", one)
	writeJSON(w, http.StatusOK, one[0])
}

// handleTimelineByID returns the timeline of exactly one session row by its live_ref: a scoped row by the events written with that reference, a legacy row by its legacy events.
func (m *Module) handleTimelineByID(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, ok := parseLiveRef(chi.URLParam(r, "live_ref"))
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	q, ok := timelineQuery(w, r)
	if !ok {
		return
	}
	out := listResponse[timelineDTO]{Items: []timelineDTO{}}
	// Asked before the read: the admission seam reads the store, which a store of one
	// connection cannot do from inside it. Timeline rows carry session content, so
	// another person's launched run stays its launcher's under oversight too.
	own, ownOnly := m.contentRuns(r.Context(), mc)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		live, err := findLiveByID(r.Context(), sc, id)
		if err != nil {
			return err
		}
		if err := concealOthersLive(r.Context(), sc, own, ownOnly, live); err != nil {
			return err
		}
		q.Filters = append(q.Filters, timelineFiltersFor(live)...)
		repo, err := sc.Ext(timelineKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, toTimelineDTO(rec))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleTimeline returns the LEGACY timeline of one session by its bare external reference — the events that carry no live_ref — in chronological (ingestion) order, keyset-paginated by the time-ordered row id.
func (m *Module) handleTimeline(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("session ref required"))
		return
	}
	q, ok := timelineQuery(w, r)
	if !ok {
		return
	}
	q.Filters = append(q.Filters, legacyTimelineFilters(ref)...)
	out := listResponse[timelineDTO]{Items: []timelineDTO{}}
	// Asked before the read: the admission seam reads the store, which a store of one
	// connection cannot do from inside it. Timeline rows carry session content, so
	// another person's launched run stays its launcher's under oversight too.
	own, ownOnly := m.contentRuns(r.Context(), mc)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		// A caller kept to their own runs reads the timeline of their own legacy row only.
		if ownOnly {
			lives, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			recs, _, err := lives.List(r.Context(), model.Query{Filters: liveKeyFilters(ref, ""), Limit: 1})
			if err != nil {
				return err
			}
			if len(recs) == 0 {
				return store.ErrNotFound
			}
			if err := concealOthersLive(r.Context(), sc, own, ownOnly, recs[0]); err != nil {
				return err
			}
		}
		repo, err := sc.Ext(timelineKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, toTimelineDTO(rec))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// timelineQuery is listQuery plus ?since (RFC 3339): only the events at or after it, so a
// reader of the last hour pages through an hour, not the session's whole life. A since
// that is no time is refused (400), never read as "all of it". It writes the refusal.
func timelineQuery(w http.ResponseWriter, r *http.Request) (model.Query, bool) {
	q := listQuery(r)
	if query := r.URL.Query(); query.Has("since") {
		since, err := time.Parse(time.RFC3339, query.Get("since"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody("since must be an RFC 3339 time"))
			return q, false
		}
		q.Filters = append(q.Filters, model.Filter{Column: colTLAt, Op: model.OpGte, Value: model.NewTimestamp(since).String()})
	}
	return q, true
}

// listQuery builds a List query from ?limit and ?cursor.
func listQuery(r *http.Request) model.Query {
	q := model.Query{}
	if c := r.URL.Query().Get("cursor"); c != "" {
		q.Cursor = c
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			q.Limit = n
		}
	}
	return q
}

// writeStoreError maps a store error to an HTTP status. Everything except this
// module's own not-found grouping is api.StoreErrorStatus
// (core/api/moduleerrors.go), the ONE mapping the whole product shares. Its
// residency-violation and not-leader arms used to live here and are gone from this
// function because the shared mapping now carries both, with the same status and
// the same sentence — this module was one of only two of thirty-six that had them,
// which is exactly the drift that mapping exists to end.
//
// r is the request being answered. The shared mapping asks it whether its own caller
// left (api.StoreErrorBodyForRequest, auth.CanceledByCaller): only then is a
// cancellation answered 408 request_abandoned; the same cancellation under a caller who
// is still there is the server's or a dependency's and keeps its 500.
func writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, nil)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUnknownEntity):
		// KEPT LOCAL, deliberately, and it is the arm that disagrees with the other
		// thirty-five. Aligned with core/api/errors.go, which answers 404 for BOTH.
		// This module used to fold ErrUnknownEntity in with the bad-query cases, so a
		// missing entity read as a client's malformed request; the shared mapping still
		// answers 400 there because twenty-three copies do and moving them is a
		// semantic decision about the sentinel, not a refactor (see moduleerrors.go).
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
	default:
		status, body, _ := api.StoreErrorBodyForRequest(r.Context(), err)
		writeJSON(w, status, body)
	}
}
