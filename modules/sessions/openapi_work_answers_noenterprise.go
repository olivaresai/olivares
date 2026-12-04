// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

// sessionsWorkCommandAnswers publishes, in a build without the work kernel, what every answer of
// a work command carries in common (sessionsWorkAnswerInCommon): its work routes answer that the
// edition is required (workitems_noenterprise.go), and the bodies of each mode are the kernel's.
func sessionsWorkCommandAnswers(pattern string) (ok, accepted map[string]any) {
	if pattern == "/work-events/{event_id}/replay" {
		return sessionsWorkAnswerInCommon(), sessionsWorkAnswerInCommon()
	}
	return sessionsWorkAnswerInCommon(), nil
}
