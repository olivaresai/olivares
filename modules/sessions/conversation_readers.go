// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// conversationReader is how the engine reads one tool's own record of a session's conversation:
// the transcript the activity, messages and title reads work from (activitySource). A tool the
// engine can read has a row in conversationReaders; a tool without one is refused by those reads
// with 422, and its runs publish reads_conversation false.
type conversationReader struct {
	// open opens the tool's transcript for a run, after the run's provider home is proven.
	open func(*Module, context.Context, model.TenantID, model.Record, ProviderHomeSnapshot) (claudeTranscript, error)
	// agentTranscripts says the tool also keeps a transcript for each subagent it spawns, which
	// the activity of one agent (GET /runs/{ref}/activity/agents/{id}) reads. The row of a tool
	// that does not keep them is refused for that read with 422.
	agentTranscripts bool
}

// conversationReaders is the registry of tools whose conversation the engine reads. It is the
// single source for what the engine can read: activitySource consults it for every read, and a
// run publishes reads_conversation from it, so the console follows the engine and keeps no list
// of tool names. Teaching the engine to read another tool is one row here, and nothing else has
// to change for the console to offer the surfaces that depend on it. It is a map a test may
// extend; production code does not write to it.
var conversationReaders = map[string]conversationReader{
	providerDriverClaude:      {open: (*Module).openClaudeTranscript, agentTranscripts: true},
	providerDriverCodex:       {open: (*Module).openCodexActivityTranscript},
	providerDriverAntigravity: {open: (*Module).openAntigravityTranscript, agentTranscripts: true},
}

// readsConversation reports whether the engine can read the conversation of a run whose profile
// snapshot is src. A legacy run, launched under no profile, has no proven provider home to read
// from (activitySource refuses it), so it is not one whose conversation is read.
func readsConversation(src ProviderHomeSnapshot) bool {
	if src.ProfileID == "" {
		return false
	}
	_, ok := conversationReaders[src.Driver]
	return ok
}

// readsAgentTranscripts reports whether the engine can read the transcripts of the subagents
// the tool of a run with profile snapshot src spawns: the activity of one agent
// (GET /runs/{ref}/activity/agents/{id}) is answered for it. It needs a reader first, so a tool
// the engine does not read at all, and a legacy run, are false.
func readsAgentTranscripts(src ProviderHomeSnapshot) bool {
	if src.ProfileID == "" {
		return false
	}
	reader, ok := conversationReaders[src.Driver]
	return ok && reader.agentTranscripts
}
