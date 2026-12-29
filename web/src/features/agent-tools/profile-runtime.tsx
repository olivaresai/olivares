// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The runtime of a profile. Every tool's profile has what the engine applies to any tool:
// for a superadmin, the executable it runs (one of the executables the engine detected for
// the tool, which it version-probes before each launch), the GPUs its sessions get
// (profile-devices.tsx), and its configuration directory for the profile's owner and
// superadmins.
//
// A Claude Code profile also has the token count its sessions compact at (the engine sets
// Claude Code's own CLAUDE_CODE_AUTO_COMPACT_WINDOW from it on every launch; a session
// already running keeps the value it started with; empty uses Claude's own default), its
// launch arguments and environment variables, each on the engine's allow-list for the tool
// (the engine refuses the rest and says why), and idle compaction. The engine owns the
// launch of the other tools end to end through their protocol (Codex app-server, ACP), so
// it takes none of those for them, and they are not offered.
//
// A Claude Code or Codex profile also has the model and effort its new sessions start on
// when nobody picks one (profile-runtime-defaults.tsx): both tools take them at launch.
//
// A person who may read a profile and not change it reads the same runtime as text
// (ProfileRuntimeSummary): what the engine applies to the profile's new sessions. Nothing
// in it is a secret: the variables passed the engine's allow-list, which refuses any that
// carries a credential, and the configuration directory is there only when the engine gave
// it to this person.
import { useId, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import { PathText } from '@/components/ui/path-text'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatDuration } from '@/lib/duration'
import { formatInt } from '@/lib/format'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { agentToolsApi } from './api'
import { choosableExecutables } from './inventory'
import { ProfileDevices, ProfileDevicesRow } from './profile-devices'
import { sessionDevices } from './profile-devices-api'
import {
  SessionDefaults,
  SessionDefaultsSummary,
} from './profile-runtime-defaults'
import { ConfigDir, IdleCompaction } from './profile-runtime-idle'
import './i18n'

/** The tools whose launch takes a model and an effort, and whose models this console
 * lists: their profiles set the defaults of their new sessions. */
function takesSessionDefaults(driver: string): boolean {
  return driver === 'claude' || driver === 'codex'
}

/** Who declares the devices a profile gives its sessions: they are the server's hardware. */
const DECLARES_DEVICES = 'tenant:admin'

/** Claude Code's own range for the window, in tokens (the engine refuses the rest). */
const MIN_WINDOW = 100_000
const MAX_WINDOW = 1_000_000

/** The tokens typed, 0 for none (empty), or undefined when it is not a whole number in
 * the tool's range. */
function windowOf(text: string): number | undefined {
  const typed = text.trim()
  if (typed === '') return 0
  if (!/^[1-9]\d*$/.test(typed)) return undefined
  const tokens = Number(typed)
  return tokens >= MIN_WINDOW && tokens <= MAX_WINDOW ? tokens : undefined
}

export function ProfileRuntime({ account }: { account: ProviderAccountDTO }) {
  const { isSuperadmin, can } = useAuth()
  if (account.driver === 'claude') return <ClaudeRuntime account={account} />
  const defaults = takesSessionDefaults(account.driver)
  const devices = can(DECLARES_DEVICES) || sessionDevices(account).length > 0
  // Nothing of the runtime is this person's to see: no empty section.
  if (!defaults && !isSuperadmin && !account.config_dir && !devices) return null
  return (
    <RuntimeSection>
      {defaults ? <SessionDefaults account={account} /> : null}
      {isSuperadmin ? <Executable account={account} /> : null}
      <Devices account={account} />
      <ConfigDir account={account} />
    </RuntimeSection>
  )
}

/** The GPUs its sessions get: an administrator of the organization lists them, and whoever
 * else changes the profile reads them. */
function Devices({ account }: { account: ProviderAccountDTO }) {
  const { can } = useAuth()
  if (can(DECLARES_DEVICES)) return <ProfileDevices account={account} />
  if (sessionDevices(account).length === 0) return null
  return (
    <KvList>
      <ProfileDevicesRow account={account} />
    </KvList>
  )
}

/** The runtime as a person who may read the profile and not change it sees it: each
 * setting the engine applies to the profile's new sessions, or the tool's own default. */
