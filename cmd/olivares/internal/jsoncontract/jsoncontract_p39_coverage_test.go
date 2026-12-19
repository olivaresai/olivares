// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package jsoncontract

import (
	"strings"
	"testing"
)

func p39HasBreaking(changes []Change) bool {
	for _, c := range changes {
		if c.Breaks() {
			return true
		}
	}
	return false
}

func TestCompareIdenticalAndDecodeErrorsP39(t *testing.T) {
	// Identical bytes short-circuit even when not JSON.
	changes, err := Compare([]byte("not json"), []byte("not json"))
	if err != nil || len(changes) != 0 {
		t.Fatalf("Compare(identical) = (%v, %v), want (nil, nil)", changes, err)
	}

	badPairs := []struct {
		name string
		base string
		next string
	}{
		{"invalid base", "{bad", `{"a":1}`},
		{"invalid next", `{"a":1}`, "{bad"},
		{"duplicate key in base", `{"a":1,"a":2}`, `{"a":1}`},
		{"duplicate key in next", `{"a":1}`, `{"a":1,"a":2}`},
		{"truncated next", `{"a":1}`, `{"a":`},
		{"trailing garbage", `{"a":1}`, `{"a":1} trailing`},
	}
	for _, tc := range badPairs {
		if _, err := Compare([]byte(tc.base), []byte(tc.next)); err == nil {
			t.Errorf("%s: Compare succeeded, want error", tc.name)
		}
	}
}

func TestCompareObjectAddRemoveRenameRetypeReorderP39(t *testing.T) {
	// Adding a field and reordering existing keys are non-breaking.
	changes, err := Compare(
		[]byte(`{"a":1,"b":"ok"}`),
		[]byte(`{"b":"ok","a":1,"c":true}`),
	)
	if err != nil || p39HasBreaking(changes) || len(changes) != 2 {
		t.Fatalf("non-breaking object diff = (%v, %v)", changes, err)
	}

	// Renaming a field (same canonical value under a new key) is a breaking "renamed".
	changes, err = Compare(
		[]byte(`{"old_key":{"x":1,"y":2}}`),
		[]byte(`{"new_key":{"y":2,"x":1}}`),
	)
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || !strings.HasPrefix(changes[0].String(), "renamed old_key: now new_key") {
		t.Fatalf("renamed diff = (%v, %v)", changes, err)
	}

	// Removing, retyping, and changing scalar values are breaking.
	changes, err = Compare(
		[]byte(`{"keep":1,"drop":2,"flip":"yes"}`),
		[]byte(`{"keep":2,"flip":true}`),
	)
	if err != nil || !p39HasBreaking(changes) || len(changes) != 3 {
		t.Fatalf("breaking object diff = (%v, %v)", changes, err)
	}

	// Change.String() formatting for empty path and empty detail.
	cEmpty := Change{kind: "removed"}
	if got := cEmpty.String(); got != "removed (the whole answer)" {
		t.Fatalf("Change.String(empty) = %q", got)
	}
	cDetail := Change{kind: "changed", path: "status", detail: `"ok" became "fail"`}
	if got := cDetail.String(); got != `changed status: "ok" became "fail"` {
		t.Fatalf("Change.String(detail) = %q", got)
	}
}

