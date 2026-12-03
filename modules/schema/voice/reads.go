// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE READS OF WHAT A VOICE BUILD STORED. Voice reads below its edition (modules.json
// reads_below, EDITIONS rule 2.5): in the build that carries the module, what a person stored
// stays readable under a lapsed or lower license. The voice module serves these reads through
// this file. The Community build carries no voice: there its registry placeholder serves
// nothing and refuses every route naming Engineer, and the rows stay in the store.

// The permissions of the voice routes. The reads ask PermSessionRead.
const (
	PermSessionRead  auth.Permission = "voice:session:read"
	PermPolicyAdmin  auth.Permission = "voice:policy:admin"
	PermSessionAdmin auth.Permission = "voice:session:admin"
)

// Recency windows for deriving a session's liveness at read time, never stored.
const (
	DefaultActiveWindow = 2 * time.Minute
	DefaultIdleWindow   = 30 * time.Minute
)

// Derived session states (never stored; computed from last-activity recency).
const (
	StateLive  = "live"
	StateIdle  = "idle"
	StateEnded = "ended"
)

// SessionDTO projects a voice session's METADATA with its read-time-derived state.
// There is no audio/transcript-text field by construction; transcript_ref_hash is a
// one-way hash of an external locator that proves a transcript exists without holding it.
type SessionDTO struct {
	ID                string `json:"id"`
	SessionRef        string `json:"session_ref"`
	AgentRef          string `json:"agent_ref"`
	ModelRef          string `json:"model_ref,omitempty"`
	ProviderRef       string `json:"provider_ref,omitempty"`
	PrincipalRef      string `json:"principal_ref,omitempty"`
	PolicyRef         string `json:"policy_ref,omitempty"`
	LanguageCode      string `json:"language_code,omitempty"`
	State             string `json:"state"` // derived: live | idle | ended
	UserTurns         int64  `json:"user_turns"`
	AgentTurns        int64  `json:"agent_turns"`
	TurnCount         int64  `json:"turn_count"`
	DurationMS        int64  `json:"duration_ms"`
	LatencyAvgMS      int64  `json:"latency_avg_ms"`
	LatencyMaxMS      int64  `json:"latency_max_ms"`
	Governed          bool   `json:"governed"`
	FirstEventAt      string `json:"first_event_at,omitempty"`
	LastEventAt       string `json:"last_event_at,omitempty"`
	ClosedReason      string `json:"closed_reason,omitempty"`
	TranscriptRefHash string `json:"transcript_ref_hash,omitempty"`
	Transport         string `json:"transport,omitempty"`
	CallRef           string `json:"call_ref,omitempty"`
	FromRedacted      string `json:"from_redacted,omitempty"`
	ToRedacted        string `json:"to_redacted,omitempty"`
	CreatedAt         string `json:"created_at"`
}

// PolicyDTO projects a voice-open governance policy.
type PolicyDTO struct {
	ID                 string         `json:"id"`
	AgentRef           string         `json:"agent_ref"`
	AllowedModelRef    string         `json:"allowed_model_ref"`
	AllowedProviderRef string         `json:"allowed_provider_ref"`
	MaxSessionMinutes  int64          `json:"max_session_minutes,omitempty"`
	MaxLatencyMS       int64          `json:"max_latency_ms,omitempty"`
	Calls              *CallPolicyDTO `json:"calls,omitempty"`
	SetBy              string         `json:"set_by"`
	UpdatedAt          string         `json:"updated_at"`
}

// DecisionDTO projects one append-only open/close governance-evidence row.
type DecisionDTO struct {
	ID                   string `json:"id"`
	SessionRef           string `json:"session_ref"`
	AgentRef             string `json:"agent_ref"`
	RequestedModelRef    string `json:"requested_model_ref"`
	RequestedProviderRef string `json:"requested_provider_ref"`
	PolicyRef            string `json:"policy_ref,omitempty"`
	Op                   string `json:"op"`
	PolicyVerdict        string `json:"policy_verdict"`
	PlanHash             string `json:"plan_hash,omitempty"`
	ApprovalRef          string `json:"approval_ref,omitempty"`
	GateStatus           string `json:"gate_status"`
	OpStatus             string `json:"op_status"`
	DispatchRef          string `json:"dispatch_ref,omitempty"`
	Actor                string `json:"actor"`
	ActorKind            string `json:"actor_kind"`
	Result               string `json:"result,omitempty"`
	OccurredAt           string `json:"occurred_at"`
}

