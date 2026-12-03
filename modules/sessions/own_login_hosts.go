// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

// own_login_hosts.go is the ONE place of this package's hosts a tool reaches on its own
// sign-in when a session on that sign-in runs behind the session proxy
// (TestOwnLoginHostsLiveInOnePlace): Cursor's account and OpenCode's own login by its model's
// provider. Claude Code, Codex and Gemini CLI list theirs in their driver facts
// (driverfacts SessionHosts), which sessionNetworkPolicy reads. Each list says where it comes
// from; the first host carries the account credential, and a running session's proxy passes
// any unlisted host through on the organization's network.

// cursorOwnLoginHosts are Cursor's production apiUrl, metricsUrl and websiteUrl, in
// that order (cursorOwnLoginSource). The first carries the account credential; the others
// are unkeyed public service calls.
var cursorOwnLoginHosts = [...]string{"https://api2.cursor.sh", "https://api3.cursor.sh", "https://cursor.com"}

// cursorOwnLoginSource is where cursorOwnLoginHosts come from.
const cursorOwnLoginSource = "declared from the official package's src/utils/service-urls.ts (2026.10.22-27dcf5f): " +
	"its production apiUrl, metricsUrl and websiteUrl; enforced, not measured with an account"

// openCodeOwnLoginHosts are the hosts a session on the tool's own login needs, by
// the provider its model names; the first is the provider, the rest the hosts it
// also calls (openCodeOwnLoginSource).
var openCodeOwnLoginHosts = map[string][]string{
	openCodeHostedProviderID: {"https://opencode.ai", "https://models.opencode.ai"},
	"opencode-go":            {"https://opencode.ai", "https://models.opencode.ai"},
	"openai":                 {"https://chatgpt.com", "https://auth.openai.com", "https://models.opencode.ai"},
}

// openCodeOwnLoginSource is where openCodeOwnLoginHosts come from.
const openCodeOwnLoginSource = "measured on OpenCode 1.19.4 behind a refusing proxy with the own-login switches: Zen and Go " +
	"reach opencode.ai; the ChatGPT login reaches chatgpt.com and refreshes an expired token at auth.openai.com; each " +
	"reads OpenCode's model catalog at models.opencode.ai, which the own login keeps (LaunchEnv)"
