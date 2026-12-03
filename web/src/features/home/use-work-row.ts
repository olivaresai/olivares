// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT ONE SESSION SAYS ABOUT ITSELF ON OVERVIEW: its name, the facts line and the last
// words, read once for every shape the front door draws a session in (a row of Recent,
// a Finished today row, a Running tile), so the shapes cannot tell it differently.
import { useTranslation } from 'react-i18next'
import { useModelName } from '@/features/agentops/model-choices'
import {
  launchedByAnother,
  useRunLedger,
} from '@/features/agentops/run-state-word'
import { namedRunFolder } from '@/features/sessions/folder'
import { useFolderNames } from '@/features/sessions/folder-names'
import {
  isWorkingRun,
  primaryRun,
  sessionNaming,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import { sessionModelRef } from '@/features/sessions/session-usage'
import { workFacts } from '@/features/sessions/work-facts'
import { formatDuration, formatMicroUsd } from '@/lib/format'
import { useAuth } from '@/lib/auth/context'
import { workLine } from './work-line'

export function useWorkRow(
  session: UnifiedSession,
  shared: ReadonlySet<string>,
) {
  const { t } = useTranslation(['home', 'sessions'])
  const { t: ts } = useTranslation('sessions')
  const live = session.live
  // ONE RUN FOR THE WHOLE ROW: its state, model and folder. Under Running that is the
  // one at work, which is not always the session's primary run.
  const run = session.runs.find(isWorkingRun) ?? primaryRun(session.runs)
  // Another person's session runs on their own login, whose catalog is theirs (the engine
  // answers 404): its model is said by its id, and nothing is asked.
  const { principal } = useAuth()
  const modelName = useModelName(
    launchedByAnother(run, principal?.user_id)
      ? undefined
      : (run?.provider_profile_ref ?? session.profileRef),
  )
  // Finished or stopped: the run's own ledger says which.
  const ledger = useRunLedger(run)
  // The folder by the name it was registered under («My files»), never the directory its
  // owner's account id names.
  const names = useFolderNames(session.runs.map((r) => r.workspace_ref))
  const naming = sessionNaming(session, t('recent.untitled'), shared, names)
  const folder = namedRunFolder(run, names)
  // The "what changed" line. The RULE lives in the sessions plane, because the work
  // surface tells the same line and two copies would have drifted the first time a
  // field was added. Every part is still a figure the engine sent, and a part it did
  // not send is still left out rather than printed as a zero.
  const facts = live
    ? workFacts(
        live,
        ts,
        {
          modelName,
          duration: (ms) => formatDuration(ms),
          cost: (micro) => formatMicroUsd(micro, { compact: true }),
        },
        sessionModelRef(run, live),
      )
    : []
  // The action the engine reported is not the sentence (the name is the list's, the
  // same as the Sessions list says it) and it is not dropped: it is on the hover.
  const doing = live ? workLine(live) : null
  const at =
    session.lastActivityMs > 0
      ? new Date(session.lastActivityMs).toISOString()
      : live?.last_event_at
  return { live, run, ledger, naming, folder, facts, doing, at }
}
