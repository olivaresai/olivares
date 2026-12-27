// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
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
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { sessionTools, toolName } from '@/lib/api/sessions/engine-tools'
import {
  AuthorityLostError,
  useAuthBoundary,
} from '@/lib/api/sessions/auth-boundary'
import {
  ProfileAuthenticationFields,
  useProfileProviders,
} from './profile-authentication'
import type {
  CreateProfileRequest,
  ProviderProfileDTO,
} from '@/lib/api/sessions/types'
import './i18n'

/**
 * Driver keys offered as SUGGESTIONS. The set is open on the engine — any lowercase
 * key of the right shape is accepted — and nothing here reads launchability off the
 * name. The server's `operable` is the legacy enablement flag, reported after
 * registration; launch requirements are a later point read.
 */
const selectClass =
  'h-9 w-full min-w-0 rounded-md border border-ctl-border bg-background px-3 text-body focus-ring'
// The tool's own login, kept in its own folders, unless the operator picks otherwise.
const DEFAULT_AUTHENTICATION = { source: 'provider_account_home', provider: '' }

/**
 * ProfileCreateDialog — registers a provider profile on this node's execution
 * environment, on homes the server makes or, for an administrator of the
 * organization, on homes that ALREADY EXIST there. The browser sends a driver key, homes,
 * label and explicit authentication references: the server canonicalises and validates the paths on the
 * node that owns them (absolute, symlinks resolved, existing, a directory), never
 * creates a missing home, installs nothing and logs nothing in. No environment_ref
 * is sent — the node registers on its own environment, and a profile for another
 * environment is registered from that environment, the only one that can validate
 * its paths. No credential travels here, and none is asked for.
 */
export function ProfileCreateDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  localEnvironment?: string
}) {
  const boundary = useAuthBoundary()
  const { can } = useAuth()
  return can('sessions:profile:write') ? (
    <ProfileCreateForm key={boundary.key} {...props} />
  ) : null
}

