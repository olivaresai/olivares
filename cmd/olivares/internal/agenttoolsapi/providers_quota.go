// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Quota pace classifications comparing window utilization against elapsed window fraction.
const (
	PaceUnder   = "under_pace"
	PaceOnTrack = "on_track"
	PaceAhead   = "ahead_of_pace"
	PaceAtLimit = "at_limit"
	PaceUnknown = "unknown"
)

// Structured quota telemetry availability states (U7 / G6).
const (
	QuotaStatusReported   = "reported"
	QuotaStatusUnreported = "unreported"
	QuotaStatusUnknown    = "unknown"
)

const maxQuotaTelemetryEntries = 1024

// QuotaWindowReport describes one quota window with its reset timestamp and burn-rate pace.
type QuotaWindowReport struct {
	Window         string     `json:"window"`
	Label          string     `json:"label"`
	Percent        float64    `json:"percent"`
	ResetsAt       *time.Time `json:"resets_at,omitempty"`
	Pace           string     `json:"pace"`
	ElapsedPercent float64    `json:"elapsed_percent,omitempty"`
	BurnRate       float64    `json:"burn_rate,omitempty"`
}

// AccountQuotaStatus is the structured U7 quota report for a provider account.
// When a signed-in vendor account has not emitted window telemetry yet, Status is
// "unreported" (never a fabricated 0% and never an error).
type AccountQuotaStatus struct {
	Driver     string                  `json:"driver"`
	AccountRef string                  `json:"account_ref,omitempty"`
	Status     string                  `json:"status"`
	Plan       string                  `json:"plan,omitempty"`
	Windows    []QuotaWindowReport     `json:"windows"`
	Credits    *sessions.AccountCredit `json:"credits,omitempty"`
	ObservedAt time.Time               `json:"observed_at,omitempty"`
}

// QuotaTelemetry carries parsed 5-hour / weekly quota windows from proxy headers or driver metadata.
type QuotaTelemetry struct {
	Plan       string
	Limits     []ProviderLimit
	Credits    *sessions.AccountCredit
	ObservedAt time.Time
}

type cachedQuotaTelemetry struct {
	telemetry QuotaTelemetry
}

// windowDuration returns the canonical duration for 5-hour and weekly quota windows.
func windowDuration(window, label string) (time.Duration, bool) {
	switch {
	case window == windowFiveHour || label == "5-hour":
		return 5 * time.Hour, true
	case window == windowSevenDay || strings.HasPrefix(window, windowSevenDay+":") || label == "Weekly" || strings.HasPrefix(label, "Weekly ("):
		return 7 * 24 * time.Hour, true
	default:
		return 0, false
	}
}

// ComputeWindowPace compares a quota window's utilization (0..100+) against the elapsed
// fraction of its reset window. When resetsAt is absent, expired, or farther ahead than
// the window duration, pace is "at_limit" at >=100% and "unknown" below 100%.
func ComputeWindowPace(window, label string, percent float64, resetsAt *time.Time, now time.Time) (pace string, elapsedPct float64, burnRate float64) {
	dur, hasDur := windowDuration(window, label)
	if hasDur && resetsAt != nil && !now.IsZero() {
		remaining := resetsAt.Sub(now)
		if remaining > 0 && remaining <= dur {
			elapsed := dur - remaining
			elapsedPct = (float64(elapsed) / float64(dur)) * 100
			denom := math.Max(elapsedPct, 1.0)
			burnRate = math.Round((percent/denom)*100) / 100
			elapsedPct = math.Round(elapsedPct*10) / 10
		}
	}
	if percent >= 100 {
		return PaceAtLimit, elapsedPct, burnRate
	}
	if !hasDur || resetsAt == nil || now.IsZero() {
		return PaceUnknown, 0, 0
	}
	remaining := resetsAt.Sub(now)
	if remaining <= 0 || remaining > dur {
		return PaceUnknown, 0, 0
	}
	delta := percent - elapsedPct
	switch {
	case delta >= 10:
		return PaceAhead, elapsedPct, burnRate
	case delta <= -10:
		return PaceUnder, elapsedPct, burnRate
	default:
		return PaceOnTrack, elapsedPct, burnRate
	}
}

