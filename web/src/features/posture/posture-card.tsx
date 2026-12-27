// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import {
  commercialEdition,
  editionCovers,
} from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import { localeTag } from '@/lib/i18n'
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
 * The posture of this installation, from the engine's one read (GET /v1/security/posture):
 * the figures (blocks today, enforcement points on, guardrails on), how a session is
 * confined, how a person signs in, whether the evidence ledger holds, and the enforcement
 * points beside their recent blocks. Every edition shows it; it changes nothing.
 */
export function PostureCard() {
  const { t } = useTranslation('posture')
  const { activeTenant } = useAuth()
  const posture = useQuery({
    queryKey: postureKeys.posture(activeTenant),
    queryFn: ({ signal }) => postureApi.get({ tenant: activeTenant, signal }),
  })
  if (posture.isError)
    return (
      <QueryErrorState
        error={posture.error}
        retry={() => void posture.refetch()}
      />
    )
  if (posture.isPending)
    return <p className="text-body text-text-2">{t('loading')}</p>
  return <PostureRows posture={posture.data} />
}

function PostureRows({ posture }: { posture: SecurityPosture }) {
  const { t } = useTranslation('posture')
  const { confinement, signIn, audit, enforcement } = readPosture(posture)
  const container = confinement?.available.includes('container') === true
  const folder = confinement?.folder.mode === 'landlock'
  // Said only where a session can start at all (confinement.launches_refused comes first).
  const mounts = confinement?.mounts?.state
  const mountsLimited = mounts === 'refused' || mounts === 'unanswered'
  // On a server of two or more people no session starts without it.
  const viewRefused = confinement?.process_view?.state === 'refused'
  // What allows them; one setting often allows both, and is then said once.
  const remedies = [
    ...new Set([
      mountsLimited ? confinement?.mounts.remedy : '',
      viewRefused ? confinement?.process_view.remedy : '',
    ]),
  ].filter(Boolean)
  const asks = signIn?.admin_step_up_asks
  // Confinement, in the order a person needs it: whether a session can start at all,
  // then what holds it (its folder, a container).
  const confinementSentence =
    confinement === null
      ? t('confinement.unknown')
      : confinement.launches_refused
        ? t('confinement.refused', { reason: confinement.folder.reason })
        : [
            folder ? t('confinement.folder') : t('confinement.unconfined'),
            container ? t('confinement.container') : t('confinement.native'),
            ...(mountsLimited
              ? [
                  t(
                    mounts === 'refused'
                      ? 'confinement.mountsRefused'
                      : 'confinement.mountsUnanswered',
                    { reason: confinement.mounts.reason },
                  ),
                ]
              : []),
            ...(viewRefused
              ? [
                  t('confinement.processViewRefused', {
                    reason: confinement.process_view.reason,
                  }),
                ]
              : []),
            ...remedies.map((remedy) => t('hostRefusal.remedy', { remedy })),
          ].join(' ')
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
  const signInSentence = signIn
    ? `${ssoSentence} ${stepUpSentence}`
    : t('signIn.unknown')
  return (
    <section aria-labelledby="posture-title" className="flex flex-col gap-2">
      <h2 id="posture-title" className="text-body-l font-semibold text-text">
        {t('title')}
      </h2>
      <PostureFigures enforcement={enforcement} />
      <BoxedList>
        <Row
          name={t('confinement.name')}
          sentence={confinementSentence}
          state={
            confinement === null
              ? t('state.unknown')
              : confinement.launches_refused
                ? t('state.refused')
                : container
                  ? t('state.contained')
                  : folder
                    ? t('state.folder')
                    : t('state.hostOnly')
          }
          tone={
            confinement === null
              ? 'neutral'
              : confinement.launches_refused
                ? 'danger'
                : (folder || container) && !mountsLimited && !viewRefused
                  ? 'success'
                  : 'warning'
          }
        />
        {confinement !== null && (
          <Row
            name={t('ceilings.name')}
            sentence={
              confinement.ceilings.state === 'missing' ||
              confinement.ceilings.state === 'shared'
                ? t(`ceilings.${confinement.ceilings.state}`, {
                    reason: confinement.ceilings.reason,
                  })
                : t(`ceilings.${confinement.ceilings.state}`)
            }
            state={t(`state.ceilings.${confinement.ceilings.state}`)}
            tone={
              confinement.ceilings.state === 'applied'
                ? 'success'
                : confinement.ceilings.state === 'unknown'
                  ? 'neutral'
                  : 'warning'
            }
          />
        )}
        <Row
          name={t('signIn.name')}
          sentence={signInSentence}
          state={
            !signIn
              ? t('state.unknown')
              : asks === 'none'
                ? t('state.basic')
                : t('state.stepUp')
          }
          tone={!signIn ? 'neutral' : asks === 'none' ? 'warning' : 'success'}
        />
        <Row
          name={t('audit.name')}
          sentence={
            !audit
              ? t('audit.unknown')
              : !audit.chain_ok || audit.checkpoint_status === 'failed'
                ? t('audit.broken')
                : audit.checkpoint_status === 'pending'
                  ? t('audit.pending', { count: audit.checked })
                  : t('audit.attested', {
                      count: audit.checked,
                      seq: audit.latest_attested_seq,
                    })
          }
          state={
            !audit
              ? t('state.unknown')
              : audit.ok
                ? t('state.intact')
                : t('state.broken')
          }
          tone={!audit ? 'neutral' : audit.ok ? 'success' : 'danger'}
        />
      </BoxedList>
      <EnforcementSplit enforcement={enforcement} />
    </section>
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
        <h3 id="posture-points" className="text-body font-semibold text-text">
          {t('points.title')}
        </h3>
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
      <h3 id="posture-recent" className="text-body font-semibold text-text">
        {t('recent.title')}
      </h3>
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
