// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useRouterState } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { STATE_SENTENCE, STATE_TITLE } from '@/components/ui/empty-state'
import { PageHeader } from '@/components/ui/page-header'
import { ForbiddenState } from '@/components/ui/error-state'
import { Spinner } from '@/components/ui/spinner'
import { useMemberApprovals } from '@/features/governance/use-pending-approvals'
import {
  useRouteAccess,
  type RouteAccess,
} from '@/features/navigation/authorization'
import { viewDescription, viewLabel } from '@/features/navigation/model'
import { useViewOpens } from '@/features/navigation/places'
import { PermittedVisit } from '@/features/navigation/permitted-visit'
import { PLACED_MODULES } from '@/features/module-spec.gen'
import type { FeatureView } from '@/features/registry'
import { useAuth } from '@/lib/auth/context'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useStoredOnlyView } from '@/features/console/commercial-edition'
import { StoredOnlyContext } from '@/features/console/stored-only'
import { cn } from '@/lib/utils'
import { moduleOfView, useModuleEnabled } from '@/stores/modules'
import { topBarLabel } from './document-title'
import { ModuleOffPage } from './module-off-page'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { EditionRefusalNote, QueryErrorState } from './query-error-state'
import { frameFor } from './page-frames'
import { APPROVALS_SECTION } from './shell-sections'
import { SystemAdminOnly } from './system-admin-only'
// ⛔ THE GATE'S SENTENCES ARE FOUNDATION WORDS (`errors:access.*`). Every route renders this
//    gate, so what it imports is in the startup graph: it used to import the communications
//    bundle for these eight sentences, 684 KB of JSON in eleven languages before the first
//    paint. The foundation loads the active language only and is registered before
//    any route renders, so the sentences can never resolve to raw keys.

/**
 * RequirePermission gates a route's content on the authority the ENGINE established for
 * this view. With nothing declared it renders the content; otherwise it renders what was
 * actually established, and only a positive lets the child mount.
 *
 * It receives the WHOLE VIEW rather than a permission string, and reads the location
 * itself, because a route's answer is not always one permission:
 *
 *   · an ordinary view still resolves `can(view.permission)` — deep-linking is RBAC-checked
 *     and not merely hidden in the nav, exactly as before;
 *   · a view that declares a capability asks the engine's registered question, and its url
 *     decides WHICH question: a valid entity deep link asks that entity's own operation and
 *     may render it while the collection is refused, without fetching the collection.
 *
 * ⛔ FOUR OUTCOMES, NOT TWO, AND UNKNOWN IS NEVER FORBIDDEN. Rendering "you do not have
 *    permission" for an answer the console could not establish is a false statement about
 *    the operator's authority: it sends someone to ask for access they may already hold.
 *    Pending says it is checking, an established refusal is the calm Forbidden this route
 *    always had, a concealed non-verdict is NEUTRAL — it asserts no denial, no missing
 *    target, no outage and no missing read — and a local failure is retryable.
 *
 * ⛔ AND THE NEUTRAL STATE DOES NOT REUSE THE EXISTING "unavailable" COPY, which says the
 *    engine could not look. For `undisclosed` the engine looked and declined to say; that
 *    text would be a diagnosis, and the concealment exists precisely so there is none.
 */