func (p *prober) annotateLimitPace() {
	if p == nil || p.snap == nil {
		return
	}
	now := p.snap.CheckedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for i := range p.snap.Limits {
		lim := &p.snap.Limits[i]
		lim.Pace, lim.ElapsedPercent, _ = ComputeWindowPace(lim.Window, lim.Label, lim.Percent, lim.ResetsAt, now)
	}
}

// RecordQuotaTelemetry caches rate-limit / quota window telemetry emitted by proxy or driver responses
// for (driver, configDir) and marks any cached provider snapshot ready to re-read.
func (m *Module) RecordQuotaTelemetry(driver, configDir string, tel QuotaTelemetry) {
	if m == nil || strings.TrimSpace(driver) == "" || strings.TrimSpace(configDir) == "" {
		return
	}
	if tel.ObservedAt.IsZero() {
		tel.ObservedAt = time.Now().UTC()
	}
	cloned := QuotaTelemetry{
		Plan:       strings.TrimSpace(tel.Plan),
		ObservedAt: tel.ObservedAt.UTC(),
	}
	for _, l := range tel.Limits {
		if math.IsNaN(l.Percent) || math.IsInf(l.Percent, 0) || l.Percent < 0 {
			continue
		}
		lim := l
		if lim.ResetsAt != nil {
			t := lim.ResetsAt.UTC()
			lim.ResetsAt = &t
		}
		lim.Pace, lim.ElapsedPercent, _ = ComputeWindowPace(lim.Window, lim.Label, lim.Percent, lim.ResetsAt, cloned.ObservedAt)
		cloned.Limits = append(cloned.Limits, lim)
	}
	if tel.Credits != nil {
		cred := *tel.Credits
		cloned.Credits = &cred
	}
	if cloned.Plan == "" && len(cloned.Limits) == 0 && cloned.Credits == nil {
		return
	}
	key := providerKey(driver, configDir)
	m.mu.Lock()
	if m.quotaTelemetry == nil {
		m.quotaTelemetry = map[string]cachedQuotaTelemetry{}
	}
	if len(m.quotaTelemetry) >= maxQuotaTelemetryEntries {
		clear(m.quotaTelemetry)
	}
	m.quotaTelemetry[key] = cachedQuotaTelemetry{telemetry: cloned}
	if entry := m.providerEntries[key]; entry != nil && entry.done == nil {
		entry.attempted = time.Time{}
	}
	m.mu.Unlock()
}

// RecordQuotaHeaders parses vendor 5-hour / weekly rate-limit headers and optional JSON telemetry
// from a proxy or driver response and caches them for (driver, configDir).
func (m *Module) RecordQuotaHeaders(driver, configDir string, headers http.Header, body []byte, now time.Time) bool {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tel, ok := ParseQuotaResponse(headers, body, now)
	if !ok {
		return false
	}
	m.RecordQuotaTelemetry(driver, configDir, tel)
	return true
}

func (m *Module) cachedQuota(driver, configDir string) (QuotaTelemetry, bool) {
	if m == nil {
		return QuotaTelemetry{}, false
	}
	key := providerKey(driver, configDir)
	m.mu.Lock()
	entry, ok := m.quotaTelemetry[key]
	m.mu.Unlock()
	if !ok {
		return QuotaTelemetry{}, false
	}
	return entry.telemetry, true
}

