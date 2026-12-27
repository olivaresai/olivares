// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// permSpendRead is the money permission: the one every spend read of the product asks
// (modules/finops). A person it does not admit sees what their own sessions cost, in
// every edition, and what other people's sessions did, never what they cost.
//
// What their own sessions cost is the read of a person who holds the provider accounts'
// read (permAccountRead: a viewer, an editor, an administrator, an owner).
// A member holds no provider account and works in a portal that shows no money: without the
// money permission, no answer of theirs carries a cost
// field, their own sessions and their own usage (GET /usage, in tokens) included.
const permSpendRead auth.Permission = "finops:spend:read"

// moneyRoutes mounts the routes that can answer with what sessions cost: the live and
// stream reads (liveRoutes), GET /usage and every run route (runtimeRoutes: run reads
// and actions answer with the run). For a caller the money permission does not admit,
// no answer of theirs carries a cost field but about their own sessions, so a route
// added later is covered too.
type moneyRoutes struct {
	api.RouteRegistrar
	m *Module
}

func (r moneyRoutes) Handle(method, pattern string, perm auth.Permission, h api.ModuleHandler) {
	r.RouteRegistrar.Handle(method, pattern, perm, r.m.withoutMoneyUnlessAdmitted(h))
}

func (r moneyRoutes) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, h api.ModuleHandler) {
	r.RouteRegistrar.HandleEntity(method, pattern, perm, ref, r.m.withoutMoneyUnlessAdmitted(h))
}

func (m *Module) withoutMoneyUnlessAdmitted(next api.ModuleHandler) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		probeCtx := r.Context()
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			probeCtx = auth.WithAuthorizationRecording(probeCtx, nil)
		}
		if !mc.Admits(probeCtx, permSpendRead, auth.ResourceFor(permSpendRead)) {
			var own *ownRunSet // nil: no cost field at all, their own sessions' included
			if mc.Admits(probeCtx, permAccountRead, auth.ResourceFor(permAccountRead)) {
				own = m.ownRunsAsker(r.Context(), mc)
			}
			w = moneylessWriter{ResponseWriter: w, own: own}
		}
		next(w, r, mc)
	}
}

// moneylessWriter marks a response whose JSON carries no cost field but about the
// caller's own sessions (own); with own nil, none at all. It passes flushing and hijacking through, so a stream or
// an upgraded connection works as before.
type moneylessWriter struct {
	http.ResponseWriter
	own *ownRunSet
}