export function RequirePermission({
  view,
  children,
}: {
  view: FeatureView
  children: ReactNode
}) {
  const { t } = useTranslation()
  const search = useRouterState({ select: (s) => s.location.searchStr })
  const route = useRouteAccess(view, search)
  // The approvals page answers a person of role `member` too: the link that told them their
  // group is asked opens it (governance-view.tsx shows them the queue alone).
  const member = useMemberApprovals() && view.id === APPROVALS_SECTION.view
  const access: RouteAccess = member ? { ...route, kind: 'permitted' } : route
  const moduleOn = useModuleEnabled()(view.permission, view.id)
  const serverInfo = useServerInfo()
  // A view placed above the edition held here (registry `minEdition`, the module spec's for
  // a built-in module) says the whole edition line in its place, to whoever may open it and
  // reaches its address: always where nothing it stores reads below its edition; where it
  // does, while its module is off, since turning that on opens no edition. The open read of
  // every edition (`listedBelow`) never says it: turning its module on opens it. Navigation
  // offers it only as a closed row (BusinessRows). The line names a placed module as the
  // engine's refusal does.
  const edition = useViewOpens()(view, moduleOn) ? undefined : view.minEdition
  const module = moduleOfView(view.permission, view.id)
  // A view placed by one route of its module names that route's capability, as the engine's
  // refusal does; a view placed with its module names the module.
  const capability =
    module && Object.hasOwn(PLACED_MODULES, module)
      ? module
      : view.placedRoute?.capability
  const lineCapability = capability ?? view.id
  // It opened below its edition for what it stores: the line stands above the page, and the
  // page offers its reads and removals only (features/console/stored-only.ts).
  const storedOnly = useStoredOnlyView()(view)
  const storedEdition = storedOnly && !edition ? view.minEdition : undefined
  const editionNote =
    view.minEdition && !serverInfo.isSuccess ? (
      serverInfo.isError ? (
        <QueryErrorState
          error={serverInfo.error}
          retry={() => void serverInfo.refetch()}
        />
      ) : (
        <CheckingNotice />
      )
    ) : edition ? (
      <EditionRefusalNote
        refusal={{ edition, capability: lineCapability, message: '' }}
        whole
      />
    ) : null
  // ⛔ ONE POSITION, ALWAYS THE SAME ONE, AND ALWAYS AROUND THE ANSWER THIS GATE ALREADY
  //    DECIDED. A view may declare a continuity boundary (registry `continuity`); it is
  //    mounted here, wrapping `body` below — the protected children when they are
  //    permitted, this gate's own notice in every other state. Three properties follow,
  //    and all three are why the wrapper sits OUTSIDE the decision rather than inside it:
  //
  //      · the boundary never receives the protected tree without an admission, so it
  //        cannot mount, reveal or resume it;
  //      · nothing can hand it a fabricated `permitted` — the decision is computed here,
  //        from the engine's own answer, and is passed to it as information only;
  //      · its element position does not change with the answer, so React keeps ONE
  //        instance across the teardown and rebuild that a budget edge causes. That is the
  //        entire point: the subtree dies every few seconds and the boundary does not.
  //
  //    A view that declares nothing renders exactly what it rendered before.
  const Continuity = view.continuity
  const notice =
    access.kind === 'permitted' ? (
      editionNote
    ) : access.kind === 'checking' ? (
      <CheckingNotice />
    ) : access.kind === 'forbidden' ? (
      <ForbiddenNotice
        systemOnly={view.permission === 'system:admin'}
        page={viewLabel(t, view.id)}
        feature={view.id}
      />
    ) : access.globalAccount ? (
      <GlobalAccountNotice />
    ) : (
      <NeutralNotice undisclosed={access.kind === 'undisclosed'} />
    )
  // A notice stands in for the whole view, so it keeps the page's one heading: the view's own
  // label, as All areas and the palette name it. Without it the page had no h1 at all.
  // A view whose module is off has a calm page of its own, with its own heading, once the
  // person is established as allowed. A refusal, or an answer not established yet, outranks
  // it: a person who may not open the view is told nothing about its module.
  // A label the top bar already says (Security under Security) stays the h1 for assistive
  // technology and is not painted twice.
  const label = viewLabel(t, view.id)
  const titleHidden = label === topBarLabel(t, view.path)
  // A view the edition does not hold says so first: turning its module on cannot open it.
  const standIn =
    !moduleOn && access.kind === 'permitted' && !editionNote ? (
      <ModuleOffPage view={view} titleHidden={titleHidden} />
    ) : notice ? (
      <>
        <PageHeader
          title={label}
          titleHidden={titleHidden}
          // The line says the edition; the page's own sentence says what that edition adds.
          description={
            edition && notice === editionNote
              ? viewDescription(t, view.id) || undefined
              : undefined
          }
        />
        {notice}
      </>
    ) : null
  // The work frame carries no padding and no scroller of its own (page-frames.tsx).
  const work = frameFor(view.path) === 'work'
  const body =
    standIn && work ? (
      <div className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4">
        {standIn}
      </div>
    ) : standIn ? (
      standIn
    ) : (
      <>
        {storedEdition ? (
          <EditionRefusalNote
            refusal={{
              edition: storedEdition,
              capability: lineCapability,
              message: '',
            }}
            readsBelow
            whole
            className={cn('shrink-0', work && 'px-4')}
          />
        ) : member ? null : (
          <ReadOnlyNotice view={view} />
        )}
        <StoredOnlyContext value={storedEdition !== undefined}>
          {children}
        </StoredOnlyContext>
        <PermittedVisit id={view.id} />
      </>
    )
  return Continuity ? (
    <Continuity
      admitted={access.kind === 'permitted' && !editionNote}
      access={access.observed}
    >
      {body}
    </Continuity>
  ) : (
    body
  )
}

