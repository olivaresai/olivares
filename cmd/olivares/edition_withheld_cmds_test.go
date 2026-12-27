// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// Every command the Community export withholds has, in a build without its file, no node: the
// root holds no command at its path, the help lists none, and every use (any arguments, any
// flags, help asked) is refused naming the edition that holds it, with the edition exit code
// and nothing on stdout. The refusal is read from a placement: paidCommands, or the route
// gate's answer to the command's route, or the row's edition and title. The test removes the
// builders, so the development tree asks what the export answers.
func TestEveryWithheldCommandRefusesNamingItsEdition(t *testing.T) {
	names := regexp.MustCompile(` (?:is|are) part of Olivares AI (Engineer|Business|Enterprise)\.$`)
	paidSentence := regexp.MustCompile(` (?:is|are) part of Olivares AI Business: ` + regexp.QuoteMeta(pricingURL) + `$`)
	saved := withheldCommandBuilders
	withheldCommandBuilders = map[string]func() *cobra.Command{}
	t.Cleanup(func() { withheldCommandBuilders = saved })

	visible := newRootCmd()
	for path, row := range withheldCommands {
		_, paid := paidCommands[path]
		sources := 0
		for _, named := range []bool{paid, row.route != "", row.title != ""} {
			if named {
				sources++
			}
		}
		if sources != 1 || (row.route != "") != (row.method != "") || (row.title != "") != (row.edition != "") {
			t.Errorf("%s: %+v, paidCommands=%v; want exactly one placement: paidCommands, a route, or an edition and a title", path, row, paid)
		}
		if c, _, err := visible.Find(strings.Fields(path)); err == nil && commandPathWithoutBinary(c) == path {
			t.Errorf("olivares %s: a build without its file holds a node for it; want none", path)
		}
		words := strings.Fields(path)
		for _, args := range [][]string{
			words,
			append(append([]string(nil), words...), "ls"),
			append(append([]string(nil), words...), "x", "--tenant", "t", "-o", "json"),
			append(append([]string(nil), words...), "--help"),
			append([]string{"help"}, words...),
			// Exit codes are a contract whatever the order of the flags: a flag the root does not
			// know, placed before the command word, stops the root before it reads that word.
			append(append([]string(nil), words...), "--tenant", "t"),
			append([]string{"--tenant", "t"}, words...),
			append(append([]string{"--server", "http://127.0.0.1:9", "--token", "t"}, words...), "ls"),
			append([]string{"-o", "json"}, words...),
		} {
			root := newRootCmd()
			var stdout bytes.Buffer
			root.SetArgs(args)
			root.SetOut(&stdout)
			root.SetErr(io.Discard)
			code, err := classifyOutcome(root.ExecuteC())
			sentence := names
			if paid {
				sentence = paidSentence
			}
			if code != exitcode.Edition || err == nil || !sentence.MatchString(err.Error()) || stdout.Len() != 0 {
				t.Errorf("olivares %s = exit %d, %v, stdout %q; want exit %d, the sentence naming the edition, nothing on stdout",
					strings.Join(args, " "), code, err, stdout.String(), exitcode.Edition)
			}
		}
	}
	// A command that is neither carried nor withheld keeps the root's own answers: the unknown
	// command, and the unknown flag before it.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"no-such-command"}, `unknown command "no-such-command"`},
		{[]string{"--tenant", "t", "no-such-command"}, "unknown flag: --tenant"},
	} {
		root := newRootCmd()
		root.SetArgs(tc.args)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		if code, err := classifyOutcome(root.ExecuteC()); code != exitcode.Usage || err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("olivares %s = exit %d, %v; want the usage refusal %q", strings.Join(tc.args, " "), code, err, tc.want)
		}
	}
}

// TestAWithheldCommandsHelpNamesTheEditionThatHoldsIt: asking for the help of a command the
// Community build withholds, or using it, answers the refusal, and that refusal names the edition
// that holds the command, never a generic licensed edition or the edition of its group.
func TestAWithheldCommandsHelpNamesTheEditionThatHoldsIt(t *testing.T) {
	saved := withheldCommandBuilders
	withheldCommandBuilders = map[string]func() *cobra.Command{}
	t.Cleanup(func() { withheldCommandBuilders = saved })
	for path, edition := range map[string]string{
		"skills":    "Engineer",
		"knowledge": "Engineer",
		"models":    "Engineer",
		"catalog":   "Business",
		"finops":    "Business",
		"groups":    "Business",
		// The policies of workstations are Business inside an Engineer command.
		"claude-policy":              "Engineer",
		"claude-policy apply":        "Engineer",
		"claude-policy publish":      "Business",
		"claude-policy artifact":     "Business",
		"claude-policy pull":         "Business",
		"claude-policy checkin":      "Business",
		"claude-policy distribution": "Business",
	} {
		words := strings.Fields(path)
		for _, args := range [][]string{append([]string{"help"}, words...), append(words[:len(words):len(words)], "--help"), append(words[:len(words):len(words)], "x")} {
			root := newRootCmd()
			root.SetArgs(args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			code, err := classifyOutcome(root.ExecuteC())
			if code != exitcode.Edition || err == nil || !strings.Contains(err.Error(), edition) ||
				strings.Contains(err.Error(), "licensed edition") {
				t.Errorf("olivares %s = exit %d, %v; want exit %d and a refusal naming Olivares AI %s",
					strings.Join(args, " "), code, err, exitcode.Edition, edition)
			}
		}
	}
}

// TestInvocationWordsReadsPastFlagsAsCobraFindDoes holds invocationWords to cobra's own reading of
// the command words, on the root this binary builds.
func TestInvocationWordsReadsPastFlagsAsCobraFindDoes(t *testing.T) {
	root := newRootCmd()
	for _, args := range [][]string{
		{"--tenant", "t", "agent", "ls"},
		{"-o", "json", "agent", "ls"},
		{"agent", "--tenant", "t", "ls"},
		{"--tenant=t", "agent"},
		{"--", "agent"},
		{"--tenant", "t"},
	} {
		got := strings.Join(invocationWords(args, root.Flags()), " ")
		found, _, err := root.Find(args)
		want := ""
		if err == nil && found != root {
			want = commandPathWithoutBinary(found)
		}
		if want != "" && !strings.HasPrefix(got, want) {
			t.Errorf("invocationWords(%q) = %q; cobra's Find resolves %q", args, got, want)
		}
		if want == "" && strings.HasPrefix(got, "agent") {
			t.Errorf("invocationWords(%q) = %q; cobra's Find resolves no command", args, got)
		}
	}
	// And the arguments read are the ones cobra executes.
	root.SetArgs([]string{"--tenant", "t", "finops"})
	if got := executedArgs(root); strings.Join(got, " ") != "--tenant t finops" {
		t.Fatalf("executedArgs = %q; want the arguments SetArgs gave the root", got)
	}
}
