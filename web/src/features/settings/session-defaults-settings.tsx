// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ListTruncationBadge } from '@/features/_intel/notices'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { useModelChoices, modelLabel } from '@/features/agentops/model-choices'
import '@/features/first-hour/i18n'
import { useReadyTools } from '@/features/first-hour/first-hour'
import { sessionTools, toolName } from '@/features/first-hour/api'
import {
  useReuseProfile,
  useSessionProfiles,
} from '@/features/first-hour/session-profiles'
import { Switch } from '@/components/ui/switch'
import { usePermissionRestriction } from '@/features/agentops/permission-restriction'
import {
  DEFAULT_PERMISSION,
  mayChoosePermission,
  PERMISSION_CHOICES,
  PERMISSION_NAME,
} from '@/features/agentops/session-launch'
import { useAuth } from '@/lib/auth/context'
import {
  folderLabels,
  mayWorkIn,
  useDistinctLabel,
} from '@/features/shared/folder-access'
import { useClientSettings, type SessionDefaults } from './preferences'
import { SettingsRow } from './settings-row'

const AUTOMATIC = ' automatic'

/** Choices come from the same live lists as New session, never from typed references. */
export function SessionDefaultsSettings() {
  const { t } = useTranslation('settings')
  const { t: firstHour } = useTranslation('firstHour')
  const { t: agentops } = useTranslation('agentops')
  const defaults = useClientSettings((s) => s.sessionDefaults)
  const save = useClientSettings((s) => s.setSessionDefaults)
  const boundary = useAuthBoundary()
  const { can } = useAuth()
  // Settings opens for a person with no organization; these reads are tenant-scoped.
  const tools = useReadyTools(!!boundary.tenant)
  const list = useProfileList(!!boundary.tenant)
  const toolsComing = useEngineToolsComing()
  const availableTools = sessionTools().filter(
    (d) =>
      tools.ready.includes(d) ||
      list.data?.accounts.some((a) => a.driver === d),
  )
  const tool =
    availableTools.find((d) => d === defaults.tool) ?? availableTools[0]
  const profiles = useSessionProfiles(
    tool,
    [],
    !!tool && tools.ready.includes(tool),
    '',
    !!boundary.tenant,
  )
  const account =
    profiles?.choices.find((p) => p.value === defaults.account && p.ready)
      ?.value ?? ''
  const key = tool && !account ? tools.boundKey(tool) : undefined
  const reuse = useReuseProfile(
    tool,
    !!tool && !account && !key && can('sessions:profile:read'),
  )
  const models = useModelChoices({
    profileRef: account || reuse.data?.profile?.profile_ref || '',
    driver: tool ?? '',
    model: defaults.model,
    enabled: !!tool,
  })
  const folders = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(boundary.tenant, boundary.epoch),
      'workspaces',
      { state: 'active', limit: 200 },
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.listWorkspaces(
        { state: 'active', limit: 200 },
        { tenant: boundary.tenant, signal },
      ),
    enabled: !!boundary.tenant && can('sessions:workspace:read'),
  })
  // The folder New session opens on: only one a session of this person may start in.
  const startable = (folders.data?.items ?? []).filter(
    (w) => w.state === 'active' && w.root_path && mayWorkIn(w),
  )
  const distinct = useDistinctLabel()
  const folderNames = folderLabels(startable, distinct)
  const folderChoices = startable.map((w) => ({
    value: w.workspace_ref,
    label: folderNames.get(w.workspace_ref) ?? w.root_path,
  }))
  const choices: Record<
    keyof SessionDefaults,
    { value: string; label: string }[]
  > = {
    tool: availableTools.map((d) => ({ value: d, label: toolName(d) })),
    account: (profiles?.choices ?? [])
      .filter((p) => p.ready && p.value)
      .map((p) => ({ value: p.value, label: p.label })),
    model: key
      ? (key.record.models ?? []).map((m) => ({ value: m, label: m }))
      : (models.catalog?.models ?? []).map((m) => ({
          value: m.id,
          label: modelLabel(m),
        })),
    effort: (models.efforts ?? []).map((e) => ({
      value: e,
      label: agentops(`effort.${e}`, { defaultValue: e }),
    })),
    folder: folderChoices,
  }
  return (
    <>
      {list.isError || folders.isError ? (
        <p role="status" className="text-body text-danger">
          {t('newSessions.readFailed')}
        </p>
      ) : null}
      {(['tool', 'account', 'model', 'effort', 'folder'] as const).map(
        (field) => {
          const name = t(`newSessions.${field}`)
          const value = defaults[field]
          const items = choices[field]
          const change = (value: string) =>
            save({
              [field]: value,
              // An effort is a level of a model: a change above it forgets it.
              ...(field === 'tool'
                ? { account: '', model: '', effort: '' }
                : field === 'account'
                  ? { model: '', effort: '' }
                  : field === 'model'
                    ? { effort: '' }
                    : {}),
            })
          return (
            <SettingsRow
              key={field}
              name={name}
              description={t('newSessions.automatic')}
              changed={!!value}
              onReset={() => save({ [field]: '' })}
              resetLabel={t('newSessions.reset', { name })}
              control={
                <Select
                  value={value || AUTOMATIC}
                  onValueChange={(v) => change(v === AUTOMATIC ? '' : v)}
                >
                  <SelectTrigger aria-label={name} className="w-64 max-w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={AUTOMATIC}>
                      {t('newSessions.automatic')}
                    </SelectItem>
                    {value && !items.some((item) => item.value === value) ? (
                      <SelectItem value={value}>
                        {t(
                          toolsComing
                            ? 'common:states.loading'
                            : 'newSessions.unavailable',
                        )}
                      </SelectItem>
                    ) : null}
                    {items.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              }
            />
          )
        },
      )}
      <ListTruncationBadge
        query={folders}
        filas={folders.data?.items.length ?? 0}
        label={firstHour('lists.foldersTruncated', {
          count: folders.data?.items.length ?? 0,
        })}
        hint={firstHour('lists.foldersHint')}
        className="p-0 [&_span]:leading-relaxed [&_span]:whitespace-normal"
      />
      <SessionStartDefaults />
    </>
  )
}

