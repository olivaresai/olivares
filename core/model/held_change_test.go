// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"slices"
	"testing"
)

func TestReplacesNamesOnlyTheValuesAnUpdateLoses(t *testing.T) {
	d := EntityDescriptor{Fields: []FieldSpec{
		{Name: "text", Kind: KindText}, {Name: "blob", Kind: KindBytes}, {Name: "json", Kind: KindJSON}, {Name: "count", Kind: KindInt},
		{Name: "total", Kind: KindInt, Held: HeldGrows}, {Name: "seen", Kind: KindTimestamp, Held: HeldGrows},
		{Name: "label", Kind: KindText, Held: HeldFills}, {Name: "flag", Kind: KindBool, Held: HeldFills}, {Name: "dim", Kind: KindInt, Held: HeldFills},
		{Name: "vector", Kind: KindBytes, Held: HeldFills}, {Name: "owner", Kind: KindText, Held: HeldCurrent},
	}}
	const t1, t2 = "2026-12-20T12:00:00.000000000Z", "2026-12-20T12:05:00.000000000Z"
	base := func() Record {
		return Record{"text": "a", "blob": []byte{1}, "json": map[string]any{"k": "v"}, "count": int64(1), "total": int64(5), "seen": t1,
			"label": nil, "flag": false, "dim": int64(0), "vector": nil, "owner": "user:1"}
	}
	for _, tc := range []struct {
		name string
		old  Record // over base
		next Record // over old
		want []string
	}{
		{name: "nothing changes"},
		{name: "bytes and objects compare by value", next: Record{"blob": []byte{1}, "json": map[string]any{"k": "v"}}},
		{name: "an empty text is no text", old: Record{"text": nil}, next: Record{"text": ""}},
		{name: "a total and a time grow", next: Record{"total": int64(6), "seen": t2}},
		{name: "a total and a time go back", old: Record{"seen": t2}, next: Record{"total": int64(4), "seen": t1}, want: []string{"total", "seen"}},
		{name: "a total and a time are dropped", next: Record{"total": nil, "seen": nil}, want: []string{"total", "seen"}},
		{name: "values fill once", next: Record{"label": "x", "flag": true, "dim": int64(3), "vector": []byte{9}}},
		{name: "a filled value changes", old: Record{"label": "x", "flag": true, "dim": int64(3), "vector": []byte{9}},
			next: Record{"label": "y", "flag": false, "dim": int64(4), "vector": []byte{8}}, want: []string{"label", "flag", "dim", "vector"}},
		{name: "a column that says nothing is kept", old: Record{"text": nil}, next: Record{"text": "b", "blob": []byte{2}, "json": map[string]any{}, "count": int64(2)},
			want: []string{"text", "blob", "json", "count"}},
		{name: "the owner changes", next: Record{"owner": "user:2"}},
	} {
		old := base()
		for k, v := range tc.old {
			old[k] = v
		}
		next := Record{}
		for k, v := range old {
			next[k] = v
		}
		for k, v := range tc.next {
			next[k] = v
		}
		if got := d.Replaces(old, next); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Replaces = %v, want %v", tc.name, got, tc.want)
		}
	}
}
