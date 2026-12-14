// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// groupStubAnnotation marks a command GROUP whose RunE this file installed. The
// RunE is not a verb an operator invokes — it exists only because cobra refuses
// to validate the arguments of a command it considers non-runnable (see
// enforceSubcommandContract). The annotation lets the help renderer keep the
// group's usage block exactly as it was before that RunE existed.
const groupStubAnnotation = "olivares.ai/group-stub"

// enforceSubcommandContract makes the exit-code contract printed in the root
// help (`2  usage error (unknown flag or bad arguments)`) true for the WHOLE
// command tree, in one traversal, instead of command by command.
//
// WHY A TRAVERSAL AND NOT A FLAG ON EACH GROUP. Two independent cobra
// behaviors conspire to turn `olivares <group> <typo>` into a silent success,
// and neither is reachable by configuring the group:
//
//  1. cobra command.go:955 — `if !c.Runnable() { return flag.ErrHelp }` runs
//     BEFORE `ValidateArgs` at :968. A group has no RunE, so it is not
//     runnable, so its `Args` validator is never consulted. Setting
//     `cobra.NoArgs` on a group is therefore INERT — this tree proves it: `mcp`
//     and `mcp pins` both carried an `Args` validator and both still exited 0.
//  2. cobra command.go:1151 — `ExecuteC` treats that `flag.ErrHelp` as "the
//     user asked for help": it prints the help text to STDOUT and returns a
//     NIL error. The process exits 0.
//
// The only cobra-supported way to reach argument validation on a group is to
// make the group runnable. So the traversal installs a RunE that prints the
// group's help (preserving what `olivares agent` alone has always done) and an
// `Args` validator that rejects a leftover positional argument as a usage
// error. cobra's `Find` (command.go:775) only applies its built-in `legacyArgs`
// check when `Args` is nil, and `legacyArgs` (args.go:35) only rejects unknown
// commands at the ROOT — which is why, before this, the root was the one place
// that noticed a typo at all.
//
// The traversal also classifies every OTHER command's argument-validation
// failure as exit 2. A leaf like `olivares version zzqq` already produced the
// right message ("unknown command ... for ..."), but `exitcode.From` found no
// code attached and defaulted to 1, so a script could not tell a typo from a
// real failure.
//
// It must walk the tree rather than consult a list of command names: a list
// goes stale the moment someone adds a command, and the defect would come back
// silently. TestSubcommandContract walks the same tree and fails if any node
// escapes.
func enforceSubcommandContract(root *cobra.Command) {
	// cobra adds `help` inside ExecuteC, i.e. after this constructor returns.
	// Materialize it here so it receives the same contract as everything else
	// AND so the tests walk the same tree the binary actually runs. Both cobra
	// initialisers are no-ops when the command already exists (command.go:1268,
	// completions.go:750), and this tree registers its own `completion`.
	root.InitDefaultHelpCmd()

	// Capture cobra's stock help renderer BEFORE overriding it; the value it
	// returns takes the command as a parameter, so it works for every node.
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		// cobra reaches this renderer for a group whose arguments it never
		// validated (unknownSubcommandAfterHelp explains why). When that
		// group's own validator refuses what the caller typed, the invocation
		// is a usage error, so render NOTHING: stdout stays empty and the
		// `Error:` line classifyOutcome prints is the whole answer — byte for
		// byte what `olivares <group> <typo>` produces without `--help`.
		// Same predicate, same verdict, in the two places that must agree.
		if unknownSubcommandAfterHelp(c) != nil {
			return
		}
		nameThisContainer(c)
		// cobra prints the `<path> [flags]` usage line only for a runnable
		// command (command.go:2058). A group stub is runnable only as an
		// implementation detail of argument validation, so hide that line —
		// otherwise every group's help would grow a line advertising an
		// invocation that does nothing but print this same help.
		if isGroupStub(c) {
			saved := c.RunE
			c.RunE = nil
			defer func() { c.RunE = saved }()
		}
		defaultHelp(c, args)
	})

	walkCommands(root, func(cmd *cobra.Command) {
		answerListToLs(cmd)
		switch {
		case cmd.Name() == "help" && cmd.HasParent() && cmd.Parent() == root:
			adoptHelpCommand(cmd)
		case cmd.HasSubCommands() && !cmd.Runnable():
			makeGroupStub(cmd)
		default:
			// Leaves, and the genuinely runnable parents (`quickstart`), keep
			// their own validator; only its exit classification changes.
			cmd.Args = usageCodedArgs(cmd.Args)
		}
	})
}

