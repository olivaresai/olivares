// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The states of an enforcement point.
const (
	// EnforcementOn: the point is mounted on this node and decides.
	EnforcementOn = "on"
	// EnforcementOff: this edition holds the point, and this node does not run it.
	EnforcementOff = "off"
	// EnforcementNotInEdition: the edition this node runs does not hold the point.
	EnforcementNotInEdition = "not_in_edition"
)

// EnforcementPoint is one place this node enforces a decision, as the composition root
// reads it for the security posture.
type EnforcementPoint struct {
	// ID names the point: claude_code_hook, codex_hook, grok_hook, inference_proxy,
	// mcp_gate or a2a_gate.
	ID string
	// State is EnforcementOn, EnforcementOff or EnforcementNotInEdition.
	State string
	// Edition is the edition that holds the point, when the running one does not.
	Edition string
	// BlockActions are the ledger actions the point's refusals write, one record per
	// refusal. With none, the point writes no refusal to the ledger.
	BlockActions []BlockAction
	// CountsRefusals says the point keeps its refusals as a tally per day in the store
	// (store.AuthScope.CountRefusal) instead of a ledger record per refusal: the posture
	// reads its count of the day there. A point with neither has no count.
	CountsRefusals bool
}

// BlockAction is one ledger action a point writes for each refusal, and where its record
// names what was refused.
type BlockAction struct {
	// Action is the literal action prefix of the refusal's record.
	Action string
	// ToolMeta is the meta key that holds the refused tool (the Claude Code hook's
	// «tool»: its target is the tool-use id).
	ToolMeta string
	// ToolInTarget says the record's target id is the refused tool (the MCP gate).
	ToolInTarget bool
}

// SetEnforcementPoints wires the places this node enforces a decision. Unset, the
// posture says it does not know them.
func (s *Server) SetEnforcementPoints(read func() []EnforcementPoint) {
	s.enforcementPoints = read
}

// postureRecentBlocks is how many of the newest blocks the posture lists.
const postureRecentBlocks = 10

type posturePoint struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Edition string `json:"edition,omitempty"`
	// A point carries a count only when measured. A measured zero is still present.
	BlocksToday *int64 `json:"blocks_today,omitempty"`
	// BlocksWithoutOrganization are a tallying point's refusals of today of calls that named
	// no organization; told only to a deployment administrator.
	BlocksWithoutOrganization *int64 `json:"blocks_today_without_organization,omitempty"`
}

type postureBlock struct {
	Point      string `json:"point"`
	Action     string `json:"action"`
	Actor      string `json:"actor"`
	TargetKind string `json:"target_kind"`
	TargetID   string `json:"target_id"`
	// Tool is what was refused, as the record names it; empty when it names none (an
	// evidence claim's target is its operation id).
	Tool       string    `json:"tool"`
	OccurredAt time.Time `json:"occurred_at"`
	Seq        int64     `json:"seq"`
	// toolMeta is the meta key the tool is read from, after the newest are chosen.
	toolMeta string
}

type postureEnforcement struct {
	Points   []posturePoint `json:"points"`
	PointsOn int            `json:"points_on"`
	// BlocksToday sums the counted points; null when the ledger cannot be filtered here.
	BlocksToday *int64 `json:"blocks_today"`
	// BlocksWithoutOrganization sums the tallying points' refusals of today of calls that
	// named no organization; only for a deployment administrator, and not in BlocksToday.
	BlocksWithoutOrganization *int64 `json:"blocks_today_without_organization,omitempty"`
	// UncountedPoints are the points that are on and write no refusal the posture can
	// count: BlocksToday leaves their blocks out. Empty when the total is complete.
	UncountedPoints []string `json:"uncounted_points"`
	// Since is the start of today in UTC, from which the blocks are counted.
	Since time.Time `json:"since"`
	// RecentBlocks are the newest blocks of every counted point, newest first; null when
	// the ledger cannot be filtered here.
	RecentBlocks []postureBlock `json:"recent_blocks"`
}