export function ProfileRuntimeSummary({
  account,
}: {
  account: ProviderAccountDTO
}) {
  const { t, i18n } = useTranslation('agentTools')
  const claude = account.driver === 'claude'
  const defaults = takesSessionDefaults(account.driver)
  // Nothing of the runtime is this person's to read: no empty section.
  if (!defaults && !account.config_dir && !sessionDevices(account).length)
    return null
  const args = (account.launch_args ?? []).join(' ')
  const env = Object.entries(account.launch_env ?? {})
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([name, value]) => `${name}=${value}`)
    .join(' ')
  const tokens = account.auto_compact_window ?? 0
  const minutes = account.idle_compact_minutes ?? 0
  return (
    <RuntimeSection>
      <KvList>
        {defaults ? <SessionDefaultsSummary account={account} /> : null}
        {claude ? (
          <>
            <KvRow label={t('runtime.autoCompact')}>
              {tokens
                ? t('runtime.tokens', { value: formatInt(tokens) })
                : t('runtime.toolDefault')}
            </KvRow>
            <KvRow label={t('runtime.launchArgs')} mono={!!args}>
              {args || t('runtime.none')}
            </KvRow>
            <KvRow label={t('runtime.launchEnv')} mono={!!env}>
              {env || t('runtime.none')}
            </KvRow>
            <KvRow label={t('runtime.idleCompact')}>
              {minutes
                ? formatDuration(minutes * 60, i18n.language)
                : t('runtime.never')}
            </KvRow>
          </>
        ) : null}
        <ProfileDevicesRow account={account} />
        {account.config_dir ? (
          <KvRow label={t('runtime.configDir')}>
            <PathText value={account.config_dir} tone="muted" size="small" />
          </KvRow>
        ) : null}
      </KvList>
    </RuntimeSection>
  )
}

/** The runtime's region, named by its heading. */
function RuntimeSection({ children }: { children: ReactNode }) {
  const { t } = useTranslation('agentTools')
  const heading = useId()
  return (
    <section aria-labelledby={heading} className="flex flex-col gap-3">
      <h3 id={heading} className="text-body font-medium text-text">
        {t('runtime.title')}
      </h3>
      {children}
    </section>
  )
}

function ClaudeRuntime({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant, isSuperadmin } = useAuth()
  const boundary = useAuthBoundary()
  const stored = account.auto_compact_window ?? 0
  const [text, setText] = useState(stored ? String(stored) : '')
  const tokens = windowOf(text)
  const changed = tokens !== stored
  const save = usePrivilegedMutation<
    { value: number; tenant: string | null },
    unknown
  >({
    stepUpAction: 'agentTools',
    mutationFn: ({ value, tenant }, authority) =>
      agentOpsApi.patchProfile(
        account.account_ref,
        { auto_compact_window: value },
        // The tenant of the click, in the variables (the hook also refuses a
        // resume across tenants).
        { tenant, ...authority },
      ),
    successMessage: t('runtime.saved'),
    // The lists of the tenant the write was asked in (its variables), not the render's.
    invalidateKeys: (_data, { tenant }) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
    ],
  })
  return (
    <RuntimeSection>
      <SessionDefaults account={account} />
      <Field
        label={t('runtime.autoCompact')}
        description={t('runtime.autoCompactHint')}
        error={
          tokens === undefined ? t('runtime.autoCompactInvalid') : undefined
        }
        fix={t('common:fix.wholeNumber')}
      >
        <Input
          value={text}
          onChange={(event) => setText(event.target.value)}
          inputMode="numeric"
          autoComplete="off"
          spellCheck={false}
          placeholder={t('runtime.autoCompactPlaceholder')}
        />
      </Field>
      {changed ? (
        <Button
          className="self-start"
          disabled={tokens === undefined || save.isPending}
          onClick={() =>
            tokens !== undefined &&
            save.mutate({ value: tokens, tenant: activeTenant })
          }
        >
          {t('profiles.save')}
        </Button>
      ) : null}
      <LaunchArgs account={account} />
      <LaunchEnv account={account} />
      {isSuperadmin ? <Executable account={account} /> : null}
      <IdleCompaction account={account} />
      <Devices account={account} />
      <ConfigDir account={account} />
    </RuntimeSection>
  )
}

/** A refusal the engine explains (400, 422) is said in its words; the rest goes to the
 * shared error toast. */
function refusal(err: unknown, say: (text: string) => void) {
  if (err instanceof ApiError && (err.status === 400 || err.status === 422)) {
    say(err.message)
    return true
  }
  return false
}

type ProfileWrite<T> = { value: T; tenant: string | null }

/** The profile's write, bound to the tenant the person acted in: it travels in the
 * mutation's variables, never from the render that runs it. */
function useProfileWrite<T>(
  account: ProviderAccountDTO,
  body: (value: T) => Parameters<typeof agentOpsApi.patchProfile>[1],
  say: (text: string | null) => void,
  saved?: (value: T) => void,
) {
  const { t } = useTranslation('agentTools')
  const boundary = useAuthBoundary()
  return usePrivilegedMutation<ProfileWrite<T>, unknown>({
    stepUpAction: 'agentTools',
    mutationFn: ({ value, tenant }, authority) =>
      agentOpsApi.patchProfile(account.account_ref, body(value), {
        tenant,
        dispatchGuard: authority.dispatchGuard,
      }),
    successMessage: t('runtime.saved'),
    // The lists of the tenant the write was asked in (its variables), not the render's.
    invalidateKeys: (_data, { tenant }) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
    ],
    onDone: (_data, { value }) => {
      say(null)
      saved?.(value)
    },
    onError: (err) => refusal(err, say),
  })
}

