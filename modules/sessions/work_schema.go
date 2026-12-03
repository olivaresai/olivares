// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

// The work event table keeps its declaration in this file, which every build carries: the
// channel schema invariants (communication_schema.go) read it in their applied migration
// transitions, and an applied transition is identified with the files it reads. The rest of
// the work-item schema is in workitem_schema.go.
const (
	workEventTable = "sessions_work_event"
)
