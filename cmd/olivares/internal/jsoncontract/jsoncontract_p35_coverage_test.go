// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package jsoncontract

import (
	"strings"
	"testing"
)

func TestCompareIdenticalAndInvalidJSONP35(t *testing.T) {
	// Identical bytes (even non-JSON) return nil changes and nil error.
	changes, err := Compare([]byte("plain text"), []byte("plain text"))
	if err != nil || len(changes) != 0 {
		t.Fatalf("identical bytes = (%v, %v), want (nil, nil)", changes, err)
	}

	// Differing non-JSON base or next returns an error.
	if _, err := Compare([]byte("{bad"), []byte(`{"ok":true}`)); err == nil {
		t.Errorf("invalid base JSON should error")
	}
	if _, err := Compare([]byte(`{"ok":true}`), []byte("{bad")); err == nil {
		t.Errorf("invalid next JSON should error")
	}
	// Duplicate object key is rejected by decodeJSONValue.
	if _, err := Compare([]byte(`{"a":1,"a":2}`), []byte(`{"a":1}`)); err == nil {
		t.Errorf("duplicate key in base JSON should error")
	}
	// Trailing garbage after last document is rejected.
	if _, err := Compare([]byte(`{"a":1} trailing`), []byte(`{"a":1}`)); err == nil {
		t.Errorf("trailing garbage should error")
	}
}

func TestCompareObjectAddRemoveRenameReorderP35(t *testing.T) {
	base := []byte(`{"a":1,"b":"same","c":true,"d":null}`)
	next := []byte(`{"c":true,"a":1,"b_renamed":"same","extra":42}`)

	changes, err := Compare(base, next)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}

	var sawRenamed, sawRemoved, sawAdded, sawReordered bool
	for _, c := range changes {
		s := c.String()
		switch {
		case c.kind == "renamed" && c.path == "b" && strings.Contains(s, "b_renamed"):
			sawRenamed = true
			if !c.Breaks() {
				t.Errorf("renamed should break: %s", s)
			}
		case c.kind == "removed" && c.path == "d":
			sawRemoved = true
			if !c.Breaks() {
				t.Errorf("removed should break: %s", s)
			}
		case c.kind == "added" && c.path == "extra":
			sawAdded = true
			if c.Breaks() {
				t.Errorf("added should not break: %s", s)
			}
		case c.kind == "reordered" && c.path == "":
			sawReordered = true
			if c.Breaks() {
				t.Errorf("reordered should not break: %s", s)
			}
		}
	}
	if !sawRenamed || !sawRemoved || !sawAdded || !sawReordered {
		t.Fatalf("missing expected changes in %v", changes)
	}
}

func TestCompareIdentityListAndDuplicatesP35(t *testing.T) {
	// Adding and reordering entries in a list keyed by "name" is non-breaking.
	base := []byte(`{"checks":[{"name":"db","ok":true},{"name":"tls","ok":true}]}`)
	next := []byte(`{"checks":[{"name":"tls","ok":true},{"name":"selinux","ok":true},{"name":"db","ok":true}]}`)
	changes, err := Compare(base, next)
	if err != nil {
		t.Fatalf("Compare identity list: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected 2 non-breaking changes (added + reordered), got %v", changes)
	}
	for _, c := range changes {
		if c.Breaks() {
			t.Errorf("unexpected breaking change: %s", c)
		}
	}

	// Duplicate identity name or missing identity key in next is a breaking change.
	dupNext := []byte(`{"checks":[{"name":"db","ok":true},{"name":"db","ok":false},{"ok":true}]}`)
	dupChanges, err := Compare(base, dupNext)
	if err != nil {
		t.Fatalf("Compare duplicate identity: %v", err)
	}
	hasBreaking := false
	for _, c := range dupChanges {
		if c.Breaks() {
			hasBreaking = true
		}
	}
	if !hasBreaking {
		t.Fatalf("expected breaking changes for duplicate/missing identity, got %v", dupChanges)
	}

	// Empty base array adopts identity key from next so additions are named.
	emptyBase := []byte(`{"items":[]}`)
	namedNext := []byte(`{"items":[{"id":"x1","v":1}]}`)
	emptyChanges, err := Compare(emptyBase, namedNext)
	if err != nil || len(emptyChanges) != 1 || emptyChanges[0].Breaks() || emptyChanges[0].path != "items[id=x1]" {
		t.Fatalf("empty base -> named next = (%v, %v)", emptyChanges, err)
	}
}

func TestCompareScalarListAndPositionalListP35(t *testing.T) {
	// Appending a scalar keeps existing order -> non-breaking "added".
	changes, err := Compare([]byte(`["a","b"]`), []byte(`["a","b","c"]`))
	if err != nil || len(changes) != 1 || changes[0].Breaks() || changes[0].kind != "added" {
		t.Fatalf("scalar append = (%v, %v)", changes, err)
	}

	// Reordering scalars breaks positional contract ("changed", never "reordered").
	changes, err = Compare([]byte(`["a","b"]`), []byte(`["b","a"]`))
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || changes[0].kind != "changed" {
		t.Fatalf("scalar reorder = (%v, %v)", changes, err)
	}

	// Unnamed object list is compared positionally.
	basePos := []byte(`[{"v":1},{"v":2}]`)
	nextPos := []byte(`[{"v":1},{"v":"two"},{"v":3}]`)
	posChanges, err := Compare(basePos, nextPos)
	if err != nil {
		t.Fatalf("positional compare: %v", err)
	}
	var sawRetyped, sawAdded bool
	for _, c := range posChanges {
		if c.kind == "retyped" && c.path == "[1].v" && c.Breaks() {
			sawRetyped = true
		}
		if c.kind == "added" && c.path == "[2]" && !c.Breaks() {
			sawAdded = true
		}
	}
	if !sawRetyped || !sawAdded {
		t.Fatalf("unexpected positional changes: %v", posChanges)
	}
}

func TestCompareMultiDocAndChangeFormattingP35(t *testing.T) {
	// Single document becoming two documents is a breaking "retyped" change at root.
	changes, err := Compare([]byte(`{"a":1}`), []byte("{\"a\":1}\n{\"a\":2}\n"))
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || changes[0].kind != "retyped" {
		t.Fatalf("1->2 docs = (%v, %v)", changes, err)
	}
	if got := changes[0].String(); !strings.Contains(got, "(the whole answer)") || !strings.Contains(got, "one document became 2 documents") {
		t.Fatalf("unexpected Change.String(): %q", got)
	}

	// Zero documents becoming one document.
	changes0, err := Compare([]byte("   "), []byte(`{"a":1}`))
	if err != nil || len(changes0) != 1 || !strings.Contains(changes0[0].String(), "no document became one document") {
		t.Fatalf("0->1 docs = (%v, %v)", changes0, err)
	}

	// Multi-document stream compared positionally: appending a 3rd doc is non-breaking.
	baseMulti := []byte("{\"n\":1}\n{\"n\":2}\n")
	nextMulti := []byte("{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n")
	changesMulti, err := Compare(baseMulti, nextMulti)
	if err != nil || len(changesMulti) != 1 || changesMulti[0].Breaks() || changesMulti[0].kind != "added" {
		t.Fatalf("2->3 docs = (%v, %v)", changesMulti, err)
	}
}
