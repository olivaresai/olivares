// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings > Modules: every optional module can be turned on and off from the product
// (rule; ARCH C1). The engine keeps the selection in the deployment settings and
// applies it to the running engine, so no session stops. Only a module whose wiring is
// built at start restarts the engine, and only when no session runs; this screen then
// waits for the engine to come back. Choices are grouped with their current state.
import { useId, useMemo, useState } from 'react'
import {
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { CircleAlert, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import {
  EditionRefusalNote,
  QueryErrorState,
} from '@/components/layout/query-error-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Notice } from '@/components/ui/notice'
import { Spinner } from '@/components/ui/spinner'
import { StateBlock } from '@/components/ui/state-block'
import { StatusChip, type StatusTone } from '@/components/ui/status-chip'
import { Switch } from '@/components/ui/switch'
import { EditionTag } from '@/components/ui/edition-note'
import { useOpensAtEdition } from '@/features/console/commercial-edition'
import { PLACED_MODULES } from '@/features/module-spec.gen'
import { waitForEngineRestart } from '@/features/console/engine-restart'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { http, queryKeys } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { cn } from '@/lib/utils'
import { ApiError, isOpenCoreSeam } from '@/lib/api/errors'
import { readable } from './module-names'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { FEATURE_VIEWS, NAV_AREAS } from '@/features/registry'
import { moduleOfView } from '@/stores/modules'
import { areaLabel } from '@/features/navigation/model'
import { isCommunityEdition } from '@/lib/edition'
import { useServerInfo } from '@/lib/hooks/use-server-info'

/** GET/PUT /v1/console/modules (core/api/module_selection.go). */
export type ModuleSelection = components['schemas']['ModuleSelection']
export type ModuleState = ModuleSelection['modules'][number]

export const modulesApi = {
  get: () => http.get<ModuleSelection>('/v1/console/modules'),
  select: (selected: string[]) =>
    http.put<ModuleSelection>('/v1/console/modules', { selected }),
}

export const modulesKey = ['settings', 'modules'] as const

const restartWaits = new WeakMap<QueryClient, Promise<boolean>>()
/**
 * Waits for the engine after a change that restarted it, then makes the navigation and the
 * module list read again. It is not tied to the page that asked: leaving the page during
 * the restart (which can take minutes) must not leave the console reading the old list, so
 * the wait runs to its end and the re-read happens whether or not anyone is still looking.
 * One wait per client; it resolves false when the wait gives up, and the re-read is made
 * anyway.
 */
function waitForRestart(queryClient: QueryClient): Promise<boolean> {
  const running = restartWaits.get(queryClient)
  if (running) return running
  const wait = waitForEngineRestart()
    .then((ready) => {
      void queryClient.invalidateQueries({ queryKey: modulesKey })
      void queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
      return ready
    })
    .finally(() => restartWaits.delete(queryClient))
  restartWaits.set(queryClient, wait)
  return wait
}

type RestartPhase = 'idle' | 'waiting' | 'stuck'

/** The page's view of that wait: waiting, back (`onBack`), or given up ("stuck"). */
function useRestartWait(onBack?: () => void) {
  const queryClient = useQueryClient()
  const [phase, setPhase] = useState<RestartPhase>('idle')
  const start = () => {
    setPhase('waiting')
    void waitForRestart(queryClient).then((ready) => {
      setPhase(ready ? 'idle' : 'stuck')
      if (ready) onBack?.()
    })
  }
  return { phase, start }
}

/** A change the engine failed to apply (core/api errors.go, both 503): saved for the next
 * start because a module could not follow it now, or not saved at all. Each is its own
 * sentence. */
type ChangeRefusal = 'savedForNextStart' | 'notSaved'

function changeRefusal(err: unknown): ChangeRefusal | null {
  if (!(err instanceof ApiError)) return null
  if (err.code === 'modules_restart_unavailable') return 'savedForNextStart'
  return err.code === 'modules_not_recorded' ? 'notSaved' : null
}

/** The refusal as an alert, in the shared notice. */
function RefusalNotice({ refusal }: { refusal: ChangeRefusal }) {
  const { t } = useTranslation('settings')
  return (
    <Notice
      role="alert"
      tone={refusal === 'notSaved' ? 'bad' : 'warn'}
      icon={<CircleAlert />}
    >
      {refusal === 'notSaved'
        ? t('modules.notSaved')
        : t('modules.savedForNextStart')}
    </Notice>
  )
}

/** What a change that was taken did to the modules it chose (name to on or off): applied,
 * applied by the restart under way, saved for the next start because the engine takes it
 * only then, or some of each. One that waited before is not part of it: its row says so. */
function doneMessage(status: ModuleSelection, chosen: Map<string, boolean>) {
  if (status.restarting) return 'modules.applied'
  if (!status.restart_required) return 'modules.appliedNow'
  const waiting = [...chosen].filter(([name, on]) => {
    const m = status.modules.find((module) => module.name === name)
    return !m || m.selected !== on || moduleRowState(m) === 'needsRestart'
  })
  if (waiting.length === 0) return 'modules.appliedNow'
  return waiting.length < chosen.size
    ? 'modules.appliedInPart'
    : 'modules.savedForNextStart'
}

type Waiting = 'modules.appliedInPart' | 'modules.savedForNextStart'

/** What stays said beside the modules after a change; null when none of it waits. */
function waitingMessage(
  status: ModuleSelection,
  chosen: Map<string, boolean>,
): Waiting | null {
  const message = doneMessage(status, chosen)
  return message === 'modules.appliedInPart' ||
    message === 'modules.savedForNextStart'
    ? message
    : null
}

/** Beside what waits for the next start, once the toast that said it is gone. */
function WaitingNotice({ message }: { message: Waiting }) {
  const { t } = useTranslation('settings')
  return <Notice icon={<Info />}>{t(message)}</Notice>
}

export type ModuleRowState =
  | 'alwaysOn'
  | 'addOn'
  | 'keptOn'
  | 'unavailable'
  | 'on'
  | 'off'
  | 'needsRestart'

/** Whether an active add-on runs the module: then its switch is locked on. */
function byAddOn(m: ModuleState): boolean {
  return (m.activated_by?.length ?? 0) > 0
}

/** What a row says. "Unavailable" when the module is selected but cannot run on this
 * host (for example, a missing packaged converter). "Needs restart" when what was chosen
 * is not what runs: the selection is recorded but the engine has not restarted into it. */
export function moduleRowState(m: ModuleState): ModuleRowState {
  if (m.always_on) return 'alwaysOn'
  if (byAddOn(m)) return 'addOn'
  if (m.selected && (m.unavailable_code || m.unavailable_reason))
    return 'unavailable'
  if (!m.selected && m.running && (m.required_by?.length ?? 0) > 0)
    return 'keptOn'
  if (m.selected !== m.running) return 'needsRestart'
  return m.running ? 'on' : 'off'
}

/** When a change of this module applies, as the engine says it (applies_live); null
 * when the engine does not say. */
function appliesWhen(
  m: ModuleState,
): 'appliesNow' | 'appliesAtNextStart' | null {
  if (m.applies_live === undefined) return null
  return m.applies_live ? 'appliesNow' : 'appliesAtNextStart'
}

/** A row's badge: its state, or what Apply will do to it. */
type RowState = ModuleRowState | 'willTurnOn' | 'willTurnOff'

/** A state is a dot and a word ( V8): «Off» is said, never shown by dimming alone.*/
const TONE: Record<RowState, StatusTone> = {
  alwaysOn: 'neutral',
  addOn: 'neutral',
  keptOn: 'neutral',
  unavailable: 'bad',
  on: 'ok',
  off: 'neutral',
  needsRestart: 'warn',
  willTurnOn: 'warn',
  willTurnOff: 'warn',
}

/** Mounted for a system administrator only (Settings > Modules); the engine
 * checks system:admin and the step-up itself. */
export function ModulesSettings() {
  const { t } = useTranslation(['settings', 'nav'])
  const queryClient = useQueryClient()
  const query = useQuery({
    queryKey: modulesKey,
    queryFn: () => modulesApi.get(),
    retry: false,
  })
  const [draft, setDraft] = useState<Set<string> | null>(null)
  const [refusal, setRefusal] = useState<ChangeRefusal | null>(null)
  const [waits, setWaits] = useState<Waiting | null>(null)
  const restart = useRestartWait(() => setDraft(null))
  const restarting = restart.phase === 'waiting'
  const applyReasonId = useId()
  // An add-on is named by its title from the activation catalog (Business), read only when a
  // module says an add-on runs it; a key the catalog does not name is shown as it is.
  const info = useServerInfo()
  const communityBuild = info.isSuccess
    ? isCommunityEdition(info.data.edition)
    : undefined
  // The edition a module needs when this server does not hold it (every placed module, with
  // or without a title: the engine refuses each of them); undefined for one it may run.
  const opensAtEdition = useOpensAtEdition()
  const editionOf = (name: string) => {
    const edition = PLACED_MODULES[name]?.edition
    return edition && !opensAtEdition({ minEdition: edition })
      ? edition
      : undefined
  }
  const anyAbove =
    communityBuild !== undefined &&
    (query.data?.modules ?? []).some((m) => editionOf(m.name))
  const activation = useQuery({
    queryKey: consoleKeys.activation(),
    queryFn: () => consoleApi.getActivation(),
    enabled: communityBuild === false,
    retry: false,
  })
  const catalog = communityBuild === false ? activation.data : undefined
  const addOnName = (key: string) =>
    catalog?.addons.find((a) => a.key === key)?.title || key

  // The chosen set as the engine holds it; the draft starts there.
  const selected = useMemo(
    () =>
      new Set(
        (query.data?.modules ?? [])
          .filter((m) => m.selected)
          .map((m) => m.name),
      ),
    [query.data],
  )
  const choice = draft ?? selected
  // Use the same area as the module's registered page: the page named after the module
  // when it has one (Sessions also holds Workspace, Estate and others, which sit elsewhere),
  // else its first page. Modules without a page remain with the installation settings.
  const groups = new Map<string, ModuleState[]>()
  for (const module of query.data?.modules ?? []) {
    // Some optional modules have route-level placement instead of a module minimum.
    if (
      communityBuild === undefined &&
      (!module.always_on || byAddOn(module) || PLACED_MODULES[module.name])
    )
      continue
    const pages = FEATURE_VIEWS.filter(
      (entry) => moduleOfView(entry.permission, entry.id) === module.name,
    )
    const view = pages.find((entry) => entry.id === module.name) ?? pages[0]
    const area =
      view && view.navigation.kind !== 'root'
        ? view.navigation.areaId
        : 'system'
    const members = groups.get(area) ?? []
    members.push(module)
    groups.set(area, members)
  }
  const chosen = new Map(
    (query.data?.modules ?? [])
      .filter((m) => !m.always_on && choice.has(m.name) !== m.selected)
      .map((m) => [m.name, choice.has(m.name)]),
  )
  const changes = chosen.size

  const apply = usePrivilegedMutation<void, ModuleSelection>({
    mutationFn: () =>
      modulesApi.select(
        (query.data?.modules ?? [])
          .filter((m) => !m.always_on && choice.has(m.name))
          .map((m) => m.name),
      ),
    successMessage: (status) => t(doneMessage(status, chosen)),
    stepUpAction: 'modules',
    onDone: (status) => {
      // Show what the engine answered; a read now could reach the stopping process.
      queryClient.setQueryData(modulesKey, { ...status, restarting: false })
      setDraft(null)
      setWaits(waitingMessage(status, chosen))
      if (status.restarting) restart.start()
      else
        void queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
    },
    onError: (err) => {
      const answer = changeRefusal(err)
      if (!answer) return false
      setRefusal(answer)
      if (answer === 'savedForNextStart') {
        // Saved: the rows show what runs now against what waits for the start.
        setDraft(null)
        void queryClient.invalidateQueries({ queryKey: modulesKey })
      }
      return true
    },
  })

  if (info.isError)
    return (
      <QueryErrorState error={info.error} retry={() => void info.refetch()} />
    )

  // A failed read is shown with Retry; a 501 is only the sentence under Apply.
  const readFailed = query.isError && !isOpenCoreSeam(query.error)

  const applyReason = restarting
    ? t('modules.restarting')
    : restart.phase === 'stuck'
      ? t('modules.stillRestarting')
      : apply.isPending
        ? t('modules.saving')
        : query.isLoading || communityBuild === undefined
          ? t('common:states.loading')
          : query.isError
            ? t(
                isOpenCoreSeam(query.error)
                  ? 'modules.unavailable'
                  : 'modules.loadFailed',
              )
            : changes === 0
              ? t('modules.noChanges')
              : undefined

  return (
    <section
      className="flex flex-col gap-2"
      aria-label={t('modules.title')}
      data-slot="modules-settings"
    >
      {/* The section's title and description are the page header above (Settings ›
          Modules). That turning a module off keeps its data is the shared notice
          (CONCEPT §4.11), and Apply, the one thing to do here, is its action. */}
      <Notice
        icon={<Info />}
        action={
          <Button
            variant="secondary"
            size="sm"
            disabled={!!applyReason}
            aria-describedby={applyReason ? applyReasonId : undefined}
            onClick={() => {
              setRefusal(null)
              setWaits(null)
              apply.mutate()
            }}
          >
            {apply.isPending ? <Spinner size="sm" aria-hidden /> : null}
            {changes === 0
              ? t('modules.applyNone')
              : t('modules.apply', { count: changes })}
          </Button>
        }
      >
        {t('modules.dataRetained')}
      </Notice>
      {applyReason ? (
        <p
          id={applyReasonId}
          role="status"
          // The alert below says it; hidden, it is still Apply's reason.
          hidden={readFailed}
          className="flex items-center gap-2 text-caption text-text-2"
          data-slot={restarting ? 'engine-restarting' : undefined}
        >
          {restarting ? <Spinner size="sm" aria-hidden /> : null}
          {applyReason}
        </p>
      ) : null}
      {anyAbove ? (
        // What the edition tag on a row means; the engine refuses Apply for it (403).
        <EditionRefusalNote
          whole
          refusal={{ message: t('modules.editionNote') }}
        />
      ) : null}
      {refusal ? <RefusalNotice refusal={refusal} /> : null}
      {waits ? <WaitingNotice message={waits} /> : null}
      {query.isLoading ? (
        <StateBlock state="loading" rows={6} />
      ) : readFailed ? (
        <QueryErrorState
          size="panel"
          error={query.error}
          retry={() => void query.refetch()}
          title={t('modules.loadFailed')}
        />
      ) : query.isError ? null : (
        <div className="flex flex-col gap-5" data-slot="modules-list">
          {NAV_AREAS.filter((area) => groups.has(area.id)).map((area) => (
            <section
              key={area.id}
              aria-labelledby={`modules-${area.id}`}
              className="flex flex-col gap-2"
            >
              <h3 id={`modules-${area.id}`} className="text-heading text-text">
                {areaLabel(t, area.id)}
              </h3>
              <BoxedList>
                <ul className="divide-y divide-line">
                  {groups.get(area.id)!.map((m) => {
                    // Always on, or run by an active add-on: the switch is locked on.
                    const fixed = !!m.always_on || byAddOn(m)
                    const on = fixed || choice.has(m.name)
                    const state: RowState =
                      !fixed && on !== m.selected
                        ? on
                          ? 'willTurnOn'
                          : 'willTurnOff'
                        : moduleRowState(m)
                    const name = t(`modules.names.${m.name}`, {
                      defaultValue: readable(m.name),
                    })
                    const when =
                      state === 'willTurnOn' || state === 'willTurnOff'
                        ? appliesWhen(m)
                        : null
                    const above = editionOf(m.name)
                    // Above this edition the engine refuses turning it on; one that
                    // is on already can still be turned off.
                    const lockedByEdition = !!above && !m.selected && !m.running
                    const families = (catalog?.families ?? []).filter(
                      (family) => family.modules?.includes(m.name),
                    )
                    return (
                      <li key={m.name} data-module={m.name} data-state={state}>
                        <BoxedListRow className="flex-wrap border-t-0 sm:flex-nowrap">
                          <div className="flex min-w-[min(100%,12rem)] flex-1 flex-col">
                            <div className="flex flex-wrap items-center gap-2">
                              <span
                                data-slot="module-name"
                                className={cn(
                                  'text-body font-medium',
                                  // Off is dimmed, and said by its chip as well.
                                  state === 'off' ? 'text-text-2' : 'text-text',
                                )}
                              >
                                {name}
                              </span>
                              {above ? <EditionTag edition={above} /> : null}
                              {families.map((family) => (
                                <Badge
                                  key={family.key}
                                  variant="neutral"
                                  className="max-w-full whitespace-normal text-left"
                                >
                                  {family.title}
                                </Badge>
                              ))}
                            </div>
                            <span
                              className={cn(
                                'text-caption',
                                state === 'off' ? 'text-text-3' : 'text-text-2',
                              )}
                            >
                              {t(`modules.lines.${m.name}`, {
                                defaultValue: '',
                              })}
                            </span>
                            {m.unavailable_code || m.unavailable_reason ? (
                              <span
                                className="text-caption text-danger"
                                data-slot="module-unavailable"
                              >
                                {m.unavailable_code ===
                                'confinement_unavailable'
                                  ? t(
                                      'modules.unavailableReasons.confinement_unavailable',
                                    )
                                  : m.unavailable_code === 'converter_missing'
                                    ? t(
                                        'modules.unavailableReasons.converter_missing',
                                      )
                                    : t('modules.unavailableReasons.unknown')}
                              </span>
                            ) : null}
                            {when ? (
                              // Said before Apply: whether this change reaches the
                              // running engine now or waits for its next start.
                              <span
                                className="text-caption text-text-2"
                                data-slot="module-applies"
                              >
                                {t(`modules.${when}`)}
                              </span>
                            ) : null}
                            {m.holds_data &&
                            !fixed &&
                            ((m.selected && !on) || !m.running) ? (
                              // What stops acting on the data this module keeps (ARCH holds_data):
                              // when it is being turned off, or it does not run now. A module kept
                              // on by another runs, so nothing stops.
                              <span
                                className="text-caption text-warning"
                                data-slot="module-holds-data"
                              >
                                {t(`modules.whenOff.${m.name}`, {
                                  defaultValue: t('modules.whenOffDefault'),
                                })}
                              </span>
                            ) : null}
                            {state === 'addOn' ? (
                              <details className="text-caption text-text-3">
                                <summary className="cursor-pointer rounded-ctl outline-none focus-ring">
                                  {t('common:actions.learnMore')}
                                </summary>
                                <p>
                                  {t('modules.activatedBy', {
                                    addons: (m.activated_by ?? [])
                                      .map(addOnName)
                                      .join(', '),
                                  })}
                                </p>
                              </details>
                            ) : null}
                            {state === 'keptOn' ? (
                              <span className="text-caption text-text-3">
                                {t('modules.keptOnBy', {
                                  names: (m.required_by ?? [])
                                    .map((r) =>
                                      t(`modules.names.${r}`, {
                                        defaultValue: readable(r),
                                      }),
                                    )
                                    .join(', '),
                                })}
                              </span>
                            ) : null}
                          </div>
                          <StatusChip tone={TONE[state]} className="shrink-0">
                            {t(`modules.state.${state}`)}
                          </StatusChip>
                          <Switch
                            aria-label={name}
                            checked={on}
                            disabled={
                              fixed ||
                              lockedByEdition ||
                              restarting ||
                              apply.isPending
                            }
                            onCheckedChange={(next) => {
                              const set = new Set(choice)
                              if (next) set.add(m.name)
                              else set.delete(m.name)
                              setDraft(set)
                            }}
                          />
                        </BoxedListRow>
                      </li>
                    )
                  })}
                </ul>
              </BoxedList>
            </section>
          ))}
        </div>
      )}
      {changes > 0 && !restarting ? (
        <p className="text-caption text-text-2">
          {t('modules.pending', { count: changes })}
        </p>
      ) : null}
    </section>
  )
}

/**
 * The enable action a dormant module's page offers an administrator (EU): add this module
 * to the selection with the same PUT, which the running engine applies at once, then read
 * server-info so the page and the navigation come back.
 */
export function TurnOnModule({
  module,
  plain = false,
}: {
  module: string
  /** On the module's own page the view is already named: the button says "Turn on" at the
   * default size. In a panel's one-line notice it names the module, small. */
  plain?: boolean
}) {
  const { t } = useTranslation('settings')
  const queryClient = useQueryClient()
  const restart = useRestartWait()
  const [refusal, setRefusal] = useState<ChangeRefusal | null>(null)
  const [waits, setWaits] = useState<Waiting | null>(null)
  const turnOn = usePrivilegedMutation<void, ModuleSelection>({
    mutationFn: async () => {
      const current = await modulesApi.get()
      const selected = current.modules
        .filter((m) => m.selected && !m.always_on)
        .map((m) => m.name)
      return modulesApi.select([...new Set([...selected, module])])
    },
    successMessage: (status) =>
      t(doneMessage(status, new Map([[module, true]]))),
    stepUpAction: 'modules',
    onDone: (status) => {
      setWaits(waitingMessage(status, new Map([[module, true]])))
      if (status.restarting) restart.start()
      else
        void queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
    },
    onError: (err) => {
      const answer = changeRefusal(err)
      if (answer) setRefusal(answer)
      return answer !== null
    },
  })
  const opens = useOpensAtEdition()
  const info = useServerInfo()
  const edition = PLACED_MODULES[module]?.edition
  if (info.isError)
    return (
      <QueryErrorState error={info.error} retry={() => void info.refetch()} />
    )
  if (!info.isSuccess) return null
  if (edition && !opens({ minEdition: edition }, false))
    return (
      <EditionRefusalNote
        refusal={{ edition, capability: module, message: '' }}
      />
    )
  const name = t(`modules.names.${module}`, { defaultValue: readable(module) })
  if (restart.phase === 'waiting')
    return (
      <p
        role="status"
        className="flex items-center gap-2 text-caption text-text-2"
      >
        <Spinner size="sm" aria-hidden />
        {t('modules.restarting')}
      </p>
    )
  if (restart.phase === 'stuck')
    return (
      <p role="status" className="text-caption text-text-2">
        {t('modules.stillRestarting')}
      </p>
    )
  // Saved for the next start: nothing more to press here.
  if (waits) return <WaitingNotice message={waits} />
  if (refusal === 'savedForNextStart')
    return <RefusalNotice refusal={refusal} />
  return (
    <>
      {refusal ? <RefusalNotice refusal={refusal} /> : null}
      <Button
        variant="primary"
        size={plain ? 'base' : 'sm'}
        disabled={turnOn.isPending}
        onClick={() => {
          setRefusal(null)
          turnOn.mutate()
        }}
      >
        {turnOn.isPending ? <Spinner size="sm" aria-hidden /> : null}
        {plain ? t('modules.turnOnPlain') : t('modules.turnOn', { name })}
      </Button>
    </>
  )
}

/**
 * The one action of a view's page when its module is off. It turns the module on exactly as
 * Settings does, unless that takes more than this one module: the engine runs a module with
 * the modules it needs, so the page then says which ones come with it and links to
 * Settings instead of acting. A failed read offers Retry before any turn-on action.
 */
export function TurnOnPage({ module }: { module: string }) {
  const { t } = useTranslation('settings')
  const info = useServerInfo()
  const query = useQuery({
    queryKey: modulesKey,
    queryFn: () => modulesApi.get(),
    retry: false,
  })
  if (info.isError)
    return (
      <QueryErrorState error={info.error} retry={() => void info.refetch()} />
    )
  if (!info.isSuccess || query.isLoading)
    return <StateBlock state="loading" rows={1} />
  if (query.isError)
    return (
      <QueryErrorState
        size="panel"
        error={query.error}
        retry={() => void query.refetch()}
        title={t('modules.loadFailed')}
      />
    )
  const modules = query.data?.modules ?? []
  const state = modules.find((m) => m.name === module)
  const also = (state?.requires ?? []).filter(
    (r) => !modules.find((m) => m.name === r)?.running,
  )
  if (also.length === 0) {
    const when = state ? appliesWhen(state) : null
    return (
      <>
        <TurnOnModule module={module} plain />
        {when ? (
          <p className="text-caption text-text-2" data-slot="module-applies">
            {t(`modules.${when}`)}
          </p>
        ) : null}
      </>
    )
  }
  const names = also
    .map((r) => t(`modules.names.${r}`, { defaultValue: readable(r) }))
    .join(', ')
  return (
    <p className="text-body text-text-2">
      {t('modules.alsoTurnsOn', { names })}{' '}
      <Link
        to="/settings"
        search={{ section: 'modules' } as never}
        className="underline underline-offset-[3px] hover:text-text"
      >
        {t('modules.openModules')}
      </Link>
    </p>
  )
}
