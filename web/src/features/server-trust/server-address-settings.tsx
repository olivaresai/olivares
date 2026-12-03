// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Field } from '@/components/ui/field'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import { StateBlock } from '@/components/ui/state-block'
import { http, type RequestOptions } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { currentLocale } from '@/lib/i18n'
import './i18n'

export type ServerAddress = components['schemas']['ServerAddress']
export type ServerCAReplaced = components['schemas']['ServerCAReplaced']
export const serverAddressApi = {
  get: (signal?: AbortSignal) =>
    http.get<ServerAddress>('/v1/server/address', { signal }),
  save: (
    input: { public_url: string },
    authority: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.put<ServerAddress>('/v1/server/address', input, authority),
  replaceAuthority: (
    _: void,
    authority: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<ServerCAReplaced>('/v1/server/ca/replace', undefined, authority),
}

// The refusals the engine gives a save, each with the sentence that names the fix.
function refusalKey(err: unknown): string | null {
  if (!(err instanceof ApiError)) return null
  if (err.status === 400) return 'address.errors.invalid'
  if (err.code === 'address_set_by_deployment')
    return 'address.errors.deployment'
  if (err.code === 'exposure_requires_step_up') return 'address.errors.stepUp'
  if (err.code === 'address_strands_passkeys') return 'address.errors.passkeys'
  return null
}

/** Settings › Server address: the address people type, saved here and applied by a restart. */
export function ServerAddressSettings() {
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
  const [replacing, setReplacing] = useState(false)
  // Only the server's own authority reissues the certificate when the name changes; a company
  // certificate is served as it is.
  const serverInfo = useServerInfo().data
  const ownCertificate = Boolean(serverInfo?.ca_fingerprint_sha256)
  // The names a limited authority covers (server-info ca_limited_to, absent for an older unlimited one).
  const caLimitedTo = serverInfo?.ca_limited_to
  const [refusal, setRefusal] = useState<string | null>(null)
  const save = usePrivilegedMutation<{ public_url: string }, ServerAddress>({
    stepUpAction: 'serverTrust',
    mutationFn: serverAddressApi.save,
    // A save the server's authority did not cover made a new one: each device trusts it once.
    successMessage: (state) =>
      state.ca_replaced
        ? state.restarting
          ? t('address.restartingNewAuthority', { url: state.saved_public_url })
          : t('address.savedNewAuthority')
        : state.restarting
          ? t('address.restarting', { url: state.saved_public_url })
          : state.saved_public_url === state.public_url
            ? t('address.saved')
            : t('address.savedRestart'),
    onDone: (state) => {
      client.setQueryData(key, state)
      setDraft(null)
      setConfirming(false)
    },
    // A refusal is the field's to explain; anything else keeps the shared report.
    onError: (err) => {
      const refused = refusalKey(err)
      setConfirming(false)
      if (refused === null) return false
      setRefusal(refused)
      return true
    },
  })
  const replace = usePrivilegedMutation<void, ServerCAReplaced>({
    stepUpAction: 'serverTrust',
    mutationFn: serverAddressApi.replaceAuthority,
    // The authority is retired either way; the engine says whether it could ask for the restart.
    successMessage: (state) =>
      state.restarting
        ? t('address.caReplaced')
        : t('address.caReplacedRestart'),
    onDone: () => {
      setReplacing(false)
      void client.invalidateQueries({ queryKey: key })
    },
    onError: () => {
      setReplacing(false)
      return false
    },
  })
  if (query.isPending) return <StateBlock state="loading" rows={2} />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const state = query.data
  const declaredHost = hostOf(state.public_url)
  // A LAN address this server serves that its kept authority does not permit (DHCP gave it a new
  // one): the authority is never replaced on its own, so the panel says where it is still reachable.
  const uncoveredAddress = state.ca_uncovered?.find(isIPAddress)
  const value = draft ?? state.saved_public_url
  const noStepUp = state.admin_step_up === 'none'
  const cannotSave = save.isPending || draft === null || noStepUp
  return (
    <section className="flex max-w-xl flex-col gap-4">
      <KvList>
        <KvRow label={t('address.now')} mono>
          {state.public_url || t('address.notSet')}
        </KvRow>
      </KvList>
      {state.set_by_deployment ? (
        <p className="text-body">
          {withInlineCommands(t('address.deployment'), 'code')}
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
            label={t('address.label')}
            htmlFor="server-address"
            description={t('address.hint')}
            error={refusal ? t(refusal) : undefined}
            fix={refusal ? t(`${refusal}Fix`) : undefined}
          >
            <Input
              id="server-address"
              type="url"
              mono
              placeholder="https://ai.example.lan:8443"
              value={value}
              onChange={(event) => {
                setDraft(event.target.value)
                setRefusal(null)
              }}
            />
          </Field>
          <div>
            <DisabledReason
              disabled={cannotSave}
              reason={noStepUp ? t('address.stepUp') : t('address.saveReason')}
            >
              <Button type="submit">{t('address.save')}</Button>
            </DisabledReason>
          </div>
          <ConfirmDialog
            open={confirming}
            onOpenChange={setConfirming}
            title={t('address.confirmTitle')}
            confirmLabel={t('address.save')}
            pending={save.isPending}
            onConfirm={() => save.mutate({ public_url: value.trim() })}
          >
            <ul className="list-disc pl-5 text-body">
              {(['c1', 'c2', 'c3', 'c4', 'c5'] as const)
                .filter((id) => id !== 'c2' || ownCertificate)
                .map((id) => (
                  <li key={id}>{t(`address.confirm.${id}`)}</li>
                ))}
            </ul>
          </ConfirmDialog>
        </form>
      )}
      {state.ca_rotated_at ? (
        <p role="status" className="text-body">
          {t('address.caRotated', {
            date: new Date(state.ca_rotated_at).toLocaleDateString(
              currentLocale(),
            ),
          })}
        </p>
      ) : null}
      {state.ca_replaceable ? (
        <div className="flex flex-col gap-2">
          <p className="text-body">
            {/* A limited authority that does not cover the declared address (one made before
             *  that name was this server's) is renewed only here, never on its own. */}
            {!caLimitedTo
              ? t('address.caOld')
              : uncoveredAddress
                ? t('address.caAddressChanged', {
                    address: uncoveredAddress,
                    reachable: reachableAt(caLimitedTo, state.port),
                  })
                : t('address.caUncovered', {
                    host: state.ca_uncovered?.[0] ?? declaredHost,
                  })}
          </p>
          <div>
            <DisabledReason
              disabled={noStepUp || replace.isPending}
              reason={t('address.stepUp')}
            >
              <Button variant="secondary" onClick={() => setReplacing(true)}>
                {t('address.caReplace')}
              </Button>
            </DisabledReason>
          </div>
          <ConfirmDialog
            open={replacing}
            onOpenChange={setReplacing}
            title={t('address.caReplaceTitle')}
            confirmLabel={t('address.caReplace')}
            tone="danger"
            pending={replace.isPending}
            onConfirm={() => replace.mutate()}
          >
            <p className="text-body">{t('address.caReplaceBody')}</p>
          </ConfirmDialog>
        </div>
      ) : null}
      <AppLink
        href="/trust"
        className="inline-flex min-h-11 items-center underline underline-offset-2"
      >
        {t('address.trust')}
      </AppLink>
    </section>
  )
}

/** The host of an address, for a sentence; the address itself when it does not parse. */
function hostOf(address: string): string {
  try {
    return new URL(address).hostname
  } catch {
    return address
  }
}

function isIPAddress(name: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(name) || name.includes(':')
}

/** Where the server is still reached with the trust devices have: its mDNS name, else another name its
 *  authority covers, on the port it serves. */
function reachableAt(limitedTo: readonly string[], port?: number): string {
  const names = limitedTo.filter((name) => !isIPAddress(name))
  const name =
    names.find((n) => n.endsWith('.local')) ?? names[0] ?? 'localhost'
  return `https://${name}${port && port !== 443 ? `:${port}` : ''}`
}
