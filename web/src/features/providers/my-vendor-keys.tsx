// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// YOUR OWN KEYS: the API keys a person holds for the vendors the server knows. They need no
// right over the organization's providers (`sessions:own-vendor-key:write`), and the engine
// answers only the caller's own. Each key says what its last test found; it is turned on and
// off, replaced, tested and removed here. When a rule of the organization forbids personal
// keys, that rule is named and only turning off and removing stay. An endpoint of the
// person's own is offered to whoever may name one, as the engine says.
import { useQuery } from '@tanstack/react-query'
import {
  Ban,
  ExternalLink,
  Globe,
  MoreHorizontal,
  PlugZap,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import { useId, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Field, FieldError } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { Tile } from '@/components/ui/tile'
import { firstHourKeys } from '@/features/first-hour/api'
import { webAddress } from '@/features/sessions/terminal-links'
import { askedIn } from '@/lib/auth/asked-in'
import { useAuth } from '@/lib/auth/context'
import {
  failureText,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { providerKeys } from './api'
import { useProviderBoundary } from './auth-boundary'
import { ConnectionCell } from './connection-cell'
import {
  CUSTOM_ENDPOINT_KINDS,
  isLocalHttpEndpoint,
  LOCAL_HTTP_KINDS,
  OLLAMA_BASE_URL,
} from './kinds'
import { myVendorKeysApi, myVendorKeysKeys } from './my-vendor-keys-api'
import { hasNoModel, probeDetail, probeHintKey } from './probe'
import { ProviderMark } from './provider-mark'
import type { ProviderKind, ProviderRecordDTO } from './types'
import './i18n'

/** The list row that names an endpoint of the person's own instead of a vendor. */
const OWN_ENDPOINT = 'own-endpoint'

/** Whether this person may keep keys of their own: a token has nobody to own one. */
export function useKeepsOwnKeys(): boolean {
  const { can, principal } = useAuth()
  return can('sessions:own-vendor-key:write') && principal?.kind !== 'token'
}

/** The person's own vendor keys, for any page that holds what is theirs. */
export function MyVendorKeys() {
  const keeps = useKeepsOwnKeys()
  const boundary = useProviderBoundary()
  return keeps ? <OwnKeys key={boundary.key} epoch={boundary.epoch} /> : null
}

function OwnKeys({ epoch }: { epoch: number }) {
  const { t } = useTranslation(['providers', 'errors', 'common'])
  const { activeTenant } = useAuth()
  const headingId = useId()
  const vendorsId = useId()
  const blockedId = useId()
  const [adding, setAdding] = useState<string | null>(null)
  const [replacing, setReplacing] = useState<ProviderRecordDTO | null>(null)
  const [removing, setRemoving] = useState<ProviderRecordDTO | null>(null)
  const [removeError, setRemoveError] = useState<string>()
  const [allVendors, setAllVendors] = useState(false)
  const [showRemoved, setShowRemoved] = useState(false)

  const catalog = useQuery({
    queryKey: myVendorKeysKeys.vendors(activeTenant, epoch),
    queryFn: ({ signal }) => myVendorKeysApi.vendors(signal),
  })
  const keys = useQuery({
    queryKey: myVendorKeysKeys.list(activeTenant, epoch),
    queryFn: ({ signal }) => myVendorKeysApi.list(signal),
  })
  // The person's keys are in the provider list too, and decide what a tool can start on.
  const invalidateKeys = (
    _record: ProviderRecordDTO,
    { tenant }: { tenant: string | null },
  ) => [providerKeys.boundaryScope(tenant, epoch), firstHourKeys.all(tenant)]

  const test = usePrivilegedMutation<
    { ref: string; tenant: string | null },
    ProviderRecordDTO
  >({
    mutationFn: ({ ref, tenant }, authority) =>
      myVendorKeysApi.test(ref, askedIn(tenant, authority)),
    invalidateKeys,
    stepUpAction: 'providers',
    // The verdict, not "the request worked": a refused key is a warning.
    successMessage: (record) => {
      const detail = probeDetail(record)
      return [t(probeHintKey(record)), detail && t('probe.cause', { detail })]
        .filter(Boolean)
        .join(' ')
    },
    successIntent: (record) =>
      record.probe_state === 'ok' && !hasNoModel(record)
        ? 'success'
        : 'warning',
  })
  const turn = usePrivilegedMutation<
    { ref: string; state: 'active' | 'disabled'; tenant: string | null },
    ProviderRecordDTO
  >({
    mutationFn: ({ ref, state, tenant }, authority) =>
      myVendorKeysApi.patch(ref, { state }, askedIn(tenant, authority)),
    invalidateKeys,
    stepUpAction: 'providers',
    successMessage: (_record, { state }) =>
      t(state === 'active' ? 'mine.turnedOn' : 'mine.turnedOff'),
  })
  const remove = usePrivilegedMutation<
    { ref: string; tenant: string | null },
    ProviderRecordDTO
  >({
    mutationFn: ({ ref, tenant }, authority) =>
      myVendorKeysApi.remove(ref, askedIn(tenant, authority)),
    invalidateKeys,
    stepUpAction: 'providers',
    successMessage: t('mine.removed'),
    onDone: () => setRemoving(null),
    // The open dialog hides the toast from screen readers: say it there.
    onError: (err) => {
      setRemoveError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })
  /** A key just stored is not known to work: ask its vendor at once. */
  const testNew = (record: ProviderRecordDTO) =>
    test.mutate({ ref: record.provider_ref, tenant: activeTenant })

  const vendors = catalog.data?.items ?? []
  const policy = catalog.data?.policy
  const blocked = policy?.allowed === false
  const vendorOf = (record: ProviderRecordDTO) =>
    vendors.find((v) =>
      record.service
        ? v.preset === record.service
        : !v.preset && v.kind === record.kind,
    )
  const records = keys.data ?? []
  const kept = records.filter((r) => r.state !== 'revoked')
  const removed = records.filter((r) => r.state === 'revoked')
  const first = vendors.filter((v) => v.first_party)
  // A catalog that marks nobody as first is shown whole.
  const more = first.length ? vendors.length - first.length : 0
  const shownVendors = more && !allVendors ? first : vendors
  const addingVendor = vendors.find((v) => v.ref === adding)

  const row = (record: ProviderRecordDTO) => {
    const vendor = vendorOf(record)
    const on = record.state === 'active'
    const gone = record.state === 'revoked'
    const testing =
      test.isPending && test.variables?.ref === record.provider_ref
    const name = record.display_name || record.kind
    return (
      <BoxedListRow
        key={record.provider_ref}
        role="listitem"
        aria-label={name}
        className="flex-wrap"
      >
        <ProviderMark record={record} catalog={vendor} />
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
          <span className="flex flex-wrap items-center gap-1.5">
            <span className="min-w-0 break-words text-body font-medium text-text">
              {name}
            </span>
            {on ? null : (
              <Badge variant="neutral">{t(`states.${record.state}`)}</Badge>
            )}
          </span>
          <span className="text-caption text-text-2">
            {vendor?.title ?? t(`kinds.${record.kind}`)}
            {record.key_hint ? (
              <>
                {' · '}
                <span className="font-mono">{record.key_hint}</span>
              </>
            ) : null}
          </span>
          {record.base_url ? (
            <span className="font-mono text-caption break-all text-text-2">
              {record.base_url}
            </span>
          ) : null}
        </div>
        {gone ? null : (
          <>
            <div className="min-w-0 basis-44">
              <ConnectionCell record={record} />
            </div>
            <div className="ms-auto flex items-center gap-2">
              {on && !blocked ? (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={testing}
                  onClick={() => testNew(record)}
                >
                  {testing ? (
                    <Spinner size="sm" />
                  ) : (
                    <PlugZap className="size-3.5" />
                  )}
                  {t(testing ? 'actions.testing' : 'actions.test')}
                </Button>
              ) : null}
              <Switch
                checked={on}
                aria-label={t('mine.use', { name })}
                // Under the rule a key can still be turned off, and only that.
                disabled={turn.isPending || (blocked && !on)}
                aria-describedby={blocked && !on ? blockedId : undefined}
                onCheckedChange={(next) =>
                  turn.mutate({
                    ref: record.provider_ref,
                    state: next ? 'active' : 'disabled',
                    tenant: activeTenant,
                  })
                }
              />
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('rowMenu', { name })}
                  >
                    <MoreHorizontal />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {record.kind === 'ollama' || blocked ? null : (
                    <DropdownMenuItem onSelect={() => setReplacing(record)}>
                      <RefreshCw className="size-3.5" />
                      {t('mine.replace')}
                    </DropdownMenuItem>
                  )}
                  <DropdownMenuItem
                    onSelect={() => {
                      setRemoveError(undefined)
                      setRemoving(record)
                    }}
                  >
                    <Trash2 className="size-3.5" />
                    {t('mine.remove')}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          </>
        )}
      </BoxedListRow>
    )
  }

  // A key for an address of the person's own was not given by the vendor of its kind.
  const removingVendor =
    removing && (removing.service || !removing.base_url)
      ? vendorOf(removing)
      : undefined
  return (
    <section
      aria-labelledby={headingId}
      className="flex min-w-0 flex-col gap-3"
    >
      <div className="flex min-w-0 flex-col gap-0.5">
        <h2 id={headingId} className="text-body-l font-semibold text-text">
          {t('mine.title')}
        </h2>
        <p className="text-caption text-text-2">{t('mine.description')}</p>
      </div>

      {blocked ? (
        <Notice tone="warn" icon={<Ban />} id={blockedId}>
          <p>{t('mine.forbidden')}</p>
          {policy?.rule ? (
            <p className="break-words">
              {t('mine.rule', { rule: policy.rule })}
            </p>
          ) : null}
        </Notice>
      ) : null}

      {keys.isError ? (
        <QueryErrorState
          error={keys.error}
          retry={() => void keys.refetch()}
          subject={t('mine.title')}
        />
      ) : keys.isPending ? (
        <Skeleton className="h-16 w-full" />
      ) : (
        <>
          {kept.length === 0 ? (
            <p className="text-body text-text-2">
              {t(blocked ? 'mine.noneBlocked' : 'mine.none')}
            </p>
          ) : null}
          {kept.length || (showRemoved && removed.length) ? (
            <BoxedList role="list" aria-labelledby={headingId}>
              {kept.map(row)}
              {showRemoved ? removed.map(row) : null}
            </BoxedList>
          ) : null}
          {removed.length ? (
            <Button
              variant="link"
              className="self-start"
              aria-expanded={showRemoved}
              onClick={() => setShowRemoved(!showRemoved)}
              offlineOk
            >
              {showRemoved
                ? t('mine.hideRemoved')
                : t('mine.showRemoved', { count: removed.length })}
            </Button>
          ) : null}
        </>
      )}

      {catalog.isError ? (
        <QueryErrorState
          error={catalog.error}
          retry={() => void catalog.refetch()}
          subject={t('mine.vendors')}
        />
      ) : catalog.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : blocked ? null : (
        <>
          <h3 id={vendorsId} className="mt-2 text-body font-semibold text-text">
            {t('mine.vendors')}
          </h3>
          <BoxedList role="list" aria-labelledby={vendorsId}>
            {shownVendors.map((vendor) => (
              <BoxedListRow
                key={vendor.ref}
                role="listitem"
                aria-label={vendor.title}
                className="flex-wrap"
              >
                <ProviderMark
                  record={{
                    display_name: vendor.title,
                    kind: vendor.kind,
                    service: vendor.preset,
                  }}
                  catalog={vendor}
                />
                <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
                  <span className="text-body font-medium text-text">
                    {vendor.title}
                  </span>
                  <VendorPages vendor={vendor} />
                </div>
                <Button
                  size="sm"
                  aria-label={t('mine.addFor', { vendor: vendor.title })}
                  onClick={() => setAdding(vendor.ref)}
                >
                  {t('mine.add')}
                </Button>
              </BoxedListRow>
            ))}
            {catalog.data.custom_endpoints_allowed ? (
              <BoxedListRow
                role="listitem"
                aria-label={t('mine.endpoint')}
                className="flex-wrap"
              >
                <Tile size="row">
                  <Globe />
                </Tile>
                <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
                  <span className="text-body font-medium text-text">
                    {t('mine.endpoint')}
                  </span>
                  <span className="text-caption text-text-2">
                    {t('mine.endpointHint')}
                  </span>
                </div>
                <Button size="sm" onClick={() => setAdding(OWN_ENDPOINT)}>
                  {t('mine.addEndpoint')}
                </Button>
              </BoxedListRow>
            ) : null}
          </BoxedList>
          {more ? (
            <Button
              variant="link"
              className="self-start"
              aria-expanded={allVendors}
              onClick={() => setAllVendors(!allVendors)}
              offlineOk
            >
              {allVendors
                ? t('mine.fewerVendors')
                : t('mine.moreVendors', { count: more })}
            </Button>
          ) : null}
        </>
      )}

      {addingVendor || adding === OWN_ENDPOINT ? (
        <AddKeyDialog
          vendor={addingVendor}
          ownEndpoint={!!catalog.data?.custom_endpoints_allowed}
          invalidateKeys={invalidateKeys}
          onClose={() => setAdding(null)}
          onAdded={testNew}
        />
      ) : null}
      {replacing ? (
        <ReplaceKeyDialog
          record={replacing}
          invalidateKeys={invalidateKeys}
          onClose={() => setReplacing(null)}
          onReplaced={testNew}
        />
      ) : null}
      {removing ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => (open ? undefined : setRemoving(null))}
          title={t('mine.removeTitle', {
            name: removing.display_name || removing.kind,
          })}
          description={t('mine.removeDescription')}
          confirmLabel={t('mine.remove')}
          tone="danger"
          pending={remove.isPending}
          onConfirm={() => {
            setRemoveError(undefined)
            remove.mutate({ ref: removing.provider_ref, tenant: activeTenant })
          }}
        >
          {removingVendor ? (
            <p>{t('mine.removeAtVendor', { vendor: removingVendor.title })}</p>
          ) : null}
          {removeError ? (
            <FieldError fix={t('common:fix.notDone')}>{removeError}</FieldError>
          ) : null}
        </ConfirmDialog>
      ) : null}
    </section>
  )
}

