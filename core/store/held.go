// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// KeepHeld prepares next, the update of a row a recorder read as old, for a legal hold that
// covers the row: the columns whose stored value next would replace get that value back in
// next, so the rest of what the recorder learned is still written. It returns the values it
// took out, by column, for the caller to record elsewhere; none when no hold covers the row or
// nothing is replaced. It is for automatic records only. A person who changes held material is
// refused: they call Update and get the hold's answer.
func KeepHeld(ctx context.Context, repo GenericRepo, old, next model.Record) (model.Record, error) {
	replaced := repo.Descriptor().Replaces(old, next)
	guard, ok := repo.(DispositionPreflight)
	if len(replaced) == 0 || !ok {
		return nil, nil
	}
	err := guard.CheckReplacement(ctx, next)
	if _, held := HeldDisposition(err); !held {
		return nil, err
	}
	out := model.Record{}
	for _, col := range replaced {
		out[col], next[col] = next[col], old[col]
	}
	return out, nil
}
