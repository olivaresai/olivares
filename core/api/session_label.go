// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "github.com/olivaresai/olivares/core/model"

// SessionLabel is how a session is told to a person: what the sessions plane answers a
// module that shows sessions by their core id (the access map, the inventory, the
// capabilities page), as the asking caller may know it. The zero value of a field says the
// plane does not know it or the caller may not; it is never a guess. A row of an answer
// that stands for a session embeds it, so every page tells a session with the same fields.
type SessionLabel struct {
	// RunRef names the session's page.
	RunRef string `json:"run_ref,omitempty"`
	// Engine is the program the session runs ("claude", "codex").
	Engine string `json:"engine,omitempty"`
	// Title is the name a person gave the session, or the one cut from its first message.
	Title string `json:"title,omitempty"`
	// Folder is the name of the folder it works in, never its path.
	Folder string `json:"folder,omitempty"`
	// PersonID is the account that started it.
	PersonID model.ID `json:"person_id,omitempty"`
}
