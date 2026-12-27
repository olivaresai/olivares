// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "strings"

// SuspendedSession starts a suspension subject that is a session, not an agent.
const SuspendedSession = "session:"

// SuspensionSubject names whom the circuit breaker suspends: the agent that acts or, for a
// session no agent runs (every session a person starts), that session by its canonical ID.
// The engine that counts a finding and each gate that asks about the next call build the
// name here, so what one stores is what the others ask about. Empty means nobody the
// server can name, and then nothing is counted or asked.
func SuspensionSubject(agentRef, sessionRef string) string {
	if agent := strings.TrimSpace(agentRef); agent != "" {
		return agent
	}
	if session := strings.TrimSpace(sessionRef); session != "" {
		return SuspendedSession + session
	}
	return ""
}
