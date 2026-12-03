// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// RUNNING, AS THREE TILES (V3, V25): what is moving along on its own, one tile per
// session, at most three: its state and tool, its name, its last words on two lines and
// what it cost. The rest are one link away. A tile is one link to its session, as a row
// of Recent is; every part is a figure or a sentence the engine sent, and a part it did not
// send is left out.
import { useId } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Tag } from '@/components/ui/tag'
import { RunStateBadge } from '@/features/agentops/run-state-badge'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { CcStateBadge } from '@/features/sessions/cc-state-badge'
import { sessionUsage } from '@/features/sessions/session-usage'
import { formatMicroUsd } from '@/lib/format'
import { opensInSheet } from '@/features/sessions/opens-in-sheet'
import {
  sessionTool,
  sharedNames,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import {
  sessionFolderRefs,
  useFolderNames,
} from '@/features/sessions/folder-names'
import { addressOf, SESSION_PARAM } from '@/features/sessions/session-address'
import { useWorkRow } from './use-work-row'
import './i18n'

/** How many sessions Running draws as tiles. */
const RUNNING_TILES = 3

function Tile({
  session,
  shared,
  costs,
  onOpen,
}: {
  session: UnifiedSession
  shared: ReadonlySet<string>
  costs: boolean
  onOpen?: (address: string) => void
}) {
  const { live, run, ledger, naming, facts, doing } = useWorkRow(
    session,
    shared,
  )
  const { t: ts } = useTranslation('sessions')
  const tool = sessionTool(session)
  // What a launched session cost, from its runs, told where the page tells money (`costs`).
  // An observed session's cost is in its facts already. A subtotal of runs that did not all
  // report one says so: it is not the cost.
  const usage = live || !costs ? null : sessionUsage(session.runs, null)
  const cost =
    usage?.costMicroUsd != null
      ? formatMicroUsd(usage.costMicroUsd, { compact: true })
      : null
  // The last words ( V25): the session's last message, as the engine sent it. Only
  // while it has sent none yet do its summary, then its goal, stand in. A message the engine
  // withheld from this caller (`last_message_withheld`) is not «no message yet»: no words
  // then. Where the words are its name already (an observed session is named by them), they
  // are the tile's title and the name is not said twice.
  const words = live?.last_message_withheld
    ? null
    : live?.last_message?.trim() ||
      (doing && (doing.from === 'summary' || doing.from === 'goal')
        ? doing.text
        : null)
  const namedByWords = !!words && words === naming.name
  return (
    <li>
      <Link
        to={'/sessions' as never}
        search={{ [SESSION_PARAM]: addressOf(session) } as never}
        onClick={(e) => {
          if (!onOpen || !opensInSheet(e)) return
          e.preventDefault()
          onOpen(addressOf(session))
        }}
        data-testid="home-running-tile"
        className="flex h-full min-w-0 flex-col gap-2 rounded-card bg-surface p-3 shadow-[var(--shadow-card)] outline-none transition-colors hover:bg-hover focus-ring"
      >
        <span className="flex min-w-0 items-center justify-between gap-2">
          {run ? (
            <RunStateBadge
              run={run}
              ledger={ledger}
              className="shrink-0 whitespace-nowrap"
            />
          ) : live ? (
            <CcStateBadge
              state={live.cc_state}
              className="shrink-0 whitespace-nowrap"
            />
          ) : null}
          {tool ? (
            <Tag data-testid="home-running-tool" className="min-w-0 truncate">
              {toolName(tool)}
            </Tag>
          ) : null}
        </span>
        {namedByWords ? null : (
          <span className="min-w-0 truncate text-body font-medium text-foreground">
            {naming.name}
          </span>
        )}
        {words ? (
          <span
            data-testid="home-running-words"
            className={
              namedByWords
                ? 'line-clamp-2 text-body font-medium text-foreground [overflow-wrap:anywhere]'
                : 'line-clamp-2 text-caption text-muted-foreground [overflow-wrap:anywhere]'
            }
          >
            {words}
          </span>
        ) : null}
        {facts.length > 0 ? (
          <span className="mt-auto min-w-0 truncate text-caption text-muted-foreground">
            {facts.join(' · ')}
          </span>
        ) : null}
        {cost ? (
          <span
            data-testid="home-running-cost"
            className="mt-auto min-w-0 truncate text-caption text-muted-foreground"
          >
            {usage?.costPartial ? ts('meter.costPartial', { cost }) : cost}
          </span>
        ) : null}
      </Link>
    </li>
  )
}

export function RunningTiles({
  sessions,
  title,
  openAll,
  costs,
  onOpen,
}: {
  sessions: UnifiedSession[]
  title: string
  /** The way to every session, when it is not carried elsewhere on the page. */
  openAll: boolean
  /** Tell what a launched session cost: only for a person the Usage place opens for, as
   * the strip and every row of the page. */
  costs: boolean
  onOpen?: (address: string) => void
}) {
  const { t } = useTranslation('home')
  const headingId = useId()
  const shown = sessions.slice(0, RUNNING_TILES)
  const folderNames = useFolderNames(sessionFolderRefs(shown))
  const shared = sharedNames(shown, t('recent.untitled'), folderNames)
  return (
    <section aria-labelledby={headingId} data-testid="home-recent">
      <h2
        id={headingId}
        className="mb-1.5 text-heading font-semibold text-text"
      >
        {title}
      </h2>
      <ul
        data-testid="home-running-tiles"
        className="grid gap-3 sm:grid-cols-2 md:grid-cols-3"
      >
        {shown.map((s) => (
          <Tile
            key={s.key}
            session={s}
            shared={shared}
            costs={costs}
            onOpen={onOpen}
          />
        ))}
      </ul>
      {openAll || sessions.length > shown.length ? (
        <div className="flex h-6 items-center justify-end">
          <Button asChild variant="ghost" size="sm">
            <Link to={'/sessions' as never} data-testid="home-recent-all">
              {t('recent.openAll')}
              <ArrowRight />
            </Link>
          </Button>
        </div>
      ) : null}
    </section>
  )
}
