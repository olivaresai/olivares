// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'
import { terminalRun } from './api'

// A terminal is a registered folder's, or the session's own when it works in a folder of
// its own («A new folder for this session»), under the run: its place is `run:<run_ref>`.
it('tells a session-own terminal place from a folder and names its run', () => {
  expect(terminalRun('ws_1')).toBeNull()
  expect(terminalRun('run:run-1')).toBe('run-1')
  // The caller encodes the run reference into the route, as it does a folder's.
  expect(terminalRun('run:a/b')).toBe('a/b')
})
