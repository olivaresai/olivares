// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { usePermissionRestriction } from '@/features/agentops/permission-restriction'
import {
  DEFAULT_PERMISSION,
  mayChoosePermission,
  PERMISSION_CHOICES,
  PERMISSION_NAME,
  type PermissionChoice,
} from '@/features/agentops/session-launch'
import { useAuth } from '@/lib/auth/context'
import '@/features/first-hour/i18n'
import { useClientSettings } from './preferences'
import table from './permission-modes.gen.json'

// The table the engine writes from the code that builds each tool's launch
// (modules/sessions permission_modes.go); a test fails when this file is stale.
interface PermissionCell {
  driver: string
  receives: string[]
  asks_instead?: boolean
}
interface PermissionRow {
  name: string
  label: string
  summary: string
  default?: boolean
  tools: PermissionCell[]
}
const permissionTable: {
  tools: { driver: string; label: string }[]
  modes: PermissionRow[]
} = table

const choiceOf = (name: string): PermissionChoice | undefined =>
  PERMISSION_CHOICES.find((c) => PERMISSION_NAME[c] === name)

/** Each permission in one sentence, as a radio list: the one chosen is the permission
 * this person's new sessions start under. What it hands each tool, and where a tool asks
 * instead, waits behind a details control. */
export function PermissionModesSettings() {
  const { t } = useTranslation(['settings', 'firstHour'])
  const id = useId()
  const { can } = useAuth()
  const restriction = usePermissionRestriction()
  const chosenName = useClientSettings((s) => s.defaultPermission)
  const save = useClientSettings((s) => s.setDefaultPermission)
  // A stored name that is none of the six, or one this person may not start, is no
  // choice: the usual default shows as chosen, as the New session form uses it.
  const chosen =
    PERMISSION_CHOICES.find(
      (c) =>
        PERMISSION_NAME[c] === chosenName &&
        mayChoosePermission(c, can('sessions:run:admin')),
    ) ?? DEFAULT_PERMISSION
  const modes = permissionTable.modes.flatMap((mode) => {
    const choice = choiceOf(mode.name)
    return choice ? [{ mode, choice }] : []
  })
  return (
    <div className="flex flex-col gap-4">
      <p className="text-caption text-text-2">
        {t('settings:permissions.chooseHint')}
      </p>
      <div role="radiogroup" aria-label={t('settings:permissions.chooseLabel')}>
        <BoxedList role="list" aria-label={t('settings:nav.permissions')}>
          {modes.map(({ mode, choice }) => {
            const allowed =
              mayChoosePermission(choice, can('sessions:run:admin')) &&
              restriction.allows(mode.name)
            return (
              <BoxedListRow key={mode.name} role="listitem" flush>
                <label
                  className={`flex min-h-[var(--density-row-list)] w-full items-center gap-3.5 px-4 py-[9px] ${allowed ? 'cursor-pointer' : 'cursor-not-allowed opacity-60'}`}
                >
                  <input
                    type="radio"
                    name={`${id}-permission`}
                    value={mode.name}
                    checked={choice === chosen}
                    disabled={!allowed}
                    aria-labelledby={`${id}-${mode.name}-name`}
                    aria-describedby={`${id}-${mode.name}`}
                    onChange={() =>
                      // The usual default is no choice: it follows the product's own.
                      save(choice === DEFAULT_PERMISSION ? '' : mode.name)
                    }
                  />
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="flex flex-wrap items-center gap-2 font-medium">
                      <span
                        id={`${id}-${mode.name}-name`}
                        className={choice === 'full' ? 'text-warning' : ''}
                      >
                        {t(`firstHour:permission.${choice}`)}
                      </span>
                      {mode.default ? (
                        <Badge variant="neutral">
                          {t('settings:permissions.default')}
                        </Badge>
                      ) : null}
                    </span>
                    <span id={`${id}-${mode.name}`} className="text-text-2">
                      {t(`firstHour:permissionSummary.${choice}`)}
                    </span>
                  </span>
                </label>
              </BoxedListRow>
            )
          })}
        </BoxedList>
      </div>
      <details>
        <summary className="w-fit cursor-pointer text-body font-medium">
          {t('settings:permissions.caption')}
        </summary>
        <div className="mt-3 flex flex-col gap-3">
          <p className="text-caption text-text-2">
            {t('settings:permissions.cli')}
          </p>
          <div
            className="overflow-x-auto"
            role="region"
            aria-label={t('settings:permissions.caption')}
            tabIndex={0}
          >
            {/* Fixed columns: the one long allowlist breaks inside its cell and does not
                take the width of the other tools. The table scrolls sideways where it
                cannot fit. */}
            <table className="w-full min-w-[52rem] table-fixed text-left text-body">
              <caption className="sr-only">
                {t('settings:permissions.caption')}
              </caption>
              <thead className="border-b border-border text-caption text-muted-foreground">
                <tr>
                  <th scope="col" className="w-40 px-3 py-2 font-medium">
                    {t('settings:permissions.permission')}
                  </th>
                  {permissionTable.tools.map((tool) => (
                    <th
                      key={tool.driver}
                      scope="col"
                      className="px-3 py-2 font-medium"
                    >
                      {tool.label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {modes.map(({ mode, choice }) => (
                  <tr
                    key={mode.name}
                    className="border-b border-border align-top"
                    data-testid={`permission-row-${mode.name}`}
                  >
                    <th scope="row" className="px-3 py-2 text-left font-medium">
                      {t(`firstHour:permission.${choice}`)}
                      <code className="block text-caption font-normal text-muted-foreground">
                        {mode.name}
                      </code>
                    </th>
                    {mode.tools.map((cell) => (
                      <td key={cell.driver} className="px-3 py-2">
                        {cell.asks_instead ? (
                          <p className="mb-1 text-caption text-text-2">
                            {t('settings:permissions.asksInstead', {
                              name: t('firstHour:permission.ask'),
                            })}
                          </p>
                        ) : null}
                        {cell.receives.map((received) => (
                          <code
                            key={received}
                            className="block text-caption [overflow-wrap:anywhere]"
                          >
                            {received}
                          </code>
                        ))}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="text-caption text-text-3">
            {t('settings:permissions.note')}
          </p>
        </div>
      </details>
    </div>
  )
}
