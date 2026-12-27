// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"reflect"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// The commands of capabilities placed above Community whose files the Community export
// withholds (ci/edition-paths.tsv places them): the file that
// defines a command registers its builder in its init, and a build without the file holds no
// node for it. Its use is answered by the group it would sit in (rejectUnknownSubcommand, the
// root's flag errors, help): the edition refusal with the edition exit code, and no request.
//
// The refusal is read from a placement that already exists, never retyped: a command of
// paidCommands answers in the words installEditionAnswers gives every paid command's
// refusal; any other names one route of its capability, and answers the engine's
// own refusal of that route below its edition. Where the route gate places no route of the
// capability, the row names the edition and the capability's title, in the gate's sentence.

// withheldCommand is one row: a route, or an edition and a title, or neither for a command
// of paidCommands.
type withheldCommandRow struct{ method, route, edition, title string }

// withheldCommands are the withheld commands by path.
var withheldCommands = map[string]withheldCommandRow{
	// The route gate places each module's namespace.
	"eventing": {method: "POST", route: "/v1/m/eventing"},
	"skills":   {method: "POST", route: "/v1/m/skills"},
	// Local groups, the group list (Business): the route gate places no route of it.
	"groups": {edition: license.EditionBusiness, title: "Groups of people"},
	// T10: network folders (Engineer); the route gate places creating and changing them.
	"netfolder": {method: "POST", route: "/v1/m/sessions/network-folders"},
	// The model stack, voice and the managed policy files.
	"models":          {method: "POST", route: "/v1/m/models"},
	"inference-proxy": {method: "POST", route: "/v1/m/inferenceproxy"},
	"finops":          {},
	"ask":             {edition: license.EditionEngineer, title: "Ask Olivares"},
	"voice":           {method: "POST", route: "/v1/m/voice"},
	"claude-policy":   {method: "POST", route: "/v1/m/claude-policy"},
	"codex":           {method: "POST", route: "/v1/m/claude-policy"},
	"grok":            {method: "POST", route: "/v1/m/claude-policy"},
	// The policies of an organization's workstations are Business: publishing one, the signed file
	// a workstation pulls, its check-in and the drift view.
	"claude-policy publish":      {method: "POST", route: "/v1/m/claude-policy/{surface}/publish"},
	"claude-policy artifact":     {method: "POST", route: "/v1/m/claude-policy/{surface}/publish"},
	"claude-policy pull":         {method: "POST", route: "/v1/m/claude-policy/{surface}/publish"},
	"claude-policy checkin":      {method: "POST", route: "/v1/m/claude-policy/{surface}/checkin"},
	"claude-policy distribution": {method: "POST", route: "/v1/m/claude-policy/{surface}/publish"},
	// Governed data and the builders' tools, the wiki skill among them.
	"knowledge":    {method: "POST", route: "/v1/m/knowledge"},
	"sourcescope":  {method: "POST", route: "/v1/m/sourcescope"},
	"catalog":      {method: "POST", route: "/v1/m/catalog"},
	"wiki":         {method: "POST", route: "/v1/m/skills"},
	"capabilities": {method: "POST", route: "/v1/m/capabilities"},
	"evals":        {method: "POST", route: "/v1/m/evals"},
	"sandbox":      {method: "POST", route: "/v1/m/sandbox"},
	// Health, notifications, usage, inventory and the access map: the route gate places each module's namespace.
	"health":    {method: "POST", route: "/v1/m/health"},
	"notify":    {method: "POST", route: "/v1/m/notify"},
	"adoption":  {method: "POST", route: "/v1/m/adoption"},
	"accessmap": {method: "POST", route: "/v1/m/accessmap"},
	"inventory": {method: "POST", route: "/v1/m/inventory"},
	// Reports, on demand, scheduled and branded. The route gate places no route of it.
	"reporting": {edition: license.EditionBusiness, title: "Reports"},
	// The session communication plane; the route gate places its sends.
	"message": {method: "POST", route: "/v1/m/sessions/messages"},
	// The usage across sessions; the route gate places its read at Engineer.
	"session usage": {method: "GET", route: "/v1/m/sessions/usage"},
	// Recurring session schedules (K3); the route gate places writes at Engineer.
	"session schedule": {method: "POST", route: "/v1/m/sessions/schedules"},
	// Session and proactive mission templates; the route gate places writes at Engineer.
	"session template": {method: "POST", route: "/v1/m/sessions/templates"},
	// Bidirectional external thread bridges (K3 + R18/R19); the route gate places writes at Engineer.
	"session bridge": {method: "POST", route: "/v1/m/sessions/bridges"},
	// Recording, deployment and the red team: paidCommands names each.
	"recording": {},
	"deploy":    {},
	"redteam":   {},
	// The threat-intelligence feed and the edge collector: paidCommands names each.
	"threatintel": {},
	// The security group's publisher side: the PSIRT advisory producer, the rule-pack channel
	// and the drill of the pipeline. Their files are placed Engineer (ci/edition-paths.tsv);
	// `security check`, the self-check, is in every edition.
	"security advisories": {edition: license.EditionEngineer, title: "Security advisory publishing"},
	"security rulepack":   {edition: license.EditionEngineer, title: "Security rule-pack publishing"},
	"security drill":      {edition: license.EditionEngineer, title: "The security advisory drill"},
	// Work items and their protocol bindings are Engineer; the route gate
	// places the work items' writes.
	"work": {method: "POST", route: "/v1/m/sessions/work-items"},
	// Security findings are Engineer; the route gate places the security module.
	"findings": {method: "POST", route: "/v1/m/security"},
	// The MCP servers the administrators manage for sessions are Engineer, and
	// R26: tool pinning is Business (paidCommands names it).
	"mcp":      {method: "POST", route: "/v1/console/mcp-gateway"},
	"mcp pins": {},
	// Retention and the compliance frameworks are Business; the module's
	// placement names no title the route gate could read.
	"compliance": {edition: license.EditionBusiness, title: "Compliance Packs"},
	"collector":  {},
	// The way back from a published Cedar policy that refuses everyone: custom policies are
	// Business; the route gate places no route of turning one off.
	"admin policy": {edition: license.EditionBusiness, title: "Custom policy authoring"},
	// The audit observe promotion report: paidCommands places it Business, beside the audit
	// evidence; no placement names it, so it stays in the higher edition.
	"audit observe-report": {},
	// Local traces and the ingestion health are Engineer. The group stays in every
	// edition for the proof of origin of the running binary (V9, `observability attestation`,
	// an open route of core/api/edition_routes.go).
	"observability ingestion-health": {method: "POST", route: "/v1/m/observability"},
	"observability traces":           {method: "POST", route: "/v1/m/observability"},
	// Governed retrieval setup configures the Engineer knowledge plane.
	"quickstart governed-rag": {method: "POST", route: "/v1/m/knowledge"},
}

