// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// runtime_usage.go turns what a governed turn COST into two durable facts: the
// counters on the session an operator is looking at, and a row on the tenant's
// spend ledger.
//
// Why it exists: an official CLI's own result frame carries `total_cost_usd` and
// the full token usage. Without this fold neither the session's row nor the FinOps
// spend would show them: cost samples would reach FinOps only from the IN-PROCESS
// inference client, and FinOps could not price the sessions it governs.
//
// ⛔ CUMULATIVE, NOT PER TURN, AND THAT IS READ FROM THE CLI ITSELF, NOT ASSUMED.
// Claude Code 2.1.276 documents the result frame's own fields in its build:
// *"Cumulative like modelUsage: read the latest result rather than summing across
// results; a resumed session starts fresh and a mid-session /clear zeroes it"*,
// naming `total_cost_usd`, `duration_api_ms` and `modelUsage` explicitly. So each
// result frame restates the session's total — and a session that is resumed, or
// cleared, starts its count again. Summing the frames would multiply the bill;
// taking the last one would lose everything a previous incarnation spent.
//
// What this file does instead is a monotone counter with resets: it credits the
// DELTA against what it has already credited for that model in this incarnation,
// and treats a value that went DOWN as a new counting epoch (the reset the CLI
// documents), crediting it whole. The row therefore accumulates across resumes,
// and the ledger receives one row per model per delta — never a row for zero.
//
// ⛔ AND UNKNOWN IS NOT ZERO. A driver that reports no usage leaves the columns
// NULL and the DTO fields ABSENT, so a reader sees "not reported" instead of a
// free turn. That is why the DTO carries pointers: `"cost_micro_usd": 0` would be
// a claim, and this plane does not make it.
//
// ⛔ AND IT IS PER COLUMN, NOT PER FRAME, which is the half that was missing.
// Tokens and money are reported independently: a CLI metering a turn it is not
// pricing sends counters and no `total_cost_usd`. The token columns advance and
// the COST column is left untouched — not advanced by zero, which would make it
// present. So one session record can honestly say "7855 in, 13 out, price not
// reported", and a later frame that does carry a price still records it.

// microUSDPerUSD is the fixed-point scale of every monetary value in this
// product: millionths of a US dollar (sdk/model.CostSample.CostMicroUSD).
const microUSDPerUSD = 1_000_000

// resultUsage is the metering an official CLI reports on its own result frame:
// numbers and a model name, never a prompt, a completion or a tool argument. The
// frame BODY stays undecoded, exactly as streamjson.go promises — a token count
// is not content.
type resultUsage struct {
	// ContextWindows is Claude Code's own effective window per reported model.
	// It is metadata, not cumulative token volume and never contributes to billing.
	ContextWindows map[string]int64
	// Models is the per-model breakdown, keyed by the model reference the provider
	// itself used. It is the authoritative cumulative source when the driver
	// reports it (`modelUsage`).
	Models map[string]modelUsage
	// CostMicroUSD is the frame's own `total_cost_usd`, scaled. It is used when no
	// per-model breakdown is present, so a CLI that reports only the total is still
	// priced.
	CostMicroUSD int64
	// Fallback is the frame's flat `usage` object, used for the same reason.
	Fallback modelUsage
	// Reported is false for a frame that carries no metering at all, which is
	// recorded as UNKNOWN and never as zero.
	Reported bool
	// CostReported is true when the tool stated the cost itself, a zero included
	// (an ACP agent's usage_update on a free model). Only then is a zero recorded,
	// and the tool's figure is never replaced by a list price.
	CostReported bool
	// Provider is who serves the model, as the tool named it ("openai"); "" when
	// it names none. It is what a list price is looked up under.
	Provider string
}

// modelUsage is one model's cumulative usage inside a result frame.
type modelUsage struct {
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	CostMicroUSD        int64
}

// totalInputTokens is the TOTAL input volume the spend ledger wants: uncached
// plus cache-write plus cache-read (sdk/model.CostSample documents that meaning,
// and the cache split is a breakdown OF it rather than an addition to it).
func (u modelUsage) totalInputTokens() int64 {
	return u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens
}

func (u modelUsage) empty() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 &&
		u.CacheCreationTokens == 0 && u.CostMicroUSD == 0
}

