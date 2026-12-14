// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// tickClock steps the store clock one minute per sealed event, so a seeded
// ledger has a known occurred_at per event (the store stamps it at append).
type tickClock struct{ t time.Time }

func (c *tickClock) Now() model.Timestamp    { return model.NewTimestamp(c.t) }
func (c *tickClock) advance(d time.Duration) { c.t = c.t.Add(d) }

// CUTS A3 (2026-10-02): the filtered audit list runs its filter in SQL through
// store.FilteredWalker instead of decoding every ledger row and matching in Go
// (AU2-05 measured 63.7 ms for a needle filter; the SQL model is 4.5 ms). These
// tests pin that the store filter returns exactly the rows the handler's Go
// rules select.

// auditTestSeed seals n events with deterministic variety: two action families,
// two actors, rotating target kinds, one event whose prefix contains a LIKE
// metacharacter, and timestamps one minute apart. Returns the events in order.
func auditTestSeed(t testing.TB, st store.Store, clk *tickClock, tenant model.TenantID, n int) []model.AuditEvent {
	const multibyteAction = "café.deploy"          // language-data: multibyte audit action prefix input
	const uppercaseAction = "deploy.ÉXÉ.started"   // language-data: Unicode audit case folding input
	const multibyteActor = "user:cérebro"          // language-data: multibyte audit actor input
	const lowercaseAction = "deploy.éxé.completed" // language-data: Unicode audit case folding input
	t.Helper()
	var out []model.AuditEvent
	err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for i := 0; i < n; i++ {
			action := "session.started"
			actor := "user:alice"
			if i%3 == 1 {
				action = "policy.updated"
				actor = "user:bob"
			}
			if i%7 == 6 {
				action = "session_100%.restarted" // the LIKE-metacharacter prefix
			}
			// review: non-ASCII rows — the contract's filters are Go rules, and
			// audit fields are NOT ASCII by construction.
			if i%11 == 10 {
				action = multibyteAction // a multibyte prefix family
			}
			if i%13 == 12 {
				action = uppercaseAction
				actor = multibyteActor
			}
			if i%17 == 16 {
				action = lowercaseAction // the fold target for q
			}
			ev, err := sc.Audit().Append(context.Background(), model.AuditDraft{
				Actor: actor, Action: action,
				TargetKind: model.Kind("core.session"), TargetID: model.ID(fmt.Sprintf("t-%04d", i%5)),
				Meta: map[string]any{"n": i},
			})
			if err != nil {
				return err
			}
			out = append(out, ev)
			clk.advance(time.Minute)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed %d events: %v", n, err)
	}
	return out
}

// auditGoFilter is the reference: the handler's auditFilters.matches() rules
// restated at their plainest. Both sides of the equality are reviewed line by
// line; the golden handler tests (written against the legacy walk) pin the same
// answers end to end.
func auditGoFilter(ev model.AuditEvent, f store.AuditFilter) bool {
	if f.Actor != "" && ev.Actor != f.Actor {
		return false
	}
	if f.ActionPrefix != "" && !strings.HasPrefix(ev.Action, f.ActionPrefix) {
		return false
	}
	if len(f.ActionSuffixes) > 0 {
		matched := false
		for _, suffix := range f.ActionSuffixes {
			matched = matched || strings.HasSuffix(ev.Action, suffix)
		}
		if !matched {
			return false
		}
	}
	for _, excluded := range f.ExcludeActionPrefixes {
		if strings.HasPrefix(ev.Action, excluded) {
			return false
		}
	}
	for _, excluded := range f.ExcludeActionSuffixes {
		if excluded != "" && strings.HasSuffix(ev.Action, excluded) {
			return false
		}
	}
	for _, excluded := range f.ExcludeActions {
		if ev.Action == excluded {
			return false
		}
	}
	if f.TargetKind != "" && string(ev.TargetKind) != f.TargetKind {
		return false
	}
	// The handler renders a zero TargetID as "" (idOrEmpty) — the reference
	// mirrors it exactly, for the exact match and for q.
	targetID := ""
	if !ev.TargetID.IsZero() {
		targetID = ev.TargetID.String()
	}
	if f.TargetID != "" && targetID != f.TargetID {
		return false
	}
	if f.Since != nil || f.Until != nil {
		at := ev.OccurredAt.Time()
		if f.Since != nil && at.Before(*f.Since) {
			return false
		}
		if f.Until != nil && at.After(*f.Until) {
			return false
		}
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		if !strings.Contains(strings.ToLower(ev.Action), q) &&
			!strings.Contains(strings.ToLower(ev.Actor), q) &&
			!strings.Contains(strings.ToLower(string(ev.TargetKind)), q) &&
			!strings.Contains(strings.ToLower(targetID), q) {
			return false
		}
	}
	return true
}

