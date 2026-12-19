// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package jsoncontract

import (
	"strings"
	"testing"
)

func TestCompareIdenticalAndInvalidJSONP34(t *testing.T) {
	// Identical bytes short-circuit even if not JSON.
	changes, err := Compare([]byte("not-json"), []byte("not-json"))
	if err != nil || len(changes) != 0 {
		t.Fatalf("identical bytes: changes=%v err=%v, want nil, nil", changes, err)
	}

	// Differing non-JSON on base or next returns an error.
	if _, err := Compare([]byte("{bad"), []byte(`{"a":1}`)); err == nil {
		t.Error("expected error for invalid base JSON")
	}
	if _, err := Compare([]byte(`{"a":1}`), []byte("{bad")); err == nil {
		t.Error("expected error for invalid next JSON")
	}

	// Duplicate object keys, truncated JSON, and trailing garbage are rejected.
	if _, err := Compare([]byte(`{"a":1,"a":2}`), []byte(`{"a":1}`)); err == nil {
		t.Error("expected error for duplicate object key")
	}
	if _, err := Compare([]byte(`{"a":1}`), []byte(`{"a":`)); err == nil {
		t.Error("expected error for truncated JSON")
	}
	if _, err := Compare([]byte(`{"a":1}`), []byte(`{"a":1} ]`)); err == nil {
		t.Error("expected error for trailing token after last document")
	}
}

func TestCompareDocumentCountAndMultiDocP34(t *testing.T) {
	if documents(0) != "no document" || documents(1) != "one document" || documents(3) != "3 documents" {
		t.Fatalf("unexpected documents() formatting")
	}

	// One document becoming two is a breaking retype.
	changes, err := Compare([]byte(`{"a":1}`), []byte("{\"a\":1}\n{\"b\":2}\n"))
	if err != nil {
		t.Fatalf("Compare(1->2 docs) error: %v", err)
	}
	if len(changes) != 1 || !changes[0].Breaks() || !strings.Contains(changes[0].String(), "one document became 2 documents") {
		t.Fatalf("unexpected changes for 1->2 docs: %v", changes)
	}

	// Multi-document stream compared by position: trailing added doc is allowed.
	baseMulti := []byte("{\"n\":1}\n{\"n\":2}\n")
	nextMulti := []byte("{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n")
	changes, err = Compare(baseMulti, nextMulti)
	if err != nil {
		t.Fatalf("Compare(multi add) error: %v", err)
	}
	if len(changes) != 1 || changes[0].Breaks() || changes[0].kind != "added" {
		t.Fatalf("unexpected multi-doc add changes: %v", changes)
	}
}

func TestCompareObjectsRenameRemoveAddReorderP34(t *testing.T) {
	// Adding a field and reordering keys are non-breaking.
	changes, err := Compare(
		[]byte(`{"a":1,"b":true}`),
		[]byte(`{"b":true,"c":"new","a":1}`),
	)
	if err != nil {
		t.Fatalf("Compare(add+reorder) error: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected 2 changes (added + reordered), got %v", changes)
	}
	for _, c := range changes {
		if c.Breaks() {
			t.Errorf("expected non-breaking change, got %s", c.String())
		}
	}

	// Renamed (same value under new key), removed, retyped, and changed scalar all break.
	changes, err = Compare(
		[]byte(`{"old_key":"same","gone":1,"num":42,"flag":true}`),
		[]byte(`{"new_key":"same","num":"42","flag":false}`),
	)
	if err != nil {
		t.Fatalf("Compare(object breaks) error: %v", err)
	}
	seen := map[string]bool{}
	for _, c := range changes {
		if !c.Breaks() {
			t.Errorf("expected breaking change, got %s", c.String())
		}
		seen[c.kind] = true
	}
	for _, k := range []string{"renamed", "removed", "retyped", "changed"} {
		if !seen[k] {
			t.Errorf("missing expected change kind %q in %v", k, changes)
		}
	}

	// Change.String handles empty path and empty detail cleanly.
	if got := (Change{kind: "retyped", path: "", detail: "object became array"}).String(); got != "retyped (the whole answer): object became array" {
		t.Errorf("Change.String() = %q", got)
	}
	if got := (Change{kind: "removed", path: "a.b"}).String(); got != "removed a.b" {
		t.Errorf("Change.String() = %q", got)
	}
}