// resultFrameUsage decodes the metering of one stream-json `result` line.
//
// It accepts BOTH shapes of every field name the official CLIs use for the same
// number (`inputTokens` beside `input_tokens`), because the two spellings appear
// in the same protocol — the flat `usage` object is snake_case and the per-model
// `modelUsage` entries are camelCase — and a decoder that knew only one would
// silently price a turn at zero.
func resultFrameUsage(line []byte) (resultUsage, bool) {
	var raw struct {
		Type       string               `json:"type"`
		TotalCost  *float64             `json:"total_cost_usd"`
		Usage      *usageJSON           `json:"usage"`
		ModelUsage map[string]usageJSON `json:"modelUsage"`
	}
	if err := json.Unmarshal(line, &raw); err != nil || raw.Type != "result" {
		return resultUsage{}, false
	}
	out := resultUsage{Models: map[string]modelUsage{}}
	if len(raw.ModelUsage) > 0 {
		// A frame that names no model, such as an error result, says nothing about
		// the window, so it must not erase the last report.
		out.ContextWindows = map[string]int64{}
	}
	for name, entry := range raw.ModelUsage {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		var window int64
		if len(raw.ModelUsage) <= 128 && modelRefValue(name) != "" {
			if json.Unmarshal(entry.ContextWindow, &window) != nil || window < 0 {
				window = 0
			}
			// Retain unknown entries too: a known variant cannot erase uncertainty
			// about another variant of the transcript's API model.
			out.ContextWindows[name] = window
		}
		if u := entry.usage(); !u.empty() {
			out.Models[name] = u
			out.Reported = true
		}
	}
	if raw.TotalCost != nil && *raw.TotalCost >= 0 && *raw.TotalCost < float64(math.MaxInt64)/microUSDPerUSD {
		out.CostMicroUSD = int64(math.Round(*raw.TotalCost * microUSDPerUSD))
		out.Reported, out.CostReported = true, true
	}
	if raw.Usage != nil {
		if u := raw.Usage.usage(); !u.empty() {
			out.Fallback = u
			out.Reported = true
		}
	}
	return out, out.Reported
}

// usageJSON is the union of the spellings the official CLIs use for one usage
// object. Every field is a pointer so "absent" and "zero" stay distinguishable at
// the decoding layer, which is the whole difference between unknown and free.
type usageJSON struct {
	// Decode independently: malformed optional window metadata must not discard
	// the usage/cost fields of an otherwise valid result.
	ContextWindow    json.RawMessage `json:"contextWindow"`
	InputTokens      *int64          `json:"input_tokens"`
	InputTokensCamel *int64          `json:"inputTokens"`

	OutputTokens      *int64 `json:"output_tokens"`
	OutputTokensCamel *int64 `json:"outputTokens"`

	CacheRead      *int64 `json:"cache_read_input_tokens"`
	CacheReadCamel *int64 `json:"cacheReadInputTokens"`

	CacheCreation      *int64 `json:"cache_creation_input_tokens"`
	CacheCreationCamel *int64 `json:"cacheCreationInputTokens"`

	CostUSD      *float64 `json:"costUSD"`
	CostUSDSnake *float64 `json:"cost_usd"`
}

func (u usageJSON) usage() modelUsage {
	pick := func(a, b *int64) int64 {
		switch {
		case a != nil && *a > 0:
			return *a
		case b != nil && *b > 0:
			return *b
		default:
			return 0
		}
	}
	out := modelUsage{
		InputTokens:         pick(u.InputTokens, u.InputTokensCamel),
		OutputTokens:        pick(u.OutputTokens, u.OutputTokensCamel),
		CacheReadTokens:     pick(u.CacheRead, u.CacheReadCamel),
		CacheCreationTokens: pick(u.CacheCreation, u.CacheCreationCamel),
	}
	for _, cost := range []*float64{u.CostUSD, u.CostUSDSnake} {
		if cost != nil && *cost > 0 && *cost < float64(math.MaxInt64)/microUSDPerUSD {
			out.CostMicroUSD = int64(math.Round(*cost * microUSDPerUSD))
			break
		}
	}
	return out
}

// usageAccount credits cumulative reports as deltas, per model, for one live
// incarnation of a run. It is the monotone-counter-with-resets rule this file's
// header explains; nothing else in the module needs to know the rule.
type usageAccount struct {
	credited map[string]modelUsage
}

// creditedDelta is one model's newly-credited usage, ready for the ledger.
type creditedDelta struct {
	ModelRef string
	Usage    modelUsage
	// PricedMicroUSD is the list price of a delta its tool reported no money for
	// (priceUnpriced); Usage.CostMicroUSD stays what the tool reported.
	PricedMicroUSD int64
}