// withheldCommandBuilders holds the builder of each withheld command the tree carries.
var withheldCommandBuilders = map[string]func() *cobra.Command{}

// withheldFlaggedBuilders holds the builder of each withheld subcommand that reads the
// connection flags its group declares (authClientFlags.addPersistent on the group).
var withheldFlaggedBuilders = map[string]func(*authClientFlags) *cobra.Command{}

// withheldFlaggedCommand builds the subcommand at path on its group's flags where the tree
// carries its file; nil where it does not, so the group holds no node for it.
func withheldFlaggedCommand(path string, flags *authClientFlags) *cobra.Command {
	if withheldCommandBuilders[path] == nil || withheldFlaggedBuilders[path] == nil {
		return nil
	}
	return withheldFlaggedBuilders[path](flags)
}

// commandInThisBuild says whether this build runs the command at path: a command that is
// not withheld always runs, a withheld one only where the tree carries its file. A surface
// that offers a command to run (the main menu) offers only these.
func commandInThisBuild(path string) bool {
	if _, listed := withheldCommands[path]; !listed {
		return true
	}
	return withheldCommandBuilders[path] != nil
}

// withheldCommand builds the command at path where the tree carries its file; nil where it
// does not, so the build holds no node for it (addCommands leaves it out).
func withheldCommand(path string) *cobra.Command {
	if build := withheldCommandBuilders[path]; build != nil {
		return build()
	}
	return nil
}

