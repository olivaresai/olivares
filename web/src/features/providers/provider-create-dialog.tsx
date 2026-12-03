// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { sessionTools, toolName } from '@/lib/api/sessions/engine-tools'
import { firstHourKeys } from '@/features/first-hour/api'
import { webAddress } from '@/features/sessions/terminal-links'
import { useId, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field, FieldError } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import {
  failureText,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { providerKeys, providersApi } from './api'
import { useProviderBoundary } from './auth-boundary'
import {
  CUSTOM_ENDPOINT_KINDS,
  LOCAL_HTTP_KINDS,
  PROVIDER_KINDS,
  recordServesDriver,
} from './kinds'
import { SignInElsewhere } from './sign-in-elsewhere'
import type {
  CreateProviderRequest,
  ProviderKind,
  ProviderPreset,
  ProviderRecordDTO,
} from './types'
import './i18n'

/** The address a local Ollama listens on: the form fills it in whenever the provider is
 * ollama, whether the form opens on it (the setup wizard's "Add a local model") or the
 * operator picks it. */
const OLLAMA_BASE_URL = 'http://127.0.0.1:11434'
const defaultBaseURL = (kind: ProviderKind | '') =>
  kind === 'ollama' ? OLLAMA_BASE_URL : ''

/** A preset's select value; the six kinds keep their own names as values. */
const PRESET = 'preset:'

/** The vendors' own APIs, offered first; an endpoint the person names comes last. */
const VENDOR_KINDS = PROVIDER_KINDS.filter(
  (k) => !CUSTOM_ENDPOINT_KINDS.includes(k),
)

/** The session tools a preset serves, by the engine's binding rule for its kind,
 * endpoint and ref: the same rule that decides whether such a session starts. */
const presetTools = (p: ProviderPreset) =>
  sessionTools()
    .filter((d) => recordServesDriver(p.kind, p.base_url, d, p.ref))
    .map(toolName)
    .join(', ')

/**
 * ProviderCreateDialog — THREE typed fields and one optional, and that is the whole
 * design decision.
 *
 * The reference product solves this with a free-form table of environment variables
 * per instance, which means the operator has to know that Claude reads
 * ANTHROPIC_BASE_URL, that the credential goes in ANTHROPIC_AUTH_TOKEN, and that
 * ANTHROPIC_API_KEY must then be set to an explicitly empty value. That is three
 * pieces of provider trivia to type into text boxes, and it is the console this screen
 * exists to replace. Here the operator chooses a provider and pastes a key.
 *
 * The key leaves the browser ONCE, in this request. It is not stored in component
 * state after the call, it is not echoed back by the engine, and there is no read
 * that returns it — including immediately after writing it.
 */
export function ProviderCreateDialog({
  open,
  onOpenChange,
  onCreated,
  initialKind = PROVIDER_KINDS[0],
  signInElsewhere = false,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  /** Say where a tool signs in with the person's own subscription instead of a key (AI
   * tools): on the Providers page, not where AI tools itself opens this form. */
  signInElsewhere?: boolean
  /** The provider chosen when the form opens: the first one offered, or the one the
   * tool that sent the person here runs on. The form never opens on nothing. */
  initialKind?: ProviderKind
  /** Called with the new record so the caller can offer the next action — testing
   * it — instead of leaving the operator on a list with nothing to do. */
  onCreated?: (record: ProviderRecordDTO) => void
}) {
  const { t } = useTranslation(['providers', 'errors'])
  const { activeTenant, can } = useAuth()
  const boundary = useProviderBoundary()
  // An organization key, nobody's own, is the edition's (Engineer) and an administrator's
  // choice; without it, every key a person adds is their own.
  const OrganizationChoice = can('sessions:provider:admin')
    ? EDITION_SLOTS.ProviderOrganizationChoice
    : undefined
  const [organization, setOrganization] = useState(false)

  const [kind, setKind] = useState<ProviderKind | ''>(initialKind)
  const [presetRef, setPresetRef] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [baseURL, setBaseURL] = useState(() => defaultBaseURL(initialKind))
  const [apiKey, setApiKey] = useState('')
  const [defaultModel, setDefaultModel] = useState('')
  const [advanced, setAdvanced] = useState(false)
  const [error, setError] = useState<string>()
  const missingFieldsId = useId()

  // The engine's vendor table. A governed row registers the governed inference
  // service, which no tool session uses, so this picker of tool providers leaves
  // it out. Without the table the six kinds still work.
  const presetRows = useQuery({
    queryKey: providerKeys.presets,
    queryFn: () => providersApi.presets(),
    enabled: open,
    staleTime: Infinity,
  })
  const presets = (presetRows.data?.items ?? []).filter((p) => !p.governed)
  const preset = presets.find((p) => p.ref === presetRef)
  // The engine names the vendor's pages: only a web address becomes a link.
  const keyHref = preset?.key_url ? webAddress(preset.key_url) : null
  const docsHref = preset?.docs_url ? webAddress(preset.docs_url) : null
  const presetLink = keyHref
    ? { href: keyHref, key: true }
    : docsHref
      ? { href: docsHref, key: false }
      : null

  const reset = () => {
    setKind(initialKind)
    setPresetRef('')
    setDisplayName('')
    setBaseURL(defaultBaseURL(initialKind))
    setApiKey('')
    setDefaultModel('')
    setAdvanced(false)
    setOrganization(false)
    // The dialog stays mounted between openings: a refusal does not outlive it.
    setError(undefined)
  }

  const create = usePrivilegedMutation<void, ProviderRecordDTO>({
    mutationFn: () => {
      // A preset fixes the kind and the vendor's endpoint: the engine reads both
      // from its ref, so no base URL travels.
      const scope =
        OrganizationChoice && organization ? { organization: true } : {}
      const body: CreateProviderRequest = preset
        ? {
            ...scope,
            kind: preset.kind,
            service: preset.ref,
            display_name: displayName.trim() || preset.title,
            ...(preset.local && baseURL.trim()
              ? { base_url: baseURL.trim() }
              : {}),
            ...(preset.local && !apiKey.trim() ? {} : { api_key: apiKey }),
          }
        : {
            ...scope,
            kind: kind as ProviderKind,
            // The name is the operator's label; with none typed it is the provider's own.
            display_name: displayName.trim() || t(`kinds.${kind}`),
            ...(kind === 'ollama' ? {} : { api_key: apiKey }),
            ...(baseURL.trim() ? { base_url: baseURL.trim() } : {}),
            ...(defaultModel.trim()
              ? { default_model: defaultModel.trim() }
              : {}),
          }
      return providersApi.create(body)
    },
    invalidateKeys: () => [
      providerKeys.list(activeTenant, boundary.epoch),
      // What a tool can start on may change with the keys (the first-hour readiness).
      firstHourKeys.all(activeTenant),
    ],
    successMessage: t('create.success'),
    stepUpAction: 'providers',
    onDone: (record) => {
      reset()
      onOpenChange(false)
      if (record) onCreated?.(record)
    },
    // The open dialog hides the toast from screen readers: say it here.
    onError: (err) => {
      setError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })

  // openai_compatible has no official endpoint to assume, so the engine requires
  // one. The form says so before the request rather than after the refusal.
  const endpointRequired =
    !preset && (kind === 'openai_compatible' || kind === 'ollama')
  const keyOptional = kind === 'ollama' || Boolean(preset?.local)
  const missingFields = [
    ...(kind === '' ? [t('create.kind')] : []),
    ...(endpointRequired && !baseURL.trim() ? [t('create.baseURL')] : []),
    ...(!keyOptional && !apiKey.trim() ? [t('create.apiKey')] : []),
  ]
  const ready = missingFields.length === 0

  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready || create.isPending) return
    setError(undefined)
    create.mutate()
  }

  const tools = preset && presetTools(preset)
  const description = tools
    ? t('create.worksWith', { tools })
    : kind && !preset
      ? t(`kindHints.${kind}`)
      : t('create.description')

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (create.isPending) return
        // A key typed before the dialog closes must not survive the next opening:
        // every close — Cancel, X, Escape — resets the form.
        if (!o) reset()
        onOpenChange(o)
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('create.title')}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <form onSubmit={onSubmit} className="flex flex-col gap-3">
          {signInElsewhere ? (
            <p className="text-caption text-text-2">
              <SignInElsewhere />
            </p>
          ) : null}
          <Field label={t('create.kind')} required>
            <Select
              value={preset ? PRESET + preset.ref : kind}
              onValueChange={(v) => {
                const row = presets.find((p) => PRESET + p.ref === v)
                setPresetRef(row?.ref ?? '')
                if (row) {
                  setKind(row.kind)
                  setBaseURL(row.local ? row.base_url : '')
                  setDefaultModel('')
                  setAdvanced(false)
                  return
                }
                setKind(v as ProviderKind)
                setDefaultModel('')
                if (v === 'ollama') {
                  setBaseURL(OLLAMA_BASE_URL)
                  setApiKey('')
                } else if (kind === 'ollama' || v === 'gemini') {
                  setBaseURL('')
                }
              }}
            >
              <SelectTrigger>
                <SelectValue placeholder={t('create.kindPlaceholder')} />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {VENDOR_KINDS.map((k) => (
                    <SelectItem key={k} value={k}>
                      {t(`kinds.${k}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
                <SelectSeparator />
                {presets.length > 0 && (
                  <>
                    <SelectGroup>
                      {presets.map((p) => {
                        const served = presetTools(p)
                        return (
                          <SelectItem
                            key={p.ref}
                            value={PRESET + p.ref}
                            hint={
                              served
                                ? t('create.worksWith', { tools: served })
                                : undefined
                            }
                          >
                            {p.title}
                          </SelectItem>
                        )
                      })}
                    </SelectGroup>
                    <SelectSeparator />
                  </>
                )}
                <SelectGroup>
                  <SelectLabel>{t('create.otherKinds')}</SelectLabel>
                  {CUSTOM_ENDPOINT_KINDS.map((k) => (
                    <SelectItem key={k} value={k}>
                      {t(`kinds.${k}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          <Field
            label={t('create.name')}
            description={t(
              kind === 'ollama' ? 'create.localNameHint' : 'create.nameHint',
            )}
          >
            <Input
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              placeholder={
                preset
                  ? preset.title
                  : kind
                    ? t(`kinds.${kind}`)
                    : t('create.namePlaceholder')
              }
              autoComplete="off"
            />
          </Field>
          {kind !== 'gemini' &&
          (endpointRequired || advanced || preset?.local) ? (
            <Field
              label={t('create.baseURL')}
              required={endpointRequired}
              description={
                kind === 'ollama'
                  ? undefined
                  : t(
                      endpointRequired
                        ? 'create.requiredEndpointHint'
                        : LOCAL_HTTP_KINDS.includes(kind)
                          ? 'create.baseURLLocalHint'
                          : 'create.baseURLHint',
                    )
              }
            >
              <Input
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
                placeholder={t('create.baseURLPlaceholder')}
                autoComplete="off"
                mono
              />
            </Field>
          ) : !preset && kind !== '' && kind !== 'gemini' ? (
            <Button
              type="button"
              variant="link"
              className="self-start"
              onClick={() => setAdvanced(true)}
            >
              {t('create.advanced')}
            </Button>
          ) : null}
          {kind !== 'ollama' && (
            <Field
              label={t('create.apiKey')}
              required={!keyOptional}
              description={t('create.apiKeyHint')}
            >
              <Input
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={t('create.apiKeyPlaceholder')}
                // A credential must not reach the browser's own stores: no
                // autocomplete entry, no spellcheck dictionary, no autocapitalise.
                autoComplete="off"
                spellCheck={false}
                mono
              />
            </Field>
          )}
          {presetLink && (
            <a
              href={presetLink.href}
              target="_blank"
              rel="noreferrer noopener"
              className="inline-flex items-center gap-1 self-start text-caption text-foreground underline underline-offset-2"
            >
              <ExternalLink aria-hidden className="size-3.5" />
              {t(presetLink.key ? 'create.keyLink' : 'create.docsLink', {
                vendor: preset!.title,
              })}
            </a>
          )}
          {(advanced || endpointRequired) && (
            <Field
              label={t('defaultModel.title')}
              description={t('defaultModel.createHint')}
            >
              <Input
                value={defaultModel}
                onChange={(e) => setDefaultModel(e.target.value)}
                maxLength={64}
                autoComplete="off"
                mono
              />
            </Field>
          )}
          {OrganizationChoice && (
            <OrganizationChoice
              checked={organization}
              onCheckedChange={setOrganization}
            />
          )}
          {!ready && (
            <p
              id={missingFieldsId}
              role="status"
              className="text-caption text-muted-foreground"
            >
              {t('create.missingFields', { fields: missingFields.join(', ') })}
            </p>
          )}
          <FieldError fix={t('common:fix.rejected')}>{error}</FieldError>
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              onClick={() => {
                reset()
                onOpenChange(false)
              }}
              disabled={create.isPending}
              offlineOk
            >
              {t('create.cancel')}
            </Button>
            <Button
              type="submit"
              variant="primary"
              disabled={!ready || create.isPending}
              aria-describedby={!ready ? missingFieldsId : undefined}
            >
              {create.isPending && <Spinner className="size-3.5" />}
              {create.isPending ? t('create.registering') : t('create.submit')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
