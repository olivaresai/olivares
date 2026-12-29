// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LIST'S FILTER FIELD, as a pure function. It matches what a row SHOWS and nothing
// else: the name the row is called by, its distinguishing tail, the tool's product name and
// the folder's name. A reference or a path the row does not paint is not searched, so the
// field never keeps a row for a reason the person cannot see.
import { runFolder } from './folder'
import {
  primaryRun,
  sessionDriver,
  sessionFolder,
  sessionNaming,
  sessionPlace,
  sharedNames,
  type FolderNames,
  type UnifiedSession,
} from './provenance'
import {
  sessionDisplayState,
  type SessionStatus,
} from './session-display-state'
import { toolName } from '@/lib/api/sessions/engine-tools'

function haystack(
  session: UnifiedSession,
  untitled: string,
  shared: ReadonlySet<string>,
  names?: FolderNames,
): string {
  const run = primaryRun(session.runs)
  const naming = sessionNaming(session, untitled, shared, names)
  // The tool by the one rule the name uses (the run's driver, the profile's, the engine
  // the connector declared), so a session named by its summary is still found by its tool.
  return [
    naming.name,
    naming.shortId,
    sessionPlace(session, names),
    runFolder(run),
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
}

/** The sessions whose row shows every word of `query` (case-insensitive); all of them for an empty one. */
export function filterSessions(
  sessions: readonly UnifiedSession[],
  query: string,
  untitled: string,
  names?: FolderNames,
): UnifiedSession[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return [...sessions]
  const shared = sharedNames(sessions, untitled, names)
  return sessions.filter((s) => {
    const text = haystack(s, untitled, shared, names)
    return words.every((w) => text.includes(w))
  })
}

/** The folders the list's sessions work in, by the name their rows show, sorted. */
export function sessionFolders(
  sessions: readonly UnifiedSession[],
  registered?: FolderNames,
): string[] {
  const names = new Set<string>()
  for (const session of sessions) {
    const folder = sessionFolder(session, registered)
    if (folder) names.add(folder)
  }
  return [...names].sort((a, b) => a.localeCompare(b))
}

/** The chips beside the filter field: each is one choice, or null for all. */
export interface Facets {
  state: SessionStatus | null
  tool: string | null
  person: string | null
}

export interface FacetChoice {
  value: string
  label: string
}

export interface FacetOptions {
  states: SessionStatus[]
  tools: FacetChoice[]
  persons: FacetChoice[]
}

/** The states in the order the list reads them: what needs a person first. */
const STATE_ORDER: readonly SessionStatus[] = [
  'needs-you',
  'working',
  'paused',
  'asleep',
  'failed',
  'done',
  'idle',
]

/** The person a session acts for, when the engine said one (`acts_for` of its run). */
function personOf(session: UnifiedSession): FacetChoice | null {
  const acts = primaryRun(session.runs)?.acts_for
  return acts?.kind === 'user' && acts.user_id
    ? { value: acts.user_id, label: acts.name?.trim() || acts.user_id }
    : null
}

/** What the chips can choose among: only what the list's sessions hold. */
export function facetOptions(
  sessions: readonly UnifiedSession[],
): FacetOptions {
  const states = new Set<SessionStatus>()
  const tools = new Map<string, string>()
  const persons = new Map<string, string>()
  for (const session of sessions) {
    states.add(sessionDisplayState(session).status)
    const driver = sessionDriver(session)
    if (driver) tools.set(driver, toolName(driver))
    const person = personOf(session)
    if (person) persons.set(person.value, person.label)
  }
  const choices = (map: Map<string, string>): FacetChoice[] =>
    [...map]
      .map(([value, label]) => ({ value, label }))
      .sort((a, b) => a.label.localeCompare(b.label))
  return {
    states: STATE_ORDER.filter((state) => states.has(state)),
    tools: choices(tools),
    persons: choices(persons),
  }
}

/** The sessions every chosen facet holds; all of them when none is chosen. */
export function filterByFacets(
  sessions: readonly UnifiedSession[],
  facets: Facets,
): UnifiedSession[] {
  return sessions.filter(
    (session) =>
      (!facets.state || sessionDisplayState(session).status === facets.state) &&
      (!facets.tool || sessionDriver(session) === facets.tool) &&
      (!facets.person || personOf(session)?.value === facets.person),
  )
}
