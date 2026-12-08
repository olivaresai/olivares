// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Add a profile to a tool: a name (the next free one is filled in), and how it signs in,
// Account or API key. An account then continues, in the same dialog, to the tool's own
// official sign-in. The engine decides the name and its answer wins.
//
// The profile is the person's own, with a home of its own (EDITIONS.md P2, every edition:
// POST /provider-accounts/mine with new_profile). Where the edition seam fills
// sharedProfileCreate (P5, Olivares AI Engineer: shared providers), whoever may make an
// account nobody owns also chooses between theirs and a shared one.
import { useRef, useState, type FormEvent } from 'react'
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
import { Segmented } from '@/components/ui/segmented'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import {
  EDITION_SLOTS,
  type AccountCreateScope,
} from '@/features/edition-slots'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useProfileProviders } from '@/features/agentops/profile-authentication'
import type {
  CreateAccountRequest,
  ProviderAccountDTO,
} from '@/lib/api/sessions/types'
import {
  commercialEdition,
  editionCovers,
} from '@/features/console/commercial-edition'
import { ProviderCreateDialog } from '@/features/providers/provider-create-dialog'
import { PROVIDER_KINDS, recordServesDriver } from '@/features/providers/kinds'
import { ApiError } from '@/lib/api/errors'
import { askedIn, useOpenedIn } from '@/lib/auth/asked-in'
import { useAuth } from '@/lib/auth/context'
import {
  failureText,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { toolSignsIn } from '@/lib/api/sessions/engine-tools'
import { ADD_KEY, KeySelect } from './key-select'
import { ownProfileApi } from './own-account'
import { PHONE_SHEET } from './phone-sheet'
import { isProfileName, nextFreeName, profileStem } from './profile-names'
import { ProfileSignInPanel } from './profile-sign-in'
import './i18n'

type Method = 'account' | 'key'
type Whose = 'mine' | 'shared'

interface Created {
  account: ProviderAccountDTO
  /** Prepared for another person to confirm once in Business (EDITIONS P11). */
  preparedFor?: string
  /** The profile exists, but its key could not be set: said in the dialog. */
  bindError?: string
}

export function AddProfileDialog({
  driver,
  toolName,
  taken,
  onOpenChange,
}: {
  driver: string
  toolName: string
  /** Every name the engine has reserved. */
  taken: ReadonlySet<string>
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation('agentTools')
  const { activeTenant, can } = useAuth()
  const openedIn = useOpenedIn(activeTenant)
  // A key is bound with a second call; without it the account would be left unkeyed.
  const canBind = can('sessions:profile:write')
  // A shared profile, where this edition holds shared providers and the person may make one.
  const createShared = can('sessions:account:write')
    ? EDITION_SLOTS.sharedProfileCreate
    : undefined
  const [whose, setWhose] = useState<Whose>('mine')
  const boundary = useAuthBoundary()
  const suggested = nextFreeName(profileStem(driver), taken)
  const [name, setName] = useState(suggested)
  const [typed, setTyped] = useState(false)
  // A tool with no sign-in of its own (Qwen Code, Mistral Vibe, GLM Agent) runs on a key: an
  // account of it would start a sign-in the engine refuses (400).
  const keyOnly = toolSignsIn(driver) === false
  const [method, setMethod] = useState<Method>(keyOnly ? 'key' : 'account')
  const [ownerId, setOwnerId] = useState('')
  const [keyRef, setKeyRef] = useState('')
  const [addingKey, setAddingKey] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState<Created | null>(null)
  const info = useServerInfo()
  const inBusiness =
    info.isSuccess === true &&
    editionCovers(commercialEdition(info.data), 'business')
  // One idempotency key per request body: a retry after a lost answer replays it.
  const keys = useRef(new Map<string, string>())
  const { records, allowed } = useProfileProviders(driver, method === 'key')
  const initialKind =
    PROVIDER_KINDS.find((k) => recordServesDriver(k, undefined, driver)) ??
    PROVIDER_KINDS[0]

  const nameProblem = !name
    ? undefined
    : !isProfileName(name)
      ? t('add.nameInvalid')
      : taken.has(name)
        ? t('add.nameTaken')
        : undefined
  const nameFix = !nameProblem
    ? undefined
    : isProfileName(name)
      ? t('common:fix.pickOther')
      : t('add.nameInvalidFix')
  const missing = !name
    ? t('add.needName')
    : nameProblem
      ? nameProblem
      : method === 'key' && !keyRef
        ? t('add.needKey')
        : undefined

  // Business: an administrator or helpdesk prepares a person's own account on the create
  // route the Shared choice uses (it is never the caller's own, so never /mine).
  const preparedOwner =
    method === 'account' && inBusiness && createShared ? ownerId.trim() : ''

  const request = (n: string | undefined): CreateAccountRequest => {
    const body = {
      driver,
      ...(n ? { name: n } : {}),
      ...(preparedOwner ? { owner_id: preparedOwner } : {}),
    }
    // One key per body and per owner: the same name asked as mine and as shared is two asks.
    const id = JSON.stringify({ ...body, whose })
    if (!keys.current.has(id)) keys.current.set(id, crypto.randomUUID())
    return { ...body, idempotency_key: keys.current.get(id)! }
  }
  const createAccount = (
    body: CreateAccountRequest,
    scope: AccountCreateScope,
  ): Promise<ProviderAccountDTO> =>
    (whose === 'shared' || preparedOwner) && createShared
      ? createShared(body, scope)
      : ownProfileApi.create(body, scope)

  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure), and a resume after the
  // session left that tenant is refused, never sent (`askedIn`).
  const create = usePrivilegedMutation<string | null, Created>({
    stepUpAction: 'agentTools',
    mutationFn: async (tenant, authority) => {
      const scope = askedIn(tenant, {
        dispatchGuard: authority.dispatchGuard,
      })
      let account: ProviderAccountDTO
      try {
        account = await createAccount(request(name), scope)
      } catch (err) {
        // The engine is the authority on names: when it refuses one it filled in, it
        // picks the next free one itself.
        if (typed || !(err instanceof ApiError) || err.status !== 409) throw err
        account = await createAccount(request(undefined), scope)
      }
      if (method !== 'key')
        return {
          account,
          ...(preparedOwner ? { preparedFor: preparedOwner } : {}),
        }
      try {
        await agentOpsApi.patchProfile(
          account.account_ref,
          { auth_source: 'managed_injection', provider_record_ref: keyRef },
          { ...scope, signal: authority.signal },
        )
        return { account }
      } catch (err) {
        return { account, bindError: failureText(err) ?? t('add.bindFailed') }
      }
    },
    successMessage: (made) => t('add.created', { name: made.account.name }),
    invalidateKeys: (_made, tenant) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
    ],
    onDone: (made) => {
      if (made.bindError) {
        setError(t('add.keyNotSet', { error: made.bindError }))
        setDone(made)
      } else if (method === 'account') setDone(made)
      else onOpenChange(false)
    },
    onError: (err) => {
      setError(failureText(err) ?? t('add.failed'))
      return true
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (missing || create.isPending) return
    setError(null)
    create.mutate(openedIn)
  }

  if (done && done.preparedFor)
    return (
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent className={PHONE_SHEET}>
          <DialogHeader>
            <DialogTitle>{t('add.title')}</DialogTitle>
            <DialogDescription>
              {t('add.prepared', { owner: done.preparedFor })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="primary"
              onClick={() => onOpenChange(false)}
              offlineOk
            >
              {t('add.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )

  if (done && !done.bindError)
    return (
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent className={PHONE_SHEET}>
          <DialogHeader>
            <DialogTitle>
              {t('signIn.title', {
                tool: toolName,
                name: done.account.name,
              })}
            </DialogTitle>
            <DialogDescription>{t('signIn.description')}</DialogDescription>
          </DialogHeader>
          <ProfileSignInPanel
            driver={driver}
            name={done.account.name}
            account={done.account}
            tenant={activeTenant}
            autoStart
            onSignedIn={() => onOpenChange(false)}
          />
        </DialogContent>
      </Dialog>
    )

  // The profile exists but its key was not set: the way on is the profile sheet. Creating
  // again would only make a second profile.
  if (done)
    return (
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent className={PHONE_SHEET}>
          <DialogHeader>
            <DialogTitle>{t('add.title')}</DialogTitle>
            <DialogDescription>
              {t('add.created', { name: done.account.name })}
            </DialogDescription>
          </DialogHeader>
          {error ? (
            <p role="alert" className="text-body text-danger">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button
              variant="primary"
              onClick={() => onOpenChange(false)}
              offlineOk
            >
              {t('add.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )

  return (
    <>
      <Dialog
        open
        onOpenChange={(open) =>
          create.isPending ? undefined : onOpenChange(open)
        }
      >
        <DialogContent className={PHONE_SHEET}>
          <DialogHeader>
            <DialogTitle>{t('add.title')}</DialogTitle>
            <DialogDescription>
              {t('add.description', { name: toolName })}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <Field
              label={t('add.name')}
              description={t('add.nameHint')}
              error={nameProblem}
              fix={nameFix}
            >
              <Input
                value={name}
                onChange={(e) => {
                  setName(e.target.value)
                  setTyped(true)
                }}
                disabled={create.isPending}
                maxLength={32}
                autoComplete="off"
                spellCheck={false}
                aria-invalid={!!nameProblem}
              />
            </Field>
            {createShared ? (
              <Field
                label={t('add.whose')}
                description={t(
                  whose === 'shared' ? 'add.sharedHint' : 'add.mineHint',
                )}
              >
                <Segmented
                  aria-label={t('add.whose')}
                  value={whose}
                  onValueChange={setWhose}
                  options={[
                    { value: 'mine', label: t('add.mine') },
                    { value: 'shared', label: t('add.shared') },
                  ]}
                />
              </Field>
            ) : null}
            <Field label={t('add.method')}>
              <Segmented
                aria-label={t('add.method')}
                value={method}
                onValueChange={setMethod}
                options={[
                  keyOnly
                    ? {
                        value: 'account',
                        label: t('add.account'),
                        disabled: true,
                        reason: t('add.keyOnly', { name: toolName }),
                      }
                    : { value: 'account', label: t('add.account') },
                  canBind
                    ? { value: 'key', label: t('add.key') }
                    : {
                        value: 'key',
                        label: t('add.key'),
                        disabled: true,
                        reason: t('add.keyNeedsAccess'),
                      },
                ]}
              />
            </Field>
            {method === 'account' ? (
              <>
                <p className="text-body text-text-2">
                  {t('add.accountHint', { name: toolName })}
                </p>
                {inBusiness && createShared ? (
                  <Field
                    label={t('add.owner')}
                    description={t('add.ownerHint')}
                  >
                    <Input
                      value={ownerId}
                      onChange={(e) => setOwnerId(e.target.value)}
                      disabled={create.isPending}
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </Field>
                ) : null}
              </>
            ) : (
              <Field label={t('add.key')}>
                <KeySelect
                  records={records}
                  addKey={allowed}
                  value={keyRef}
                  disabled={create.isPending}
                  onChange={(e) => {
                    if (e.target.value === ADD_KEY) setAddingKey(true)
                    else setKeyRef(e.target.value)
                  }}
                />
              </Field>
            )}
            {error ? (
              <p role="alert" className="text-body text-danger">
                {error}
              </p>
            ) : null}
            <DialogFooter className="items-center">
              {missing && !nameProblem && !create.isPending ? (
                <p
                  role="status"
                  className="text-caption text-text-2 sm:mr-auto"
                >
                  {missing}
                </p>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                disabled={create.isPending}
                onClick={() => onOpenChange(false)}
                offlineOk
              >
                {t('cancel')}
              </Button>
              <Button
                type="submit"
                variant="primary"
                disabled={!!missing || create.isPending}
              >
                {create.isPending
                  ? t('add.creating')
                  : method === 'account'
                    ? preparedOwner
                      ? t('add.prepare')
                      : t('add.createAndSignIn')
                    : t('add.create')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {addingKey ? (
        <ProviderCreateDialog
          open
          onOpenChange={setAddingKey}
          initialKind={initialKind}
          onCreated={(record) => setKeyRef(record.provider_ref)}
        />
      ) : null}
    </>
  )
}
