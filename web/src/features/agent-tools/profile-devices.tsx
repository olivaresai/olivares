// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The GPUs of a profile. A confined session opens no device but the ordinary ones, so an
// administrator of the organization lists the GPUs its sessions get, by name: the device paths
// a session on this server opens, and the container names a session in a container is given. A
// session whose GPU is not there does not start. Anybody else who reads the profile reads the
// list as text.
import { Plus } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KvRow } from '@/components/ui/kv'
import { Textarea } from '@/components/ui/textarea'
import { ApiError } from '@/lib/api/errors'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import {
  deviceProblems,
  MAX_DEVICES,
  MAX_DEVICES_EACH,
  sessionDevices,
  typedDevices,
} from './profile-devices-api'
import './i18n'

/** The list as text, one row of the runtime's list; nothing when the profile has none. */
export function ProfileDevicesRow({
  account,
}: {
  account: ProviderAccountDTO
}) {
  const { t } = useTranslation('agentTools')
  const devices = sessionDevices(account)
  if (devices.length === 0) return null
  return (
    <KvRow label={t('devices.title')} align="start">
      <ul className="flex flex-col gap-1">
        {devices.map((device) => (
          <li key={device.name} className="break-words">
            {device.name}{' '}
            <span className="font-mono text-mono-s text-text-2">
              {[...device.nodes, ...device.cdi].join(' ')}
            </span>
          </li>
        ))}
      </ul>
    </KvRow>
  )
}

/** The lowest `gpu<n>` no row has: what an administrator would call the next one. */
function nextName(rows: { name: string }[]): string {
  let n = 0
  while (rows.some((row) => row.name.trim() === `gpu${n}`)) n += 1
  return `gpu${n}`
}

export function ProfileDevices({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const heading = useId()
  const full = useId()
  const stored = sessionDevices(account)
  const [rows, setRows] = useState(() =>
    stored.map((device, key) => ({
      key,
      name: device.name,
      nodes: device.nodes.join('\n'),
      cdi: device.cdi.join('\n'),
    })),
  )
  // Nothing is called wrong while it is being typed: the checks speak from the first Save on.
  const [checked, setChecked] = useState(false)
  const [refused, setRefused] = useState<string | null>(null)
  const typed = typedDevices(rows)
  const problems = deviceProblems(typed)
  const byName = (list: typeof typed) =>
    JSON.stringify([...list].sort((a, b) => (a.name < b.name ? -1 : 1)))
  const changed = byName(typed) !== byName(stored)
  // The tenant travels in the mutation's variables, never from the render that runs it.
  const save = usePrivilegedMutation<
    { value: typeof typed; tenant: string | null },
    unknown
  >({
    stepUpAction: 'agentTools',
    mutationFn: ({ value, tenant }, authority) =>
      agentOpsApi.patchProfile(
        account.account_ref,
        { session_devices: value },
        { tenant, dispatchGuard: authority.dispatchGuard },
      ),
    successMessage: t('devices.saved'),
    // The lists of the tenant the write was asked in (its variables), not the render's.
    invalidateKeys: (_data, { tenant }) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
    ],
    onDone: () => setRefused(null),
    onError: (err) => {
      if (!(err instanceof ApiError) || ![400, 422].includes(err.status))
        return false
      setRefused(err.message)
      return true
    },
  })
  const change = (key: number, part: Partial<(typeof rows)[number]>) =>
    setRows((now) =>
      now.map((row) => (row.key === key ? { ...row, ...part } : row)),
    )
  const submit = () => {
    setChecked(true)
    setRefused(null)
    if (problems.some((problem) => Object.values(problem).some(Boolean))) return
    save.mutate({ value: typed, tenant: activeTenant })
  }
  return (
    <div role="group" aria-labelledby={heading} className="flex flex-col gap-3">
      <div className="flex flex-col gap-1">
        <span id={heading} className="text-body font-bold text-text">
          {t('devices.title')}
        </span>
        <p className="text-caption text-text-2">{t('devices.hint')}</p>
      </div>
      {rows.length > 0 ? (
        <ul className="flex flex-col gap-3">
          {rows.map((row, index) => {
            const problem = checked ? problems[index] : undefined
            return (
              <li key={row.key}>
                <Card>
                  <div className="flex flex-col gap-3 px-4 py-3">
                    <Field
                      label={t('devices.name')}
                      error={
                        problem?.name
                          ? t('devices.nameInvalid')
                          : problem?.twice
                            ? t('devices.nameTwice')
                            : undefined
                      }
                      fix={t('common:fix.pickOther')}
                    >
                      <Input
                        value={row.name}
                        onChange={(event) =>
                          change(row.key, { name: event.target.value })
                        }
                        autoComplete="off"
                        spellCheck={false}
                      />
                    </Field>
                    <Field
                      label={t('devices.nodes')}
                      description={t('devices.nodesHint')}
                      error={
                        problem?.node
                          ? t('devices.nodeInvalid', { value: problem.node })
                          : problem?.manyNodes
                            ? t('devices.many', { max: MAX_DEVICES_EACH })
                            : problem?.none
                              ? t('devices.empty')
                              : undefined
                      }
                      fix={t('devices.fix')}
                    >
                      <Textarea
                        mono
                        rows={3}
                        value={row.nodes}
                        onChange={(event) =>
                          change(row.key, { nodes: event.target.value })
                        }
                        autoComplete="off"
                        spellCheck={false}
                      />
                    </Field>
                    <Field
                      label={t('devices.cdi')}
                      description={t('devices.cdiHint')}
                      error={
                        problem?.cdi
                          ? t('devices.cdiInvalid', { value: problem.cdi })
                          : problem?.manyCdi
                            ? t('devices.many', { max: MAX_DEVICES_EACH })
                            : undefined
                      }
                      fix={t('devices.fix')}
                    >
                      <Textarea
                        mono
                        rows={2}
                        value={row.cdi}
                        onChange={(event) =>
                          change(row.key, { cdi: event.target.value })
                        }
                        autoComplete="off"
                        spellCheck={false}
                      />
                    </Field>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="self-start"
                      aria-label={t('devices.removeName', {
                        name: row.name.trim() || index + 1,
                      })}
                      onClick={() =>
                        setRows((now) =>
                          now.filter((other) => other.key !== row.key),
                        )
                      }
                    >
                      {t('devices.remove')}
                    </Button>
                  </div>
                </Card>
              </li>
            )
          })}
        </ul>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          disabled={rows.length >= MAX_DEVICES}
          aria-describedby={rows.length >= MAX_DEVICES ? full : undefined}
          onClick={() =>
            setRows((now) => [
              ...now,
              {
                key: Math.max(-1, ...now.map((row) => row.key)) + 1,
                name: nextName(now),
                nodes: '',
                cdi: '',
              },
            ])
          }
        >
          <Plus aria-hidden />
          {t('devices.add')}
        </Button>
        {changed ? (
          <Button disabled={save.isPending} onClick={submit}>
            {t('devices.save')}
          </Button>
        ) : null}
      </div>
      {rows.length >= MAX_DEVICES ? (
        <p id={full} className="text-caption text-text-2">
          {t('devices.full', { max: MAX_DEVICES })}
        </p>
      ) : null}
      {refused ? (
        <p role="alert" className="break-words text-body text-danger">
          {refused}
        </p>
      ) : null}
    </div>
  )
}
