// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/store"
)

// connectorHealthDTO is the per-connector health projection returned by
// GET /v1/connectors/health. It composites the live roster status from the
// SourceRoster (running/failed/stopped) with the connector metadata from the
// ConnectorOnboarding catalog. Fields that require composition-root integration
// to populate (latency, error history, trend) are present in the contract and
// filled when the data is available — the endpoint is honest about what it knows.
type connectorHealthDTO struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Title         string `json:"title,omitempty"`
	Tenant        string `json:"tenant,omitempty"`
	Status        string `json:"status"`
	SourceMode    string `json:"source_mode"`
	Enabled       bool   `json:"enabled"`
	PollSeconds   int    `json:"poll_seconds,omitempty"`
	LastPolledAt  string `json:"last_polled_at,omitempty"`
	ErrorCount24h int    `json:"error_count_24h"`
	AvgLatencyMS  int64  `json:"avg_latency_ms"`
	Trend         string `json:"trend"`
	HealthState   string `json:"health_state"`
}

// connectorHealthResponse wraps the per-connector health list. Items is the
// non-nullable array type: a deployment with no connectors wired is the NORMAL
// first-boot posture, and it must read as [] like any other empty page.
type connectorHealthResponse struct {
	Items     JSONArray[connectorHealthDTO] `json:"items"`
	Summary   connectorSummaryDTO           `json:"summary"`
	Timestamp string                        `json:"timestamp"`
}

// connectorSummaryDTO aggregates connector fleet health.
type connectorSummaryDTO struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Failed   int `json:"failed"`
	Stopped  int `json:"stopped"`
	Disabled int `json:"disabled"`
}

// handleConnectorHealth returns per-connector health metrics. It composites the
// live source roster status with connector catalog metadata. Gated on
// health:status:read so any admin/viewer with health permission can see it (not
// superadmin-only like the source roster CRUD).
func (s *Server) handleConnectorHealth(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	tenant := mc.Tenant

	ctx := r.Context()
	now := s.clock.Now()

	// Build the connector catalog index (kind → title) for enrichment.
	titleByKind := make(map[string]string)
	if s.connectorOnboarding != nil {
		if catalog, err := s.connectorOnboarding.ListConnectors(ctx); err == nil {
			for _, c := range catalog {
				titleByKind[c.Kind] = c.Title
			}
		}
	}

	// Read the live roster — the authoritative source of connector running state.
	var items []connectorHealthDTO
	var summary connectorSummaryDTO
	var tally rosterTally
	if s.sourceRoster != nil {
		sources, err := s.sourceRoster.ListSources(ctx)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		items = make([]connectorHealthDTO, 0, len(sources))
		for _, src := range sources {
			// The roster's store scope is deployment-global, but each source names
			// the business tenant whose observations it produces. Project before
			// building either row metadata or the aggregate so neither can disclose
			// a foreign, unassigned, or malformed roster entry.
			if src.Tenant != tenant.String() {
				continue
			}
			state := connectorStateToHealth(src.Enabled, src.Status)
			// The trend follows the shared classification, not the literal
			// "failed": a source the engine refused to wire reported "stable",
			// which is a trend line saying nothing is wrong about a row that has
			// never carried a byte.
			trend := "stable"
			if classifyRosterEntry(src.Enabled, src.Status).isRosterError() {
				trend = "down"
			}

			dto := connectorHealthDTO{
				Name:        src.Name,
				Kind:        src.Kind,
				Title:       titleByKind[src.Kind],
				Tenant:      src.Tenant,
				Status:      src.Status,
				SourceMode:  rosterEntrySourceMode(src),
				Enabled:     src.Enabled,
				PollSeconds: src.PollSeconds,
				Trend:       trend,
				HealthState: state,
			}
			items = append(items, dto)
			tally.add(src.Enabled, src.Status)
		}
		summary.Total = tally.Total
		summary.Running = tally.Running
		summary.Failed = tally.Errored
		summary.Stopped = tally.Halted
		summary.Disabled = tally.Disabled
	} else {
		items = []connectorHealthDTO{}
	}

	writeJSON(w, http.StatusOK, connectorHealthResponse{
		Items:     items,
		Summary:   summary,
		Timestamp: now.String(),
	})
}