// ParseQuotaResponse extracts 5-hour / weekly quota windows, reset timestamps, plan, and credits
// from HTTP rate-limit headers and/or a structured JSON quota object.
func ParseQuotaResponse(headers http.Header, body []byte, now time.Time) (QuotaTelemetry, bool) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var out QuotaTelemetry
	out.ObservedAt = now.UTC()

	if len(headers) > 0 {
		if plan := firstHeader(headers,
			"x-antigravity-plan", "x-goog-quota-plan",
			"x-grok-plan", "x-xai-plan",
			"x-cursor-plan", "x-ratelimit-plan",
		); plan != "" {
			out.Plan = plan
		}
		if lim, ok := parseHeaderWindow(headers, windowFiveHour, "5-hour",
			[]string{
				"x-antigravity-ratelimit-5h-percent", "x-goog-quota-5h-percent",
				"x-grok-ratelimit-5h-percent", "x-cursor-quota-5h-percent",
				"x-ratelimit-5h-percent",
			},
			[]string{
				"anthropic-ratelimit-unified-5h-utilization",
				"x-antigravity-ratelimit-5h-utilization", "x-goog-quota-5h-utilization",
				"x-grok-ratelimit-5h-utilization", "x-cursor-quota-5h-utilization",
				"x-ratelimit-5h-utilization",
			},
			[]string{"x-ratelimit-limit-5h", "x-goog-quota-5h-limit", "x-grok-ratelimit-5h-limit", "x-cursor-quota-5h-limit"},
			[]string{"x-ratelimit-remaining-5h", "x-goog-quota-5h-remaining", "x-grok-ratelimit-5h-remaining", "x-cursor-quota-5h-remaining"},
			[]string{
				"anthropic-ratelimit-unified-5h-reset",
				"x-antigravity-ratelimit-5h-reset", "x-goog-quota-5h-reset",
				"x-grok-ratelimit-5h-reset", "x-cursor-quota-5h-reset",
				"x-ratelimit-5h-reset", "x-ratelimit-reset-5h",
			},
			now,
		); ok {
			out.Limits = append(out.Limits, lim)
		}
		if lim, ok := parseHeaderWindow(headers, windowSevenDay, "Weekly",
			[]string{
				"x-antigravity-ratelimit-7d-percent", "x-goog-quota-7d-percent", "x-goog-quota-weekly-percent",
				"x-grok-ratelimit-7d-percent", "x-grok-ratelimit-weekly-percent",
				"x-cursor-quota-7d-percent", "x-cursor-quota-weekly-percent",
				"x-ratelimit-7d-percent", "x-ratelimit-weekly-percent",
			},
			[]string{
				"anthropic-ratelimit-unified-7d-utilization",
				"x-antigravity-ratelimit-7d-utilization", "x-goog-quota-7d-utilization", "x-goog-quota-weekly-utilization",
				"x-grok-ratelimit-7d-utilization", "x-grok-ratelimit-weekly-utilization",
				"x-cursor-quota-7d-utilization", "x-cursor-quota-weekly-utilization",
				"x-ratelimit-7d-utilization", "x-ratelimit-weekly-utilization",
			},
			[]string{"x-ratelimit-limit-7d", "x-ratelimit-limit-weekly", "x-goog-quota-7d-limit", "x-grok-ratelimit-7d-limit", "x-cursor-quota-7d-limit"},
			[]string{"x-ratelimit-remaining-7d", "x-ratelimit-remaining-weekly", "x-goog-quota-7d-remaining", "x-grok-ratelimit-7d-remaining", "x-cursor-quota-7d-remaining"},
			[]string{
				"anthropic-ratelimit-unified-7d-reset",
				"x-antigravity-ratelimit-7d-reset", "x-goog-quota-7d-reset", "x-goog-quota-weekly-reset",
				"x-grok-ratelimit-7d-reset", "x-grok-ratelimit-weekly-reset",
				"x-cursor-quota-7d-reset", "x-cursor-quota-weekly-reset",
				"x-ratelimit-7d-reset", "x-ratelimit-weekly-reset", "x-ratelimit-reset-7d",
			},
			now,
		); ok {
			out.Limits = append(out.Limits, lim)
		}
	}

	if len(body) > 0 {
		if docTel, ok := ParseQuotaDocument(body, now); ok {
			out = mergeQuotaTelemetry(out, docTel)
		}
	}

	hasData := out.Plan != "" || len(out.Limits) > 0 || out.Credits != nil
	return out, hasData
}

