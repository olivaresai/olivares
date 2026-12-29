// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import {
  Box,
  FileLock,
  Folder,
  Gauge,
  ListTree,
  type LucideIcon,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AppLink } from '@/components/ui/app-link'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { StatusChip } from '@/components/ui/status-chip'
import { Tile } from '@/components/ui/tile'
import { attestationApi, attestationKeys } from '@/features/attestation/api'
import '@/features/attestation/i18n'
import {
  commercialEdition,
  editionCovers,
} from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import {
  KillSwitchBox,
  useKillSwitchPage,
} from '@/features/killswitch/killswitch-box'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import { ApiError } from '@/lib/api/errors'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import { localeTag } from '@/lib/i18n'
import { cn } from '@/lib/utils'
import {
  postureApi,
  postureKeys,
  readPosture,
  type EnforcementPoint,
  type SecurityPosture,
} from './api'
import './i18n'

type Tone = 'success' | 'warning' | 'danger' | 'neutral'

function Row({
  name,
  sentence,
  state,
  tone,
  listItem = false,
}: {
  name: string
  sentence: string
  state: string
  tone: Tone
  listItem?: boolean
}) {
  return (
    <BoxedListRow
      role={listItem ? 'listitem' : undefined}
      className="grid grid-cols-1 gap-1 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center"
    >
      <div className="min-w-0">
        <p className="text-body font-medium text-text">{name}</p>
        <p className="text-caption text-text-2">{sentence}</p>
      </div>
      <Badge variant={tone} className="justify-self-start sm:justify-self-end">
        {state}
      </Badge>
    </BoxedListRow>
  )
}

/**
 * The posture of this installation, from the engine's one read (GET /v1/security/posture).
 * It leads with what holds every session on this server and, beside it, the kill switch;
 * then the checks while agents work with their latest refusals, how people sign in, the
 * signed record and what is installed. Every edition shows it, and it says only what the
 * engine answered: a part it did not report is left out, never guessed.
 */
export function PostureCard() {
  const { t } = useTranslation('posture')
  const { activeTenant } = useAuth()
  const killSwitch = useKillSwitchPage()
  const posture = useQuery({
    queryKey: postureKeys.posture(activeTenant),
    queryFn: ({ signal }) => postureApi.get({ tenant: activeTenant, signal }),
  })
  const read = posture.isError ? undefined : posture.data
  return (
    <section aria-labelledby="posture-title" className="flex flex-col gap-4">
      <h2 id="posture-title" className="sr-only">
        {t('title')}
      </h2>
      <div
        className={cn(
          'grid items-start gap-4',
          killSwitch && 'lg:grid-cols-[minmax(0,1fr)_20rem]',
        )}
      >
        {read ? (
          <HoldsEverySession confinement={readPosture(read).confinement} />
        ) : posture.isError ? (
          <QueryErrorState
            error={posture.error}
            retry={() => void posture.refetch()}
          />
        ) : (
          <p className="text-body text-text-2">{t('loading')}</p>
        )}
        {/* It never waits on the posture: an emergency stop waits on no read. */}
        {killSwitch ? <KillSwitchBox href={killSwitch.path} /> : null}
      </div>
      {read ? <PostureRows posture={read} /> : null}
    </section>
  )
}

const CHIP = {
  success: 'ok',
  warning: 'warn',
  danger: 'bad',
  neutral: 'neutral',
} as const satisfies Record<Tone, string>

/** One thing that holds a session here: what it is, its state on this server in a word, and
 * what that means for the session. */
function Wall({
  icon: Icon,
  name,
  sentence,
  state,
  tone,
}: {
  icon: LucideIcon
  name: string
  sentence: string
  state: string
  tone: Tone
}) {
  return (
    <li className="flex min-w-0 items-start gap-3">
      <Tile>
        <Icon />
      </Tile>
      <div className="flex min-w-0 flex-col gap-0.5">
        <p className="text-body font-medium text-text">{name}</p>
        <StatusChip tone={CHIP[tone]}>{state}</StatusChip>
        <p className="text-caption [overflow-wrap:anywhere] text-text-2">
          {sentence}
        </p>
      </div>
    </li>
  )
}