// Reads serves the stored voice sessions, their decisions and the policies. Clock and the
// two windows derive a session's state at read time; the zero value uses the system clock
// and the default windows.
type Reads struct {
	Clock        model.Clock
	ActiveWindow time.Duration
	IdleWindow   time.Duration
}

func (rd Reads) clock() model.Clock {
	if rd.Clock == nil {
		return model.SystemClock{}
	}
	return rd.Clock
}

func (rd Reads) windows() (time.Duration, time.Duration) {
	active, idle := rd.ActiveWindow, rd.IdleWindow
	if active == 0 {
		active = DefaultActiveWindow
	}
	if idle == 0 {
		idle = DefaultIdleWindow
	}
	return active, idle
}

// Session projects a session record, deriving live/idle/ended from last-event recency and
// the mean latency from the running sum/count.
func (rd Reads) Session(rec model.Record) SessionDTO {
	user, agent := rec.Int(ColUserTurns), rec.Int(ColAgentTurns)
	avg := int64(0)
	if c := rec.Int(ColLatencyCount); c > 0 {
		avg = rec.Int(ColLatencySumMS) / c
	}
	active, idle := rd.windows()
	return SessionDTO{
		ID:                rec.String(model.ColID),
		SessionRef:        rec.String(ColSessionRef),
		AgentRef:          rec.String(ColAgentRef),
		ModelRef:          rec.String(ColModelRef),
		ProviderRef:       rec.String(ColProviderRef),
		PrincipalRef:      rec.String(ColPrincipalRef),
		PolicyRef:         rec.String(ColPolicyRef),
		LanguageCode:      rec.String(ColLanguageCode),
		State:             DeriveState(rec.String(ColLastEventAt), rd.clock(), active, idle),
		UserTurns:         user,
		AgentTurns:        agent,
		TurnCount:         user + agent,
		DurationMS:        rec.Int(ColDurationMS),
		LatencyAvgMS:      avg,
		LatencyMaxMS:      rec.Int(ColLatencyMaxMS),
		Governed:          rec.Bool(ColGoverned),
		FirstEventAt:      rec.String(ColFirstEventAt),
		LastEventAt:       rec.String(ColLastEventAt),
		ClosedReason:      rec.String(ColClosedReason),
		TranscriptRefHash: rec.String(ColTranscriptRef),
		Transport:         rec.String(ColTransport),
		CallRef:           rec.String(ColCallRef),
		FromRedacted:      rec.String(ColFromRedacted),
		ToRedacted:        rec.String(ColToRedacted),
		CreatedAt:         rec.String(model.ColCreatedAt),
	}
}

// Policy projects a voice-open policy record.
func Policy(rec model.Record) PolicyDTO {
	return PolicyDTO{
		ID:                 rec.String(model.ColID),
		AgentRef:           rec.String(ColPolAgentRef),
		AllowedModelRef:    rec.String(ColAllowedModel),
		AllowedProviderRef: rec.String(ColAllowedProvi),
		MaxSessionMinutes:  rec.Int(ColMaxSessionMin),
		MaxLatencyMS:       rec.Int(ColMaxLatencyMS),
		Calls:              parseCallPolicy(rec.String(ColCallsJSON)),
		SetBy:              rec.String(ColPolicySetBy),
		UpdatedAt:          rec.String(model.ColUpdatedAt),
	}
}

func parseCallPolicy(raw string) *CallPolicyDTO {
	if raw == "" {
		return nil
	}
	var out CallPolicyDTO
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	out.ToPatterns = append([]string(nil), out.ToPatterns...)
	out.FromPatterns = append([]string(nil), out.FromPatterns...)
	return &out
}

// Decision projects one ledger record.
func Decision(rec model.Record) DecisionDTO {
	return DecisionDTO{
		ID:                   rec.String(model.ColID),
		SessionRef:           rec.String(ColDecSessionRef),
		AgentRef:             rec.String(ColDecAgentRef),
		RequestedModelRef:    rec.String(ColReqModelRef),
		RequestedProviderRef: rec.String(ColReqProviRef),
		PolicyRef:            rec.String(ColDecPolicyRef),
		Op:                   rec.String(ColOp),
		PolicyVerdict:        rec.String(ColPolicyVerdict),
		PlanHash:             rec.String(ColPlanHash),
		ApprovalRef:          rec.String(ColApprovalRef),
		GateStatus:           rec.String(ColGateStatus),
		OpStatus:             rec.String(ColOpStatus),
		DispatchRef:          LedgerDispatchRef(rec.String(ColDispatchRef)),
		Actor:                rec.String(ColActor),
		ActorKind:            rec.String(ColActorKind),
		Result:               rec.String(ColResult),
		OccurredAt:           rec.String(ColOccurredAt),
	}
}