// answerListToLs makes every `ls` command answer to `list`, and every `get` to `show`, so one
// listing and one reading habit works in every group (`session list` always did, `modules list` did
// not). It is done here, once, not by hand on each constructor, so a new `ls` or `get` is covered
// without its author knowing the rule. A sibling that already answers to the verb, by name or alias,
// keeps it.
func answerListToLs(cmd *cobra.Command) {
	verb := map[string]string{"ls": "list", "get": "show"}[cmd.Name()]
	if verb == "" || !cmd.HasParent() || slices.Contains(cmd.Aliases, verb) {
		return
	}
	for _, sibling := range cmd.Parent().Commands() {
		if sibling.Name() == verb || slices.Contains(sibling.Aliases, verb) {
			return
		}
	}
	cmd.Aliases = append(cmd.Aliases, verb)
}

// walkCommands applies fn to cmd and every command beneath it.
func walkCommands(cmd *cobra.Command, fn func(*cobra.Command)) {
	fn(cmd)
	for _, child := range cmd.Commands() {
		walkCommands(child, fn)
	}
}

// isGroupStub reports whether cmd's RunE was installed by makeGroupStub.
func isGroupStub(cmd *cobra.Command) bool {
	return cmd != nil && cmd.Annotations[groupStubAnnotation] == "true"
}

// unknownSubcommandAfterHelp reports what a GROUP's own argument validator says
// about the positional arguments cobra already parsed, in the two cases where
// cobra answers the caller BEFORE it ever consults that validator:
//
//  1. cobra command.go:934-936 — `if helpVal { return flag.ErrHelp }`, which
//     ExecuteC (:1152-1154) turns into "render the help text, return a NIL
//     error". So `olivares <group> <typo> --help` printed the group's help on
//     STDOUT and exited 0, while the same typo without `--help` exits 2. The
//     same mistake, two answers, and the 0 is the one `set -e` believes.
//  2. cobra command.go:939-953 — `if versionVal { print the version template;
//     return nil }`. `--version` exists only where Version is set
//     (InitDefaultVersionFlag, command.go:1238-1241), i.e. the root alone, so
//     this arm is `olivares <typo> --version`.
//
// Both precede `ValidateArgs` at :963-970, which is the whole defect; it is not
// specific to `--help`. The third short-circuit cobra has at :955-957
// (`!c.Runnable()`) cannot be reached here, because makeGroupStub is what made
// every group runnable in the first place.
//
// SCOPE IS THE GROUPS, DELIBERATELY — the ones makeGroupStub marked, the root
// included. Re-asking an arbitrary LEAF's validator after help would break the
// reason help exists: `olivares connector init --help` is how an operator finds
// out that `connector init` takes a name, and that leaf's `Args` is
// `cobra.ExactArgs(1)`, which refuses the empty list. Help for a command whose
// operands you have not supplied yet is correct, not a usage error. A leaf-help
// contract is separate work and is not decided here.
//
// It reimplements no grammar. The positional list is `cmd.Flags().Args()` —
// literally the value execute() passes to ValidateArgs at :963-968, produced by
// pflag's own parse, so there is no argv split to drift and `--` keeps working
// (pflag stops there, the help flag is never set, and that line is already a
// plain usage error today). The verdict is cobra's own exported ValidateArgs,
// so the refusal is the identical sentence — suggestion block included — that
// the form without `--help` produces.
func unknownSubcommandAfterHelp(cmd *cobra.Command) error {
	// A nil command (no command ran) cannot be re-asked about its flags.
	if cmd == nil {
		return nil
	}
	if !cmd.DisableFlagParsing && askedForHelpOrVersion(cmd) {
		if path := withheldUse(cmd, cmd.Flags().Args()); path != "" {
			return withheldCommandRefusal(path)
		}
	}
	// DisableFlagParsing means cobra never parsed, so Flags().Args() is empty
	// while the real arguments are the ones it substitutes at :963-966. No
	// group sets it today; the guard says which list this predicate may read,
	// rather than leaving the answer to a value that was never populated.
	if !isGroupStub(cmd) || cmd.DisableFlagParsing {
		return nil
	}
	if !askedForHelpOrVersion(cmd) {
		return nil
	}
	return cmd.ValidateArgs(cmd.Flags().Args())
}

// askedForHelpOrVersion reports whether the PARSED flags are the ones cobra
// answers before validating. Reading the parsed flag rather than argv is what
// makes `-h`, `--help`, `--help=true` and any position on the command line the
// same question.
func askedForHelpOrVersion(cmd *cobra.Command) bool {
	if help, err := cmd.Flags().GetBool("help"); err == nil && help {
		return true
	}
	if cmd.Version == "" {
		return false
	}
	version, err := cmd.Flags().GetBool("version")
	return err == nil && version
}

