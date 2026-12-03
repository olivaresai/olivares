// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// IdleStopStats counts the idle policy's stops in a window: Stopped is the runs it
// stopped and whose stop completed, Resumed how many of those were resumed after their stop.
type IdleStopStats struct {
	Stopped int
	Resumed int
}

// IdleStopStats reads tenant's run ledger projection since since. The policy records its
// "stopping" event (idlePolicyStopDetail) before it stops the process, and a stop that does
// not finalize is an error it retries, so that event is only the intent. A stop counts when
// the run's "stopped" event, whose detail is the reason the stop was requested with
// (idlePolicyReason), follows it: the session was actually reclaimed.
func (m *Module) IdleStopStats(ctx context.Context, tenant model.TenantID, since time.Time) (IdleStopStats, error) {
	var out IdleStopStats
	at := model.Filter{Column: colEvAt, Op: model.OpGte, Value: model.NewTimestamp(since).String()}
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		stops, err := listAll(ctx, repo, eq(colEvEvent, "stopping"), eq(colEvDetail, idlePolicyStopDetail), at)
		if err != nil {
			return err
		}
		// The first stop of each run in the window, by the run's own ledger sequence: two
		// events of one run may carry the same time, never the same seq.
		intended := map[string]int64{}
		for _, ev := range stops {
			run, seq := ev.String(colEvRunRef), ev.Int(colEvSeq)
			if first, ok := intended[run]; !ok || seq < first {
				intended[run] = seq
			}
		}
		if len(intended) == 0 {
			return nil
		}
		// The first completed stop after the intent, by the same sequence. The detail may carry
		// a suffix (the output was incomplete), so it is matched by its prefix.
		completed, err := listAll(ctx, repo, eq(colEvEvent, "stopped"), at,
			model.Filter{Column: colEvDetail, Op: model.OpLike, Value: idlePolicyReason + "%"})
		if err != nil {
			return err
		}
		stoppedAt := map[string]int64{}
		for _, ev := range completed {
			run, seq := ev.String(colEvRunRef), ev.Int(colEvSeq)
			first, ok := intended[run]
			if !ok || seq <= first || !strings.HasPrefix(ev.String(colEvDetail), idlePolicyReason) {
				continue
			}
			if prev, ok := stoppedAt[run]; !ok || seq < prev {
				stoppedAt[run] = seq
			}
		}
		out.Stopped = len(stoppedAt)
		if out.Stopped == 0 {
			return nil
		}
		resumes, err := listAll(ctx, repo, eq(colEvEvent, "resumed"), at)
		if err != nil {
			return err
		}
		resumed := map[string]bool{}
		for _, ev := range resumes {
			run := ev.String(colEvRunRef)
			if stopped, ok := stoppedAt[run]; ok && ev.Int(colEvSeq) > stopped {
				resumed[run] = true
			}
		}
		out.Resumed = len(resumed)
		return nil
	})
	return out, err
}