/** How a new session starts: its permission (the one choice Settings › Permissions also
 * keeps) and whether it works on a new branch. The New session form starts on both. */
export function SessionStartDefaults() {
  const { t } = useTranslation(['settings', 'firstHour'])
  const { can } = useAuth()
  const restriction = usePermissionRestriction()
  const chosenName = useClientSettings((s) => s.defaultPermission)
  const savePermission = useClientSettings((s) => s.setDefaultPermission)
  const worktree = useClientSettings((s) => s.defaultWorktree)
  const saveWorktree = useClientSettings((s) => s.setDefaultWorktree)
  const runAdmin = can('sessions:run:admin')
  // A stored name that is none of the six, or one this person may not start, is no
  // choice: the usual default shows, as the New session form uses it.
  const chosen =
    PERMISSION_CHOICES.find(
      (c) =>
        PERMISSION_NAME[c] === chosenName && mayChoosePermission(c, runAdmin),
    ) ?? DEFAULT_PERMISSION
  const offered = PERMISSION_CHOICES.filter(
    (c) =>
      mayChoosePermission(c, runAdmin) &&
      (c === chosen || restriction.allows(PERMISSION_NAME[c])),
  )
  const permissionName = t('settings:newSessions.permission')
  return (
    <>
      <SettingsRow
        name={permissionName}
        description={t(`firstHour:permissionSummary.${chosen}`)}
        changed={chosen !== DEFAULT_PERMISSION}
        onReset={() => savePermission('')}
        resetLabel={t('settings:newSessions.reset', { name: permissionName })}
        control={
          <Select
            value={chosen}
            onValueChange={(v) => {
              const choice = PERMISSION_CHOICES.find((c) => c === v)
              if (choice)
                // The usual default is no choice: it follows the product's own.
                savePermission(
                  choice === DEFAULT_PERMISSION ? '' : PERMISSION_NAME[choice],
                )
            }}
          >
            <SelectTrigger
              aria-label={permissionName}
              className="w-64 max-w-full"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {offered.map((c) => (
                <SelectItem
                  key={c}
                  value={c}
                  tone={c === 'full' ? 'warning' : undefined}
                >
                  {t(`firstHour:permission.${c}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
      <SettingsRow
        name={t('settings:newSessions.worktree')}
        description={t('settings:newSessions.worktreeHint')}
        control={
          <Switch
            aria-label={t('settings:newSessions.worktree')}
            checked={worktree}
            onCheckedChange={saveWorktree}
          />
        }
      />
    </>
  )
}
