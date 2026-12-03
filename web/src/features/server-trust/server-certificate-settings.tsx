// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Upload } from 'lucide-react'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Field, type FieldRenderProps } from '@/components/ui/field'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { KvList, KvRow } from '@/components/ui/kv'
import { StateBlock } from '@/components/ui/state-block'
import { Textarea } from '@/components/ui/textarea'
import { http, type RequestOptions } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { currentLocale } from '@/lib/i18n'
import { privateKeyKind, type PrivateKeyKind } from './private-key-kind'
import './i18n'

export type ServerCertificate = components['schemas']['ServerCertificate']

export type ServerCertificateUpload =
  components['schemas']['ServerCertificateUpload']

type Authority = Pick<RequestOptions, 'signal' | 'dispatchGuard'>

export const serverCertificateApi = {
  get: (signal?: AbortSignal) =>
    http.get<ServerCertificate>('/v1/server/certificate', { signal }),
  upload: (input: ServerCertificateUpload, authority: Authority) =>
    http.put<ServerCertificate>('/v1/server/certificate', input, authority),
  revert: (_: void, authority: Authority) =>
    http.delete<ServerCertificate>(
      '/v1/server/certificate',
      undefined,
      authority,
    ),
}

const certificateKey = ['settings', 'server-certificate'] as const

// The refusals of an upload, each answered at the field it is about with the sentence that names
// the fix. The engine's own text is not shown: it is English and may name details twice.
type Refusal = { field: 'chain' | 'key' | 'form'; key: string }
function refusalOf(err: unknown): Refusal | null {
  if (!(err instanceof ApiError)) return null
  const at = (field: Refusal['field'], key: string): Refusal => ({
    field,
    key: `certificate.errors.${key}`,
  })
  switch (err.code) {
    case 'certificate_unreadable':
      return at('chain', 'unreadable')
    case 'private_key_unreadable':
      return at('key', 'keyUnreadable')
    case 'certificate_key_mismatch':
      return at('key', 'mismatch')
    case 'certificate_key_too_weak':
      return at('key', 'weak')
    case 'certificate_expired':
      return at('chain', 'expired')
    case 'certificate_name_mismatch':
      return at('chain', 'name')
    case 'certificate_chain_incomplete':
      return at('chain', 'chain')
    case 'certificate_invalid':
      return at('chain', 'invalid')
    case 'certificate_address_required':
      return at('form', 'address')
    case 'certificate_set_by_deployment':
      return at('form', 'deployment')
    case 'exposure_requires_step_up':
      return at('form', 'stepUp')
    default:
      return null
  }
}

/** Reads a chosen PEM file; the file never leaves the browser except in the upload. */
function PemFileChooser({
  label,
  accept,
  onFile,
  input,
}: {
  label: string
  accept: string
  onFile: (text: string, file: File) => void
  input?: FieldRenderProps
}) {
  return (
    <label className="inline-flex min-h-11 cursor-pointer items-center gap-2 text-body text-text underline underline-offset-[3px]">
      <Upload className="size-4" aria-hidden />
      {label}
      <input
        {...input}
        type="file"
        accept={accept}
        className="sr-only"
        onChange={(event) => {
          const file = event.target.files?.[0]
          event.target.value = ''
          if (file) void file.text().then((text) => onFile(text, file))
        }}
      />
    </label>
  )
}

// The private-key blocks of a PEM text, and the certificates beside them. A file that holds both
// (one .pem with the chain and the key) puts each where it belongs, so the key is never shown.
const PRIVATE_KEY_BLOCK =
  /-----BEGIN ([A-Z0-9 ]*PRIVATE KEY)-----[\s\S]*?-----END \1-----\r?\n?/g
const CERTIFICATE_BLOCK =
  /-----BEGIN CERTIFICATE-----[\s\S]*?-----END CERTIFICATE-----\r?\n?/g
function splitPem(text: string): { certificates: string; key: string | null } {
  const key = text.match(PRIVATE_KEY_BLOCK)?.[0] ?? null
  if (key === null) return { certificates: text, key: null }
  return { certificates: (text.match(CERTIFICATE_BLOCK) ?? []).join(''), key }
}

/** The chosen key, as the page holds it: the PEM goes in the upload only; what is shown is the
 *  file's name and size and the key's algorithm. */
interface ChosenKey {
  pem: string
  name: string
  size: number
  kind: PrivateKeyKind | null
}