// credit folds one result frame into the account and returns the deltas to
// record. The primary model is the one with the largest newly-credited output,
// which is what the session record names.
func (a *usageAccount) credit(r resultUsage) []creditedDelta {
	if a.credited == nil {
		a.credited = map[string]modelUsage{}
	}
	reported := r.perModel()
	if len(reported) == 0 {
		return nil
	}

	names := make([]string, 0, len(reported))
	for name := range reported {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic ledger order for one frame
	out := make([]creditedDelta, 0, len(names))
	for _, name := range names {
		now, before := reported[name], a.credited[name]
		delta := modelUsage{
			InputTokens:         creditDelta(before.InputTokens, now.InputTokens),
			OutputTokens:        creditDelta(before.OutputTokens, now.OutputTokens),
			CacheReadTokens:     creditDelta(before.CacheReadTokens, now.CacheReadTokens),
			CacheCreationTokens: creditDelta(before.CacheCreationTokens, now.CacheCreationTokens),
			CostMicroUSD:        creditDelta(before.CostMicroUSD, now.CostMicroUSD),
		}
		a.credited[name] = now
		if delta.empty() {
			continue
		}
		out = append(out, creditedDelta{ModelRef: name, Usage: delta})
	}
	return out
}

// baseline records r as already credited and credits nothing. It is for a total
// that predates this launch: a resumed Codex thread reports its whole earlier
// total before this launch takes a turn, and the next total is credited as the
// increase over it.
func (a *usageAccount) baseline(r resultUsage) {
	if a.credited == nil {
		a.credited = map[string]modelUsage{}
	}
	for name, u := range r.perModel() {
		// Never lower what was credited: a stale total must not make the next one
		// look like new spending.
		c := a.credited[name]
		a.credited[name] = modelUsage{
			InputTokens:         max(c.InputTokens, u.InputTokens),
			OutputTokens:        max(c.OutputTokens, u.OutputTokens),
			CacheReadTokens:     max(c.CacheReadTokens, u.CacheReadTokens),
			CacheCreationTokens: max(c.CacheCreationTokens, u.CacheCreationTokens),
			CostMicroUSD:        max(c.CostMicroUSD, u.CostMicroUSD),
		}
	}
}

// perModel is the report as cumulative usage per model; nil when it reports none.
func (r resultUsage) perModel() map[string]modelUsage {
	reported := r.Models
	if len(reported) == 0 {
		// A CLI that reports no per-model breakdown still reports a total. It is
		// credited under the empty model key, which the record reads as "the model is
		// not reported" rather than inventing one.
		flat := r.Fallback
		if r.CostMicroUSD > 0 {
			flat.CostMicroUSD = r.CostMicroUSD
		}
		if flat.empty() {
			return nil
		}
		return map[string]modelUsage{"": flat}
	}
	if r.CostMicroUSD > 0 && modelUsageCostTotal(reported) == 0 {
		// The breakdown carried tokens but no money, and the frame carried the money.
		// Attribute it to the model with the most output rather than dropping it: a
		// priced turn with no price on the ledger is the defect this file removes.
		primary := primaryModel(reported)
		entry := reported[primary]
		entry.CostMicroUSD = r.CostMicroUSD
		reported[primary] = entry
	}
	return reported
}

// maxModelRef bounds a model identifier a tool names.
const maxModelRef = 128

// modelRefValue keeps a model name a tool reported only when it is an identifier:
// letters, digits and . _ - : / @ [ ], at most maxModelRef long ("gpt-6.1-sol",
// "claude-opus-5[1m]", "qwen2.5-coder:7b", "openai/gpt-4o"). The name reaches the
// run row, the spend ledger and the operator's terminal, so a child does not get
// to put escapes or prose there.
func modelRefValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxModelRef {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._-:/@[]", r) {
			return ""
		}
	}
	return s
}

// creditDelta is the monotone-with-reset rule for ONE counter: the increase
// since the last report, or the whole value when the counter went backwards
// (the reset a resume or a mid-session clear produces).
func creditDelta(before, now int64) int64 {
	if now <= 0 {
		return 0
	}
	if now < before {
		return now
	}
	return now - before
}

func modelUsageCostTotal(in map[string]modelUsage) int64 {
	var total int64
	for _, u := range in {
		total += u.CostMicroUSD
	}
	return total
}

