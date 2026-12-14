// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"time"
)

// A READ'S BUDGET IS ITS OWN TIME, NOT THE TIME IT WAITED FOR THE STORE.
//
// A deadline set on the context before a read also counts the time the read waits for a
// connection: on SQLite the store has one, and on a busy server (every session starting at
// once after an update) a background check of five seconds ran out in that wait and logged
// «deadline_exceeded» about a read that never ran. WithReadBudget gives a View the budget
// from the moment it holds its connection; the wait for the connection follows the caller's
// own context. A store that cannot tell the two apart applies the budget from the call.

type readBudgetKey struct{}

// WithReadBudget asks the View that ctx carries to end its transaction d after it has its
// connection. The caller's own cancellation still ends the wait and the read.
func WithReadBudget(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, readBudgetKey{}, d)
}

// ReadBudget is the budget WithReadBudget set on ctx.
func ReadBudget(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(readBudgetKey{}).(time.Duration)
	return d, ok && d > 0
}
