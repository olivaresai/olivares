// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"regexp"
	"strings"
)

// PartOf is the sentence every refusal by edition starts with, without its final period:
// «Routine policies are part of Olivares AI Engineer», «The access map is part of …».
// edition is the edition's own word (Engineer, Business, Enterprise).
func PartOf(feature, edition string) string {
	verb := " is"
	if namesSeveral(feature) {
		verb = " are"
	}
	start := min(1, len(feature))
	return strings.ToUpper(feature[:start]) + feature[start:] + verb + " part of Olivares AI " + edition
}

var (
	// featureTail is what follows the noun a feature's name is about: «Groups of people».
	featureTail = regexp.MustCompile(` (?:\(|(?:of|for|in|on|to|from|with|by|across|between|that|held) )`)
	// singularS are the endings in s of one thing: access, analysis, status, macOS, FinOps, Olivares.
	singularS = regexp.MustCompile(`(?:ss|is|us|OS|Ops|Olivares)$`)
)

// namesSeveral reports whether a feature's English name is plural. An action («Assigning
// providers to people») and a name with the article a are one thing; «Alerting destinations»
// is not an action.
func namesSeveral(feature string) bool {
	words := strings.Fields(feature)
	if len(words) == 0 || words[0] == "A" || words[0] == "An" || len(words) > 2 && strings.HasSuffix(words[0], "ing") {
		return false
	}
	noun := featureTail.Split(feature, 2)[0]
	return strings.HasSuffix(noun, "s") && !singularS.MatchString(noun)
}