/** One plain sentence above a page this person may read and holds nothing to change. */
function ReadOnlyNotice({ view }: { view: FeatureView }) {
  const { t } = useTranslation('nav')
  const { can } = useAuth()
  if (!view.changes || view.changes.some((c) => can(c.permission))) return null
  return (
    <p
      data-slot="read-only-notice"
      className={cn(
        'shrink-0 text-caption text-muted-foreground',
        // The work frame carries no padding of its own (page-frames.tsx).
        frameFor(view.path) === 'work' ? 'px-4 py-2' : 'pt-1 pb-3',
      )}
    >
      {t('readOnlyNotice')}
    </p>
  )
}

/** No answer yet. It says so and keeps its place; it is never rendered as a refusal. */
function CheckingNotice() {
  const { t } = useTranslation('errors')
  return (
    <div
      data-slot="capability-checking"
      className="flex min-h-[60vh] items-center justify-center"
      role="status"
      aria-live="polite"
    >
      {/* The notice is the one live region: the spinner's own status would say it twice. */}
      <Spinner aria-hidden="true" />
      <span className="ml-3 text-body text-muted-foreground">
        {t('access.checking')}
      </span>
    </div>
  )
}

/** Who grants access to a person refused here: whoever holds membership:write with a role
 * that covers theirs (core/auth RoleCovers). An administrator cannot widen another
 * administrator past their own role, and an owner is helped only by another owner. */
function grantorKey(role: string): string {
  if (role === 'owner') return 'forbidden.grantedByAnotherOwner'
  if (role === 'admin') return 'forbidden.grantedByOwner'
  return 'forbidden.grantedByOwnerOrAdmin'
}

/** The one case that may be shown as a refusal: the engine decided and said so. A deep link
 * only (the navigation never shows this door): it names the page, the person's role and who
 * grants access ( V3), and offers «Request access», which the engine records
 * ( V5).*/
export function ForbiddenNotice({
  systemOnly,
  page,
  feature,
}: {
  systemOnly: boolean
  page: string
  feature: string
}) {
  const { t } = useTranslation(['errors', 'auth'])
  const { activeRole } = useAuth()
  const RequestAccess = EDITION_SLOTS.RequestAccess
  // The system-administrator notice is the same banner under the page heading everywhere;
  // only the generic refusal is a centered state of its own.
  if (systemOnly) return <SystemAdminOnly />
  // A refusal does not establish its cause: confinement and scoped decisions also apply.
  const role = activeRole
    ? t(`auth:roles.${activeRole}`, { defaultValue: activeRole })
    : null
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <ForbiddenState
        title={t('forbidden.notInRole', { page })}
        description={
          activeRole
            ? `${t('forbidden.roleExcludes', { page, role })} ${t(grantorKey(activeRole))}`
            : t('forbidden.noRole', { page })
        }
      >
        {RequestAccess && <RequestAccess feature={feature} />}
      </ForbiddenState>
    </div>
  )
}

/**
 * The known unsupported global-account family: the declared question was never submitted,
 * so there is no answer, no cadence and nothing to retry. It says which account can ask —
 * and nothing else. It does not claim a refusal, an outage, a retry in progress, or that
 * a member account would be admitted; whether it is, is the engine's to answer once a
 * member asks.
 */
function GlobalAccountNotice() {
  const { t } = useTranslation('errors')
  return (
    <div
      data-slot="capability-global-account"
      className="flex min-h-[60vh] items-center justify-center"
      role="status"
      aria-live="polite"
    >
      <div className="flex max-w-[480px] flex-col items-center gap-2 text-center">
        <p className={STATE_TITLE}>{t('access.globalAccountTitle')}</p>
        <p className={STATE_SENTENCE}>{t('access.globalAccountBody')}</p>
      </div>
    </div>
  )
}

/**
 * `undisclosed` and `unavailable` share this shape, this cadence and this posture; they
 * differ only in whose limit is being reported — the engine declined to disclose, or this
 * console could not establish an answer. Neither names a cause.
 */
function NeutralNotice({ undisclosed }: { undisclosed: boolean }) {
  const { t } = useTranslation('errors')
  return (
    <div
      data-slot={
        undisclosed ? 'capability-undisclosed' : 'capability-unavailable'
      }
      className="flex min-h-[60vh] items-center justify-center"
      role="status"
      aria-live="polite"
    >
      <div className="flex max-w-[480px] flex-col items-center gap-2 text-center">
        <p className={STATE_TITLE}>
          {t(
            undisclosed ? 'access.undisclosedTitle' : 'access.unavailableTitle',
          )}
        </p>
        <p className={STATE_SENTENCE}>
          {t(undisclosed ? 'access.undisclosedBody' : 'access.unavailableBody')}
        </p>
        <p
          data-slot="capability-retry"
          className="text-caption text-muted-foreground"
        >
          {t('access.retrying')}
        </p>
      </div>
    </div>
  )
}
