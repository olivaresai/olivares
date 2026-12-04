// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { StateBlock } from '@/components/ui/state-block'
import { http, type RequestOptions } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { currentLocale } from '@/lib/i18n'
import './i18n'

export type ServerACME = components['schemas']['ServerACME']
export type ServerACMEInput = components['schemas']['ServerACMEInput']

type Authority = Pick<RequestOptions, 'signal' | 'dispatchGuard'>

export const serverAcmeApi = {
  get: (signal?: AbortSignal) =>
    http.get<ServerACME>('/v1/server/acme', { signal }),
  save: (input: ServerACMEInput, authority: Authority) =>
    http.put<ServerACME>('/v1/server/acme', input, authority),
  remove: (_: void, authority: Authority) =>
    http.delete<ServerACME>('/v1/server/acme', undefined, authority),
}

export const acmeKey = ['settings', 'server-acme'] as const

async function readProviderFile(file: File): Promise<string> {
  if (file.size === 0 || file.size > 16 * 1024) throw new Error()
  const bytes = new Uint8Array(await file.arrayBuffer())
  try {
    const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    if (!text.includes('\u0000')) return text
  } catch {
    // A binary certificate is sent as base64 in the write-only JSON field.
  }
  return 'base64:' + btoa(String.fromCharCode(...bytes))
}

/** Settings › Server address › Certificate › A certificate the server renews by itself: ACME
 *  DNS-01 with the company's DNS provider. The provider's token goes to the server's sealed store
 *  and is never shown again; the served certificate changes only when one is issued. */