/**
 * What holds every session ON THIS SERVER, as its engine reports it: the folder, the files it
 * may not change, its own processes, its memory and tasks, and a container of its own. The
 * engine reports no more than these, so the card names no more. A host check the engine has
 * not made says nothing.
 */
function HoldsEverySession({
  confinement,
}: {
  confinement: SecurityPosture['confinement']
}) {
  const { t } = useTranslation('posture')
  const refused = confinement?.launches_refused === true
  const folder = confinement?.folder.mode === 'landlock'
  const container = confinement?.available.includes('container') === true
  // Said only where a session can start at all (launches_refused comes first).
  const mounts = refused ? undefined : confinement?.mounts
  // On a server of two or more people no session starts without it.
  const view = refused ? undefined : confinement?.process_view
  // What allows them; one setting often allows both, and is then said once.
  const remedies = [
    ...new Set(
      [mounts, view].map((check) =>
        check && check.state !== 'given' ? check.remedy : '',
      ),
    ),
  ].filter(Boolean)
  const ceilings = confinement?.ceilings
  return (
    <Card tone={refused || mounts?.state === 'unanswered' ? 'bad' : undefined}>
      <CardHeader>
        <div className="flex min-w-0 flex-col gap-1">
          <CardTitle as="h3">{t('walls.title')}</CardTitle>
          <CardDescription>{t('walls.description')}</CardDescription>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {confinement ? (
          <ul className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
            <Wall
              icon={Folder}
              name={t('walls.folder')}
              sentence={
                refused
                  ? t('confinement.refused', {
                      reason: confinement.folder.reason,
                    })
                  : folder
                    ? t('confinement.folder')
                    : t('confinement.unconfined')
              }
              state={
                refused
                  ? t('state.refused')
                  : folder
                    ? t('state.on')
                    : t('state.off')
              }
              tone={refused ? 'danger' : folder ? 'success' : 'warning'}
            />
            {mounts && mounts.state !== 'unknown' ? (
              <Wall
                icon={FileLock}
                name={t('walls.readOnly')}
                sentence={
                  mounts.state === 'given'
                    ? t('confinement.mountsGiven')
                    : t(
                        mounts.state === 'refused'
                          ? 'confinement.mountsRefused'
                          : 'confinement.mountsUnanswered',
                        { reason: mounts.reason },
                      )
                }
                state={
                  mounts.state === 'given'
                    ? t('state.on')
                    : mounts.state === 'refused'
                      ? t('state.refusedByHost')
                      : t('state.refused')
                }
                tone={
                  mounts.state === 'given'
                    ? 'success'
                    : mounts.state === 'refused'
                      ? 'warning'
                      : 'danger'
                }
              />
            ) : null}
            {view && view.state !== 'unknown' ? (
              <Wall
                icon={ListTree}
                name={t('walls.processes')}
                sentence={
                  view.state === 'given'
                    ? t('confinement.processViewGiven')
                    : t('confinement.processViewRefused', {
                        reason: view.reason,
                      })
                }
                state={
                  view.state === 'given'
                    ? t('state.on')
                    : t('state.refusedByHost')
                }
                tone={view.state === 'given' ? 'success' : 'warning'}
              />
            ) : null}
            {ceilings ? (
              <Wall
                icon={Gauge}
                name={t('ceilings.name')}
                sentence={
                  ceilings.state === 'missing' || ceilings.state === 'shared'
                    ? t(`ceilings.${ceilings.state}`, {
                        reason: ceilings.reason,
                      })
                    : t(`ceilings.${ceilings.state}`)
                }
                state={t(`state.ceilings.${ceilings.state}`)}
                tone={
                  ceilings.state === 'applied'
                    ? 'success'
                    : ceilings.state === 'unknown'
                      ? 'neutral'
                      : 'warning'
                }
              />
            ) : null}
            {refused ? null : (
              <Wall
                icon={Box}
                name={t('walls.container')}
                sentence={
                  container
                    ? t('confinement.container')
                    : t('confinement.native')
                }
                state={
                  container ? t('state.onRequest') : t('state.notAvailable')
                }
                tone="neutral"
              />
            )}
          </ul>
        ) : (
          <p className="text-body text-text-2">{t('confinement.unknown')}</p>
        )}
        {remedies.map((remedy) => (
          <p
            key={remedy}
            className="text-body [overflow-wrap:anywhere] text-text"
          >
            {t('hostRefusal.remedy', { remedy })}
          </p>
        ))}
      </CardContent>
    </Card>
  )
}