func firstHeader(h http.Header, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(h.Get(k)); v != "" {
			return v
		}
	}
	return ""
}

func parseHeaderWindow(h http.Header, window, label string, pctKeys, utilKeys, limitKeys, remKeys, resetKeys []string, now time.Time) (ProviderLimit, bool) {
	var pct float64
	havePct := false
	if raw := firstHeader(h, pctKeys...); raw != "" {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64); err == nil && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			pct, havePct = v, true
		}
	}
	if !havePct {
		if raw := firstHeader(h, utilKeys...); raw != "" {
			if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
				// Unified utilization headers use 0.0..1.0 fractions unless already > 1.0.
				if v <= 1.0 && strings.Contains(raw, ".") {
					pct = v * 100
				} else if v == 0 || v == 1 {
					// Check if value came from a 0..1 fraction header (e.g. "1" with unified header).
					pct = v * 100
				} else {
					pct = v
				}
				havePct = true
			}
		}
	}
	if !havePct {
		limRaw := firstHeader(h, limitKeys...)
		remRaw := firstHeader(h, remKeys...)
		if limRaw != "" && remRaw != "" {
			limVal, err1 := strconv.ParseFloat(limRaw, 64)
			remVal, err2 := strconv.ParseFloat(remRaw, 64)
			if err1 == nil && err2 == nil && limVal > 0 && remVal >= 0 {
				used := math.Max(0, limVal-remVal)
				pct = (used / limVal) * 100
				havePct = true
			}
		}
	}
	if !havePct {
		return ProviderLimit{}, false
	}
	resets := parseTimestampValue(firstHeader(h, resetKeys...), now)
	pace, elapsed, _ := ComputeWindowPace(window, label, pct, resets, now)
	return ProviderLimit{
		Window:         window,
		Label:          label,
		Percent:        math.Round(pct*10) / 10,
		ResetsAt:       resets,
		Pace:           pace,
		ElapsedPercent: elapsed,
	}, true
}

func parseTimestampValue(raw string, now time.Time) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		u := t.UTC()
		return &u
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		u := t.UTC()
		return &u
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		// Distinguish epoch milliseconds vs epoch seconds vs relative duration seconds.
		switch {
		case n > 1_000_000_000_000:
			u := time.UnixMilli(n).UTC()
			return &u
		case n >= 1_600_000_000:
			u := time.Unix(n, 0).UTC()
			return &u
		default:
			u := now.UTC().Add(time.Duration(n) * time.Second)
			return &u
		}
	}
	return nil
}

type jsonQuotaWindow struct {
	Window       string   `json:"window"`
	Kind         string   `json:"kind"`
	Label        string   `json:"label"`
	Percent      *float64 `json:"percent"`
	UsedPercent  *float64 `json:"used_percent"`
	UsedPctCamel *float64 `json:"usedPercent"`
	Utilization  *float64 `json:"utilization"`
	Used         *float64 `json:"used"`
	Limit        *float64 `json:"limit"`
	ResetsAt     any      `json:"resets_at"`
	ResetsCamel  any      `json:"resetsAt"`
	Severity     string   `json:"severity"`
}

const maxQuotaDocumentDepth = 8

// ParseQuotaDocument parses structured quota / rate-limit JSON emitted by Antigravity,
// Grok, or Cursor local state files or status responses without reading credential fields.
func ParseQuotaDocument(raw []byte, now time.Time) (QuotaTelemetry, bool) {
	return parseQuotaDocumentDepth(raw, now, 0)
}

