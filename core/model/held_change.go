// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"bytes"
	"reflect"
)

// HeldChange says how a column of preservation material may change while a legal hold covers
// its row. A hold keeps what is stored; it does not stop what comes after it from being
// recorded. The zero value is the strict one, so a column says nothing to be kept.
type HeldChange uint8

const (
	// HeldKept: the stored value stays. Any other value replaces it.
	HeldKept HeldChange = iota
	// HeldGrows: a count, a total or a last-seen time, which may only increase.
	HeldGrows
	// HeldFills: a value that arrives after its row, written once: while the column is NULL,
	// empty, zero or false.
	HeldFills
	// HeldCurrent: who administers the row or which state it is in now, never what it says.
	// Its history is kept elsewhere (the audit ledger, an append-only kind), so it may change.
	HeldCurrent
)

// Replaces returns the columns of old whose stored value the update to next would replace, by
// each column's HeldChange. None means the update only adds to the row, or leaves it as it is.
func (d EntityDescriptor) Replaces(old, next Record) []string {
	var out []string
	for _, f := range d.Fields {
		if !f.Held.keeps(old[f.Name], next[f.Name]) {
			out = append(out, f.Name)
		}
	}
	return out
}

func (c HeldChange) keeps(old, next any) bool {
	if c == HeldCurrent || sameValue(old, next) {
		return true
	}
	switch c {
	case HeldFills:
		return unset(old)
	case HeldGrows:
		if blank(old) {
			return true
		}
		switch o := old.(type) {
		case int64:
			n, ok := next.(int64)
			return ok && n > o
		case string: // a timestamp: fixed-width UTC text, so its order is time's
			n, ok := next.(string)
			return ok && n > o
		}
	}
	return false
}

func sameValue(a, b any) bool {
	if blank(a) && blank(b) {
		return true
	}
	if x, ok := a.([]byte); ok {
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	}
	return reflect.DeepEqual(a, b)
}

// blank reports a value the store reads the same as NULL: no text, no bytes.
func blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []byte:
		return len(x) == 0
	}
	return false
}

// unset reports a column nobody has written yet.
func unset(v any) bool {
	return blank(v) || v == int64(0) || v == false || v == float64(0)
}