function LaunchArgs({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const stored = (account.launch_args ?? []).join(' ')
  const [text, setText] = useState(stored)
  const [problem, setProblem] = useState<string | null>(null)
  const save = useProfileWrite<string[]>(
    account,
    (value) => ({ launch_args: value }),
    setProblem,
  )
  const typed = text.trim()
  return (
    <>
      <Field
        label={t('runtime.launchArgs')}
        description={t('runtime.launchArgsHint')}
        error={problem ?? undefined}
        fix={t('common:fix.rejected')}
      >
        <Input
          value={text}
          onChange={(event) => setText(event.target.value)}
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          placeholder="--max-turns 40"
        />
      </Field>
      {typed !== stored ? (
        <Button
          className="self-start"
          disabled={save.isPending}
          onClick={() =>
            save.mutate({
              value: typed === '' ? [] : typed.split(/\s+/),
              tenant: activeTenant,
            })
          }
        >
          {t('runtime.saveLaunchArgs')}
        </Button>
      ) : null}
    </>
  )
}

/** The variables as typed: `NAME=value` pairs separated by spaces; undefined when one is
 * not a pair. The engine checks each name and value against the tool's allow-list. */
export function parseLaunchEnv(
  text: string,
): Record<string, string> | undefined {
  const env: Record<string, string> = {}
  for (const pair of text.trim().split(/\s+/).filter(Boolean)) {
    const at = pair.indexOf('=')
    if (at <= 0) return undefined
    env[pair.slice(0, at)] = pair.slice(at + 1)
  }
  return env
}

const formatLaunchEnv = (env: Record<string, string> | undefined) =>
  Object.keys(env ?? {})
    .sort()
    .map((name) => `${name}=${env?.[name]}`)
    .join(' ')

/** The profile's environment variables (a per-instance environment), each on the
 * engine's allow-list for the tool; the engine's refusal is said in its words. */
function LaunchEnv({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const stored = formatLaunchEnv(account.launch_env)
  const [text, setText] = useState(stored)
  const [problem, setProblem] = useState<string | null>(null)
  const save = useProfileWrite<Record<string, string>>(
    account,
    (value) => ({ launch_env: value }),
    setProblem,
  )
  const typed = text.trim()
  return (
    <>
      <Field
        label={t('runtime.launchEnv')}
        description={t('runtime.launchEnvHint')}
        error={problem ?? undefined}
        fix={t('common:fix.rejected')}
      >
        <Input
          value={text}
          onChange={(event) => setText(event.target.value)}
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          placeholder="MAX_THINKING_TOKENS=8000"
        />
      </Field>
      {typed !== stored ? (
        <Button
          className="self-start"
          disabled={save.isPending}
          onClick={() => {
            const env = parseLaunchEnv(typed)
            if (!env) {
              setProblem(t('runtime.launchEnvInvalid'))
              return
            }
            save.mutate({ value: env, tenant: activeTenant })
          }}
        >
          {t('runtime.saveLaunchEnv')}
        </Button>
      ) : null}
    </>
  )
}

/** The executable a profile runs, chosen by a superadmin from what the engine detected.
 * Nothing is detected until they ask: detection reads the server's disk. */
function Executable({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const [choice, setChoice] = useState<{
    paths: string[]
    current: string
  } | null>(null)
  const [picked, setPicked] = useState('')
  const [reading, setReading] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const save = useProfileWrite<string>(
    account,
    (value) => ({ binary_path: value }),
    setProblem,
    (value) => setChoice((now) => (now ? { ...now, current: value } : now)),
  )
  const find = async () => {
    const abort = new AbortController()
    setReading(true)
    setProblem(null)
    try {
      const [found, config] = await Promise.all([
        agentToolsApi.detect(account.driver, abort.signal),
        agentOpsApi.profileConfiguration(account.account_ref, {
          signal: abort.signal,
        }),
      ])
      const current = config.binary_path ?? ''
      const paths = choosableExecutables(account.driver, found.candidates)
      if (current && !paths.includes(current)) paths.push(current)
      setChoice({ paths, current })
      setPicked(current)
    } catch (err) {
      setProblem(err instanceof Error ? err.message : t('runtime.findFailed'))
    } finally {
      setReading(false)
    }
  }
  if (!choice) {
    return (
      <div className="flex flex-col gap-1">
        <Button
          variant="outline"
          className="self-start"
          disabled={reading}
          onClick={() => void find()}
        >
          {t('runtime.chooseExecutable')}
        </Button>
        {problem ? (
          <p role="alert" className="text-caption text-danger">
            {problem}
          </p>
        ) : null}
      </div>
    )
  }
  return (
    <>
      <Field
        label={t('runtime.executable')}
        description={t('runtime.executableHint')}
        error={problem ?? undefined}
        fix={t('common:fix.rejected')}
      >
        <select
          className="rounded border border-ctl-border bg-surface p-2 font-mono"
          value={picked}
          onChange={(event) => setPicked(event.target.value)}
        >
          <option value="">{t('runtime.executableDefault')}</option>
          {choice.paths.map((path) => (
            <option key={path} value={path}>
              {path}
            </option>
          ))}
        </select>
      </Field>
      {picked !== choice.current ? (
        <Button
          className="self-start"
          disabled={save.isPending}
          onClick={() => save.mutate({ value: picked, tenant: activeTenant })}
        >
          {t('runtime.saveExecutable')}
        </Button>
      ) : null}
    </>
  )
}