func TestCompareNamedArraysP39(t *testing.T) {
	// Reordering and adding named entries (by "name") is non-breaking.
	base := `{"checks":[{"name":"a","ok":true},{"name":"b","ok":true}]}`
	next := `{"checks":[{"name":"b","ok":true},{"name":"c","ok":true},{"name":"a","ok":true}]}`
	changes, err := Compare([]byte(base), []byte(next))
	if err != nil || p39HasBreaking(changes) {
		t.Fatalf("named array add+reorder = (%v, %v), want non-breaking", changes, err)
	}

	// Empty base array populated with named objects (by "id") reports non-breaking added.
	changes, err = Compare([]byte(`{"items":[]}`), []byte(`{"items":[{"id":"i1","v":1}]}`))
	if err != nil || p39HasBreaking(changes) || len(changes) != 1 || changes[0].String() != "added items[id=i1]" {
		t.Fatalf("empty->named array = (%v, %v)", changes, err)
	}

	// Duplicate identity or missing identity in next is breaking.
	changes, err = Compare(
		[]byte(`{"items":[{"key":"k1","v":1}]}`),
		[]byte(`{"items":[{"key":"k1","v":1},{"key":"k1","v":2},{"v":3}]}`),
	)
	if err != nil || !p39HasBreaking(changes) {
		t.Fatalf("duplicate/missing identity = (%v, %v), want breaking", changes, err)
	}

	// Renaming a named entry (same body under new name) is breaking.
	changes, err = Compare(
		[]byte(`{"checks":[{"name":"old","ok":true}]}`),
		[]byte(`{"checks":[{"name":"new","ok":true}]}`),
	)
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || !strings.HasPrefix(changes[0].String(), "renamed checks[name=old]") {
		t.Fatalf("renamed entry = (%v, %v)", changes, err)
	}
}

func TestCompareScalarArraysAndPositionalArraysP39(t *testing.T) {
	// Appending to a scalar array is non-breaking.
	changes, err := Compare([]byte(`{"modes":["a","b"]}`), []byte(`{"modes":["a","b","c"]}`))
	if err != nil || p39HasBreaking(changes) || len(changes) != 1 {
		t.Fatalf("scalar append = (%v, %v)", changes, err)
	}

	// Prepending or reordering a scalar array is breaking ("changed").
	changes, err = Compare([]byte(`{"modes":["a","b"]}`), []byte(`{"modes":["b","a"]}`))
	if err != nil || !p39HasBreaking(changes) {
		t.Fatalf("scalar reorder = (%v, %v), want breaking", changes, err)
	}

	// Removing a scalar is breaking.
	changes, err = Compare([]byte(`{"modes":["a","b"]}`), []byte(`{"modes":["a"]}`))
	if err != nil || !p39HasBreaking(changes) {
		t.Fatalf("scalar remove = (%v, %v), want breaking", changes, err)
	}

	// Unnamed objects fall back to positional comparison: append allowed, shrink/modify breaking.
	changes, err = Compare([]byte(`[{"x":1}]`), []byte(`[{"x":1},{"x":2}]`))
	if err != nil || p39HasBreaking(changes) || len(changes) != 1 {
		t.Fatalf("positional append = (%v, %v)", changes, err)
	}
	changes, err = Compare([]byte(`[{"x":1},{"x":2}]`), []byte(`[{"x":9}]`))
	if err != nil || !p39HasBreaking(changes) || len(changes) != 2 {
		t.Fatalf("positional shrink+modify = (%v, %v)", changes, err)
	}
}

func TestCompareMultiDocumentStreamsP39(t *testing.T) {
	// Single document becoming two documents is a breaking retype.
	changes, err := Compare([]byte(`{"a":1}`), []byte("{\"a\":1}\n{\"b\":2}\n"))
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || !strings.Contains(changes[0].String(), "one document became 2 documents") {
		t.Fatalf("1->2 docs = (%v, %v)", changes, err)
	}

	// Zero documents becoming one document is a breaking retype.
	changes, err = Compare([]byte(""), []byte(`{"a":1}`))
	if err != nil || len(changes) != 1 || !changes[0].Breaks() || !strings.Contains(changes[0].String(), "no document became one document") {
		t.Fatalf("0->1 doc = (%v, %v)", changes, err)
	}

	// Multi-document base stream compared as positional array: appending a doc is non-breaking.
	changes, err = Compare(
		[]byte("{\"id\":\"1\"}\n{\"id\":\"2\"}\n"),
		[]byte("{\"id\":\"1\"}\n{\"id\":\"2\"}\n{\"id\":\"3\"}\n"),
	)
	if err != nil || p39HasBreaking(changes) || len(changes) != 1 {
		t.Fatalf("multi-doc append = (%v, %v)", changes, err)
	}
}
