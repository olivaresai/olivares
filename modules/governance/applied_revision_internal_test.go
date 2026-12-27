// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"maps"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// A managed file applied on this server and one published to the workstations are two facts in one
// history. The newest published revision is what a workstation is held to, so a newer one applied
// here must never take its place, and both are in force.
func TestARevisionAppliedHereIsNotTheOneWorkstationsAreHeldTo(t *testing.T) {
	ctx := context.Background()
	f := newManagedEpochFixture(t)
	if err := f.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		for _, applied := range []bool{false, true, false, true, true} { // revisions 1 to 5
			if _, _, err := appendRevision(ctx, sc, surfaceManagedSettings, `{}`, "user:test", true, applied, ""); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		published, err := listRevisions(ctx, sc, surfaceManagedSettings)
		if err != nil {
			return err
		}
		if len(published) != 2 || published[0].Revision != 3 || published[1].Revision != 1 {
			t.Errorf("published = %+v; want revisions 3 and 1", published)
		}
		history, err := revisionHistory(ctx, sc, surfaceManagedSettings)
		if err != nil {
			return err
		}
		if len(history) != 5 {
			t.Fatalf("history = %+v; want every revision", history)
		}
		for i, revision := range history {
			number := int64(5 - i)
			if want := number == 2 || number > 3; revision.Revision != number || revision.Applied != want || revision.Active != (number == 5) {
				t.Errorf("history[%d] = %+v; want revision %d, applied %t", i, revision, number, want)
			}
		}
		repo, err := sc.Ext(revisionKind)
		if err != nil {
			return err
		}
		all, err := listAll(ctx, repo)
		if err != nil {
			return err
		}
		entry, _, _ := surfaces.resolve(surfaceManagedSettings)
		inForce, err := revisionsInForce(ctx, sc, entry, all)
		if err != nil {
			return err
		}
		if want := map[int64]bool{3: true, 5: true}; !maps.Equal(inForce, want) {
			t.Errorf("in force = %v; want %v", inForce, want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