/** One fact of this server in a card: its name, its state in a word, one sentence, and the
 * page that holds the rest. */
function FactCard({
  title,
  description,
  state,
  tone,
  link,
  children,
}: {
  title: string
  description?: string
  state?: string
  tone?: Tone
  link?: { href: string; label: string }
  children: ReactNode
}) {
  return (
    <Card tone={tone === 'danger' ? 'bad' : undefined}>
      <CardHeader>
        <div className="flex min-w-0 flex-col gap-1">
          <CardTitle as="h3">{title}</CardTitle>
          {description ? (
            <CardDescription>{description}</CardDescription>
          ) : null}
        </div>
        {state ? (
          <StatusChip tone={CHIP[tone ?? 'neutral']} className="shrink-0">
            {state}
          </StatusChip>
        ) : null}
      </CardHeader>
      <CardContent>
        <div className="flex flex-col gap-3 text-body text-text-2">
          {children}
          {link ? (
            <p className="text-caption text-text">
              <AppLink
                href={link.href}
                className="underline underline-offset-2"
              >
                {link.label}
              </AppLink>
            </p>
          ) : null}
        </div>
      </CardContent>
    </Card>
  )
}

function PostureRows({ posture }: { posture: SecurityPosture }) {
  const { t } = useTranslation('posture')
  const { signIn, audit, enforcement } = readPosture(posture)
  const { navigable } = useViewAccess()
  const auditPage = viewById('audit')
  const asks = signIn?.admin_step_up_asks
  const ssoSentence = !signIn?.sso_configured
    ? t('signIn.passwordOnly')
    : signIn.sso_required
      ? t('signIn.ssoRequired')
      : signIn.sso_required_saved
        ? t('signIn.ssoRequiredUnenforced')
        : t('signIn.ssoOptional')
  const stepUpSentence =
    asks === 'none'
      ? t('signIn.noStepUp')
      : t('signIn.stepUp', { method: t(`signIn.method.${asks}`) })
  return (
    <>
      <section aria-labelledby="posture-checks" className="flex flex-col gap-2">
        <h3 id="posture-checks" className="text-body-l font-semibold text-text">
          {t('checks.title')}
        </h3>
        <PostureFigures enforcement={enforcement} />
        <EnforcementSplit enforcement={enforcement} />
      </section>
      <div className="grid items-start gap-4 md:grid-cols-2">
        <FactCard
          title={t('audit.name')}
          description={t('audit.description')}
          state={
            !audit
              ? t('state.unknown')
              : audit.ok
                ? t('state.intact')
                : t('state.broken')
          }
          tone={!audit ? 'neutral' : audit.ok ? 'success' : 'danger'}
          link={
            auditPage && navigable(auditPage)
              ? { href: auditPage.path, label: t('audit.open') }
              : undefined
          }
        >
          <p>
            {!audit
              ? t('audit.unknown')
              : !audit.chain_ok || audit.checkpoint_status === 'failed'
                ? t('audit.broken')
                : audit.checkpoint_status === 'pending'
                  ? t('audit.pending', { count: audit.checked })
                  : t('audit.attested', {
                      count: audit.checked,
                      seq: audit.latest_attested_seq,
                    })}
          </p>
        </FactCard>
        <Installed />
        <FactCard
          title={t('signIn.name')}
          state={
            !signIn
              ? t('state.unknown')
              : asks === 'none'
                ? t('state.basic')
                : t('state.stepUp')
          }
          tone={!signIn ? 'neutral' : asks === 'none' ? 'warning' : 'success'}
        >
          <p>
            {signIn ? `${ssoSentence} ${stepUpSentence}` : t('signIn.unknown')}
          </p>
        </FactCard>
      </div>
    </>
  )
}

const VERIFIED = ['verified_rehearsal', 'verified_production']

/**
 * What is installed, from the engine's own verdict on the signed evidence of each component
 * (GET /v1/attestation/components, the read of the supply chain page). The console verifies
 * nothing itself. Drawn only where that page opens; a refused read draws nothing.
 */