/** The vendor's own pages, where a key is made and where its setup is explained. The engine
 * names them: only a web address becomes a link. */
function VendorPages({
  vendor,
}: {
  vendor: { title: string; key_url?: string; docs_url?: string }
}) {
  const { t } = useTranslation('providers')
  const key = vendor.key_url && webAddress(vendor.key_url)
  const docs = vendor.docs_url && webAddress(vendor.docs_url)
  const link = (href: string, label: string) => (
    <a
      href={href}
      target="_blank"
      rel="noreferrer noopener"
      className="inline-flex min-h-6 items-center gap-1 text-text underline underline-offset-2 focus-ring"
    >
      {label}
      <ExternalLink aria-hidden className="size-3.5" />
    </a>
  )
  if (!key && !docs) return null
  return (
    <span className="flex flex-wrap gap-x-3 text-caption">
      {key ? link(key, t('create.keyLink', { vendor: vendor.title })) : null}
      {docs ? link(docs, t('create.docsLink', { vendor: vendor.title })) : null}
    </span>
  )
}

/** One key, pasted once: for a vendor of the catalog, or for an endpoint the person names.
 * It is mounted when it opens, so nothing typed outlives it. */
function AddKeyDialog({
  vendor,
  ownEndpoint,
  invalidateKeys,
  onClose,
  onAdded,
}: {
  /** The vendor the key is for; without it, the form asks for the endpoint. */
  vendor?: {
    title: string
    kind: string
    preset?: string
    key_url?: string
    docs_url?: string
  }
  ownEndpoint: boolean
  invalidateKeys: (
    record: ProviderRecordDTO,
    vars: { tenant: string | null },
  ) => (readonly unknown[])[]
  onClose: () => void
  onAdded: (record: ProviderRecordDTO) => void
}) {
  const { t } = useTranslation(['providers', 'errors', 'common'])
  const { activeTenant } = useAuth()
  const missingId = useId()
  const [customKind, setCustomKind] = useState<ProviderKind>(
    CUSTOM_ENDPOINT_KINDS[0],
  )
  const [name, setName] = useState('')
  const [baseURL, setBaseURL] = useState('')
  const [apiKey, setApiKey] = useState('')
  const [model, setModel] = useState('')
  const [advanced, setAdvanced] = useState(false)
  const [error, setError] = useState<string>()

  const kind = vendor?.kind ?? customKind
  const keyless = kind === 'ollama'
  // The engine takes a server of the person's own network without a key.
  const keyOptional =
    keyless ||
    (!vendor && kind === 'openai_compatible' && isLocalHttpEndpoint(baseURL))
  const missing = [
    ...(!vendor && !baseURL.trim() ? [t('create.baseURL')] : []),
    ...(!keyOptional && !apiKey.trim() ? [t('create.apiKey')] : []),
  ]
  // The key is read from the form and never put in the mutation's variables: those stay in
  // the mutation cache after the form is gone.
  const add = usePrivilegedMutation<
    { tenant: string | null },
    ProviderRecordDTO
  >({
    mutationFn: ({ tenant }, authority) => {
      const label = name.trim() || (vendor ? '' : t(`kinds.${kind}`))
      return myVendorKeysApi.create(
        {
          ...(vendor?.preset ? { preset: vendor.preset } : { kind }),
          ...(label ? { display_name: label } : {}),
          ...(baseURL.trim() ? { base_url: baseURL.trim() } : {}),
          ...(keyless || !apiKey.trim() ? {} : { api_key: apiKey.trim() }),
          ...(model.trim() ? { default_model: model.trim() } : {}),
        },
        askedIn(tenant, authority),
      )
    },
    invalidateKeys,
    stepUpAction: 'providers',
    successMessage: t('mine.added'),
    onDone: (record) => {
      onClose()
      onAdded(record)
    },
    // The open dialog hides the toast from screen readers: say it here.
    onError: (err) => {
      setError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (missing.length || add.isPending) return
    setError(undefined)
    add.mutate({ tenant: activeTenant })
  }
  const showEndpoint = !vendor || advanced
  return (
    <Dialog
      open
      onOpenChange={(open) => (open || add.isPending ? undefined : onClose())}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {vendor
              ? t('mine.addFor', { vendor: vendor.title })
              : t('mine.addEndpoint')}
          </DialogTitle>
          <DialogDescription>
            {t(keyless ? 'mine.endpointHint' : 'create.description')}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-3">
          {vendor ? (
            <VendorPages vendor={vendor} />
          ) : (
            <Field label={t('create.kind')} required>
              <Select
                value={customKind}
                onValueChange={(v) => {
                  setCustomKind(v as ProviderKind)
                  setApiKey('')
                  // The address a local Ollama listens on, unless one is typed.
                  if (v === 'ollama') setBaseURL(baseURL || OLLAMA_BASE_URL)
                  else if (baseURL === OLLAMA_BASE_URL) setBaseURL('')
                }}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {CUSTOM_ENDPOINT_KINDS.map((k) => (
                    <SelectItem key={k} value={k}>
                      {t(`kinds.${k}`)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          )}
          <Field label={t('create.name')} description={t('create.nameHint')}>
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={vendor?.title ?? t(`kinds.${kind}`)}
              autoComplete="off"
            />
          </Field>
          {showEndpoint ? (
            <Field
              label={t('create.baseURL')}
              required={!vendor}
              description={t(
                !vendor
                  ? 'create.requiredEndpointHint'
                  : LOCAL_HTTP_KINDS.includes(kind)
                    ? 'create.baseURLLocalHint'
                    : 'create.baseURLHint',
              )}
            >
              <Input
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
                placeholder={t('create.baseURLPlaceholder')}
                autoComplete="off"
                mono
              />
            </Field>
          ) : ownEndpoint && !vendor?.preset && kind !== 'gemini' ? (
            <Button
              type="button"
              variant="link"
              className="self-start"
              onClick={() => setAdvanced(true)}
              offlineOk
            >
              {t('create.advanced')}
            </Button>
          ) : null}
          {keyless ? null : (
            <SecretField
              value={apiKey}
              onChange={setApiKey}
              required={!keyOptional}
            />
          )}
          {showEndpoint ? (
            <Field
              label={t('defaultModel.title')}
              description={t('defaultModel.createHint')}
            >
              <Input
                value={model}
                onChange={(e) => setModel(e.target.value)}
                maxLength={64}
                autoComplete="off"
                mono
              />
            </Field>
          ) : null}
          {missing.length ? (
            <p
              id={missingId}
              role="status"
              className="text-caption text-text-2"
            >
              {t('create.missingFields', { fields: missing.join(', ') })}
            </p>
          ) : null}
          <FieldError fix={t('common:fix.rejected')}>{error}</FieldError>
          <KeyFormFooter
            submit={t(vendor ? 'mine.add' : 'mine.addEndpoint')}
            pending={add.isPending}
            missingId={missing.length ? missingId : undefined}
            onClose={onClose}
          />
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** A new key in place of the old one: what runs on it stays bound to it. */
function ReplaceKeyDialog({
  record,
  invalidateKeys,
  onClose,
  onReplaced,
}: {
  record: ProviderRecordDTO
  invalidateKeys: (
    record: ProviderRecordDTO,
    vars: { tenant: string | null },
  ) => (readonly unknown[])[]
  onClose: () => void
  onReplaced: (record: ProviderRecordDTO) => void
}) {
  const { t } = useTranslation(['providers', 'errors', 'common'])
  const { activeTenant } = useAuth()
  const missingId = useId()
  const [apiKey, setApiKey] = useState('')
  const [error, setError] = useState<string>()
  // As when adding one, the key never enters the mutation's variables.
  const replace = usePrivilegedMutation<
    { tenant: string | null },
    ProviderRecordDTO
  >({
    mutationFn: ({ tenant }, authority) =>
      myVendorKeysApi.patch(
        record.provider_ref,
        { api_key: apiKey.trim() },
        askedIn(tenant, authority),
      ),
    invalidateKeys,
    stepUpAction: 'providers',
    successMessage: t('mine.replaced'),
    onDone: (next) => {
      onClose()
      // A key that is off is not tested until it is on.
      if (next.state === 'active') onReplaced(next)
    },
    onError: (err) => {
      setError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })
  const empty = apiKey.trim() === ''
  return (
    <Dialog
      open
      onOpenChange={(open) =>
        open || replace.isPending ? undefined : onClose()
      }
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {t('mine.replaceTitle', {
              name: record.display_name || record.kind,
            })}
          </DialogTitle>
          <DialogDescription>{t('mine.replaceDescription')}</DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (empty || replace.isPending) return
            setError(undefined)
            replace.mutate({ tenant: activeTenant })
          }}
          className="flex flex-col gap-3"
        >
          <SecretField value={apiKey} onChange={setApiKey} required />
          {empty ? (
            <p
              id={missingId}
              role="status"
              className="text-caption text-text-2"
            >
              {t('create.missingFields', { fields: t('create.apiKey') })}
            </p>
          ) : null}
          <FieldError fix={t('common:fix.rejected')}>{error}</FieldError>
          <KeyFormFooter
            submit={t('mine.replace')}
            pending={replace.isPending}
            missingId={empty ? missingId : undefined}
            onClose={onClose}
          />
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** The key's own field: no autocomplete entry and no spellcheck, so the browser keeps
 * nothing of it. */
function SecretField({
  value,
  onChange,
  required,
}: {
  value: string
  onChange: (value: string) => void
  required: boolean
}) {
  const { t } = useTranslation('providers')
  return (
    <Field
      label={t('create.apiKey')}
      required={required}
      description={t('create.apiKeyHint')}
    >
      <Input
        type="password"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={t('create.apiKeyPlaceholder')}
        autoComplete="off"
        spellCheck={false}
        mono
      />
    </Field>
  )
}

function KeyFormFooter({
  submit,
  pending,
  missingId,
  onClose,
}: {
  submit: string
  pending: boolean
  /** The line that says what is still missing: the form cannot be sent until it is gone. */
  missingId?: string
  onClose: () => void
}) {
  const { t } = useTranslation('providers')
  return (
    <DialogFooter>
      <Button
        type="button"
        variant="secondary"
        onClick={onClose}
        disabled={pending}
        offlineOk
      >
        {t('create.cancel')}
      </Button>
      <Button
        type="submit"
        variant="primary"
        disabled={!!missingId || pending}
        aria-describedby={missingId}
      >
        {pending ? <Spinner size="sm" /> : null}
        {pending ? t('create.submitting') : submit}
      </Button>
    </DialogFooter>
  )
}