// LedgerDispatchRef keeps connection credentials out of retained evidence and read
// projections of older rows. Plain provider handles keep their value.
func LedgerDispatchRef(ref string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(ref), &fields) == nil {
		if _, credential := fields["credential"]; credential {
			sum := sha256.Sum256([]byte(ref))
			return "sha256:" + hex.EncodeToString(sum[:])
		}
	}
	return ref
}

// DeriveState maps a session's last-event recency to live/idle/ended at read time.
func DeriveState(lastTS string, clock model.Clock, active, idle time.Duration) string {
	t, err := model.ParseTimestamp(lastTS)
	if err != nil {
		return StateEnded
	}
	switch d := clock.Now().Time().Sub(t.Time()); {
	case d <= active:
		return StateLive
	case d <= idle:
		return StateIdle
	default:
		return StateEnded
	}
}

// ListSessions lists voice sessions with read-time-derived state, metadata only.
func (rd Reads) ListSessions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out := api.ListResponse[SessionDTO]{Items: []SessionDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(SessionKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), listQuery(r))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, rd.Session(rec))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	writeList(w, out, err)
}

// GetSession returns one session's metadata by its reference.
func (rd Reads) GetSession(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		api.WriteJSON(w, http.StatusBadRequest, api.ModuleErrorBody("session ref required"))
		return
	}
	var dto SessionDTO
	found := false
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(SessionKind)
		if err != nil {
			return err
		}
		list, _, err := repo.List(r.Context(), model.Query{Filters: []model.Filter{eq(ColSessionRef, ref)}, Limit: 1})
		if err != nil {
			return err
		}
		if len(list) > 0 {
			dto, found = rd.Session(list[0]), true
		}
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !found {
		api.WriteJSON(w, http.StatusNotFound, api.ModuleErrorBody("not found"))
		return
	}
	api.WriteJSON(w, http.StatusOK, dto)
}

// SessionDecisions lists the append-only open/close ledger for one session.
func (Reads) SessionDecisions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	if ref == "" {
		api.WriteJSON(w, http.StatusBadRequest, api.ModuleErrorBody("session ref required"))
		return
	}
	listDecisions(w, r, mc, nil, eq(ColDecSessionRef, ref))
}

// Decisions lists the whole append-only open/close ledger for the tenant, newest first: the
// page limit keeps the most recent decisions, not the oldest ones.
func (Reads) Decisions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// THE ORDER DECIDES WHICH ROWS SURVIVE THE TRIM. Without Sort the store orders by
	// `id ASC` (UUIDv7, by time), so a page would hold the OLDEST decisions of a tenant
	// with history. The per-session route keeps the session's chronology on purpose.
	listDecisions(w, r, mc, []model.Sort{{Column: ColOccurredAt, Desc: true}})
}

// listDecisions serves one page of the ledger. sorts is ignored when the request carries a
// cursor: a custom Sort disables the keyset cursor and the store rejects the two together.
func listDecisions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, sorts []model.Sort, filters ...model.Filter) {
	q := listQuery(r)
	q.Filters = append(q.Filters, filters...)
	if q.Cursor == "" {
		q.Sort = sorts
	}
	out := api.ListResponse[DecisionDTO]{Items: []DecisionDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(DecisionKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, Decision(rec))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	writeList(w, out, err)
}

// ListPolicies lists the voice-open policies.
func (Reads) ListPolicies(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out := api.ListResponse[PolicyDTO]{Items: []PolicyDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(PolicyKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), listQuery(r))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, Policy(rec))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	writeList(w, out, err)
}

func writeList[T any](w http.ResponseWriter, out api.ListResponse[T], err error) {
	if err != nil {
		writeStoreError(w, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// writeStoreError maps a store error to the engine's status (api.StoreErrorBody).
func writeStoreError(w http.ResponseWriter, err error) {
	status, body, _ := api.StoreErrorBody(err)
	api.WriteJSON(w, status, body)
}

// listQuery builds a List query from ?limit and ?cursor.
func listQuery(r *http.Request) model.Query {
	q := model.Query{Cursor: r.URL.Query().Get("cursor")}
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			q.Limit = n
		}
	}
	return q
}

func eq(col string, val any) model.Filter {
	return model.Filter{Column: col, Op: model.OpEq, Value: val}
}