func parseQuotaDocumentDepth(raw []byte, now time.Time, depth int) (QuotaTelemetry, bool) {
	if depth >= maxQuotaDocumentDepth {
		return QuotaTelemetry{}, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var root struct {
		Plan             string            `json:"plan"`
		PlanType         string            `json:"plan_type"`
		SubscriptionType string            `json:"subscription_type"`
		MembershipType   string            `json:"membershipType"`
		ObservedAt       string            `json:"observed_at"`
		FiveHour         *jsonQuotaWindow  `json:"five_hour"`
		FiveHourCamel    *jsonQuotaWindow  `json:"fiveHour"`
		Session          *jsonQuotaWindow  `json:"session"`
		SevenDay         *jsonQuotaWindow  `json:"seven_day"`
		SevenDayCamel    *jsonQuotaWindow  `json:"sevenDay"`
		Weekly           *jsonQuotaWindow  `json:"weekly"`
		Limits           []jsonQuotaWindow `json:"limits"`
		Windows          []jsonQuotaWindow `json:"windows"`
		Quota            json.RawMessage   `json:"quota"`
		Usage            json.RawMessage   `json:"usage"`
		RateLimits       json.RawMessage   `json:"rate_limits"`
		RateLimitsCamel  json.RawMessage   `json:"rateLimits"`
		Credits          *struct {
			Balance   string `json:"balance"`
			Unlimited bool   `json:"unlimited"`
		} `json:"credits"`
	}
	if json.Unmarshal(raw, &root) != nil {
		return QuotaTelemetry{}, false
	}

	var out QuotaTelemetry
	out.ObservedAt = now.UTC()
	if ts := parseTimestampValue(root.ObservedAt, now); ts != nil {
		out.ObservedAt = *ts
	}
	for _, p := range []string{root.Plan, root.PlanType, root.SubscriptionType, root.MembershipType} {
		if strings.TrimSpace(p) != "" {
			out.Plan = strings.TrimSpace(p)
			break
		}
	}
	if root.Credits != nil && (root.Credits.Unlimited || strings.TrimSpace(root.Credits.Balance) != "") {
		var balPtr *string
		if b := strings.TrimSpace(root.Credits.Balance); b != "" {
			balPtr = &b
		}
		out.Credits = &sessions.AccountCredit{
			Unlimited: root.Credits.Unlimited,
			Balance:   balPtr,
		}
	}

	addWin := func(defaultWin, defaultLabel string, w *jsonQuotaWindow) {
		if w == nil {
			return
		}
		if lim, ok := convertJSONQuotaWindow(defaultWin, defaultLabel, *w, out.ObservedAt); ok {
			out.Limits = upsertLimitByWindow(out.Limits, lim)
		}
	}
	addWin(windowFiveHour, "5-hour", root.FiveHour)
	addWin(windowFiveHour, "5-hour", root.FiveHourCamel)
	addWin(windowFiveHour, "5-hour", root.Session)
	addWin(windowSevenDay, "Weekly", root.SevenDay)
	addWin(windowSevenDay, "Weekly", root.SevenDayCamel)
	addWin(windowSevenDay, "Weekly", root.Weekly)
	for _, w := range append(slices.Clone(root.Limits), root.Windows...) {
		wc := w
		addWin("", "", &wc)
	}

	for _, nested := range []json.RawMessage{root.Quota, root.Usage, root.RateLimits, root.RateLimitsCamel} {
		trimmed := strings.TrimSpace(string(nested))
		if len(trimmed) > 0 && trimmed[0] == '{' {
			if sub, ok := parseQuotaDocumentDepth([]byte(trimmed), out.ObservedAt, depth+1); ok {
				out = mergeQuotaTelemetry(out, sub)
			}
		}
	}

	return out, out.Plan != "" || len(out.Limits) > 0 || out.Credits != nil
}

func convertJSONQuotaWindow(defaultWin, defaultLabel string, w jsonQuotaWindow, now time.Time) (ProviderLimit, bool) {
	var pct float64
	havePct := false
	for _, candidate := range []*float64{w.Percent, w.UsedPercent, w.UsedPctCamel} {
		if candidate != nil && !math.IsNaN(*candidate) && !math.IsInf(*candidate, 0) && *candidate >= 0 {
			pct, havePct = *candidate, true
			break
		}
	}
	if !havePct && w.Utilization != nil && !math.IsNaN(*w.Utilization) && !math.IsInf(*w.Utilization, 0) && *w.Utilization >= 0 {
		u := *w.Utilization
		// Structured JSON utilization fields often report 0..1 fractions (e.g. 0.7 for 70%).
		if u > 0 && u <= 1.0 {
			u *= 100
		}
		pct, havePct = u, true
	}
	if !havePct && w.Used != nil && w.Limit != nil && *w.Limit > 0 && *w.Used >= 0 {
		pct = (*w.Used / *w.Limit) * 100
		havePct = true
	}
	if !havePct {
		return ProviderLimit{}, false
	}

	win := strings.TrimSpace(w.Window)
	if win == "" {
		win = strings.TrimSpace(w.Kind)
	}
	if win == "" {
		win = defaultWin
	}
	label := strings.TrimSpace(w.Label)
	switch strings.ToLower(win) {
	case "five_hour", "fivehour", "5h", "5-hour", "session":
		win, label = windowFiveHour, "5-hour"
	case "seven_day", "sevenday", "7d", "weekly", "week", "weekly_all":
		win, label = windowSevenDay, "Weekly"
	default:
		if label == "" {
			label = defaultLabel
		}
		if label == "" {
			label = win
		}
		if win == "" {
			win = label
		}
	}

	resets := parseAnyTimestamp(w.ResetsAt, now)
	if resets == nil {
		resets = parseAnyTimestamp(w.ResetsCamel, now)
	}
	pace, elapsed, _ := ComputeWindowPace(win, label, pct, resets, now)
	return ProviderLimit{
		Window:         win,
		Label:          label,
		Percent:        math.Round(pct*10) / 10,
		ResetsAt:       resets,
		Severity:       strings.TrimSpace(w.Severity),
		Pace:           pace,
		ElapsedPercent: elapsed,
	}, true
}

func parseAnyTimestamp(v any, now time.Time) *time.Time {
	switch val := v.(type) {
	case string:
		return parseTimestampValue(val, now)
	case float64:
		if val > 0 {
			return parseTimestampValue(strconv.FormatInt(int64(val), 10), now)
		}
	}
	return nil
}

func upsertLimitByWindow(limits []ProviderLimit, lim ProviderLimit) []ProviderLimit {
	for i := range limits {
		if limits[i].Window == lim.Window {
			limits[i] = lim
			return limits
		}
	}
	return append(limits, lim)
}

func mergeQuotaTelemetry(base, next QuotaTelemetry) QuotaTelemetry {
	out := base
	if next.Plan != "" {
		out.Plan = next.Plan
	}
	if next.Credits != nil {
		out.Credits = next.Credits
	}
	if next.ObservedAt.After(out.ObservedAt) {
		out.ObservedAt = next.ObservedAt
	}
	for _, lim := range next.Limits {
		out.Limits = upsertLimitByWindow(out.Limits, lim)
	}
	return out
}

// readLocalQuotaDocument inspects non-secret quota telemetry files inside configDir
// via os.OpenRoot (never opening credential files like auth.json or acp_token.json).
func readLocalQuotaDocument(driver, configDir string, now time.Time) (QuotaTelemetry, bool) {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return QuotaTelemetry{}, false
	}
	defer root.Close()

	var candidates []string
	switch driver {
	case "antigravity":
		candidates = []string{
			filepath.Join("antigravity-acp", "quota.json"),
			filepath.Join("antigravity-acp", "usage.json"),
			filepath.Join("antigravity-acp", "settings.json"),
		}
	case "grok":
		// Never open auth.json: Grok session tokens stay untouched on disk.
		candidates = []string{"quota.json", "usage.json", "rate_limits.json"}
	case "cursor":
		candidates = []string{"quota.json", "usage.json"}
	default:
		return QuotaTelemetry{}, false
	}

	var merged QuotaTelemetry
	found := false
	for _, rel := range candidates {
		raw, rerr := readRegularBoundedFile(root, rel, 512<<10)
		if rerr != nil {
			continue
		}
		if tel, ok := ParseQuotaDocument(raw, now); ok {
			merged = mergeQuotaTelemetry(merged, tel)
			found = true
		}
	}
	if driver == "cursor" && filepath.Base(configDir) == ".cursor" {
		if xdgRoot, xerr := os.OpenRoot(filepath.Join(filepath.Dir(configDir), ".config", "cursor")); xerr == nil {
			defer xdgRoot.Close()
			for _, rel := range []string{"quota.json", "usage.json"} {
				if raw, rerr := readRegularBoundedFile(xdgRoot, rel, 512<<10); rerr == nil {
					if tel, ok := ParseQuotaDocument(raw, now); ok {
						merged = mergeQuotaTelemetry(merged, tel)
						found = true
					}
				}
			}
		}
	}
	return merged, found
}