// connectorStateToHealth maps a roster row to the health state the console badge
// renders. It takes `enabled` because the row's badge cannot be read from the
// status alone: "not_wired" on a row nobody enabled is nothing to act on, while
// the same status on an ENABLED row is a source the engine refused to start. That
// second case used to render "unknown", a badge an operator reads as benign.
func connectorStateToHealth(enabled bool, status string) string {
	switch classifyRosterEntry(enabled, status) {
	case rosterRunning:
		return "healthy"
	case rosterErrored:
		return "down"
	case rosterHalted:
		return "degraded"
	case rosterDisabled:
		return "unknown"
	default:
		// A status this build does not know, or a row whose enabled flag and
		// status contradict each other. Not "unknown": nobody can act on a badge
		// that says nothing, and an unrecognized state is not evidence of health.
		return "down"
	}
}

// --- Public status page (GET /status) ----------------------------------------

// The public status vocabulary. `not_configured` is deliberately a value of its
// own and NOT a flavor of `degraded`: a fresh, correct install with no optional
// provider is incomplete, not broken, and reporting it as broken trains
// operators to ignore the one word that must stay meaningful. Ordered by
// severity in worst(); anything unrecognized outranks `operational`.
const (
	statusOperational   = "operational"
	statusNotConfigured = "not_configured"
	statusDegraded      = "degraded"
	statusOutage        = "outage"
)

// componentStatusDTO is one component in the public status page.
type componentStatusDTO struct {
	Name                string `json:"name"`
	Status              string `json:"status"`
	EmbedderKind        string `json:"embedder_kind,omitempty"`
	RetrievalSemantic   *bool  `json:"retrieval_semantic,omitempty"`
	Reason              string `json:"reason,omitempty"`
	GuardProfile        string `json:"guard_profile,omitempty"`
	GuardWarning        string `json:"guard_warning,omitempty"`
	GuardDowngradeCount int    `json:"guard_downgrade_count,omitempty"`
	// OpenIncidents is set only on a component a module adds (StatusComponent).
	OpenIncidents *int `json:"open_incidents,omitempty"`
	// Database is on the store component only: what the last check of the server's own
	// database file found. Absent when the server keeps no such file.
	Database *databaseStateDTO `json:"database,omitempty"`
}

// StatusComponent is one component a module of the licensed edition adds to GET /status: how
// many subjects it watches, how many of them are down or degraded, and how many incidents are
// open. The page is public, so it carries counts and no name.
type StatusComponent struct {
	Name                                    string
	Subjects, Down, Degraded, OpenIncidents int
}

// dto words the counts as the connector fleet is worded: all down is an outage, any fault a
// degradation.
func (c StatusComponent) dto() componentStatusDTO {
	out := componentStatusDTO{Name: c.Name, Status: statusOperational, OpenIncidents: &c.OpenIncidents}
	switch {
	case c.Down == c.Subjects:
		out.Status = statusOutage
	case c.Down+c.Degraded > 0:
		out.Status = statusDegraded
	}
	return out
}

// DataDirectoryNotice is what a server has to say about its data directory when several servers
// serve one database: they share one, because it holds what the database does not. The zero value
// is nothing to say.
type DataDirectoryNotice string

const (
	// DataDirectoryInUse: this server leads and another one still uses the data directory, so no
	// session starts here until that one gives it back.
	DataDirectoryInUse DataDirectoryNotice = "in_use"
	// DataDirectorySilent: this server leads and the storage of the data directory does not answer, so
	// no session starts here until it does.
	DataDirectorySilent DataDirectoryNotice = "silent"
	// DataDirectoryUnlocked: this server leads and cannot lock the data directory, so it cannot tell
	// whether another one uses it, and no session starts here until it can.
	DataDirectoryUnlocked DataDirectoryNotice = "unlocked"
	// DataDirectoryApart: this server has another data directory than the one that leads, or led
	// before it.
	DataDirectoryApart DataDirectoryNotice = "apart"
)