func (w moneylessWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w moneylessWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w moneylessWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// ownMoneyWriter marks a response that is about the caller's own sessions only (one run
// they started, or a usage total of their own runs): it carries its cost for a caller who
// reads what their own sessions cost, and none for one who does not (moneyFilterOf).
type ownMoneyWriter struct {
	http.ResponseWriter
}

func (w ownMoneyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w ownMoneyWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w ownMoneyWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// moneyFilterOf returns the cost filter of w: nil when its answer keeps its cost (the
// caller holds the money permission, or the answer is about their own sessions only and
// they read what their own sessions cost). A caller who reads no cost at all gets the
// filter that keeps none, whatever an ownMoneyWriter above says.
func moneyFilterOf(w http.ResponseWriter) *ownRunSet {
	ownOnly := false
	for {
		switch t := w.(type) {
		case ownMoneyWriter:
			ownOnly = true
		case moneylessWriter:
			if t.own == nil {
				return &ownRunSet{}
			}
			if ownOnly {
				return nil
			}
			return t.own
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		w = u.Unwrap()
	}
}

// ownRunSet answers, for one request, which runs the caller started (ownRunsOf: the runs
// their account is recorded as the launcher of, or a token's own runs). It asks the store
// once per run reference and remembers the answer, so a stream asks once per session.
type ownRunSet struct {
	ctx    context.Context
	data   api.ModuleData
	tenant model.TenantID
	caller auth.Principal

	mu    sync.Mutex
	known map[string]bool
}

func (m *Module) ownRunsAsker(ctx context.Context, mc api.ModuleContext) *ownRunSet {
	return &ownRunSet{ctx: ctx, data: m.runtimeData(ctx), tenant: mc.Tenant, caller: mc.Principal, known: map[string]bool{}}
}

// ownRunLookupChunk bounds the references one store read asks about.
const ownRunLookupChunk = 200

// of reports which of refs name a run the caller started. A caller with no account and no
// token of its own starts no run; a store that cannot answer leaves every run unowned, so
// its cost stays withheld.
func (o *ownRunSet) of(refs []string) map[string]bool {
	if o == nil || o.data == nil || (o.caller.UserID.IsZero() && (o.caller.Kind != auth.KindToken || o.caller.CredID.IsZero())) {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	var ask []string
	for _, ref := range refs {
		if _, seen := o.known[ref]; !seen && ref != "" {
			o.known[ref] = false
			ask = append(ask, ref)
		}
	}
	for start := 0; start < len(ask); start += ownRunLookupChunk {
		chunk := ask[start:min(start+ownRunLookupChunk, len(ask))]
		_ = o.data.View(o.ctx, o.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			recs, _, err := repo.List(o.ctx, model.Query{Limit: len(chunk), Filters: []model.Filter{
				ownRunsOf(o.caller), {Column: colRunRef, Op: model.OpIn, Value: chunk},
			}})
			for _, rec := range recs {
				o.known[rec.String(colRunRef)] = true
			}
			return err
		})
	}
	out := make(map[string]bool, len(refs))
	for _, ref := range refs {
		out[ref] = o.known[ref]
	}
	return out
}

// writeJSON is api.WriteJSON, without the cost fields for a moneyless response.
func writeJSON(w http.ResponseWriter, status int, v any, mediaType ...string) {
	if own := moneyFilterOf(w); v != nil && own != nil {
		b, err := json.Marshal(v)
		if err == nil {
			b, err = withoutMoneyJSON(b, own)
		}
		if err != nil {
			// A value that cannot be filtered is answered as an internal error, never
			// with its cost.
			api.LogRequestFailed(api.RequestContext(w), err)
			api.WriteJSON(w, http.StatusInternalServerError, errorBody("internal error"))
			return
		}
		v = json.RawMessage(b)
	}
	api.WriteJSON(w, status, v, mediaType...)
}

// answerMoneyKeys are the cost fields of the session answers (runDTO, liveDTO and the
// usage row): the run's cost fact and its figures.
var answerMoneyKeys = []string{"cost", "cost_micro_usd", "cost_cap_micro_usd"}

// withoutMoneyJSON removes the cost fields from one session answer: the object itself,
// each object of its "items" page, and the tool output line a "line" field carries
// (attach replay, live and delta frames). An object about a run the caller started (its
// "run_ref" names one, own) keeps them. Nothing deeper is touched, so content a person
// or a tool wrote keeps every field it has.
func withoutMoneyJSON(b []byte, own *ownRunSet) ([]byte, error) {
	if !bytes.Contains(b, []byte("cost")) { // every key it drops spells it
		return b, nil
	}
	v, err := decodeJSONNumbers(b)
	if err != nil {
		return nil, err
	}
	answer, ok := v.(map[string]any)
	if !ok {
		return b, nil
	}
	objects := []map[string]any{answer}
	if items, ok := answer["items"].([]any); ok {
		for _, item := range items {
			if obj, ok := item.(map[string]any); ok {
				objects = append(objects, obj)
			}
		}
	}
	var refs []string
	for _, obj := range objects {
		if ref, _ := obj["run_ref"].(string); ref != "" {
			refs = append(refs, ref)
		}
	}
	started := own.of(refs)
	for _, obj := range objects {
		if ref, _ := obj["run_ref"].(string); ref == "" || !started[ref] {
			dropKeys(obj, answerMoneyKeys...)
		}
	}
	if line, ok := answer["line"].(string); ok {
		if ref, _ := answer["run_ref"].(string); ref == "" || !started[ref] {
			answer["line"] = lineWithoutMoney(line)
		}
	}
	return encodeJSONVerbatim(answer)
}

func dropKeys(obj map[string]any, keys ...string) {
	for _, k := range keys {
		delete(obj, k)
	}
}

func decodeJSONNumbers(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

// encodeJSONVerbatim is json.Marshal without HTML escaping, as the stream encodes.
func encodeJSONVerbatim(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// lineWithoutMoney is one tool output line without the cost the tool reported, where the
// tool writes it as metadata rather than content: the line's own total_cost_usd, costUSD
// and cost_usd (a Claude Code result, a transcript entry), the costUSD / cost_usd of a
// result's usage and of each modelUsage entry (resultFrameUsage), and the cost of an ACP
// usage_update (acpUsageUpdate). Every other field is kept as the tool wrote it: a tool
// call's input and a message's content are the person's.
func lineWithoutMoney(line string) string {
	if !strings.HasPrefix(strings.TrimSpace(line), "{") || !strings.Contains(strings.ToLower(line), "cost") {
		return line
	}
	v, err := decodeJSONNumbers([]byte(line))
	frame, ok := v.(map[string]any)
	if err != nil || !ok {
		return line
	}
	usageCost := []string{"costUSD", "cost_usd"}
	dropKeys(frame, "total_cost_usd", "costUSD", "cost_usd")
	if frame["type"] == "result" {
		if usage, ok := frame["usage"].(map[string]any); ok {
			dropKeys(usage, usageCost...)
		}
		if models, ok := frame["modelUsage"].(map[string]any); ok {
			for _, entry := range models {
				if usage, ok := entry.(map[string]any); ok {
					dropKeys(usage, usageCost...)
				}
			}
		}
	}
	if frame["method"] == "session/update" {
		params, _ := frame["params"].(map[string]any)
		if update, _ := params["update"].(map[string]any); update != nil && update["sessionUpdate"] == "usage_update" {
			dropKeys(update, "cost")
		}
	}
	b, err := encodeJSONVerbatim(frame)
	if err != nil {
		return line
	}
	return string(b)
}