func readRegularBoundedFile(root *os.Root, rel string, maxBytes int64) ([]byte, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fs.ErrInvalid
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, maxBytes+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || int64(len(raw)) > maxBytes {
		return nil, fs.ErrInvalid
	}
	return raw, nil
}

func (p *prober) applyQuotaTelemetry(driver string) bool {
	if p == nil || p.snap == nil {
		return false
	}
	now := p.snap.CheckedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var merged QuotaTelemetry
	found := false
	if local, ok := readLocalQuotaDocument(driver, p.cfgDir, now); ok {
		merged = mergeQuotaTelemetry(merged, local)
		found = true
	}
	if cached, ok := p.m.cachedQuota(driver, p.cfgDir); ok {
		merged = mergeQuotaTelemetry(merged, cached)
		found = true
	}
	if !found {
		return false
	}
	if p.snap.Plan == "" && merged.Plan != "" {
		p.snap.Plan = merged.Plan
	}
	if merged.Credits != nil {
		p.snap.Credits = merged.Credits
	}
	for _, lim := range merged.Limits {
		lim.Pace, lim.ElapsedPercent, _ = ComputeWindowPace(lim.Window, lim.Label, lim.Percent, lim.ResetsAt, now)
		p.snap.Limits = upsertLimitByWindow(p.snap.Limits, lim)
	}
	return len(merged.Limits) > 0 || merged.Credits != nil || merged.Plan != ""
}