// component is the row of the public status, and false while there is nothing to say. Servers with a
// data directory each run as they always did, so theirs is a gap in the installation and no fault.
func (n DataDirectoryNotice) component() (componentStatusDTO, bool) {
	c := componentStatusDTO{Name: "data_directory"}
	switch n {
	case DataDirectoryInUse:
		c.Status = statusDegraded
		c.Reason = "another server still uses the data directory; no session starts here until it gives it back"
	case DataDirectorySilent:
		c.Status = statusDegraded
		c.Reason = "the storage of the data directory does not answer; no session starts here until it does"
	case DataDirectoryUnlocked:
		c.Status = statusOutage
		c.Reason = "this server cannot lock the data directory, so it cannot tell whether another server uses it; no session starts here until it can, and its log says why"
	case DataDirectoryApart:
		c.Status = statusNotConfigured
		c.Reason = "this server's data directory is not the one of the server that leads, or led before it: files, transcripts, tool sign-ins and keys kept there are missing here"
	default:
		return componentStatusDTO{}, false
	}
	return c, true
}

// publicStatusResponse is the unauthenticated aggregate status returned by
// GET /status — the honest external availability signal. It exposes ONLY
// component-level operational/not_configured/degraded/outage state and, for a
// component a module adds, its number of open incidents; no tenant data, no
// connector names, no error details. Status is this server's own: a component a
// module adds is not in it, so a probe of the server does not fail because
// something the server watches went down.
type publicStatusResponse struct {
	Status              string               `json:"status"`
	Components          []componentStatusDTO `json:"components"`
	Timestamp           string               `json:"timestamp"`
	EmbedderKind        string               `json:"embedder_kind"`
	RetrievalSemantic   bool                 `json:"retrieval_semantic"`
	KnowledgeReason     string               `json:"knowledge_status_reason,omitempty"`
	GuardProfile        string               `json:"guard_profile"`
	GuardWarning        string               `json:"guard_warning,omitempty"`
	GuardDowngradeCount int                  `json:"guard_downgrade_count,omitempty"`
}

func (s *Server) currentKnowledgeStatus(ctx context.Context) KnowledgeStatus {
	if s.knowledgeStatus == nil {
		// No provider wired at all: this is a composition-root fault, not the
		// operator declining an optional provider — hence impaired, not
		// not_configured.
		return KnowledgeStatus{
			EmbedderKind:      "local-hash",
			RetrievalSemantic: false,
			Reason:            "knowledge_status_provider_unwired",
			Posture:           PostureImpaired,
			GuardProfile:      "acl_aware",
		}
	}
	st := s.knowledgeStatus.KnowledgeStatus(ctx)
	if st.EmbedderKind == "" {
		st.EmbedderKind = "local-hash"
	}
	if st.GuardProfile == "" {
		st.GuardProfile = "acl_aware"
	}
	return st
}

// handlePublicStatus is the unauthenticated status page endpoint. It probes the
// same signals as /readyz (store ping, leader status) and enriches with the
// connector fleet aggregate when available. No sensitive data is exposed.
func (s *Server) handlePublicStatus(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	writeJSON(w, http.StatusOK, s.publicStatusProjection(r.Context()))
}