// primaryModel is the model with the most output tokens, ties broken by name so
// the choice is deterministic.
func primaryModel(in map[string]modelUsage) string {
	best, bestOut := "", int64(-1)
	names := make([]string, 0, len(in))
	for name := range in {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if out := in[name].OutputTokens; out > bestOut {
			best, bestOut = name, out
		}
	}
	return best
}

// recordTurnUsage is the bridge's entry point: it credits the frame, advances the
// run's counters in one row write, and posts the spend-ledger rows.
//
// Unbounded runs keep the best-effort writer below. A capped run requires a
// confirmed counter commit and stops when it cannot obtain one.
//
// It is best-effort on purpose for unbounded runs: a ledger that
// cannot be reached must not kill a running session. A row write this plane can
// SEE fail leaves the account uncredited, so the next cumulative frame re-offers
// the same delta and it is recovered.
//
// ⛔ AND THE LIMIT OF THAT IS WORTH STATING, because the seam it rests on is
// deliberately quiet. mutateRunBest reports no error (it retries a conflict once
// and returns), so this function learns only that its callback RAN — not that the
// UPDATE committed. A conflict that loses twice therefore leaves the run's own
// counters one delta short while the spend row still lands. That direction is
// chosen rather than tolerated: the LEDGER is the billing record and the counters
// on the row are a convenience beside it, so when only one of the two can be
// guaranteed it is the ledger. The alternative — refusing to post a row because a
// convenience field might be stale — is how a real cost comes to exist nowhere,
// which is the defect this file was written for.
func (m *Module) recordTurnUsage(ctx context.Context, lr *liveRun, line []byte, at time.Time) bool {
	r, ok := resultFrameUsage(line)
	if r.ContextWindows != nil {
		m.recordContextWindows(ctx, lr, r.ContextWindows)
	}
	if !ok {
		if lr.costCapMicroUSD > 0 {
			m.stopPipelineRun(lr, "run cost unavailable")
		}
		return false
	}
	return m.creditUsage(ctx, lr, r, at)
}

// Keep the tool's report on the existing run, across stop and reconnect. A result
// that names models without a window replaces an older report with unknown; one
// that names no model leaves it. Nothing is inferred from model families or launch
// settings.
//
// ponytail: best-effort like every mutateRunBest writer. A write that fails keeps the
// previous report until the next result frame, which rewrites the whole map; a
// failure on a session's last result persists. Upgrade trigger: a second consumer
// of the stored report, or mutateRunBest returning its error to all callers.
func (m *Module) recordContextWindows(ctx context.Context, lr *liveRun, windows map[string]int64) {
	// A string-keyed map of integers cannot fail JSON encoding.
	raw, _ := json.Marshal(windows)
	m.mutateRunBest(ctx, lr, func(rec model.Record) { rec[colRunContextWindows] = string(raw) })
}

// recordDriverUsage is a provider driver's entry point (runtime_driver.go,
// OnUsage). A report for a turn this launch took is credited like a result
// frame; any other report is the baseline the next one is measured from.
func (m *Module) recordDriverUsage(ctx context.Context, lr *liveRun, r resultUsage, ownTurn bool, at time.Time) {
	if !ownTurn {
		lr.mu.Lock()
		lr.usage.baseline(r)
		lr.mu.Unlock()
		return
	}
	m.creditUsage(ctx, lr, r, at)
}