// makeGroupStub turns a command group into something cobra will validate.
func makeGroupStub(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[groupStubAnnotation] = "true"
	cmd.Args = usageCodedArgs(rejectUnknownSubcommand)
	cmd.RunE = func(c *cobra.Command, _ []string) error {
		// Reached only with zero positional arguments — `olivares agent` on its
		// own. Help on stdout, exit 0: unchanged from before this contract.
		// `olivares` alone is the exception: it shows this installation's state
		// and the next step; `olivares --help` is the full help.
		if !c.HasParent() {
			return runRootStatus(c)
		}
		return c.Help()
	}
}

// adoptHelpCommand replaces the Run of cobra's built-in `help` command with a
// RunE, so that `olivares help <not-a-command>` reports a usage error instead
// of printing "Unknown help topic" and exiting 0. cobra's version cannot do
// this: it is a `Run`, which has no way to return an error (command.go:1269).
//
// It also cannot detect the unknown topic the way cobra's version did. cobra
// relied on Find returning an error, and Find only produces one through
// legacyArgs, which it skips now that the root carries an Args validator
// (command.go:775). So resolve the topic and check what Find could NOT consume:
// a leftover positional means the topic named a command that does not exist, at
// whatever depth. Leftover flags are ignored, as cobra's help always did.
func adoptHelpCommand(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["changes_data"] = "read"
	cmd.Run = nil
	cmd.Args = usageCodedArgs(nil)
	if strings.TrimSpace(cmd.Example) == "" {
		cmd.Example = "  olivares help\n  olivares help agent session create"
	}
	cmd.RunE = func(c *cobra.Command, args []string) error {
		target, rest, err := c.Root().Find(args)
		unresolved := ""
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") {
				unresolved = a
				break
			}
		}
		if target == nil || err != nil || unresolved != "" {
			at := c.Root()
			if target != nil {
				at = target
			}
			var positional []string
			for _, a := range rest {
				if !strings.HasPrefix(a, "-") {
					positional = append(positional, a)
				}
			}
			if path := withheldUse(at, positional); path != "" {
				return withheldCommandRefusal(path)
			}
			return exitcode.New(exitcode.Usage, fmt.Errorf(
				"unknown help topic %q for %q%s",
				strings.Join(args, " "), at.CommandPath(),
				suggestionBlock(at, []string{unresolved})))
		}
		target.InitDefaultHelpFlag()
		target.InitDefaultVersionFlag()
		return target.Help()
	}
}

// rejectUnknownSubcommand refuses any positional argument reaching a group. The
// wording matches cobra's own so the message is identical to the one the root
// has always produced for an unknown top-level command.
func rejectUnknownSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	// A command this build withholds has no node: its use is answered here with its refusal.
	if path := withheldUse(cmd, args); path != "" {
		return withheldCommandRefusal(path)
	}
	return fmt.Errorf("unknown command %q for %q%s",
		args[0], cmd.CommandPath(), suggestionBlock(cmd, args))
}

// usageCodedArgs wraps a positional-argument validator so that whatever it
// rejects exits 2 (usage) rather than 1 (generic). A validator that already
// classified its error keeps that classification.
//
// A nil inner validator becomes cobra.ArbitraryArgs, which is exactly what
// cobra's ValidateArgs substitutes for a nil Args (command.go:1172) — so
// installing this wrapper never tightens what a command accepts. It does move
// the check: with Args non-nil, cobra's Find stops applying legacyArgs, whose
// only effect for a non-root command was to return nil anyway (args.go:30-38).
func usageCodedArgs(inner cobra.PositionalArgs) cobra.PositionalArgs {
	if inner == nil {
		inner = cobra.ArbitraryArgs
	}
	return func(cmd *cobra.Command, args []string) error {
		err := inner(cmd, args)
		if err == nil {
			return nil
		}
		if exitcode.From(err) != exitcode.Err {
			return err
		}
		return exitcode.New(exitcode.Usage, err)
	}
}

// suggestionBlock renders cobra's "Did you mean this?" hint. cobra keeps its
// own renderer unexported (findSuggestions, command.go:781); this reproduces it
// from the exported SuggestionsFor, honoring the same two knobs.
func suggestionBlock(cmd *cobra.Command, args []string) string {
	if cmd.DisableSuggestions || len(args) == 0 {
		return ""
	}
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2
	}
	suggestions := cmd.SuggestionsFor(args[0])
	if len(suggestions) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\nDid you mean this?\n")
	for _, s := range suggestions {
		fmt.Fprintf(&sb, "\t%v\n", s)
	}
	return sb.String()
}
