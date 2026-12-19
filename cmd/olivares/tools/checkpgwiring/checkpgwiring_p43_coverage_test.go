// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"reflect"
	"testing"
)

func p43WordValues(cmds [][]shellWord) [][]string {
	out := make([][]string, len(cmds))
	for i, cmd := range cmds {
		vals := make([]string, len(cmd))
		for j, w := range cmd {
			vals[j] = w.value
		}
		out[i] = vals
	}
	return out
}

func TestSplitShellQuotingEscapesAndContinuationsP43(t *testing.T) {
	t.Parallel()
	env := map[string]string{"TARGET": "test:race-hot:modules", "BIN": "task"}

	body := "\\task \\\n  \"$TARGET\" '$TARGET' # trailing comment\n{{.GO_CMD}} test ./foo#bar"
	cmds := splitShell(body, env)
	wantVals := [][]string{
		{"task", "test:race-hot:modules", "$TARGET"},
		{"{{.GO_CMD}}", "test", "./foo#bar"},
	}
	if got := p43WordValues(cmds); !reflect.DeepEqual(got, wantVals) {
		t.Fatalf("splitShell values = %#v, want %#v", got, wantVals)
	}
	if !cmds[0][0].ok || !cmds[0][1].ok || !cmds[0][2].ok {
		t.Fatalf("expected first command words to be resolved: %+v", cmds[0])
	}
	if cmds[1][0].ok {
		t.Fatalf("expected go-task template word to be unresolved: %+v", cmds[1][0])
	}
	if !cmds[1][2].ok {
		t.Fatalf("expected mid-word # token to remain resolved: %+v", cmds[1][2])
	}
}

func TestSplitShellRedirectionsArraysAndFunctionsP43(t *testing.T) {
	t.Parallel()
	body := `
HOT_GLOBS=( "a*_test.go" "b*_test.go" )
EXTRA+=( c )
skip_match() {
  echo hello >/dev/null 2>&1
  mapfile -t M < <(printf 'x\n')
  OUT=$(echo sub)
}
`
	cmds := splitShell(body, nil)
	if len(cmds) < 6 {
		t.Fatalf("expected at least 6 commands, got %d: %#v", len(cmds), p43WordValues(cmds))
	}
	if cmds[0][0].value != `HOT_GLOBS=( "a*_test.go" "b*_test.go" )` || !cmds[0][0].ok {
		t.Fatalf("array assignment word = %+v", cmds[0][0])
	}
	if cmds[1][0].value != `EXTRA+=( c )` || !cmds[1][0].ok {
		t.Fatalf("append array assignment word = %+v", cmds[1][0])
	}
	if cmds[2][0].value != "skip_match()" {
		t.Fatalf("function definition head = %+v, want skip_match()", cmds[2][0])
	}
	if got := p43WordValues([][]shellWord{cmds[3]})[0]; !reflect.DeepEqual(got, []string{"echo", "hello"}) {
		t.Fatalf("redirections leaked into argv: %#v", got)
	}
	if got := p43WordValues([][]shellWord{cmds[4]})[0]; !reflect.DeepEqual(got, []string{"mapfile", "-t", "M"}) {
		t.Fatalf("process substitution leaked into argv: %#v", got)
	}
	if cmds[5][0].ok {
		t.Fatalf("expected command substitution assignment to be unresolved: %+v", cmds[5][0])
	}
}

func TestSpanParensNestedAndQuotedP43(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		input string
		open  int
		want  int
	}{
		{name: "simple", input: "(abc)def", open: 0, want: 5},
		{name: "nested", input: "x(a(b)c)y", open: 1, want: 8},
		{name: "single_quoted_close", input: "(a ')' b)z", open: 0, want: 9},
		{name: "double_quoted_escaped", input: `(a "\")" b)z`, open: 0, want: 11},
		{name: "unbalanced_to_end", input: "(a (b) c", open: 0, want: 8},
	}
	for _, tc := range cases {
		got := spanParens([]rune(tc.input), tc.open)
		if got != tc.want {
			t.Errorf("%s: spanParens(%q, %d) = %d, want %d", tc.name, tc.input, tc.open, got, tc.want)
		}
	}
}

func TestIsAssignPrefixAndAllDigitsP43(t *testing.T) {
	t.Parallel()
	assignCases := []struct {
		in   string
		want bool
	}{
		{"FOO=", true},
		{"FOO+=", true},
		{"_bar_2=", true},
		{"A0+=", true},
		{"", false},
		{"=", false},
		{"+=", false},
		{"FOO", false},
		{"1FOO=", false},
		{"FOO-BAR=", false},
	}
	for _, tc := range assignCases {
		if got := isAssignPrefix(tc.in); got != tc.want {
			t.Errorf("isAssignPrefix(%q) = %t, want %t", tc.in, got, tc.want)
		}
	}

	digitCases := []struct {
		in   string
		want bool
	}{
		{"0", true},
		{"2", true},
		{"12345", true},
		{"", false},
		{"-1", false},
		{"2a", false},
	}
	for _, tc := range digitCases {
		if got := allDigits(tc.in); got != tc.want {
			t.Errorf("allDigits(%q) = %t, want %t", tc.in, got, tc.want)
		}
	}
}

func TestCommandSubstitutionsAndExpandP43(t *testing.T) {
	t.Parallel()
	script := "# comment with `ignored` and $(ignored)\n" +
		"A=$(echo $(date))\n" +
		"B=`uname -s`\n" +
		"C=$((1 + 2))\n" +
		"D=\\$(escaped) \\`also_escaped\\`\n"
	subs := commandSubstitutions(script)
	wantSubs := []string{"echo $(date)", "uname -s"}
	if !reflect.DeepEqual(subs, wantSubs) {
		t.Fatalf("commandSubstitutions = %#v, want %#v", subs, wantSubs)
	}

	env := map[string]string{"FOO": "bar", "X_1": "42"}
	expandCases := []struct {
		in     string
		wantV  string
		wantOK bool
		wantN  int
	}{
		{"$FOO/rest", "bar", true, 4},
		{"${X_1}tail", "42", true, 6},
		{"$MISSING", "", false, 8},
		{"${MISSING}", "", false, 10},
		{"${{ github.sha }}", "", false, 2},
		{"${UNTERMINATED", "", false, 14},
		{"$ ", "", true, 0},
		{"plain", "", true, 0},
	}
	for _, tc := range expandCases {
		v, ok, n := expand([]rune(tc.in), env)
		if v != tc.wantV || ok != tc.wantOK || n != tc.wantN {
			t.Errorf("expand(%q) = (%q, %t, %d), want (%q, %t, %d)", tc.in, v, ok, n, tc.wantV, tc.wantOK, tc.wantN)
		}
	}
}