export function ServerAcmeSettings() {
  const { t } = useTranslation('serverTrust')
  const client = useQueryClient()
  const query = useQuery({
    queryKey: acmeKey,
    queryFn: ({ signal }) => serverAcmeApi.get(signal),
    retry: false,
  })
  const [email, setEmail] = useState<string | null>(null)
  const [provider, setProvider] = useState<string | null>(null)
  const [directory, setDirectory] = useState<string | null>(null)
  const [token, setToken] = useState('')
  const [fields, setFields] = useState<Record<string, string>>({})
  const fileRead = useRef(0)
  const form = useRef<HTMLFormElement>(null)
  const [fileStatus, setFileStatus] = useState<'reading' | 'error' | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const [removing, setRemoving] = useState(false)
  const save = usePrivilegedMutation<ServerACMEInput, ServerACME>({
    stepUpAction: 'serverTrust',
    mutationFn: serverAcmeApi.save,
    successMessage: () => t('acme.saved'),
    onDone: (state) => {
      client.setQueryData(acmeKey, state)
      form.current?.reset()
      setToken('')
      setFields({})
    },
    onError: (err) => {
      if (!(err instanceof ApiError) || err.status !== 400) return false
      setProblem(err.message)
      return true
    },
  })
  const remove = usePrivilegedMutation<void, ServerACME>({
    stepUpAction: 'serverTrust',
    mutationFn: serverAcmeApi.remove,
    successMessage: () => t('acme.removed'),
    onDone: (state) => {
      client.setQueryData(acmeKey, state)
      setRemoving(false)
    },
    onError: () => {
      setRemoving(false)
      return false
    },
  })
  if (query.isPending) return <StateBlock state="loading" rows={2} />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const state = query.data
  const when = (iso?: string) =>
    iso ? new Date(iso).toLocaleString(currentLocale()) : ''
  const emailValue = email ?? state.email ?? ''
  const providerValue =
    provider ??
    state.provider ??
    (state.providers.includes('cloudflare')
      ? 'cloudflare'
      : state.providers[0]) ??
    ''
  const directoryValue =
    directory ?? (state.enabled ? state.directory : '') ?? ''
  const noStepUp = state.admin_step_up === 'none'
  const noAddress = state.address === ''
  const schema = state.provider_fields?.find(
    (entry) => entry.name === providerValue,
  )
  const keepStored = state.token_stored && providerValue === state.provider
  const values = Object.fromEntries(
    Object.entries(fields).filter(([, value]) => value !== ''),
  )
  const replacing = Object.keys(values).length > 0 || !keepStored
  const missing = schema
    ? replacing &&
      (schema.fields.some(
        (field) => !field.optional && !values[field.name]?.trim(),
      ) ||
        (!!schema.alternatives?.length &&
          !schema.alternatives.some((group) =>
            group.every((name) => values[name]?.trim()),
          )))
    : !keepStored && token.trim() === ''

  const cannotSave =
    fileStatus !== null ||
    save.isPending ||
    noStepUp ||
    noAddress ||
    missing ||
    emailValue.trim() === ''
  const reason = noStepUp
    ? t('acme.stepUp')
    : noAddress
      ? t('acme.address')
      : schema
        ? t('acme.fieldsReason')
        : t('acme.saveReason')
  return (
    <section
      aria-labelledby="server-acme-title"
      className="flex flex-col gap-4 border-t border-border pt-4"
    >
      <div className="flex flex-col gap-1">
        <h3
          id="server-acme-title"
          className="text-body font-semibold text-text"
        >
          {t('acme.title')}
        </h3>
        <p className="text-body text-text-2">{t('acme.description')}</p>
      </div>
      {state.enabled ? (
        <KvList>
          <KvRow label={t('acme.status')}>
            {t('acme.on', { address: state.address })}
          </KvRow>
          {state.last_issued_at ? (
            <KvRow label={t('acme.issued')}>{when(state.last_issued_at)}</KvRow>
          ) : null}
          {state.last_attempt_at ? (
            <KvRow label={t('acme.lastAttempt')}>
              {when(state.last_attempt_at)}
            </KvRow>
          ) : null}
        </KvList>
      ) : null}
      {state.enabled && state.last_error ? (
        <p role="status" className="text-body text-warning">
          {t('acme.failed', { reason: state.last_error })}
        </p>
      ) : null}
      {state.legacy_token ? (
        <p role="status" className="text-body text-text-2">
          {t('acme.legacyToken', {
            name: state.legacy_token.name,
            when: when(state.legacy_token.stored_at),
            command: state.legacy_token.retire_command,
          })}
        </p>
      ) : null}
      <form
        ref={form}
        className="flex flex-col gap-3"
        noValidate
        onSubmit={(event) => {
          event.preventDefault()
          if (cannotSave) return
          setProblem(null)
          save.mutate({
            email: emailValue.trim(),
            provider: providerValue,
            directory: directoryValue.trim() || undefined,
            ...(schema
              ? replacing
                ? { fields: values }
                : {}
              : { token: token.trim() || undefined }),
          })
        }}
      >
        <Field
          label={t('acme.email')}
          htmlFor="server-acme-email"
          description={t('acme.emailHint')}
        >
          <Input
            id="server-acme-email"
            type="email"
            autoComplete="email"
            value={emailValue}
            onChange={(event) => {
              setEmail(event.target.value)
              setProblem(null)
            }}
          />
        </Field>
        <Field label={t('acme.provider')} htmlFor="server-acme-provider">
          <Select
            value={providerValue}
            disabled={save.isPending}
            onValueChange={(value) => {
              fileRead.current++
              setFileStatus(null)
              setFields({})
              setToken('')
              setProblem(null)
              setProvider(value)
            }}
          >
            <SelectTrigger id="server-acme-provider" className="w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {state.providers.map((name) => (
                <SelectItem key={name} value={name}>
                  {t(`acme.providers.${name}`, { defaultValue: name })}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        {state.unavailable_providers?.length ? (
          <details className="text-body text-text-2">
            <summary className="cursor-pointer">
              {t('acme.unavailableTitle')}
            </summary>
            <ul className="mt-2 flex flex-col gap-2">
              {state.unavailable_providers.map((entry) => (
                <li key={entry.name}>
                  <span className="font-semibold text-text">{entry.name}</span>
                  {': '}
                  {t(`acme.unavailable.${entry.reason}`, {
                    defaultValue: entry.detail,
                  })}{' '}
                  <span className="font-mono text-caption">
                    {t('acme.unavailableSource', {
                      sources: entry.sources.join(', '),
                    })}
                  </span>
                </li>
              ))}
            </ul>
          </details>
        ) : null}
        {schema ? (
          <>
            {schema.fields.map((field) => (
              <Field
                key={field.name}
                label={field.name}
                htmlFor={`server-acme-${field.name}`}
              >
                {field.file ? (
                  <Input
                    id={`server-acme-${field.name}`}
                    type="file"
                    disabled={save.isPending}
                    onChange={async (event) => {
                      const file = event.currentTarget.files?.[0]
                      const current = ++fileRead.current
                      setProblem(null)
                      setFields((prior) => ({ ...prior, [field.name]: '' }))
                      setFileStatus(file ? 'reading' : null)
                      if (!file) return
                      try {
                        const value = await readProviderFile(file)
                        if (current === fileRead.current) {
                          setFields((prior) => ({
                            ...prior,
                            [field.name]: value,
                          }))
                          setFileStatus(null)
                        }
                      } catch {
                        if (current === fileRead.current) setFileStatus('error')
                      }
                    }}
                  />
                ) : (
                  <Input
                    id={`server-acme-${field.name}`}
                    type={field.secret ? 'password' : 'text'}
                    autoComplete="off"
                    spellCheck={false}
                    required={replacing && !field.optional}
                    value={fields[field.name] ?? ''}
                    onChange={(event) => {
                      const value = event.target.value
                      setFields((prior) => ({ ...prior, [field.name]: value }))
                      setProblem(null)
                    }}
                  />
                )}
              </Field>
            ))}
            {schema.alternatives?.map((group) => (
              <p key={group.join(',')} className="text-body text-text-2">
                {t('acme.fieldOption', { fields: group.join(' + ') })}
              </p>
            ))}
            {keepStored && (
              <p className="text-body text-text-2">{t('acme.fieldsKept')}</p>
            )}
          </>
        ) : (
          <Field
            label={t('acme.token')}
            htmlFor="server-acme-token"
            description={
              state.token_stored ? t('acme.tokenKept') : t('acme.tokenHint')
            }
          >
            <Input
              id="server-acme-token"
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={token}
              onChange={(event) => {
                setToken(event.target.value)
                setProblem(null)
              }}
            />
          </Field>
        )}
        <Field
          label={t('acme.directory')}
          htmlFor="server-acme-directory"
          description={t('acme.directoryHint')}
        >
          <Input
            id="server-acme-directory"
            type="url"
            mono
            placeholder={state.directory}
            value={directoryValue}
            onChange={(event) => {
              setDirectory(event.target.value)
              setProblem(null)
            }}
          />
        </Field>
        {fileStatus === 'error' || problem ? (
          <p role="alert" className="text-body text-danger">
            {fileStatus === 'error' ? t('acme.fileError') : problem}
          </p>
        ) : null}
        <div className="flex flex-wrap gap-2">
          <DisabledReason disabled={cannotSave} reason={reason}>
            <Button type="submit">
              {state.enabled ? t('acme.update') : t('acme.save')}
            </Button>
          </DisabledReason>
          {state.enabled ? (
            <DisabledReason
              disabled={noStepUp || remove.isPending}
              reason={t('acme.stepUp')}
            >
              <Button
                type="button"
                variant="secondary"
                onClick={() => setRemoving(true)}
              >
                {t('acme.remove')}
              </Button>
            </DisabledReason>
          ) : null}
        </div>
        <ConfirmDialog
          open={removing}
          onOpenChange={setRemoving}
          title={t('acme.removeTitle')}
          confirmLabel={t('acme.remove')}
          pending={remove.isPending}
          onConfirm={() => remove.mutate()}
        >
          <p className="text-body">{t('acme.removeBody')}</p>
        </ConfirmDialog>
      </form>
    </section>
  )
}
