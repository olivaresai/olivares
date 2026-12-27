// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
)

// edition.go is how the CLI answers a Business capability that is not there: one
// sentence that names the feature, the edition that holds it by its whole name
// (a refusal names the edition in full), and where it is described,
// exit code 9, and no
// HTTP status or build vocabulary (the maintainer's decision on N1 RU-02, 2026-10-01: `mcp
// pins ls` answered "requires the enterprise add-on (HTTP 501)").

// pricingURL is the public page that describes the Business capabilities.
const pricingURL = "https://olivares.ai/pricing"

// errNotInEdition marks a refusal that means "this is a Business capability that
// this build or this engine does not have". Every site that meets one returns
// notInEdition(); the sentence is written once, by installEditionAnswers.
var errNotInEdition = errors.New("this is an Olivares AI Business feature")

func notInEdition() error { return exitcode.New(exitcode.Edition, errNotInEdition) }

// paidCommands are the command paths whose every verb is a Business capability,
// with the name the sentence uses. A Community build keeps them out of the help;
// they stay invocable, so a script gets the sentence instead of "unknown command".
var paidCommands = map[string]string{
	"audit tree verify":    "Audit verification",
	"audit tree prove":     "Audit evidence proofs",
	"audit export":         "Audit export",
	"audit archive":        "Audit archives",
	"audit observe-report": "Audit observation reports",
	"orchestration":        "Orchestration",
	"mcp pins":             "MCP tool pinning",
	"reporting schedules":  "Report scheduling",
	// Preserve the generic refusal wording for the previously visible report paths.
	"reporting enterprise": "This capability",
	"reporting branding":   "This capability",
	"reporting templates":  "This capability",
	"reporting signing":    "This capability",
	"threatintel":          "The threat-intel feed",
	"hooks":                "Hook hardening",
	"redteam":              "Red team",
	"finops":               "FinOps",
	"recording":            "Session recording",
	"collector":            "The edge collector",
	"ddil":                 "DDIL air-gap transfer",
	"deploy":               "Deployment",
	// The compliance group stays open (risk, retention); these verbs are Business.
	"compliance holds":   "Legal holds",
	"compliance erasure": "Erasure",
	"compliance subject": "Erasure",
}

// editionNames names the paid verbs of groups that are otherwise open: those groups
// stay in the help, and only a refused verb gets the sentence.
var editionNames = map[string]string{
	"governance breakglass":        "Break-glass",
	"compliance":                   "Compliance Packs",
	"catalog instances transition": "Deploying a catalog entry",
	"audit key-transition":         "Key transition",
}

// installEditionAnswers hides the paid groups in a Community build and makes every
// command answer errNotInEdition with "<feature> is part of Olivares AI Business: <url>".
func installEditionAnswers(root *cobra.Command) {
	walkCommands(root, func(c *cobra.Command) {
		path := commandPathWithoutBinary(c)
		baseBusiness := thisEdition.name == "enterprise" && (path == "redteam" || path == "finops" || path == "recording" || path == "collector" || path == "ddil" || path == "deploy" || path == "compliance holds" || path == "compliance erasure" || path == "compliance subject" || strings.HasPrefix(path, "reporting "))
		if _, paid := paidCommands[path]; paid && !thisEdition.addOnsLinked && !baseBusiness {
			c.Hidden = true
		}
		// A group that refuses in PersistentPreRunE does so before cobra validates required flags.
		if pre := c.PersistentPreRunE; pre != nil {
			c.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
				return businessSentence(cmd, pre(cmd, args))
			}
		}
		if c.RunE == nil {
			return
		}
		run := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			return businessSentence(cmd, run(cmd, args))
		}
	})
}

// editionRefusal is the one sentence a Business capability answers in a Community build.
func editionRefusal(cmd *cobra.Command) error {
	return paidRefusal(paidFeatureName(cmd))
}

// paidRefusal is that sentence for the feature called name: a paid command answers it whether
// its file is built or withheld from the Community export (withheldCommandRefusal).
func paidRefusal(name string) error {
	return sentence(exitcode.Edition, "%s: %s", license.PartOf(name, "Business"), pricingURL)
}

// businessSentence words errNotInEdition as editionRefusal and returns any other error unchanged.
func businessSentence(cmd *cobra.Command, err error) error {
	if errors.Is(err, errNotInEdition) {
		return editionRefusal(cmd)
	}
	return err
}

// paidFeatureName is the feature of the nearest paid command at or above c.
func paidFeatureName(c *cobra.Command) string {
	for x := c; x != nil; x = x.Parent() {
		if name := paidCommands[commandPathWithoutBinary(x)]; name != "" {
			return name
		}
		if name := editionNames[commandPathWithoutBinary(x)]; name != "" {
			return name
		}
	}
	return "This capability"
}