func TestAuditFilteredWalkMatchesTheGoFilter(t *testing.T) {
	clk := &tickClock{t: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Clock: clk}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	auditFilteredEqualitySuite(t, st, clk)
}

// review: the same equality on PostgreSQL 16 — a SQLite-only green hid the instr
// call (no such function on PG) and the ASCII-only lower() fold.
func TestAuditFilteredWalkMatchesTheGoFilterPostgres(t *testing.T) {
	clk := &tickClock{t: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}
	pg := isolatedPG(t)
	st, err := Open(context.Background(), store.Config{
		Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, AdminDSN: pg.Admin, Clock: clk,
	}, nil)
	if err != nil {
		t.Fatalf("open PG store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	auditFilteredEqualitySuite(t, st, clk)
}

func auditFilteredEqualitySuite(t *testing.T, st store.Store, clk *tickClock) {
	const multibytePrefix = "café."         // language-data: multibyte audit action prefix filter
	const uppercaseQuery = "ÉXÉ"            // language-data: Unicode audit case folding filter
	const lowercaseQuery = "éxé"            // language-data: Unicode audit case folding filter
	const multibyteSuffix = "éxé.completed" // language-data: multibyte audit action suffix filter
	t.Helper()
	var tenant model.TenantID
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		if _, e := sys.EnsureSystemTenant(context.Background()); e != nil {
			return e
		}
		org, e := sys.CreateOrg(context.Background(), model.Org{Name: "af", Slug: "af", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	base := clk.t
	auditTestSeed(t, st, clk, tenant, 120)
	// The ledger's refusal records, each beside the records that are not refusals: the
	// native approval policy (<driver>.approval.<d>), the Claude hook (hook.tool.<d>), the
	// MCP gateway (mcp.tool.<d>) and the Codex and Grok hooks (<engine>.hook.<d>), plus
	// actions that only look like one.
	refusals := auditSeedRefusals(t, st, clk, tenant)
	afterSeed := base.Add(120 * time.Minute)

	since := base.Add(50 * time.Minute)
	until := base.Add(100 * time.Minute)
	filters := map[string]store.AuditFilter{
		"actor exact":                {Actor: "user:bob"},
		"action prefix":              {ActionPrefix: "session."},
		"prefix with metacharacters": {ActionPrefix: "session_100%"},
		"prefix never matched":       {ActionPrefix: "nothing."},
		"exclude a family":           {ExcludeActionPrefixes: []string{"policy."}},
		"exclude two":                {ExcludeActionPrefixes: []string{"policy.", "session."}},
		"target kind":                {TargetKind: "core.session"},
		"target id":                  {TargetID: "t-0002"},
		"q lowercase hit":            {Q: "bob"},
		"q uppercase folded":         {Q: "POLICY.UPD"},
		"q target id":                {Q: "t-0003"},
		"q misses everything":        {Q: "zzz-absent"},
		"prefix multibyte":           {ActionPrefix: multibytePrefix},
		"exclude multibyte":          {ExcludeActionPrefixes: []string{multibytePrefix}},
		"q unicode uppercase folds":  {Q: uppercaseQuery},
		"q unicode lowercase":        {Q: lowercaseQuery},
		"suffix":                     {ActionSuffixes: []string{".started"}},
		"suffix multibyte":           {ActionSuffixes: []string{multibyteSuffix}},
		"suffix longer than actions": {ActionSuffixes: []string{strings.Repeat("x", 80) + ".started"}},
		"suffix never matched":       {ActionSuffixes: []string{".nothing.here"}},
		"suffix with metacharacters": {ActionSuffixes: []string{"%.started"}},
		"suffix and since":           {ActionSuffixes: []string{".started"}, Since: &since},
		// The refusal kinds, one by one, then together.
		"refusals approval":        {ActionSuffixes: []string{".approval.deny"}},
		"refusals tool":            {ActionSuffixes: []string{".tool.deny"}},
		"refusals hook":            {ActionSuffixes: []string{".hook.deny"}},
		"refusals every kind":      {ActionSuffixes: blockSuffixes},
		"refusals since the seed":  {ActionSuffixes: blockSuffixes, Since: &afterSeed},
		"refusals with a miss":     {ActionSuffixes: []string{".nothing.here", ".tool.deny"}},
		"refusal suffix repeated":  {ActionSuffixes: []string{".approval.deny", ".approval.deny"}},
		"refusal suffixes overlap": {ActionSuffixes: []string{".deny", ".tool.deny"}},
		"since only":               {Since: &since},
		"until only":               {Until: &until},
		"window":                   {Since: &since, Until: &until},
		"combined":                 {Actor: "user:alice", ActionPrefix: "session.", Q: "session", Since: &since},
		// The exclusions exclude_internal renders: suffixes and exact actions, alone,
		// together, beside a suffix kept, and with characters LIKE would read as wildcards.
		"exclude a suffix":               {ExcludeActionSuffixes: []string{".started"}},
		"exclude suffixes":               {ExcludeActionSuffixes: []string{".started", ".updated"}},
		"exclude a multibyte suffix":     {ExcludeActionSuffixes: []string{multibyteSuffix}},
		"exclude a suffix longer":        {ExcludeActionSuffixes: []string{strings.Repeat("x", 80) + ".started"}},
		"exclude a wildcard-like suffix": {ExcludeActionSuffixes: []string{"%.started", "_.updated"}},
		"exclude an exact action":        {ExcludeActions: []string{"policy.updated"}},
		"exclude an exact prefix only":   {ExcludeActions: []string{"policy."}},
		"exclude suffix and exact":       {ExcludeActionSuffixes: []string{".started"}, ExcludeActions: []string{"policy.updated"}},
		"keep a suffix, exclude another": {ActionSuffixes: blockSuffixes, ExcludeActionSuffixes: []string{".tool.deny"}},
	}
	// Limit is the store's bound: a walk whose callback never stops yields at most Limit
	// rows, oldest-first and newest-first, the first Limit the unbounded walk yields; with
	// Q (filtered in Go) the bound holds the same way.
	for name, f := range map[string]store.AuditFilter{
		"limit, no predicate":     {},
		"limit with an exclusion": {ExcludeActionSuffixes: []string{".started"}},
		"limit with q":            {Q: "session"},
		"limit beyond the rows":   {ActionPrefix: "nothing."},
	} {
		t.Run(name, func(t *testing.T) {
			for _, desc := range []bool{false, true} {
				walk := func(f store.AuditFilter) []int64 {
					var got []int64
					if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
						collect := func(ev model.AuditEvent) error { got = append(got, ev.Seq); return nil }
						if desc {
							head, _, err := sc.Audit().Head(context.Background())
							if err != nil {
								return err
							}
							return sc.Audit().(store.FilteredReverseWalker).WalkFilteredDesc(context.Background(), head.Seq, f, collect)
						}
						return sc.Audit().(store.FilteredWalker).WalkFiltered(context.Background(), 0, f, collect)
					}); err != nil {
						t.Fatal(err)
					}
					return got
				}
				all := walk(f)
				bounded := f
				bounded.Limit = 7
				got := walk(bounded)
				want := all
				if len(want) > 7 {
					want = want[:7]
				}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("desc=%v: walk with Limit 7 = %v, want the first 7 of the unbounded walk %v", desc, got, want)
				}
			}
		})
	}
	for name, f := range filters {
		t.Run(name, func(t *testing.T) {
			// The reference is the legacy read path EXACTLY: Walk the whole ledger
			// (the seeded rows AND any pre-seed row, like the org-creation event)
			// and apply the handler's rules in Go.
			var want []int64
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
					if auditGoFilter(ev, f) {
						want = append(want, ev.Seq)
					}
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			var got []int64
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				fw, ok := sc.Audit().(store.FilteredWalker)
				if !ok {
					t.Fatal("the sqlstore audit log must offer FilteredWalker")
				}
				return fw.WalkFiltered(context.Background(), 0, f, func(ev model.AuditEvent) error {
					got = append(got, ev.Seq)
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("SQL filter = %v, Go filter = %v", got, want)
			}
			// The canonical twin yields the same rows, each with the metadata the
			// unfiltered canonical walk holds for it.
			stored := map[int64]string{}
			var canonical []int64
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				if err := sc.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
					stored[ev.Seq] = meta
					return nil
				}); err != nil {
					return err
				}
				fcw, ok := sc.Audit().(store.FilteredCanonicalWalker)
				if !ok {
					t.Fatal("the sqlstore audit log must offer FilteredCanonicalWalker")
				}
				return fcw.WalkFilteredCanonical(context.Background(), 0, f, func(ev model.AuditEvent, meta string) error {
					canonical = append(canonical, ev.Seq)
					if meta != stored[ev.Seq] {
						t.Errorf("event %d: filtered metadata %q, stored %q", ev.Seq, meta, stored[ev.Seq])
					}
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(canonical) != fmt.Sprint(want) {
				t.Fatalf("canonical SQL filter = %v, Go filter = %v", canonical, want)
			}
			// The same predicates, counted by the store without decoding a row. A
			// substring filter (Q) runs in Go over decoded rows, so a count refuses it.
			var count int64
			var countErr error
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				fc, ok := sc.Audit().(store.FilteredCounter)
				if !ok {
					t.Fatal("the sqlstore audit log must offer FilteredCounter")
				}
				count, countErr = fc.CountFiltered(context.Background(), f)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if f.Q != "" {
				if !errors.Is(countErr, store.ErrAuditFilterUnavailable) {
					t.Fatalf("count with q = %v, want ErrAuditFilterUnavailable", countErr)
				}
				return
			}
			if countErr != nil {
				t.Fatal(countErr)
			}
			if count != int64(len(want)) {
				t.Fatalf("SQL count = %d, Go filter matched %d", count, len(want))
			}
		})
	}
	t.Run("the refusal kinds are counted once each", func(t *testing.T) {
		if got := auditRefusalCount(t, st, tenant, blockSuffixes); got != refusals {
			t.Fatalf("refusals counted = %d, seeded %d", got, refusals)
		}
		if got := auditRefusalCount(t, st, tenant, []string{"tool.deny", ".tool.deny", ".approval.deny", ".hook.deny"}); got != refusals {
			t.Fatalf("overlapping suffixes counted %d, want %d (an event counts once)", got, refusals)
		}
	})
}

// blockSuffixes are the endings of the ledger actions that record a refused tool call.
var blockSuffixes = []string{".approval.deny", ".tool.deny", ".hook.deny"}

// auditSeedRefusals appends the refusal records of every enforcement point, each among
// non-refusals and lookalikes, one minute apart, and returns how many are refusals.
func auditSeedRefusals(t testing.TB, st store.Store, clk *tickClock, tenant model.TenantID) int64 {
	t.Helper()
	records := []struct {
		action  string
		refusal bool
	}{
		{"claude.approval.deny", true}, // native approval policy
		{"codex.approval.deny", true},  // native approval policy, another driver
		{"claude.approval.ask", false}, // held for a person
		{"claude.approval.allow", false},
		{"hook.tool.deny", true}, // the Claude hook
		{"hook.tool.deny", true}, // a second, separate call
		{"hook.tool.allow", false},
		{"hook.tool.denied", false}, // only resembles one
		{"mcp.tool.deny", true},     // the MCP gateway
		{"mcp.tool.allow", false},
		{"codex.hook.deny", true}, // the Codex hook
		{"codex.hook.allow", false},
		{"grok.hook.deny", true}, // the Grok hook
		{"approval.deny", false}, // no driver before the dot: not an approval's record
		{"x.approval.deny.extra", false},
		{"governance.approval.decision", false}, // a person's decision, not a policy block
	}
	var refusals int64
	err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for i, r := range records {
			if _, err := sc.Audit().Append(context.Background(), model.AuditDraft{
				Actor: "session:s-1", Action: r.action,
				TargetKind: model.Kind("core.tool"), TargetID: model.ID(fmt.Sprintf("call-%02d", i)),
			}); err != nil {
				return err
			}
			if r.refusal {
				refusals++
			}
			clk.advance(time.Minute)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed refusals: %v", err)
	}
	return refusals
}

// auditRefusalCount counts a ledger's refusals the way the Overview's blocks figure does, and pins
// the number: one event per recorded refusal, whatever kind recorded it, each counted
// once (an event two suffixes match is still one), and nothing that only looks like one.
func auditRefusalCount(t *testing.T, st store.Store, tenant model.TenantID, suffixes []string) int64 {
	t.Helper()
	var n int64
	if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		fc, ok := sc.Audit().(store.FilteredCounter)
		if !ok {
			t.Fatal("the sqlstore audit log must offer FilteredCounter")
		}
		var err error
		n, err = fc.CountFiltered(context.Background(), store.AuditFilter{ActionSuffixes: suffixes})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// The A3 measurement pair on one tree: the legacy walk+filter (the old handler
// path, unchanged code) against the filtered store walk, same 20k-row ledger,
// needle filter (one match).
func BenchmarkAuditFilteredNeedle(b *testing.B) {
	clk := &tickClock{t: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Clock: clk}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		if _, e := sys.EnsureSystemTenant(context.Background()); e != nil {
			return e
		}
		org, e := sys.CreateOrg(context.Background(), model.Org{Name: "ab", Slug: "ab", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		b.Fatal(err)
	}
	auditTestSeed(b, st, clk, tenant, 20000)
	needle := store.AuditFilter{ActionPrefix: "session_100%"}

	b.Run("legacy walk and filter", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var matched int
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
					if auditGoFilter(ev, needle) {
						matched++
					}
					return nil
				})
			}); err != nil {
				b.Fatal(err)
			}
			if matched == 0 {
				b.Fatal("the needle must match")
			}
		}
	})
	b.Run("filtered store walk", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var matched int
			if err := st.View(context.Background(), tenant, func(sc store.Scope) error {
				return sc.Audit().(store.FilteredWalker).WalkFiltered(context.Background(), 0, needle, func(ev model.AuditEvent) error {
					matched++
					return nil
				})
			}); err != nil {
				b.Fatal(err)
			}
			if matched == 0 {
				b.Fatal("the needle must match")
			}
		}
	})
}