function Installed() {
  const { t } = useTranslation(['posture', 'attestation'])
  const { activeTenant } = useAuth()
  const { navigable } = useViewAccess()
  const view = viewById('attestation')
  const page = activeTenant && view && navigable(view) ? view : undefined
  const query = useQuery({
    queryKey: attestationKeys.components(activeTenant),
    queryFn: ({ signal }) => attestationApi.components(signal),
    enabled: !!page,
  })
  if (!page || query.isPending) return null
  if (
    query.error instanceof ApiError &&
    query.error.isForbidden &&
    !query.error.isStepUpRequired
  )
    return null
  // An answer without its list (a proxy's page, an older engine) has nothing to say.
  const parts = Array.isArray(query.data?.components)
    ? query.data.components
    : []
  const engine = parts.find((c) => c.kind === 'engine')
  const others = (['connector', 'tool', 'mcp_server'] as const).flatMap(
    (kind) => {
      const of = parts.filter((c) => c.kind === kind)
      return of.length > 0
        ? [
            {
              kind,
              count: of.length,
              verified: of.filter((c) => VERIFIED.includes(c.status)).length,
            },
          ]
        : []
    },
  )
  if (!query.isError && parts.length === 0) return null
  const verified = !!engine && VERIFIED.includes(engine.status)
  return (
    <FactCard
      title={t('posture:installed.title')}
      description={t('posture:installed.description')}
      state={
        query.isError || !engine
          ? undefined
          : t(`attestation:supply.status.${engine.status}`)
      }
      tone={
        verified
          ? 'success'
          : engine?.status === 'mismatch'
            ? 'danger'
            : 'neutral'
      }
      link={
        query.isError
          ? undefined
          : { href: page.path, label: t('posture:installed.open') }
      }
    >
      {query.isError ? (
        <QueryErrorState
          error={query.error}
          retry={() => void query.refetch()}
        />
      ) : (
        <>
          {engine ? (
            <div className="flex flex-col gap-0.5">
              <p className="text-text">
                {[engine.name, engine.version].filter(Boolean).join(' ')}
              </p>
              {engine.reason !== 'ok' ? (
                <p className="text-caption">
                  {t(`attestation:supply.reason.${engine.reason}`)}
                </p>
              ) : null}
            </div>
          ) : null}
          {others.length > 0 ? (
            <ul className="flex flex-col divide-y divide-line">
              {others.map(({ kind, count, verified: ok }) => (
                <li
                  key={kind}
                  className="flex flex-wrap items-baseline justify-between gap-x-4 py-1.5"
                >
                  <span className="text-text">
                    {t(`posture:installed.${kind}`, { count })}
                  </span>
                  <span className="text-caption">
                    {t('posture:installed.verified', { n: ok, total: count })}
                  </span>
                </li>
              ))}
            </ul>
          ) : null}
        </>
      )}
    </FactCard>
  )
}

type Enforcement = SecurityPosture['enforcement']

/** «Part of Olivares AI Engineer»: the edition that holds what this one does not. */
function useEditionName() {
  const { t } = useTranslation('posture')
  return (edition: string | undefined) =>
    t(`edition.${edition ?? 'engineer'}`, { defaultValue: edition })
}

/** The points named as one list in the console language («A, B, and C»). */
function pointList(ids: string[], t: TFunction<'posture'>, lang: string) {
  const names = ids.map((id) => t(`points.${id}`))
  return new Intl.ListFormat(localeTag(lang), { type: 'conjunction' }).format(
    names,
  )
}

/** What «Blocks today» counts: the points that keep a count, since midnight UTC, and, when a
 * point that is on keeps none, that the total is partial and which point it leaves out. */
function blocksCaption(
  enforcement: Enforcement,
  t: TFunction<'posture'>,
  lang: string,
): string {
  if (!enforcement) return t('figures.sinceMidnight')
  const counted = enforcement.points
    .filter((p) => typeof p.blocks_today === 'number')
    .map((p) => p.id)
  const from = counted.length
    ? t('figures.blocksFrom', { points: pointList(counted, t, lang) })
    : t('figures.sinceMidnight')
  const uncounted = enforcement.uncounted_points ?? []
  return uncounted.length
    ? `${t('figures.blocksPartial', { points: pointList(uncounted, t, lang) })} ${from}`
    : from
}

