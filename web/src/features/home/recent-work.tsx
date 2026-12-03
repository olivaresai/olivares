// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT HAPPENED, TOLD AS WORK.
//
// A run reads as plain sentences — how long it worked, what it did, and what changed.
// This front door used to tell the same estate as six numbers with a subtitle, and the
// evidence was always another route away, which a review recorded as the row "How work
// is told".
//
// ⛔ ONE SESSION, ONE ROW. The rows are the sessions `home-view` merges from the two reads
//    it holds: the runs Olivares operates and the live sessions it observes
//    (`mergeSessions`, the same join the Sessions page and the rail use). A launched
//    session used to be missing here, or shown as "Untitled session <uuid>", because this
//    list read the observed half only.
//
// ⛔ WHAT IT WILL NOT DO IS INVENT THE SENTENCE. A row is named by what its operator
//    typed, else by the degradation ladder in `work-line.ts`; nothing here composes prose
//    about work the engine did not report.
//
// ⛔ AND THE CLICK REACHES THE SESSION. Every row links to the one session it tells, by the
//    same address the Sessions page uses (`features/sessions/session-address.ts`).
import { useId } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { EmptyState } from '@/components/ui/empty-state'
import { Skeleton } from '@/components/ui/skeleton'
import { StateBlock } from '@/components/ui/state-block'
import { AccountBadge } from '@/features/agent-tools/account-marks'
import { CcStateBadge } from '@/features/sessions/cc-state-badge'
import { Tag } from '@/components/ui/tag'
import {
  sharedNames,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import {
  sessionFolderRefs,
  useFolderNames,
} from '@/features/sessions/folder-names'
import { RunStateBadge } from '@/features/agentops/run-state-badge'
import { addressOf, SESSION_PARAM } from '@/features/sessions/session-address'
import { opensInSheet } from '@/features/sessions/opens-in-sheet'
import { RelTime } from '@/features/shared/rel-time'
import type { TileState } from './view-state'
import type { SessionPull } from './use-session-pulls'
import { useWorkRow } from './use-work-row'
import { RECENT_WORK_ROWS } from './work-line'
import './i18n'

function WorkRow({
  session,
  shared,
  onOpen,
  finished = false,
  pull,
}: {
  session: UnifiedSession
  /** Names another row of this list also carries: those rows show their tail. */
  shared: ReadonlySet<string>
  onOpen?: (address: string) => void
  /** A Finished today row: it says its result, and the pull request its work opened. */
  finished?: boolean
  pull?: SessionPull
}) {
  const { t } = useTranslation('home')
  const { live, run, ledger, naming, folder, facts, doing, at } = useWorkRow(
    session,
    shared,
  )
  const name = naming.name
  const shortId = naming.shortId
  const fullTitle = [
    name,
    shortId,
    naming.reference,
    folder,
    doing?.from === 'action' ? doing.text : null,
    ...facts,
  ]
    .filter((part, i, all) => part && all.indexOf(part) === i)
    .join(' · ')
  // A finished row says its result: the last words, when they are not the row's name.
  const result =
    finished && doing && doing.text && doing.text !== name ? doing.text : null

  return (
    <li className="relative border-b border-border last:border-b-0">
      {/* THE WHOLE ROW IS THE LINK, and it is one link and not three: a row holding a
          badge link, a text link and a time link is three tab stops saying the same
          thing. The accessible name is the row's own text, state, sentence and age, so
          a voice user can say what they see (WCAG 2.5.3). */}
      {/* ONE LINE, 40 px, AND NOTHING WRAPS (reference row 8). It was two
          stacked lines inside `flex-wrap` at `py-3` — about 72 px, and more when the
          sentence wrapped. The reference's list rows are one line with a clear
          hierarchy; five rows here now cost 200 px instead of 360, which is the whole
          difference between "what is in progress" being on the front door and being
          below the fold.

          `min-w-0` on the row AND on the sentence: the state badge and the age are
          fixed-size, so the sentence is the only element that may give way, and
          without `min-w-0` its own text sets a floor and pushes the age off the edge —
          the failure measured on four tables.

          THE FACTS ARE NOT DROPPED. They follow the sentence in the muted register;
          nothing the engine reported is removed, and a fact it did not report is still
          left out rather than zeroed.

          ⛔ AND THE SENTENCE WRAPS; IT DOES NOT CUT. The list-row height is the row's
          least height, not its only one: at 1280 px in German the sentence was 817 px in
          an 810 px box and cut itself, with the rest only on a hover title. The state
          badge and the age stay whole beside it. */}
      <Link
        to={'/sessions' as never}
        search={{ [SESSION_PARAM]: addressOf(session) } as never}
        onClick={(e) => {
          if (!onOpen || !opensInSheet(e)) return
          e.preventDefault()
          onOpen(addressOf(session))
        }}
        data-testid="home-recent-row"
        title={fullTitle}
        /* Below `sm` the row wraps: the state and the time share the first line and the
           sentence takes the full width below them — at 320 px it was one word a line
           between the badge and "4 months ago". */
        className={cn(
          'flex min-h-[var(--console-list-row-height)] min-w-0 items-center gap-2 px-3 py-1.5 outline-none',
          pull && 'pr-24',
          'transition-colors hover:bg-muted focus-visible:bg-muted max-sm:flex-wrap max-sm:gap-y-1 focus-ring',
        )}
      >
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
        <span
          data-slot="recent-row-sentence"
          className="min-w-0 flex-1 text-body text-foreground [overflow-wrap:anywhere] max-sm:order-last max-sm:basis-full"
        >
          <span>{name}</span>
          {shortId ? (
            <span className="text-muted-foreground"> {shortId}</span>
          ) : null}
          {folder && !name.includes(folder) ? (
            <span className="text-caption text-muted-foreground">
              {' · '}
              {folder}
            </span>
          ) : null}
          {facts.length > 0 ? (
            <span className="text-muted-foreground">
              {' '}
              · {facts.join(' · ')}
            </span>
          ) : null}
          {result ? (
            <span
              data-testid="home-finished-result"
              className="block text-caption text-muted-foreground"
            >
              {result}
            </span>
          ) : null}
        </span>
        <AccountBadge profileRef={session.profileRef} className="max-w-28" />
        {at ? (
          <RelTime
            ts={at}
            className="shrink-0 whitespace-nowrap text-caption text-muted-foreground max-sm:ml-auto"
          />
        ) : null}
        <ChevronRight
          aria-hidden
          className="size-4 shrink-0 text-muted-foreground"
        />
      </Link>
      {pull ? (
        // Beside the row's link, never inside it: a link holds no link.
        <a
          href={pull.url}
          target="_blank"
          rel="noopener noreferrer"
          title={t('recent.pullOpen')}
          className="absolute right-9 top-1/2 z-10 -translate-y-1/2 rounded-[6px] outline-none focus-ring"
        >
          <Tag tone="info">
            {pull.number
              ? t('recent.pull', { number: pull.number })
              : t('recent.pullBare')}
          </Tag>
        </a>
      ) : null}
    </li>
  )
}

export function RecentWork({
  sessions,
  state,
  titled = false,
  title,
  openAll = true,
  finished = false,
  pulls,
  onOpen,
  retry,
}: {
  /** Finished today: each row says its result and carries its pull request. */
  finished?: boolean
  /** The pull requests the sessions' work opened, by the run's reference. */
  pulls?: ReadonlyMap<string, SessionPull>
  /** Show the section title (Overview, where the list follows "Needs you"); otherwise it
   *  is for assistive technology only. */
  titled?: boolean
  /** The section's name; Recent work when not given. */
  title?: string
  /** End the rows with the way to every session (one list on a page carries it). */
  openAll?: boolean
  /** Tell what each session cost: only for a person the Usage place opens for,
   *  so the rows leave it out when the page does not say. */
  costs?: boolean
  /** The sessions `home-view` holds (runs and live rows merged), most recent first. */
  sessions: UnifiedSession[] | undefined
  state: TileState
  /** Opens a row's session in place (Estate's sheet); without it a row goes to Sessions. */
  onOpen?: (address: string) => void
  /** Reads the sessions again after a failed read: the failure's one way on. */
  retry?: () => void
}) {
  const { t } = useTranslation('home')
  const headingId = useId()
  const rows = (sessions ?? []).slice(0, RECENT_WORK_ROWS)
  const folderNames = useFolderNames(sessionFolderRefs(rows))
  const shared = sharedNames(rows, t('recent.untitled'), folderNames)

  return (
    <section aria-labelledby={headingId} data-testid="home-recent">
      <h2
        id={headingId}
        className={
          titled ? 'mb-1.5 text-heading font-semibold text-text' : 'sr-only'
        }
      >
        {title ?? t('recent.title')}
      </h2>
      {state === 'loading' ? (
        <div className="flex flex-col gap-3" data-testid="home-recent-loading">
          {Array.from({ length: 3 }, (_, i) => (
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </div>
      ) : state === 'unavailable' ? (
        // A failed read is NOT an empty estate, and the two must never look alike.
        <StateBlock
          state="error"
          size="panel"
          title={t('recent.unavailableTitle')}
          description={t('recent.unavailableDescription')}
          onRetry={retry}
        />
      ) : rows.length === 0 ? (
        // Its one action: Sessions, whose composer starts a session and says what a tool
        // still needs (install, sign in) before it can.
        <EmptyState
          size="panel"
          title={t('recent.emptyTitle')}
          description={t('recent.emptyDescription')}
          action={
            <Button asChild variant="secondary" size="sm">
              <Link to={'/sessions' as never}>{t('recent.emptyAction')}</Link>
            </Button>
          }
        />
      ) : (
        <>
          <ul data-testid="home-recent-rows">
            {rows.map((s) => (
              <WorkRow
                key={s.key}
                session={s}
                shared={shared}
                onOpen={onOpen}
                finished={finished}
                pull={s.runs
                  .map((run) => pulls?.get(run.run_ref))
                  .find((found) => found !== undefined)}
              />
            ))}
          </ul>
          {openAll ? (
            <div className="flex h-6 items-center justify-end">
              <Button asChild variant="ghost" size="sm">
                <Link to={'/sessions' as never} data-testid="home-recent-all">
                  {t('recent.openAll')}
                  <ArrowRight />
                </Link>
              </Button>
            </div>
          ) : null}
        </>
      )}
    </section>
  )
}