// creditUsage credits one cumulative report: the run's counters and the spend
// ledger receive what it adds to the last one credited.
func (m *Module) creditUsage(ctx context.Context, lr *liveRun, r resultUsage, at time.Time) bool {
	lr.mu.Lock()
	deltas := lr.usage.credit(r)
	lr.mu.Unlock()
	if len(deltas) == 0 {
		if r.CostReported && r.CostMicroUSD == 0 {
			err := m.mutateRun(ctx, lr, func(rec model.Record) {
				if rec.IsNull(colRunCostMicroUSD) {
					rec[colRunCostMicroUSD] = int64(0)
				}
				rec[colLastActivityAt] = model.NewTimestamp(at).String()
			})
			if err != nil && lr.costCapMicroUSD > 0 {
				m.stopPipelineRun(lr, "run cost unavailable")
			}
			return err == nil
		}
		lr.mu.Lock()
		unknown := lr.costCapMicroUSD > 0 && lr.costSpent == 0 && !r.CostReported
		lr.mu.Unlock()
		if unknown {
			m.stopPipelineRun(lr, "run cost unavailable")
		}
		return false
	}
	if !r.CostReported {
		m.priceUnpriced(r.Provider, deltas)
	}
	var input, output, cost int64
	unpriced := false
	overflow := false
	primary, primaryOut := "", int64(-1)
	for _, d := range deltas {
		input += d.Usage.totalInputTokens()
		output += d.Usage.OutputTokens
		for _, price := range []int64{d.Usage.CostMicroUSD, d.PricedMicroUSD} {
			if lr.costCapMicroUSD > 0 && price > 0 && cost > math.MaxInt64-price {
				overflow = true
			} else if !overflow {
				cost += price
			}
		}
		if d.Usage.CostMicroUSD == 0 && d.PricedMicroUSD == 0 && (d.Usage.totalInputTokens() > 0 || d.Usage.OutputTokens > 0) {
			unpriced = true
		}
		if d.ModelRef != "" && d.Usage.OutputTokens > primaryOut {
			primary, primaryOut = d.ModelRef, d.Usage.OutputTokens
		}
	}
	lr.mu.Lock()
	capReached := false
	if lr.costCapMicroUSD > 0 {
		lr.costOverflowed = lr.costOverflowed || overflow
		if overflow || cost >= lr.costCapMicroUSD-lr.costSpent {
			capReached = true
			lr.costSpent = lr.costCapMicroUSD
		} else {
			lr.costSpent += cost
		}
	}
	lr.mu.Unlock()
	if capReached {
		defer func() { m.stopPipelineRun(lr, "run cost cap reached") }()
	}
	if !capReached && lr.costCapMicroUSD > 0 && (cost == 0 || unpriced) && !r.CostReported {
		defer func() { m.stopPipelineRun(lr, "run cost unavailable") }()
	}
	if !m.advanceRunUsage(ctx, lr, input, output, cost, r.CostReported, primary, at) {
		if lr.costCapMicroUSD > 0 {
			// The capped process is being stopped. Keep this credit and its spend row:
			// rolling it back would bill buffered duplicate reports again.
			m.postSpendRows(ctx, lr, deltas, r.CostReported, at)
			return false
		}
		lr.mu.Lock()
		// Roll the credit back so the next cumulative frame re-offers it.
		for _, d := range deltas {
			before := lr.usage.credited[d.ModelRef]
			lr.usage.credited[d.ModelRef] = modelUsage{
				InputTokens:         before.InputTokens - d.Usage.InputTokens,
				OutputTokens:        before.OutputTokens - d.Usage.OutputTokens,
				CacheReadTokens:     before.CacheReadTokens - d.Usage.CacheReadTokens,
				CacheCreationTokens: before.CacheCreationTokens - d.Usage.CacheCreationTokens,
				CostMicroUSD:        before.CostMicroUSD - d.Usage.CostMicroUSD,
			}
		}
		lr.mu.Unlock()
		return false
	}
	m.postSpendRows(ctx, lr, deltas, r.CostReported, at)
	return true
}

// inflightUsage is what the turn in progress has used so far, summed from the usage
// Claude Code puts on every assistant message. The result frame at the end of the
// turn restates the whole turn, so this is shown beside the row until then and is
// never credited: the row, the ledger and the cost cap keep reading the result only.
// Claude Code writes one message as several frames (one per content block), all
// naming the message id, so the frames of the message in hand replace each other.
type inflightUsage struct {
	done      map[string]modelUsage // finished messages, per model
	id, model string                // the message in hand
	current   modelUsage
}

// note folds one assistant frame into the sum.
func (f *inflightUsage) note(id, modelRef string, u modelUsage) {
	if id == "" || id != f.id {
		f.finish()
		f.id, f.model = id, modelRef
	}
	f.current = u
}

func (f *inflightUsage) finish() {
	if f.current.empty() {
		return
	}
	if f.done == nil {
		f.done = map[string]modelUsage{}
	}
	d, c := f.done[f.model], f.current
	f.done[f.model] = modelUsage{
		InputTokens: d.InputTokens + c.InputTokens, OutputTokens: d.OutputTokens + c.OutputTokens,
		CacheReadTokens: d.CacheReadTokens + c.CacheReadTokens, CacheCreationTokens: d.CacheCreationTokens + c.CacheCreationTokens,
	}
}

// perModel is the sum so far, per model; it leaves the receiver as it was.
func (f inflightUsage) perModel() map[string]modelUsage {
	f.done = maps.Clone(f.done)
	f.finish()
	return f.done
}

