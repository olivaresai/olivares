// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Web Console 1-click activation & edition switch:
// - Paste the OAI-... activation key -> Activate & switch.
// - On 409 in_use -> explicit "Transfer to this server" confirmation (`transfer: true`).
// - On 1-click switch -> live 2s polling of GET /v1/console/license tracking
//   `edition_switch_status` phases (checking -> configuring_channel -> installing ->
//   restarting -> done/failed) with seamless reconnect across service restart.
// - A switch that has not completed (the path unit disabled, the package manager or the network stopped it) is the
//   activation state's to tell: the reason, and the server's one next step (`key_activation.command`).
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, KeyRound, ShieldAlert } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CodeLine } from '@/components/ui/code-line'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { ApiError } from '@/lib/api/errors'
import { isRefusal, queryKeys } from '@/lib/api/query'
import { formatDateTime } from '@/lib/format'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useResumeGuard } from '@/lib/hooks/use-resume-guard'
import { nameOfEdition, type EditionKey } from '@/lib/edition'
import {
  consoleApi,
  consoleKeys,
  type EditionSwitchStatusDTO,
  type LicenseKeyActivationDTO,
  type LicenseKeyActivationResultDTO,
  type LicenseStatusDTO,
} from './api'

const ACTIVE_SWITCH_PHASES = new Set<EditionSwitchStatusDTO['phase']>([
  'checking',
  'configuring_channel',
  'installing',
  'restarting',
])

const SWITCH_POLL_MS = 2000

