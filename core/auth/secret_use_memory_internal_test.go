// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// committedRecord takes every write of a use as committed without keeping it, and counts
// the writes, so a test can make many uses quickly and count what the engine remembers.
type committedRecord struct{ writes *int }

func (committedRecord) AuthView(context.Context, func(store.AuthScope) error) error { return nil }

func (r committedRecord) AuthMutate(context.Context, func(store.AuthScope) error) error {
	*r.writes++
	return nil
}

// firstUse is the entry half of a use (recordUse counts it too, which this fake store cannot
// tell from an entry): it writes the entry of a consumer not yet remembered, and nothing for
// one that is.
func firstUse(s *SecretStore, row model.SecretEntry, use SecretUse) error {
	_, err := s.recordFirstUse(context.Background(), row, use, secretUseKeyOf(row, use))
	return err
}

func rememberedUses(s *SecretStore) int {
	n := 0
	s.recorded.Range(func(any, any) bool { n++; return true })
	return n
}

// An engine that runs for months records the first use of a secret in each of its
// sessions, and each refused use once. What it remembers to keep each of them to one entry
// is bounded: many sessions do not grow it without end. The latest uses are remembered (a
// repeat writes nothing); the oldest are forgotten, and a use it forgot is recorded again,
// as after a restart.
func TestRememberedUsesStayBoundedAcrossManySessions(t *testing.T) {
	writes := 0
	s := &SecretStore{st: committedRecord{writes: &writes}}
	row := model.SecretEntry{BaseFields: model.BaseFields{ID: model.NewID()}, Scope: GlobalSecretScope, Name: "env/deploy"}
	person := model.NewID()
	useIn := func(i int) SecretUse {
		return SecretUse{Kind: SecretUseSession, Person: person, Session: fmt.Sprintf("run-%d", i)}
	}
	sessions := func(from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			if err := firstUse(s, row, useIn(i)); err != nil {
				t.Fatal(err)
			}
			if err := s.recordRefusal(t.Context(), GlobalSecretScope, row.Name, row, useIn(i), SecretRefusedNoGrant); err != nil {
				t.Fatal(err)
			}
		}
	}
	const many = 20000
	sessions(0, many)
	first := rememberedUses(s)
	if first >= many {
		t.Fatalf("after %d sessions the engine remembers %d uses: at least one per session, without bound", many, first)
	}
	sessions(many, 2*many)
	if again := rememberedUses(s); again > first {
		t.Fatalf("the remembered uses grew from %d to %d over %d more sessions", first, again, many)
	}

	before := writes
	if err := firstUse(s, row, useIn(2*many-1)); err != nil {
		t.Fatal(err)
	}
	if writes != before {
		t.Fatalf("a repeated use in the latest session wrote %d entries, want none", writes-before)
	}
	if err := firstUse(s, row, useIn(0)); err != nil {
		t.Fatal(err)
	}
	if writes != before+1 {
		t.Fatalf("a use in the oldest, forgotten session wrote %d entries, want one", writes-before)
	}
}
