// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// What the last check of the server's own database file found. A database answers a ping while
// its file is damaged, so reachability never says this.
const (
	databaseIntact    = "intact"
	databaseDamaged   = "damaged"
	databaseUnchecked = "unchecked" // not read since the server started: no verdict
)

// databaseStateDTO repeats the last check. Damage, what the check reported, is for
// administrators: the public surfaces carry the state and the time only.
type databaseStateDTO struct {
	State     string `json:"state"`
	CheckedAt string `json:"checked_at,omitempty"`
	Damage    string `json:"damage,omitempty"`
}

// databaseState is the last result, or nil when the server keeps no database file of its own
// (PostgreSQL). It reads nothing, so every health read may call it.
func (s *Server) databaseState() *databaseStateDTO {
	checker, ok := s.st.(store.IntegrityChecker)
	if !ok {
		return nil
	}
	last, ok := checker.Integrity()
	if !ok {
		return nil
	}
	if last.CheckedAt.IsZero() {
		return &databaseStateDTO{State: databaseUnchecked}
	}
	d := &databaseStateDTO{State: databaseIntact, CheckedAt: last.CheckedAt.UTC().Format(time.RFC3339), Damage: last.Damage}
	if last.Damage != "" {
		d.State = databaseDamaged
	}
	return d
}

func (s *Server) databaseIsDamaged() bool {
	d := s.databaseState()
	return d != nil && d.State == databaseDamaged
}

// readyStoreState is the store of a readiness answer whose store answered the ping. Damage
// changes neither the 200 nor the status: a readiness failure would take away the console, where
// the administrator reads what to do, and make a supervisor restart or roll back a server that
// no restart repairs.
func (s *Server) readyStoreState() string {
	if s.databaseIsDamaged() {
		return databaseDamaged
	}
	return "up"
}