// publicStatusProjection builds the public, non-sensitive status value without
// an HTTP loopback. The support-bundle endpoint calls this same function so its
// status section cannot drift from GET /status. No read consumes a degraded
// ingest signal (noteIngestLoss): every reader sees it for the same hold.
func (s *Server) publicStatusProjection(ctx context.Context) publicStatusResponse {
	now := s.clock.Now()

	components := make([]componentStatusDTO, 0, 5)
	overallWorst := statusOperational

	// API: alive by definition (we are serving this request).
	components = append(components, componentStatusDTO{Name: "api", Status: statusOperational})

	// Knowledge: the embedder posture is process-level and non-secret. A local-hash
	// fallback keeps the plane usable but retrieval is lexical, not semantic, so it
	// stays a persistent signal rather than a boot-only log line — but WHICH signal
	// depends on why. No provider at all is the product's deliberate default
	// (not_configured); a half-written provider block, a policy denial or an
	// unreadable gate is a fault (degraded). An operator-driven guard downgrade is a
	// live posture change on a configured plane and stays degraded regardless.
	knowledgeStatus := s.currentKnowledgeStatus(ctx)
	var knowledgeComponentStatus string
	switch {
	case knowledgeStatus.GuardDowngradeCount > 0:
		knowledgeComponentStatus = statusDegraded
	case knowledgeStatus.RetrievalSemantic:
		knowledgeComponentStatus = statusOperational
	case knowledgeStatus.Posture == PostureNotConfigured:
		knowledgeComponentStatus = statusNotConfigured
	default:
		knowledgeComponentStatus = statusDegraded
	}
	overallWorst = worst(overallWorst, knowledgeComponentStatus)
	semantic := knowledgeStatus.RetrievalSemantic
	components = append(components, componentStatusDTO{
		Name:                "knowledge",
		Status:              knowledgeComponentStatus,
		EmbedderKind:        knowledgeStatus.EmbedderKind,
		RetrievalSemantic:   &semantic,
		Reason:              knowledgeStatus.Reason,
		GuardProfile:        knowledgeStatus.GuardProfile,
		GuardWarning:        knowledgeStatus.GuardWarning,
		GuardDowngradeCount: knowledgeStatus.GuardDowngradeCount,
	})

	// Store: ping with a short timeout.
	storeStatus, storeReason := statusOperational, ""
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.st.Ping(pingCtx); err != nil {
		storeStatus = statusOutage
		overallWorst = worst(overallWorst, statusOutage)
	} else if !s.st.Leader().Active() {
		storeStatus, storeReason = statusDegraded, "this server stands by: it does not lead, and only the server that leads writes"
		overallWorst = worst(overallWorst, statusDegraded)
	}
	storeComponent := componentStatusDTO{Name: "store", Status: storeStatus, Reason: storeReason, Database: s.databaseState()}
	if storeComponent.Database != nil {
		storeComponent.Database.Damage = "" // what the check reported is the administrator's
		if storeComponent.Database.State == databaseDamaged {
			storeComponent.Status = worst(storeStatus, statusDegraded)
			storeComponent.Reason = "database_damaged"
			overallWorst = worst(overallWorst, statusDegraded)
		}
	}
	components = append(components, storeComponent)

	// Connectors: aggregate fleet status (no names/details).
	connStatus := statusOperational
	if s.sourceRoster != nil {
		sources, err := s.sourceRoster.ListSources(ctx)
		switch {
		case err != nil:
			// COULD NOT LOOK is not clean. This branch used to be `if err == nil`
			// with no else, so a roster the engine could not read left the public
			// status page saying "connectors: operational" — the monitoring signal
			// went green precisely when nobody knew whether the sources worked.
			connStatus = statusDegraded
		default:
			var tally rosterTally
			for _, src := range sources {
				tally.add(src.Enabled, src.Status)
			}
			// The denominator is the ENABLED rows: a fleet of ten with nine
			// switched off and the tenth broken is a total outage of what the
			// operator asked to be running, and diluting it by the disabled rows
			// would report it as merely degraded.
			if enabled := tally.enabledTotal(); enabled > 0 {
				if tally.Errored == enabled {
					connStatus = statusOutage
				} else if tally.Errored > 0 || tally.Halted > 0 {
					connStatus = statusDegraded
				}
			}
		}
	}
	overallWorst = worst(overallWorst, connStatus)
	components = append(components, componentStatusDTO{Name: "connectors", Status: connStatus})

	// Ingest: when the bus exposes saturation counters, derive this component from
	// counter DELTAS and current queue pressure. The public response carries only
	// the coarse status; subscriber/module names stay on the privileged console
	// route. Embedders without the optional provider retain the historical
	// store-mirror fallback because there is no more truthful signal available.
	ingestStatus := s.currentIngestStatus(storeStatus)
	overallWorst = worst(overallWorst, ingestStatus)
	components = append(components, componentStatusDTO{Name: "ingest", Status: ingestStatus})

	// Audit spool: present only when an audit-ledger budget is
	// declared — silence otherwise, like the console summary. The public page
	// carries only the COARSE posture (no byte counts, no per-tenant drop data):
	// an engaged block-mode spool refuses governed writes (outage), an engaged
	// degrade-mode spool is dropping evidence under the declared policy
	// (degraded). Both are exactly what a status page exists to say out loud.
	if statuser, ok := s.st.(store.AuditSpoolStatuser); ok {
		spool, configured, err := statuser.AuditSpoolStatus(ctx)
		if err != nil {
			s.log.Warn("api: audit spool status unavailable for public status", "err", err, "request_id", requestID(ctx))
		} else if configured {
			spoolStatus := statusOperational
			reason := ""
			if spool.Engaged {
				if spool.OnFull == store.AuditSpoolBlock {
					spoolStatus = statusOutage
					reason = "audit spool budget exhausted; governed writes are refused (mode=block)"
				} else {
					spoolStatus = statusDegraded
					reason = "audit spool budget engaged; evidence is dropping under the declared policy (mode=degrade)"
				}
			}
			overallWorst = worst(overallWorst, spoolStatus)
			components = append(components, componentStatusDTO{Name: "audit_spool", Status: spoolStatus, Reason: reason})
		}
	}

	// The data directory: present only when there is something to say about it, which takes
	// several servers on one database.
	if s.dataDirectory != nil {
		if c, said := s.dataDirectory().component(); said {
			overallWorst = worst(overallWorst, c.Status)
			components = append(components, c)
		}
	}

	if s.statusComponents != nil {
		for _, c := range s.statusComponents(ctx) {
			if c.Subjects > 0 {
				components = append(components, c.dto())
			}
		}
	}

	return publicStatusResponse{
		Status:              overallWorst,
		Components:          components,
		Timestamp:           now.String(),
		EmbedderKind:        knowledgeStatus.EmbedderKind,
		RetrievalSemantic:   knowledgeStatus.RetrievalSemantic,
		KnowledgeReason:     knowledgeStatus.Reason,
		GuardProfile:        knowledgeStatus.GuardProfile,
		GuardWarning:        knowledgeStatus.GuardWarning,
		GuardDowngradeCount: knowledgeStatus.GuardDowngradeCount,
	}
}

