// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AT WORK NOW: the sessions moving along on their own, one row each: the tool's mark, the
// session's name, its state, tool and model, what it says now and what it cost. A row is one
// link to its session, as a row of Recent is; every part is a figure or a sentence the engine
// sent, and a part it did not send is left out. More than six are counted, one link away.
//
// Another person's session tells no words of theirs (use-work-row.ts): its row shows the
// folders and hosts it may reach in their place.
import { Link } from '@tanstack/react-router'
import { Folder, Globe } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { ToolMark } from '@/features/agentops/tool-mark'
import { RunStateBadge } from '@/features/agentops/run-state-badge'
import { CcStateBadge } from '@/features/sessions/cc-state-badge'
import { folderName } from '@/features/sessions/folder'
import {
  sessionFolderRefs,
  useFolderNames,
} from '@/features/sessions/folder-names'
import { opensInSheet } from '@/features/sessions/opens-in-sheet'
import {
  sessionDriver,
  sessionTool,
  sharedNames,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import { addressOf, SESSION_PARAM } from '@/features/sessions/session-address'
import { sessionUsage } from '@/features/sessions/session-usage'
import type { RunDTO } from '@/lib/api/sessions/types'
import { formatMicroUsd } from '@/lib/format'
import { cn } from '@/lib/utils'
import { HomeBox, HomeBoxLink } from './home-box'
import { useWorkRow } from './use-work-row'
import './i18n'

/** How many sessions the box draws; the rest are counted. */
const RUNNING_ROWS = 6
/** How many places a row names before it counts the rest. */
const PLACES = 3

/** The folders and hosts a session may reach, by the names a person knows them by. */
function placesOf(run: RunDTO | undefined, folder: string | null) {
  const reaches = run?.reaches
  if (!reaches) return []
  return [
    ...reaches.folders.flatMap((f) => {
      // The session's own folder goes by the name it was registered under; one made for the
      // session itself has none, and its directory is an id that tells a person nothing.
      const name = f.path === run.workspace_path ? folder : folderName(f.path)
      return name ? [{ kind: 'folder' as const, name }] : []
    }),
    ...reaches.hosts.map((name) => ({ kind: 'host' as const, name })),
  ]
}

function Places({ places }: { places: ReturnType<typeof placesOf> }) {
  const { t } = useTranslation('home')
  const more = places.length - PLACES
  return (
    <span
      data-testid="home-running-places"
      className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-text-2"
    >
      <span className="sr-only">{t('atWork.reaches')}</span>
      {places.slice(0, PLACES).map((place) => {
        const Icon = place.kind === 'folder' ? Folder : Globe
        return (
          <span
            key={`${place.kind}:${place.name}`}
            className="flex min-w-0 items-center gap-1"
          >
            <Icon aria-hidden className="size-3.5 shrink-0" />
            <span className="min-w-0 truncate">{place.name}</span>
          </span>
        )
      })}
      {more > 0 ? <span className="tabular-nums">+{more}</span> : null}
    </span>
  )
}

function RunningRow({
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
  const { live, run, ledger, naming, folder, work, model, doing, wordless } =
    useWorkRow(session, shared)
  const { t } = useTranslation('sessions')
  // What an observed session reported it cost is its own fact. A launched session's is its
  // runs', told where the page tells money (`costs`); a subtotal of runs that did not all
  // report one says so: it is not the cost.
  const usage = live || !costs ? null : sessionUsage(session.runs, null)
  const microUsd = live ? live.cost_micro_usd || null : usage?.costMicroUsd
  const cost =
    microUsd != null ? formatMicroUsd(microUsd, { compact: true }) : null
  // What it says now: its last message, as the engine sent it; while it has sent
  // none yet, its summary, its goal, then the step it is on. Where the words are its name
  // already (an observed session is named by them), they are not said twice.
  const words = wordless ? null : live?.last_message?.trim() || doing?.text
  const namedByWords = !!words && words === naming.name
  const places = wordless ? placesOf(run, folder) : []
  const facts = [sessionTool(session), model, ...work].filter(Boolean)
  return (
    <li className="border-t border-line first:border-t-0">
      <Link
        to={'/sessions' as never}
        search={{ [SESSION_PARAM]: addressOf(session) } as never}
        onClick={(e) => {
          if (!onOpen || !opensInSheet(e)) return
          e.preventDefault()
          onOpen(addressOf(session))
        }}
        data-testid="home-running-tile"
        className="flex min-w-0 items-start gap-3 px-4 py-2.5 outline-none transition-colors duration-fast hover:bg-hover active:bg-[var(--pressed)] focus-ring"
      >
        <ToolMark
          driver={sessionDriver(session)}
          size="base"
          className="mt-0.5"
        />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-baseline gap-3">
            <span
              data-testid={namedByWords ? 'home-running-words' : undefined}
              title={naming.name}
              className={cn(
                'min-w-0 flex-1 text-body font-medium text-text',
                namedByWords
                  ? 'line-clamp-2 [overflow-wrap:anywhere]'
                  : 'truncate',
              )}
            >
              {naming.name}
              {naming.shortId ? (
                <span className="font-normal text-text-2">
                  {' '}
                  {naming.shortId}
                </span>
              ) : null}
            </span>
            {cost ? (
              <span
                data-testid="home-running-cost"
                className="shrink-0 text-caption text-text tabular-nums"
              >
                {usage?.costPartial ? t('meter.costPartial', { cost }) : cost}
              </span>
            ) : null}
          </span>
          <span className="flex min-w-0 items-center gap-2">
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
            {facts.length > 0 ? (
              <span
                data-testid="home-running-tool"
                className="min-w-0 truncate text-caption text-text-2"
              >
                {facts.join(' · ')}
              </span>
            ) : null}
          </span>
          {words && !namedByWords ? (
            <span
              data-testid="home-running-words"
              className="line-clamp-2 text-caption text-text-2 [overflow-wrap:anywhere]"
            >
              {words}
            </span>
          ) : null}
          {places.length > 0 ? <Places places={places} /> : null}
        </span>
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
   * every row of the page. */
  costs: boolean
  onOpen?: (address: string) => void
}) {
  const { t } = useTranslation('home')
  const shown = sessions.slice(0, RUNNING_ROWS)
  const hidden = sessions.length - shown.length
  const folderNames = useFolderNames(sessionFolderRefs(shown))
  const shared = sharedNames(shown, t('recent.untitled'), folderNames)
  return (
    <HomeBox
      data-testid="home-recent"
      title={title}
      count={
        <span className="text-caption text-text-3 tabular-nums">
          {sessions.length}
        </span>
      }
      end={
        openAll || hidden > 0 ? (
          <HomeBoxLink
            href="/sessions"
            // Where another list of the page carries it too, that one is the named one.
            data-testid={openAll ? 'home-recent-all' : undefined}
          >
            {t('recent.openAll')}
          </HomeBoxLink>
        ) : undefined
      }
    >
      <ul data-testid="home-running-tiles">
        {shown.map((s) => (
          <RunningRow
            key={s.key}
            session={s}
            shared={shared}
            costs={costs}
            onOpen={onOpen}
          />
        ))}
      </ul>
      {hidden > 0 ? (
        <p className="border-t border-line px-4 py-2 text-caption text-text-2 tabular-nums">
          {t('atWork.more', { count: hidden })}
        </p>
      ) : null}
    </HomeBox>
  )
}
