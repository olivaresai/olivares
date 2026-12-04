// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Field } from '@/components/ui/field'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import { StateBlock } from '@/components/ui/state-block'
import { http, type RequestOptions } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import type { operations } from '@/lib/api/openapi.gen'
import { serverAddressApi, type ServerAddress } from './server-address-settings'
import './i18n'

type Health =
  operations['healthz']['responses'][200]['content']['application/json']

export const serverPortApi = {
  save: (
    input: { port: number },
    authority: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.put<ServerAddress>('/v1/server/port', input, authority),
}

// The refusals the engine gives a save. Each names why; the server keeps its port.
const refusals: Record<string, string> = {
  port_out_of_range: 'port.errors.range',
  port_in_use: 'port.errors.inUse',
  port_not_permitted: 'port.errors.notPermitted',
  port_unavailable: 'port.errors.unavailable',
  port_set_by_deployment: 'port.errors.deployment',
}

/** The address the browser opens after the port changes: the saved address, or this one on the new port. */
export function addressOnPort(state: ServerAddress, here: Location): string {
  if (state.saved_public_url) return state.saved_public_url
  const url = new URL(here.origin)
  url.port = String(state.saved_port || state.default_port)
  return url.origin
}

/**
 * Opens the same page at origin once the server has restarted. The console's policy lets it
 * reach its own address only (connect-src 'self'), so it waits until this address stops
 * answering, which is the restart, then gives the server grace to start on the new port.
 */
export async function followTo(
  origin: string,
  path: string,
  go: (url: string) => void,
  attempts = 30,
  wait = (ms: number) => new Promise((r) => setTimeout(r, ms)),
  grace = 4000,
): Promise<void> {
  for (let i = 0; i < attempts; i++) {
    try {
      // A refusal or no answer at all is the restart; never a stored answer.
      await http.get<Health>('/healthz', { anonymous: true, cache: 'no-store' })
    } catch {
      break
    }
    await wait(1000)
  }
  await wait(grace)
  go(origin + path)
}

/** Settings › Server address › Port: the port the console listens on, saved here and applied by a restart. */
export function ServerPortSettings() {
  const { t } = useTranslation('serverTrust')
  const client = useQueryClient()
  const key = ['settings', 'server-address'] as const
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => serverAddressApi.get(signal),
    retry: false,
  })
  const [draft, setDraft] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [refusal, setRefusal] = useState<{
    key: string
    port: number
  } | null>(null)
  const [moving, setMoving] = useState<string | null>(null)
  const save = usePrivilegedMutation<{ port: number }, ServerAddress>({
    stepUpAction: 'serverTrust',
    mutationFn: serverPortApi.save,
    successMessage: (state) =>
      state.restarting ? t('port.restarting') : t('port.saved'),
    onDone: (state) => {
      client.setQueryData(key, state)
      setDraft(null)
      setConfirming(false)
      if (state.restarting) {
        const origin = addressOnPort(state, window.location)
        setMoving(origin)
        void followTo(
          origin,
          window.location.pathname + window.location.search,
          (url) => window.location.assign(url),
        )
      }
    },
    onError: (err) => {
      setConfirming(false)
      const refused =
        err instanceof ApiError && err.code ? refusals[err.code] : undefined
      if (!refused) return false
      setRefusal({ key: refused, port: Number(draft) })
      return true
    },
  })
  if (query.isPending) return <StateBlock state="loading" rows={1} />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const state = query.data
  const value = draft ?? String(state.saved_port || state.port || '')
  const port = Number(value)
  const valid = /^\d+$/.test(value.trim()) && port >= 1 && port <= 65535
  const saveLabel = state.port_apply_on_restart
    ? t('port.request')
    : t('port.save')
  const cannotSave = save.isPending || draft === null || !valid
  return (
    <section
      aria-labelledby="server-port-title"
      className="flex max-w-xl flex-col gap-4"
    >
      <div className="flex flex-col gap-1">
        <h2
          id="server-port-title"
          className="text-body-l font-semibold text-text"
        >
          {t('port.title')}
        </h2>
        <p className="text-body text-text-2">
          {state.port_apply_on_restart
            ? t('port.requestHint')
            : t('port.description')}
        </p>
      </div>
      <KvList>
        <KvRow label={t('port.now')} mono>
          {String(state.port)}
        </KvRow>
      </KvList>
      {state.port_pending ? (
        <p role="status" className="text-body">
          {t('port.pending', {
            saved: state.saved_port || state.default_port,
            port: state.port,
          })}
        </p>
      ) : null}
      {state.port_error ? (
        <p role="alert" className="text-body">
          {t('port.startError', {
            saved: state.saved_port || state.default_port,
            port: state.port,
          })}{' '}
          {state.port_error}
        </p>
      ) : null}
      {moving ? (
        <p role="status" className="text-body">
          {t('port.moving', { url: moving })}{' '}
          <a className="underline underline-offset-2" href={moving}>
            {moving}
          </a>
        </p>
      ) : null}
      {state.port_set_by_deployment ? (
        <p className="text-body">
          {withInlineCommands(t('port.deployment'), 'code')}
        </p>
      ) : (
        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault()
            if (!cannotSave) setConfirming(true)
          }}
        >
          <Field
            label={t('port.label')}
            htmlFor="server-port"
            description={t('port.hint', { port: state.default_port })}
            error={
              refusal
                ? t(refusal.key, { port: refusal.port })
                : draft !== null && !valid
                  ? t('port.errors.range', { port: value })
                  : undefined
            }
            fix={t('common:fix.rejected')}
          >
            <Input
              id="server-port"
              inputMode="numeric"
              mono
              value={value}
              onChange={(event) => {
                setDraft(event.target.value)
                setRefusal(null)
              }}
            />
          </Field>
          <div>
            <DisabledReason disabled={cannotSave} reason={t('port.saveReason')}>
              <Button type="submit">{saveLabel}</Button>
            </DisabledReason>
          </div>
          <ConfirmDialog
            open={confirming}
            onOpenChange={setConfirming}
            title={
              state.port_apply_on_restart
                ? t('port.request')
                : t('port.confirmTitle', { port })
            }
            confirmLabel={saveLabel}
            pending={save.isPending}
            onConfirm={() => save.mutate({ port })}
          >
            {state.port_apply_on_restart ? (
              <p>{t('port.pending', { saved: port, port: state.port })}</p>
            ) : (
              <ul className="list-disc pl-5 text-body">
                {(['c1', 'c2', 'c3', 'c4'] as const).map((id) => (
                  <li key={id}>
                    {withInlineCommands(t(`port.confirm.${id}`), 'code')}
                  </li>
                ))}
              </ul>
            )}
          </ConfirmDialog>
        </form>
      )}
    </section>
  )
}