// formatWaited is a wait as minutes and seconds (3:05).
export function formatWaited(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

// The switch refused because the channel holds only a paid package older than this server's Community package:
// nothing changed, and the server's step (`sudo olivares activate`, no key) completes it once published.
const WAITING_FOR_RELEASE = 'paid_package_older_than_engine'

// In a container or a pod: the activation is this server's and the licensed build of its image's version is not in the
// data volume yet. The server looks for it by itself, so no switch runs and nothing here waits for one.
const BUILD_PENDING = new Set([
  'licensed_build_pending',
  'ota_volume_noexec',
  'ota_volume_unsafe',
])

function buildPending(sw: EditionSwitchStatusDTO | undefined) {
  return sw?.phase === 'checking' && BUILD_PENDING.has(sw.error_code ?? '')
}

function switchRuns(sw: EditionSwitchStatusDTO | undefined) {
  return (
    sw !== undefined && ACTIVE_SWITCH_PHASES.has(sw.phase) && !buildPending(sw)
  )
}

/** Why the last switch stopped, for the reasons a person can act on; any other reason reads «did not finish». */
function stoppedWords(
  code: string,
  edition: string,
  t: (key: string, options: { edition: string }) => string,
) {
  switch (code) {
    case WAITING_FOR_RELEASE:
      return t('console:license.key.switch.waitingForRelease', { edition })
    case 'network_unreachable':
      return t('console:license.key.switch.stopped.network', { edition })
    case 'signature_verification_failed':
      return t('console:license.key.switch.stopped.signature', { edition })
    case 'package_manager_busy':
      return t('console:license.key.switch.stopped.busy', { edition })
    default:
      return t('console:license.key.switch.stopped.other', { edition })
  }
}

// The activation is stored but its license is not in effect (expired, removed or replaced): activating again needs the key.
const NOT_IN_EFFECT = 'license_not_in_effect'

function isEditionKey(value: string | undefined): value is EditionKey {
  return (
    value === 'community' ||
    value === 'engineer' ||
    value === 'business' ||
    value === 'enterprise'
  )
}

/**
 * The state of this server's key activation, in the customer's words. While the switch has not completed it holds
 * the one next step: the command the server names (`key_activation.command`, the same `olivares license status`
 * prints), with the reason the last attempt stopped and the package manager's own answer under it.
 */
export function LicenseKeyActivationState({
  activation,
  switchStatus,
}: {
  activation: LicenseKeyActivationDTO
  switchStatus?: EditionSwitchStatusDTO
}) {
  const { t } = useTranslation(['console', 'settings'])
  const edition = nameOfEdition(activation.edition, t)
  const unfinished = activation.state === 'unfinished'
  const inProgress = unfinished && switchRuns(switchStatus)
  const pending = unfinished && buildPending(switchStatus)
  const notInEffect = unfinished && activation.reason === NOT_IN_EFFECT
  const stopped =
    unfinished &&
    !inProgress &&
    !notInEffect &&
    switchStatus?.phase === 'failed'
  const code = switchStatus?.error_code ?? ''
  const words =
    activation.state === 'stopped'
      ? t('console:license.key.state.stopped', { edition })
      : unfinished
        ? inProgress
          ? t('console:license.key.switch.inProgress', { edition })
          : notInEffect
            ? t('console:license.key.state.notInEffect', { edition })
            : pending
              ? t('console:license.key.switch.buildPending', { edition })
              : stopped
                ? stoppedWords(code, edition, t)
                : t('console:license.key.state.unfinished', { edition })
        : t('console:license.key.state.active', {
            edition,
            date: formatDateTime(activation.next_refresh),
          })
  return (
    <div
      className="flex flex-col gap-2 rounded-card border border-line bg-surface p-3"
      data-slot="license-key-state"
      data-state={activation.state}
      data-reason={stopped ? code : undefined}
    >
      <p className="flex items-start gap-2 text-body text-text">
        {activation.state === 'stopped' || stopped ? (
          <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
        ) : (
          <KeyRound className="mt-0.5 size-4 shrink-0" aria-hidden />
        )}
        {words}
      </p>
      {unfinished &&
      !inProgress &&
      !(pending && !notInEffect) &&
      activation.command ? (
        <CodeLine
          command={activation.command}
          label={t('console:license.key.commandLabel')}
        />
      ) : null}
      {/* The package manager's own answer, as the server recorded it. */}
      {(stopped || (pending && !notInEffect)) && switchStatus?.message ? (
        <p
          lang="en"
          className="text-caption text-text-2"
          data-slot="license-key-switch-message"
        >
          {switchStatus.message}
        </p>
      ) : null}
      {activation.state === 'active' && activation.refresh_failing ? (
        <p className="text-caption text-text-2">
          {t('console:license.key.state.failing')}
        </p>
      ) : null}
    </div>
  )
}

/** Whether the panel offers the key field: always, except while a finished activation runs here. */
export function offersKeyField(license: LicenseStatusDTO | undefined) {
  const a = license?.key_activation
  return !a || a.state !== 'active'
}

export function LicenseKeyActivation({
  switchAvailable,
  initialSwitchStatus,
  pollIntervalMs = SWITCH_POLL_MS,
}: {
  switchAvailable?: boolean
  initialSwitchStatus?: EditionSwitchStatusDTO
  pollIntervalMs?: number
}) {
  const { t } = useTranslation(['console', 'settings'])
  const queryClient = useQueryClient()
  const fieldId = useId()
  const descriptionId = useId()
  const [key, setKey] = useState('')
  const [pendingTransferKey, setPendingTransferKey] = useState<string | null>(
    null,
  )
  const [result, setResult] = useState<LicenseKeyActivationResultDTO | null>(
    null,
  )
  const [switchStatus, setSwitchStatus] = useState<
    EditionSwitchStatusDTO | undefined
  >(initialSwitchStatus)
  const [polling, setPolling] = useState(() => switchRuns(initialSwitchStatus))
  const [reconnecting, setReconnecting] = useState(false)
  // While the server does not answer during a switch: since when, and how long so far.
  const reconnectingSinceRef = useRef<number | null>(null)
  const [waitedSeconds, setWaitedSeconds] = useState(0)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const reportFailure = useFailedActionReporter('license')
  const guardResume = useResumeGuard()
  const activateRef = useRef<
    ((v: { key: string; transfer?: boolean }) => void) | null
  >(null)
  const pollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const refreshQueries = () => {
    void queryClient.invalidateQueries({ queryKey: consoleKeys.license() })
    void queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
  }

  const activate = useMutation({
    mutationFn: (vars: { key: string; transfer?: boolean }) =>
      consoleApi.activateLicenseKey(vars),
    onSuccess: (res, vars) => {
      setErrorMessage(null)
      setResult(res)
      if (res.result === 'in_use') {
        setPendingTransferKey(vars.key)
        return
      }
      setPendingTransferKey(null)
      if (res.result === 'activated') {
        setKey('')
        if (res.license?.edition_switch_status) {
          setSwitchStatus(res.license.edition_switch_status)
        }
        if (res.switching && !res.finished) {
          setPolling(true)
          setReconnecting(false)
        } else {
          refreshQueries()
        }
      }
    },
    onError: (err, vars) => {
      if (err instanceof ApiError && err.isStepUpRequired) {
        reportFailure(
          err,
          guardResume(() => activateRef.current?.(vars)),
        )
        return
      }
      setErrorMessage(
        err instanceof Error
          ? err.message
          : t('console:license.key.result.unreachable'),
      )
    },
  })

  useEffect(() => {
    activateRef.current = activate.mutate
  }, [activate.mutate])

  // Live 2s polling during 1-click edition switch, resilient to temporary restart drops.
  useEffect(() => {
    if (!polling) return
    let cancelled = false

    const tick = async () => {
      try {
        const st = await consoleApi.getLicense()
        if (cancelled) return
        setReconnecting(false)
        reconnectingSinceRef.current = null
        const sw = st.edition_switch_status
        if (sw) setSwitchStatus(sw)

        if (
          st.edition !== 'community' ||
          // The license was taken away: no switch is left to make.
          sw?.phase === 'idle' ||
          sw?.phase === 'done' ||
          sw?.phase === 'failed' ||
          buildPending(sw)
        ) {
          setPolling(false)
          if (st.edition !== 'community' && (!sw || sw.phase !== 'failed')) {
            const targetEdition = st.licensed_edition || st.edition
            setSwitchStatus({
              phase: 'done',
              edition: targetEdition,
              message: t('console:license.key.switch.done', {
                edition: isEditionKey(targetEdition)
                  ? nameOfEdition(targetEdition, t)
                  : targetEdition,
              }),
            })
          }
          refreshQueries()
          return
        }
      } catch (err) {
        if (cancelled) return
        // A refusal settles the poll and is said; it is never asked again by itself.
        if (isRefusal(err)) {
          setReconnecting(false)
          setPolling(false)
          setErrorMessage(err.message)
          return
        }
        // Expected during `restarting` phase while systemd/OTA restarts the engine: the
        // first start after a switch prepares the store before it answers.
        const now = Date.now()
        reconnectingSinceRef.current ??= now
        setWaitedSeconds(
          Math.floor((now - reconnectingSinceRef.current) / 1000),
        )
        setReconnecting(true)
      }
      if (!cancelled) {
        pollTimerRef.current = setTimeout(() => {
          void tick()
        }, pollIntervalMs)
      }
    }

    pollTimerRef.current = setTimeout(() => {
      void tick()
    }, pollIntervalMs)

    return () => {
      cancelled = true
      if (pollTimerRef.current) {
        clearTimeout(pollTimerRef.current)
        pollTimerRef.current = null
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [polling, pollIntervalMs])

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    const trimmed = key.trim()
    if (!trimmed || activate.isPending) return
    setResult(null)
    setErrorMessage(null)
    activate.mutate({ key: trimmed, transfer: false })
  }

  const confirmTransfer = () => {
    if (!pendingTransferKey || activate.isPending) return
    setErrorMessage(null)
    activate.mutate({ key: pendingTransferKey, transfer: true })
  }

  const editionName = result?.edition ? nameOfEdition(result.edition, t) : ''
  const phaseLabel = (phase: EditionSwitchStatusDTO['phase']) => {
    if (reconnecting) return t('console:license.key.switch.reconnecting')
    switch (phase) {
      case 'idle':
        return ''
      case 'checking':
        return t('console:license.key.switch.phase.checking')
      case 'configuring_channel':
        return t('console:license.key.switch.phase.configuring_channel')
      case 'installing':
        return t('console:license.key.switch.phase.installing')
      case 'restarting':
        return t('console:license.key.switch.phase.restarting')
      case 'done':
        return t('console:license.key.switch.phase.done')
      case 'failed':
        return t('console:license.key.switch.phase.failed')
    }
  }
  // A switch that stopped is the activation state's to tell, with the one next step: this panel shows a switch
  // while it runs and when it is done.
  const showSwitchProgress =
    polling ||
    (switchStatus !== undefined &&
      switchStatus.phase !== 'idle' &&
      switchStatus.phase !== 'failed' &&
      !buildPending(switchStatus))
  const displayedPhase: EditionSwitchStatusDTO['phase'] =
    switchStatus && switchStatus.phase !== 'idle'
      ? switchStatus.phase
      : 'checking'

  return (
    <section
      className="flex flex-col gap-3 rounded-card border border-line bg-surface p-4"
      data-slot="license-key-activation"
    >
      <div className="flex flex-col gap-1">
        <h3 className="text-section font-semibold text-text">
          {t('console:license.key.title')}
        </h3>
        <p id={descriptionId} className="text-body text-text-2">
          {t('console:license.key.description')}
        </p>
      </div>

      <form
        onSubmit={submit}
        className="flex flex-col gap-3 sm:flex-row sm:items-end"
      >
        <div className="flex-1">
          <Field htmlFor={fieldId} label={t('console:license.key.label')}>
            <Input
              id={fieldId}
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={key}
              onChange={(e) => setKey(e.target.value)}
              placeholder="OAI-XXXXX-XXXXX-XXXXX-XXXXX-XXXXX"
              disabled={activate.isPending || polling}
            />
          </Field>
        </div>
        <Button
          type="submit"
          disabled={!key.trim() || activate.isPending || polling}
          aria-describedby={
            !key.trim() || activate.isPending || polling
              ? descriptionId
              : undefined
          }
        >
          {activate.isPending ? <Spinner size="sm" aria-hidden /> : null}
          {switchAvailable === false
            ? t('console:license.key.submit')
            : t('console:license.key.submitAndSwitch')}
        </Button>
      </form>

      {errorMessage ? (
        <p role="alert" className="text-body text-danger">
          {errorMessage}
        </p>
      ) : null}

      {/* 409 in_use: explicit 1-click Transfer confirmation */}
      {result?.result === 'in_use' && pendingTransferKey ? (
        <div
          role="alert"
          className="flex flex-col gap-2 rounded-card border border-line bg-surface-2 p-3"
          data-slot="license-key-transfer-confirm"
        >
          <p className="text-body text-text">
            {t('console:license.key.result.in_use')}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              onClick={confirmTransfer}
              disabled={activate.isPending}
            >
              {t('console:license.key.transferConfirm')}
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setPendingTransferKey(null)
                setResult(null)
              }}
              disabled={activate.isPending}
            >
              {t('console:license.key.transferCancel')}
            </Button>
          </div>
          {result.command ? (
            <CodeLine
              command={result.command}
              label={t('console:license.key.commandLabel')}
            />
          ) : null}
        </div>
      ) : null}

      {/* Non-activated error results */}
      {result && result.result !== 'activated' && result.result !== 'in_use' ? (
        result.error_code === 'activation_in_progress' ||
        result.error_code === 'activation_not_stored' ? (
          <div
            role="alert"
            className="flex flex-col gap-2"
            data-slot="license-key-activate-again"
          >
            <p className="text-body text-danger">
              {t(
                result.error_code === 'activation_in_progress'
                  ? 'console:license.key.inProgress'
                  : 'console:license.key.notStored',
              )}
            </p>
            {result.message ? (
              <p className="text-caption text-text-2">{result.message}</p>
            ) : null}
          </div>
        ) : (
          <div
            role="alert"
            className="flex flex-col gap-2"
            data-slot={
              result.error_code === 'activation_lock_failed'
                ? 'license-key-lock-failed'
                : undefined
            }
          >
            <p className="text-body text-danger">
              {t(`console:license.key.result.${result.result}`)}
            </p>
            {result.error_code === 'activation_lock_failed' &&
            result.message ? (
              <p className="text-caption text-text-2">{result.message}</p>
            ) : null}
          </div>
        )
      ) : null}

      {/* Live 1-click switch progress */}
      {showSwitchProgress ? (
        <div
          className="flex flex-col gap-2 rounded-card border border-line bg-surface-2 p-3"
          data-slot="license-switch-progress"
          data-phase={displayedPhase}
        >
          <p className="flex items-center gap-2 text-body font-medium text-text">
            {displayedPhase === 'done' ? (
              <CheckCircle2
                className="size-4 shrink-0 text-success"
                aria-hidden
              />
            ) : displayedPhase === 'failed' ? (
              <ShieldAlert
                className="size-4 shrink-0 text-danger"
                aria-hidden
              />
            ) : (
              <Spinner />
            )}
            <span>{phaseLabel(displayedPhase)}</span>
          </p>
          {reconnecting ? (
            <p
              className="text-caption text-text-2"
              data-slot="license-switch-preparing"
              aria-live="polite"
            >
              {t('console:license.key.switch.preparing', {
                elapsed: formatWaited(waitedSeconds),
              })}
            </p>
          ) : null}
          {switchStatus?.phase !== 'idle' && switchStatus?.message ? (
            <p className="text-caption text-text-2">{switchStatus.message}</p>
          ) : null}
        </div>
      ) : null}

      {/* Activated immediately (already on paid build) */}
      {result?.result === 'activated' && result.finished ? (
        <p className="text-body text-success" data-slot="license-key-done">
          {t('console:license.key.activated', { edition: editionName })}
        </p>
      ) : null}

      {/* Activated and stored, but the license waits for this server's clock (the engine installs it) */}
      {result?.result === 'activated' &&
      !result.finished &&
      (result.error_code === 'license_starts_later' ||
        result.error_code === 'clock_ahead') ? (
        <div
          role="status"
          className="flex flex-col gap-2 rounded-card border border-line bg-surface-2 p-3"
          data-slot="license-key-waits-for-clock"
        >
          <p className="text-body text-text">
            {t(
              result.error_code === 'license_starts_later'
                ? 'console:license.key.startsLater'
                : 'console:license.key.clockAhead',
              { edition: editionName },
            )}
          </p>
          {result.message ? (
            <p className="text-caption text-text-2">{result.message}</p>
          ) : null}
        </div>
      ) : null}

      {/* A data volume the switch cannot run in (noexec, unsafe, unchecked): the command is the way around it.
          Any other unfinished switch is the activation state's to tell, with the server's one next step. */}
      {result?.result === 'activated' &&
      !result.finished &&
      !result.switching &&
      (result.error_code === 'ota_volume_noexec' ||
        result.error_code === 'ota_volume_unsafe' ||
        result.error_code === 'ota_volume_unchecked') &&
      result.command ? (
        <div
          className="flex flex-col gap-2 rounded-card border border-line bg-surface-2 p-3"
          data-slot="license-key-fallback"
        >
          <p className="text-body text-text">{result.message}</p>
          <CodeLine
            command={result.command}
            label={t('console:license.key.commandLabel')}
          />
        </div>
      ) : null}
    </section>
  )
}
