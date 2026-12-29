// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A SESSION SAYS OF ITSELF NOW, read off its run. The engine sends these fields only to
// a person who reads the session's conversation, and leaves out what the tool did not report:
// each reader answers nothing for a field that did not come, never a zero or a guess.
import type { RunDTO } from '@/lib/api/sessions/types'

/** The one line the agent wrote about what it is doing, else the one word of its phase. */
export function runNow(run: RunDTO | undefined): string | null {
  const said = run as
    (RunDTO & { status_line?: string; phase?: string }) | undefined
  return said?.status_line?.trim() || said?.phase?.trim() || null
}