func TestCompareNamedArraysByIdentityP34(t *testing.T) {
	// Array of objects keyed by "name": reorder + add are non-breaking; rename breaks.
	base := []byte(`{"checks":[{"name":"a","ok":true},{"name":"b","ok":false}]}`)
	next := []byte(`{"checks":[{"name":"b","ok":false},{"name":"a","ok":true},{"name":"c","ok":true}]}`)
	changes, err := Compare(base, next)
	if err != nil {
		t.Fatalf("Compare(named array reorder+add) error: %v", err)
	}
	for _, c := range changes {
		if c.Breaks() {
			t.Errorf("expected non-breaking named array change, got %s", c.String())
		}
	}

	// Renaming an entry whose other fields match is reported as renamed.
	renameChanges, err := Compare(
		[]byte(`{"items":[{"id":"x","v":1}]}`),
		[]byte(`{"items":[{"id":"y","v":1}]}`),
	)
	if err != nil {
		t.Fatalf("Compare(named rename) error: %v", err)
	}
	if len(renameChanges) != 1 || renameChanges[0].kind != "renamed" || !renameChanges[0].Breaks() {
		t.Fatalf("expected single renamed break, got %v", renameChanges)
	}

	// Missing identity key and duplicate identity key in next are breaking.
	dupMissChanges, err := Compare(
		[]byte(`{"rows":[{"key":"k1","v":1}]}`),
		[]byte(`{"rows":[{"key":"k1","v":1},{"key":"k1","v":2},{"v":3}]}`),
	)
	if err != nil {
		t.Fatalf("Compare(dup/missing key) error: %v", err)
	}
	var sawDup, sawMissing bool
	for _, c := range dupMissChanges {
		if c.kind == "changed" && strings.Contains(c.detail, "key=k1 twice") {
			sawDup = true
		}
		if c.kind == "removed" && strings.Contains(c.path, "rows[2].key") {
			sawMissing = true
		}
	}
	if !sawDup || !sawMissing {
		t.Fatalf("expected duplicate and missing identity changes, got %v", dupMissChanges)
	}

	// Empty base array adopting named entries reports them by identity.
	emptyToNamed, err := Compare([]byte(`{"checks":[]}`), []byte(`{"checks":[{"name":"selinux","ok":true}]}`))
	if err != nil {
		t.Fatalf("Compare(empty->named) error: %v", err)
	}
	if len(emptyToNamed) != 1 || emptyToNamed[0].Breaks() || emptyToNamed[0].path != "checks[name=selinux]" {
		t.Fatalf("unexpected empty->named changes: %v", emptyToNamed)
	}
}

func TestCompareScalarAndUnnamedObjectArraysP34(t *testing.T) {
	// Scalar array: appending a new value is allowed.
	appendChanges, err := Compare([]byte(`["a","b"]`), []byte(`["a","b","c"]`))
	if err != nil {
		t.Fatalf("Compare(scalar append) error: %v", err)
	}
	if len(appendChanges) != 1 || appendChanges[0].Breaks() || appendChanges[0].kind != "added" {
		t.Fatalf("expected single non-breaking added change, got %v", appendChanges)
	}

	// Scalar array: prepending or reordering breaks order contract.
	prependChanges, err := Compare([]byte(`["a","b"]`), []byte(`["c","a","b"]`))
	if err != nil {
		t.Fatalf("Compare(scalar prepend) error: %v", err)
	}
	hasOrderBreak := false
	for _, c := range prependChanges {
		if c.Breaks() && c.kind == "changed" && strings.Contains(c.detail, "order ") {
			hasOrderBreak = true
		}
	}
	if !hasOrderBreak {
		t.Fatalf("expected order break on scalar prepend, got %v", prependChanges)
	}

	// Unnamed object array: positional comparison (removed entry and changed entry break; added entry allowed).
	posChanges, err := Compare(
		[]byte(`[{"x":1},{"x":2}]`),
		[]byte(`[{"x":9}]`),
	)
	if err != nil {
		t.Fatalf("Compare(unnamed objects) error: %v", err)
	}
	if len(posChanges) != 2 || !posChanges[0].Breaks() || !posChanges[1].Breaks() {
		t.Fatalf("expected 2 breaking positional changes, got %v", posChanges)
	}
}
