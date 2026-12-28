// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useInfiniteQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { sessionTools, toolName } from '@/lib/api/sessions/engine-tools'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { profileName, type ProviderProfileDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import {
  failureText,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { providerKeys } from './api'
import { useProviderBoundary } from './auth-boundary'
import { recordServesDriver } from './kinds'
import type { ProviderRecordDTO } from './types'
import './i18n'

export function ProviderBindDialog({
  record,
  open,
  onOpenChange,
}: {
  record: ProviderRecordDTO
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation(['providers', 'errors'])
  const { can, activeTenant } = useAuth()
  const boundary = useProviderBoundary()
  const [selected, setSelected] = useState('')
  const [error, setError] = useState<string>()
  const allowed = can('sessions:profile:read') && can('sessions:profile:write')
  const profiles = useInfiniteQuery({
    queryKey: [
      ...providerKeys.boundaryScope(activeTenant, boundary.epoch),
      'bind-profiles',
      record.provider_ref,
    ],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ signal, pageParam }) =>
      agentOpsApi.listProfiles(
        { state: 'active', cursor: pageParam },
        { signal },
      ),
    getNextPageParam: (last) => (last.has_more ? last.cursor : undefined),
    enabled: open && allowed,
  })
  // Which accounts can run on the key is the engine's tool table's to say.
  const pending = useEngineToolsComing() || profiles.isPending
  const candidates = (
    profiles.data?.pages.flatMap((page) => page.items) ?? []
  ).filter(
    (profile) =>
      profile.state === 'active' &&
      recordServesDriver(
        record.kind,
        record.base_url,
        profile.driver,
        record.service,
      ),
  )
  // The tools that run on this key: with no account of theirs yet, the way on is the one
  // every edition has, a session of that tool, whose account the engine sets up at its start
  // on the person's own key. Adding an account nobody owns is shared
  // providers (P5, Olivares AI Engineer): AI tools is offered only where that opens.
  const keyTools = sessionTools().filter((driver) =>
    recordServesDriver(record.kind, record.base_url, driver, record.service),
  )
  const engineer = useLicensedCapability('engineer')
  const addsAccounts =
    !!EDITION_SLOTS.sharedProfileCreate &&
    engineer.canAuthor &&
    can('sessions:account:write')
  const mayStart = keyTools.length > 0 && can('sessions:run:write')
  const empty =
    allowed &&
    !pending &&
    profiles.isSuccess &&
    candidates.length === 0 &&
    !profiles.hasNextPage
  const startSession = () => {
    onOpenChange(false)
    useNewSessionDialog.setState({
      open: true,
      advanced: null,
      draft: { tool: keyTools[0] },
      opener: null,
    })
  }
  const bind = usePrivilegedMutation<string | null, ProviderProfileDTO>({
    mutationFn: async (tenant, authority) => {
      if (
        !can('sessions:profile:write') ||
        !can('sessions:profile:read') ||
        record.state !== 'active'
      )
        throw Error(t('bind.unavailable'))
      // Checked in the tenant it is bound in, so the check is of the profile it patches.
      const profile = await agentOpsApi.getProfile(selected, {
        tenant,
        signal: authority.signal,
      })
      if (
        profile.state !== 'active' ||
        !recordServesDriver(
          record.kind,
          record.base_url,
          profile.driver,
          record.service,
        )
      )
        throw Error(t('bind.unavailable'))
      authority.dispatchGuard()
      return agentOpsApi.patchProfile(
        selected,
        {
          provider_record_ref: record.provider_ref,
          auth_source: 'managed_injection',
        },
        // The tenant of the click, in the variables (the hook also refuses a
        // resume across tenants).
        { tenant, ...authority },
      )
    },
    stepUpAction: 'providers',
    successMessage: t('bind.success'),
    invalidateKeys: () => [agentOpsKeys.profiles(activeTenant, boundary.epoch)],
    onDone: () => onOpenChange(false),
    // The open dialog hides the toast from screen readers: say it here.
    onError: (err) => {
      setError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!bind.isPending) onOpenChange(value)
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('bind.title')}</DialogTitle>
          <DialogDescription>
            {t('bind.description', { name: record.display_name })}
          </DialogDescription>
        </DialogHeader>
        {!allowed ? (
          <p role="alert">{t('bind.unavailable')}</p>
        ) : pending ? (
          <Spinner />
        ) : profiles.isError ? (
          <p role="alert">{t('bind.loadError')}</p>
        ) : empty ? (
          // No account to choose: one sentence and the next step, never an empty list.
          <div className="flex flex-col items-start gap-2">
            <p className="text-body text-muted-foreground">
              {t('bind.empty', { name: record.display_name })}
            </p>
            {addsAccounts ? (
              <AppLink
                href="/agent-tools"
                // The dialog lives over the page: a plain click leaves with it.
                onClick={(e) => {
                  if (e.button === 0 && !(e.metaKey || e.ctrlKey || e.shiftKey))
                    onOpenChange(false)
                }}
              >
                {t('bind.openTools')}
              </AppLink>
            ) : null}
          </div>
        ) : (
          <>
            <Field label={t('bind.profile')}>
              <Select
                value={selected}
                onValueChange={setSelected}
                disabled={bind.isPending}
              >
                <SelectTrigger aria-label={t('bind.profile')}>
                  <SelectValue placeholder={t('bind.choose')} />
                </SelectTrigger>
                <SelectContent>
                  {candidates.map((profile) => (
                    <SelectItem
                      key={profile.profile_ref}
                      value={profile.profile_ref}
                    >
                      {profileName(profile) ?? profile.profile_ref} ·{' '}
                      {toolName(profile.driver)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {profiles.hasNextPage && (
              <Button
                variant="secondary"
                disabled={profiles.isFetchingNextPage}
                onClick={() => void profiles.fetchNextPage()}
              >
                {t('bind.more')}
              </Button>
            )}
          </>
        )}
        <FieldError fix={t('common:fix.notDone')}>{error}</FieldError>
        <DialogFooter>
          <Button
            variant="secondary"
            disabled={bind.isPending}
            onClick={() => onOpenChange(false)}
            offlineOk
          >
            {t('create.cancel')}
          </Button>
          {empty ? (
            mayStart ? (
              <Button variant="primary" onClick={startSession}>
                {t('bind.startSession')}
              </Button>
            ) : null
          ) : (
            <Button
              disabled={
                !allowed ||
                !candidates.some((p) => p.profile_ref === selected) ||
                bind.isPending
              }
              onClick={() => {
                setError(undefined)
                bind.mutate(activeTenant)
              }}
            >
              {bind.isPending && <Spinner className="size-3.5" />}
              {t('bind.title')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