// readEnforcement reads the enforcement points and their blocks in the caller's ledger
// scope. It only reads: the blocks are the refusals each point already wrote. A ledger
// that cannot be filtered (a confined view) leaves the counts and the list unknown.
func (s *Server) readEnforcement(ctx context.Context, sc store.Scope, tallies refusalTallies) (*postureEnforcement, error) {
	if s.enforcementPoints == nil {
		return nil, nil
	}
	now := s.clock.Now().Time().UTC()
	out := &postureEnforcement{
		Points:          []posturePoint{},
		UncountedPoints: []string{},
		Since:           time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC),
	}
	points := s.enforcementPoints()
	for _, p := range points {
		if p.State == EnforcementOn {
			out.PointsOn++
			if len(p.BlockActions) == 0 && !p.CountsRefusals {
				out.UncountedPoints = append(out.UncountedPoints, p.ID)
			}
		}
		out.Points = append(out.Points, posturePoint{ID: p.ID, State: p.State, Edition: p.Edition})
	}
	forward, okF := sc.Audit().(store.FilteredWalker)
	reverse, okR := sc.Audit().(store.FilteredReverseWalker)
	if !okF || !okR {
		return out, nil
	}
	head, err := auditHeadSeq(ctx, sc)
	if err != nil {
		return nil, err
	}
	var total int64
	// The points that tally their refusals: the caller's organization's tallies of today and,
	// for a deployment administrator only, those of calls that named no organization, apart.
	tallied, unattributed := tallies.own, tallies.unattributed
	var withoutOrg int64
	recent := []postureBlock{}
	for i, p := range points {
		if p.CountsRefusals {
			count := tallied[p.ID]
			out.Points[i].BlocksToday = &count
			total += count
			if unattributed != nil {
				none := unattributed[p.ID]
				out.Points[i].BlocksWithoutOrganization = &none
				withoutOrg += none
			}
			continue
		}
		if len(p.BlockActions) == 0 {
			continue
		}
		var count int64
		for _, action := range p.BlockActions {
			today := store.AuditFilter{ActionPrefix: action.Action, Since: &out.Since}
			if err := forward.WalkFiltered(ctx, 1, today, func(model.AuditEvent) error {
				count++
				return nil
			}); err != nil {
				return nil, err
			}
			if head < 1 {
				continue
			}
			taken := 0
			err := reverse.WalkFilteredDesc(ctx, head, store.AuditFilter{ActionPrefix: action.Action}, func(ev model.AuditEvent) error {
				block := postureBlock{
					Point: p.ID, Action: ev.Action, Actor: ev.Actor,
					TargetKind: string(ev.TargetKind), TargetID: string(ev.TargetID),
					OccurredAt: ev.OccurredAt.Time(), Seq: ev.Seq, toolMeta: action.ToolMeta,
				}
				if action.ToolInTarget {
					block.Tool = block.TargetID
				}
				recent = append(recent, block)
				taken++
				if taken == postureRecentBlocks {
					return errStopWalk
				}
				return nil
			})
			if err != nil && !errors.Is(err, errStopWalk) {
				return nil, err
			}
		}
		out.Points[i].BlocksToday = &count
		total += count
	}
	sort.SliceStable(recent, func(a, b int) bool { return recent[a].Seq > recent[b].Seq })
	if len(recent) > postureRecentBlocks {
		recent = recent[:postureRecentBlocks]
	}
	if err := readBlockTools(ctx, sc, recent); err != nil {
		return nil, err
	}
	out.BlocksToday, out.RecentBlocks = &total, recent
	if unattributed != nil {
		out.BlocksWithoutOrganization = &withoutOrg
	}
	return out, nil
}

// readBlockTools reads the refused tool from the stored meta of the listed blocks whose
// point names it there. A walked event carries no meta (model.AuditEvent.Meta), so each is
// read at its own seq from the stored canonical string, in the caller's ledger scope: at
// most postureRecentBlocks single-row reads. A ledger without the canonical read, or a
// record without the key, leaves the tool empty: not named, never guessed.
func readBlockTools(ctx context.Context, sc store.Scope, blocks []postureBlock) error {
	canonical, ok := sc.Audit().(store.CanonicalWalker)
	if !ok {
		return nil
	}
	for i := range blocks {
		key := blocks[i].toolMeta
		if key == "" {
			continue
		}
		seq := blocks[i].Seq
		err := canonical.WalkCanonical(ctx, seq, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Seq == seq {
				var fields map[string]any
				if json.Unmarshal([]byte(meta), &fields) == nil {
					blocks[i].Tool, _ = fields[key].(string)
				}
			}
			return errStopWalk
		})
		if err != nil && !errors.Is(err, errStopWalk) {
			return err
		}
	}
	return nil
}

// refusalTallies are the tallying points' refusals of today the caller may be told, by point.
type refusalTallies struct {
	own          map[string]int64
	unattributed map[string]int64 // nil for anyone but a deployment administrator
}

// refusalTalliesToday reads the refusals each tallying point counted today (UTC) for the
// caller's organization, by point, and, for a deployment administrator only (a superadmin
// with no session scope), the refusals of calls that named no organization. Another
// organization's tallies are never read into either. It runs in its own auth-partition view,
// outside any organization's.
func (s *Server) refusalTalliesToday(ctx context.Context, mc ModuleContext) (refusalTallies, error) {
	now := s.clock.Now().Time().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	own := map[string]int64{}
	var unattributed map[string]int64
	deployment := mc.Principal.Superadmin && mc.Principal.SessionScope().IsZero()
	if deployment {
		unattributed = map[string]int64{}
	}
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		tallies, err := as.RefusalTallies(ctx, model.RefusalDay(day))
		for _, t := range tallies {
			switch {
			case !mc.Tenant.IsZero() && t.Organization == mc.Tenant:
				own[t.Point] += t.Refusals
			case t.Organization.IsZero() && deployment:
				unattributed[t.Point] += t.Refusals
			}
		}
		return err
	})
	return refusalTallies{own: own, unattributed: unattributed}, err
}
