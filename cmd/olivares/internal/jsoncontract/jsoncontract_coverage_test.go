// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package jsoncontract

import (
	"strings"
	"testing"
)

func TestChangeBreaksAndStringCoverage(t *testing.T) {
	cases := []struct {
		name       string
		change     Change
		wantBreaks bool
		wantStr    string
	}{
		{
			name:       "added without detail",
			change:     Change{kind: "added", path: "build.date"},
			wantBreaks: false,
			wantStr:    "added build.date",
		},
		{
			name:       "reordered at root with detail",
			change:     Change{kind: "reordered", path: "", detail: "keys a,b now b,a"},
			wantBreaks: false,
			wantStr:    "reordered (the whole answer): keys a,b now b,a",
		},
		{
			name:       "removed at root without detail",
			change:     Change{kind: "removed", path: ""},
			wantBreaks: true,
			wantStr:    "removed (the whole answer)",
		},
		{
			name:       "renamed with detail",
			change:     Change{kind: "renamed", path: "old", detail: "now new"},
			wantBreaks: true,
			wantStr:    "renamed old: now new",
		},
		{
			name:       "retyped with detail",
			change:     Change{kind: "retyped", path: "count", detail: "number became string"},
			wantBreaks: true,
			wantStr:    "retyped count: number became string",
		},
		{
			name:       "changed with detail",
			change:     Change{kind: "changed", path: "status", detail: `"ok" became "fail"`},
			wantBreaks: true,
			wantStr:    `changed status: "ok" became "fail"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.change.Breaks(); got != tc.wantBreaks {
				t.Errorf("Breaks() = %v, want %v", got, tc.wantBreaks)
			}
			if got := tc.change.String(); got != tc.wantStr {
				t.Errorf("String() = %q, want %q", got, tc.wantStr)
			}
		})
	}
}

func TestCompareIdentityKeysAndFallbackCoverage(t *testing.T) {
	cases := []struct {
		name   string
		base   string
		next   string
		want   []string
		breaks bool
	}{
		{
			name:   "id-keyed list reordered and added",
			base:   `[{"id":"a","v":1},{"id":"b","v":2}]`,
			next:   `[{"id":"b","v":2},{"id":"c","v":3},{"id":"a","v":1}]`,
			want:   []string{"added [id=c]", "reordered (the whole answer): ids a,b now b,a"},
			breaks: false,
		},
		{
			name:   "key-keyed list renamed entry",
			base:   `{"items":[{"key":"k1","v":true}]}`,
			next:   `{"items":[{"key":"k2","v":true}]}`,
			want:   []string{"renamed items[key=k1]: now items[key=k2]"},
			breaks: true,
		},
		{
			name:   "empty base array adopts next identity key",
			base:   `{"checks":[]}`,
			next:   `{"checks":[{"name":"tls","status":"pass"}]}`,
			want:   []string{"added checks[name=tls]"},
			breaks: false,
		},
		{
			name:   "duplicate identity key in base falls back to positional",
			base:   `[{"name":"dup","v":1},{"name":"dup","v":2}]`,
			next:   `[{"name":"dup","v":1},{"name":"dup","v":3}]`,
			want:   []string{"changed [1].v: 2 became 3"},
			breaks: true,
		},
		{
			name:   "non-string identity key falls back to positional",
			base:   `[{"id":1,"v":"x"}]`,
			next:   `[{"id":1,"v":"y"}]`,
			want:   []string{`changed [0].v: "x" became "y"`},
			breaks: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes, err := Compare([]byte(tc.base), []byte(tc.next))
			if err != nil {
				t.Fatalf("Compare error: %v", err)
			}
			var got []string
			breaks := false
			for _, c := range changes {
				got = append(got, c.String())
				breaks = breaks || c.Breaks()
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if breaks != tc.breaks {
				t.Errorf("breaks = %v, want %v (%v)", breaks, tc.breaks, got)
			}
		})
	}
}

func TestComparePositionalObjectArraysAndScalarsCoverage(t *testing.T) {
	cases := []struct {
		name   string
		base   string
		next   string
		want   []string
		breaks bool
	}{
		{
			name:   "unnamed objects added past end",
			base:   `[{"x":1}]`,
			next:   `[{"x":1},{"x":2}]`,
			want:   []string{"added [1]"},
			breaks: false,
		},
		{
			name:   "unnamed objects removed past end",
			base:   `[{"x":1},{"x":2}]`,
			next:   `[{"x":1}]`,
			want:   []string{"removed [1]"},
			breaks: true,
		},
		{
			name:   "scalar array with numbers bools and nulls appended",
			base:   `[1,true,null]`,
			next:   `[1,true,null,2]`,
			want:   []string{"added [2]"},
			breaks: false,
		},
		{
			name:   "scalar array duplicate removed",
			base:   `["a","a","b"]`,
			next:   `["a","b"]`,
			want:   []string{`removed ["a"]`},
			breaks: true,
		},
		{
			name:   "scalar array duplicate appended",
			base:   `["a","b"]`,
			next:   `["a","b","a"]`,
			want:   []string{`added ["a"]`},
			breaks: false,
		},
		{
			name:   "scalar type change in array",
			base:   `[1]`,
			next:   `["1"]`,
			want:   []string{"removed [1]", `added ["1"]`},
			breaks: true,
		},
		{
			name:   "nested object rename ignores key order",
			base:   `{"old":{"b":2,"a":1}}`,
			next:   `{"new":{"a":1,"b":2}}`,
			want:   []string{"renamed old: now new"},
			breaks: true,
		},
		{
			name:   "null becomes string",
			base:   `{"v":null}`,
			next:   `{"v":"set"}`,
			want:   []string{"retyped v: null became string"},
			breaks: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes, err := Compare([]byte(tc.base), []byte(tc.next))
			if err != nil {
				t.Fatalf("Compare error: %v", err)
			}
			var got []string
			breaks := false
			for _, c := range changes {
				got = append(got, c.String())
				breaks = breaks || c.Breaks()
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if breaks != tc.breaks {
				t.Errorf("breaks = %v, want %v (%v)", breaks, tc.breaks, got)
			}
		})
	}
}

func TestCompareMultiDocumentAndMalformedInputCoverage(t *testing.T) {
	t.Run("document count transitions", func(t *testing.T) {
		cases := []struct {
			name   string
			base   string
			next   string
			want   []string
			breaks bool
		}{
			{
				name:   "empty becomes one document",
				base:   "",
				next:   `{"a":1}`,
				want:   []string{"retyped (the whole answer): no document became one document"},
				breaks: true,
			},
			{
				name:   "empty becomes two documents",
				base:   "",
				next:   "{\"a\":1}\n{\"b\":2}\n",
				want:   []string{"retyped (the whole answer): no document became 2 documents"},
				breaks: true,
			},
			{
				name:   "two documents become empty",
				base:   "{\"a\":1}\n{\"b\":2}\n",
				next:   "",
				want:   []string{"removed [0]", "removed [1]"},
				breaks: true,
			},
			{
				name:   "two documents with second mutated",
				base:   "{\"a\":1}\n{\"b\":2}\n",
				next:   "{\"a\":1}\n{\"b\":3}\n",
				want:   []string{"changed [1].b: 2 became 3"},
				breaks: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				changes, err := Compare([]byte(tc.base), []byte(tc.next))
				if err != nil {
					t.Fatalf("Compare error: %v", err)
				}
				var got []string
				breaks := false
				for _, c := range changes {
					got = append(got, c.String())
					breaks = breaks || c.Breaks()
				}
				if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
					t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
				}
				if breaks != tc.breaks {
					t.Errorf("breaks = %v, want %v (%v)", breaks, tc.breaks, got)
				}
			})
		}
	})

	t.Run("malformed inputs fail", func(t *testing.T) {
		cases := []struct {
			name string
			base string
			next string
		}{
			{name: "trailing garbage in next", base: `{"a":1}`, next: `{"a":1} trailing`},
			{name: "trailing garbage in base", base: `{"a":1} trailing`, next: `{"a":1}`},
			{name: "nested duplicate key in base", base: `{"x":{"a":1,"a":2}}`, next: `{"x":{"a":1}}`},
			{name: "nested duplicate key in next", base: `{"x":{"a":1}}`, next: `{"x":{"a":1,"a":2}}`},
			{name: "truncated array in next", base: `[1,2]`, next: `[1,`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := Compare([]byte(tc.base), []byte(tc.next)); err == nil {
					t.Errorf("Compare(%q, %q) = nil error, want error", tc.base, tc.next)
				}
			})
		}
	})
}