// noteInflightUsage records the usage of one assistant frame of the running turn.
func (lr *liveRun) noteInflightUsage(line []byte) {
	var raw struct {
		Message struct {
			ID    string     `json:"id"`
			Model string     `json:"model"`
			Usage *usageJSON `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &raw) != nil || raw.Message.Usage == nil {
		return
	}
	u := raw.Message.Usage.usage()
	if u.empty() {
		return
	}
	lr.mu.Lock()
	lr.inflight.note(raw.Message.ID, modelRefValue(raw.Message.Model), u)
	lr.mu.Unlock()
}

// endInflightUsage drops the running figure once the turn's result has been credited.
func (lr *liveRun) endInflightUsage() {
	lr.mu.Lock()
	lr.inflight = inflightUsage{}
	lr.mu.Unlock()
}

// addInflightUsage shows the running turn's usage on a read of its session. The cost is
// the list price of those tokens, and only when every model in use has one: a partial
// price would read as the whole.
func (m *Module) addInflightUsage(lr *liveRun, out *runDTO) {
	lr.mu.Lock()
	sum := lr.inflight.perModel()
	lr.mu.Unlock()
	var input, output, cost int64
	priced := m.rt.ListPricer != nil
	for name, u := range sum {
		input += u.totalInputTokens()
		output += u.OutputTokens
		if !priced {
			continue
		}
		c, ok := m.rt.ListPricer(ProviderKindAnthropic, name, TurnTokens{
			UncachedInput: u.InputTokens, CacheRead: u.CacheReadTokens,
			CacheWrite: u.CacheCreationTokens, Output: u.OutputTokens,
		})
		priced = priced && ok && name != ""
		cost += c
	}
	if input == 0 && output == 0 {
		return
	}
	out.InputTokens = addTo(out.InputTokens, input)
	out.OutputTokens = addTo(out.OutputTokens, output)
	if priced {
		out.CostMicroUSD = addTo(out.CostMicroUSD, cost)
	}
}

func addTo(base *int64, n int64) *int64 {
	if base != nil {
		n += *base
	}
	return &n
}

// priceUnpriced prices, at the declared list price, each delta its tool reported
// tokens and no money for, under the provider and model the tool named. A delta
// the tool priced keeps the tool's figure, and one with no list price (no model,
// or a provider and model the table does not carry) stays unknown: never a zero
// that would read as free.
func (m *Module) priceUnpriced(provider string, deltas []creditedDelta) {
	if m.rt.ListPricer == nil {
		return
	}
	for i, d := range deltas {
		if d.Usage.CostMicroUSD > 0 || d.ModelRef == "" {
			continue
		}
		cost, ok := m.rt.ListPricer(provider, d.ModelRef, TurnTokens{
			UncachedInput: d.Usage.InputTokens, CacheRead: d.Usage.CacheReadTokens,
			CacheWrite: d.Usage.CacheCreationTokens, Output: d.Usage.OutputTokens,
		})
		if ok && cost > 0 {
			deltas[i].PricedMicroUSD = cost
		}
	}
}

// advanceRunUsage adds this turn's delta to the run's stored counters. The
// counters are SUMS of credited deltas, so they survive a resume that restarts
// the provider's own cumulative count.
func (m *Module) advanceRunUsage(
	ctx context.Context, lr *liveRun, input, output, cost int64, costReported bool, modelRef string, at time.Time,
) bool {
	written := false
	update := func(rec model.Record) {
		rec[colRunInputTokens] = rec.Int(colRunInputTokens) + input
		rec[colRunOutputTokens] = rec.Int(colRunOutputTokens) + output
		// ⛔ ONLY WHEN MONEY WAS REPORTED. A token delta must not TOUCH this column:
		// writing `0 + 0` turns NULL into a present zero, and a present zero says the
		// turn was free — the claim this file's header says the plane does not make.
		// An official CLI that meters tokens without pricing them is an ordinary
		// shape, not a corner, and it would record `cost_micro_usd = 0`. Adding nothing to an already-present total is a no-op, so the
		// guard costs a priced session nothing.
		// A cost the tool itself reported is written even when it is 0: that is the
		// tool's claim of a free turn, not one this plane makes.
		unknown := false
		if lr.costCapMicroUSD > 0 {
			lr.mu.Lock()
			// Once the sum exceeds the stored integer range, buffered reports
			// cannot make it a known smaller total. Individual ledger rows remain.
			lr.costOverflowed = lr.costOverflowed || (cost > 0 && rec.Int(colRunCostMicroUSD) > math.MaxInt64-cost)
			unknown = lr.costOverflowed
			lr.mu.Unlock()
		}
		if unknown {
			rec[colRunCostMicroUSD] = nil
		} else if cost > 0 || costReported {
			rec[colRunCostMicroUSD] = rec.Int(colRunCostMicroUSD) + cost
		}
		if modelRef != "" {
			rec[colRunUsageModelRef] = modelRef
		}
		if lr.session == nil {
			if raw := lr.encodeCreditedUsage(); raw != "" {
				rec[colRunUsageCredited] = raw
			}
		}
		rec[colLastActivityAt] = model.NewTimestamp(at).String()
		written = true
	}
	if lr.costCapMicroUSD > 0 {
		if err := m.mutateRun(ctx, lr, update); err != nil {
			m.stopPipelineRun(lr, "run cost unavailable")
			return false
		}
	} else {
		m.mutateRunBest(ctx, lr, update)
	}
	return written
}

// postSpendRows hands each credited delta to the tenant's spend ledger through
// the composition-root port. Unwired, it says so ONCE per run rather than per
// frame: a session whose cost reaches no ledger is a real gap, and a line per
// turn would bury it.
func (m *Module) postSpendRows(ctx context.Context, lr *liveRun, deltas []creditedDelta, costReported bool, at time.Time) {
	sink := m.rt.CostSink
	if sink == nil {
		lr.mu.Lock()
		reported := lr.costSinkUnwiredReported
		lr.costSinkUnwiredReported = true
		lr.mu.Unlock()
		if !reported {
			m.warnf("sessions: this session's cost reaches no spend ledger (no cost sink is wired); the session record still carries its own counters",
				"run_ref", lr.runRef)
		}
		return
	}
	workspaceRef := m.workspaceRefForCost(ctx, lr)
	for _, d := range deltas {
		sample := SessionCostSample{
			RunRef:       lr.runRef,
			SessionRef:   lr.claim.SID,
			ModelRef:     d.ModelRef,
			ProviderRef:  lr.providerRefForCost(),
			WorkspaceRef: workspaceRef,
			AgentRef:     lr.agentRef,

			InputTokens:            d.Usage.totalInputTokens(),
			OutputTokens:           d.Usage.OutputTokens,
			CacheReadTokens:        d.Usage.CacheReadTokens,
			CacheCreationTokens:    d.Usage.CacheCreationTokens,
			CostMicroUSD:           d.Usage.CostMicroUSD + d.PricedMicroUSD,
			CostFromProviderClient: d.Usage.CostMicroUSD > 0 || costReported,
			OccurredAt:             at,
		}
		if err := sink.PublishSessionCost(ctx, lr.tenant, sample); err != nil {
			m.warnf("sessions: a governed turn's cost could not be posted to the spend ledger",
				"run_ref", lr.runRef, "err", redactErr(err))
		}
	}
}

// providerRefForCost names WHICH provider was billed, using the driver of the
// profile this run launched under. It is a label for attribution, never a
// credential and never a home path.
func (lr *liveRun) providerRefForCost() string {
	if lr.profile != nil {
		return ledgerProviderRef(lr.profile.Driver)
	}
	return ledgerProviderRef("")
}

// ledgerProviderRef is the provider the spend ledger records a run of driver under, and so
// the one a budget on a provider names. A run with no profile is Claude Code's.
func ledgerProviderRef(driver string) string {
	if driver != "" {
		return driver
	}
	return providerDriverClaude
}

// runUsageModel is the run's model: the one its provider reported using, else the one the
// launch asked for.
func runUsageModel(rec model.Record) string {
	if ref := rec.String(colRunUsageModelRef); ref != "" {
		return ref
	}
	return rec.String(colRunModelRef)
}

// workspaceRefForCost is the billing workspace dimension: the folder the session works in, by
// its operator-facing reference. A session in no registered folder, such as one in a new folder
// of its own, reports the slug of the department it belongs to, so the department's budget
// counts it: the one the membership of the person who started it places them in, or the one a
// work item or an orchestration named. A session of no department reports none rather than
// borrowing one, and somebody whose groups are filed in several departments is placed in none.
func (m *Module) workspaceRefForCost(ctx context.Context, lr *liveRun) string {
	data := m.runtimeData(ctx)
	if lr.workspaceRef != "" || data == nil {
		return lr.workspaceRef
	}
	var department string
	if err := data.View(ctx, lr.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, lr.runRef)
		if err != nil || rec.String(colRunAuthzWorkspaceID) == "" {
			return err
		}
		department, err = departmentRef(ctx, sc, model.ID(rec.String(colRunAuthzWorkspaceID)))
		return err
	}); err != nil {
		m.warnf("sessions: the department of a governed turn's cost could not be read; the spend ledger holds it under none",
			"run_ref", lr.runRef, "err", redactErr(err))
	}
	return department
}

// DepartmentOfSession is the department that the spend of session sid counts for while the
// session works in no registered folder, named as workspaceRefForCost records it. It is read from
// the session's identity, which a launch writes before its budgets are asked and before it has a
// run, and with the engine's authority: the budgets are the organization's. "" is a session of no
// department, and one that has no identity.
func (m *Module) DepartmentOfSession(ctx context.Context, tenant model.TenantID, sid string) (string, error) {
	data := m.runtimeData(ctx)
	if sid == "" || data == nil {
		return "", nil
	}
	ctx = api.DetachRequestContext(ctx)
	var department string
	err := data.View(ctx, tenant, func(sc store.Scope) error {
		identity, err := ReadSessionIdentityInScope(ctx, sc, sid)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		department, err = departmentRef(ctx, sc, identity.WorkspaceID)
		return err
	})
	return department, err
}

// departmentRef is the slug of department id, or "" for none and for the whole organization.
func departmentRef(ctx context.Context, sc store.Scope, id model.ID) (string, error) {
	slug, err := store.WorkspaceSlug(ctx, sc, id)
	if err != nil || slug == model.DefaultWorkspaceSlug {
		return "", err
	}
	return slug, nil
}

// encodeCreditedUsage serializes per-model cumulative baselines credited in this
// run so a resumed Claude Code incarnation after an engine restart does not
// double-credit transcript totals it restates on its next result frame.
func (lr *liveRun) encodeCreditedUsage() string {
	lr.mu.Lock()
	snapshot := maps.Clone(lr.usage.credited)
	lr.mu.Unlock()
	if len(snapshot) == 0 {
		return ""
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeCreditedUsage(rec model.Record) usageAccount {
	if raw := strings.TrimSpace(rec.String(colRunUsageCredited)); raw != "" {
		var m map[string]modelUsage
		if json.Unmarshal([]byte(raw), &m) == nil && len(m) > 0 {
			return usageAccount{credited: m}
		}
	}
	// Legacy row fallback when colRunUsageCredited was not yet populated: pre-upgrade
	// rows stored only input_tokens (uncached + cacheRead + cacheCreation combined),
	// output_tokens, and cost_micro_usd without separate cache columns, so cache tokens
	// of the first post-upgrade frame are not split out of InputTokens in this one-time
	// seed; every subsequent turn writes full per-model breakdowns into usage_credited.
	u := modelUsage{
		InputTokens:  rec.Int(colRunInputTokens),
		OutputTokens: rec.Int(colRunOutputTokens),
		CostMicroUSD: rec.Int(colRunCostMicroUSD),
	}
	if u.empty() {
		return usageAccount{}
	}
	return usageAccount{credited: map[string]modelUsage{rec.String(colRunUsageModelRef): u}}
}

func resumeClaudeUsage(p CreateRunParams, claudeID string, rec model.Record) usageAccount {
	if strings.TrimSpace(claudeID) == "" {
		return usageAccount{}
	}
	if d := launchDriverKey(p); d != "" && d != providerDriverClaude {
		return usageAccount{}
	}
	return decodeCreditedUsage(rec)
}

func priorCreditedTotal(rec model.Record) modelUsage {
	if raw := strings.TrimSpace(rec.String(colRunUsageCredited)); raw != "" {
		var m map[string]modelUsage
		if json.Unmarshal([]byte(raw), &m) == nil && len(m) > 0 {
			var sum modelUsage
			for _, u := range m {
				sum.InputTokens += u.InputTokens
				sum.OutputTokens += u.OutputTokens
				sum.CacheReadTokens += u.CacheReadTokens
				sum.CacheCreationTokens += u.CacheCreationTokens
				sum.CostMicroUSD += u.CostMicroUSD
			}
			return sum
		}
	}
	// Pre-upgrade rows have no usage_credited JSON and hold combined input volume
	// (uncached + cacheRead + cacheCreation) in colRunInputTokens; minModelUsageByTotalInput
	// compares totalInputTokens(), so combined input is matched without double-counting.
	return modelUsage{
		InputTokens:  rec.Int(colRunInputTokens),
		OutputTokens: rec.Int(colRunOutputTokens),
		CostMicroUSD: rec.Int(colRunCostMicroUSD),
	}
}