/** Settings › Server address › Certificate: what browsers receive, the company's own in its place,
 *  or the server's own authority again. A change is served at once, with no restart. */
export function ServerCertificateSettings() {
  const { t } = useTranslation('serverTrust')
  const client = useQueryClient()
  const query = useQuery({
    queryKey: certificateKey,
    queryFn: ({ signal }) => serverCertificateApi.get(signal),
    retry: false,
  })
  const [chain, setChain] = useState('')
  const [key, setKey] = useState<ChosenKey | null>(null)
  const [refusal, setRefusal] = useState<Refusal | null>(null)
  const [reverting, setReverting] = useState(false)
  const done = (state: ServerCertificate) => {
    client.setQueryData(certificateKey, state)
    // server-info carries the own authority's fingerprint, which /trust and Server address read.
    void client.invalidateQueries({ queryKey: ['server-info'] })
  }
  const upload = usePrivilegedMutation<
    ServerCertificateUpload,
    ServerCertificate
  >({
    stepUpAction: 'serverTrust',
    mutationFn: serverCertificateApi.upload,
    successMessage: () => t('certificate.uploaded'),
    onDone: (state) => {
      done(state)
      setChain('')
      setKey(null)
    },
    onError: (err) => {
      const refused = refusalOf(err)
      if (refused === null) return false
      setRefusal(refused)
      return true
    },
  })
  const revert = usePrivilegedMutation<void, ServerCertificate>({
    stepUpAction: 'serverTrust',
    mutationFn: serverCertificateApi.revert,
    successMessage: () => t('certificate.reverted'),
    onDone: (state) => {
      done(state)
      setReverting(false)
    },
    onError: () => {
      setReverting(false)
      return false
    },
  })
  if (query.isPending) return <StateBlock state="loading" rows={2} />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const state = query.data
  const date = (iso?: string) =>
    iso ? new Date(iso).toLocaleDateString(currentLocale()) : ''
  const noStepUp = state.admin_step_up === 'none'
  const empty = chain.trim() === '' || key === null
  const chooseKey = (pem: string, name: string, size: number) => {
    setKey({ pem, name, size, kind: privateKeyKind(pem) })
    setRefusal(null)
  }
  // The chain field takes certificates only: a private key pasted or chosen there goes to the key,
  // never into the field, where it would be shown.
  const takeChain = (text: string, name: string) => {
    const { certificates, key: found } = splitPem(text)
    setChain(certificates)
    setRefusal(null)
    if (found !== null) chooseKey(found, name, new Blob([found]).size)
  }
  const keyKind = (kind: PrivateKeyKind | null) => {
    switch (kind?.kind) {
      case 'rsa':
        return t('certificate.keyKind.rsa', { bits: kind.bits })
      case 'ec':
        return t('certificate.keyKind.ec', { curve: kind.curve })
      case 'ed25519':
        return t('certificate.keyKind.ed25519')
      case 'encrypted':
        return t('certificate.keyKind.encrypted')
      default:
        return t('certificate.keyKind.unknown')
    }
  }
  const cannotUpload = upload.isPending || empty || noStepUp
  const sourceLabel = {
    own_authority: t('certificate.sourceOwn'),
    uploaded: t('certificate.sourceUploaded'),
    deployment: t('certificate.sourceDeployment'),
    none: t('certificate.sourceNone'),
  }[state.source]
  const errorAt = (field: Refusal['field']) =>
    refusal?.field === field
      ? t(refusal.key, { address: state.address })
      : undefined
  const fixAt = (field: Refusal['field']) =>
    refusal?.field === field
      ? t(`${refusal.key}Fix`, { address: state.address })
      : undefined
  return (
    <section
      aria-labelledby="server-certificate-title"
      className="flex max-w-xl flex-col gap-4"
    >
      <div className="flex flex-col gap-1">
        <h2
          id="server-certificate-title"
          className="text-body-l font-semibold text-text"
        >
          {t('certificate.title')}
        </h2>
        <p className="text-body text-text-2">{t('certificate.description')}</p>
      </div>
      <KvList>
        <KvRow label={t('certificate.source')}>{sourceLabel}</KvRow>
        {state.subject ? (
          <KvRow label={t('certificate.subject')} mono>
            {state.subject}
          </KvRow>
        ) : null}
        {state.issuer ? (
          <KvRow label={t('certificate.issuer')} mono>
            {state.issuer}
          </KvRow>
        ) : null}
        {state.not_after ? (
          <KvRow label={t('certificate.expires')}>
            {date(state.not_after)}
          </KvRow>
        ) : null}
        {state.fingerprint_sha256 ? (
          <KvRow label={t('certificate.fingerprint')} mono>
            <span className="break-all">{state.fingerprint_sha256}</span>
          </KvRow>
        ) : null}
      </KvList>
      {state.source !== 'none' && state.expires_soon ? (
        <p role="status" className="text-body text-warning">
          {t('certificate.expiresSoon', { date: date(state.not_after) })}
        </p>
      ) : null}
      {state.source !== 'none' && state.address && !state.covers_address ? (
        <p role="status" className="text-body text-warning">
          {t('certificate.notCovering', { address: state.address })}
        </p>
      ) : null}
      {state.source === 'deployment' ? (
        <p className="text-body">
          {withInlineCommands(t('certificate.deployment'), 'code')}
        </p>
      ) : null}
      {state.uploadable ? (
        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault()
            if (cannotUpload) return
            setRefusal(null)
            if (key === null) return
            upload.mutate({ certificate_pem: chain, private_key_pem: key.pem })
          }}
        >
          <Field
            label={t('certificate.chainLabel')}
            htmlFor="server-certificate-chain"
            description={t('certificate.chainHint')}
            error={errorAt('chain')}
            fix={fixAt('chain')}
          >
            <Textarea
              id="server-certificate-chain"
              mono
              rows={6}
              spellCheck={false}
              autoComplete="off"
              placeholder="-----BEGIN CERTIFICATE-----"
              value={chain}
              onChange={(event) =>
                takeChain(event.target.value, t('certificate.keyPasted'))
              }
            />
          </Field>
          <PemFileChooser
            label={t('certificate.chooseChain')}
            accept=".pem,.crt,.cer,.txt"
            onFile={(text, file) => takeChain(text, file.name)}
          />
          <Field
            label={t('certificate.keyLabel')}
            htmlFor="server-certificate-key"
            description={t('certificate.keyHint')}
            error={errorAt('key')}
            fix={fixAt('key')}
          >
            {(input) => (
              <div className="flex flex-col gap-1">
                <PemFileChooser
                  label={t('certificate.chooseKey')}
                  accept=".pem,.key,.txt"
                  input={input}
                  onFile={(text, file) => {
                    const { key: found } = splitPem(text)
                    if (found !== null)
                      chooseKey(found, file.name, new Blob([found]).size)
                    else chooseKey(text, file.name, file.size)
                  }}
                />
                {key !== null ? (
                  <div className="flex flex-wrap items-center gap-x-2">
                    <p role="status" className="text-body text-text">
                      {t('certificate.keyChosen', {
                        name: key.name,
                        size: key.size.toLocaleString(currentLocale()),
                      })}
                      {' · '}
                      {keyKind(key.kind)}
                    </p>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        setKey(null)
                        setRefusal(null)
                      }}
                    >
                      {t('certificate.keyRemove')}
                    </Button>
                  </div>
                ) : null}
              </div>
            )}
          </Field>
          {refusal?.field === 'form' ? (
            <p role="alert" className="text-body text-danger">
              {withInlineCommands(t(refusal.key), 'code')}{' '}
              {withInlineCommands(t(`${refusal.key}Fix`), 'code')}
            </p>
          ) : null}
          <div className="flex flex-wrap gap-2">
            <DisabledReason
              disabled={cannotUpload}
              reason={
                noStepUp
                  ? t('certificate.stepUp')
                  : t('certificate.uploadReason')
              }
            >
              <Button type="submit">{t('certificate.upload')}</Button>
            </DisabledReason>
            {state.source === 'uploaded' ? (
              <DisabledReason
                disabled={noStepUp || revert.isPending}
                reason={t('certificate.stepUp')}
              >
                <Button
                  type="button"
                  variant="secondary"
                  onClick={() => setReverting(true)}
                >
                  {t('certificate.revert')}
                </Button>
              </DisabledReason>
            ) : null}
          </div>
          <ConfirmDialog
            open={reverting}
            onOpenChange={setReverting}
            title={t('certificate.revertTitle')}
            confirmLabel={t('certificate.revert')}
            pending={revert.isPending}
            onConfirm={() => revert.mutate()}
          >
            <p className="text-body">{t('certificate.revertBody')}</p>
          </ConfirmDialog>
        </form>
      ) : null}
    </section>
  )
}
