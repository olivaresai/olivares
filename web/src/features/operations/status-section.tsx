// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The installation at a glance: each component the engine reports on `GET /status`, with
// its state word, and one sentence that says everything works or names what does not. The
// words are the public status page's; an optional component nobody set up is not a fault.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import {
  StatusChip,
  StatusDot,
  type StatusTone,
} from '@/components/ui/status-chip'
import { AsyncSection } from '@/features/_intel'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useModuleEnabled } from '@/stores/modules'
import {
  isFault,
  operationsApi,
  operationsKeys,
  type ComponentStatusDTO,
} from './api'
import './i18n'

const STATUS_REFETCH_MS = 30_000

/** A state this build cannot name is no evidence that all is well: it reads as a warning. */
const TONE: Partial<Record<string, StatusTone>> = {
  operational: 'ok',
  not_configured: 'neutral',
  degraded: 'warn',
  outage: 'bad',
}

/** How several servers of one database share their data directory. */
const DATA_DIRECTORY_GUIDE =
  'https://docs.olivares.ai/how-to/high-availability/#the-data-directory'

/** What each state of that directory's row says. */
const DATA_DIRECTORY_TEXT: Partial<Record<string, string>> = {
  not_configured: 'status.dataDirectory.apart',
  outage: 'status.dataDirectory.unlocked',
}

export function StatusSection() {
  const { t } = useTranslation('operations')
  const statusQ = useQuery({
    queryKey: operationsKeys.publicStatus(),
    queryFn: () => operationsApi.publicStatus(),
    refetchInterval: STATUS_REFETCH_MS,
  })
  // The recent events are the health module's (Engineer): an edition that holds it
  // fills the slot and Status splits; the Community console shows the components.
  // Status itself opens on the core health:read; the events are the module's own read
  // (health:status:read), asked only of a person who holds it, where the module runs.
  const { can } = useAuth()
  const on = useModuleEnabled()
  const may = (permission: string) => can(permission) && on(permission)
  const OperationsEvents = may('health:status:read')
    ? EDITION_SLOTS.OperationsEvents
    : undefined
  const components = (
    <section
      aria-labelledby="operations-status"
      className="flex min-w-0 flex-col gap-3"
    >
      <h2 id="operations-status" className="text-body font-semibold">
        {t('status.heading')}
      </h2>
      <AsyncSection query={statusQ} skeletonHeight={208}>
        {(status) => <StatusBody components={status.components} />}
      </AsyncSection>
    </section>
  )
  if (!OperationsEvents) return components
  return (
    <div
      data-slot="status-split"
      className="grid min-w-0 gap-6 lg:grid-cols-2 lg:items-start"
    >
      {components}
      <div className="min-w-0">
        <OperationsEvents />
      </div>
    </div>
  )
}

/** Another server that still holds the directory and storage that does not answer are both
 * `degraded`: the reason tells them apart, by the words `olivares doctor` looks for. */
function dataDirectoryText(c: ComponentStatusDTO) {
  if (
    c.status === 'degraded' &&
    c.reason?.includes('storage of the data directory does not answer')
  )
    return 'status.dataDirectory.silent'
  return DATA_DIRECTORY_TEXT[c.status] ?? 'status.dataDirectory.inUse'
}

function StatusBody({ components }: { components: ComponentStatusDTO[] }) {
  const { t } = useTranslation('operations')
  const name = (c: ComponentStatusDTO) =>
    t(`statusPage.component.${c.name}`, { defaultValue: c.name })
  const faults = components.filter(isFault)
  const unset = components.filter((c) => c.status === 'not_configured')
  const list = (some: ComponentStatusDTO[]) => some.map(name).join(', ')
  const sentence =
    faults.length > 0
      ? t('status.attention', { list: list(faults) })
      : unset.length > 0
        ? t('status.healthyConfigured', { list: list(unset) })
        : t('status.healthy')
  const tone: StatusTone =
    faults.length === 0
      ? 'ok'
      : faults.some((c) => c.status === 'outage')
        ? 'bad'
        : 'warn'
  return (
    <>
      {/* Polite: the sentence is read again only when it changes. */}
      <p
        role="status"
        className="flex items-center gap-2 text-body font-medium"
      >
        <StatusDot tone={tone} />
        {sentence}
      </p>
      <BoxedList role="list" aria-labelledby="operations-status">
        {components.map((c) => (
          <BoxedListRow key={c.name} role="listitem">
            <span className="min-w-0 flex-1 text-body font-medium">
              {name(c)}
              {/* Listed only while a server has something to say about it. */}
              {c.name === 'data_directory' && (
                <span className="mt-0.5 block text-caption font-normal text-muted-foreground">
                  {t(dataDirectoryText(c))}{' '}
                  <a
                    href={DATA_DIRECTORY_GUIDE}
                    target="_blank"
                    rel="noreferrer"
                    className="underline underline-offset-2 hover:text-foreground"
                  >
                    {t('status.dataDirectory.guide')}
                  </a>
                </span>
              )}
            </span>
            {!!c.open_incidents && (
              <span className="text-caption text-muted-foreground">
                {t('statusPage.openIncidents', { count: c.open_incidents })}
              </span>
            )}
            <StatusChip tone={TONE[c.status] ?? 'warn'}>
              {t(`statusPage.status.${c.status}`, {
                defaultValue: c.status,
              })}
            </StatusChip>
          </BoxedListRow>
        ))}
      </BoxedList>
    </>
  )
}