// ingestLossHold is how long ingest stays degraded after the bus last lost or
// blocked an event. It outlasts the console's 30 s poll many times over, so every
// poll inside it reports the loss, however many readers poll.
const ingestLossHold = 5 * time.Minute

// currentIngestStatus is the ingest verdict of one bus snapshot. It is degraded
// while a loss or backpressure increase is held (noteIngestLoss), or while a
// queue is at or above 80% capacity. A historical non-zero counter alone is not
// a permanent incident: it ages out after ingestLossHold.
func (s *Server) currentIngestStatus(storeStatus string) string {
	if s.busStats == nil {
		return storeStatus
	}
	current := s.busStats.BusStats()
	degraded := s.noteIngestLoss(current)
	if !degraded {
		for _, subscriber := range current.Subscribers {
			if subscriber.Capacity > 0 &&
				float64(subscriber.Depth)/float64(subscriber.Capacity) >= 0.8 {
				degraded = true
				break
			}
		}
	}
	if degraded {
		return statusDegraded
	}
	return statusOperational
}

// noteIngestLoss is the ONE place that advances the ingest-loss baseline. It
// compares the snapshot with the previous one and stamps the time of an
// increase; it never clears that stamp, so no read consumes the signal: it
// reports whether a loss was seen within ingestLossHold.
func (s *Server) noteIngestLoss(current eventbus.Stats) bool {
	s.busStatusMu.Lock()
	defer s.busStatusMu.Unlock()
	now := s.clock.Now().Time()
	if s.busHasLastStats && busLossIncreased(s.busLastStats, current) {
		s.busLossAt = now
	}
	s.busLastStats = cloneBusStats(current)
	s.busHasLastStats = true
	return !s.busLossAt.IsZero() && now.Sub(s.busLossAt) < ingestLossHold
}

func busLossIncreased(previous, current eventbus.Stats) bool {
	return current.PublishBlocked > previous.PublishBlocked ||
		current.Dropped > previous.Dropped ||
		current.DroppedTelemetry > previous.DroppedTelemetry ||
		current.DroppedNotify > previous.DroppedNotify
}

func cloneBusStats(stats eventbus.Stats) eventbus.Stats {
	stats.Subscribers = append([]eventbus.SubscriberStats(nil), stats.Subscribers...)
	return stats
}

// worst returns the more-severe of two status strings. `not_configured` outranks
// `operational` (the plane is delivering less than the whole product) but loses to
// `degraded`: a real fault anywhere always dominates the aggregate word, so an
// unprovisioned optional capability can never mask a broken component. Anything
// unrecognized is treated as a fault, never as healthy.
func worst(a, b string) string {
	r := func(s string) int {
		switch s {
		case statusOutage:
			return 3
		case statusOperational:
			return 0
		case statusNotConfigured:
			return 1
		default: // degraded, and anything this build does not recognize
			return 2
		}
	}
	if r(b) > r(a) {
		return b
	}
	return a
}