/** The figures strip. An unknown answer says so and never shows a zero. */
function PostureFigures({ enforcement }: { enforcement: Enforcement }) {
  const { t, i18n } = useTranslation('posture')
  const unknown = t('state.unknown')
  return (
    <div role="group" aria-label={t('figures.label')}>
      <StatGrid>
        <MetricStat
          label={t('figures.blocksToday')}
          value={enforcement?.blocks_today ?? unknown}
          caption={blocksCaption(enforcement, t, i18n.language)}
        />
        <MetricStat
          label={t('figures.pointsOn')}
          value={
            enforcement
              ? t('figures.ofTotal', {
                  on: enforcement.points_on,
                  total: enforcement.points.length,
                })
              : unknown
          }
          caption={t('figures.pointsCaption')}
        />
        <GuardrailsFigure />
      </StatGrid>
    </div>
  )
}

function GuardrailsFigure() {
  const { t } = useTranslation('posture')
  const editionName = useEditionName()
  const info = useServerInfo()
  const Figure = EDITION_SLOTS.postureGuardrails
  if (
    Figure &&
    info.isSuccess &&
    editionCovers(commercialEdition(info.data), 'engineer')
  )
    return <Figure />
  const edition = editionName('engineer')
  return (
    <MetricStat
      label={t('figures.guardrailsOn')}
      value={edition}
      caption={t('figures.partOf', { edition })}
    />
  )
}

/** The enforcement points with their state, beside the recent blocks. */
function EnforcementSplit({ enforcement }: { enforcement: Enforcement }) {
  const { t } = useTranslation('posture')
  if (!enforcement)
    return <p className="text-body text-text-2">{t('points.unknown')}</p>
  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
      <section
        aria-labelledby="posture-points"
        className="flex min-w-0 flex-col gap-2"
      >
        <h4 id="posture-points" className="text-body font-semibold text-text">
          {t('points.title')}
        </h4>
        <BoxedList role="list">
          {enforcement.points.map((point) => (
            <PointRow key={point.id} point={point} />
          ))}
        </BoxedList>
      </section>
      <RecentBlocks enforcement={enforcement} />
    </div>
  )
}

function PointRow({ point }: { point: EnforcementPoint }) {
  const { t } = useTranslation('posture')
  const editionName = useEditionName()
  const name = t(`points.${point.id}`)
  if (point.state === 'not_in_edition')
    return (
      <Row
        listItem
        name={name}
        sentence={t('figures.partOf', { edition: editionName(point.edition) })}
        state={editionName(point.edition)}
        tone="neutral"
      />
    )
  return (
    <Row
      listItem
      name={name}
      sentence={
        typeof point.blocks_today !== 'number'
          ? t('points.noCount')
          : t('points.blocks', { count: point.blocks_today })
      }
      state={point.state === 'on' ? t('state.on') : t('state.off')}
      tone={point.state === 'on' ? 'success' : 'neutral'}
    />
  )
}

function RecentBlocks({
  enforcement,
}: {
  enforcement: NonNullable<Enforcement>
}) {
  const { t } = useTranslation('posture')
  const blocks = enforcement.recent_blocks
  return (
    <section
      aria-labelledby="posture-recent"
      className="flex min-w-0 flex-col gap-2"
    >
      <h4 id="posture-recent" className="text-body font-semibold text-text">
        {t('recent.title')}
      </h4>
      {blocks === null ? (
        <p className="text-body text-text-2">{t('recent.unknown')}</p>
      ) : blocks.length === 0 ? (
        <p className="text-body text-text-2">{t('recent.empty')}</p>
      ) : (
        <BoxedList role="list">
          {blocks.map((block) => (
            <BoxedListRow
              key={block.seq}
              role="listitem"
              className="grid grid-cols-1 gap-0.5"
            >
              {block.tool ? (
                <p className="min-w-0 truncate font-mono text-mono text-text">
                  {block.tool}
                </p>
              ) : (
                <p className="min-w-0 truncate text-body text-text-2">
                  {t('recent.unnamed')}
                </p>
              )}
              <p className="text-caption text-text-2">
                {t('recent.by', {
                  point: t(`points.${block.point}`),
                  actor: block.actor,
                })}
              </p>
              <p className="text-caption text-text-3">
                {formatDateTime(block.occurred_at)}
              </p>
            </BoxedListRow>
          ))}
        </BoxedList>
      )}
    </section>
  )
}