// addCommands adds to parent every command this build carries: a withheld command whose file
// the build does not hold is nil and is left out.
func addCommands(parent *cobra.Command, cmds ...*cobra.Command) {
	for _, c := range cmds {
		if c != nil {
			parent.AddCommand(c)
		}
	}
}

// withheldUse is the withheld command that args name under cmd in a build without its file,
// or "": the longest run of args that, after cmd's own path, is a row of withheldCommands.
// args are positional arguments only, as cobra hands them to a validator.
func withheldUse(cmd *cobra.Command, args []string) string {
	base := commandPathWithoutBinary(cmd)
	for n := len(args); n > 0; n-- {
		path := strings.TrimSpace(base + " " + strings.Join(args[:n], " "))
		if _, listed := withheldCommands[path]; listed && withheldCommandBuilders[path] == nil {
			return path
		}
	}
	return ""
}

// withheldUseOfInvocation is the withheld command the invocation names when a flag error
// stops the root before any command is resolved («olivares --tenant t finops»): the
// command words are read from the arguments cobra executes, past their flags, as cobra's
// own Find reads them. Exit codes are a contract: the refusal answers whatever the order of
// the flags, as the stand-in command did.
func withheldUseOfInvocation(root *cobra.Command) string {
	return withheldUse(root, invocationWords(executedArgs(root), root.Flags()))
}

// executedArgs are the arguments cobra executes for root: those SetArgs gave it, else the
// process's own (cobra's rule in ExecuteC, command.go:1102-1107). cobra keeps the former in
// an unexported field, which is read here and never written; a cobra that renames it fails
// TestEveryWithheldCommandRefusesNamingItsEdition's flag-first cases.
func executedArgs(root *cobra.Command) []string {
	if f := reflect.ValueOf(root).Elem().FieldByName("args"); f.IsValid() && f.Kind() == reflect.Slice && !f.IsNil() {
		out := make([]string, f.Len())
		for i := range out {
			out[i] = f.Index(i).String()
		}
		return out
	}
	return os.Args[1:]
}

// invocationWords are the command words of args with their flags removed, by the rule cobra's
// Find applies (stripFlags, command.go): a flag that takes no default value consumes the
// argument after it, unless that argument is the last one, and «--» ends the words.
func invocationWords(args []string, flags *pflag.FlagSet) []string {
	takesNoValue := func(f *pflag.Flag) bool { return f != nil && f.NoOptDefVal != "" }
	var words []string
	for len(args) > 0 {
		s := args[0]
		args = args[1:]
		switch {
		case s == "--":
			return words
		case strings.HasPrefix(s, "--") && !strings.Contains(s, "=") && !takesNoValue(flags.Lookup(s[2:])),
			strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && !strings.Contains(s, "=") && len(s) == 2 &&
				!takesNoValue(flags.ShorthandLookup(s[1:])):
			if len(args) <= 1 {
				return words
			}
			args = args[1:]
		case s != "" && !strings.HasPrefix(s, "-"):
			words = append(words, s)
		}
	}
	return words
}

// withheldCommandRefusal is the refusal of the withheld command at path in Community. A
// command of paidCommands answers what installEditionAnswers words for every paid command.
func withheldCommandRefusal(path string) error {
	if name, paid := paidCommands[path]; paid {
		return paidRefusal(name)
	}
	row := withheldCommands[path]
	if row.route != "" {
		if refusal := api.EditionRouteRefusal(license.EditionCommunity, row.method, row.route); refusal != nil {
			return sentence(exitcode.Edition, "%s", refusal.Error())
		}
	}
	if name := withheldEditionNames[row.edition]; row.route == "" && row.title != "" && name != "" {
		return sentence(exitcode.Edition, "%s.", license.PartOf(row.title, name))
	}
	// A withheld command with no placement to read is a mistake of this table, which
	// TestEveryWithheldCommandRefusesNamingItsEdition catches; it still refuses.
	return sentence(exitcode.Edition, "olivares %s is not part of Olivares AI Community.", path)
}

// withheldEditionNames are the editions a row may name, as the route gate writes them.
var withheldEditionNames = map[string]string{
	license.EditionEngineer: "Engineer",
	license.EditionBusiness: "Business",
}