function ProfileCreateForm({
  open,
  onOpenChange,
  localEnvironment,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  /** This node's execution environment as a local profile reported it, when one is
   * known — shown so the operator knows WHICH machine validates the paths. */
  localEnvironment?: string
}) {
  const { t } = useTranslation('agentops')
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const driverId = useId()

  const [driver, setDriver] = useState('claude')
  const [configHome, setConfigHome] = useState('')
  const [userHome, setUserHome] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [authentication, setAuthentication] = useState(DEFAULT_AUTHENTICATION)
  // Only an administrator of the organization names a profile's folders (the server
  // answers 403 to anyone else); without them the server makes the profile's own.
  const mayNameHomes = can('sessions:profile:admin')
  const providers = useProfileProviders(
    driver,
    open && authentication.source === 'managed_injection',
  )
  const bindingReady =
    authentication.source !== 'managed_injection' ||
    providers.records.some((r) => r.provider_ref === authentication.provider)

  const reset = () => {
    setDriver('claude')
    setConfigHome('')
    setUserHome('')
    setDisplayName('')
    setAuthentication(DEFAULT_AUTHENTICATION)
  }

  const create = usePrivilegedMutation<string | null, ProviderProfileDTO>({
    stepUpAction: 'providers',
    // The tenant travels in the variables, captured at the click (react-query
    // gives a paused mutation the newest render's closure); the hook also
    // refuses a resume across tenants.
    mutationFn: (tenant, authority) => {
      if (!can('sessions:profile:write') || !bindingReady)
        throw new AuthorityLostError()
      const name = displayName.trim()
      const body: CreateProfileRequest = {
        driver: driver.trim(),
        ...(mayNameHomes
          ? { config_home: configHome.trim(), user_home: userHome.trim() }
          : {}),
        ...(name ? { display_name: name } : {}),
        ...(authentication.source
          ? { auth_source: authentication.source }
          : {}),
        ...(authentication.source === 'managed_injection'
          ? { provider_record_ref: authentication.provider }
          : {}),
      }
      return agentOpsApi.createProfile(body, { tenant, ...authority })
    },
    invalidateKeys: () => [agentOpsKeys.profiles(activeTenant, boundary.epoch)],
    successMessage: t('profiles.create.success'),
    onDone: () => {
      reset()
      onOpenChange(false)
    },
  })

  // With the tool's own login both homes may stay empty: the server uses the tool's
  // standard folders. With an API key from Providers they may too: the server makes
  // the profile's own (provider_profile.go managedProfileHomes, HU-R16). Otherwise,
  // or once one is named, both are named.
  const homesOptional =
    authentication.source === 'provider_account_home' ||
    authentication.source === 'managed_injection'
  const homesNamed = configHome.trim() !== '' && userHome.trim() !== ''
  const homesEmpty = configHome.trim() === '' && userHome.trim() === ''
  const homesReady = mayNameHomes
    ? homesNamed || (homesOptional && homesEmpty)
    : homesOptional
  const ready = driver.trim() !== '' && homesReady && bindingReady
  // What keeps Register disabled, said next to it rather than left to be guessed.
  const missing = !bindingReady
    ? t('profiles.create.missingProvider')
    : !homesReady
      ? !mayNameHomes
        ? t('profiles.create.missingSource')
        : homesOptional
          ? t('profiles.create.missingHomesOrNone')
          : t('profiles.create.missingHomes')
      : null

  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    if (ready && !create.isPending) create.mutate(activeTenant)
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (create.isPending ? undefined : onOpenChange(o))}
    >
      <DialogContent className="max-h-[90svh] max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('profiles.create.title')}</DialogTitle>
          <DialogDescription>
            {mayNameHomes
              ? t('profiles.create.description')
              : t('profiles.create.homesMade')}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={onSubmit} className="flex flex-col gap-3">
          <Field label={t('profiles.create.driver')} htmlFor={driverId}>
            <select
              id={driverId}
              className={selectClass}
              value={driver}
              onChange={(e) => {
                setDriver(e.target.value)
                setAuthentication((value) => ({ ...value, provider: '' }))
              }}
            >
              {/* The drivers this engine launches, by the tool's own name, from its own table. */}
              {sessionTools().map((key) => (
                <option key={key} value={key}>
                  {toolName(key)}
                </option>
              ))}
            </select>
          </Field>
          <ProfileAuthenticationFields
            value={authentication}
            onChange={setAuthentication}
            providers={providers}
            disabled={create.isPending}
          />
          {mayNameHomes && (
            <>
              {homesOptional && (
                <p className="text-caption text-muted-foreground">
                  {authentication.source === 'managed_injection'
                    ? t('profiles.create.homesOptionalManaged')
                    : t('profiles.create.homesOptional')}
                </p>
              )}
              <Field
                label={t('profiles.create.configHome')}
                description={t('profiles.create.configHomeHint')}
              >
                <Input
                  value={configHome}
                  onChange={(e) => setConfigHome(e.target.value)}
                  placeholder={t('profiles.create.configHomePlaceholder')}
                  autoComplete="off"
                  mono
                />
              </Field>
              <Field
                label={t('profiles.create.userHome')}
                description={t('profiles.create.userHomeHint')}
              >
                <Input
                  value={userHome}
                  onChange={(e) => setUserHome(e.target.value)}
                  placeholder={t('profiles.create.userHomePlaceholder')}
                  autoComplete="off"
                  mono
                />
              </Field>
            </>
          )}
          <Field label={t('profiles.create.displayName')}>
            <Input
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              placeholder={t('profiles.create.displayNamePlaceholder')}
            />
          </Field>
          {mayNameHomes && (
            <p className="text-caption text-muted-foreground">
              {localEnvironment
                ? t('profiles.create.environmentKnown', {
                    env: localEnvironment,
                  })
                : t('profiles.create.environmentUnknown')}
            </p>
          )}
          {missing && !create.isPending ? (
            <p role="status" className="text-caption text-muted-foreground">
              {missing}
            </p>
          ) : null}
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              onClick={() => onOpenChange(false)}
              disabled={create.isPending}
              offlineOk
            >
              {t('browser.cancel')}
            </Button>
            <Button
              type="submit"
              variant="primary"
              disabled={!ready || create.isPending}
            >
              {create.isPending && <Spinner className="size-3.5" />}
              {create.isPending
                ? t('profiles.create.submitting')
                : t('profiles.create.submit')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