func (p *prober) cursor(st SignInStatus) {
	if st.quota != nil {
		if p.snap.Plan == "" && st.quota.Plan != "" {
			p.snap.Plan = st.quota.Plan
		}
		if st.quota.Credits != nil {
			p.snap.Credits = st.quota.Credits
		}
		for _, lim := range st.quota.Limits {
			p.snap.Limits = upsertLimitByWindow(p.snap.Limits, lim)
		}
	}
	p.applyQuotaTelemetry("cursor")
}

// nonSpawningAccountQuotaSnapshot reads Antigravity or Grok quota windows without
// spawning a tool subprocess (preserving Grok's no-subprocess AccountUsage contract
// and Antigravity's no-unpack home inspection).
func (m *Module) nonSpawningAccountQuotaSnapshot(driver, configDir, accountRef string, env []string) (ProviderSnapshot, bool) {
	now := time.Now().UTC()
	snap := ProviderSnapshot{
		Instance:  accountRef,
		Driver:    driver,
		ConfigDir: configDir,
		Limits:    []ProviderLimit{},
		Models:    []ProviderModel{},
		CheckedAt: now,
	}
	switch driver {
	case "antigravity":
		st, err := inspectAntigravityHome(SignInStatus{}, configDir, antigravityNamedHome(driver, accountRef, envValue(env, "HOME")))
		if err != nil || !st.SignedIn {
			return snap, false
		}
		snap.State = stateReady
		snap.AuthMethod = st.Method
	case "grok":
		if _, err := os.Lstat(filepath.Join(configDir, "auth.json")); accountRef != "" && err != nil {
			return snap, false
		}
		snap.State = stateReady
	default:
		return snap, false
	}

	p := &prober{m: m, cfgDir: configDir, snap: &snap}
	hasTelemetry := p.applyQuotaTelemetry(driver)
	p.annotateLimitPace()
	if !hasTelemetry {
		// Unreported: return nil from AccountUsage and "" from AccountPlan without error.
		return ProviderSnapshot{Instance: accountRef, Driver: driver, ConfigDir: configDir, State: QuotaStatusUnreported, CheckedAt: now}, false
	}
	return snap, true
}

