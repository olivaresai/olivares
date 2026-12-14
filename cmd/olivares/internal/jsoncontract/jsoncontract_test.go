// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package jsoncontract

import (
	"strings"
	"testing"
)

// Each kind of change the -o json contract knows, on a doctor answer: added and reordered pass and are named;
// removed, renamed, retyped and a changed value break it.
func TestCompareNamesEachKindOfChange(t *testing.T) {
	const base = `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
		`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
		`"modes":["user","system"]}`
	cases := []struct {
		name, next string
		want       []string // the changes, as the report says them
		breaks     bool
	}{
		{"identical", base, nil, false},
		{"the same JSON written another way", `{"schema": "olivares.ai/doctor/v1", "overall": "unhealthy", "build": {"version": "dev", "commit": "none"},
			"checks": [{"name": "binary", "status": "pass", "required": true}, {"name": "data-directory", "status": "fail", "required": true}],
			"modes": ["user", "system"]}`, nil, false},
		{"an added check", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"selinux-confinement","status":"not_applicable","required":false},` +
			`{"name":"data-directory","status":"fail","required":true}],"modes":["user","system"]}`,
			[]string{"added checks[name=selinux-confinement]"}, false},
		{"an added field", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none","date":"unknown"},` +
			`"checks":[{"name":"binary","status":"pass","required":true,"remediation":"none"},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"added build.date", "added checks[name=binary].remediation"}, false},
		{"an added value of a list", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["user","system","container"]}`,
			[]string{`added modes["container"]`}, false},
		// An order no script reads (an object's keys, a list selected by name) may change; the order of a list of
		// values is read by position and may not.
		{"reordered keys and checks", `{"overall":"unhealthy","schema":"olivares.ai/doctor/v1","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"data-directory","status":"fail","required":true},{"name":"binary","status":"pass","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"reordered (the whole answer): keys schema,overall,build,checks,modes now overall,schema,build,checks,modes",
				"reordered checks: names binary,data-directory now data-directory,binary"}, false},
		{"a reordered list of values", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["system","user"]}`,
			[]string{`changed modes: order "user","system" became "system","user"`}, true},
		{"a value added before the others", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["container","user","system"]}`,
			[]string{`added modes["container"]`, `changed modes: order "user","system" became "container","user","system"`}, true},
		// The names the base gives its entries hold in the new list: one name twice is two answers where a script
		// selecting by name had one, in either order; an entry without a name cannot be selected.
		{"a check named twice, the second appended", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true},` +
			`{"name":"binary","status":"fail","required":true}],"modes":["user","system"]}`,
			[]string{"changed checks: name=binary twice"}, true},
		{"a check named twice, the second first", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"fail","required":true},{"name":"binary","status":"pass","required":true},` +
			`{"name":"data-directory","status":"fail","required":true}],"modes":["user","system"]}`,
			[]string{"changed checks: name=binary twice", `changed checks[name=binary].status: "pass" became "fail"`}, true},
		{"an added check without a name", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true},` +
			`{"status":"pass","required":false}],"modes":["user","system"]}`,
			[]string{"removed checks[2].name"}, true},
		{"a removed field", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"removed build.commit"}, true},
		{"a removed check", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true}],"modes":["user","system"]}`,
			[]string{"removed checks[name=data-directory]"}, true},
		{"a removed value of a list", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],"modes":["user"]}`,
			[]string{`removed modes["system"]`}, true},
		{"a renamed field", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","revision":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"renamed build.commit: now build.revision"}, true},
		{"a renamed check", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-dir","status":"fail","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"renamed checks[name=data-directory]: now checks[name=data-dir]"}, true},
		{"a retyped field", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":"yes"},{"name":"data-directory","status":"fail","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{"retyped checks[name=binary].required: bool became string"}, true},
		{"a retyped list", `{"schema":"olivares.ai/doctor/v1","overall":"unhealthy","build":{"version":"dev","commit":"none"},` +
			`"checks":{"binary":"pass","data-directory":"fail"},"modes":["user","system"]}`,
			[]string{"retyped checks: array became object"}, true},
		{"a changed value", `{"schema":"olivares.ai/doctor/v1","overall":"healthy","build":{"version":"dev","commit":"none"},` +
			`"checks":[{"name":"binary","status":"pass","required":true},{"name":"data-directory","status":"pass","required":true}],` +
			`"modes":["user","system"]}`,
			[]string{`changed overall: "unhealthy" became "healthy"`, `changed checks[name=data-directory].status: "fail" became "pass"`}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes, err := Compare([]byte(base+"\n"), []byte(tc.next+"\n"))
			if err != nil {
				t.Fatal(err)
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
				t.Errorf("breaks the contract = %v, want %v (%v)", breaks, tc.breaks, got)
			}
		})
	}
}

// Output that is not JSON can only be the same bytes: when it differs, nothing can be said about its contract.
func TestCompareRefusesOutputThatIsNotJSON(t *testing.T) {
	if changes, err := Compare([]byte("not json\n"), []byte("not json\n")); err != nil || changes != nil {
		t.Fatalf("the same bytes: %v %v", changes, err)
	}
	for _, pair := range [][2]string{{`{"a":1}`, `{"a":1`}, {`{"a":1`, `{"a":1}`}, {`{"a":1,"a":2}`, `{"a":1}`}} {
		if _, err := Compare([]byte(pair[0]), []byte(pair[1])); err == nil {
			t.Errorf("%q against %q: no error", pair[0], pair[1])
		}
	}
}

// What a script reads whole stays whole: one document is read as one value, so one that becomes none or several
// breaks; documents a command already answered one per line are a list by position; a top-level list of values keeps
// its order, and a top-level list of named entries may change it.
func TestCompareHoldsTheShapeOfTheWholeAnswer(t *testing.T) {
	cases := []struct {
		name, base, next string
		want             string
		breaks           bool
	}{
		{"one document becomes two", `{"a":1}` + "\n", `{"a":1}` + "\n" + `{"b":2}` + "\n",
			"retyped (the whole answer): one document became 2 documents", true},
		{"one document becomes none", `{"a":1}` + "\n", "",
			"retyped (the whole answer): one document became no document", true},
		{"two documents become three", `{"a":1}` + "\n" + `{"b":2}` + "\n", `{"a":1}` + "\n" + `{"b":2}` + "\n" + `{"c":3}` + "\n",
			"added [2]", false},
		{"two documents become one", `{"a":1}` + "\n" + `{"b":2}` + "\n", `{"a":1}` + "\n", "removed [1]", true},
		{"a top-level list of values reordered", `["a","b"]`, `["b","a"]`,
			`changed (the whole answer): order "a","b" became "b","a"`, true},
		{"a top-level list of named entries reordered", `[{"name":"a"},{"name":"b"}]`, `[{"name":"b"},{"name":"a"}]`,
			"reordered (the whole answer): names a,b now b,a", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes, err := Compare([]byte(tc.base), []byte(tc.next))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			breaks := false
			for _, c := range changes {
				got = append(got, c.String())
				breaks = breaks || c.Breaks()
			}
			if strings.Join(got, "\n") != tc.want || breaks != tc.breaks {
				t.Errorf("changes %q (breaks %v), want %q (breaks %v)", got, breaks, tc.want, tc.breaks)
			}
		})
	}
}