// AccountQuotaReport returns structured U7 5-hour / weekly quota window telemetry and
// burn-rate pace for Claude Code, Codex, Antigravity, Grok, and Cursor. When a signed-in
// account has not emitted window telemetry yet, Status is "unreported" without error.
func (m *Module) AccountQuotaReport(ctx context.Context, tenant model.TenantID, driver, accountRef string, wait bool) AccountQuotaStatus {
	report := AccountQuotaStatus{
		Driver:     driver,
		AccountRef: accountRef,
		Status:     QuotaStatusUnknown,
		Windows:    []QuotaWindowReport{},
	}
	switch driver {
	case "claude", "codex", "antigravity", "grok", "cursor":
	default:
		return report
	}
	env, configDir, err := m.toolEnv(ctx, tenant, driver, accountRef)
	if err != nil {
		return report
	}
	var snap ProviderSnapshot
	switch driver {
	case "antigravity":
		st, serr := inspectAntigravityHome(SignInStatus{}, configDir, antigravityNamedHome(driver, accountRef, envValue(env, "HOME")))
		if serr != nil || !st.SignedIn {
			return report
		}
		s, ok := m.nonSpawningAccountQuotaSnapshot(driver, configDir, accountRef, env)
		if !ok {
			report.Status = QuotaStatusUnreported
			report.ObservedAt = s.CheckedAt
			return report
		}
		snap = s
	case "grok":
		if _, lerr := os.Lstat(filepath.Join(configDir, "auth.json")); accountRef != "" && lerr != nil {
			return report
		}
		s, ok := m.nonSpawningAccountQuotaSnapshot(driver, configDir, accountRef, env)
		if !ok {
			report.Status = QuotaStatusUnreported
			report.ObservedAt = s.CheckedAt
			return report
		}
		snap = s
	default:
		s, _ := m.providerSnapshotRead(ctx, providerInstance{id: accountRef, driver: driver, configDir: configDir, env: env}, !wait)
		if s.Error != "" || (s.State != stateReady && s.State != stateUnknown) {
			return report
		}
		snap = s
	}

	report.Plan = snap.Plan
	report.Credits = snap.Credits
	report.ObservedAt = snap.CheckedAt
	now := snap.CheckedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for _, lim := range snap.Limits {
		pace, elapsed, burn := ComputeWindowPace(lim.Window, lim.Label, lim.Percent, lim.ResetsAt, now)
		report.Windows = append(report.Windows, QuotaWindowReport{
			Window:         lim.Window,
			Label:          lim.Label,
			Percent:        lim.Percent,
			ResetsAt:       lim.ResetsAt,
			Pace:           pace,
			ElapsedPercent: elapsed,
			BurnRate:       burn,
		})
	}
	if len(report.Windows) == 0 && report.Credits == nil {
		report.Status = QuotaStatusUnreported
		return report
	}
	report.Status = QuotaStatusReported
	return report
}
